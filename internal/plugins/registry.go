package plugins

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"sort"
	"strings"

	"github.com/thinagent-project/thinagent/pkg/contracts"
	"github.com/thinagent-project/thinagent/pkg/rpc"
)

// Interface registry: who defines, provides, and consumes each interface, how a
// call is resolved to a provider, and what is missing.

// CoreDefiner is the definer name of interfaces that core itself owns.
const CoreDefiner = "core"

// coreDefines are the interfaces core and its plugins are built from. Any plugin
// can provide them, and plugins can define more for each other.
var coreDefines = []InterfaceDef{
	{Interface: contracts.AgentRunner, Kind: KindService, Cardinality: CardinalityOne, Version: contracts.AgentRunnerVersion,
		Label: "Agent engine", SettingsPage: "agents",
		Description: "Runs a chat turn for an agent (agent.run) and streams message parts back"},
	{Interface: contracts.LLMProvider, Kind: KindService, Cardinality: CardinalityOne, Version: contracts.LLMProviderVersion,
		Label: "Model provider", SettingsPage: "models",
		Description: "Chat completion with streaming and tool calls (llm.complete), a model catalogue (models.list), and the provider's model choice (models.current, models.select)"},
	{Interface: contracts.DecisionProvider, Kind: KindService, Cardinality: CardinalityOne, Version: contracts.DecisionProviderVersion,
		Label: "Decision provider", SettingsPage: "models",
		Description: "Quick yes/no judgments as probabilities, for software to branch on (decisions.decide)"},
	{Interface: contracts.ToolsProvider, Kind: KindService, Cardinality: CardinalityMany, Version: contracts.ToolsProviderVersion,
		Label: "Tools", SettingsPage: "tools",
		Description: "Tools an agent can call (tools.list, tools.call)"},
	{Interface: contracts.ChatBeforeSend, Kind: KindHook, Version: contracts.ChatBeforeSendVersion,
		Label: "Before message send", Description: "Rewrite or answer the user's text before commands and the agent"},
	{Interface: contracts.AgentBeforeTurn, Kind: KindHook, Version: contracts.AgentBeforeTurnVersion,
		Label: "Before agent turn", Description: "Change the system prompt (first turn) or add a note to the latest user message"},
	{Interface: contracts.ToolBeforeCall, Kind: KindHook, Version: contracts.ToolBeforeCallVersion,
		Label: "Before tool call", Description: "Block, replace, or approve a tool call before it runs"},
	{Interface: contracts.AgentAfterStep, Kind: KindHook, Version: contracts.AgentAfterStepVersion,
		Label: "After agent step", Description: "Give a running agent a note, or end its run"},
	{Interface: contracts.EventRunStarted, Kind: KindEvent, Version: contracts.RunEventsVersion, Label: "Run started", Description: "A run started"},
	{Interface: contracts.EventPartAdded, Kind: KindEvent, Version: contracts.RunEventsVersion, Label: "Message part added", Description: "A message part was added"},
	{Interface: contracts.EventPartDelta, Kind: KindEvent, Version: contracts.RunEventsVersion, Label: "Message part delta", Description: "Text was appended to a part"},
	{Interface: contracts.EventPartUpdated, Kind: KindEvent, Version: contracts.RunEventsVersion, Label: "Message part updated", Description: "A part was replaced"},
	{Interface: contracts.EventRunFinished, Kind: KindEvent, Version: contracts.RunEventsVersion, Label: "Run finished", Description: "A run finished"},
}

// coreConsumes are the interfaces the app itself calls.
var coreConsumes = []string{contracts.AgentRunner, contracts.ChatBeforeSend}

type definition struct {
	InterfaceDef
	Definer string
}

// RoleProvider describes a running plugin that provides an interface.
// (The name predates interfaces; Role is the interface name.)
type RoleProvider struct {
	PluginID    string `json:"pluginId"`
	Name        string `json:"name"`
	Role        string `json:"role"`
	Default     bool   `json:"default"`
	Description string `json:"description,omitempty"`
	Version     int    `json:"version,omitempty"`
	// Replaces lists the plugins this one stands in for.
	Replaces []string `json:"replaces,omitempty"`
}

// Problem is something the registry found missing or inconsistent for a plugin.
type Problem struct {
	PluginID  string `json:"pluginId"`
	Interface string `json:"interface"`
	Message   string `json:"message"`
}

// InterfaceInfo describes one interface for the Hub.
type InterfaceInfo struct {
	Name         string   `json:"name"`
	Kind         string   `json:"kind,omitempty"` // empty when nothing running defines it
	Cardinality  string   `json:"cardinality,omitempty"`
	Version      int      `json:"version,omitempty"`
	Definer      string   `json:"definer,omitempty"`
	Description  string   `json:"description,omitempty"`
	Label        string   `json:"label,omitempty"`
	SettingsPage string   `json:"settingsPage,omitempty"`
	Providers    []string `json:"providers"`
	Consumers    []string `json:"consumers"`
	Active       string   `json:"active,omitempty"` // selected provider of a cardinality-one service
}

// InterfaceReport is the registry as the Hub shows it.
type InterfaceReport struct {
	Interfaces []InterfaceInfo `json:"interfaces"`
	Problems   []Problem       `json:"problems"`
}

// sortedLocked returns the plugins ordered by id. h.mu must be held.
func (h *Host) sortedLocked() []*Plugin {
	out := make([]*Plugin, 0, len(h.plugins))
	for _, p := range h.plugins {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Manifest.ID < out[j].Manifest.ID })
	return out
}

func running(p *Plugin) bool { return p.State == StateRunning }

// live reports whether p has a running backend that can receive calls.
func live(p *Plugin) bool { return p.State == StateRunning && p.proc != nil }

// definitionsLocked collects every interface defined by core and by running
// plugins. The first definer wins (core, then plugins by id); later ones are
// returned as problems. h.mu must be held.
func (h *Host) definitionsLocked() (map[string]definition, []Problem) {
	defs := map[string]definition{}
	for _, d := range coreDefines {
		defs[d.Interface] = definition{d, CoreDefiner}
	}
	var problems []Problem
	for _, p := range h.sortedLocked() {
		if !running(p) {
			continue
		}
		for _, d := range p.Manifest.Defines {
			if prev, dup := defs[d.Interface]; dup {
				problems = append(problems, Problem{p.Manifest.ID, d.Interface,
					fmt.Sprintf("duplicate definition of %s, already defined by %s", d.Interface, prev.Definer)})
				continue
			}
			defs[d.Interface] = definition{d, p.Manifest.ID}
		}
	}
	return defs, problems
}

// versionOK reports whether a stated version matches the definition. An
// unstated version (0) or an undefined interface is not checked.
func versionOK(defs map[string]definition, name string, v int) bool {
	d, ok := defs[name]
	return !ok || v == 0 || v == d.Version
}

// providersLocked lists live plugins providing name with a matching version,
// defaults first, then by id. h.mu must be held.
func (h *Host) providersLocked(name string, defs map[string]definition) []RoleProvider {
	out := []RoleProvider{}
	for _, p := range h.sortedLocked() {
		if !live(p) {
			continue
		}
		pv, ok := p.Manifest.provide(name)
		if !ok || !versionOK(defs, name, pv.Version) {
			continue
		}
		out = append(out, RoleProvider{
			PluginID:    p.Manifest.ID,
			Name:        p.Manifest.Name,
			Role:        name,
			Default:     pv.Default,
			Description: pv.Description,
			Version:     pv.Version,
			Replaces:    p.Manifest.Replaces,
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Default && !out[j].Default })
	return out
}

// activeLocked picks the selected provider: settings["role.<name>"] when it is
// among providers, else the first. h.mu must be held.
func (h *Host) activeLocked(name string, providers []RoleProvider) (string, bool) {
	if len(providers) == 0 {
		return "", false
	}
	if h.deps.Settings != nil {
		if sel, ok := h.deps.Settings()["role."+name].(string); ok && sel != "" {
			for _, p := range providers {
				if p.PluginID == sel {
					return p.PluginID, true
				}
			}
		}
	}
	return providers[0].PluginID, true
}

// ProvidersFor returns the running providers of an interface (defaults first, then by id).
func (h *Host) ProvidersFor(name string) []RoleProvider {
	h.mu.Lock()
	defer h.mu.Unlock()
	defs, _ := h.definitionsLocked()
	return h.providersLocked(name, defs)
}

// ActiveProvider returns the selected provider of an interface: the
// role.<name> setting when that plugin provides it, else the default or first
// running provider.
func (h *Host) ActiveProvider(name string) (string, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	defs, _ := h.definitionsLocked()
	return h.activeLocked(name, h.providersLocked(name, defs))
}

// resolveOne picks the plugin that a call to a service without an explicit
// pluginId goes to. A cardinality-many service has no single target.
func (h *Host) resolveOne(name string) (string, error) {
	if name == "" {
		return "", fmt.Errorf("interface or pluginId required")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	defs, _ := h.definitionsLocked()
	if d, ok := defs[name]; ok {
		if d.Kind != KindService {
			return "", fmt.Errorf("%s is a %s, not a service", name, d.Kind)
		}
		if d.Cardinality == CardinalityMany {
			return "", fmt.Errorf("%s has many providers: list them with service.list and call each by pluginId", name)
		}
	}
	id, ok := h.activeLocked(name, h.providersLocked(name, defs))
	if !ok {
		return "", fmt.Errorf("no provider for %q", name)
	}
	return id, nil
}

// CallRoleStream invokes method on the selected provider of a service,
// forwarding stream events for streamID to onChunk.
func (h *Host) CallRoleStream(ctx context.Context, name, method, streamID string, params any, onChunk func(json.RawMessage)) (json.RawMessage, error) {
	pid, err := h.resolveOne(name)
	if err != nil {
		return nil, err
	}
	return h.callStream(ctx, pid, method, streamID, params, onChunk)
}

// callStream invokes method on plugin pid, forwarding stream events for streamID to onChunk.
func (h *Host) callStream(ctx context.Context, pid, method, streamID string, params any, onChunk func(json.RawMessage)) (json.RawMessage, error) {
	if streamID != "" && onChunk != nil {
		unreg := h.RegisterStream(streamID, onChunk)
		defer unreg()
	}
	return h.CallContext(ctx, pid, method, params)
}

// stoodInForLocked reports whether another plugin is running in p's place.
func (h *Host) stoodInForLocked(p *Plugin) bool {
	r := h.plugins[p.ReplacedBy]
	return p.State == StateReplaced && r != nil && running(r)
}

// RunHook runs a hook pipeline: every running provider in ascending priority,
// then id. A provider may pass on a changed payload ({payload}) or stop the
// pipeline ({handled, result}). A provider that fails is logged and skipped,
// unless it declares itself required: then err is set. err is also set when the
// caller's context ends.
func (h *Host) RunHook(ctx context.Context, hook string, payload map[string]any) (result map[string]any, handled bool, pluginID string, err error) {
	return h.runHook(ctx, hook, payload, nil)
}

// runHook is RunHook without the handlers of the plugins in skip. A required
// handler cannot be skipped.
func (h *Host) runHook(ctx context.Context, hook string, payload map[string]any, skip []string) (result map[string]any, handled bool, pluginID string, err error) {
	type entry struct {
		pluginID string
		priority int
		required bool
	}
	h.mu.Lock()
	defs, _ := h.definitionsLocked()
	var list []entry
	for _, p := range h.sortedLocked() {
		pv, ok := p.Manifest.provide(hook)
		if !ok || !versionOK(defs, hook, pv.Version) {
			continue
		}
		if !pv.Required && slices.Contains(skip, p.Manifest.ID) {
			continue
		}
		if !live(p) {
			if pv.Required && p.Enabled && !h.stoodInForLocked(p) {
				h.mu.Unlock()
				return nil, false, p.Manifest.ID, fmt.Errorf("%s is enabled but not running", p.Manifest.Name)
			}
			continue
		}
		list = append(list, entry{pluginID: p.Manifest.ID, priority: pv.Priority, required: pv.Required})
	}
	h.mu.Unlock()
	sort.SliceStable(list, func(i, j int) bool { return list[i].priority < list[j].priority })

	cur := make(map[string]any, len(payload))
	for k, v := range payload {
		cur[k] = v
	}
	for _, e := range list {
		raw, cerr := h.CallContext(ctx, e.pluginID, "hook.run", map[string]any{
			"hook":    hook,
			"payload": cur,
		})
		if cerr != nil {
			if ctx.Err() != nil {
				return nil, false, e.pluginID, ctx.Err()
			}
			if e.required {
				return nil, false, e.pluginID, fmt.Errorf("%s: %w", e.pluginID, cerr)
			}
			log.Printf("[plugin %s] hook %s failed, skipped: %v", e.pluginID, hook, cerr)
			continue
		}
		var resp struct {
			Handled bool           `json:"handled"`
			Result  map[string]any `json:"result"`
			Payload map[string]any `json:"payload"`
		}
		perr := json.Unmarshal(raw, &resp)
		if perr != nil && e.required {
			return nil, false, e.pluginID, fmt.Errorf("%s: invalid hook response: %w", e.pluginID, perr)
		}
		if perr == nil {
			if resp.Handled {
				return resp.Result, true, e.pluginID, nil
			}
			// Fields a handler leaves out stay, so the next one still sees them.
			for k, v := range resp.Payload {
				cur[k] = v
			}
		}
	}
	return cur, false, "", nil
}

// Emit sends an event notification to every running plugin that provides the
// event topic (or subscribes to "*" in contributes.events).
func (h *Host) Emit(topic string, payload any) {
	h.mu.Lock()
	defs, _ := h.definitionsLocked()
	var targets []*rpc.Peer
	for _, p := range h.sortedLocked() {
		if !live(p) {
			continue
		}
		if pv, ok := p.Manifest.provide(topic); ok && versionOK(defs, topic, pv.Version) {
			targets = append(targets, p.proc.peer)
			continue
		}
		for _, sub := range p.Manifest.Contributes.Events {
			if sub == "*" {
				targets = append(targets, p.proc.peer)
				break
			}
		}
	}
	h.mu.Unlock()
	msg := map[string]any{"topic": topic, "payload": payload}
	for _, peer := range targets {
		_ = peer.Notify("event", msg)
	}
}

// Interfaces reports every known interface and the problems found.
func (h *Host) Interfaces() InterfaceReport {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.reportLocked()
}

func (h *Host) reportLocked() InterfaceReport {
	defs, problems := h.definitionsLocked()
	plugins := h.sortedLocked()

	names := map[string]bool{}
	for n := range defs {
		names[n] = true
	}
	consumers := map[string][]string{}
	for _, n := range coreConsumes {
		consumers[n] = append(consumers[n], CoreDefiner)
	}
	for _, p := range plugins {
		if !running(p) {
			continue
		}
		for _, pv := range p.Manifest.provided() {
			names[pv.Interface] = true
		}
		for _, c := range p.Manifest.Consumes {
			names[c.Interface] = true
			consumers[c.Interface] = append(consumers[c.Interface], p.Manifest.ID)
		}
	}

	// A plugin whose only role is a cardinality-one service it is not selected
	// for does not run: hooks that only it runs are not run.
	activeFor := map[string]string{}
	inactive := func(p *Plugin) (string, bool) {
		var iface string
		for _, pv := range p.Manifest.provided() {
			d, ok := defs[pv.Interface]
			if !ok || d.Kind != KindService || d.Cardinality != CardinalityOne {
				continue
			}
			active, seen := activeFor[pv.Interface]
			if !seen {
				active, _ = h.activeLocked(pv.Interface, h.providersLocked(pv.Interface, defs))
				activeFor[pv.Interface] = active
			}
			if active == p.Manifest.ID {
				return "", false
			}
			iface = pv.Interface
		}
		return iface, iface != ""
	}

	report := InterfaceReport{Interfaces: []InterfaceInfo{}, Problems: []Problem{}}
	sorted := make([]string, 0, len(names))
	for n := range names {
		sorted = append(sorted, n)
	}
	sort.Strings(sorted)
	for _, n := range sorted {
		d := defs[n]
		info := InterfaceInfo{
			Name: n, Kind: d.Kind, Cardinality: d.Cardinality, Version: d.Version,
			Definer: d.Definer, Description: d.Description, Label: d.Label, SettingsPage: d.SettingsPage,
			Providers: []string{}, Consumers: append([]string{}, consumers[n]...),
		}
		provs := h.providersLocked(n, defs)
		for _, pr := range provs {
			info.Providers = append(info.Providers, pr.PluginID)
		}
		if d.Kind == KindService && d.Cardinality == CardinalityOne {
			info.Active, _ = h.activeLocked(n, provs)
		}
		report.Interfaces = append(report.Interfaces, info)
	}

	byID := map[string]*Plugin{}
	for _, p := range plugins {
		byID[p.Manifest.ID] = p
	}
	add := func(p *Plugin, iface, format string, args ...any) {
		report.Problems = append(report.Problems, Problem{p.Manifest.ID, iface, fmt.Sprintf(format, args...)})
	}
	for _, p := range plugins {
		if !running(p) {
			continue
		}
		for _, pv := range p.Manifest.provided() {
			n := pv.Interface
			d, defined := defs[n]
			switch {
			case !defined:
				add(p, n, "provides undefined interface %s", n)
				continue
			case !versionOK(defs, n, pv.Version):
				add(p, n, "incompatible version: provides %s version %d, but %s requires version %d", n, pv.Version, d.Definer, d.Version)
				continue
			case p.proc == nil:
				add(p, n, "provides %s, but the backend is not running", n)
				continue
			}
			if d.Kind != KindHook {
				continue
			}
			var runners, idle []string
			for _, c := range consumers[n] {
				if c == CoreDefiner {
					runners = append(runners, c)
					continue
				}
				cp := byID[c]
				if iface, off := inactive(cp); off {
					idle = append(idle, fmt.Sprintf("%s (not the active %s)", c, iface))
					continue
				}
				runners = append(runners, c)
			}
			if len(runners) == 0 && len(idle) == 0 {
				add(p, n, "registers hook %s, but no running plugin invokes it", n)
			} else if len(runners) == 0 {
				add(p, n, "registers hook %s, but it is only invoked by %s", n, strings.Join(idle, ", "))
			}
		}
		for _, c := range p.Manifest.Consumes {
			n := c.Interface
			d, defined := defs[n]
			switch {
			case !defined:
				if !c.Optional {
					add(p, n, "missing dependency: %s is not defined", n)
				}
			case !versionOK(defs, n, c.Version):
				add(p, n, "incompatible dependency: requires %s version %d, but %s provides version %d", n, c.Version, d.Definer, d.Version)
			case d.Kind == KindService && !c.Optional && len(h.providersLocked(n, defs)) == 0:
				add(p, n, "missing dependency: no running provider for %s", n)
			}
		}
	}
	report.Problems = append(problems, report.Problems...)
	if report.Problems == nil {
		report.Problems = []Problem{}
	}
	return report
}

// checkProvider reports whether pluginID can serve the cardinality-one service
// iface: it must be running and provide iface at the defined version.
func (h *Host) checkProvider(iface, pluginID string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	defs, _ := h.definitionsLocked()
	if d, ok := defs[iface]; ok {
		if d.Kind != KindService {
			return fmt.Errorf("%s is a %s; only a service has a provider to choose", iface, d.Kind)
		}
		if d.Cardinality == CardinalityMany {
			return fmt.Errorf("%s uses every provider; there is no single one to choose", iface)
		}
	}
	p, ok := h.plugins[pluginID]
	if !ok || !live(p) {
		return fmt.Errorf("plugin %q is not running", pluginID)
	}
	pv, ok := p.Manifest.provide(iface)
	if !ok {
		return fmt.Errorf("plugin %q does not provide %s", pluginID, iface)
	}
	if !versionOK(defs, iface, pv.Version) {
		d := defs[iface]
		return fmt.Errorf("plugin %q provides %s version %d, but %s defines version %d", pluginID, iface, pv.Version, d.Definer, d.Version)
	}
	return nil
}

// SelectProvider makes pluginID the selected provider of the cardinality-one
// service iface (the role.<iface> setting).
func (h *Host) SelectProvider(iface, pluginID string) error {
	if err := h.checkProvider(iface, pluginID); err != nil {
		return err
	}
	if h.deps.SetSetting == nil {
		return fmt.Errorf("no settings store")
	}
	key := "role." + iface
	if err := h.deps.SetSetting(key, pluginID); err != nil {
		return err
	}
	if h.OnSettingChange != nil {
		h.OnSettingChange(key)
	}
	return nil
}
