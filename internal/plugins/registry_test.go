package plugins

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// writeManifest writes plugin id under root. With backend, the test binary
// serves it (see TestMain).
func writeManifest(t *testing.T, root, id string, backend bool, fields map[string]any) {
	t.Helper()
	dir := filepath.Join(root, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	m := map[string]any{"id": id, "name": id, "version": "0.1.0", "apiVersion": "0"}
	if backend {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		rel, err := filepath.Rel(dir, exe)
		if err != nil {
			t.Fatal(err)
		}
		m["backend"] = map[string]any{"command": filepath.ToSlash(rel)}
	}
	for k, v := range fields {
		m[k] = v
	}
	b, _ := json.Marshal(m)
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

type obj = map[string]any

func providerIDs(ps []RoleProvider) []string {
	out := []string{}
	for _, p := range ps {
		out = append(out, p.PluginID)
	}
	return out
}

func problemTexts(r InterfaceReport) []string {
	var out []string
	for _, p := range r.Problems {
		out = append(out, p.PluginID+": "+p.Message)
	}
	return out
}

func hasProblem(r InterfaceReport, pluginID, substr string) bool {
	for _, p := range r.Problems {
		if p.PluginID == pluginID && strings.Contains(p.Message, substr) {
			return true
		}
	}
	return false
}

func TestInterfaceRegistry(t *testing.T) {
	root := t.TempDir()
	writeManifest(t, root, "lib", false, obj{"defines": []obj{
		{"interface": "svc.one", "kind": "service", "version": 1},
		{"interface": "svc.many", "kind": "service", "cardinality": "many"},
		{"interface": "hook.x", "kind": "hook", "version": 2},
	}})
	writeManifest(t, root, "p.a", true, obj{
		"provides": []obj{{"interface": "svc.one", "version": 1}, {"interface": "hook.x", "version": 2}},
		"consumes": []obj{
			{"interface": "svc.many"},
			{"interface": "nope"},
			{"interface": "nope.optional", "optional": true},
		},
	})
	writeManifest(t, root, "p.b", true, obj{
		"provides": []obj{{"interface": "svc.one"}, {"interface": "hook.x", "version": 1}},
		"consumes": []obj{{"interface": "hook.x"}},
	})
	writeManifest(t, root, "p.c", true, obj{
		"provides": []obj{{"interface": "svc.one", "version": 3}},
	})
	writeManifest(t, root, "p.d", false, obj{"defines": []obj{{"interface": "svc.one", "kind": "service"}}})
	t.Setenv("THINAGENT_PLUGIN_TEST", "1")

	store := memStore{}
	h := NewHost([]string{root}, t.TempDir(), Deps{Settings: store.all, SetSetting: store.set})
	h.Start()
	defer h.Stop()
	for id, info := range states(h) {
		if info.State != StateRunning {
			t.Fatalf("%s: state=%q err=%q", id, info.State, info.Error)
		}
	}

	// p.c states a version the definer does not speak, so it is not bound.
	if got := providerIDs(h.ProvidersFor("svc.one")); !reflect.DeepEqual(got, []string{"p.a", "p.b"}) {
		t.Fatalf("svc.one providers = %v", got)
	}
	if id, err := h.resolveOne("svc.one"); err != nil || id != "p.a" {
		t.Fatalf("resolveOne(svc.one) = %q, %v", id, err)
	}
	if _, err := h.resolveOne("svc.many"); err == nil || !strings.Contains(err.Error(), "many providers") {
		t.Fatalf("resolveOne(svc.many) err = %v", err)
	}
	if _, err := h.resolveOne("hook.x"); err == nil {
		t.Fatal("resolveOne(hook.x) should fail: it is a hook")
	}

	r := h.Interfaces()
	for _, want := range []struct{ plugin, text string }{
		{"p.d", "svc.one, which lib already defines"},
		{"p.c", "provides svc.one version 3, but lib defines version 1"},
		{"p.b", "provides hook.x version 1, but lib defines version 2"},
		{"p.a", "needs svc.many, which nothing running provides"},
		{"p.a", "needs nope, which nothing running defines"},
		// p.b runs hook.x, but p.b is not the selected svc.one provider.
		{"p.a", "only run by p.b (not the active svc.one)"},
	} {
		if !hasProblem(r, want.plugin, want.text) {
			t.Errorf("missing problem %s: %q\ngot:\n%s", want.plugin, want.text, strings.Join(problemTexts(r), "\n"))
		}
	}
	if hasProblem(r, "p.a", "nope.optional") {
		t.Error("an optional dependency must not be reported")
	}

	// Selecting p.b makes it the active runner of hook.x.
	store["role.svc.one"] = "p.b"
	if hasProblem(h.Interfaces(), "p.a", "hook.x") {
		t.Errorf("hook.x is run by the active svc.one provider now:\n%s", strings.Join(problemTexts(h.Interfaces()), "\n"))
	}
	if id, _ := h.ActiveProvider("svc.one"); id != "p.b" {
		t.Fatalf("ActiveProvider(svc.one) = %q, want p.b", id)
	}
}

// A failing hook handler is skipped; the rest of the pipeline still runs.
func TestRunHookSkipsFailingHandler(t *testing.T) {
	root := t.TempDir()
	writeManifest(t, root, "hook.fail", true, obj{"provides": []obj{{"interface": "h", "priority": 10}}})
	writeManifest(t, root, "hook.ok", true, obj{"provides": []obj{{"interface": "h", "priority": 20}}})
	// The legacy contributes.hooks form still works.
	writeManifest(t, root, "hook.legacy", true, obj{"contributes": obj{"hooks": []obj{{"hook": "h", "priority": 30}}}})
	t.Setenv("THINAGENT_PLUGIN_TEST", "1")

	h := NewHost([]string{root}, t.TempDir(), Deps{})
	h.Start()
	defer h.Stop()

	res, handled, _, err := h.RunHook(context.Background(), "h", map[string]any{"seen": []any{}})
	if err != nil || handled {
		t.Fatalf("RunHook: handled=%v err=%v", handled, err)
	}
	if got := res["seen"]; !reflect.DeepEqual(got, []any{"hook.ok", "hook.legacy"}) {
		t.Fatalf("seen = %v", got)
	}
}

func TestManifestRejectsBadInterfaces(t *testing.T) {
	for name, fields := range map[string]obj{
		"kind":        {"defines": []obj{{"interface": "x", "kind": "thing"}}},
		"cardinality": {"defines": []obj{{"interface": "x", "kind": "service", "cardinality": "some"}}},
		"hook card":   {"defines": []obj{{"interface": "x", "kind": "hook", "cardinality": "one"}}},
		"name":        {"provides": []obj{{"interface": "bad name"}}},
		"version":     {"consumes": []obj{{"interface": "x", "version": -1}}},
	} {
		root := t.TempDir()
		writeManifest(t, root, "m", false, fields)
		if _, err := loadManifest(filepath.Join(root, "m")); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	root := t.TempDir()
	writeManifest(t, root, "m", false, obj{"defines": []obj{{"interface": "x", "kind": "service"}}})
	m, err := loadManifest(filepath.Join(root, "m"))
	if err != nil {
		t.Fatal(err)
	}
	if d := m.Defines[0]; d.Cardinality != CardinalityOne || d.Version != 1 {
		t.Fatalf("defaults: %+v", d)
	}
}

// The bundled plugins, as shipped, have every need met and every hook run.
func TestBundledPluginsHaveNoProblems(t *testing.T) {
	dir, _ := filepath.Abs("../../plugins")
	if _, err := os.Stat(filepath.Join(dir, "core.agent", "bin", "agent.exe")); err != nil {
		t.Skip("core plugins not built")
	}
	h := NewHost([]string{dir}, t.TempDir(), Deps{})
	h.Start()
	defer h.Stop()

	r := h.Interfaces()
	if len(r.Problems) > 0 {
		t.Fatalf("problems:\n%s", strings.Join(problemTexts(r), "\n"))
	}
	byName := map[string]InterfaceInfo{}
	for _, i := range r.Interfaces {
		byName[i.Name] = i
	}
	bt := byName["agent.beforeTurn"]
	if bt.Definer != "core.agent-contracts" || !reflect.DeepEqual(bt.Providers, []string{"core.memory", "core.self-extend"}) ||
		!reflect.DeepEqual(bt.Consumers, []string{"core.agent"}) {
		t.Fatalf("agent.beforeTurn = %+v", bt)
	}
	if ar := byName["agent.runner"]; ar.Definer != CoreDefiner || ar.Active != "core.agent" {
		t.Fatalf("agent.runner = %+v", ar)
	}
	if tp := byName["tools.provider"]; tp.Cardinality != CardinalityMany || len(tp.Providers) != 4 {
		t.Fatalf("tools.provider = %+v", tp)
	}
}
