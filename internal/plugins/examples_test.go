package plugins

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/thinagent-project/thinagent/internal/chat"
)

// The examples load, and the one with a backend does what it says.
func TestExamplePlugins(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed")
	}
	root, _ := filepath.Abs("../../examples/plugins")
	store := memStore{}
	h := NewHost([]string{root}, coreExceptA2A(), t.TempDir(), Deps{Settings: store.all, SetSetting: store.set, Secrets: memSecrets{}})
	disk, err := chat.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := chat.NewService(h.Storage(disk), chat.EchoResponder{})
	h.UseChat(svc)
	h.Start()
	defer h.Stop()

	dirs, _ := os.ReadDir(root)
	s := states(h)
	for _, d := range dirs {
		if d.IsDir() && s[d.Name()].State != StateRunning {
			t.Errorf("%s: %s %s", d.Name(), s[d.Name()].State, s[d.Name()].Error)
		}
	}
	if s["core.session-info"].ReplacedBy != "example.tokens" {
		t.Errorf("core.session-info = %+v", s["core.session-info"])
	}
	if a, ok := h.Agents().Agent("reviewer"); !ok || a.RunsOn != "core.agent" || a.Source != "plugin" {
		t.Errorf("reviewer = %+v", a)
	}
	if p := h.Interfaces().Problems; len(p) > 0 {
		t.Errorf("problems: %+v", p)
	}

	// Trash: deleting is still deleting, but there is a way back.
	sess, err := svc.SendMessage("", "keep me")
	if err != nil {
		t.Fatal(err)
	}
	if err := h.DoInto(t.Context(), "", "session.delete", map[string]string{"id": sess.ID}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GetSession(sess.ID); err == nil {
		t.Fatal("not deleted")
	}
	if text, _, _, err := h.RunCommand("trash", "", ""); err != nil || !strings.Contains(text, "1. keep me") {
		t.Fatalf("/trash = %q, %v", text, err)
	}
	if text, _, _, err := h.RunCommand("restore", "1", ""); err != nil || !strings.Contains(text, "Restored") {
		t.Fatalf("/restore = %q, %v", text, err)
	}
	if back, err := svc.GetSession(sess.ID); err != nil || len(back.Messages) != 2 {
		t.Fatalf("restored = %+v, %v", back, err)
	}
}
