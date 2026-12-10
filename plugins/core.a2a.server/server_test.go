package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeBackend struct {
	mu       sync.Mutex
	projects []thinagentProject
	sessions map[string]*thinagentSession
	meta     map[string]map[string]any
	canceled map[string]bool
	seq      int
}

func newFakeBackend() *fakeBackend {
	return &fakeBackend{
		sessions: map[string]*thinagentSession{},
		meta:     map[string]map[string]any{},
		canceled: map[string]bool{},
	}
}

func (f *fakeBackend) ListProjects() ([]thinagentProject, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]thinagentProject, len(f.projects))
	copy(out, f.projects)
	return out, nil
}

func (f *fakeBackend) CreateProject(name, rootPath string) (thinagentProject, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seq++
	p := thinagentProject{ID: fmt.Sprintf("proj-%d", f.seq), Name: name, RootPath: rootPath}
	f.projects = append(f.projects, p)
	return p, nil
}

func (f *fakeBackend) StartRun(sessionID, projectID, text, _ string) (thinagentRunStart, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seq++
	if sessionID == "" {
		sessionID = fmt.Sprintf("sess-%d", f.seq)
		f.sessions[sessionID] = &thinagentSession{
			ID:        sessionID,
			ProjectID: projectID,
			Title:     text,
		}
	}
	sess := f.sessions[sessionID]
	runID := fmt.Sprintf("run-%d", f.seq)
	msgID := fmt.Sprintf("msg-%d", f.seq)
	sess.Messages = append(sess.Messages,
		thinagentMessage{ID: "u-" + msgID, Role: "user", Text: text, Parts: []thinagentPart{{ID: "p0", Type: "text", Text: text}}},
		thinagentMessage{ID: msgID, Role: "assistant", Status: "streaming", Parts: []thinagentPart{}},
	)
	return thinagentRunStart{RunID: runID, MessageID: msgID, Session: *sess}, nil
}

func (f *fakeBackend) completeMessage(sessionID, msgID, reply, status string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sess := f.sessions[sessionID]
	if sess == nil {
		return
	}
	for i := range sess.Messages {
		if sess.Messages[i].ID == msgID {
			sess.Messages[i].Status = status
			sess.Messages[i].Text = reply
			sess.Messages[i].Parts = []thinagentPart{
				{ID: "t1", Type: "tool_call", Data: map[string]any{"name": "read_file", "status": "done"}},
				{ID: "p1", Type: "text", Text: reply},
			}
		}
	}
}

func (f *fakeBackend) CancelRun(runID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.canceled[runID] = true
	return nil
}

func (f *fakeBackend) ActiveRuns() ([]thinagentActiveRun, error) { return nil, nil }

func (f *fakeBackend) GetSession(sessionID string) (thinagentSession, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.sessions[sessionID]
	if !ok {
		return thinagentSession{}, fmt.Errorf("not found")
	}
	return *s, nil
}

func (f *fakeBackend) SetSessionMeta(sessionID, key string, val any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.meta[sessionID] == nil {
		f.meta[sessionID] = map[string]any{}
	}
	f.meta[sessionID][key] = val
	return nil
}

func postRPC(t *testing.T, url, token, method string, params any) rpcResponse {
	t.Helper()
	b, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  method,
		"params":  params,
	})
	req, _ := http.NewRequest(http.MethodPost, url+"/", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", method, err)
	}
	defer resp.Body.Close()
	var out rpcResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode %s: %v", method, err)
	}
	return out
}

func TestAgentCardAndAuth(t *testing.T) {
	fb := newFakeBackend()
	srv := NewServer(fb, Config{BaseURL: "http://127.0.0.1:19420", AuthToken: "secret-123", AutoCreateProject: true})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Agent Card should be readable via GET.
	resp, err := http.Get(ts.URL + "/.well-known/agent-card.json")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	var card map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&card); err != nil {
		t.Fatal(err)
	}
	if card["name"] != "ThinAgent" {
		t.Fatalf("unexpected card name: %v", card["name"])
	}

	// Missing auth token must be rejected on POST.
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tasks/list"}`))
	unauthResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", unauthResp.StatusCode)
	}

	// Valid token succeeds.
	okRes := postRPC(t, ts.URL, "secret-123", "tasks/list", map[string]any{})
	if okRes.Error != nil {
		t.Fatalf("unexpected error with valid token: %+v", okRes.Error)
	}
}

func TestSendGetFollowUpAndCancel(t *testing.T) {
	fb := newFakeBackend()
	srv := NewServer(fb, Config{AutoCreateProject: true})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Send non-blocking task with a projectPath -> auto-creates project.
	res := postRPC(t, ts.URL, "", "message/send", map[string]any{
		"message": map[string]any{
			"role":  "user",
			"parts": []map[string]any{{"kind": "text", "text": "write unit tests"}},
		},
		"metadata": map[string]any{
			"projectPath": `C:\Work\demo`,
			"source":      "claude-code",
		},
	})
	if res.Error != nil {
		t.Fatalf("message/send error: %+v", res.Error)
	}
	raw, _ := json.Marshal(res.Result)
	var task a2aTask
	_ = json.Unmarshal(raw, &task)
	if task.ID == "" || task.ContextID == "" {
		t.Fatalf("expected taskId and contextId, got %+v", task)
	}
	if task.Status.State != "working" {
		t.Fatalf("expected working, got %s", task.Status.State)
	}
	if len(fb.projects) != 1 {
		t.Fatalf("expected 1 auto-created project, got %d", len(fb.projects))
	}

	// 2. Simulate completion event and verify tasks/get returns artifacts + completed state.
	msgID := task.Metadata["messageId"].(string)
	fb.completeMessage(task.ContextID, msgID, "All tests pass.", "done")
	srv.OnRunEvent(thinagentRunEvent{
		Type:      "run.finished",
		RunID:     task.ID,
		SessionID: task.ContextID,
		MessageID: msgID,
		Status:    "done",
	})

	getRes := postRPC(t, ts.URL, "", "tasks/get", map[string]any{"id": task.ID})
	if getRes.Error != nil {
		t.Fatalf("tasks/get error: %+v", getRes.Error)
	}
	raw, _ = json.Marshal(getRes.Result)
	var doneTask a2aTask
	_ = json.Unmarshal(raw, &doneTask)
	if doneTask.Status.State != "completed" {
		t.Fatalf("expected completed, got %s", doneTask.Status.State)
	}
	if len(doneTask.Artifacts) < 2 {
		t.Fatalf("expected response + tool_activity artifacts, got %+v", doneTask.Artifacts)
	}

	// 3. Follow-up message reusing contextId should stay in the same ThinAgent session.
	followRes := postRPC(t, ts.URL, "", "message/send", map[string]any{
		"message": map[string]any{
			"role":      "user",
			"contextId": task.ContextID,
			"parts":     []map[string]any{{"kind": "text", "text": "now add edge cases"}},
		},
	})
	if followRes.Error != nil {
		t.Fatalf("follow-up error: %+v", followRes.Error)
	}
	raw, _ = json.Marshal(followRes.Result)
	var task2 a2aTask
	_ = json.Unmarshal(raw, &task2)
	if task2.ContextID != task.ContextID {
		t.Fatalf("expected same contextId %s, got %s", task.ContextID, task2.ContextID)
	}

	// 4. Cancel task2.
	cancelRes := postRPC(t, ts.URL, "", "tasks/cancel", map[string]any{"id": task2.ID})
	if cancelRes.Error != nil {
		t.Fatalf("tasks/cancel error: %+v", cancelRes.Error)
	}
	if !fb.canceled[task2.ID] {
		t.Fatalf("expected backend CancelRun to be called for %s", task2.ID)
	}
}

func TestMessageStreamSSE(t *testing.T) {
	fb := newFakeBackend()
	srv := NewServer(fb, Config{AutoCreateProject: true})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	body := `{"jsonrpc":"2.0","id":7,"method":"message/stream","params":{"message":{"role":"user","parts":[{"kind":"text","text":"stream me"}]}}}`
	resp, err := http.Post(ts.URL+"/", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("expected text/event-stream, got %q", ct)
	}

	// Read first SSE event (initial task snapshot) to get runId/sessionId.
	sc := bufio.NewScanner(resp.Body)
	readSSE := func() rpcResponse {
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "data: ") {
				var out rpcResponse
				if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &out); err != nil {
					t.Fatalf("bad SSE JSON: %v", err)
				}
				return out
			}
		}
		t.Fatalf("SSE stream ended early: %v", sc.Err())
		return rpcResponse{}
	}

	first := readSSE()
	raw, _ := json.Marshal(first.Result)
	var initial a2aTask
	_ = json.Unmarshal(raw, &initial)
	msgID := initial.Metadata["messageId"].(string)

	// Emit a delta and completion from another goroutine.
	go func() {
		time.Sleep(15 * time.Millisecond)
		srv.OnRunEvent(thinagentRunEvent{Type: "part.delta", RunID: initial.ID, SessionID: initial.ContextID, MessageID: msgID, PartID: "p1", Delta: "hello "})
		fb.completeMessage(initial.ContextID, msgID, "hello world", "done")
		srv.OnRunEvent(thinagentRunEvent{Type: "run.finished", RunID: initial.ID, SessionID: initial.ContextID, MessageID: msgID, Status: "done"})
	}()

	deltaEv := readSSE()
	deltaMap := deltaEv.Result.(map[string]any)
	if deltaMap["kind"] != "artifact-update" {
		t.Fatalf("expected artifact-update, got %v", deltaMap["kind"])
	}

	finalEv := readSSE()
	finalMap := finalEv.Result.(map[string]any)
	if finalMap["kind"] != "status-update" || finalMap["final"] != true {
		t.Fatalf("expected final status-update, got %+v", finalMap)
	}
}

func TestA2ASessions(t *testing.T) {
	list := []thinagentSummary{
		{ID: "chat", Title: "Regular chat", UpdatedAt: 30},
		{ID: "old", Title: "Older delegation", UpdatedAt: 10, Count: 2, Meta: map[string]any{"a2a.source": "claude-code"}},
		{ID: "new", Title: "Newer delegation", ProjectID: "p1", UpdatedAt: 20, Count: 4, Meta: map[string]any{"a2a.source": "antigravity"}},
	}
	active := []thinagentActiveRun{{RunID: "run-1", SessionID: "new"}}

	got := a2aSessions(list, active)
	if len(got) != 2 {
		t.Fatalf("expected 2 A2A sessions, got %d: %+v", len(got), got)
	}
	if got[0].ID != "new" || got[1].ID != "old" {
		t.Fatalf("expected newest first [new old], got [%s %s]", got[0].ID, got[1].ID)
	}
	if got[0].Source != "antigravity" || !got[0].Live || got[0].ProjectID != "p1" || got[0].Count != 4 {
		t.Fatalf("unexpected newer session: %+v", got[0])
	}
	if got[1].Source != "claude-code" || got[1].Live {
		t.Fatalf("unexpected older session: %+v", got[1])
	}
}
