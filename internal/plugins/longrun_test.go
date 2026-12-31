package plugins

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/thinagent-project/thinagent/internal/chat"
	"github.com/thinagent-project/thinagent/pkg/agentkit"
	"github.com/thinagent-project/thinagent/pkg/contracts"
)

// longRun is a chat with a scripted model, to see how runs of many steps go.
type longRun struct {
	mu       sync.Mutex
	requests []contracts.CompleteRequest // main-loop calls
	judged   []string                    // bodies sent to the decision model
	summary  int                         // compaction calls
	sink     *recSink
	host     *Host
	folder   string             // the project folder
	raw      func(n int) string // when set, the whole body of the n-th main-loop answer
}

// step answers the n-th main-loop call (from 1): a path to read, or "" and text.
// stuck answers the decision model; nil makes it unavailable.
func startLongRun(t *testing.T, settings memStore, step func(n int) (path, text string), usage func(n int) int, stuck func(n int) float64) (*longRun, func(sess chat.Session) error) {
	t.Helper()
	lr := &longRun{sink: &recSink{meta: map[string]any{}}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		lr.mu.Lock()
		defer lr.mu.Unlock()
		switch {
		case strings.HasSuffix(r.URL.Path, "/alpha/decisions"):
			lr.judged = append(lr.judged, string(b))
			if stuck == nil {
				http.Error(w, "{}", http.StatusNotFound)
				return
			}
			fmt.Fprintf(w, `{"model":"j","answers":{"stuck":{"type":"noul","noul":%g}}}`, stuck(len(lr.judged)))
		case strings.HasSuffix(r.URL.Path, "/chat/completions"):
			var req contracts.CompleteRequest
			_ = json.Unmarshal(b, &req)
			delta := map[string]any{}
			tokens := 100
			if strings.HasPrefix(fmt.Sprint(req.Messages[0].Content), "You compact") {
				lr.summary++
				delta["content"] = fmt.Sprintf("SUMMARY %d", lr.summary)
			} else {
				lr.requests = append(lr.requests, req)
				n := len(lr.requests)
				if lr.raw != nil {
					fmt.Fprint(w, lr.raw(n))
					return
				}
				if usage != nil {
					tokens = usage(n)
				}
				path, text := step(n)
				delta["content"] = text
				if path != "" {
					args, _ := json.Marshal(map[string]string{"path": path})
					delta["tool_calls"] = []any{map[string]any{"index": 0, "id": fmt.Sprintf("c%d", n), "type": "function", "function": map[string]any{"name": "read_file", "arguments": string(args)}}}
				}
			}
			d, _ := json.Marshal(map[string]any{"model": "m", "choices": []any{map[string]any{"delta": delta}}})
			fmt.Fprintf(w, "data: %s\n\ndata: {\"choices\":[],\"usage\":{\"prompt_tokens\":%d}}\n\ndata: [DONE]\n\n", d, tokens)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	store := memStore{"plugin.core.provider.openrouter.baseUrl": srv.URL, "plugin.core.provider.openrouter.model": "m"}
	for k, v := range settings {
		store[k] = v
	}
	secs := memSecrets{}
	_ = secs.Set("core.provider.openrouter", "apiKey", "sk-test-key")
	h := NewHost(nil, coreExceptA2A(), t.TempDir(), Deps{Settings: store.all, SetSetting: store.set, Secrets: secs})
	h.Start()
	t.Cleanup(h.Stop)
	lr.host = h
	proj := &chat.Project{ID: "p", Name: "P", RootPath: t.TempDir()}
	lr.folder = proj.RootPath
	for i := range 200 {
		if err := os.WriteFile(filepath.Join(proj.RootPath, fmt.Sprintf("f%d.txt", i)), fmt.Appendf(nil, "content %d", i), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return lr, func(sess chat.Session) error {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return AgentResponder{Host: h}.RespondStream(ctx, sess, proj, lr.sink)
	}
}

func ask(text string) chat.Session {
	return chat.Session{ID: "s", ProjectID: "p", Messages: []chat.Message{{ID: "u1", Role: chat.RoleUser, Text: text}}}
}

func (lr *longRun) notices() []string {
	var out []string
	for _, p := range lr.sink.parts {
		if p.Type == contracts.PartNotice {
			out = append(out, fmt.Sprint(p.Data["title"]))
		}
	}
	return out
}

func lastMessage(r contracts.CompleteRequest) string {
	return fmt.Sprint(r.Messages[len(r.Messages)-1].Content)
}

// A run that keeps finding new things is never cut off.
func TestLongRunHasNoLimit(t *testing.T) {
	lr, run := startLongRun(t, nil, func(n int) (string, string) {
		if n <= 150 {
			return fmt.Sprintf("f%d.txt", n), ""
		}
		return "", "All read."
	}, nil, func(int) float64 { return 0.1 })
	if err := run(ask("read everything")); err != nil {
		t.Fatal(err)
	}
	if len(lr.requests) != 151 || len(lr.notices()) != 0 {
		t.Fatalf("%d model calls, notices %v", len(lr.requests), lr.notices())
	}
	if len(lr.judged) != 6 { // every 25 steps
		t.Fatalf("judge asked %d times", len(lr.judged))
	}
	if strings.Contains(lr.judged[0], "content 1") {
		t.Fatal("the judge was shown tool output")
	}
}

// A run that goes in circles is told so twice, then ended with a report.
func TestStuckRunIsRedirectedThenStopped(t *testing.T) {
	for name, stuck := range map[string]func(int) float64{
		"judged":   func(int) float64 { return 0.95 },
		"no judge": nil,
		// Even a judge that sees no problem cannot let an endless loop go on.
		"wrong judge": func(int) float64 { return 0 },
	} {
		t.Run(name, func(t *testing.T) {
			lr, run := startLongRun(t, nil, func(n int) (string, string) { return "f1.txt", "Checking." }, nil, stuck)
			if err := run(ask("fix it")); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(lr.notices(), ","); got != "Agent redirected,Agent redirected,Run stopped" {
				t.Fatalf("notices: %s", got)
			}
			want := 13 // 3 times 4 identical calls, and the report
			if name == "wrong judge" {
				want = 3*13 + 1
			}
			if len(lr.requests) != want {
				t.Fatalf("%d model calls, want %d", len(lr.requests), want)
			}
			last := lr.requests[len(lr.requests)-1]
			if m := lastMessage(last); !strings.Contains(m, "has ended this run") || !strings.Contains(m, "same results") || len(last.Tools) == 0 {
				t.Fatalf("last request: %d tools, %s", len(last.Tools), m)
			}
			// The next turn sees the same messages, so the agent knows why it stopped.
			var past []contracts.Part
			for _, p := range lr.sink.parts {
				past = append(past, contracts.Part(p))
			}
			hist := agentkit.History(contracts.Session{Messages: []contracts.Message{{Role: "user", Text: "fix it"}, {Role: "assistant", Parts: past}}}, "S")
			said := 0
			for _, m := range hist {
				if c := fmt.Sprint(m.Content); m.Role == "user" && strings.HasPrefix(c, "[Automatic message from the app]") {
					said++
				}
			}
			if said != 3 {
				t.Fatalf("history repeats %d of 3 app messages", said)
			}
		})
	}
}

// An agent that listens to the note goes on as if nothing had happened.
func TestRedirectedRunRecovers(t *testing.T) {
	lr, run := startLongRun(t, nil, func(n int) (string, string) {
		switch {
		case n <= 4:
			return "f1.txt", ""
		case n <= 60:
			return fmt.Sprintf("f%d.txt", n), ""
		}
		return "", "Done."
	}, nil, func(n int) float64 {
		if n == 1 {
			return 0.9
		}
		return 0.1
	})
	if err := run(ask("go")); err != nil {
		t.Fatal(err)
	}
	if got := lr.notices(); len(got) != 1 || len(lr.requests) != 61 {
		t.Fatalf("%d calls, notices %v", len(lr.requests), got)
	}
	if !strings.Contains(lastMessage(lr.requests[4]), "You seem to be stuck") {
		t.Fatalf("not told: %s", lastMessage(lr.requests[4]))
	}
}

// Turned off, nothing interferes; the hook is there for another plugin to use.
func TestProgressReviewCanBeOff(t *testing.T) {
	lr, run := startLongRun(t, memStore{"plugin.core.overseer.progressReview": false}, func(n int) (string, string) {
		if n <= 40 {
			return "f1.txt", ""
		}
		return "", "Done."
	}, nil, nil)
	if err := run(ask("go")); err != nil {
		t.Fatal(err)
	}
	if len(lr.requests) != 41 || len(lr.notices()) != 0 || len(lr.judged) != 0 {
		t.Fatalf("%d calls, %v, judged %d", len(lr.requests), lr.notices(), len(lr.judged))
	}
}

// A run that fills the context window is compacted on the way, more than once if
// needed, and what the model saw last is what the next turn rebuilds.
func TestLongRunIsCompactedOnTheWay(t *testing.T) {
	calls := 0 // since the last compaction
	lr, run := startLongRun(t, memStore{"plugin.core.agent.contextWindow": float64(10000)}, func(n int) (string, string) {
		if n <= 40 {
			return fmt.Sprintf("f%d.txt", n), ""
		}
		return "", "Done."
	}, func(n int) int { calls++; return calls * 500 }, func(int) float64 { return 0 })
	// The scripted usage drops when the request became short again.
	base := 0
	usage := func(req contracts.CompleteRequest) int { return len(req.Messages) }
	if err := run(ask("read everything, whatever it takes")); err != nil {
		t.Fatal(err)
	}
	compactions := 0
	for i, r := range lr.requests {
		if i > 0 && usage(r) < base {
			compactions++
			sys := fmt.Sprint(r.Messages[0].Content)
			if !strings.Contains(sys, fmt.Sprintf("SUMMARY %d", compactions)) || strings.Contains(sys, fmt.Sprintf("SUMMARY %d", compactions-1)) {
				t.Fatalf("compaction %d: system prompt ends %q", compactions, sys[max(0, len(sys)-80):])
			}
			if len(r.Messages) != 3 || !strings.HasPrefix(fmt.Sprint(r.Messages[1].Content), "read everything, whatever it takes") || !strings.Contains(lastMessage(r), "do not start over") {
				t.Fatalf("compaction %d: %d messages, last %q", compactions, len(r.Messages), lastMessage(r))
			}
		}
		base = usage(r)
	}
	if compactions < 2 || compactions != lr.summary {
		t.Fatalf("%d compactions, %d summaries", compactions, lr.summary)
	}
	var past []contracts.Part
	for _, p := range lr.sink.parts {
		past = append(past, contracts.Part(p))
	}
	last := lr.requests[len(lr.requests)-1]
	hist := agentkit.History(contracts.Session{Messages: []contracts.Message{{ID: "u1", Role: "user", Text: "read everything, whatever it takes"}, {Role: "assistant", Parts: past}}}, "S")
	// The next turn starts from the last compaction too, with the same content.
	// (Tool calls in a row become one message there, so compare without the calls.)
	texts := func(msgs []contracts.ChatMessage) string {
		var out []string
		for _, m := range msgs[1:] {
			if c, _ := m.Content.(string); c != "" && m.Role != "assistant" {
				out = append(out, m.Role+": "+c)
			}
		}
		return strings.Join(out, "\n")
	}
	got, want := texts(hist), texts(last.Messages)
	if request, _, _ := strings.Cut(want, "\n"); !strings.HasPrefix(want, "user: read everything") || strings.TrimPrefix(want, request) != got[strings.Index(got, "\n"):] {
		t.Fatalf("history:\n%s\n\nlast request:\n%s", got, want)
	}
	if hist[0].Content == "S" || !strings.HasSuffix(fmt.Sprint(hist[0].Content), fmt.Sprintf("SUMMARY %d", compactions)) {
		t.Fatalf("history starts from another summary: %v", hist[0].Content)
	}
}
