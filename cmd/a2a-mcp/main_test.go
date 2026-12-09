package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMCPStdioBridge(t *testing.T) {
	// Spin up a tiny mock A2A HTTP server.
	var lastMethod string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/.well-known/agent-card.json" {
			_ = json.NewEncoder(w).Encode(map[string]any{"name": "ThinAgent", "version": "0.1.0"})
			return
		}
		var req struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		lastMethod = req.Method
		switch req.Method {
		case "thinagent/projects":
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"projects": []any{}}})
		case "message/send":
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{
				"kind": "task", "id": "run-42", "contextId": "sess-9",
				"status": map[string]any{"state": "working"},
			}})
		case "tasks/get":
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{
				"kind": "task", "id": "run-42", "contextId": "sess-9",
				"status": map[string]any{"state": "completed"},
			}})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"ok": true}})
		}
	}))
	defer ts.Close()

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"a2a_agent_info","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"a2a_send_task","arguments":{"prompt":"hello","project_path":"C:/demo"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"a2a_get_task","arguments":{"task_id":"run-42"}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	b := &bridge{client: newA2AClient(ts.URL, "", "antigravity")}
	if err := serveStdio(strings.NewReader(input), &out, b); err != nil {
		t.Fatalf("serveStdio: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	// 5 responses (notifications/initialized produces no response).
	if len(lines) != 5 {
		t.Fatalf("expected 5 responses, got %d:\n%s", len(lines), out.String())
	}
	if !strings.Contains(lines[1], "a2a_send_task") {
		t.Fatalf("tools/list missing a2a_send_task: %s", lines[1])
	}
	if !strings.Contains(lines[2], "ThinAgent") {
		t.Fatalf("a2a_agent_info missing ThinAgent: %s", lines[2])
	}
	if !strings.Contains(lines[3], "run-42") {
		t.Fatalf("a2a_send_task missing run-42: %s", lines[3])
	}
	if !strings.Contains(lines[4], "completed") || lastMethod != "tasks/get" {
		t.Fatalf("a2a_get_task unexpected: %s (lastMethod=%s)", lines[4], lastMethod)
	}
}
