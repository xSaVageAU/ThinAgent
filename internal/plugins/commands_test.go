package plugins

import "testing"

// Runner commands are listed for discovery but never routed to a plugin:
// the message goes to the agent runner like any other text.
func TestRunnerCommandsAreListedNotRouted(t *testing.T) {
	root := t.TempDir()
	writeManifest(t, root, "runner.cmds", true, obj{"contributes": obj{"commands": []obj{
		{"name": "compact", "description": "Summarise", "runner": true},
		{"name": "reverse", "description": "Reverse text"},
	}}})
	t.Setenv("THINAGENT_PLUGIN_TEST", "1")
	h := NewHost([]string{root}, nil, t.TempDir(), Deps{})
	h.Start()
	defer h.Stop()

	cmds := h.Commands()
	if len(cmds) != 2 || cmds[0].Name != "compact" || !cmds[0].Runner || cmds[1].Runner {
		t.Fatalf("commands = %+v", cmds)
	}
	if _, _, found, _ := h.RunCommand("compact", "", ""); found {
		t.Fatal("a runner command must not be routed to its plugin")
	}
	if text, _, found, err := h.RunCommand("reverse", "abc", ""); !found || err != nil || text != "cba" {
		t.Fatalf("plugin command: %q %v %v", text, found, err)
	}
}
