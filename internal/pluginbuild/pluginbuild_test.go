package pluginbuild

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writePlugin(t *testing.T, root, name, manifest string, files ...string) string {
	t.Helper()
	dir := filepath.Join(root, "plugins", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(dir, f), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestDiscoverGoPlugin(t *testing.T) {
	root := t.TempDir()
	dir := writePlugin(t, root, "go-plugin", `{"id":"p.go","backend":{"command":"bin/go"}}`, "main.go")

	plugins, err := Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(plugins) != 1 {
		t.Fatalf("got %d plugins, want 1: %+v", len(plugins), plugins)
	}
	p := plugins[0]
	if p.ID != "p.go" || p.Language != "go" {
		t.Fatalf("got %+v, want go plugin p.go", p)
	}
	if want := filepath.Join(dir, "bin", "go.exe"); p.Out != want {
		t.Fatalf("out = %s, want %s", p.Out, want)
	}
}

func TestDiscoverDeclaredLanguage(t *testing.T) {
	root := t.TempDir()
	writePlugin(t, root, "rust-plugin", `{"id":"p.rs","backend":{"command":"bin/rs","language":"Rust"}}`, "Cargo.toml")

	plugins, err := Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(plugins) != 1 || plugins[0].Language != "rust" {
		t.Fatalf("got %+v, want one rust plugin", plugins)
	}
}

func TestDiscoverSkipsUIOnlyAndPrebuilt(t *testing.T) {
	root := t.TempDir()
	writePlugin(t, root, "ui-only", `{"id":"p.ui"}`)
	writePlugin(t, root, "prebuilt", `{"id":"p.bin","backend":{"command":"bin/x"}}`, "x.bin")

	plugins, err := Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(plugins) != 0 {
		t.Fatalf("got %+v, want no buildable plugins", plugins)
	}
}

func TestBuildUnknownLanguageFails(t *testing.T) {
	err := Build(t.TempDir(), []Plugin{{ID: "p.rs", Language: "rust"}}, io.Discard)
	if err == nil {
		t.Fatal("expected error for unregistered language")
	}
	if !strings.Contains(err.Error(), `no builder registered for language "rust"`) {
		t.Fatalf("error = %v", err)
	}
}
