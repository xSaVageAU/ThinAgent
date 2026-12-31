package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/thinagent-project/thinagent/internal/procreg"
	"github.com/thinagent-project/thinagent/pkg/rpc"
	"github.com/thinagent-project/thinagent/pkg/sdk"
)

const (
	StateRunning  = "running"
	StateDisabled = "disabled"
	StateFailed   = "failed"
	StateStarting = "starting"
	StateReplaced = "replaced" // another plugin stands in for it
)

// SecretStore is the per-plugin OS-protected secret store interface.
type SecretStore interface {
	Get(pluginID, key string) (string, bool, error)
	Set(pluginID, key, value string) error
	Has(pluginID, key string) bool
}

// Deps are the services the host itself needs before any plugin runs. They are
// used directly, never through an override, so that a plugin cannot keep the
// host from finding out that it was turned off.
type Deps struct {
	// Settings returns all stored settings.
	Settings func() map[string]any
	// SetSetting persists a setting.
	SetSetting func(key string, value any) error
	// Secrets stores per-plugin API keys / credentials securely.
	Secrets SecretStore
}

// Plugin is one discovered plugin and its runtime state.
type Plugin struct {
	Manifest Manifest
	Core     bool   // compiled into the app
	Dir      string // plugin folder; empty for a core plugin
	State    string
	Err      string
	Rev      int // bumped on every (re)start; the frontend reloads UI when it changes
	Enabled  bool
	// ReplacedBy is the running plugin that stands in for this one (StateReplaced).
	ReplacedBy string

	files   fs.FS
	backend *sdk.Plugin // core plugins only
	sig     string
	proc    *process
}

// process is a live connection to a plugin backend: a child process, or a core
// plugin served over an in-memory pipe.
type process struct {
	peer *rpc.Peer
	done chan struct{} // closed when the backend has ended
	kill func()
	pid  int // whose children the backend's processes are
}

// Host runs plugins and connects them to core and to each other.
type Host struct {
	dirs     []string
	core     []sdk.Core
	dataRoot string
	deps     Deps
	// SafeMode leaves third-party plugins off, whatever the settings say. Set it
	// before Start.
	SafeMode bool
	// OnChange is called (from any goroutine) when plugin state changes.
	OnChange func()
	// OnEvent is called (from any goroutine) when a backend emits a UI event via "ui.emit".
	OnEvent func(pluginID, name string, data any)
	// OnSettingChange is called when the host changes a setting (a backend's
	// settings.set, or SelectProvider), so the frontend can reload settings.
	OnSettingChange func(key string)

	// lifeMu serialises everything that starts, stops, enables, or removes
	// plugins. Take it before mu, never while holding mu.
	lifeMu sync.Mutex

	// mu guards the maps and the Plugin fields. It is never held while waiting for
	// a plugin: streaming replies need it for every chunk.
	mu      sync.Mutex
	plugins map[string]*Plugin
	streams map[string]func(json.RawMessage)
	ops     map[string]operation

	stop  chan struct{}
	procs *procreg.Registry
}

// NewHost makes a host for the core plugins and for the plugin folders in dirs.
// The last of dirs is the user's plugins folder.
func NewHost(dirs []string, core []sdk.Core, dataRoot string, deps Deps) *Host {
	h := &Host{
		dirs:     dirs,
		core:     core,
		dataRoot: dataRoot,
		deps:     deps,
		plugins:  map[string]*Plugin{},
		streams:  map[string]func(json.RawMessage){},
		ops:      map[string]operation{},
		stop:     make(chan struct{}),
	}
	h.registerHostOperations()
	return h
}

// SetProcessRegistry records backend PIDs so a later launch can stop orphans
// left by a crash. Call it before Start.
func (h *Host) SetProcessRegistry(reg *procreg.Registry) { h.procs = reg }

// Start performs the first scan and begins watching for changes.
func (h *Host) Start() {
	h.scan()
	h.carryOverAgentSettings()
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
	h.lifeMu.Lock()
	defer h.lifeMu.Unlock()
	var wg sync.WaitGroup
	for _, p := range h.snapshot() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			h.stopBackend(p)
		}()
	}
	wg.Wait()
}

func (h *Host) changed() {
	if h.OnChange != nil {
		h.OnChange()
	}
}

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

// ---- queries used by the Wails service and chat ----

type Info struct {
	Manifest Manifest `json:"manifest"`
	Core     bool     `json:"core"` // compiled into the app, as opposed to third-party
	Dir      string   `json:"dir,omitempty"`
	State    string   `json:"state"`
	Error    string   `json:"error"`
	Rev      int      `json:"rev"`
	// Enabled is the user's choice; in safe mode a plugin can be enabled and not run.
	Enabled    bool   `json:"enabled"`
	ReplacedBy string `json:"replacedBy,omitempty"`
}

func (h *Host) List() []Info {
	disabled := h.disabledSet()
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]Info, 0, len(h.plugins))
	for _, p := range h.plugins {
		out = append(out, Info{
			Manifest: p.Manifest, Core: p.Core, Dir: p.Dir, State: p.State, Error: p.Err,
			Rev: p.Rev, Enabled: !disabled[p.Manifest.ID], ReplacedBy: p.ReplacedBy,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Manifest.Name < out[j].Manifest.Name })
	return out
}

func (h *Host) peerFor(id string) (*rpc.Peer, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	p, ok := h.plugins[id]
	if ok && p.State == StateReplaced {
		p, ok = h.plugins[p.ReplacedBy]
	}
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
		if c.Runner || !strings.EqualFold(c.Name, name) {
			continue // runner commands reach the agent runner as normal messages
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
