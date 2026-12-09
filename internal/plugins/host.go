package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/thinagent-project/thinagent/internal/procreg"
	"github.com/thinagent-project/thinagent/pkg/rpc"
)

const (
	StateRunning  = "running"
	StateDisabled = "disabled"
	StateFailed   = "failed"
)

// SecretStore is the per-plugin OS-protected secret store interface.
type SecretStore interface {
	Get(pluginID, key string) (string, bool, error)
	Set(pluginID, key, value string) error
	Has(pluginID, key string) bool
}

// Deps are the services the host exposes to plugin backends.
type Deps struct {
	// Sessions returns any JSON-serialisable list of chat sessions.
	Sessions func() (any, error)
	// GetSession returns a single session by ID.
	GetSession func(id string) (any, error)
	// SetSessionMeta persists one metadata key on a session (used for frozen prompt snapshots, etc.).
	SetSessionMeta func(id, key string, val any) error
	// Projects returns the list of projects.
	Projects func() (any, error)
	// CreateProject creates a new workspace project.
	CreateProject func(name, rootPath string) (any, error)
	// StartRun starts an async chat run (creating a session when sessionID is empty).
	StartRun func(sessionID, projectID, text string) (any, error)
	// CancelRun cancels an active run by ID.
	CancelRun func(runID string) error
	// ActiveRuns returns the list of currently streaming runs.
	ActiveRuns func() any
	// Settings returns all stored settings.
	Settings func() map[string]any
	// SetSetting persists a setting.
	SetSetting func(key string, value any) error
	// ApplySettings atomically replaces all settings (used by profiles).
	ApplySettings func(data map[string]any) error
	// Secrets stores per-plugin API keys / credentials securely.
	Secrets SecretStore
}

// Plugin is one discovered plugin and its runtime state.
type Plugin struct {
	Manifest Manifest
	Dir      string
	State    string
	Err      string
	Rev      int // bumped on every (re)start; the frontend reloads UI when it changes
	Enabled  bool

	sig  string
	proc *process
}

type process struct {
	cmd  *exec.Cmd
	peer *rpc.Peer
	done chan struct{}
}

type Host struct {
	dirs     []string
	dataRoot string
	deps     Deps
	// OnChange is called (from any goroutine) when plugin state changes.
	OnChange func()
	// OnEvent is called (from any goroutine) when a backend emits a UI event via "ui.emit".
	OnEvent func(pluginID, name string, data any)

	mu      sync.Mutex
	plugins map[string]*Plugin
	streams map[string]func(json.RawMessage)
	stop    chan struct{}
	procs   *procreg.Registry

	// scanMu serialises scan with SetEnabled's read-modify-write of the disabled
	// list, so a poll tick can never apply a stale snapshot over a fresh toggle.
	scanMu sync.Mutex
}

func NewHost(dirs []string, dataRoot string, deps Deps) *Host {
	return &Host{
		dirs:     dirs,
		dataRoot: dataRoot,
		deps:     deps,
		plugins:  map[string]*Plugin{},
		streams:  map[string]func(json.RawMessage){},
		stop:     make(chan struct{}),
	}
}

// SetProcessRegistry records backend PIDs so a later launch can stop orphans
// left by a crash. Call it before Start.
func (h *Host) SetProcessRegistry(reg *procreg.Registry) { h.procs = reg }

// Start performs the first scan and begins watching for changes.
func (h *Host) Start() {
	h.scan()
	go func() {
		t := time.NewTicker(700 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				h.scan()
			case <-h.stop:
				return
			}
		}
	}()
}

func (h *Host) Stop() {
	close(h.stop)
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, p := range h.plugins {
		h.stopProc(p)
	}
}

func (h *Host) changed() {
	if h.OnChange != nil {
		h.OnChange()
	}
}

// disabledSet reads "plugins.disabled". The store hands back whatever was last
// written: []string for in-process writes, []any after a reload from disk.
func (h *Host) disabledSet() map[string]bool {
	out := map[string]bool{}
	if h.deps.Settings == nil {
		return out
	}
	switch l := h.deps.Settings()["plugins.disabled"].(type) {
	case []string:
		for _, s := range l {
			out[s] = true
		}
	case []any:
		for _, v := range l {
			if s, ok := v.(string); ok {
				out[s] = true
			}
		}
	}
	return out
}

// scan reconciles the plugin dirs with running state.
func (h *Host) scan() {
	h.scanMu.Lock()
	defer h.scanMu.Unlock()
	h.scanLocked()
}

// scanLocked must be called with scanMu held.
func (h *Host) scanLocked() {
	found := map[string]string{} // id -> dir
	errs := map[string]error{}
	for _, d := range h.dirs {
		entries, err := os.ReadDir(d)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			dir := filepath.Join(d, e.Name())
			if _, err := os.Stat(filepath.Join(dir, "plugin.json")); err != nil {
				continue
			}
			m, err := loadManifest(dir)
			id := m.ID
			if err != nil {
				id = "invalid:" + e.Name()
				errs[id] = err
			}
			if _, dup := found[id]; dup {
				continue // first dir wins
			}
			found[id] = dir
		}
	}

	disabled := h.disabledSet()
	changed := false
	h.mu.Lock()
	for id, dir := range found {
		sig := signature(dir)
		p, ok := h.plugins[id]
		if ok && p.sig == sig && p.Enabled == !disabled[id] {
			continue
		}
		if !ok {
			p = &Plugin{}
			h.plugins[id] = p
		}
		h.stopProc(p)
		p.Dir, p.sig, p.Enabled = dir, sig, !disabled[id]
		p.Rev++
		if err := errs[id]; err != nil {
			p.Manifest = Manifest{ID: id, Name: filepath.Base(dir)}
			p.State, p.Err = StateFailed, err.Error()
		} else {
			p.Manifest, _ = loadManifest(dir)
			h.startLocked(p)
		}
		changed = true
	}
	for id, p := range h.plugins {
		if _, ok := found[id]; !ok {
			h.stopProc(p)
			delete(h.plugins, id)
			changed = true
		}
	}
	h.mu.Unlock()
	if changed {
		h.changed()
	}
}

// signature fingerprints the files whose change should reload the plugin.
func signature(dir string) string {
	var sb strings.Builder
	add := func(path string) {
		if fi, err := os.Stat(path); err == nil {
			fmt.Fprintf(&sb, "%s:%d:%d;", path, fi.ModTime().UnixNano(), fi.Size())
		}
	}
	add(filepath.Join(dir, "plugin.json"))
	if m, err := loadManifest(dir); err == nil && m.Backend != nil {
		if p, isRel := resolveBackend(dir, m.Backend); isRel {
			add(p)
		}
		// Watch relative script args (e.g. ["main.py"] or ["index.js"]) for hot reload.
		for _, arg := range m.Backend.Args {
			if !strings.HasPrefix(arg, "-") && !filepath.IsAbs(arg) {
				cand := filepath.Join(dir, filepath.FromSlash(arg))
				if fi, serr := os.Stat(cand); serr == nil && !fi.IsDir() {
					add(cand)
				}
			}
		}
	}
	_ = filepath.WalkDir(filepath.Join(dir, "ui"), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			add(p)
		}
		return nil
	})
	return sb.String()
}

// resolveBackend resolves Backend.Command. Bare names without a path separator
// (e.g. "node", "python") are looked up on PATH; relative paths resolve inside dir.
func resolveBackend(dir string, b *Backend) (exe string, isRel bool) {
	if !strings.ContainsAny(b.Command, `/\`) {
		if found, err := exec.LookPath(b.Command); err == nil {
			return found, false
		}
	}
	p := filepath.Join(dir, filepath.FromSlash(b.Command))
	if runtime.GOOS == "windows" && filepath.Ext(p) == "" {
		p += ".exe"
	}
	return p, true
}

// startLocked must be called with h.mu held.
func (h *Host) startLocked(p *Plugin) {
	p.Err = ""
	if !p.Enabled {
		p.State = StateDisabled
		return
	}
	if p.Manifest.Backend != nil {
		if err := h.spawn(p); err != nil {
			p.State, p.Err = StateFailed, err.Error()
			return
		}
	}
	p.State = StateRunning
}

func (h *Host) spawn(p *Plugin) error {
	exe, isRel := resolveBackend(p.Dir, p.Manifest.Backend)
	if isRel {
		if _, err := os.Stat(exe); err != nil {
			return fmt.Errorf("backend not built: %s", filepath.Base(exe))
		}
	}
	dataDir := filepath.Join(h.dataRoot, p.Manifest.ID)
	cacheDir := filepath.Join(dataDir, "cache")
	_ = os.MkdirAll(dataDir, 0o755)
	_ = os.MkdirAll(cacheDir, 0o755)

	cmd := exec.Command(exe, p.Manifest.Backend.Args...)
	cmd.Dir = p.Dir
	hideWindow(cmd)
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	stderr, _ := cmd.StderrPipe()
	if err := cmd.Start(); err != nil {
		return err
	}
	id := p.Manifest.ID
	if h.procs != nil {
		if err := h.procs.Track(cmd.Process.Pid, procreg.Entry{
			PluginID: id,
			Exe:      cmd.Path,
			Args:     p.Manifest.Backend.Args,
			Dir:      p.Dir,
		}); err != nil {
			log.Printf("[plugin %s] track process: %v", id, err)
		}
	}
	pr := &process{cmd: cmd, done: make(chan struct{})}
	pr.peer = rpc.NewPeer(stdin, func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		return h.handleHostCall(ctx, id, method, params)
	})
	go func() { // plugin logs
		b := make([]byte, 4096)
		for {
			n, err := stderr.Read(b)
			if n > 0 {
				log.Printf("[plugin %s] %s", id, strings.TrimRight(string(b[:n]), "\r\n"))
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		_ = pr.peer.Serve(stdout)
		_ = cmd.Wait()
		if h.procs != nil {
			if err := h.procs.Untrack(cmd.Process.Pid); err != nil {
				log.Printf("[plugin %s] untrack process: %v", id, err)
			}
		}
		close(pr.done)
		h.onExit(id, pr)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	init := map[string]any{"apiVersion": APIVersion, "pluginDir": p.Dir, "dataDir": dataDir, "cacheDir": cacheDir}
	if err := pr.peer.Call(ctx, "initialize", init, nil); err != nil {
		_ = cmd.Process.Kill()
		return fmt.Errorf("initialize: %w", err)
	}
	p.proc = pr
	return nil
}

// onExit marks a plugin failed when its process dies unexpectedly.
func (h *Host) onExit(id string, pr *process) {
	h.mu.Lock()
	p, ok := h.plugins[id]
	if !ok || p.proc != pr {
		h.mu.Unlock()
		return // intentionally stopped or replaced
	}
	p.proc = nil
	p.State, p.Err = StateFailed, "backend process exited"
	p.Rev++
	h.mu.Unlock()
	h.changed()
}

// stopProc must be called with h.mu held.
func (h *Host) stopProc(p *Plugin) {
	pr := p.proc
	if pr == nil {
		return
	}
	p.proc = nil
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	_ = pr.peer.Call(ctx, "shutdown", nil, nil)
	cancel()
	select {
	case <-pr.done:
	case <-time.After(time.Second):
		_ = pr.cmd.Process.Kill()
		<-pr.done
	}
}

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
		var a struct {
			SessionID string `json:"sessionId"`
			ProjectID string `json:"projectId"`
			Text      string `json:"text"`
		}
		if err := json.Unmarshal(params, &a); err != nil {
			return nil, err
		}
		return h.deps.StartRun(a.SessionID, a.ProjectID, a.Text)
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
	case "settings.export":
		if h.deps.Settings == nil {
			return map[string]any{}, nil
		}
		return h.deps.Settings(), nil
	case "settings.apply":
		if h.deps.ApplySettings == nil {
			return nil, errors.New("unavailable")
		}
		var a struct {
			Data map[string]any `json:"data"`
		}
		if err := json.Unmarshal(params, &a); err != nil {
			return nil, err
		}
		if err := h.deps.ApplySettings(a.Data); err != nil {
			return nil, err
		}
		go h.scan()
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
		var a struct{ Role string }
		_ = json.Unmarshal(params, &a)
		return h.ProvidersFor(a.Role), nil
	case "service.call":
		var a struct {
			Role     string          `json:"role"`
			PluginID string          `json:"pluginId"`
			Method   string          `json:"method"`
			Params   json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(params, &a); err != nil {
			return nil, err
		}
		target := a.PluginID
		if target == "" {
			var ok bool
			target, ok = h.ActiveProvider(a.Role)
			if !ok {
				return nil, fmt.Errorf("no provider for role %q", a.Role)
			}
		}
		return h.CallContext(ctx, target, a.Method, a.Params)
	case "service.stream":
		var a struct {
			Role     string          `json:"role"`
			PluginID string          `json:"pluginId"`
			Method   string          `json:"method"`
			StreamID string          `json:"streamId"`
			Params   json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(params, &a); err != nil {
			return nil, err
		}
		target := a.PluginID
		if target == "" {
			var ok bool
			target, ok = h.ActiveProvider(a.Role)
			if !ok {
				return nil, fmt.Errorf("no provider for role %q", a.Role)
			}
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
		items := make([]map[string]any, 0, len(h.plugins))
		for _, p := range h.plugins {
			items = append(items, map[string]any{
				"id":      p.Manifest.ID,
				"name":    p.Manifest.Name,
				"dir":     p.Dir,
				"state":   p.State,
				"error":   p.Err,
				"enabled": p.Enabled,
				"rev":     p.Rev,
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

// ---- Streaming, Event Bus, Role Registry, Hook Pipeline ----

// RegisterStream routes incoming "stream.event" notifications for streamID to fn.
func (h *Host) RegisterStream(streamID string, fn func(json.RawMessage)) func() {
	h.mu.Lock()
	h.streams[streamID] = fn
	h.mu.Unlock()
	return func() {
		h.mu.Lock()
		delete(h.streams, streamID)
		h.mu.Unlock()
	}
}

// Emit pushes an event notification to all running plugins subscribed to topic (or "*").
func (h *Host) Emit(topic string, payload any) {
	h.mu.Lock()
	var targets []*rpc.Peer
	for _, p := range h.plugins {
		if p.State != StateRunning || p.proc == nil {
			continue
		}
		for _, sub := range p.Manifest.Contributes.Events {
			if sub == topic || sub == "*" {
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

// RoleProvider describes a running plugin providing a named role.
type RoleProvider struct {
	PluginID    string `json:"pluginId"`
	Name        string `json:"name"`
	Role        string `json:"role"`
	Default     bool   `json:"default"`
	Description string `json:"description,omitempty"`
}

// ProvidersFor returns all running plugins providing role (defaults first, then by plugin ID).
func (h *Host) ProvidersFor(role string) []RoleProvider {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := []RoleProvider{}
	for _, p := range h.plugins {
		if p.State != StateRunning || p.proc == nil {
			continue
		}
		for _, r := range p.Manifest.Contributes.Roles {
			if r.Role == role {
				out = append(out, RoleProvider{
					PluginID:    p.Manifest.ID,
					Name:        p.Manifest.Name,
					Role:        r.Role,
					Default:     r.Default,
					Description: r.Description,
				})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Default != out[j].Default {
			return out[i].Default
		}
		return out[i].PluginID < out[j].PluginID
	})
	return out
}

// ActiveProvider resolves the selected plugin for a single-owner role.
// Checks settings["role.<role>"], falling back to the default or first running provider.
func (h *Host) ActiveProvider(role string) (string, bool) {
	providers := h.ProvidersFor(role)
	if len(providers) == 0 {
		return "", false
	}
	if h.deps.Settings != nil {
		if sel, ok := h.deps.Settings()["role."+role].(string); ok && sel != "" {
			for _, p := range providers {
				if p.PluginID == sel {
					return p.PluginID, true
				}
			}
		}
	}
	return providers[0].PluginID, true
}

// CallRoleStream invokes method on the active provider for role, forwarding stream events to onChunk.
func (h *Host) CallRoleStream(ctx context.Context, role, method, streamID string, params any, onChunk func(json.RawMessage)) (json.RawMessage, error) {
	pid, ok := h.ActiveProvider(role)
	if !ok {
		return nil, fmt.Errorf("no provider for role %q", role)
	}
	if streamID != "" && onChunk != nil {
		unreg := h.RegisterStream(streamID, onChunk)
		defer unreg()
	}
	return h.CallContext(ctx, pid, method, params)
}

// RunHook executes all running plugins registered for hook in ascending priority order.
// A plugin may transform payload ({payload: ...}) or short-circuit ({handled: true, result: ...}).
func (h *Host) RunHook(ctx context.Context, hook string, payload map[string]any) (result map[string]any, handled bool, pluginID string, err error) {
	type entry struct {
		pluginID string
		priority int
	}
	h.mu.Lock()
	var list []entry
	for _, p := range h.plugins {
		if p.State != StateRunning || p.proc == nil {
			continue
		}
		for _, hk := range p.Manifest.Contributes.Hooks {
			if hk.Hook == hook {
				list = append(list, entry{pluginID: p.Manifest.ID, priority: hk.Priority})
			}
		}
	}
	h.mu.Unlock()
	sort.Slice(list, func(i, j int) bool {
		if list[i].priority != list[j].priority {
			return list[i].priority < list[j].priority
		}
		return list[i].pluginID < list[j].pluginID
	})

	cur := payload
	for _, e := range list {
		raw, cerr := h.CallContext(ctx, e.pluginID, "hook.run", map[string]any{
			"hook":    hook,
			"payload": cur,
		})
		if cerr != nil {
			return nil, false, e.pluginID, cerr
		}
		var resp struct {
			Handled bool           `json:"handled"`
			Result  map[string]any `json:"result"`
			Payload map[string]any `json:"payload"`
		}
		if len(raw) > 0 && json.Unmarshal(raw, &resp) == nil {
			if resp.Handled {
				return resp.Result, true, e.pluginID, nil
			}
			if resp.Payload != nil {
				cur = resp.Payload
			}
		}
	}
	return cur, false, "", nil
}

// ---- queries used by the Wails service and chat ----

type Info struct {
	Manifest Manifest `json:"manifest"`
	State    string   `json:"state"`
	Error    string   `json:"error"`
	Rev      int      `json:"rev"`
	Enabled  bool     `json:"enabled"`
}

func (h *Host) List() []Info {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]Info, 0, len(h.plugins))
	for _, p := range h.plugins {
		out = append(out, Info{p.Manifest, p.State, p.Err, p.Rev, p.Enabled})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Manifest.Name < out[j].Manifest.Name })
	return out
}

func (h *Host) peerFor(id string) (*rpc.Peer, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	p, ok := h.plugins[id]
	if !ok || p.proc == nil {
		return nil, fmt.Errorf("plugin %q has no running backend", id)
	}
	return p.proc.peer, nil
}

// CallContext invokes a method on a plugin backend using the caller's context.
func (h *Host) CallContext(ctx context.Context, id, method string, params any) (json.RawMessage, error) {
	peer, err := h.peerFor(id)
	if err != nil {
		return nil, err
	}
	var out json.RawMessage
	return out, peer.Call(ctx, method, params, &out)
}

// Call invokes a method on a plugin backend with a default 30s timeout.
func (h *Host) Call(id, method string, params any) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return h.CallContext(ctx, id, method, params)
}

// Reload forces a restart of one plugin.
func (h *Host) Reload(id string) {
	h.mu.Lock()
	if p, ok := h.plugins[id]; ok {
		h.stopProc(p)
		p.Rev++
		if m, err := loadManifest(p.Dir); err == nil {
			p.Manifest = m
			h.startLocked(p)
		} else {
			p.State, p.Err = StateFailed, err.Error()
		}
	}
	h.mu.Unlock()
	h.changed()
}

type CommandInfo struct {
	Command
	Plugin string `json:"plugin"`
}

// ToolGroup lists tools exposed by one running tools.provider plugin.
type ToolGroup struct {
	PluginID   string     `json:"pluginId"`
	PluginName string     `json:"pluginName"`
	Tools      []ToolInfo `json:"tools"`
}

type ToolInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// Tools queries all running tools.provider plugins for their declared tools.
func (h *Host) Tools() []ToolGroup {
	providers := h.ProvidersFor("tools.provider")
	out := make([]ToolGroup, 0, len(providers))
	for _, p := range providers {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		raw, err := h.CallContext(ctx, p.PluginID, "tools.list", map[string]any{})
		cancel()
		if err != nil {
			continue
		}
		var res struct {
			Tools []struct {
				Function struct {
					Name        string `json:"name"`
					Description string `json:"description"`
				} `json:"function"`
			} `json:"tools"`
		}
		if json.Unmarshal(raw, &res) != nil {
			continue
		}
		grp := ToolGroup{
			PluginID:   p.PluginID,
			PluginName: p.Name,
			Tools:      make([]ToolInfo, 0, len(res.Tools)),
		}
		for _, t := range res.Tools {
			if t.Function.Name != "" {
				grp.Tools = append(grp.Tools, ToolInfo{
					Name:        t.Function.Name,
					Description: t.Function.Description,
				})
			}
		}
		out = append(out, grp)
	}
	return out
}

func (h *Host) Commands() []CommandInfo {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := []CommandInfo{}
	for _, p := range h.plugins {
		if p.State != StateRunning || p.proc == nil {
			continue
		}
		for _, c := range p.Manifest.Contributes.Commands {
			out = append(out, CommandInfo{c, p.Manifest.ID})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// RunCommand implements chat.CommandRunner. found is false when no plugin
// provides the command, so the caller can fall back to the normal responder.
func (h *Host) RunCommand(name, args, sessionID string) (text, pluginID string, found bool, err error) {
	for _, c := range h.Commands() {
		if !strings.EqualFold(c.Name, name) {
			continue
		}
		raw, err := h.Call(c.Plugin, "command.run", map[string]string{"command": c.Name, "args": args, "sessionId": sessionID})
		if err != nil {
			return "", c.Plugin, true, err
		}
		var res struct{ Text string }
		if err := json.Unmarshal(raw, &res); err != nil {
			return "", c.Plugin, true, err
		}
		return res.Text, c.Plugin, true, nil
	}
	return "", "", false, nil
}

// SetEnabled persists the enabled flag and applies it.
func (h *Host) SetEnabled(id string, enabled bool) error {
	h.scanMu.Lock()
	defer h.scanMu.Unlock()
	set := h.disabledSet()
	if enabled {
		delete(set, id)
	} else {
		set[id] = true
	}
	list := make([]string, 0, len(set))
	for k := range set {
		list = append(list, k)
	}
	sort.Strings(list)
	if h.deps.SetSetting == nil {
		return errors.New("no settings store")
	}
	if err := h.deps.SetSetting("plugins.disabled", list); err != nil {
		return err
	}
	h.scanLocked()
	return nil
}

// SetSecret persists a secret scoped to pluginID.
func (h *Host) SetSecret(pluginID, key, value string) error {
	if h.deps.Secrets == nil {
		return errors.New("secrets store unavailable")
	}
	return h.deps.Secrets.Set(pluginID, key, value)
}

// HasSecret reports whether a secret is set for pluginID without returning its value.
func (h *Host) HasSecret(pluginID, key string) bool {
	if h.deps.Secrets == nil {
		return false
	}
	return h.deps.Secrets.Has(pluginID, key)
}

func (h *Host) stateFile(pluginID string) string {
	return filepath.Join(h.dataRoot, filepath.Base(pluginID), "state.json")
}

// GetState reads one key from a plugin's lightweight state.json store (used by UI-only api.storage).
func (h *Host) GetState(pluginID, key string) (any, error) {
	if !idRe.MatchString(pluginID) {
		return nil, fmt.Errorf("invalid plugin id %q", pluginID)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	b, err := os.ReadFile(h.stateFile(pluginID))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, nil
	}
	return m[key], nil
}

// SetState writes (or deletes when value is nil) one key in a plugin's state.json store.
func (h *Host) SetState(pluginID, key string, value any) error {
	if !idRe.MatchString(pluginID) {
		return fmt.Errorf("invalid plugin id %q", pluginID)
	}
	if strings.TrimSpace(key) == "" {
		return errors.New("empty key")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	p := h.stateFile(pluginID)
	m := map[string]any{}
	if b, err := os.ReadFile(p); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	if value == nil {
		delete(m, key)
	} else {
		m[key] = value
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}
