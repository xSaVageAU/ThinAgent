package pluginbuild

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStage(t *testing.T) {
	root, dst := t.TempDir(), t.TempDir()
	dir := writePlugin(t, root, "go-plugin", `{"id":"p.go","backend":{"command":"bin/go"}}`, "main.go")
	writePlugin(t, root, "ui-only", `{"id":"p.ui"}`, "notes.txt")

	if _, err := Stage(root, dst); err == nil {
		t.Fatal("want an error for an unbuilt backend")
	}
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bin", "go.exe"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	n, err := Stage(root, dst)
	if err != nil || n != 2 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	for _, f := range []string{"go-plugin/plugin.json", "go-plugin/bin/go.exe", "ui-only/plugin.json", "ui-only/notes.txt"} {
		if _, err := os.Stat(filepath.Join(dst, f)); err != nil {
			t.Error(err)
		}
	}
	if _, err := os.Stat(filepath.Join(dst, "go-plugin", "main.go")); !os.IsNotExist(err) {
		t.Error("Go sources must not ship")
	}
}
