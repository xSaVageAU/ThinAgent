package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"

	"github.com/thinagent-project/thinagent/internal/procreg"
	"github.com/thinagent-project/thinagent/pkg/contracts"
)

type none struct{}

// registerHostOperations registers the operations of the host itself: settings,
// secrets, reaching other plugins, and agents. UseChat adds chats and projects.
func (h *Host) registerHostOperations() {
	// ---- Settings ----
	h.handle("settings.all", "Read every setting", typed(func(_ context.Context, _ string, _ none) (any, error) {
		return h.settings(), nil
	}))
	type keyValue struct {
		Key   string `json:"key"`
		Value any    `json:"value"`
	}
	h.handle("settings.put", "Change any setting, by its full key", typed(func(_ context.Context, caller string, a keyValue) (any, error) {
		return done(h.putSetting(a.Key, a.Value, caller != ""))
	}))
	h.handle("settings.get", "Read one of the calling plugin's settings", typed(func(_ context.Context, caller string, a keyValue) (any, error) {
		return h.settings()["plugin."+caller+"."+a.Key], nil
	}))
	h.handle("settings.set", "Change one of the calling plugin's settings", typed(func(_ context.Context, caller string, a keyValue) (any, error) {
		if strings.TrimSpace(a.Key) == "" {
			return nil, errors.New("settings.set: key required")
		}
		return done(h.putSetting("plugin."+caller+"."+a.Key, a.Value, true))
	}))

	// ---- Secrets ----
	// Only the plugin a secret belongs to can read it. A plugin that overrides
	// secrets.get is the exception: it is the vault.
	type secret struct {
		PluginID string `json:"pluginId"`
		Key      string `json:"key"`
		Value    string `json:"value"`
	}
	h.handle("secrets.get", "Read one of the calling plugin's secrets", typed(func(_ context.Context, caller string, a secret) (any, error) {
		if h.deps.Secrets == nil {
			return nil, errors.New("secrets store unavailable")
		}
		v, ok, err := h.deps.Secrets.Get(caller, a.Key)
		if err != nil {
			return nil, err
		}
		return map[string]any{"value": v, "found": ok}, nil
	}))
	owner := func(caller string, a secret) string { return firstNonEmpty(a.PluginID, caller) }
	h.handle("secrets.set", "Save or clear a plugin's secret", typed(func(_ context.Context, caller string, a secret) (any, error) {
		if h.deps.Secrets == nil {
			return nil, errors.New("secrets store unavailable")
		}
		return done(h.deps.Secrets.Set(owner(caller, a), a.Key, a.Value))
	}))
	h.handle("secrets.has", "Check whether a plugin's secret is set, without reading it", typed(func(_ context.Context, caller string, a secret) (any, error) {
		return h.deps.Secrets != nil && h.deps.Secrets.Has(owner(caller, a), a.Key), nil
	}))

	// ---- Small per-plugin store (api.storage) ----
	h.handle("state.get", "Read a value the calling plugin's UI stored", typed(func(_ context.Context, caller string, a keyValue) (any, error) {
		return h.GetState(caller, a.Key)
	}))
	h.handle("state.set", "Store a value for the calling plugin's UI", typed(func(_ context.Context, caller string, a keyValue) (any, error) {
		return done(h.SetState(caller, a.Key, a.Value))
	}))

	// ---- Agents ----
	h.handle("agents.list", "List the agents, and the default one of each tab", typed(func(_ context.Context, _ string, _ none) (any, error) {
		return h.Agents(), nil
	}))
	h.handle("agents.save", "Create or change an agent", typed(func(_ context.Context, _ string, a contracts.Agent) (any, error) {
		return h.saveAgent(a)
	}))
	type agentID struct {
		ID  string `json:"id"`
		Tab string `json:"tab"`
	}
	h.handle("agents.delete", "Delete the user's agent, or undo their changes to a built-in one", typed(func(_ context.Context, _ string, a agentID) (any, error) {
		return done(h.deleteAgent(a.ID))
	}))
	h.handle("agents.setDefault", "Choose the default agent of a tab", typed(func(_ context.Context, _ string, a agentID) (any, error) {
		return done(h.setDefaultAgent(a.Tab, a.ID))
	}))

	// ---- Reaching other plugins ----
	type target struct {
		Interface string          `json:"interface"`
		Role      string          `json:"role"` // older name for interface
		PluginID  string          `json:"pluginId"`
		Method    string          `json:"method"`
		StreamID  string          `json:"streamId"`
		Params    json.RawMessage `json:"params"`
	}
	resolve := func(a target) (string, error) { return h.serviceTarget(a.PluginID, firstNonEmpty(a.Interface, a.Role)) }
	h.handle("service.list", "List the plugins that provide an interface", typed(func(_ context.Context, _ string, a target) (any, error) {
		return h.ProvidersFor(firstNonEmpty(a.Interface, a.Role)), nil
	}))
	h.handle("service.active", "Tell which plugin provides a one-provider interface", typed(func(_ context.Context, _ string, a target) (any, error) {
		id, _ := h.ActiveProvider(firstNonEmpty(a.Interface, a.Role))
		return id, nil
	}))
	h.handle("service.call", "Call another plugin's service", typed(func(ctx context.Context, _ string, a target) (any, error) {
		id, err := resolve(a)
		if err != nil {
			return nil, err
		}
		return h.CallContext(ctx, id, a.Method, a.Params)
	}))
	h.handle("service.stream", "Call another plugin's service and stream what it sends", typed(func(ctx context.Context, caller string, a target) (any, error) {
		id, err := resolve(a)
		if err != nil {
			return nil, err
		}
		peer, err := h.peerFor(caller)
		if err != nil {
			return nil, err
		}
		unregister := h.RegisterStream(a.StreamID, func(payload json.RawMessage) {
			_ = peer.Notify("stream.event", map[string]any{"streamId": a.StreamID, "payload": payload})
		})
		defer unregister()
		return h.CallContext(ctx, id, a.Method, a.Params)
	}))
	h.handle("service.select", "Choose the provider of a one-provider interface", typed(func(_ context.Context, _ string, a target) (any, error) {
		return done(h.SelectProvider(firstNonEmpty(a.Interface, a.Role), a.PluginID))
	}))
	h.handle("hook.run", "Run a hook", typed(func(ctx context.Context, _ string, a struct {
		Hook    string         `json:"hook"`
		Payload map[string]any `json:"payload"`
		Skip    []string       `json:"skip"`
	}) (any, error) {
		res, handled, pid, err := h.runHook(ctx, a.Hook, a.Payload, a.Skip)
		if err != nil {
			return nil, err
		}
		return map[string]any{"handled": handled, "pluginId": pid, "result": res}, nil
	}))
	h.handle("ui.emit", "Send an event to the calling plugin's UI", typed(func(_ context.Context, caller string, a struct {
		Name string `json:"name"`
		Data any    `json:"data"`
	}) (any, error) {
		if strings.TrimSpace(a.Name) == "" {
			return nil, errors.New("ui.emit: name required")
		}
		if h.OnEvent != nil {
			h.OnEvent(caller, a.Name, a.Data)
		}
		return nil, nil
	}))

	// ---- The plugin host ----
	h.handleFixed("stream.event", "Deliver a piece of a stream", typed(func(_ context.Context, _ string, a struct {
		StreamID string          `json:"streamId"`
		Payload  json.RawMessage `json:"payload"`
	}) (any, error) {
		h.mu.Lock()
		cb := h.streams[a.StreamID]
		h.mu.Unlock()
		if cb != nil {
			cb(a.Payload)
		}
		return nil, nil
	}))
	h.handleFixed("process.track", "Record a process the plugin started, to clean up after a crash", typed(h.trackProcess))
	h.handleFixed("process.untrack", "Forget a process that ended", typed(func(_ context.Context, _ string, a struct {
		PID int `json:"pid"`
	}) (any, error) {
		if h.procs == nil {
			return done(nil)
		}
		return done(h.procs.Untrack(a.PID))
	}))
	h.handleFixed("plugins.status", "List the plugins, their state, and their problems", typed(func(_ context.Context, _ string, _ none) (any, error) {
		return h.status(), nil
	}))
	h.handleFixed("plugins.reload", "Restart a plugin, or look for changes", typed(func(_ context.Context, _ string, a struct {
		ID string `json:"id"`
	}) (any, error) {
		if a.ID != "" {
			go h.Reload(a.ID)
		} else {
			go h.scan()
		}
		return done(nil)
	}))
	h.handleFixed("core.operations", "List what core can do and who overrides it", typed(func(_ context.Context, _ string, _ none) (any, error) {
		return h.Operations(), nil
	}))
	h.handleFixed("log", "Write to the app's log", typed(func(_ context.Context, caller string, a struct {
		Message string `json:"message"`
	}) (any, error) {
		log.Printf("[plugin %s] %s", caller, a.Message)
		return nil, nil
	}))
}

func (h *Host) settings() map[string]any {
	if h.deps.Settings == nil {
		return map[string]any{}
	}
	return h.deps.Settings()
}

// putSetting stores a setting; announce tells the frontend, which does not need
// to hear about its own changes.
func (h *Host) putSetting(key string, value any, announce bool) error {
	if h.deps.SetSetting == nil {
		return errors.New("no settings store")
	}
	if err := h.deps.SetSetting(key, value); err != nil {
		return err
	}
	if announce && h.OnSettingChange != nil {
		h.OnSettingChange(key)
	}
	return nil
}

type trackParams struct {
	PID   int      `json:"pid"`
	Label string   `json:"label"`
	Exe   string   `json:"exe"`
	Args  []string `json:"args"`
	Dir   string   `json:"dir"`
}

func (h *Host) trackProcess(_ context.Context, caller string, a trackParams) (any, error) {
	if h.procs == nil {
		return done(nil)
	}
	h.mu.Lock()
	parent := 0
	if p := h.plugins[caller]; p != nil && p.proc != nil {
		parent = p.proc.pid
	}
	h.mu.Unlock()
	if parent == 0 {
		return nil, errors.New("plugin backend is not running")
	}
	return done(h.procs.TrackChild(parent, a.PID, procreg.Entry{
		PluginID: caller, Label: a.Label, Exe: a.Exe, Args: a.Args, Dir: a.Dir,
	}))
}

// status is the plugin inventory for plugins.status.
func (h *Host) status() map[string]any {
	h.mu.Lock()
	defer h.mu.Unlock()
	problems := map[string][]Problem{}
	for _, pr := range h.reportLocked().Problems {
		problems[pr.PluginID] = append(problems[pr.PluginID], pr)
	}
	items := make([]map[string]any, 0, len(h.plugins))
	for _, p := range h.plugins {
		list := problems[p.Manifest.ID]
		if list == nil {
			list = []Problem{}
		}
		items = append(items, map[string]any{
			"id": p.Manifest.ID, "name": p.Manifest.Name, "core": p.Core, "dir": p.Dir,
			"state": p.State, "error": p.Err, "enabled": p.Enabled, "replacedBy": p.ReplacedBy,
			"rev": p.Rev, "problems": list,
		})
	}
	sort.Slice(items, func(i, j int) bool { return fmt.Sprint(items[i]["id"]) < fmt.Sprint(items[j]["id"]) })
	return map[string]any{"userPluginsDir": h.UserPluginsDir(), "plugins": items}
}

// UserPluginsDir is the folder third-party plugins are added to.
func (h *Host) UserPluginsDir() string {
	if len(h.dirs) == 0 {
		return ""
	}
	return h.dirs[len(h.dirs)-1]
}

// serviceTarget is pluginID when given, else the selected provider of iface.
func (h *Host) serviceTarget(pluginID, iface string) (string, error) {
	if pluginID != "" {
		return pluginID, nil
	}
	return h.resolveOne(iface)
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
