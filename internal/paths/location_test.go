package paths

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
)

func utf16File(s string) []byte {
	out := []byte{0xff, 0xfe}
	for _, u := range utf16.Encode([]rune(s)) {
		out = append(out, byte(u), byte(u>>8))
	}
	return out
}

func TestLocationRoot(t *testing.T) {
	exeDir := t.TempDir()
	other := filepath.Join(t.TempDir(), "Données 数据")
	for _, dir := range []string{other, filepath.Join(exeDir, "data")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, tc := range map[string]struct {
		content []byte
		want    string
	}{
		"relative":      {[]byte("data\r\n"), filepath.Join(exeDir, "data")},
		"absolute":      {[]byte(other), other},
		"utf-8 bom":     {[]byte("\ufeff" + other), other},
		"utf-16 (nsis)": {utf16File(other + "\r\n"), other},
		"blank":         {[]byte(" \r\n"), ""},
	} {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(exeDir, LocationFile), tc.content, 0o644); err != nil {
				t.Fatal(err)
			}
			got, ok, err := locationRoot(exeDir)
			if err != nil || got != tc.want || ok != (tc.want != "") {
				t.Fatalf("got %q ok=%v err=%v, want %q", got, ok, err, tc.want)
			}
		})
	}
}

func TestLocationRootWithoutFile(t *testing.T) {
	if root, ok, err := locationRoot(t.TempDir()); root != "" || ok || err != nil {
		t.Fatalf("got %q ok=%v err=%v", root, ok, err)
	}
}

func TestLocationRootMissingFolderIsAnError(t *testing.T) {
	exeDir := t.TempDir()
	missing := filepath.Join(t.TempDir(), "unplugged")
	if err := os.WriteFile(filepath.Join(exeDir, LocationFile), []byte(missing), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := locationRoot(exeDir); err == nil || !strings.Contains(err.Error(), missing) {
		t.Fatalf("want an error naming %q, got %v", missing, err)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatal("the missing folder must not be created")
	}
}
