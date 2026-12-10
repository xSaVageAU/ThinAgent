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
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/thinagent-project/thinagent/internal/chat"
	"github.com/thinagent-project/thinagent/pkg/contracts"
)

// The chat runner offers only its configured tool plugins (web tools), the
// coding agent offers every tools.provider; both stream through agentkit.
func TestChatRunnerToolsAndBinding(t *testing.T) {
	dir, _ := filepath.Abs("../../plugins")
	for _, bin := range []string{"core.agent/bin/agent.exe", "core.agent-chat/bin/chatagent.exe", "core.tools.web/bin/webtools.exe", "core.provider.openrouter/bin/openrouter.exe"} {
		if _, err := os.Stat(filepath.Join(dir, bin)); err != nil {
			t.Skip("core plugins not built: " + bin)
		}
	}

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
	h := NewHost([]string{dir}, t.TempDir(), Deps{Settings: store.all, SetSetting: store.set, Secrets: secs})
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
	runWith := func(meta map[string]any) *recSink {
		sink := &recSink{meta: map[string]any{}}
		sess := chat.Session{Meta: meta, Messages: []chat.Message{{Role: chat.RoleUser, Text: "hi"}}}
		if err := r.RespondStream(context.Background(), sess, nil, sink); err != nil {
			t.Fatal(err)
		}
		return sink
	}

	sink := runWith(map[string]any{contracts.SessionMetaBindings: map[string]any{contracts.AgentRunner: "core.agent-chat"}})
	tools, system := last()
	if strings.Join(tools, ",") != "web_fetch,web_search" {
		t.Fatalf("chat runner tools = %v", tools)
	}
	if !strings.Contains(system, "Today's date:") || !strings.Contains(system, "cite the URLs") {
		t.Fatalf("chat runner system prompt = %q", system)
	}
	if sink.meta[contracts.MetaRunner] != "core.agent-chat" || sink.meta[contracts.MetaSteps] != float64(1) {
		t.Fatalf("chat runner meta = %v", sink.meta)
	}

	// An explicitly empty toolPlugins setting means no tools at all.
	store["plugin.core.agent-chat.toolPlugins"] = ""
	runWith(map[string]any{contracts.SessionMetaBindings: map[string]any{contracts.AgentRunner: "core.agent-chat"}})
	if tools, _ := last(); len(tools) != 0 {
		t.Fatalf("chat runner with no tool plugins offered %v", tools)
	}

	// Unbound: the coding agent, with dev tools and the web tools.
	runWith(nil)
	tools, _ = last()
	joined := "," + strings.Join(tools, ",") + ","
	for _, want := range []string{",read_file,", ",run_shell,", ",web_search,", ",memory_save,"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("coding agent tools %v missing %s", tools, want)
		}
	}
}
