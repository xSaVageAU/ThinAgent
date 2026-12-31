package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/thinagent-project/thinagent/internal/procreg"
	"github.com/thinagent-project/thinagent/pkg/rpc"
	"github.com/thinagent-project/thinagent/pkg/sdk"
)

// Plugin lifecycle: discovery, hot reload, process start and stop, enable/disable.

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

func (h *Host) snapshot() []*Plugin {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.sortedLocked()
}

// found is one plugin a scan came across.
type found struct {
	id       string
	core     bool
	dir      string
	files    fs.FS
	backend  *sdk.Plugin
	sig      string
	manifest Manifest
	err      error
}

// discover lists the core plugins, then the plugin folders. A folder cannot take
// an id that is already used: replacing a plugin is explicit ("replaces").
func (h *Host) discover() []found {
	var out []found
	seen := map[string]string{} // id -> where
	for i, c := range h.core {
		m, err := loadManifest(c.Files)
		if err != nil {
			m = Manifest{ID: fmt.Sprintf("invalid:core-%d", i), Name: "Core plugin"}
		}
		seen[m.ID] = "the app"
		out = append(out, found{id: m.ID, core: true, files: c.Files, backend: c.Backend, sig: "core", manifest: m, err: err})
	}
	for _, d := range h.dirs {
		entries, err := os.ReadDir(d)
		if err != nil {
			continue
		}
		for _, e := range entries {
			dir := filepath.Join(d, e.Name())
			if _, err := os.Stat(filepath.Join(dir, "plugin.json")); err != nil {
				continue
			}
			files := os.DirFS(dir)
			m, err := loadManifest(files)
			if err == nil && seen[m.ID] != "" {
				err = fmt.Errorf("the id %q is already used by %s. To take over from another plugin, use your own id and list the other one under \"replaces\"", m.ID, seen[m.ID])
			}
			f := found{id: m.ID, dir: dir, files: files, sig: signature(dir), manifest: m, err: err}
			if err != nil {
				f.id = "invalid:" + e.Name()
				f.manifest = Manifest{ID: f.id, Name: e.Name()}
			}
			seen[f.id] = "the plugin in " + dir
			out = append(out, f)
		}
	}
	return out
}

// scan reconciles the plugins on disk and in settings with what is running.
func (h *Host) scan() {
	h.lifeMu.Lock()
	defer h.lifeMu.Unlock()
	h.scanLocked()
}

// scanLocked must be called with lifeMu held.
func (h *Host) scanLocked() {
	select {
	case <-h.stop:
		return // shutting down: a scan that was waiting must not start anything
	default:
	}
	list := h.discover()
	disabled := h.disabledSet()
	enabled := func(f found) bool { return !disabled[f.id] && (f.core || !h.SafeMode) }

	present := map[string]bool{}
	// Plugins that something enabled wants to replace start last, once it is known
	// whether their replacement works.
	wanted := map[string]bool{}
	for _, f := range list {
		present[f.id] = true
		if f.err == nil && enabled(f) {
			for _, id := range f.manifest.Replaces {
				wanted[id] = true
			}
		}
	}
	changed := false
	for _, p := range h.snapshot() {
		if !present[p.Manifest.ID] {
			h.stopBackend(p)
			h.mu.Lock()
			delete(h.plugins, p.Manifest.ID)
			h.mu.Unlock()
			changed = true
		}
	}

	var first, last []found
	for _, f := range list {
		if wanted[f.id] {
			last = append(last, f)
		} else {
			first = append(first, f)
		}
	}
	// apply brings one plugin to the state it should be in and reports whether
	// anything changed.
	apply := func(f found, replacedBy string) bool {
		on := enabled(f)
		h.mu.Lock()
		p, ok := h.plugins[f.id]
		if ok && p.sig == f.sig && p.Enabled == on && p.ReplacedBy == replacedBy {
			h.mu.Unlock()
			return false
		}
		if !ok {
			p = &Plugin{State: StateStarting}
			h.plugins[f.id] = p
		}
		h.mu.Unlock()
		h.stopBackend(p)
		h.mu.Lock()
		p.Manifest, p.Core, p.Dir, p.files, p.backend = f.manifest, f.core, f.dir, f.files, f.backend
		p.sig, p.Enabled, p.ReplacedBy = f.sig, on, replacedBy
		h.mu.Unlock()
		h.start(p, f.err)
		return true
	}
	// Plugins start side by side, so a slow one does not hold up the rest.
	var wg sync.WaitGroup
	var mu sync.Mutex
	for _, f := range first {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if apply(f, "") {
				mu.Lock()
				changed = true
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	for _, f := range last {
		if apply(f, h.replacementFor(f.id)) {
			changed = true
		}
	}
	if changed {
		h.changed()
	}
}

// replacementFor is the running plugin that replaces id: the first by id.
func (h *Host) replacementFor(id string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, p := range h.sortedLocked() {
		if running(p) && slices.Contains(p.Manifest.Replaces, id) {
			return p.Manifest.ID
		}
	}
	return ""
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
	if m, err := loadManifest(os.DirFS(dir)); err == nil && m.Backend != nil {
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

// start brings a stopped plugin up, or records why it is not running. Called with
// lifeMu held and mu free: a plugin may call the host while it initializes.
func (h *Host) start(p *Plugin, loadErr error) {
	h.mu.Lock()
	state, errText := StateRunning, ""
	switch {
	case loadErr != nil:
		state, errText = StateFailed, loadErr.Error()
	case !p.Enabled:
		state = StateDisabled
	case p.ReplacedBy != "":
		state = StateReplaced
	case p.Manifest.Backend != nil || p.backend != nil:
		state = StateStarting
	}
	p.State, p.Err = state, errText
	p.Rev++
	h.mu.Unlock()
	if state != StateStarting {
		return
	}
	pr, err := h.connect(p)
	h.mu.Lock()
	defer h.mu.Unlock()
	if err == nil {
		select {
		case <-pr.done: // it answered, then ended before it was registered
			err = errors.New("backend process exited")
		default:
		}
	}
	if err != nil {
		p.State, p.Err = StateFailed, err.Error()
		return
	}
	p.proc, p.State = pr, StateRunning
}

// connect starts the plugin's backend and initializes it.
func (h *Host) connect(p *Plugin) (*process, error) {
	dataDir := filepath.Join(h.dataRoot, p.Manifest.ID)
	cacheDir := filepath.Join(dataDir, "cache")
	_ = os.MkdirAll(cacheDir, 0o755)

	var pr *process
	var err error
	if p.backend != nil {
		pr = h.serveCore(p)
	} else if pr, err = h.spawn(p); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	init := map[string]any{"apiVersion": APIVersion, "pluginDir": p.Dir, "dataDir": dataDir, "cacheDir": cacheDir}
	if err := pr.peer.Call(ctx, "initialize", init, nil); err != nil {
		pr.kill()
		return nil, fmt.Errorf("initialize: %w", err)
	}
	return pr, nil
}

func (h *Host) handlerFor(id string) rpc.Handler {
	return func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		return h.Do(ctx, id, method, params)
	}
}

// serveCore runs a core plugin inside the app, over the same protocol.
func (h *Host) serveCore(p *Plugin) *process {
	id := p.Manifest.ID
	toPlugin, toHost := newBufPipe(), newBufPipe()
	pr := &process{done: make(chan struct{}), pid: os.Getpid()}
	pr.kill = func() { toPlugin.Close(); toHost.Close() }
	pr.peer = rpc.NewPeer(toPlugin, h.handlerFor(id))
	go func() {
		_ = p.backend.ServeConn(toPlugin, toHost)
		pr.kill()
	}()
	go func() {
		_ = pr.peer.Serve(toHost)
		close(pr.done)
		h.onExit(id, pr)
	}()
	return pr
}

// spawn runs a plugin backend as a child process.
func (h *Host) spawn(p *Plugin) (*process, error) {
	id := p.Manifest.ID
	exe, isRel := resolveBackend(p.Dir, p.Manifest.Backend)
	if isRel {
		if _, err := os.Stat(exe); err != nil {
			return nil, fmt.Errorf("backend not found: %s", filepath.Base(exe))
		}
	}
	cmd := exec.Command(exe, p.Manifest.Backend.Args...)
	cmd.Dir = p.Dir
	sdk.HideWindow(cmd)
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	stderr, _ := cmd.StderrPipe()
	if err := cmd.Start(); err != nil {
		return nil, err
	}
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
	pr := &process{done: make(chan struct{}), pid: cmd.Process.Pid, kill: func() { _ = cmd.Process.Kill() }}
	pr.peer = rpc.NewPeer(stdin, h.handlerFor(id))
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
	return pr, nil
}

// onExit marks a plugin failed when its backend dies unexpectedly.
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
	replaces := len(p.Manifest.Replaces) > 0
	h.mu.Unlock()
	h.changed()
	if replaces {
		h.scan() // bring back what it stood in for
	}
}

// stopBackend ends the plugin's backend, if it has one, and waits for it. Called
// with lifeMu held and mu free.
func (h *Host) stopBackend(p *Plugin) {
	h.mu.Lock()
	pr := p.proc
	p.proc = nil
	h.mu.Unlock()
	if pr == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	_ = pr.peer.Call(ctx, "shutdown", nil, nil)
	cancel()
	select {
	case <-pr.done:
	case <-time.After(time.Second):
		pr.kill()
		<-pr.done
	}
}

// Reload forces a restart of one plugin.
func (h *Host) Reload(id string) {
	h.lifeMu.Lock()
	defer h.lifeMu.Unlock()
	h.mu.Lock()
	if p, ok := h.plugins[id]; ok {
		p.sig = "" // differs from any real one, so the scan restarts it
	}
	h.mu.Unlock()
	h.scanLocked()
}

// SetEnabled persists the enabled flag and applies it.
func (h *Host) SetEnabled(id string, enabled bool) error {
	h.lifeMu.Lock()
	defer h.lifeMu.Unlock()
	if err := h.saveDisabled(id, !enabled); err != nil {
		return err
	}
	h.scanLocked()
	if h.SafeMode {
		h.changed() // nothing started or stopped, but the choice is new
	}
	return nil
}

func (h *Host) saveDisabled(id string, off bool) error {
	set := h.disabledSet()
	if off {
		set[id] = true
	} else {
		delete(set, id)
	}
	list := make([]string, 0, len(set))
	for k := range set {
		list = append(list, k)
	}
	sort.Strings(list)
	if h.deps.SetSetting == nil {
		return errors.New("no settings store")
	}
	return h.deps.SetSetting("plugins.disabled", list)
}

// Remove takes a third-party plugin out of its folder and stops it. The folder is
// moved to plugins-removed in the data folder rather than deleted; the plugin's
// data and settings stay.
func (h *Host) Remove(id string) (movedTo string, err error) {
	h.lifeMu.Lock()
	defer h.lifeMu.Unlock()
	h.mu.Lock()
	p, ok := h.plugins[id]
	h.mu.Unlock()
	if !ok {
		return "", fmt.Errorf("no plugin %q", id)
	}
	if p.Core {
		return "", errors.New("a core plugin is part of the app; turn it off instead")
	}
	h.stopBackend(p)
	root := filepath.Join(filepath.Dir(h.dataRoot), "plugins-removed")
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", err
	}
	to := filepath.Join(root, filepath.Base(p.Dir)+"-"+time.Now().Format("20060102-150405"))
	if err := os.Rename(p.Dir, to); err != nil {
		h.mu.Lock()
		p.sig = "" // start it again
		h.mu.Unlock()
		h.scanLocked()
		return "", err
	}
	_ = h.saveDisabled(id, false)
	h.scanLocked()
	return to, nil
}
