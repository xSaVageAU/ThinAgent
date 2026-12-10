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
	"github.com/thinagent-project/thinagent/pkg/rpc"
)

// handleHostCall serves requests and notifications that plugin backends make to the app.
func (h *Host) handleHostCall(ctx context.Context, pluginID, method string, params json.RawMessage) (any, error) {
	switch method {
	case "sessions.list":
		if h.deps.Sessions == nil {
			return nil, errors.New("unavailable")
		}
		return h.deps.Sessions()
	case "session.get":
		if h.deps.GetSession == nil {
			return nil, errors.New("unavailable")
		}
		var a struct{ ID string }
		_ = json.Unmarshal(params, &a)
		return h.deps.GetSession(a.ID)
	case "session.setMeta":
		if h.deps.SetSessionMeta == nil {
			return nil, errors.New("unavailable")
		}
		var a struct {
			ID    string `json:"id"`
			Key   string `json:"key"`
			Value any    `json:"value"`
		}
		if err := json.Unmarshal(params, &a); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, h.deps.SetSessionMeta(a.ID, a.Key, a.Value)
	case "projects.list":
		if h.deps.Projects == nil {
			return nil, errors.New("unavailable")
		}
		return h.deps.Projects()
	case "projects.create":
		if h.deps.CreateProject == nil {
			return nil, errors.New("unavailable")
		}
		var a struct {
			Name     string `json:"name"`
			RootPath string `json:"rootPath"`
		}
		if err := json.Unmarshal(params, &a); err != nil {
			return nil, err
		}
		return h.deps.CreateProject(a.Name, a.RootPath)
	case "chat.startRun":
		if h.deps.StartRun == nil {
			return nil, errors.New("unavailable")
		}
		var a contracts.StartRunRequest
		if err := json.Unmarshal(params, &a); err != nil {
			return nil, err
		}
		opts := &contracts.StartRunOptions{Bindings: a.Bindings, OwnerLabel: a.OwnerLabel}
		if a.Owned {
			opts.Owner = pluginID
		}
		return h.deps.StartRun(a.SessionID, a.ProjectID, a.Text, opts)
	case "chat.cancelRun":
		if h.deps.CancelRun == nil {
			return nil, errors.New("unavailable")
		}
		var a struct {
			RunID string `json:"runId"`
		}
		if err := json.Unmarshal(params, &a); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, h.deps.CancelRun(a.RunID)
	case "chat.activeRuns":
		if h.deps.ActiveRuns == nil {
			return []any{}, nil
		}
		return h.deps.ActiveRuns(), nil
	case "settings.get":
		var a struct{ Key string }
		_ = json.Unmarshal(params, &a)
		if h.deps.Settings == nil {
			return nil, nil
		}
		return h.deps.Settings()["plugin."+pluginID+"."+a.Key], nil
	case "settings.set":
		var a struct {
			Key   string `json:"key"`
			Value any    `json:"value"`
		}
		if err := json.Unmarshal(params, &a); err != nil {
			return nil, err
		}
		if strings.TrimSpace(a.Key) == "" {
			return nil, errors.New("settings.set: key required")
		}
		if h.deps.SetSetting == nil {
			return nil, errors.New("unavailable")
		}
		key := "plugin." + pluginID + "." + a.Key
		if err := h.deps.SetSetting(key, a.Value); err != nil {
			return nil, err
		}
		if h.OnSettingChange != nil {
			h.OnSettingChange(key)
		}
		return map[string]any{"ok": true}, nil
	case "secrets.get":
		var a struct{ Key string }
		_ = json.Unmarshal(params, &a)
		if h.deps.Secrets == nil {
			return nil, errors.New("secrets store unavailable")
		}
		v, ok, err := h.deps.Secrets.Get(pluginID, a.Key)
		if err != nil {
			return nil, err
		}
		return map[string]any{"value": v, "found": ok}, nil
	case "ui.emit":
		var a struct {
			Name string `json:"name"`
			Data any    `json:"data"`
		}
		if err := json.Unmarshal(params, &a); err != nil {
			return nil, err
		}
		if strings.TrimSpace(a.Name) == "" {
			return nil, errors.New("ui.emit: name required")
		}
		if h.OnEvent != nil {
			h.OnEvent(pluginID, a.Name, a.Data)
		}
		return nil, nil
	case "stream.event":
		var a struct {
			StreamID string          `json:"streamId"`
			Payload  json.RawMessage `json:"payload"`
		}
		if json.Unmarshal(params, &a) == nil && a.StreamID != "" {
			h.mu.Lock()
			cb := h.streams[a.StreamID]
			h.mu.Unlock()
			if cb != nil {
				cb(a.Payload)
			}
		}
		return nil, nil
	case "process.track":
		if h.procs == nil {
			return map[string]any{"ok": true}, nil
		}
		var a struct {
			PID   int      `json:"pid"`
			Label string   `json:"label"`
			Exe   string   `json:"exe"`
			Args  []string `json:"args"`
			Dir   string   `json:"dir"`
		}
		if err := json.Unmarshal(params, &a); err != nil {
			return nil, err
		}
		h.mu.Lock()
		p := h.plugins[pluginID]
		parent := 0
		if p != nil && p.proc != nil {
			parent = p.proc.cmd.Process.Pid
		}
		h.mu.Unlock()
		if parent == 0 {
			return nil, errors.New("plugin backend is not running")
		}
		if err := h.procs.TrackChild(parent, a.PID, procreg.Entry{
			PluginID: pluginID,
			Label:    a.Label,
			Exe:      a.Exe,
			Args:     a.Args,
			Dir:      a.Dir,
		}); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil
	case "process.untrack":
		if h.procs == nil {
			return map[string]any{"ok": true}, nil
		}
		var a struct {
			PID int `json:"pid"`
		}
		if err := json.Unmarshal(params, &a); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, h.procs.Untrack(a.PID)
	case "service.list":
		var a struct {
			Interface string `json:"interface"`
			Role      string `json:"role"` // legacy name for interface
		}
		_ = json.Unmarshal(params, &a)
		return h.ProvidersFor(firstNonEmpty(a.Interface, a.Role)), nil
	case "service.call":
		var a struct {
			Interface string          `json:"interface"`
			Role      string          `json:"role"`
			PluginID  string          `json:"pluginId"`
			Method    string          `json:"method"`
			Params    json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(params, &a); err != nil {
			return nil, err
		}
		target, err := h.serviceTarget(a.PluginID, firstNonEmpty(a.Interface, a.Role))
		if err != nil {
			return nil, err
		}
		return h.CallContext(ctx, target, a.Method, a.Params)
	case "service.stream":
		var a struct {
			Interface string          `json:"interface"`
			Role      string          `json:"role"`
			PluginID  string          `json:"pluginId"`
			Method    string          `json:"method"`
			StreamID  string          `json:"streamId"`
			Params    json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(params, &a); err != nil {
			return nil, err
		}
		target, err := h.serviceTarget(a.PluginID, firstNonEmpty(a.Interface, a.Role))
		if err != nil {
			return nil, err
		}
		callerPeer, err := h.peerFor(pluginID)
		if err != nil {
			return nil, err
		}
		unreg := h.RegisterStream(a.StreamID, func(payload json.RawMessage) {
			_ = callerPeer.Notify("stream.event", map[string]any{
				"streamId": a.StreamID,
				"payload":  payload,
			})
		})
		defer unreg()
		return h.CallContext(ctx, target, a.Method, a.Params)
	case "hook.run":
		var a struct {
			Hook    string         `json:"hook"`
			Payload map[string]any `json:"payload"`
		}
		if err := json.Unmarshal(params, &a); err != nil {
			return nil, err
		}
		res, handled, pid, err := h.RunHook(ctx, a.Hook, a.Payload)
		if err != nil {
			return nil, err
		}
		return map[string]any{"handled": handled, "pluginId": pid, "result": res}, nil
	case "plugins.status":
		userDir := ""
		if len(h.dirs) > 0 {
			userDir = h.dirs[len(h.dirs)-1]
		}
		h.mu.Lock()
		byPlugin := map[string][]Problem{}
		for _, pr := range h.reportLocked().Problems {
			byPlugin[pr.PluginID] = append(byPlugin[pr.PluginID], pr)
		}
		items := make([]map[string]any, 0, len(h.plugins))
		for _, p := range h.plugins {
			problems := byPlugin[p.Manifest.ID]
			if problems == nil {
				problems = []Problem{}
			}
			items = append(items, map[string]any{
				"id":       p.Manifest.ID,
				"name":     p.Manifest.Name,
				"dir":      p.Dir,
				"state":    p.State,
				"error":    p.Err,
				"enabled":  p.Enabled,
				"rev":      p.Rev,
				"problems": problems,
			})
		}
		h.mu.Unlock()
		sort.Slice(items, func(i, j int) bool {
			return fmt.Sprint(items[i]["id"]) < fmt.Sprint(items[j]["id"])
		})
		return map[string]any{
			"userPluginsDir": userDir,
			"plugins":        items,
		}, nil
	case "plugins.reload":
		var a struct{ ID string }
		_ = json.Unmarshal(params, &a)
		if a.ID != "" {
			go h.Reload(a.ID)
		} else {
			go h.scan()
		}
		return map[string]any{"ok": true}, nil
	case "log":
		var a struct{ Message string }
		_ = json.Unmarshal(params, &a)
		log.Printf("[plugin %s] %s", pluginID, a.Message)
		return nil, nil
	}
	return nil, &rpc.Error{Code: -32601, Message: "unknown host method: " + method}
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
