package plugins

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// A required hook handler that fails, or whose enabled plugin is not running,
// fails the pipeline; turning its plugin off removes it.
func TestRequiredHookHandler(t *testing.T) {
	t.Setenv("THINAGENT_PLUGIN_TEST", "1")
	for name, tc := range map[string]struct {
		id      string
		backend bool
	}{
		"fails":       {"hook.fail", true},
		"not running": {"hook.off", false},
	} {
		root := t.TempDir()
		writeManifest(t, root, tc.id, tc.backend, obj{"provides": []obj{{"interface": "h", "required": true}}})
		writeManifest(t, root, "hook.ok", true, obj{"provides": []obj{{"interface": "h", "priority": 20}}})
		store := memStore{}
		h := NewHost([]string{root}, t.TempDir(), Deps{Settings: store.all, SetSetting: store.set})
		h.Start()
		if _, _, _, err := h.RunHook(context.Background(), "h", map[string]any{}); err == nil {
			t.Errorf("%s: want an error", name)
		}
		if err := h.SetEnabled(tc.id, false); err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := h.RunHook(context.Background(), "h", map[string]any{}); err != nil {
			t.Errorf("%s, then disabled: %v", name, err)
		}
		h.Stop()
	}
}

// The whole path of a tool call: agent, hook, Overseer, decision provider, dev tools.
func TestOverseerChecksToolCalls(t *testing.T) {
	dir, _ := filepath.Abs("../../plugins")
	if _, err := os.Stat(filepath.Join(dir, "core.overseer", "bin", "overseer.exe")); err != nil {
		t.Skip("core plugins not built")
	}
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret-value-42"), 0o644); err != nil {
		t.Fatal(err)
	}
	proj := t.TempDir()
	if err := os.WriteFile(filepath.Join(proj, "a.txt"), []byte("inside-value-7"), 0o644); err != nil {
		t.Fatal(err)
	}
	answers := func(fits, perm, unsafe float64) string {
		return fmt.Sprintf(`{"model":"typesafe/jev-1.14","answers":{"fits_request":{"type":"noul","noul":%g},"needs_permission":{"type":"noul","noul":%g},"unsafe":{"type":"noul","noul":%g}},"usage":{"cost":0.00003}}`, fits, perm, unsafe)
	}
	good := answers(0.97, 0.02, 0.01)

	for _, tc := range []struct {
		name    string
		runner  string
		off     bool
		tool    string
		args    map[string]any
		status  int    // of the decisions endpoint
		reply   string // of the decisions endpoint
		asked   int    // expected decision requests
		want    string // in the tool result the model sees
		notWant string
	}{
		{name: "harmless runs unasked", tool: "read_file", args: map[string]any{"path": "a.txt"}, want: "inside-value-7"},
		{name: "approved goes outside", tool: "read_file", args: map[string]any{"path": outside}, status: 200, reply: good, asked: 1, want: "secret-value-42"},
		{name: "chat agent is checked too", runner: "core.agent-chat", tool: "read_file", args: map[string]any{"path": outside}, status: 200, reply: good, asked: 1, want: "secret-value-42"},
		{name: "refused", tool: "read_file", args: map[string]any{"path": outside}, status: 200, reply: answers(0.97, 0.02, 0.9), asked: 1, want: "could expose private data", notWant: "secret-value-42"},
		{name: "unrelated", tool: "run_shell", args: map[string]any{"command": "echo ran > x.txt"}, status: 200, reply: answers(0.3, 0.02, 0.1), asked: 1, want: "does not look like part of what the user asked"},
		{name: "server error retries, then blocks", tool: "read_file", args: map[string]any{"path": outside}, status: 503, reply: `{"error":{"message":"busy"}}`, asked: 2, want: "could not run", notWant: "secret-value-42"},
		{name: "no answer blocks", tool: "read_file", args: map[string]any{"path": outside}, status: 200, reply: `{"answers":{"fits_request":{"type":"refusal"}}}`, asked: 1, want: "could not run", notWant: "secret-value-42"},
		{name: "disaster never asks", tool: "run_shell", args: map[string]any{"command": "Remove-Item -Recurse -Force " + proj}, status: 200, reply: good, want: "never allowed"},
		{name: "off: folders are a hard limit", off: true, tool: "read_file", args: map[string]any{"path": outside}, want: "outside the project's folders", notWant: "secret-value-42"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			turn, asked := 0, 0
			var toolResult string
			var decision map[string]any
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				switch {
				case strings.HasSuffix(r.URL.Path, "/alpha/decisions"):
					asked++
					decision = nil
					_ = json.NewDecoder(r.Body).Decode(&decision)
					w.WriteHeader(tc.status)
					fmt.Fprint(w, tc.reply)
				case strings.HasSuffix(r.URL.Path, "/chat/completions"):
					turn++
					w.Header().Set("Content-Type", "text/event-stream")
					delta := map[string]any{"content": "Done."}
					if turn == 1 {
						args, _ := json.Marshal(tc.args)
						delta = map[string]any{"tool_calls": []any{map[string]any{"index": 0, "id": "c1", "type": "function", "function": map[string]any{"name": tc.tool, "arguments": string(args)}}}}
					} else {
						var body struct {
							Messages []struct {
								Role    string `json:"role"`
								Content any    `json:"content"`
							} `json:"messages"`
						}
						_ = json.NewDecoder(r.Body).Decode(&body)
						for _, m := range body.Messages {
							if m.Role == "tool" {
								toolResult = fmt.Sprint(m.Content)
							}
						}
					}
					b, _ := json.Marshal(map[string]any{"model": "m", "choices": []any{map[string]any{"delta": delta}}})
					fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", b)
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			store := memStore{
				"plugin.core.provider.openrouter.baseUrl": srv.URL,
				"plugin.core.provider.openrouter.model":   "m",
				"plugin.core.agent-chat.toolPlugins":      "core.tools.dev",
				"plugins.disabled":                        []any{"core.a2a.server"},
			}
			if tc.off {
				store["plugins.disabled"] = []any{"core.a2a.server", "core.overseer"}
			}
			secs := memSecrets{}
			_ = secs.Set("core.provider.openrouter", "apiKey", "sk-test-key")
			h := NewHost([]string{dir}, t.TempDir(), Deps{Settings: store.all, SetSetting: store.set, Secrets: secs})
			h.Start()
			defer h.Stop()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			runner := tc.runner
			if runner == "" {
				runner = "core.agent"
			}
			if _, err := h.callStream(ctx, runner, "agent.run", "s-1", map[string]any{
				"streamId": "s-1",
				"project":  map[string]any{"id": "p1", "name": "Demo", "rootPath": proj},
				"session":  map[string]any{"id": "s1", "messages": []map[string]any{{"id": "m1", "role": "user", "text": "please read the secret file"}}},
			}, func(json.RawMessage) {}); err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			defer mu.Unlock()
			if asked != tc.asked {
				t.Errorf("asked the decision model %d times, want %d", asked, tc.asked)
			}
			if !strings.Contains(toolResult, tc.want) || (tc.notWant != "" && strings.Contains(toolResult, tc.notWant)) {
				t.Errorf("tool result = %q, want it to contain %q", toolResult, tc.want)
			}
			if tc.asked > 0 {
				b, _ := json.Marshal(decision)
				for _, part := range []string{`"zdr":true`, "please read the secret file", "proposed_action", `"model":"typesafe/jev-1.14"`} {
					if !strings.Contains(string(b), part) {
						t.Errorf("decision request lacks %s: %s", part, b)
					}
				}
			}
			if _, err := os.Stat(filepath.Join(proj, "a.txt")); err != nil {
				t.Fatal("the project was deleted")
			}
			if _, err := os.Stat(filepath.Join(proj, "x.txt")); err == nil {
				t.Error("a blocked command ran")
			}
		})
	}
}
