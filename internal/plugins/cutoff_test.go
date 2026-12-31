package plugins

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/thinagent-project/thinagent/internal/chat"
	"github.com/thinagent-project/thinagent/pkg/agentkit"
	"github.com/thinagent-project/thinagent/pkg/contracts"
)

// answerBody is one streamed answer. An empty finish leaves the stream without an end.
func answerBody(text, tool, args, finish string) string {
	delta := map[string]any{"content": text}
	if tool != "" {
		delta["tool_calls"] = []any{map[string]any{"index": 0, "id": "c1", "type": "function", "function": map[string]any{"name": tool, "arguments": args}}}
	}
	d, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": delta}}})
	out := fmt.Sprintf("data: %s\n\n", d)
	if finish != "" {
		out += fmt.Sprintf("data: {\"choices\":[{\"delta\":{},\"finish_reason\":%q}]}\n\ndata: [DONE]\n\n", finish)
	}
	return out
}

func (lr *longRun) text() string {
	out := ""
	for _, p := range lr.sink.parts {
		if p.Type == contracts.PartText {
			out += p.Text
		}
	}
	return out
}

func (lr *longRun) toolCalls() (n int) {
	for _, p := range lr.sink.parts {
		if p.Type == contracts.PartToolCall {
			n++
		}
	}
	return n
}

func cutOffRun(t *testing.T, raw func(n int) string) (*longRun, error) {
	t.Helper()
	lr, run := startLongRun(t, nil, nil, nil, nil)
	lr.raw = raw
	return lr, run(ask("write it"))
}

func TestCutOffAnswerIsContinued(t *testing.T) {
	for name, c := range map[string]struct{ finish, title string }{
		"output limit":    {"length", "Output limit reached, response continued"},
		"connection lost": {"", "Connection problem, response continued"},
	} {
		t.Run(name, func(t *testing.T) {
			lr, err := cutOffRun(t, func(n int) string {
				if n == 1 {
					return answerBody("one two ", "", "", c.finish)
				}
				return answerBody("three", "", "", "stop")
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := lr.notices(); len(got) != 1 || got[0] != c.title {
				t.Fatalf("notices %v", got)
			}
			if lr.text() != "one two three" || len(lr.requests) != 2 {
				t.Fatalf("%d calls, text %q", len(lr.requests), lr.text())
			}
			msgs := lr.requests[1].Messages
			if msgs[len(msgs)-2].Content != "one two " || !strings.Contains(lastMessage(lr.requests[1]), "Continue exactly where it stops") {
				t.Fatalf("the agent was sent %+v", msgs[len(msgs)-2:])
			}
			// The next turn sees the same messages, so the prompt cache stays valid.
			sess := contracts.Session{Messages: []contracts.Message{{Role: "user", Text: "write it"}, {Role: "assistant", Parts: contractParts(lr.sink.parts)}}}
			hist := agentkit.History(sess, "")
			if hist[2].Content != msgs[len(msgs)-2].Content || hist[3].Content != msgs[len(msgs)-1].Content {
				t.Fatalf("history differs: %+v", hist[2:])
			}
		})
	}
}

func contractParts(parts []chat.Part) []contracts.Part {
	b, _ := json.Marshal(parts)
	var out []contracts.Part
	_ = json.Unmarshal(b, &out)
	return out
}

// Half a tool call must not run, and neither may one that only looks complete.
func TestCutOffToolCallIsNotRun(t *testing.T) {
	for name, args := range map[string]string{
		"half written":   `{"path":"cut.txt","content":"half of i`,
		"looks complete": `{"path":"cut.txt","content":""}`,
	} {
		t.Run(name, func(t *testing.T) {
			lr, err := cutOffRun(t, func(n int) string {
				switch n {
				case 1:
					return answerBody("", "write_file", args, "length")
				case 2:
					return answerBody("", "write_file", `{"path":"whole.txt","content":"all"}`, "tool_calls")
				}
				return answerBody("Written.", "", "", "stop")
			})
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(lastMessage(lr.requests[1]), "were not run") {
				t.Fatalf("the agent was told %q", lastMessage(lr.requests[1]))
			}
			if lr.toolCalls() != 1 || lr.text() != "Written." {
				t.Fatalf("%d tool calls, text %q", lr.toolCalls(), lr.text())
			}
			if _, err := os.Stat(filepath.Join(lr.folder, "cut.txt")); !os.IsNotExist(err) {
				t.Fatal("the cut-off call wrote a file")
			}
			if b, _ := os.ReadFile(filepath.Join(lr.folder, "whole.txt")); string(b) != "all" {
				t.Fatalf("whole.txt holds %q", b)
			}
		})
	}
}

// What cannot be continued ends as an error, never as a finished reply.
func TestIncompleteReplyIsAnError(t *testing.T) {
	for name, c := range map[string]struct {
		finish, err string
		calls       int
	}{
		"never ends":     {"length", "cut off 6 times in a row", 6},
		"content filter": {"content_filter", "content filter", 1},
	} {
		t.Run(name, func(t *testing.T) {
			lr, err := cutOffRun(t, func(int) string { return answerBody("again ", "", "", c.finish) })
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Fatalf("error %v", err)
			}
			if len(lr.requests) != c.calls || lr.text() != strings.Repeat("again ", c.calls) {
				t.Fatalf("%d calls, text %q", len(lr.requests), lr.text())
			}
			if lr.sink.meta[contracts.MetaSteps] == nil {
				t.Fatal("what the run used was not recorded")
			}
		})
	}
}

// The limit is for cut-offs in a row: a long run may have many.
func TestCutOffsAreCountedInARow(t *testing.T) {
	lr, err := cutOffRun(t, func(n int) string {
		switch {
		case n > 20:
			return answerBody("Done.", "", "", "stop")
		case n%2 == 1:
			return answerBody("", "", "", "length")
		}
		return answerBody("", "read_file", fmt.Sprintf(`{"path":"f%d.txt"}`, n), "tool_calls")
	})
	if err != nil || lr.toolCalls() != 10 || len(lr.notices()) != 10 {
		t.Fatalf("%v, %d tool calls, notices %v", err, lr.toolCalls(), lr.notices())
	}
}
