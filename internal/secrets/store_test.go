package secrets

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSecretsRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "secrets.json")
	st, err := NewStore(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Set("core.provider.openrouter", "apiKey", "sk-or-test-12345"); err != nil {
		t.Fatal(err)
	}
	if !st.Has("core.provider.openrouter", "apiKey") {
		t.Fatal("expected Has=true")
	}
	// Verify plaintext is not stored on disk (on Windows DPAPI encrypts it).
	raw, _ := os.ReadFile(p)
	if strings.Contains(string(raw), "sk-or-test-12345") {
		t.Fatal("secret was written in plaintext!")
	}

	// Reload from disk and decrypt.
	st2, err := NewStore(p)
	if err != nil {
		t.Fatal(err)
	}
	val, ok, err := st2.Get("core.provider.openrouter", "apiKey")
	if err != nil || !ok || val != "sk-or-test-12345" {
		t.Fatalf("bad Get: val=%q ok=%v err=%v", val, ok, err)
	}
	// Other plugin cannot see it.
	if st2.Has("other.plugin", "apiKey") {
		t.Fatal("secret leaked across plugin scope")
	}
	if err := st2.Delete("core.provider.openrouter", "apiKey"); err != nil {
		t.Fatal(err)
	}
	if st2.Has("core.provider.openrouter", "apiKey") {
		t.Fatal("expected deleted secret")
	}
}
