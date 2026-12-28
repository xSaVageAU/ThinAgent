// Package secrets provides an OS-protected per-plugin secrets store (for API keys, etc.).
// Secrets are never written in plaintext to settings.json and are never exposed to arbitrary plugins.
package secrets

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

type Store struct {
	mu   sync.Mutex
	path string
	// data maps pluginID -> key -> base64(protected bytes)
	data map[string]map[string]string
}

func NewStore(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	s := &Store{path: path, data: map[string]map[string]string{}}
	b, err := os.ReadFile(path)
	if err == nil {
		_ = json.Unmarshal(b, &s.data)
		if s.data == nil {
			s.data = map[string]map[string]string{}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return s, nil
}

func (s *Store) Set(pluginID, key, value string) error {
	if strings.TrimSpace(pluginID) == "" || strings.TrimSpace(key) == "" {
		return errors.New("pluginID and key are required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if value == "" {
		if m, ok := s.data[pluginID]; ok {
			delete(m, key)
			if len(m) == 0 {
				delete(s.data, pluginID)
			}
		}
		return s.saveLocked()
	}
	enc, err := protect([]byte(value))
	if err != nil {
		return err
	}
	if s.data[pluginID] == nil {
		s.data[pluginID] = map[string]string{}
	}
	s.data[pluginID][key] = base64.StdEncoding.EncodeToString(enc)
	return s.saveLocked()
}

func (s *Store) Get(pluginID, key string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.data[pluginID]
	if !ok {
		return "", false, nil
	}
	b64, ok := m[key]
	if !ok {
		return "", false, nil
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return "", false, err
	}
	plain, err := unprotect(raw)
	if err != nil {
		return "", false, fmt.Errorf("the saved %q can only be read on the PC and Windows account it was entered on; enter it again: %w", key, err)
	}
	return string(plain), true, nil
}

func (s *Store) Has(pluginID, key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.data[pluginID]
	if !ok {
		return false
	}
	_, ok = m[key]
	return ok
}

func (s *Store) Delete(pluginID, key string) error {
	return s.Set(pluginID, key, "")
}

func (s *Store) saveLocked() error {
	b, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
