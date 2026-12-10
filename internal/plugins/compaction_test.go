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

	"github.com/thinagent-project/thinagent/internal/chat"
	"github.com/thinagent-project/thinagent/pkg/agentkit"
	"github.com/thinagent-project/thinagent/pkg/contracts"
)

func TestCompaction(t *testing.T) {
	dir, _ := filepath.Abs("../../plugins")
	for _, bin := range []string{"core.agent/bin/agent.exe", "core.provider.openrouter/bin/openrouter.exe"} {
		if _, err := os.Stat(filepath.Join(dir, bin)); err != nil {
			t.Skip("core plugins not built: " + bin)
		}
	}

	var (
		mu          sync.Mutex
		requests    []map[string]any
		headers     []http.Header
		failSummary bool
	)
	isSummary := func(req map[string]any) bool {
		sys, _ := req["messages"].([]any)[0].(map[string]any)["content"].(string)
		return strings.HasPrefix(sys, "You compact a conversation")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r) // the provider's model catalogue warm-up
			return
		}
		b, _ := io.ReadAll(r.Body)
		var req map[string]any
		_ = json.Unmarshal(b, &req)
		mu.Lock()
		requests = append(requests, req)
		headers = append(headers, r.Header.Clone())
		fail := failSummary
		mu.Unlock()
		text := "Reply after compaction."
		if isSummary(req) {
			if fail {
				http.Error(w, `{"error":{"message":"boom"}}`, http.StatusInternalServerError)
				return
			}
			text = "## Goal\\nShip the thing."
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"model\":\"mock/m\",\"provider\":\"MockCloud\",\"choices\":[{\"delta\":{\"content\":\"%s\"}}]}\n\n", text)
		fmt.Fprint(w, `data: {"choices":[],"usage":{"prompt_tokens":5000,"completion_tokens":20,"total_tokens":5020}}`+"\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	store := memStore{"plugin.core.provider.openrouter.baseUrl": srv.URL}
	secs := memSecrets{}
	_ = secs.Set("core.provider.openrouter", "apiKey", "sk-test")
	var metaMu sync.Mutex
	metaSets := map[string][]any{}
	h := NewHost([]string{dir}, t.TempDir(), Deps{
		Settings: store.all, SetSetting: store.set, Secrets: secs,
		SetSessionMeta: func(_ string, key string, val any) error {
			metaMu.Lock()
			metaSets[key] = append(metaSets[key], val)
			metaMu.Unlock()
			return nil
		},
	})
	h.Start()
	defer h.Stop()
	r := AgentResponder{Host: h}

	history := func(last string, lastMeta map[string]any) chat.Session {
		msg := func(id string, role chat.Role, text string) chat.Message {
			return chat.Message{ID: id, Role: role, Text: text, Parts: []chat.Part{{ID: id + "p", Type: "text", Text: text}}}
		}
		a3 := msg("a3", chat.RoleAssistant, "answer three")
		a3.Meta = lastMeta
		return chat.Session{ID: "s1", Meta: map[string]any{contracts.SessionMetaSystemPromptSnapshot: "FROZEN"}, Messages: []chat.Message{
			msg("u1", chat.RoleUser, "question one"), msg("a1", chat.RoleAssistant, "answer one"),
			msg("u2", chat.RoleUser, "question two"), msg("a2", chat.RoleAssistant, "answer two"),
			msg("u3", chat.RoleUser, "question three"), a3,
			msg("u4", chat.RoleUser, last),
		}}
	}
	run := func(sess chat.Session) (*recSink, error) {
		mu.Lock()
		requests, headers = nil, nil
		mu.Unlock()
		metaMu.Lock()
		metaSets = map[string][]any{}
		metaMu.Unlock()
		sink := &recSink{meta: map[string]any{}}
		return sink, r.RespondStream(context.Background(), sess, nil, sink)
	}
	checkpointOf := func(sink *recSink) (contracts.CheckpointData, bool) {
		for _, p := range sink.parts {
			if cp, ok := contracts.ParseCheckpointData(p.Data); ok {
				return cp, true
			}
		}
		return contracts.CheckpointData{}, false
	}

	// Automatic: the last reply used 110k of the 128k fallback window (>= 80%).
	sink, err := run(history("question four", map[string]any{"contextTokens": float64(110000)}))
	if err != nil {
		t.Fatal(err)
	}
	if len(requests) != 2 || !isSummary(requests[0]) || requests[0]["tools"] != nil {
		t.Fatalf("want a tool-less summary request, then the turn; got %d requests", len(requests))
	}
	transcript := requests[0]["messages"].([]any)[1].(map[string]any)["content"].(string)
	if !strings.Contains(transcript, "question one") || strings.Contains(transcript, "question two") {
		t.Fatalf("summary should cover only the exchanges before the kept 2:\n%s", transcript)
	}
	turn := requests[1]["messages"].([]any)
	sys := turn[0].(map[string]any)["content"].(string)
	if strings.Contains(sys, "FROZEN") || !strings.Contains(sys, agentkit.SummaryHeading+"## Goal\nShip the thing.") {
		t.Fatalf("system prompt should be rebuilt and end with the summary:\n%s", sys)
	}
	var users []string
	for _, m := range turn[1:] {
		if mm := m.(map[string]any); mm["role"] == "user" {
			users = append(users, mm["content"].(string))
		}
	}
	if strings.Join(users, "|") != "question two|question three|question four" {
		t.Fatalf("turn users = %v", users)
	}
	cp, ok := checkpointOf(sink)
	if !ok || cp.KeepFrom != "u2" || cp.Command || sink.parts[0].Type != contracts.PartNotice {
		t.Fatalf("checkpoint = %+v %v (part type %q)", cp, ok, sink.parts[0].Type)
	}
	notice := sink.parts[0]
	if notice.Data["status"] != contracts.NoticeDone || !strings.HasPrefix(notice.Data["title"].(string), "Conversation compacted · 2 earlier messages summarised") ||
		!strings.Contains(notice.Text, "Ship the thing.") {
		t.Fatalf("notice = %+v", notice)
	}
	// Both calls carry the session id (sticky provider routing) and ask for the upstream name.
	for i, req := range requests {
		if req["session_id"] != "s1" || headers[i].Get("X-OpenRouter-Metadata") != "enabled" {
			t.Fatalf("request %d: session_id=%v metadata=%q", i, req["session_id"], headers[i].Get("X-OpenRouter-Metadata"))
		}
	}
	if sink.meta[contracts.MetaUpstream] != "MockCloud" {
		t.Fatalf("upstream meta = %v", sink.meta[contracts.MetaUpstream])
	}
	if !strings.Contains(sink.text(), "Reply after compaction.") {
		t.Fatalf("reply missing: %q", sink.text())
	}
	if sets := metaSets[contracts.SessionMetaSystemPromptSnapshot]; len(sets) != 2 || sets[0] != nil || sets[1] == nil {
		t.Fatalf("snapshot should be cleared, then frozen again: %v", sets)
	}
	if sink.meta[contracts.MetaContextTokens] != float64(5000) {
		t.Fatalf("contextTokens meta = %v", sink.meta[contracts.MetaContextTokens])
	}

	// Below the threshold nothing is compacted.
	if _, err := run(history("question four", map[string]any{"contextTokens": float64(50000)})); err != nil || len(requests) != 1 || isSummary(requests[0]) {
		t.Fatalf("below threshold: %d requests, err %v", len(requests), err)
	}

	// Manual: /compact with a focus, and no turn afterwards.
	sink, err = run(history("/compact the shipping plan", nil))
	if err != nil {
		t.Fatal(err)
	}
	if len(requests) != 1 || !isSummary(requests[0]) ||
		!strings.Contains(requests[0]["messages"].([]any)[1].(map[string]any)["content"].(string), "focus on: the shipping plan") {
		t.Fatalf("manual compaction requests = %d", len(requests))
	}
	if cp, ok := checkpointOf(sink); !ok || !cp.Command {
		t.Fatalf("manual checkpoint = %+v %v", cp, ok)
	}

	// A failed summary leaves the session as it was.
	mu.Lock()
	failSummary = true
	mu.Unlock()
	sink, err = run(history("/compact", nil))
	if err == nil {
		t.Fatal("want an error")
	}
	if _, ok := checkpointOf(sink); ok || len(metaSets[contracts.SessionMetaSystemPromptSnapshot]) != 0 {
		t.Fatalf("failed compaction changed the session: parts=%+v meta=%v", sink.parts, metaSets)
	}
	if len(sink.parts) != 1 || sink.parts[0].Data["status"] != contracts.NoticeError {
		t.Fatalf("a failed compaction should end as an error notice: %+v", sink.parts)
	}
}
