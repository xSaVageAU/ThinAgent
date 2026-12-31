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

func TestAgentResponderFollowsTheAgent(t *testing.T) {
	root := t.TempDir()
	writeManifest(t, root, "engine.a", true, obj{
		"provides": []obj{{"interface": "agent.runner", "version": 1, "default": true}},
		"contributes": obj{"agents": []obj{
			{"id": "one", "name": "One", "tab": "chats"},
			{"id": "pinned", "name": "Pinned", "engine": "engine.b"},
			{"id": "broken", "name": "Broken", "engine": "engine.missing"},
		}},
	})
	writeManifest(t, root, "engine.b", true, obj{"provides": []obj{{"interface": "agent.runner", "version": 1}}})
	writeManifest(t, root, "engine.c", true, obj{"provides": []obj{{"interface": "agent.runner", "version": 1}}})
	t.Setenv("THINAGENT_PLUGIN_TEST", "1")

	store := memStore{}
	h := NewHost([]string{root}, nil, t.TempDir(), Deps{Settings: store.all, SetSetting: store.set})
	h.Start()
	defer h.Stop()
	r := AgentResponder{Host: h, Fallback: echoFallback{}}
	run := func(meta map[string]any) (*recSink, error) {
		sink := &recSink{meta: map[string]any{}}
		err := r.RespondStream(context.Background(), chat.Session{ID: "s1", Meta: meta}, nil, sink)
		return sink, err
	}
	with := func(id string) map[string]any { return map[string]any{contracts.SessionMetaAgent: id} }

	// No agent chosen: the tab's default agent, on the selected engine.
	if sink, err := run(nil); err != nil || sink.text() != "engine.a" || sink.meta[contracts.MetaAgent] != "one" || sink.meta[contracts.MetaRunner] != "engine.a" {
		t.Fatalf("default: %q meta=%v err=%v", sink.text(), sink.meta, err)
	}
	// An agent that names its engine runs there; one that does not follows the selection.
	if sink, err := run(with("pinned")); err != nil || sink.text() != "engine.b" {
		t.Fatalf("pinned: %q err=%v", sink.text(), err)
	}
	if err := h.SelectProvider("agent.runner", "engine.b"); err != nil {
		t.Fatal(err)
	}
	if sink, err := run(with("one")); err != nil || sink.text() != "engine.b" {
		t.Fatalf("after selecting engine.b: %q err=%v", sink.text(), err)
	}
	// An engine no agent uses is an agent by itself.
	if sink, err := run(with("engine.c")); err != nil || sink.text() != "engine.c" {
		t.Fatalf("engine as agent: %q err=%v", sink.text(), err)
	}
	// A chat from before agents existed names a runner plugin.
	if sink, err := run(map[string]any{"bindings": map[string]any{contracts.AgentRunner: "engine.c"}}); err != nil || sink.text() != "engine.c" {
		t.Fatalf("old binding: %q err=%v", sink.text(), err)
	}
	// A chosen agent that cannot run fails rather than quietly using another.
	for _, id := range []string{"gone", "broken"} {
		if sink, err := run(with(id)); err == nil || len(sink.parts) != 0 {
			t.Fatalf("%s: want an error, got %q", id, sink.text())
		}
	}
	// Only a running provider of a one-provider service can be selected.
	for _, c := range []struct{ iface, pid string }{{contracts.ChatBeforeSend, "engine.a"}, {contracts.AgentRunner, "missing"}} {
		if err := h.SelectProvider(c.iface, c.pid); err == nil {
			t.Errorf("SelectProvider(%s, %s): want an error", c.iface, c.pid)
		}
	}
}

func TestAgentResponderFallsBackWithoutEngine(t *testing.T) {
	h := NewHost([]string{t.TempDir()}, nil, t.TempDir(), Deps{})
	h.Start()
	defer h.Stop()
	sink := &recSink{meta: map[string]any{}}
	if err := (AgentResponder{Host: h, Fallback: echoFallback{}}).RespondStream(context.Background(), chat.Session{ID: "s"}, nil, sink); err != nil || sink.text() != "echo" {
		t.Fatalf("fallback: %q %v", sink.text(), err)
	}
}
