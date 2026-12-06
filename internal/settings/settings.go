// Package settings is a small persisted key-value store for appearance and
// behaviour options. It is the seed of the customization API: core and (later)
// plugins read/write namespaced keys through it.
package settings

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Service is registered with Wails; exported methods become frontend bindings.
type Service struct {
	mu   sync.Mutex
	path string
	data map[string]any
}

func NewService(path string) (*Service, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	s := &Service{path: path, data: map[string]any{}}
	b, err := os.ReadFile(path)
	if err == nil {
		_ = json.Unmarshal(b, &s.data) // corrupt file -> start fresh
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return s, nil
}

// GetAll returns every stored setting.
func (s *Service) GetAll() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]any, len(s.data))
	for k, v := range s.data {
		out[k] = v
	}
	return out
}

// Set stores a value. Keys are dotted and namespaced, e.g. "appearance.theme"
// or "plugin.<id>.<key>".
func (s *Service) Set(key string, value any) error {
	if strings.TrimSpace(key) == "" {
		return errors.New("empty key")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data[key] = value
	b, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// ReplaceAll atomically replaces every stored setting (used when applying a profile).
func (s *Service) ReplaceAll(data map[string]any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := make(map[string]any, len(data))
	for k, v := range data {
		if strings.TrimSpace(k) != "" {
			next[k] = v
		}
	}
	b, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return err
	}
	s.data = next
	return nil
}
