package chat

import (
	"testing"

	"github.com/thinagent-project/thinagent/pkg/contracts"
)

func TestRetryReplacesLastReply(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, EchoResponder{})
	svc.Bindings = fakeBindings{"r.one": contracts.AgentRunner}
	if _, err := svc.RetryRun("missing", nil); err == nil {
		t.Fatal("retry of an unknown session should fail")
	}

	s, err := svc.SendMessage("", "first")
	if err != nil {
		t.Fatal(err)
	}
	s, err = svc.SendMessage(s.ID, "second")
	if err != nil {
		t.Fatal(err)
	}
	oldReply := s.Messages[3].ID

	start, err := svc.RetryRun(s.ID, &contracts.StartRunOptions{Bindings: map[string]string{contracts.AgentRunner: "r.one"}})
	if err != nil {
		t.Fatal(err)
	}
	waitIdle(t, svc)
	got, _ := svc.GetSession(s.ID)
	if len(got.Messages) != 4 || got.Messages[3].ID == oldReply || got.Messages[3].ID != start.MessageID {
		t.Fatalf("retry should replace the last reply: %d messages, last %s (old %s)", len(got.Messages), got.Messages[3].ID, oldReply)
	}
	if got.Messages[2].Text != "second" || got.Messages[3].PlainText() != "Echo: second" {
		t.Fatalf("retried turn = %q -> %q", got.Messages[2].Text, got.Messages[3].PlainText())
	}
	if SessionBindings(got)[contracts.AgentRunner] != "r.one" {
		t.Fatal("retry should apply run options like StartRun")
	}

	// A chat that never got a reply (e.g. the app closed mid-run) can be retried too.
	got.Messages = got.Messages[:3]
	if err := st.Save(got); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RetryRun(s.ID, nil); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, svc)
	got, _ = svc.GetSession(s.ID)
	if len(got.Messages) != 4 || got.Messages[3].PlainText() != "Echo: second" {
		t.Fatalf("retry without a reply: %d messages", len(got.Messages))
	}
}
