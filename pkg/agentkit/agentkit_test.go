package agentkit

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/thinagent-project/thinagent/pkg/contracts"
)

func TestHistoryReplaysToolCalls(t *testing.T) {
	long := strings.Repeat("x", MaxHistoryToolOutput+10)
	sess := contracts.Session{Messages: []contracts.Message{
		{Role: "user", Parts: []contracts.Part{{Type: "text", Text: "list files"}}},
		{Role: "assistant", Parts: []contracts.Part{
			{Type: "text", Text: "Looking."},
			{ID: "p2", Type: "tool_call", Data: contracts.ToolCallData{CallID: "c1", Name: "list_dir", Arguments: `{"path":"."}`, Output: "a.go"}.Map()},
			{ID: "p3", Type: "tool_call", Data: contracts.ToolCallData{Name: "read_file", Output: long}.Map()},
			{Type: "text", Text: "Done."},
		}},
		{Role: "user", Text: "thanks"},
	}}
	msgs := History(sess, "SYS")
	roles := []string{}
	for _, m := range msgs {
		roles = append(roles, m.Role)
	}
	if got := strings.Join(roles, ","); got != "system,user,assistant,tool,tool,assistant,user" {
		t.Fatalf("roles = %s", got)
	}
	call := msgs[2]
	if call.Content != "Looking." || len(call.ToolCalls) != 2 || call.ToolCalls[0].ID != "c1" ||
		call.ToolCalls[1].ID != "p3" || call.ToolCalls[1].Function.Arguments != "{}" {
		t.Fatalf("assistant tool turn = %+v", call)
	}
	if out := msgs[4].Content.(string); !strings.HasSuffix(out, "[truncated in history]") || len(out) > MaxHistoryToolOutput+40 {
		t.Fatalf("long output not truncated: %d chars", len(out))
	}
	if msgs[5].Content != "Done." || msgs[6].Content != "thanks" {
		t.Fatalf("tail = %+v", msgs[5:])
	}
}

func TestHistoryTellsAboutAnInterruptedReply(t *testing.T) {
	for name, parts := range map[string][]contracts.Part{"with work": {{Type: "text", Text: "Looking."}}, "empty": nil} {
		msgs := History(contracts.Session{Messages: []contracts.Message{
			{Role: "user", Text: "go"}, {Role: "assistant", Parts: parts, Status: contracts.StatusInterrupted}, {Role: "user", Text: "continue"},
		}}, "SYS")
		n := len(msgs)
		if msgs[n-1].Content != "continue" || !strings.Contains(msgs[n-2].Content.(string), "closed or crashed") {
			t.Errorf("%s: %+v", name, msgs)
		}
	}
}

func TestHistoryTellsAboutAFailedReply(t *testing.T) {
	sess := contracts.Session{Messages: []contracts.Message{
		{Role: "user", Text: "go"},
		{Role: "assistant", Status: contracts.StatusError, Error: "no key"}, // nothing was written
		{Role: "user", Text: "go"},
		{Role: "assistant", Parts: []contracts.Part{{Type: "text", Text: "Half"}}, Status: contracts.StatusError, Error: "provider down"},
	}}
	msgs := History(sess, "SYS")
	if len(msgs) != 5 || !strings.Contains(msgs[4].Content.(string), "provider down") {
		t.Fatalf("%+v", msgs)
	}
}

func TestStreamsRouteByID(t *testing.T) {
	var s Streams
	var got []string
	id, closeStream := s.Open("llm", func(raw json.RawMessage) { got = append(got, string(raw)) })
	ev := func(stream, payload string) json.RawMessage {
		b, _ := json.Marshal(map[string]any{"streamId": stream, "payload": json.RawMessage(payload)})
		return b
	}
	s.Handle(ev(id, `{"a":1}`))
	s.Handle(ev("other", `{"b":2}`))
	closeStream()
	s.Handle(ev(id, `{"c":3}`))
	if len(got) != 1 || got[0] != `{"a":1}` {
		t.Fatalf("got %v", got)
	}
}
