package agentkit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/thinagent-project/thinagent/pkg/contracts"
)

func writeFile(t *testing.T, dir, name, text string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestProjectPromptAndInstructions(t *testing.T) {
	a, b, c := t.TempDir(), t.TempDir(), t.TempDir()
	writeFile(t, a, "AGENTS.md", "\ufeffmain rules")
	writeFile(t, a, "CLAUDE.md", "ignored: AGENTS.md wins")
	claude := writeFile(t, b, "CLAUDE.md", "second rules")
	proj := &contracts.Project{Name: "Demo", RootPath: a, Folders: []string{b, c}}

	prompt := ProjectPrompt(proj, LoadInstructions(proj))
	for _, want := range []string{"## Project: Demo", "Main folder: " + a, "- " + b, "- " + c, "\nmain rules", "### " + claude, "second rules"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt is missing %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "ignored") {
		t.Error("CLAUDE.md should not load next to AGENTS.md")
	}
	if ProjectPrompt(nil, LoadInstructions(nil)) != "" {
		t.Error("no project should add nothing")
	}

	writeFile(t, c, "AGENTS.md", strings.Repeat("é", maxInstructionBytes))
	long := LoadInstructions(proj)[2].Content
	if !strings.Contains(long, "[truncated") || len(long) > maxInstructionBytes+80 || strings.Contains(long, "\ufffd") {
		t.Errorf("long file not truncated cleanly: %d bytes", len(long))
	}
}

func TestProjectChanges(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	agents := writeFile(t, a, "AGENTS.md", "rules v1")
	proj := &contracts.Project{Name: "Demo", RootPath: a}
	var sess contracts.Session
	step := func() string {
		t.Helper()
		note, next := projectChanges(sess, proj, LoadInstructions(proj))
		if next != nil {
			sess.Meta = map[string]any{contracts.SessionMetaProjectState: next.Map()}
		}
		return note
	}

	// A chat from before this was recorded learns the instructions once.
	if n := step(); !strings.Contains(n, "rules v1") || !strings.Contains(n, "<context-update>") {
		t.Fatalf("first note = %q", n)
	}
	if n := step(); n != "" {
		t.Fatalf("nothing changed, got %q", n)
	}
	writeFile(t, a, "AGENTS.md", "rules v2")
	if n := step(); !strings.Contains(n, "rules v2") || !strings.Contains(n, "replace the earlier version") {
		t.Fatalf("edited file note = %q", n)
	}
	proj.Folders = []string{b}
	if n := step(); !strings.Contains(n, "folders changed") || !strings.Contains(n, b) || strings.Contains(n, "rules v2") {
		t.Fatalf("added folder note = %q", n)
	}
	if err := os.Remove(agents); err != nil {
		t.Fatal(err)
	}
	if n := step(); !strings.Contains(n, agents+" no longer apply") {
		t.Fatalf("removed file note = %q", n)
	}
	proj = nil
	if n := step(); !strings.Contains(n, "no longer has a project folder") {
		t.Fatalf("removed project note = %q", n)
	}

	// An old chat whose frozen prompt already holds the file is not told twice.
	writeFile(t, a, "AGENTS.md", "rules v1")
	proj = &contracts.Project{Name: "Demo", RootPath: a}
	sess.Meta = map[string]any{contracts.SessionMetaSystemPromptSnapshot: "base\nrules v1"}
	if n := step(); n != "" {
		t.Fatalf("instructions repeated: %q", n)
	}
}
