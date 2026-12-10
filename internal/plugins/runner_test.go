package plugins

import (
	"context"
	"strings"
	"testing"

	"github.com/thinagent-project/thinagent/internal/chat"
	"github.com/thinagent-project/thinagent/pkg/contracts"
)

type recSink struct {
	parts []chat.Part
	meta  map[string]any
}

func (s *recSink) AddPart(p chat.Part) string { s.parts = append(s.parts, p); return p.ID }
func (s *recSink) AppendText(id, delta string) {
	for i := range s.parts {
		if s.parts[i].ID == id {
			s.parts[i].Text += delta
		}
	}
}
func (s *recSink) UpdatePart(p chat.Part) {
	for i := range s.parts {
		if s.parts[i].ID == p.ID {
			s.parts[i] = p
		}
	}
}
func (s *recSink) SetMeta(k string, v any) { s.meta[k] = v }
func (s *recSink) text() string {
	var b strings.Builder
	for _, p := range s.parts {
		b.WriteString(p.Text)
	}
	return b.String()
}

type echoFallback struct{}

func (echoFallback) RespondStream(_ context.Context, _ chat.Session, _ *chat.Project, sink chat.RunSink) error {
	sink.AddPart(chat.Part{Type: "text", Text: "echo"})
	return nil
}

func TestAgentResponderHonoursBinding(t *testing.T) {
	root := t.TempDir()
	writeManifest(t, root, "runner.a", true, obj{"provides": []obj{{"interface": "agent.runner", "version": 1, "default": true}}})
	writeManifest(t, root, "runner.b", true, obj{"provides": []obj{{"interface": "agent.runner", "version": 1}}})
	writeManifest(t, root, "not.runner", true, obj{"provides": []obj{{"interface": "x.service"}}})
	t.Setenv("THINAGENT_PLUGIN_TEST", "1")

	store := memStore{}
	h := NewHost([]string{root}, t.TempDir(), Deps{Settings: store.all, SetSetting: store.set})
	h.Start()
	defer h.Stop()
	r := AgentResponder{Host: h, Fallback: echoFallback{}}

	run := func(meta map[string]any) (*recSink, error) {
		sink := &recSink{meta: map[string]any{}}
		err := r.RespondStream(context.Background(), chat.Session{ID: "s1", Meta: meta}, nil, sink)
		return sink, err
	}
	bound := func(id string) map[string]any {
		return map[string]any{contracts.SessionMetaBindings: map[string]any{contracts.AgentRunner: id}}
	}

	// Unbound: the selected runner (default first).
	if sink, err := run(nil); err != nil || sink.text() != "runner.a" || sink.meta[contracts.MetaRunner] != "runner.a" {
		t.Fatalf("unbound: %q meta=%v err=%v", sink.text(), sink.meta, err)
	}
	// Bound: the session's runner, whatever the global selection is.
	if sink, err := run(bound("runner.b")); err != nil || sink.text() != "runner.b" || sink.meta[contracts.MetaRunner] != "runner.b" {
		t.Fatalf("bound: %q meta=%v err=%v", sink.text(), sink.meta, err)
	}
	store["role.agent.runner"] = "runner.b"
	if sink, err := run(bound("runner.a")); err != nil || sink.text() != "runner.a" {
		t.Fatalf("bound against setting: %q err=%v", sink.text(), err)
	}
	// Bound to something that is not a running runner: the run fails, no fallback.
	for _, id := range []string{"missing.runner", "not.runner"} {
		if sink, err := run(bound(id)); err == nil || len(sink.parts) != 0 {
			t.Fatalf("bound to %s: want error, got %q", id, sink.text())
		}
	}

	// CheckBinding rejects hooks, many-services, and non-providers.
	for _, c := range []struct{ iface, pid string }{
		{contracts.ChatBeforeSend, "runner.a"},
		{contracts.AgentRunner, "not.runner"},
		{contracts.AgentRunner, "missing.runner"},
	} {
		if err := h.CheckBinding(c.iface, c.pid); err == nil {
			t.Errorf("CheckBinding(%s, %s): want error", c.iface, c.pid)
		}
	}
}

func TestAgentResponderFallsBackWithoutRunner(t *testing.T) {
	h := NewHost([]string{t.TempDir()}, t.TempDir(), Deps{})
	h.Start()
	defer h.Stop()
	sink := &recSink{meta: map[string]any{}}
	if err := (AgentResponder{Host: h, Fallback: echoFallback{}}).RespondStream(context.Background(), chat.Session{ID: "s"}, nil, sink); err != nil || sink.text() != "echo" {
		t.Fatalf("fallback: %q %v", sink.text(), err)
	}
}
