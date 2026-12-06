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

	"github.com/hearth-project/hearth/pkg/rpc"
)

const (
	StateRunning  = "running"
	StateDisabled = "disabled"
	StateFailed   = "failed"
)

// Deps are the services the host exposes to plugin backends.
type Deps struct {
	// Sessions returns any JSON-serialisable list of chat sessions.
	Sessions func() (any, error)
	// Settings returns all stored settings.
	Settings func() map[string]any
	// SetSetting persists a setting.
	SetSetting func(key string, value any) error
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

	mu      sync.Mutex
	plugins map[string]*Plugin
	stop    chan struct{}

	// scanMu serialises scan with SetEnabled's read-modify-write of the disabled
	// list, so a poll tick can never apply a stale snapshot over a fresh toggle.
	scanMu sync.Mutex
}

func NewHost(dirs []string, dataRoot string, deps Deps) *Host {
	return &Host{dirs: dirs, dataRoot: dataRoot, deps: deps, plugins: map[string]*Plugin{}, stop: make(chan struct{})}
}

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
		add(backendPath(dir, m.Backend))
	}
	_ = filepath.WalkDir(filepath.Join(dir, "ui"), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			add(p)
		}
		return nil
	})
	return sb.String()
}

func backendPath(dir string, b *Backend) string {
	p := filepath.Join(dir, filepath.FromSlash(b.Command))
	if runtime.GOOS == "windows" && filepath.Ext(p) == "" {
		p += ".exe"
	}
	return p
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
	exe := backendPath(p.Dir, p.Manifest.Backend)
	if _, err := os.Stat(exe); err != nil {
		return fmt.Errorf("backend not built: %s", filepath.Base(exe))
	}
	dataDir := filepath.Join(h.dataRoot, p.Manifest.ID)
	_ = os.MkdirAll(dataDir, 0o755)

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
	pr := &process{cmd: cmd, done: make(chan struct{})}
	pr.peer = rpc.NewPeer(stdin, func(method string, params json.RawMessage) (any, error) {
		return h.handleHostCall(id, method, params)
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
		close(pr.done)
		h.onExit(id, pr)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	init := map[string]any{"apiVersion": APIVersion, "pluginDir": p.Dir, "dataDir": dataDir}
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

// handleHostCall serves requests that plugin backends make to the app.
func (h *Host) handleHostCall(pluginID, method string, params json.RawMessage) (any, error) {
	switch method {
	case "sessions.list":
		if h.deps.Sessions == nil {
			return nil, errors.New("unavailable")
		}
		return h.deps.Sessions()
	case "settings.get":
		var a struct{ Key string }
		_ = json.Unmarshal(params, &a)
		if h.deps.Settings == nil {
			return nil, nil
		}
		return h.deps.Settings()["plugin."+pluginID+"."+a.Key], nil
	case "log":
		var a struct{ Message string }
		_ = json.Unmarshal(params, &a)
		log.Printf("[plugin %s] %s", pluginID, a.Message)
		return nil, nil
	}
	return nil, &rpc.Error{Code: -32601, Message: "unknown host method: " + method}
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

// Call invokes a method on a plugin backend.
func (h *Host) Call(id, method string, params any) (json.RawMessage, error) {
	peer, err := h.peerFor(id)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var out json.RawMessage
	return out, peer.Call(ctx, method, params, &out)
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
