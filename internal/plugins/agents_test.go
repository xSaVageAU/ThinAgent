package plugins

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/thinagent-project/thinagent/internal/chat"
	"github.com/thinagent-project/thinagent/pkg/contracts"
)

// The Chat agent has only the web tools and hears nothing from other tool
// plugins; the Coding agent has everything. Editing an agent, or making one, is
// only data.
func TestBuiltInAndCustomAgents(t *testing.T) {
	var (
		mu       sync.Mutex
		requests []map[string]any
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var req map[string]any
		_ = json.Unmarshal(b, &req)
		mu.Lock()
		requests = append(requests, req)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"model":"mock/model","choices":[{"delta":{"content":"Hello there."}}]}`+"\n\n")
		fmt.Fprint(w, `data: {"choices":[],"usage":{"prompt_tokens":7,"completion_tokens":3,"total_tokens":10}}`+"\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	store := memStore{"plugin.core.provider.openrouter.baseUrl": srv.URL}
	secs := memSecrets{}
	_ = secs.Set("core.provider.openrouter", "apiKey", "sk-test")
	h := NewHost(nil, coreExceptA2A(), t.TempDir(), Deps{Settings: store.all, SetSetting: store.set, Secrets: secs})
	h.Start()
	defer h.Stop()
	r := AgentResponder{Host: h}

	last := func() (tools []string, system string) {
		mu.Lock()
		defer mu.Unlock()
		req := requests[len(requests)-1]
		list, _ := req["tools"].([]any) // omitted when there are no tools
		for _, td := range list {
			tools = append(tools, td.(map[string]any)["function"].(map[string]any)["name"].(string))
		}
		sort.Strings(tools)
		system, _ = req["messages"].([]any)[0].(map[string]any)["content"].(string)
		return tools, system
	}
	runWith := func(agent string) *recSink {
		t.Helper()
		sink := &recSink{meta: map[string]any{}}
		sess := chat.Session{Messages: []chat.Message{{Role: chat.RoleUser, Text: "hi"}}}
		if agent != "" {
			sess.Meta = map[string]any{contracts.SessionMetaAgent: agent}
		}
		if err := r.RespondStream(context.Background(), sess, nil, sink); err != nil {
			t.Fatal(err)
		}
		return sink
	}

	// No project: the Chats tab's default, Chat.
	sink := runWith("")
	tools, system := last()
	if strings.Join(tools, ",") != "web_fetch,web_search" {
		t.Fatalf("Chat tools = %v", tools)
	}
	if !strings.Contains(system, "Today's date:") || !strings.Contains(system, "cite the URLs") {
		t.Fatalf("Chat prompt = %q", system)
	}
	if strings.Contains(system, "Persistent Memory") || strings.Contains(system, "extend ThinAgent") {
		t.Fatalf("Chat was told about tools it does not have: %q", system)
	}
	if sink.meta[contracts.MetaAgentName] != "Chat" || sink.meta[contracts.MetaRunner] != "core.agent" || sink.meta[contracts.MetaSteps] != float64(1) {
		t.Fatalf("Chat meta = %v", sink.meta)
	}

	runWith("coding")
	tools, system = last()
	joined := "," + strings.Join(tools, ",") + ","
	for _, want := range []string{",read_file,", ",run_shell,", ",web_search,", ",memory_save,"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("Coding tools %v missing %s", tools, want)
		}
	}
	// Every prompt hook adds its part, not only the first.
	for _, want := range []string{"## How to work", "Persistent Memory", "extend ThinAgent"} {
		if !strings.Contains(system, want) {
			t.Fatalf("Coding prompt lacks %q:\n%s", want, system)
		}
	}

	// A new agent: one tool by name, its own prompt and model.
	var made AgentInfo
	if err := h.DoInto(context.Background(), "", "agents.save", contracts.Agent{Name: "Page Reader", Prompt: "Read pages.", Tools: []string{"web_fetch"}, Model: "acme/reader"}, &made); err != nil {
		t.Fatal(err)
	}
	if made.ID != "page-reader" || made.Source != "user" {
		t.Fatalf("made = %+v", made)
	}
	runWith("page-reader")
	tools, system = last()
	mu.Lock()
	model := requests[len(requests)-1]["model"]
	mu.Unlock()
	if strings.Join(tools, ",") != "web_fetch" || !strings.HasPrefix(system, "Read pages.") || model != "acme/reader" {
		t.Fatalf("custom agent: tools=%v model=%v prompt=%q", tools, model, system)
	}

	// Changing a built-in agent, then undoing it.
	chatAgent, _ := h.Agents().Agent("chat")
	chatAgent.Tools = nil
	if err := h.DoInto(context.Background(), "", "agents.save", chatAgent.Agent, nil); err != nil {
		t.Fatal(err)
	}
	runWith("chat")
	if tools, _ := last(); len(tools) != 0 {
		t.Fatalf("Chat without tools offered %v", tools)
	}
	if a, _ := h.Agents().Agent("chat"); !a.Changed || a.Source != "core" {
		t.Fatalf("changed agent = %+v", a)
	}
	if err := h.DoInto(context.Background(), "", "agents.delete", map[string]string{"id": "chat"}, nil); err != nil {
		t.Fatal(err)
	}
	if a, _ := h.Agents().Agent("chat"); a.Changed || len(a.Tools) != 1 {
		t.Fatalf("after undo = %+v", a)
	}
}

// Settings of the earlier chat and coding runners become agents.
func TestCarryOverAgentSettings(t *testing.T) {
	store := memStore{
		"plugin.core.agent.systemPrompt":     "Be a pirate.",
		"plugin.core.agent-chat.toolPlugins": "core.tools.web, core.memory",
		"projects.runner":                    "core.agent-chat",
	}
	h := NewHost(nil, coreExceptA2A(), t.TempDir(), Deps{Settings: store.all, SetSetting: store.set})
	h.Start()
	defer h.Stop()
	list := h.Agents()
	coding, _ := list.Agent("coding")
	chatAgent, _ := list.Agent("chat")
	if !strings.HasPrefix(coding.Prompt, "Be a pirate.\n\n## How to work\n") || strings.Join(chatAgent.Tools, ",") != "core.tools.web,core.memory" {
		t.Fatalf("coding=%+v chat=%+v", coding, chatAgent)
	}
	if list.Defaults["projects"] != "chat" || list.Defaults["chats"] != "chat" {
		t.Fatalf("defaults = %v", list.Defaults)
	}
	if store["plugin.core.agent.systemPrompt"] != "Be a pirate." {
		t.Fatal("the old settings must stay, so the previous version still works")
	}
}
