package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path"
	"strings"
)

// Service is registered with Wails; exported methods become frontend bindings.
type Service struct{ host *Host }

func NewService(h *Host) *Service { return &Service{host: h} }

func (s *Service) List() []Info { return s.host.List() }

func (s *Service) Commands() []CommandInfo { return s.host.Commands() }

func (s *Service) Reload(id string) { s.host.Reload(id) }

func (s *Service) SetEnabled(id string, enabled bool) error { return s.host.SetEnabled(id, enabled) }

// Remove takes a third-party plugin out of the plugins folder and returns where it was moved.
func (s *Service) Remove(id string) (string, error) { return s.host.Remove(id) }

// OpenFolder shows a plugin's folder in Explorer, or the plugins folder when id is empty.
func (s *Service) OpenFolder(id string) error {
	dir := s.host.UserPluginsDir()
	if id != "" {
		s.host.mu.Lock()
		if p := s.host.plugins[id]; p != nil {
			dir = p.Dir
		}
		s.host.mu.Unlock()
	}
	if dir == "" {
		return errors.New("this plugin has no folder")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return exec.Command("explorer.exe", dir).Start()
}

// SafeMode reports whether third-party plugins are being left off.
func (s *Service) SafeMode() bool { return s.host.SafeMode }

// Interfaces reports every interface, who defines, provides and consumes it, and what is missing.
func (s *Service) Interfaces() InterfaceReport { return s.host.Interfaces() }

// Operation carries out a core operation, through any plugin that overrides it.
// caller is the plugin whose UI asks, or "" for the app's own.
func (s *Service) Operation(ctx context.Context, caller, name string, params any) (any, error) {
	var out any
	err := s.host.DoInto(ctx, caller, name, params, &out)
	return out, err
}

// Call lets a plugin's UI talk to its own backend.
func (s *Service) Call(id, method string, params any) (any, error) {
	raw, err := s.host.Call(id, method, params)
	if err != nil {
		return nil, err
	}
	var out any
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	return out, nil
}

// AssetMiddleware serves /plugins/<id>/ui/** from each enabled plugin and
// passes everything else on to the embedded frontend.
func (h *Host) AssetMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rest, ok := strings.CutPrefix(r.URL.Path, "/plugins/")
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		id, file, _ := strings.Cut(rest, "/")
		file = path.Clean("/" + file)
		if !strings.HasPrefix(file, "/ui/") {
			http.NotFound(w, r)
			return
		}
		h.mu.Lock()
		p, found := h.plugins[id]
		var files fs.FS
		if found && p.Enabled {
			files = p.files
		}
		h.mu.Unlock()
		if files == nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		http.ServeFileFS(w, r, files, strings.TrimPrefix(file, "/"))
	})
}
