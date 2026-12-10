package agentkit

import (
	"strings"
	"testing"

	"github.com/thinagent-project/thinagent/pkg/contracts"
)

func user(id, text string) contracts.Message {
	return contracts.Message{ID: id, Role: "user", Text: text, Parts: []contracts.Part{{Type: "text", Text: text}}}
}

func reply(id, text string) contracts.Message {
	return contracts.Message{ID: id, Role: "assistant", Parts: []contracts.Part{{Type: "text", Text: text}}}
}

func checkpoint(id string, cp contracts.CheckpointData, after ...contracts.Part) contracts.Message {
	cp.Checkpoint = true
	parts := append([]contracts.Part{{Type: "text", Text: "summary shown", Data: cp.Map()}}, after...)
	return contracts.Message{ID: id, Role: "assistant", Parts: parts}
}

func contents(msgs []contracts.ChatMessage) []string {
	var out []string
	for _, m := range msgs[1:] {
		out = append(out, m.Role+":"+m.Content.(string))
	}
	return out
}

func TestWindowAfterAutoCheckpoint(t *testing.T) {
	sess := contracts.Session{Messages: []contracts.Message{
		user("u1", "one"), reply("a1", "r1"),
		user("u2", "two"), reply("a2", "r2"),
		user("u3", "three"),
		checkpoint("a3", contracts.CheckpointData{Summary: "S", KeepFrom: "u2"}, contracts.Part{Type: "text", Text: "r3"}),
		user("u4", "four"),
	}}
	msgs := History(sess, "SYS")
	if want := "SYS\n\n" + SummaryHeading + "S"; msgs[0].Content != want {
		t.Fatalf("system = %q", msgs[0].Content)
	}
	if got := strings.Join(contents(msgs), "|"); got != "user:two|assistant:r2|user:three|assistant:r3|user:four" {
		t.Fatalf("window = %s", got)
	}
}

func TestWindowAfterCompactCommand(t *testing.T) {
	sess := contracts.Session{Messages: []contracts.Message{
		user("u1", "one"), reply("a1", "r1"),
		user("u2", "two"), reply("a2", "r2"),
		user("u3", "/compact keep the API notes"),
		checkpoint("a3", contracts.CheckpointData{Summary: "S", KeepFrom: "u2", Command: true}),
		user("u4", "four"),
	}}
	if got := strings.Join(contents(History(sess, "SYS")), "|"); got != "user:two|assistant:r2|user:four" {
		t.Fatalf("window = %s", got)
	}
	// Without kept turns, only the messages after the checkpoint remain.
	sess.Messages[5] = checkpoint("a3", contracts.CheckpointData{Summary: "S", Command: true})
	if got := strings.Join(contents(History(sess, "SYS")), "|"); got != "user:four" {
		t.Fatalf("window without kept turns = %s", got)
	}
}

func TestHistoryReplaysTailNotes(t *testing.T) {
	sess := contracts.Session{
		Messages: []contracts.Message{user("u1", "one"), reply("a1", "r1"), user("u2", "two")},
		Meta:     map[string]any{contracts.SessionMetaTailNotes: map[string]any{"u1": "<context-update>x</context-update>"}},
	}
	first := History(sess, "SYS")
	again := History(sess, "SYS")
	if first[1].Content != "one\n\n<context-update>x</context-update>" || first[3].Content != "two" {
		t.Fatalf("notes = %v", contents(first))
	}
	if strings.Join(contents(first), "|") != strings.Join(contents(again), "|") {
		t.Fatal("history is not byte-identical between rebuilds")
	}
}

func TestShouldCompact(t *testing.T) {
	withMeta := func(meta map[string]any) contracts.Session {
		return contracts.Session{Messages: []contracts.Message{user("u1", "x"), {Role: "assistant", Meta: meta}, user("u2", "y")}}
	}
	if !ShouldCompact(withMeta(map[string]any{"contextTokens": float64(110000)}), 128000, 80) {
		t.Fatal("110k of 128k at 80% should compact")
	}
	if ShouldCompact(withMeta(map[string]any{"contextTokens": float64(90000)}), 128000, 80) {
		t.Fatal("90k of 128k at 80% should not compact")
	}
	if ShouldCompact(withMeta(map[string]any{"contextTokens": float64(127000)}), 128000, 0) {
		t.Fatal("0% means off")
	}
	// Older replies without contextTokens: single-call usage counts, multi-call does not.
	single := map[string]any{"steps": float64(1), "usage": map[string]any{"prompt_tokens": float64(120000)}}
	multi := map[string]any{"steps": float64(3), "usage": map[string]any{"prompt_tokens": float64(300000)}}
	if !ShouldCompact(withMeta(single), 128000, 80) || ShouldCompact(withMeta(multi), 128000, 80) {
		t.Fatal("fallback to usage is wrong")
	}
	if f, ok := ParseCompactCommand("  /compact  the build steps "); !ok || f != "the build steps" {
		t.Fatalf("parse = %q %v", f, ok)
	}
	if _, ok := ParseCompactCommand("/compacting"); ok {
		t.Fatal("/compacting is not the command")
	}
}

func TestTranscriptShortensToolOutput(t *testing.T) {
	long := strings.Repeat("y", maxTranscriptToolOutput+50)
	msgs := []contracts.Message{
		user("u1", "read it"),
		{Role: "assistant", Parts: []contracts.Part{
			{Type: "text", Text: "Reading."},
			{Type: "tool_call", Data: contracts.ToolCallData{Name: "read_file", Arguments: `{"path":"a"}`, Status: "done", Output: long}.Map()},
		}},
	}
	tr := Transcript("Earlier S", msgs)
	for _, want := range []string{"Earlier S", "### User\n\nread it", "[tool read_file {\"path\":\"a\"} -> done]", "[50 more characters]"} {
		if !strings.Contains(tr, want) {
			t.Errorf("transcript missing %q:\n%s", want, tr)
		}
	}
}
