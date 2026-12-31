package plugins

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/thinagent-project/thinagent/internal/chat"
	"github.com/thinagent-project/thinagent/pkg/contracts"
)

// Agents come from three places, later ones taking the place of earlier ones with
// the same id: core plugins, third-party plugins, and the user. An engine that no
// agent uses is offered as an agent of its own, so installing one is enough.

const (
	settingAgents        = "agents.custom"  // []contracts.Agent: the user's own and changed agents
	settingDefaultAgent  = "agents.default" // map[tab]agent id
	settingAgentsVersion = "agents.version" // set once older settings are carried over
)

// Tabs of the chat shell that have a default agent.
var agentTabs = []string{"chats", "projects"}

// AgentInfo is an agent with where it comes from and whether it can run.
type AgentInfo struct {
	contracts.Agent
	// Source is "core", "plugin", or "user"; PluginID is the contributing plugin.
	Source   string `json:"source"`
	PluginID string `json:"pluginId,omitempty"`
	// Changed is set when the user changed a contributed agent.
	Changed bool `json:"changed,omitempty"`
	// RunsOn is the engine it resolves to; empty when that is not running.
	RunsOn string `json:"runsOn"`
}

// AgentList is the result of agents.list.
type AgentList struct {
	Agents []AgentInfo `json:"agents"`
	// Defaults maps a tab to the agent new chats in it use.
	Defaults map[string]string `json:"defaults"`
}

// Agents lists every agent and the default of each tab.
func (h *Host) Agents() AgentList {
	custom := h.customAgents()
	picked := h.defaultAgents()

	h.mu.Lock()
	defer h.mu.Unlock()
	defs, _ := h.definitionsLocked()
	engines := h.providersLocked(contracts.AgentRunner, defs)
	selected, _ := h.activeLocked(contracts.AgentRunner, engines)

	list := []AgentInfo{}
	put := func(a AgentInfo) {
		if i := slices.IndexFunc(list, func(x AgentInfo) bool { return x.ID == a.ID }); i >= 0 {
			list[i] = a
			return
		}
		list = append(list, a)
	}
	for _, core := range []bool{true, false} {
		for _, p := range h.sortedLocked() {
			if p.Core != core || !running(p) {
				continue
			}
			source := "plugin"
			if core {
				source = "core"
			}
			for _, a := range p.Manifest.Contributes.Agents {
				put(AgentInfo{Agent: a, Source: source, PluginID: p.Manifest.ID})
			}
		}
	}
	for _, a := range custom {
		info := AgentInfo{Agent: a, Source: "user"}
		for _, x := range list {
			if x.ID == a.ID {
				info.Source, info.PluginID, info.Changed = x.Source, x.PluginID, true
			}
		}
		put(info)
	}

	used := map[string]bool{}
	for i := range list {
		list[i].RunsOn = engineFor(list[i].Engine, selected, engines)
		used[list[i].RunsOn] = true
	}
	for _, e := range engines {
		p := h.plugins[e.PluginID]
		if used[e.PluginID] || p == nil || p.Core {
			continue
		}
		list = append(list, AgentInfo{
			Agent:  contracts.Agent{ID: e.PluginID, Name: e.Name, Description: e.Description, Engine: e.PluginID, Tools: []string{"*"}},
			Source: "plugin", PluginID: e.PluginID, RunsOn: e.PluginID,
		})
	}

	out := AgentList{Agents: list, Defaults: map[string]string{}}
	has := func(id string) bool {
		return slices.ContainsFunc(list, func(a AgentInfo) bool { return a.ID == id })
	}
	for _, tab := range agentTabs {
		switch i := slices.IndexFunc(list, func(a AgentInfo) bool { return a.Tab == tab && a.RunsOn != "" }); {
		case picked[tab] != "" && has(picked[tab]):
			out.Defaults[tab] = picked[tab]
		case i >= 0:
			out.Defaults[tab] = list[i].ID
		default:
			for _, a := range list {
				if a.RunsOn != "" {
					out.Defaults[tab] = a.ID
					break
				}
			}
		}
	}
	return out
}

// engineFor is the running engine an agent uses: the one it names, or one that
// replaces it, else the selected one. Empty when the named one is not running.
func engineFor(want, selected string, engines []RoleProvider) string {
	if want == "" {
		return selected
	}
	for _, e := range engines {
		if e.PluginID == want || slices.Contains(e.Replaces, want) {
			return e.PluginID
		}
	}
	return ""
}

// Agent finds an agent by id.
func (l AgentList) Agent(id string) (AgentInfo, bool) {
	for _, a := range l.Agents {
		if a.ID == id {
			return a, true
		}
	}
	return AgentInfo{}, false
}

// CheckAgent reports whether an agent exists and its engine is running.
func (h *Host) CheckAgent(id string) error {
	a, ok := h.Agents().Agent(id)
	if !ok {
		return fmt.Errorf("there is no agent %q", id)
	}
	if a.RunsOn == "" {
		return fmt.Errorf("the agent %s needs %s, which is not running", a.Name, a.Engine)
	}
	return nil
}

// agentFor picks the agent of a session: its own, else its tab's default. ok is
// false when it has none and no agent can run.
func (h *Host) agentFor(s chat.Session) (a AgentInfo, ok bool, err error) {
	list := h.Agents()
	id := sessionAgent(s)
	if id == "" {
		tab := "chats"
		if s.ProjectID != "" {
			tab = "projects"
		}
		a, ok = list.Agent(list.Defaults[tab])
		if ok && a.RunsOn == "" && a.Engine != "" {
			return a, false, fmt.Errorf("the default agent, %s, needs %s, which is not running. Choose another in Settings > Agents", a.Name, a.Engine)
		}
		return a, ok && a.RunsOn != "", nil
	}
	if a, ok = list.Agent(id); !ok {
		return a, false, fmt.Errorf("this chat's agent, %q, no longer exists. Choose another one below the message box", id)
	}
	if a.RunsOn == "" {
		return a, false, fmt.Errorf("this chat's agent, %s, needs %s, which is not running", a.Name, a.Engine)
	}
	return a, true, nil
}

// sessionAgent is the agent a session was given, or "". Chats from before agents
// existed name a runner plugin instead; for the two built-in ones that was only a
// copy of the tab's choice, so those follow their tab.
func sessionAgent(s chat.Session) string {
	if id, _ := s.Meta[contracts.SessionMetaAgent].(string); id != "" {
		return id
	}
	b, _ := s.Meta["bindings"].(map[string]any)
	runner, _ := b[contracts.AgentRunner].(string)
	if agentOfRunner(runner) != runner {
		return ""
	}
	return runner
}

// agentOfRunner maps the runner plugins of earlier versions to agents.
func agentOfRunner(id string) string {
	switch id {
	case "core.agent":
		return "coding"
	case "core.agent-chat":
		return "chat"
	}
	return id
}

func decodeSetting(v, out any) bool {
	if v == nil {
		return false
	}
	b, err := json.Marshal(v)
	return err == nil && json.Unmarshal(b, out) == nil
}

func (h *Host) customAgents() []contracts.Agent {
	var out []contracts.Agent
	decodeSetting(h.settings()[settingAgents], &out)
	return out
}

func (h *Host) defaultAgents() map[string]string {
	out := map[string]string{}
	decodeSetting(h.settings()[settingDefaultAgent], &out)
	return out
}

func (h *Host) saveAgent(a contracts.Agent) (AgentInfo, error) {
	a.Name = strings.TrimSpace(a.Name)
	if a.Name == "" {
		return AgentInfo{}, errors.New("give the agent a name")
	}
	if a.Tools == nil {
		a.Tools = []string{}
	}
	if a.ID == "" {
		list := h.Agents()
		base := strings.Trim(strings.Map(func(r rune) rune {
			switch {
			case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
				return r
			}
			return '-'
		}, strings.ToLower(a.Name)), "-")
		if base == "" {
			base = "agent"
		}
		a.ID = base
		for n := 2; ; n++ {
			if _, taken := list.Agent(a.ID); !taken {
				break
			}
			a.ID = fmt.Sprintf("%s-%d", base, n)
		}
	}
	if !idRe.MatchString(a.ID) {
		return AgentInfo{}, fmt.Errorf("invalid agent id %q", a.ID)
	}
	custom := h.customAgents()
	if i := slices.IndexFunc(custom, func(x contracts.Agent) bool { return x.ID == a.ID }); i >= 0 {
		custom[i] = a
	} else {
		custom = append(custom, a)
	}
	if err := h.putSetting(settingAgents, custom, true); err != nil {
		return AgentInfo{}, err
	}
	info, _ := h.Agents().Agent(a.ID)
	return info, nil
}

func (h *Host) deleteAgent(id string) error {
	custom := h.customAgents()
	kept := slices.DeleteFunc(slices.Clone(custom), func(a contracts.Agent) bool { return a.ID == id })
	if len(kept) == len(custom) {
		return fmt.Errorf("%q is not one of your agents", id)
	}
	return h.putSetting(settingAgents, kept, true)
}

func (h *Host) setDefaultAgent(tab, id string) error {
	if !slices.Contains(agentTabs, tab) {
		return fmt.Errorf("unknown tab %q", tab)
	}
	if id != "" {
		if err := h.CheckAgent(id); err != nil {
			return err
		}
	}
	picked := h.defaultAgents()
	if id == "" {
		delete(picked, tab)
	} else {
		picked[tab] = id
	}
	return h.putSetting(settingDefaultAgent, picked, true)
}

// carryOverAgentSettings turns the settings of the two runner plugins of earlier
// versions into agents, once. The old settings stay, so going back still works.
// Call it after the first scan.
func (h *Host) carryOverAgentSettings() {
	all := h.settings()
	if all[settingAgentsVersion] != nil || h.deps.SetSetting == nil {
		return
	}
	list := h.Agents()
	for old, id := range map[string]string{"core.agent": "coding", "core.agent-chat": "chat"} {
		a, ok := list.Agent(id)
		if !ok {
			continue
		}
		changed := false
		if v, _ := all["plugin."+old+".systemPrompt"].(string); strings.TrimSpace(v) != "" {
			// The rules on how to work used to be added to any prompt.
			if _, rules, ok := strings.Cut(a.Prompt, "\n\n## How to work\n"); ok {
				v += "\n\n## How to work\n" + rules
			}
			a.Prompt, changed = v, true
		}
		if v, ok := all["plugin."+old+".maxSteps"].(float64); ok && v >= 1 {
			a.MaxSteps, changed = int(v), true
		}
		if v, ok := all["plugin."+old+".toolPlugins"].(string); ok {
			a.Tools = strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' || r == ';' })
			changed = true
		}
		if changed {
			_, _ = h.saveAgent(a.Agent)
		}
	}
	for tab, key := range map[string]string{"chats": "chats.runner", "projects": "projects.runner"} {
		if v, _ := all[key].(string); v != "" {
			_ = h.setDefaultAgent(tab, agentOfRunner(v))
		}
	}
	_ = h.putSetting(settingAgentsVersion, 1, false)
}
