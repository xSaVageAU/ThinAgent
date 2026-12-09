package paths

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveEnvOverride(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("THINAGENT_DATA_DIR", tmp)
	d, err := Resolve("ThinAgent")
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

func TestResolveLegacyEnvOverride(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("THINAGENT_DATA_DIR", "")
	t.Setenv("HEARTH_DATA_DIR", tmp)
	d, err := Resolve("ThinAgent")
	if err != nil {
		t.Fatal(err)
	}
	if d.Root != tmp {
		t.Fatalf("want %q, got %q", tmp, d.Root)
	}
}

func TestResolveAdoptsLegacyRoot(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("AppData", cfg)
	t.Setenv("THINAGENT_DATA_DIR", "")
	t.Setenv("HEARTH_DATA_DIR", "")
	legacy := filepath.Join(cfg, "Hearth")
	if err := os.MkdirAll(filepath.Join(legacy, "sessions"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "settings.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := Resolve("ThinAgent")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(cfg, "ThinAgent")
	if d.Root != want {
		t.Fatalf("want %q, got %q", want, d.Root)
	}
	if _, err := os.Stat(filepath.Join(want, "settings.json")); err != nil {
		t.Fatalf("legacy data not moved: %v", err)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("legacy root still present: %v", err)
	}
}

func TestResolveKeepsExistingRoot(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("AppData", cfg)
	t.Setenv("THINAGENT_DATA_DIR", "")
	t.Setenv("HEARTH_DATA_DIR", "")
	root := filepath.Join(cfg, "ThinAgent")
	legacy := filepath.Join(cfg, "Hearth")
	for _, dir := range []string{root, legacy} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	d, err := Resolve("ThinAgent")
	if err != nil {
		t.Fatal(err)
	}
	if d.Root != root {
		t.Fatalf("want %q, got %q", root, d.Root)
	}
	if _, err := os.Stat(legacy); err != nil {
		t.Fatalf("legacy root must be left alone when the new root exists: %v", err)
	}
}
