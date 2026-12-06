package plugins

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// memStore mimics internal/settings: it keeps exactly the value that was Set
// (a []string), while values loaded from disk are []any.
type memStore map[string]any

func (m memStore) all() map[string]any { return m }
func (m memStore) set(k string, v any) error {
	m[k] = v
	return nil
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
	h := NewHost([]string{root}, t.TempDir(), Deps{Settings: store.all, SetSetting: store.set})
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

// Integration test against the real sample plugins. Needs `go run ./scripts/build-plugins` first.
func TestHostRunsSlashPlugin(t *testing.T) {
	dir, _ := filepath.Abs("../../plugins")
	if _, err := os.Stat(filepath.Join(dir, "hearth.slash", "bin", "slash.exe")); err != nil {
		if _, err2 := os.Stat(filepath.Join(dir, "hearth.slash", "bin", "slash")); err2 != nil {
			t.Skip("slash plugin not built")
		}
	}
	h := NewHost([]string{dir}, t.TempDir(), Deps{
		Sessions: func() (any, error) { return []map[string]int{{"count": 2}, {"count": 3}}, nil },
	})
	h.Start()
	defer h.Stop()

	infos := map[string]Info{}
	for _, i := range h.List() {
		infos[i.Manifest.ID] = i
	}
	for _, id := range []string{"hearth.slash", "hearth.clock", "hearth.themes-extra", "hearth.msg-actions"} {
		if infos[id].State != StateRunning {
			t.Fatalf("%s: state=%q err=%q", id, infos[id].State, infos[id].Error)
		}
	}

	text, pid, found, err := h.RunCommand("reverse", "abc", "")
	if err != nil || !found || pid != "hearth.slash" || text != "cba" {
		t.Fatalf("reverse: %q %q %v %v", text, pid, found, err)
	}
	if text, _, _, err = h.RunCommand("roll", "3d6", ""); err != nil || !strings.Contains(text, "3d6") {
		t.Fatalf("roll: %q %v", text, err)
	}
	if text, _, _, err = h.RunCommand("stats", "", ""); err != nil || !strings.Contains(text, "2 chats, 5 messages") {
		t.Fatalf("stats (plugin->host call): %q %v", text, err)
	}
	if _, _, found, _ = h.RunCommand("nope", "", ""); found {
		t.Fatal("unknown command reported found")
	}

	// Hot reload: touching the manifest restarts the plugin and bumps Rev.
	before := h.List()
	var rev int
	for _, i := range before {
		if i.Manifest.ID == "hearth.slash" {
			rev = i.Rev
		}
	}
	mf := filepath.Join(dir, "hearth.slash", "plugin.json")
	now := time.Now().Add(time.Minute)
	_ = os.Chtimes(mf, now, now)
	defer os.Chtimes(mf, time.Now(), time.Now())
	h.scan()
	for _, i := range h.List() {
		if i.Manifest.ID == "hearth.slash" && (i.Rev <= rev || i.State != StateRunning) {
			t.Fatalf("no reload: rev %d -> %d state %s", rev, i.Rev, i.State)
		}
	}
	if text, _, _, err = h.RunCommand("reverse", "xy", ""); err != nil || text != "yx" {
		t.Fatalf("after reload: %q %v", text, err)
	}
}
