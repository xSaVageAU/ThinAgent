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
	"time"

	"github.com/thinagent-project/thinagent/internal/procreg"
	"github.com/thinagent-project/thinagent/pkg/rpc"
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
