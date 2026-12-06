package paths

import (
	"path/filepath"
	"testing"
)

func TestResolveEnvOverride(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HEARTH_DATA_DIR", tmp)
	d, err := Resolve("Hearth")
	if err != nil {
		t.Fatal(err)
	}
	if d.Root != tmp {
		t.Fatalf("want %q, got %q", tmp, d.Root)
	}
	if d.PluginCacheDir("core.git") != filepath.Join(tmp, "plugin-data", "core.git", "cache") {
		t.Fatalf("unexpected cache dir: %q", d.PluginCacheDir("core.git"))
	}
	if d.PluginStateFile("user.timer") != filepath.Join(tmp, "plugin-data", "user.timer", "state.json") {
		t.Fatalf("unexpected state file: %q", d.PluginStateFile("user.timer"))
	}
}
