package plugins

import (
	"context"
	"encoding/json"
	"net/http"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// Service is registered with Wails; exported methods become frontend bindings.
type Service struct{ host *Host }

func NewService(h *Host) *Service { return &Service{host: h} }

func (s *Service) List() []Info { return s.host.List() }

func (s *Service) Commands() []CommandInfo { return s.host.Commands() }

func (s *Service) Reload(id string) { s.host.Reload(id) }

func (s *Service) SetEnabled(id string, enabled bool) error { return s.host.SetEnabled(id, enabled) }

func (s *Service) ProvidersFor(role string) []RoleProvider { return s.host.ProvidersFor(role) }

// Interfaces reports every interface, who defines, provides and consumes it, and what is missing.
func (s *Service) Interfaces() InterfaceReport { return s.host.Interfaces() }

func (s *Service) ActiveProvider(role string) string {
	id, _ := s.host.ActiveProvider(role)
	return id
}

func (s *Service) SetSecret(pluginID, key, value string) error {
	return s.host.SetSecret(pluginID, key, value)
}

func (s *Service) HasSecret(pluginID, key string) bool {
	return s.host.HasSecret(pluginID, key)
}

func (s *Service) GetState(pluginID, key string) (any, error) {
	return s.host.GetState(pluginID, key)
}

func (s *Service) SetState(pluginID, key string, value any) error {
	return s.host.SetState(pluginID, key, value)
}

// CallService lets a plugin UI call another plugin's service: pluginID when
// given, else the selected provider of iface (api.services.call).
func (s *Service) CallService(iface, pluginID, method string, params any) (any, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	raw, err := s.host.CallService(ctx, iface, pluginID, method, params)
	if err != nil {
		return nil, err
	}
	var out any
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	return out, nil
}

// SelectProvider sets the selected provider of a cardinality-one service.
func (s *Service) SelectProvider(iface, pluginID string) error {
	return s.host.SelectProvider(iface, pluginID)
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

// AssetMiddleware serves /plugins/<id>/ui/** from each running plugin dir and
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
		dir := ""
		if found && p.Enabled {
			dir = p.Dir
		}
		h.mu.Unlock()
		if dir == "" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		http.ServeFile(w, r, filepath.Join(dir, filepath.FromSlash(file)))
	})
}
