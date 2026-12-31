package plugins

import (
	"context"

	"github.com/thinagent-project/thinagent/internal/chat"
	"github.com/thinagent-project/thinagent/pkg/contracts"
)

// UseChat registers the operations on chats and projects, and gives the chat
// service what it needs from plugins. Call it before Start.
func (h *Host) UseChat(svc *chat.Service) {
	svc.Commands = h
	svc.Hooks = h
	svc.Agents = h

	type id struct {
		ID string `json:"id"`
	}
	h.handle("sessions.list", "List chats", typed(func(_ context.Context, _ string, _ none) (any, error) {
		return svc.ListSessions()
	}))
	h.handle("session.get", "Get chat", typed(func(_ context.Context, _ string, a id) (any, error) {
		return svc.GetSession(a.ID)
	}))
	h.handle("session.rename", "Rename chat", typed(func(_ context.Context, _ string, a struct {
		ID    string `json:"id"`
		Title string `json:"title"`
	}) (any, error) {
		return done(svc.RenameSession(a.ID, a.Title))
	}))
	h.handle("session.delete", "Delete chat", typed(func(_ context.Context, _ string, a id) (any, error) {
		return done(svc.DeleteSession(a.ID))
	}))
	h.handle("session.move", "Move chat to project", typed(func(_ context.Context, _ string, a struct {
		ID        string `json:"id"`
		ProjectID string `json:"projectId"`
	}) (any, error) {
		return done(svc.MoveSession(a.ID, a.ProjectID))
	}))
	h.handle("session.setMeta", "Set chat metadata", typed(func(_ context.Context, _ string, a struct {
		ID    string `json:"id"`
		Key   string `json:"key"`
		Value any    `json:"value"`
	}) (any, error) {
		return done(svc.SetSessionMeta(a.ID, a.Key, a.Value))
	}))

	h.handle("projects.list", "List projects", typed(func(_ context.Context, _ string, _ none) (any, error) {
		return svc.ListProjects()
	}))
	type project struct {
		ID       string   `json:"id"`
		Name     string   `json:"name"`
		RootPath string   `json:"rootPath"`
		Folders  []string `json:"folders"`
	}
	h.handle("projects.create", "Create project", typed(func(_ context.Context, _ string, a project) (any, error) {
		return svc.CreateProject(a.Name, a.RootPath)
	}))
	h.handle("project.update", "Update project", typed(func(_ context.Context, _ string, a project) (any, error) {
		return svc.UpdateProject(a.ID, a.Name, a.Folders)
	}))
	h.handle("project.delete", "Delete project", typed(func(_ context.Context, _ string, a id) (any, error) {
		return done(svc.DeleteProject(a.ID))
	}))
	h.handle("project.pickFolder", "Show folder picker", typed(func(_ context.Context, _ string, _ none) (any, error) {
		return svc.PickProjectFolder()
	}))

	h.handle("chat.startRun", "Start run", typed(func(_ context.Context, caller string, a contracts.StartRunRequest) (any, error) {
		opts := &contracts.StartRunOptions{Agent: a.Agent, OwnerLabel: a.OwnerLabel}
		if a.Owned {
			opts.Owner = caller
		}
		return svc.StartRun(a.SessionID, a.ProjectID, a.Text, opts)
	}))
	h.handle("chat.retryRun", "Retry run", typed(func(_ context.Context, _ string, a contracts.StartRunRequest) (any, error) {
		return svc.RetryRun(a.SessionID, &contracts.StartRunOptions{Agent: a.Agent})
	}))
	h.handle("chat.cancelRun", "Cancel run", typed(func(_ context.Context, _ string, a struct {
		RunID string `json:"runId"`
	}) (any, error) {
		return done(svc.CancelRun(a.RunID))
	}))
	h.handle("chat.activeRuns", "List active runs", typed(func(_ context.Context, _ string, _ none) (any, error) {
		return svc.ActiveRuns(), nil
	}))
}

// storage is a chat.Storage whose every step can be overridden, so a plugin can
// keep chats somewhere else entirely. Without an override it is the store itself.
type storage struct {
	h     *Host
	store chat.Storage
}

// Storage wraps the app's store and registers its operations.
func (h *Host) Storage(store chat.Storage) chat.Storage {
	type key struct {
		ID    string `json:"id"`
		Key   string `json:"key"`
		Value any    `json:"value"`
	}
	h.handle("storage.sessions.list", "Storage: list chats", typed(func(_ context.Context, _ string, _ none) (any, error) {
		return store.List()
	}))
	h.handle("storage.session.get", "Storage: read chat", typed(func(_ context.Context, _ string, a key) (any, error) {
		return store.Get(a.ID)
	}))
	h.handle("storage.session.save", "Storage: write chat", typed(func(_ context.Context, _ string, a chat.Session) (any, error) {
		return done(store.Save(a))
	}))
	h.handle("storage.session.setMeta", "Storage: write chat metadata", typed(func(_ context.Context, _ string, a key) (any, error) {
		return done(store.SetSessionMeta(a.ID, a.Key, a.Value))
	}))
	h.handle("storage.session.delete", "Storage: delete chat", typed(func(_ context.Context, _ string, a key) (any, error) {
		return done(store.Delete(a.ID))
	}))
	h.handle("storage.projects.list", "Storage: list projects", typed(func(_ context.Context, _ string, _ none) (any, error) {
		return store.ListProjects()
	}))
	h.handle("storage.project.get", "Storage: read project", typed(func(_ context.Context, _ string, a key) (any, error) {
		return store.GetProject(a.ID)
	}))
	h.handle("storage.project.save", "Storage: write project", typed(func(_ context.Context, _ string, a chat.Project) (any, error) {
		return done(store.SaveProject(a))
	}))
	h.handle("storage.project.delete", "Storage: delete project", typed(func(_ context.Context, _ string, a key) (any, error) {
		return done(store.DeleteProject(a.ID))
	}))
	return storage{h, store}
}

// via does a storage operation through its overrides, or directly when there are
// none: replies are saved often, and encoding a long chat to hand it to ourselves
// would be waste.
func via[T any](s storage, op string, params any, direct func() (T, error)) (T, error) {
	if !s.h.overridden(op) {
		return direct()
	}
	var out T
	return out, s.h.DoInto(context.Background(), "", op, params, &out)
}

func viaErr(s storage, op string, params any, direct func() error) error {
	if !s.h.overridden(op) {
		return direct()
	}
	return s.h.DoInto(context.Background(), "", op, params, nil)
}

func byID(id string) map[string]any { return map[string]any{"id": id} }

func (s storage) List() ([]chat.Summary, error) {
	return via(s, "storage.sessions.list", nil, s.store.List)
}
func (s storage) Get(id string) (chat.Session, error) {
	return via(s, "storage.session.get", byID(id), func() (chat.Session, error) { return s.store.Get(id) })
}
func (s storage) Save(sess chat.Session) error {
	return viaErr(s, "storage.session.save", sess, func() error { return s.store.Save(sess) })
}
func (s storage) SetSessionMeta(id, key string, val any) error {
	return viaErr(s, "storage.session.setMeta", map[string]any{"id": id, "key": key, "value": val},
		func() error { return s.store.SetSessionMeta(id, key, val) })
}
func (s storage) Delete(id string) error {
	return viaErr(s, "storage.session.delete", byID(id), func() error { return s.store.Delete(id) })
}
func (s storage) ListProjects() ([]chat.Project, error) {
	return via(s, "storage.projects.list", nil, s.store.ListProjects)
}
func (s storage) GetProject(id string) (chat.Project, error) {
	return via(s, "storage.project.get", byID(id), func() (chat.Project, error) { return s.store.GetProject(id) })
}
func (s storage) SaveProject(p chat.Project) error {
	return viaErr(s, "storage.project.save", p, func() error { return s.store.SaveProject(p) })
}
func (s storage) DeleteProject(id string) error {
	return viaErr(s, "storage.project.delete", byID(id), func() error { return s.store.DeleteProject(id) })
}
