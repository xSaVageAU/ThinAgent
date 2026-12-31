package chat

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/thinagent-project/thinagent/pkg/contracts"
)

// toolResponder writes a text and starts a tool call that never ends.
type toolResponder struct{}

func (toolResponder) RespondStream(ctx context.Context, _ Session, _ *Project, sink RunSink) error {
	sink.AppendText(sink.AddPart(Part{Type: "text"}), "Looking.")
	sink.AddPart(Part{Type: contracts.PartToolCall, Data: map[string]any{"name": "run_shell", "status": contracts.ToolRunning}})
	<-ctx.Done()
	return ctx.Err()
}

func quickSaves(t *testing.T, dir string, r StreamResponder) *Service {
	t.Helper()
	st, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)
	svc.Responder, svc.saveEvery = r, 5*time.Millisecond
	return svc
}

// stored waits until the reply on disk satisfies ok.
func stored(t *testing.T, svc *Service, id string, ok func(Message) bool) Message {
	t.Helper()
	for range 400 {
		if sess, err := svc.store.Get(id); err == nil && len(sess.Messages) > 1 && ok(sess.Messages[1]) {
			return sess.Messages[1]
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the reply was not stored in time")
	return Message{}
}

func TestReplySurvivesACrash(t *testing.T) {
	dir := t.TempDir()
	svc := quickSaves(t, dir, toolResponder{})
	defer svc.Close()
	start, err := svc.StartRun("", "", "do it", nil)
	if err != nil {
		t.Fatal(err)
	}
	stored(t, svc, start.Session.ID, func(m Message) bool { return len(m.Parts) == 2 })
	// While it runs it is not interrupted.
	if live, _ := svc.GetSession(start.Session.ID); live.Messages[1].Status != StatusStreaming {
		t.Fatalf("running reply: %s", live.Messages[1].Status)
	}

	// The first service never finishes the run, as in a crash; a new one opens the folder.
	next := quickSaves(t, dir, toolResponder{})
	defer next.Close()
	sess, err := next.GetSession(start.Session.ID)
	if err != nil {
		t.Fatal(err)
	}
	m := sess.Messages[1]
	if m.Status != StatusInterrupted || m.PlainText() != "Looking." || m.Error == "" {
		t.Fatalf("after a crash: %+v", m)
	}
	if d := m.Parts[1].Data; d["status"] != contracts.ToolError || d["output"] == nil {
		t.Fatalf("the open tool call: %+v", d)
	}
	// The chat goes on, and the interrupted reply stays as it was.
	if _, err := next.StartRun(start.Session.ID, "", "continue", nil); err != nil {
		t.Fatal(err)
	}
	if saved, _ := next.store.Get(start.Session.ID); len(saved.Messages) != 4 || saved.Messages[1].Status != StatusInterrupted {
		t.Fatalf("after going on: %d messages, %s", len(saved.Messages), saved.Messages[1].Status)
	}
}

func TestCloseSavesRunningReplies(t *testing.T) {
	svc := quickSaves(t, t.TempDir(), toolResponder{})
	svc.saveEvery = time.Hour // only closing saves it
	started := make(chan struct{}, 1)
	svc.OnEvent = func(ev RunEvent) {
		if ev.Type == "part.added" && ev.Part.Type == contracts.PartToolCall {
			started <- struct{}{}
		}
	}
	start, err := svc.StartRun("", "", "do it", nil)
	if err != nil {
		t.Fatal(err)
	}
	<-started
	svc.Close()
	m := stored(t, svc, start.Session.ID, func(m Message) bool { return true })
	if m.Status != StatusInterrupted || len(m.Parts) != 2 || m.Parts[1].Data["status"] != contracts.ToolError {
		t.Fatalf("after closing: %+v", m)
	}
	if _, err := svc.StartRun("", "", "one more", nil); err == nil {
		t.Fatal("a run started while closing")
	}
}

// chatty writes without pause until it is told to stop.
type chatty struct{ stop chan struct{} }

func (c chatty) RespondStream(_ context.Context, _ Session, _ *Project, sink RunSink) error {
	id := sink.AddPart(Part{Type: "text"})
	for {
		select {
		case <-c.stop:
			return nil
		default:
			sink.AppendText(id, "x")
			time.Sleep(100 * time.Microsecond)
		}
	}
}

// Saving a running reply must not undo other changes to the chat, or the other way round.
func TestSavingDoesNotLoseOtherChanges(t *testing.T) {
	c := chatty{make(chan struct{})}
	svc := quickSaves(t, t.TempDir(), c)
	svc.saveEvery = time.Millisecond
	done := make(chan struct{})
	svc.OnEvent = func(ev RunEvent) {
		if ev.Type == "run.finished" {
			close(done)
		}
	}
	start, err := svc.StartRun("", "", "talk", nil)
	if err != nil {
		t.Fatal(err)
	}
	id := start.Session.ID
	var wg sync.WaitGroup
	for w := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 25 {
				if err := svc.SetSessionMeta(id, fmt.Sprintf("k%d-%d", w, i), true); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	for i := range 25 {
		if err := svc.RenameSession(id, fmt.Sprintf("title %d", i)); err != nil {
			t.Error(err)
		}
	}
	wg.Wait()
	close(c.stop)
	<-done
	sess, err := svc.GetSession(id)
	if err != nil {
		t.Fatal(err)
	}
	if len(sess.Meta) != 100 || sess.Title != "title 24" || sess.Messages[1].Status != StatusDone {
		t.Fatalf("%d of 100 values, title %q, status %s", len(sess.Meta), sess.Title, sess.Messages[1].Status)
	}
}
