package plugins

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/thinagent-project/thinagent/pkg/contracts"
)

// Dev tools refuse to do anything without a project; with one, file tools stay
// inside its folders unless the user allowed other paths.
func TestDevToolsNeedAProject(t *testing.T) {
	dir, _ := filepath.Abs("../../plugins")
	if _, err := os.Stat(filepath.Join(dir, "core.tools.dev", "bin", "devtools.exe")); err != nil {
		t.Skip("core plugins not built")
	}
	store := memStore{}
	h := NewHost([]string{dir}, t.TempDir(), Deps{Settings: store.all, SetSetting: store.set})
	h.Start()
	defer h.Stop()

	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("top secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(outside, "written.txt")
	call := func(name string, args map[string]any, root string, others ...string) contracts.ToolCallResult {
		t.Helper()
		a, _ := json.Marshal(args)
		raw, err := h.Call("core.tools.dev", "tools.call", contracts.ToolCallRequest{Name: name, Arguments: string(a), ProjectRoot: root, ProjectFolders: others})
		if err != nil {
			t.Fatal(err)
		}
		var res contracts.ToolCallResult
		if err := json.Unmarshal(raw, &res); err != nil {
			t.Fatal(err)
		}
		return res
	}
	pwd := map[string]any{"command": "(Get-Location).Path"}

	for name, args := range map[string]map[string]any{
		"read_file":   {"path": secret},
		"write_file":  {"path": target, "content": "x"},
		"edit_file":   {"path": secret, "old_text": "top", "new_text": "no"},
		"list_dir":    {"path": outside},
		"grep_search": {"pattern": "secret", "path": outside},
		"run_shell":   pwd,
	} {
		if res := call(name, args, ""); !res.IsError || !strings.Contains(res.Output, "need a project folder") {
			t.Errorf("%s without a project: %+v", name, res)
		}
	}
	if _, err := os.Stat(target); err == nil {
		t.Error("write_file wrote without a project")
	}

	proj := t.TempDir()
	if res := call("list_dir", map[string]any{"path": "."}, proj); res.IsError {
		t.Errorf("list_dir in a project: %+v", res)
	}
	if res := call("read_file", map[string]any{"path": secret}, proj); !res.IsError {
		t.Errorf("read outside the project should fail: %+v", res)
	}

	// The project's other folders work too, by absolute path.
	res := call("read_file", map[string]any{"path": secret}, proj, outside)
	if res.IsError || !strings.Contains(res.Output, "top secret") {
		t.Errorf("read in another project folder: %+v", res)
	}
	if res := call("run_shell", pwd, proj, outside); res.IsError || !strings.EqualFold(filepath.Base(strings.TrimSpace(res.Output)), filepath.Base(proj)) {
		t.Errorf("shell should start in the main folder: %+v", res)
	}
	// A sibling whose name starts with a project folder's name is outside.
	if res := call("list_dir", map[string]any{"path": outside + "-other"}, proj, outside); !res.IsError || !strings.Contains(res.Output, "outside the project's folders") {
		t.Errorf("sibling folder: %+v", res)
	}

	// The setting opens other paths inside a project only; no project still means no dev tools.
	store["plugin.core.tools.dev.allowOutsideProject"] = true
	if res := call("read_file", map[string]any{"path": secret}, proj); res.IsError || !strings.Contains(res.Output, "top secret") {
		t.Errorf("allowed read: %+v", res)
	}
	for _, name := range []string{"read_file", "run_shell"} {
		if res := call(name, map[string]any{"path": secret, "command": "hostname"}, ""); !res.IsError || !strings.Contains(res.Output, "need a project folder") {
			t.Errorf("%s without a project, setting on: %+v", name, res)
		}
	}
}

// Each bundled runner says which tab it suits; tab is only valid on agent.runner.
func TestRunnerTabs(t *testing.T) {
	dir, _ := filepath.Abs("../../plugins")
	for id, want := range map[string]string{"core.agent": "projects", "core.agent-chat": "chats"} {
		m, err := loadManifest(filepath.Join(dir, id))
		if err != nil {
			t.Fatal(err)
		}
		if p, ok := m.provide(contracts.AgentRunner); !ok || p.Tab != want {
			t.Errorf("%s tab = %q, want %q", id, p.Tab, want)
		}
	}
	for name, p := range map[string]obj{
		"unknown tab":     {"interface": "agent.runner", "tab": "sidebar"},
		"other interface": {"interface": "tools.provider", "tab": "chats"},
	} {
		root := t.TempDir()
		writeManifest(t, root, "m", false, obj{"provides": []obj{p}})
		if _, err := loadManifest(filepath.Join(root, "m")); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	root := t.TempDir()
	writeManifest(t, root, "r.chat", true, obj{"provides": []obj{{"interface": "agent.runner", "tab": "chats"}}})
	t.Setenv("THINAGENT_PLUGIN_TEST", "1")
	h := NewHost([]string{root}, t.TempDir(), Deps{})
	h.Start()
	defer h.Stop()
	if ps := h.ProvidersFor(contracts.AgentRunner); len(ps) != 1 || ps[0].Tab != "chats" {
		t.Errorf("providers = %+v", ps)
	}
}
