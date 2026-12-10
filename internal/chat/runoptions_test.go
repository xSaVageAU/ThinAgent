package chat

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/thinagent-project/thinagent/pkg/contracts"
)

type fakeBindings map[string]string // pluginID -> the one interface it provides

func (f fakeBindings) CheckBinding(iface, pluginID string) error {
	if f[pluginID] != iface {
		return errors.New("not a provider")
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
	svc.Bindings = fakeBindings{"r.one": contracts.AgentRunner, "r.two": contracts.AgentRunner, "llm": contracts.LLMProvider}

	// A binding to a plugin that cannot serve the interface is rejected before anything is saved.
	if _, err := svc.StartRun("", "", "hi", &contracts.StartRunOptions{Bindings: map[string]string{contracts.AgentRunner: "llm"}}); err == nil {
		t.Fatal("want binding error")
	}
	if list, _ := svc.ListSessions(); len(list) != 0 {
		t.Fatalf("a rejected run must not create a session: %+v", list)
	}

	start, err := svc.StartRun("", "", "hi", &contracts.StartRunOptions{
		Bindings:   map[string]string{contracts.AgentRunner: "r.one", contracts.LLMProvider: "llm"},
		Owner:      "some.plugin",
		OwnerLabel: "Some Agent",
	})
	if err != nil {
		t.Fatal(err)
	}
	waitIdle(t, svc)
	sess, _ := svc.GetSession(start.Session.ID)
	if got := SessionBindings(sess); !reflect.DeepEqual(got, map[string]string{contracts.AgentRunner: "r.one", contracts.LLMProvider: "llm"}) {
		t.Fatalf("bindings = %v", got)
	}
	if sess.Meta[contracts.SessionMetaOwner] != "some.plugin" || sess.Meta[contracts.SessionMetaOwnerLabel] != "Some Agent" {
		t.Fatalf("owner meta = %v", sess.Meta)
	}

	// Later runs keep the bindings; new ones merge, and an empty id removes one.
	if _, err := svc.StartRun(sess.ID, "", "again", nil); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, svc)
	if _, err := svc.StartRun(sess.ID, "", "switch", &contracts.StartRunOptions{
		Bindings: map[string]string{contracts.AgentRunner: "r.two", contracts.LLMProvider: ""},
	}); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, svc)
	sess, _ = svc.GetSession(sess.ID)
	if got := SessionBindings(sess); !reflect.DeepEqual(got, map[string]string{contracts.AgentRunner: "r.two"}) {
		t.Fatalf("bindings after merge = %v", got)
	}
	if len(sess.Messages) != 6 || sess.Meta[contracts.SessionMetaOwner] != "some.plugin" {
		t.Fatalf("session = %d messages, meta %v", len(sess.Messages), sess.Meta)
	}
}
