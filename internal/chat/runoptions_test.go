package chat

import (
	"errors"
	"testing"
	"time"

	"github.com/thinagent-project/thinagent/pkg/contracts"
)

type fakeAgents map[string]bool

func (f fakeAgents) CheckAgent(id string) error {
	if !f[id] {
		return errors.New("no such agent")
	}
	return nil
}

func waitIdle(t *testing.T, svc *Service) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for len(svc.ActiveRuns()) > 0 {
		if time.Now().After(deadline) {
			t.Fatal("run did not finish")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestStartRunOptions(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, EchoResponder{})
	svc.Agents = fakeAgents{"one": true, "two": true}
	agent := func(id string) *string { return &id }

	// An agent that does not exist is rejected before anything is saved.
	if _, err := svc.StartRun("", "", "hi", &contracts.StartRunOptions{Agent: agent("nope")}); err == nil {
		t.Fatal("want an error")
	}
	if list, _ := svc.ListSessions(); len(list) != 0 {
		t.Fatalf("a rejected run must not create a session: %+v", list)
	}

	start, err := svc.StartRun("", "", "hi", &contracts.StartRunOptions{Agent: agent("one"), Owner: "some.plugin", OwnerLabel: "Some Agent"})
	if err != nil {
		t.Fatal(err)
	}
	waitIdle(t, svc)
	id := start.Session.ID
	for _, step := range []struct {
		opts *contracts.StartRunOptions
		want any
	}{
		{nil, "one"},                          // kept
		{&contracts.StartRunOptions{}, "one"}, // kept
		{&contracts.StartRunOptions{Agent: agent("two")}, "two"}, // switched
		{&contracts.StartRunOptions{Agent: agent("")}, nil},      // back to the default
	} {
		if _, err := svc.StartRun(id, "", "again", step.opts); err != nil {
			t.Fatal(err)
		}
		waitIdle(t, svc)
		sess, _ := svc.GetSession(id)
		if got := sess.Meta[contracts.SessionMetaAgent]; got != step.want {
			t.Fatalf("agent = %v, want %v", got, step.want)
		}
		if sess.Meta[contracts.SessionMetaOwner] != "some.plugin" || sess.Meta[contracts.SessionMetaOwnerLabel] != "Some Agent" {
			t.Fatalf("owner meta = %v", sess.Meta)
		}
	}
}
