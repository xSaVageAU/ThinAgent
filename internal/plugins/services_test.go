package plugins

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/thinagent-project/thinagent/pkg/contracts"
)

func whoami(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var out struct{ Plugin string }
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out.Plugin
}

// UI service access (api.services) resolves like a backend's service.call.
func TestCallServiceAndSelectProvider(t *testing.T) {
	root := t.TempDir()
	writeManifest(t, root, "lib", false, obj{"defines": []obj{
		{"interface": "svc.one", "kind": "service"},
		{"interface": "svc.many", "kind": "service", "cardinality": "many"},
	}})
	writeManifest(t, root, "p.a", true, obj{"provides": []obj{{"interface": "svc.one"}, {"interface": "svc.many"}}})
	writeManifest(t, root, "p.b", true, obj{"provides": []obj{{"interface": "svc.one"}}})
	t.Setenv("THINAGENT_PLUGIN_TEST", "1")

	store := memStore{}
	h := NewHost([]string{root}, t.TempDir(), Deps{Settings: store.all, SetSetting: store.set})
	var changed []string
	h.OnSettingChange = func(k string) { changed = append(changed, k) }
	h.Start()
	defer h.Stop()
	ctx := context.Background()

	raw, err := h.CallService(ctx, "svc.one", "", "test.whoami", nil)
	if err != nil || whoami(t, raw) != "p.a" {
		t.Fatalf("svc.one before select: %s %v", raw, err)
	}
	if err := h.SelectProvider("svc.one", "p.b"); err != nil {
		t.Fatal(err)
	}
	if store["role.svc.one"] != "p.b" || len(changed) != 1 || changed[0] != "role.svc.one" {
		t.Fatalf("select: store=%v changed=%v", store, changed)
	}
	if raw, err = h.CallService(ctx, "svc.one", "", "test.whoami", nil); err != nil || whoami(t, raw) != "p.b" {
		t.Fatalf("svc.one after select: %s %v", raw, err)
	}
	if raw, err = h.CallService(ctx, "", "p.a", "test.whoami", nil); err != nil || whoami(t, raw) != "p.a" {
		t.Fatalf("by pluginId: %s %v", raw, err)
	}
	if _, err := h.CallService(ctx, "svc.many", "", "test.whoami", nil); err == nil || !strings.Contains(err.Error(), "many providers") {
		t.Fatalf("svc.many without pluginId: %v", err)
	}
	for _, c := range []struct{ iface, pid string }{{"svc.one", "lib"}, {"svc.many", "p.a"}, {"svc.one", "nope"}} {
		if err := h.SelectProvider(c.iface, c.pid); err == nil {
			t.Errorf("SelectProvider(%s, %s): want error", c.iface, c.pid)
		}
	}

	// settings.set writes only the calling plugin's own keys and reports the change.
	if _, err := h.Call("p.a", "test.setSetting", map[string]any{"key": "model", "value": "m1"}); err != nil {
		t.Fatal(err)
	}
	if store["plugin.p.a.model"] != "m1" || changed[len(changed)-1] != "plugin.p.a.model" {
		t.Fatalf("settings.set: store=%v changed=%v", store, changed)
	}
}

// OpenRouter speaks llm.provider v2: models.select stores the model, models.current reads it.
func TestOpenRouterModelSelection(t *testing.T) {
	dir, _ := filepath.Abs("../../plugins")
	if _, err := os.Stat(filepath.Join(dir, "core.provider.openrouter", "bin", "openrouter.exe")); err != nil {
		t.Skip("core plugins not built")
	}
	store := memStore{}
	h := NewHost([]string{dir}, t.TempDir(), Deps{Settings: store.all, SetSetting: store.set})
	h.Start()
	defer h.Stop()
	ctx := context.Background()

	cur := func() string {
		raw, err := h.CallService(ctx, contracts.LLMProvider, "", "models.current", nil)
		if err != nil {
			t.Fatal(err)
		}
		var m contracts.CurrentModel
		_ = json.Unmarshal(raw, &m)
		return m.ID
	}
	if got := cur(); got != "deepseek/deepseek-chat" {
		t.Fatalf("default model = %q", got)
	}
	if _, err := h.CallService(ctx, contracts.LLMProvider, "", "models.select", contracts.SelectModelRequest{ID: "anthropic/claude-x"}); err != nil {
		t.Fatal(err)
	}
	if got := cur(); got != "anthropic/claude-x" || store["plugin.core.provider.openrouter.model"] != "anthropic/claude-x" {
		t.Fatalf("after select: current=%q store=%v", got, store["plugin.core.provider.openrouter.model"])
	}
}
