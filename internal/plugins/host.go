package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/thinagent-project/thinagent/internal/procreg"
	"github.com/thinagent-project/thinagent/pkg/contracts"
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
	// opts may be nil.
	StartRun func(sessionID, projectID, text string, opts *contracts.StartRunOptions) (any, error)
	// CancelRun cancels an active run by ID.
	CancelRun func(runID string) error
	// ActiveRuns returns the list of currently streaming runs.
	ActiveRuns func() any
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
