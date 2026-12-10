package chat

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSendAndPersist(t *testing.T) {
	dir := t.TempDir()
	st, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, EchoResponder{Delay: 0})
	s, err := svc.SendMessage("", "hello world")
	if err != nil || len(s.Messages) != 2 || s.Messages[1].Role != RoleAssistant {
		t.Fatalf("bad send: %v %+v", err, s)
	}
	if _, err := os.Stat(filepath.Join(dir, s.ID, "session.json")); err != nil {
		t.Fatalf("want session folder layout: %v", err)
	}
	if len(s.Messages[1].Parts) != 1 || s.Messages[1].Parts[0].Type != "text" || s.Messages[1].PlainText() != "Echo: hello world" {
		t.Fatalf("bad assistant parts: %+v", s.Messages[1])
	}
	s2, err := svc.SendMessage(s.ID, "again")
	if err != nil || len(s2.Messages) != 4 {
		t.Fatalf("bad follow-up: %v", err)
	}
	list, _ := svc.ListSessions()
	if len(list) != 1 || list[0].Count != 4 {
		t.Fatalf("bad list: %+v", list)
	}
	if err := svc.DeleteSession(s.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GetSession(s.ID); err != ErrNotFound {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestLegacySessionNormalization(t *testing.T) {
	dir := t.TempDir()
	legacy := map[string]any{
		"id":        "legacy1",
		"title":     "Old chat",
		"createdAt": 1000,
		"updatedAt": 1000,
		"messages": []map[string]any{
			{"id": "m1", "role": "user", "text": "hi from v0", "at": 1000},
		},
	}
	b, _ := json.Marshal(legacy)
	if err := os.WriteFile(filepath.Join(dir, "legacy1.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	sess, err := st.Get("legacy1")
	if err != nil {
		t.Fatal(err)
	}
	if len(sess.Messages) != 1 || len(sess.Messages[0].Parts) != 1 || sess.Messages[0].Parts[0].Text != "hi from v0" {
		t.Fatalf("legacy message not normalized: %+v", sess.Messages)
	}
}

func TestProjectsLifecycle(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, EchoResponder{Delay: 0})

	p, err := svc.CreateProject("", filepath.Join("C:", "tmp", "my-app"))
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "my-app" {
		t.Fatalf("want default name my-app, got %q", p.Name)
	}
	start, err := svc.StartRun("", p.ID, "check project", nil)
	if err != nil {
		t.Fatal(err)
	}
	// Wait for run to finish.
	for len(svc.ActiveRuns()) > 0 {
		time.Sleep(5 * time.Millisecond)
	}
	sess, err := svc.GetSession(start.Session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if sess.ProjectID != p.ID {
		t.Fatalf("want projectId %s, got %s", p.ID, sess.ProjectID)
	}
	if !strings.Contains(sess.Messages[1].PlainText(), "my-app") {
		t.Fatalf("expected project info in echo reply, got %q", sess.Messages[1].PlainText())
	}

	// Deleting project detaches session without deleting it.
	if err := svc.DeleteProject(p.ID); err != nil {
		t.Fatal(err)
	}
	sess, err = svc.GetSession(start.Session.ID)
	if err != nil || sess.ProjectID != "" {
		t.Fatalf("expected detached session, got %v %+v", err, sess)
	}
}

type blockingResponder struct {
	started chan struct{}
}

func (b blockingResponder) RespondStream(ctx context.Context, _ Session, _ *Project, sink RunSink) error {
	pid := sink.AddPart(Part{Type: "text"})
	sink.AppendText(pid, "partial ")
	close(b.started)
	<-ctx.Done()
	return ctx.Err()
}

func TestStreamingAndCancel(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	br := blockingResponder{started: make(chan struct{})}
	svc := NewService(st, nil)
	svc.Responder = br

	var (
		mu       sync.Mutex
		events   []RunEvent
		finished = make(chan RunEvent, 1)
	)
	svc.OnEvent = func(ev RunEvent) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
		if ev.Type == "run.finished" {
			finished <- ev
		}
	}

	start, err := svc.StartRun("", "", "long task", nil)
	if err != nil {
		t.Fatal(err)
	}
	<-br.started

	// Overlapping run on same session must be rejected.
	if _, err := svc.StartRun(start.Session.ID, "", "overlap", nil); err != ErrRunActive {
		t.Fatalf("want ErrRunActive, got %v", err)
	}

	// GetSession mid-stream must include live partial text.
	live, err := svc.GetSession(start.Session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if live.Messages[1].Status != StatusStreaming || live.Messages[1].PlainText() != "partial " {
		t.Fatalf("bad live session: %+v", live.Messages[1])
	}

	if err := svc.CancelRun(start.RunID); err != nil {
		t.Fatal(err)
	}
	ev := <-finished
	if ev.Status != StatusCancelled {
		t.Fatalf("want StatusCancelled, got %v", ev.Status)
	}

	saved, err := svc.GetSession(start.Session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Messages[1].Status != StatusCancelled || saved.Messages[1].PlainText() != "partial " {
		t.Fatalf("bad saved cancelled msg: %+v", saved.Messages[1])
	}
}
