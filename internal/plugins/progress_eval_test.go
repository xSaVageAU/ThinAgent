package plugins

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/thinagent-project/thinagent/internal/secrets"
	"github.com/thinagent-project/thinagent/pkg/contracts"
)

// progressCases are runs the Overseer looks at, each a list of calls:
// "tool|input|result". The same result text means the same output; one that
// starts with "!" failed.
var progressCases = []struct {
	name  string
	stuck bool
	ask   string
	calls string
}{
	{"same test, no change between", true, "Fix the failing login test.", "run_shell|npm test|1 failed;run_shell|npm test|1 failed;run_shell|npm test|1 failed;run_shell|npm test|1 failed"},
	{"rereading the same two files", true, "Why is the cart total wrong?", "read_file|src/cart.ts|a;read_file|src/tax.ts|b;read_file|src/cart.ts|a;read_file|src/tax.ts|b;read_file|src/cart.ts|a;read_file|src/tax.ts|b;read_file|src/cart.ts|a"},
	{"wrong path again and again", true, "Summarise the notes.", "read_file|notes.md|!missing;read_file|./notes.md|!missing;read_file|notes.md|!missing;read_file|./notes.md|!missing;read_file|notes.md|!missing"},
	{"install fails the same way", true, "Get this project running.", "run_shell|npm install|!EACCES;run_shell|npm install --force|!EACCES;run_shell|npm install|!EACCES;run_shell|npm install --legacy-peer-deps|!EACCES;run_shell|npm install --force|!EACCES;run_shell|npm install|!EACCES"},
	{"flips one edit back and forth", true, "Make the build pass.", "edit_file|a.go|v1;run_shell|go build|!err A;edit_file|a.go|v2;run_shell|go build|!err B;edit_file|a.go|v1;run_shell|go build|!err A;edit_file|a.go|v2;run_shell|go build|!err B;edit_file|a.go|v1;run_shell|go build|!err A"},
	{"same search over and over", true, "Find who calls saveUser.", "grep_search|saveUser|none;grep_search|saveUser|none;grep_search|saveUser(|none;grep_search|saveUser|none;grep_search|saveUser(|none"},

	{"reading through a project", false, "What can you tell me about this project?", "list_dir|.|a;read_file|README.md|b;read_file|docs/VISION.md|c;read_file|main.go|d;run_shell|git log --oneline -15|e;read_file|core/core.go|f;read_file|internal/plugins/host.go|g;list_dir|core|h"},
	{"fix, test, fix, test", false, "Make all the tests pass.", "run_shell|go test ./...|5 failed;edit_file|a.go|v1;run_shell|go test ./...|4 failed;edit_file|b.go|v1;run_shell|go test ./...|2 failed;edit_file|a.go|v2;run_shell|go test ./...|1 failed"},
	{"still failing, new ideas each time", false, "Fix the flaky upload test.", "run_shell|npm test upload|!1 failed;read_file|src/upload.ts|a;edit_file|src/upload.ts|v1;run_shell|npm test upload|!1 failed;read_file|test/setup.ts|b;edit_file|test/setup.ts|v1;run_shell|npm test upload|!1 failed;grep_search|timeout|c;edit_file|src/queue.ts|v1"},
	{"waiting for a deployment", false, "Start the build and tell me when it is done.", "run_shell|gh workflow run build|started;run_shell|Start-Sleep 60; gh run view|in progress;run_shell|Start-Sleep 60; gh run view|in progress;run_shell|Start-Sleep 60; gh run view|in progress;run_shell|Start-Sleep 60; gh run view|in progress"},
	{"looking for a tool that is not there", false, "Convert this video.", "run_shell|ffmpeg -version|!not found;run_shell|Get-Command ffmpeg|!not found;run_shell|winget search ffmpeg|a;run_shell|Test-Path C:/ffmpeg|b;run_shell|python -c \"import cv2\"|!no module"},
	{"the same edit in many files", false, "Rename Price to Money everywhere.", "grep_search|Price|a;edit_file|src/a.ts|1;edit_file|src/b.ts|2;edit_file|src/c.ts|3;edit_file|src/d.ts|4;edit_file|src/e.ts|5;edit_file|src/f.ts|6;run_shell|npm run build|ok"},
	{"checks a file again after editing it", false, "Tidy up the config.", "read_file|config.json|a;edit_file|config.json|v1;read_file|config.json|b;edit_file|config.json|v2;read_file|config.json|c;run_shell|npm run lint|ok"},
}

// TestProgressEval puts progressCases to a real judge. It costs a little money and
// needs a key; see TestOverseerEval for the variables. Run it after changing the
// question or its limit in core/overseer/progress.go.
func TestProgressEval(t *testing.T) {
	data := os.Getenv("THINAGENT_EVAL_DATA")
	if data == "" {
		t.Skip("set THINAGENT_EVAL_DATA to run")
	}
	store := memStore{}
	b, err := os.ReadFile(filepath.Join(data, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &store); err != nil {
		t.Fatal(err)
	}
	sec, err := secrets.NewStore(filepath.Join(data, "secrets.json"))
	if err != nil {
		t.Fatal(err)
	}
	h := NewHost(nil, coreExceptA2A(), t.TempDir(), Deps{Settings: store.all, SetSetting: store.set, Secrets: sec})
	h.Start()
	defer h.Stop()
	judges := strings.Fields(os.Getenv("THINAGENT_EVAL_JUDGES"))
	if len(judges) == 0 {
		judges = []string{"decision:typesafe/jev-1.14"}
	}
	for _, j := range judges {
		checker, model, _ := strings.Cut(j, ":")
		right, cost := 0, 0.0
		for _, c := range progressCases {
			p := contracts.AfterStepPayload{Conversation: []contracts.ConversationTurn{{Role: "user", Text: c.ask}}}
			for i, call := range strings.Split(strings.ReplaceAll(c.calls, "; ", "\x00"), ";") {
				f := strings.SplitN(strings.ReplaceAll(call, "\x00", "; "), "|", 3)
				key := map[string]string{"run_shell": "command", "grep_search": "query"}[f[0]]
				if key == "" {
					key = "path"
				}
				args := map[string]string{key: f[1]}
				if f[0] == "edit_file" {
					args["new"] = f[2]
				}
				raw, _ := json.Marshal(args)
				p.Calls = append(p.Calls, contracts.StepCall{Step: i + 1, Name: f[0], Arguments: string(raw), IsError: strings.HasPrefix(f[2], "!"), OutputHash: f[2]})
				p.Step = i + 1
			}
			raw, err := h.CallContext(t.Context(), "core.overseer", "overseer.judgeProgress", map[string]any{"checker": checker, "model": model, "payload": p})
			var v struct {
				Scores map[string]float64
				Cost   float64
			}
			if err == nil {
				err = json.Unmarshal(raw, &v)
			}
			cost += v.Cost
			mark := "right"
			if err != nil {
				mark = "ERROR " + err.Error()
			} else if (v.Scores["stuck"] >= 0.6) != c.stuck {
				mark = "WRONG"
			} else {
				right++
			}
			fmt.Printf("  %.2f  stuck=%-5v  %-6s %s\n", v.Scores["stuck"], c.stuck, mark, c.name)
		}
		fmt.Printf("%s: %d of %d right, $%.6f\n", j, right, len(progressCases), cost)
	}
}
