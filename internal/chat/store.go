package chat

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

var (
	ErrNotFound        = errors.New("session not found")
	ErrProjectNotFound = errors.New("project not found")
)

const (
	projectsFile = "_projects.json"
	sessionFile  = "session.json"
)

// Store persists each session as <dir>/<sessionId>/session.json, plus _projects.json.
type Store struct {
	mu  sync.Mutex
	dir string
}

func NewStore(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	migrateFlatSessions(dir)
	return &Store{dir: dir}, nil
}

func (s *Store) sessionDir(id string) string {
	return filepath.Join(s.dir, filepath.Base(id))
}
func (s *Store) path(id string) string {
	return filepath.Join(s.sessionDir(id), sessionFile)
}
func (s *Store) projectsPath() string { return filepath.Join(s.dir, projectsFile) }

// migrateFlatSessions moves pre-folder <id>.json files into <id>/session.json.
func migrateFlatSessions(dir string) {
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	for _, f := range files {
		name := filepath.Base(f)
		if strings.HasPrefix(name, "_") {
			continue
		}
		id := strings.TrimSuffix(name, ".json")
		target := filepath.Join(dir, id, sessionFile)
		if _, err := os.Stat(target); err == nil {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			continue
		}
		_ = os.Rename(f, target)
	}
}

// ----- Sessions ------------------------------------------------------------

func (s *Store) Get(id string) (Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read(id)
}

func (s *Store) read(id string) (Session, error) {
	var out Session
	b, err := os.ReadFile(s.path(id))
	if errors.Is(err, os.ErrNotExist) {
		return out, ErrNotFound
	}
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return out, err
	}
	for i := range out.Messages {
		normalizeMessage(&out.Messages[i])
	}
	return out, nil
}

func (s *Store) Save(sess Session) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.write(sess)
}

// SetSessionMeta updates one metadata key on an existing session without altering messages.
func (s *Store) SetSessionMeta(id, key string, val any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, err := s.read(id)
	if err != nil {
		return err
	}
	if sess.Meta == nil {
		sess.Meta = map[string]any{}
	}
	if val == nil {
		delete(sess.Meta, key)
	} else {
		sess.Meta[key] = val
	}
	return s.write(sess)
}

func (s *Store) write(sess Session) error {
	for i := range sess.Messages {
		normalizeMessage(&sess.Messages[i])
	}
	b, err := json.MarshalIndent(sess, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.sessionDir(sess.ID), 0o755); err != nil {
		return err
	}
	tmp := s.path(sess.ID) + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path(sess.ID))
}

func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := os.Remove(s.path(id))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	// Only removes the folder when nothing else lives in it.
	_ = os.Remove(s.sessionDir(id))
	return nil
}

// List returns summaries, newest first. Unreadable files are skipped.
func (s *Store) List() ([]Summary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	files, err := filepath.Glob(filepath.Join(s.dir, "*", sessionFile))
	if err != nil {
		return nil, err
	}
	out := []Summary{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var sess Session
		if json.Unmarshal(b, &sess) != nil {
			continue
		}
		out = append(out, Summary{
			ID:        sess.ID,
			ProjectID: sess.ProjectID,
			Title:     sess.Title,
			UpdatedAt: sess.UpdatedAt,
			Count:     len(sess.Messages),
			Meta:      sess.Meta,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt > out[j].UpdatedAt })
	return out, nil
}

// ----- Projects ------------------------------------------------------------

func (s *Store) readProjects() ([]Project, error) {
	b, err := os.ReadFile(s.projectsPath())
	if errors.Is(err, os.ErrNotExist) {
		return []Project{}, nil
	}
	if err != nil {
		return nil, err
	}
	var list []Project
	if err := json.Unmarshal(b, &list); err != nil {
		return nil, err
	}
	if list == nil {
		list = []Project{}
	}
	return list, nil
}

func (s *Store) writeProjects(list []Project) error {
	b, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.projectsPath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.projectsPath())
}

func (s *Store) ListProjects() ([]Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.readProjects()
	if err != nil {
		return nil, err
	}
	sort.Slice(list, func(i, j int) bool { return list[i].UpdatedAt > list[j].UpdatedAt })
	return list, nil
}

func (s *Store) GetProject(id string) (Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.readProjects()
	if err != nil {
		return Project{}, err
	}
	for _, p := range list {
		if p.ID == id {
			return p, nil
		}
	}
	return Project{}, ErrProjectNotFound
}

func (s *Store) SaveProject(p Project) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.readProjects()
	if err != nil {
		return err
	}
	updated := false
	for i := range list {
		if list[i].ID == p.ID {
			list[i] = p
			updated = true
			break
		}
	}
	if !updated {
		list = append(list, p)
	}
	return s.writeProjects(list)
}

func (s *Store) DeleteProject(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.readProjects()
	if err != nil {
		return err
	}
	out := make([]Project, 0, len(list))
	for _, p := range list {
		if p.ID != id {
			out = append(out, p)
		}
	}
	if err := s.writeProjects(out); err != nil {
		return err
	}
	// Detach any sessions that belonged to this project rather than deleting them.
	files, _ := filepath.Glob(filepath.Join(s.dir, "*", sessionFile))
	for _, f := range files {
		sid := filepath.Base(filepath.Dir(f))
		sess, err := s.read(sid)
		if err == nil && sess.ProjectID == id {
			sess.ProjectID = ""
			_ = s.write(sess)
		}
	}
	return nil
}
