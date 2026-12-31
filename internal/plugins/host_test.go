package plugins

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/thinagent-project/thinagent/core"
	"github.com/thinagent-project/thinagent/internal/procreg"
	"github.com/thinagent-project/thinagent/pkg/contracts"
	"github.com/thinagent-project/thinagent/pkg/sdk"
)

// TestMain doubles as a plugin backend when the host spawns the test binary:
// the child inherits THINAGENT_PLUGIN_TEST and serves JSON-RPC instead of tests.
func TestMain(m *testing.M) {
	if os.Getenv("THINAGENT_PLUGIN_TEST_SLEEP") == "1" {
		time.Sleep(60 * time.Second)
		os.Exit(0)
	}
	if os.Getenv("THINAGENT_PLUGIN_TEST") != "1" {
		os.Exit(m.Run())
	}
	err := sdk.Serve(func(host *sdk.Host, method string, params json.RawMessage) (any, error) {
		if method == "test.spawn" {
			cmd := exec.Command(os.Args[0], "-test.run=TestHelperProcess")
			cmd.Env = append(os.Environ(), "THINAGENT_PLUGIN_TEST_SLEEP=1")
			if err := cmd.Start(); err != nil {
				return nil, err
			}
			if err := host.TrackProcess(cmd.Process.Pid, sdk.ProcessInfo{Label: "run_shell", Exe: cmd.Path}); err != nil {
				_ = cmd.Process.Kill()
				return nil, err
			}
			go func() { _ = cmd.Wait() }()
			return map[string]any{"pid": cmd.Process.Pid}, nil
		}
		if method == "test.whoami" {
			return map[string]any{"plugin": filepath.Base(host.PluginDir())}, nil
		}
		if method == "test.setSetting" {
			var a struct {
				Key   string `json:"key"`
				Value any    `json:"value"`
			}
			if err := json.Unmarshal(params, &a); err != nil {
				return nil, err
			}
			return nil, host.Call("settings.set", a, nil)
		}
		if method == "agent.run" {
			// Acts as an agent.runner whose reply is its own plugin id.
			var req contracts.RunRequest
			if err := json.Unmarshal(params, &req); err != nil {
				return nil, err
			}
			id := filepath.Base(host.PluginDir())
			_ = host.EmitStream(req.StreamID, contracts.RunChunk{Type: contracts.ChunkPartAdded,
				Part: &contracts.Part{ID: "p1", Type: contracts.PartText, Text: id}})
			return contracts.RunResult{OK: true}, nil
		}
		if method == "override.run" {
			return fakeOverride(host, params)
		}
		if method == "hook.run" {
			// Plugins named hook.fail* fail; others append their id to payload.seen.
			id := filepath.Base(host.PluginDir())
			if strings.HasPrefix(id, "hook.fail") {
				return nil, fmt.Errorf("%s: deliberate failure", id)
			}
			var req struct {
				Payload map[string]any `json:"payload"`
			}
			if err := json.Unmarshal(params, &req); err != nil {
				return nil, err
			}
			seen, _ := req.Payload["seen"].([]any)
			req.Payload["seen"] = append(seen, id)
			return map[string]any{"payload": req.Payload}, nil
		}
		if method != "command.run" {
			return nil, fmt.Errorf("unknown method %q", method)
		}
		var c sdk.CommandCall
		if err := json.Unmarshal(params, &c); err != nil {
			return nil, err
		}
		switch c.Command {
		case "reverse":
			r := []rune(c.Args)
			for i, j := 0, len(r)-1; i < j; i, j = i+1, j-1 {
				r[i], r[j] = r[j], r[i]
			}
			return sdk.CommandResult{Text: string(r)}, nil
		case "stats":
			var sessions []struct {
				Count int `json:"count"`
			}
			if err := host.Call("sessions.list", nil, &sessions); err != nil {
				return nil, err
			}
			msgs := 0
			for _, s := range sessions {
				msgs += s.Count
			}
			return sdk.CommandResult{Text: fmt.Sprintf("%d chats, %d messages in total.", len(sessions), msgs)}, nil
		default:
			return nil, fmt.Errorf("unknown command %q", c.Command)
		}
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

// memStore mimics internal/settings: it keeps exactly the value that was Set
// (a []string), while values loaded from disk are []any.
type memStore map[string]any

var memMu sync.Mutex

func (m memStore) all() map[string]any {
	memMu.Lock()
	defer memMu.Unlock()
	return maps.Clone(m)
}
func (m memStore) set(k string, v any) error {
	memMu.Lock()
	defer memMu.Unlock()
	m[k] = v
	return nil
}

// coreExceptA2A are the core plugins without the A2A server, whose port may be in
// use by a running app.
func coreExceptA2A() []sdk.Core {
	return slices.DeleteFunc(core.Plugins(), func(p sdk.Core) bool {
		m, err := loadManifest(p.Files)
		return err != nil || m.ID == "core.a2a.server"
	})
}

// callService calls a service the way a plugin does.
func callService(h *Host, iface, pluginID, method string, params any) (json.RawMessage, error) {
	var out json.RawMessage
	return out, h.DoInto(context.Background(), "", "service.call", map[string]any{
		"interface": iface, "pluginId": pluginID, "method": method, "params": params,
	}, &out)
}

func writePlugin(t *testing.T, root, id string) {
	t.Helper()
	dir := filepath.Join(root, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	mf := `{"id":"` + id + `","name":"` + id + `","apiVersion":"0"}`
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(mf), 0o644); err != nil {
		t.Fatal(err)
	}
}

func states(h *Host) map[string]Info {
	out := map[string]Info{}
	for _, i := range h.List() {
		out[i.Manifest.ID] = i
	}
	return out
}

// Toggling one plugin must apply immediately and leave the others untouched,
// across repeated scans (the 0.7s poll) and with a disk-loaded []any list.
func TestSetEnabledAppliesImmediately(t *testing.T) {
	root := t.TempDir()
	for _, id := range []string{"a", "b", "c"} {
		writePlugin(t, root, id)
	}
	store := memStore{"plugins.disabled": []any{"a", "b"}} // as loaded from settings.json
	h := NewHost([]string{root}, nil, t.TempDir(), Deps{Settings: store.all, SetSetting: store.set})
	changes := 0
	h.OnChange = func() { changes++ }
	h.scan()

	check := func(step string, want map[string]string) {
		t.Helper()
		got := states(h)
		for id, st := range want {
			if got[id].State != st || got[id].Enabled != (st != StateDisabled) {
				t.Fatalf("%s: %s state=%q enabled=%v, want %q", step, id, got[id].State, got[id].Enabled, st)
			}
		}
	}
	check("initial", map[string]string{"a": StateDisabled, "b": StateDisabled, "c": StateRunning})

	before := changes
	if err := h.SetEnabled("a", true); err != nil {
		t.Fatal(err)
	}
	if changes == before {
		t.Fatal("enabling did not notify the frontend")
	}
	h.scan() // a poll tick must not undo the toggle
	check("enable a", map[string]string{"a": StateRunning, "b": StateDisabled, "c": StateRunning})

	if err := h.SetEnabled("c", false); err != nil {
		t.Fatal(err)
	}
	h.scan()
	check("disable c", map[string]string{"a": StateRunning, "b": StateDisabled, "c": StateDisabled})

	if err := h.SetEnabled("b", true); err != nil {
		t.Fatal(err)
	}
	h.scan()
	check("enable b", map[string]string{"a": StateRunning, "b": StateRunning, "c": StateDisabled})
}

// Integration test using the test binary itself as a plugin backend.
func TestHostRunsPluginProcess(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	dir := filepath.Join(root, "test.commands")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(dir, exe)
	if err != nil {
		t.Fatal(err)
	}
	manifest, _ := json.Marshal(map[string]any{
		"id": "test.commands", "name": "Test Commands", "version": "0.1.0", "apiVersion": "0",
		"backend": map[string]any{"command": filepath.ToSlash(rel)},
		"contributes": map[string]any{
			"commands": []map[string]any{{"name": "reverse"}, {"name": "stats"}},
		},
	})
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), manifest, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("THINAGENT_PLUGIN_TEST", "1")

	h := NewHost([]string{root}, nil, t.TempDir(), Deps{})
	h.handle("sessions.list", "", func(context.Context, string, json.RawMessage) (any, error) {
		return []map[string]int{{"count": 2}, {"count": 3}}, nil
	})
	h.Start()
	defer h.Stop()

	if got := states(h)["test.commands"]; got.State != StateRunning {
		t.Fatalf("test.commands: state=%q err=%q", got.State, got.Error)
	}

	text, pid, found, err := h.RunCommand("reverse", "abc", "")
	if err != nil || !found || pid != "test.commands" || text != "cba" {
		t.Fatalf("reverse: %q %q %v %v", text, pid, found, err)
	}
	if text, _, _, err = h.RunCommand("stats", "", ""); err != nil || !strings.Contains(text, "2 chats, 5 messages") {
		t.Fatalf("stats (plugin->host call): %q %v", text, err)
	}
	if _, _, found, _ = h.RunCommand("nope", "", ""); found {
		t.Fatal("unknown command reported found")
	}

	// Hot reload: touching the manifest restarts the plugin and bumps Rev.
	var rev int
	for _, i := range h.List() {
		if i.Manifest.ID == "test.commands" {
			rev = i.Rev
		}
	}
	mf := filepath.Join(dir, "plugin.json")
	now := time.Now().Add(time.Minute)
	_ = os.Chtimes(mf, now, now)
	defer os.Chtimes(mf, time.Now(), time.Now())
	h.scan()
	for _, i := range h.List() {
		if i.Manifest.ID == "test.commands" && (i.Rev <= rev || i.State != StateRunning) {
			t.Fatalf("no reload: rev %d -> %d state %s", rev, i.Rev, i.State)
		}
	}
	if text, _, _, err = h.RunCommand("reverse", "xy", ""); err != nil || text != "yx" {
		t.Fatalf("after reload: %q %v", text, err)
	}
}

type memSecrets map[string]map[string]string

func (m memSecrets) Get(pid, key string) (string, bool, error) {
	v, ok := m[pid][key]
	return v, ok, nil
}
func (m memSecrets) Set(pid, key, val string) error {
	if m[pid] == nil {
		m[pid] = map[string]string{}
	}
	m[pid][key] = val
	return nil
}
func (m memSecrets) Has(pid, key string) bool {
	_, ok := m[pid][key]
	return ok
}

// End-to-end multi-process streaming test: Host -> core.agent -> Host (service.stream) -> core.provider.openrouter -> mock SSE.
func TestAgentAndOpenRouterStreaming(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-test-key" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		events := []string{
			`{"model":"deepseek/deepseek-r1","choices":[{"delta":{"reasoning":"Step 1. "}}]}`,
			`{"model":"deepseek/deepseek-r1","choices":[{"delta":{"content":"Hello "}}]}`,
			`{"model":"deepseek/deepseek-r1","choices":[{"delta":{"content":"DeepSeek!"}}]}`,
			`{"model":"deepseek/deepseek-r1","choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`,
		}
		for _, e := range events {
			fmt.Fprintf(w, "data: %s\n\n", e)
			if flusher != nil {
				flusher.Flush()
			}
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	store := memStore{
		"plugin.core.provider.openrouter.baseUrl": srv.URL,
		"plugin.core.provider.openrouter.model":   "deepseek/deepseek-r1",
	}
	secs := memSecrets{}
	_ = secs.Set("core.provider.openrouter", "apiKey", "sk-test-key")

	h := NewHost(nil, coreExceptA2A(), t.TempDir(), Deps{
		Settings:   store.all,
		SetSetting: store.set,
		Secrets:    secs,
	})
	h.Start()
	defer h.Stop()

	if pid, ok := h.ActiveProvider("agent.runner"); !ok || pid != "core.agent" {
		t.Fatalf("want active agent.runner=core.agent, got %q (%v)", pid, ok)
	}
	if pid, ok := h.ActiveProvider("llm.provider"); !ok || pid != "core.provider.openrouter" {
		t.Fatalf("want active llm.provider=core.provider.openrouter, got %q (%v)", pid, ok)
	}

	var (
		mu        sync.Mutex
		gotText   strings.Builder
		gotReas   strings.Builder
		gotMeta   = map[string]any{}
		partTypes = map[string]string{}
	)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	_, err := h.CallRoleStream(ctx, "agent.runner", "agent.run", "test-stream-1", map[string]any{
		"streamId": "test-stream-1",
		"session": map[string]any{
			"id": "s1",
			"messages": []map[string]any{
				{"id": "m1", "role": "user", "text": "hi"},
			},
		},
	}, func(raw json.RawMessage) {
		var c struct {
			Type   string `json:"type"`
			PartID string `json:"partId"`
			Part   *struct {
				ID   string `json:"id"`
				Type string `json:"type"`
			} `json:"part"`
			Delta string `json:"delta"`
			Key   string `json:"key"`
			Value any    `json:"value"`
		}
		if json.Unmarshal(raw, &c) != nil {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch c.Type {
		case "part.added":
			if c.Part != nil {
				partTypes[c.Part.ID] = c.Part.Type
			}
		case "part.delta":
			if partTypes[c.PartID] == "reasoning" {
				gotReas.WriteString(c.Delta)
			} else {
				gotText.WriteString(c.Delta)
			}
		case "meta":
			gotMeta[c.Key] = c.Value
		}
	})
	if err != nil {
		t.Fatalf("CallRoleStream failed: %v", err)
	}
	if gotReas.String() != "Step 1. " {
		t.Fatalf("want reasoning 'Step 1. ', got %q", gotReas.String())
	}
	if gotText.String() != "Hello DeepSeek!" {
		t.Fatalf("want text 'Hello DeepSeek!', got %q", gotText.String())
	}
	if gotMeta["model"] != "deepseek/deepseek-r1" || gotMeta["usage"] == nil {
		t.Fatalf("missing meta: %+v", gotMeta)
	}
}

// End-to-end multi-step tool loop: core.agent discovers core.tools.dev, executes read_file, and loops back to LLM.
func TestAgentToolCallLoop(t *testing.T) {
	projDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(projDir, "hello.txt"), []byte("secret-value-42\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	turn := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The provider warms its model catalogue with GET /models at startup;
		// only chat completions advance the scripted turns.
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		turn++
		w.Header().Set("Content-Type", "text/event-stream")
		if turn == 1 {
			fmt.Fprint(w, `data: {"model":"test-model","choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"hello.txt\"}"}}]}}]}`+"\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		// Turn 2: verify tool output reached the LLM and reply with final text.
		var reqBody struct {
			Messages []map[string]any `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&reqBody)
		foundToolResult := false
		for _, m := range reqBody.Messages {
			if m["role"] == "tool" {
				if c, ok := m["content"].(string); ok && strings.Contains(c, "secret-value-42") {
					foundToolResult = true
				}
			}
		}
		if !foundToolResult {
			http.Error(w, "missing tool result in turn 2", http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, `data: {"model":"test-model","choices":[{"delta":{"content":"The file says secret-value-42."}}]}`+"\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	store := memStore{
		"plugin.core.provider.openrouter.baseUrl": srv.URL,
		"plugin.core.provider.openrouter.model":   "test-model",
	}
	secs := memSecrets{}
	_ = secs.Set("core.provider.openrouter", "apiKey", "sk-test-key")

	h := NewHost(nil, coreExceptA2A(), t.TempDir(), Deps{
		Settings:   store.all,
		SetSetting: store.set,
		Secrets:    secs,
	})
	h.Start()
	defer h.Stop()

	var (
		mu          sync.Mutex
		sawToolDone bool
		finalText   strings.Builder
	)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	_, err := h.CallRoleStream(ctx, "agent.runner", "agent.run", "tool-loop-1", map[string]any{
		"streamId": "tool-loop-1",
		"project":  map[string]any{"id": "p1", "name": "Demo", "rootPath": projDir},
		"session": map[string]any{
			"id":       "s1",
			"messages": []map[string]any{{"id": "m1", "role": "user", "text": "read hello.txt"}},
		},
	}, func(raw json.RawMessage) {
		var c struct {
			Type  string `json:"type"`
			Delta string `json:"delta"`
			Part  *struct {
				Type string         `json:"type"`
				Data map[string]any `json:"data"`
			} `json:"part"`
		}
		if json.Unmarshal(raw, &c) != nil {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if c.Type == "part.updated" && c.Part != nil && c.Part.Type == "tool_call" {
			if c.Part.Data["status"] == "done" && strings.Contains(fmt.Sprint(c.Part.Data["output"]), "secret-value-42") {
				sawToolDone = true
			}
		}
		if c.Type == "part.delta" {
			finalText.WriteString(c.Delta)
		}
	})
	if err != nil {
		t.Fatalf("tool loop failed: %v", err)
	}
	if !sawToolDone {
		t.Fatal("did not receive completed tool_call part with file output")
	}
	if finalText.String() != "The file says secret-value-42." {
		t.Fatalf("unexpected final text: %q", finalText.String())
	}
}

// A run that uses up its steps says so, to the user at once and to the model on
// the next turn; it must not look like a finished reply.
func TestStepLimitIsNotSilent(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(b))
		mu.Unlock()
		fmt.Fprint(w, `data: {"model":"m","choices":[{"delta":{"tool_calls":[{"index":0,"id":"c","type":"function","function":{"name":"list_dir","arguments":"{}"}}]}}]}`+"\n\ndata: [DONE]\n\n")
	}))
	defer srv.Close()
	store := memStore{"plugin.core.provider.openrouter.baseUrl": srv.URL, "plugin.core.provider.openrouter.model": "m"}
	secs := memSecrets{}
	_ = secs.Set("core.provider.openrouter", "apiKey", "sk-test-key")
	h := NewHost(nil, coreExceptA2A(), t.TempDir(), Deps{Settings: store.all, SetSetting: store.set, Secrets: secs})
	h.Start()
	defer h.Stop()

	run := func(messages ...map[string]any) string {
		var chunks strings.Builder
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		id := fmt.Sprintf("limit-%d", len(messages))
		if _, err := h.CallRoleStream(ctx, "agent.runner", "agent.run", id, map[string]any{
			"streamId": id,
			"project":  map[string]any{"id": "p1", "name": "Demo", "rootPath": t.TempDir()},
			"agent":    map[string]any{"id": "a", "name": "A", "prompt": "Hi.", "tools": []string{"*"}, "maxSteps": 2},
			"session":  map[string]any{"id": "s1", "messages": messages},
		}, func(raw json.RawMessage) {
			mu.Lock()
			defer mu.Unlock()
			chunks.Write(raw)
		}); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		defer mu.Unlock()
		return chunks.String()
	}

	user := map[string]any{"id": "m1", "role": "user", "text": "look around"}
	out := run(user)
	if len(bodies) != 2 || !strings.Contains(out, "step limit reached (2)") || !strings.Contains(out, `"key":"stopped","value":"maxSteps"`) {
		t.Fatalf("%d calls, chunks: %s", len(bodies), out)
	}
	if strings.Contains(bodies[0], "was cut off") {
		t.Fatal("the first turn already says it was cut off")
	}
	run(user, map[string]any{"id": "m2", "role": "assistant", "text": "Looking.", "meta": map[string]any{"stopped": "maxSteps"}},
		map[string]any{"id": "m3", "role": "user", "text": "why did you stop?"})
	if !strings.Contains(bodies[2], "Your previous reply was cut off by the app") {
		t.Fatalf("the model is not told: %s", bodies[2])
	}
}

func TestMemoryPluginHookAndTools(t *testing.T) {
	projDir := t.TempDir()

	sessMeta := map[string]any{}
	h := NewHost(nil, coreExceptA2A(), t.TempDir(), Deps{})
	h.handle("session.setMeta", "", typed(func(_ context.Context, _ string, a struct {
		Key   string `json:"key"`
		Value any    `json:"value"`
	}) (any, error) {
		sessMeta[a.Key] = a.Value
		return nil, nil
	}))
	h.Start()
	defer h.Stop()

	// Save a project memory via UI RPC.
	if _, err := h.Call("core.memory", "memory.save", map[string]any{
		"scope":     "project",
		"projectId": "p1",
		"title":     "Build Gotcha",
		"summary":   "Use go run instead of server.exe",
		"content":   "Windows Defender blocks server.exe; prefer go run .",
	}); err != nil {
		t.Fatalf("memory.save: %v", err)
	}

	// Turn 1: agent.beforeTurn injects the 1-line memory index into systemPrompt.
	res, handled, _, err := h.RunHook(context.Background(), "agent.beforeTurn", map[string]any{
		"sessionId":    "s1",
		"systemPrompt": "Base prompt.",
		"isFirstTurn":  true,
		"sessionMeta":  sessMeta,
		"project":      map[string]any{"id": "p1", "name": "Demo", "rootPath": projDir},
	})
	if err != nil || handled {
		t.Fatalf("RunHook turn 1: handled=%v err=%v", handled, err)
	}
	sp, _ := res["systemPrompt"].(string)
	if !strings.Contains(sp, "Use go run instead of server.exe") {
		t.Fatalf("expected memory index in systemPrompt, got: %s", sp)
	}
	// Full content should NOT be inlined in the prompt index (loaded on demand via memory_read).
	if strings.Contains(sp, "Windows Defender blocks") {
		t.Fatalf("expected only 1-line summary in index, got full content: %s", sp)
	}

	// Turn 2 (no changes): must NOT mutate systemPrompt and must emit no tailNote.
	res2, _, _, err := h.RunHook(context.Background(), "agent.beforeTurn", map[string]any{
		"sessionId":    "s1",
		"systemPrompt": sp,
		"isFirstTurn":  false,
		"sessionMeta":  sessMeta,
		"project":      map[string]any{"id": "p1", "name": "Demo", "rootPath": projDir},
	})
	if err != nil {
		t.Fatalf("RunHook turn 2: %v", err)
	}
	if tn, _ := res2["tailNote"].(string); tn != "" {
		t.Fatalf("expected no tailNote when nothing changed, got: %+v", res2)
	}

	// Turn 3 (new global memory added mid-session): emits append-only <context-update> tailNote.
	if _, err := h.Call("core.memory", "memory.save", map[string]any{
		"scope":   "global",
		"title":   "User Name",
		"summary": "User is Alex",
		"content": "Address user as Alex.",
	}); err != nil {
		t.Fatalf("memory.save global: %v", err)
	}
	res3, _, _, err := h.RunHook(context.Background(), "agent.beforeTurn", map[string]any{
		"sessionId":    "s1",
		"systemPrompt": sp,
		"isFirstTurn":  false,
		"sessionMeta":  sessMeta,
		"project":      map[string]any{"id": "p1", "name": "Demo", "rootPath": projDir},
	})
	if err != nil {
		t.Fatalf("RunHook turn 3: %v", err)
	}
	tn, _ := res3["tailNote"].(string)
	if !strings.Contains(tn, "<context-update>") || !strings.Contains(tn, "User is Alex") {
		t.Fatalf("expected <context-update> tailNote for new memory, got: %q", tn)
	}
}

// The host must record backend PIDs while they run and forget them on exit, so
// the next launch can reap anything a crash left behind.
func TestHostTracksBackendProcess(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	dir := filepath.Join(root, "test.tracked")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(dir, exe)
	if err != nil {
		t.Fatal(err)
	}
	manifest, _ := json.Marshal(map[string]any{
		"id": "test.tracked", "name": "Test Tracked", "version": "0.1.0", "apiVersion": "0",
		"backend": map[string]any{"command": filepath.ToSlash(rel)},
	})
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), manifest, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("THINAGENT_PLUGIN_TEST", "1")

	regPath := filepath.Join(t.TempDir(), "processes.json")
	reg, err := procreg.Open(regPath)
	if err != nil {
		t.Fatal(err)
	}
	h := NewHost([]string{root}, nil, t.TempDir(), Deps{})
	h.SetProcessRegistry(reg)
	h.Start()
	stopped := false
	defer func() {
		if !stopped {
			h.Stop()
		}
	}()

	read := func() []procreg.Entry {
		t.Helper()
		b, err := os.ReadFile(regPath)
		if err != nil {
			t.Fatal(err)
		}
		var f struct {
			Processes []procreg.Entry `json:"processes"`
		}
		if err := json.Unmarshal(b, &f); err != nil {
			t.Fatal(err)
		}
		return f.Processes
	}

	entries := read()
	if len(entries) != 1 || entries[0].PluginID != "test.tracked" || entries[0].PID <= 0 {
		t.Fatalf("unexpected registry after start: %+v", entries)
	}

	// A plugin may only register its own children, never an arbitrary PID.
	if _, err := h.Do(context.Background(), "test.tracked", "process.track", json.RawMessage(fmt.Sprintf(`{"pid":%d}`, os.Getpid()))); err == nil {
		t.Fatal("tracked a process that is not a child of the plugin backend")
	}

	// A plugin backend can register a child it started (run_shell does this).
	raw, err := h.Call("test.tracked", "test.spawn", nil)
	if err != nil {
		t.Fatal(err)
	}
	var spawned struct {
		PID int `json:"pid"`
	}
	if err := json.Unmarshal(raw, &spawned); err != nil {
		t.Fatal(err)
	}
	if spawned.PID <= 0 {
		t.Fatalf("test.spawn returned no pid: %s", raw)
	}
	t.Cleanup(func() {
		if p, err := os.FindProcess(spawned.PID); err == nil {
			_ = p.Kill()
		}
	})

	entries = read()
	found := false
	for _, e := range entries {
		if e.PID == spawned.PID && e.Label == "run_shell" && e.PluginID == "test.tracked" {
			found = true
		}
	}
	if !found {
		t.Fatalf("run_shell child not tracked: %+v", entries)
	}

	h.Stop()
	stopped = true
	entries = read()
	if len(entries) != 1 || entries[0].PID != spawned.PID {
		t.Fatalf("run_shell child should survive host stop: %+v", entries)
	}
	killed, err := reg.Close()
	if err != nil {
		t.Fatal(err)
	}
	if len(killed) != 1 || killed[0] != spawned.PID {
		t.Fatalf("close killed %v, want [%d]", killed, spawned.PID)
	}
	if _, err := os.Stat(regPath); !os.IsNotExist(err) {
		t.Fatalf("registry file still exists after close: %v", err)
	}
}
