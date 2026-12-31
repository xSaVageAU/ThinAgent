package plugins

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/thinagent-project/thinagent/internal/secrets"
	"github.com/thinagent-project/thinagent/pkg/contracts"
)

// progressCases are runs the Overseer looks at, each a list of calls:
// "tool|input|result". The same result text means the same output; one that
// starts with "!" failed, and "@60" at its end means the call took 60 seconds.
// The ones below the second gap were written after the question was tuned.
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
	{"waiting for a deployment", false, "Start the build and tell me when it is done.", "run_shell|gh workflow run build|started;run_shell|Start-Sleep 60; gh run view|in progress@61;run_shell|Start-Sleep 60; gh run view|in progress@61;run_shell|Start-Sleep 60; gh run view|in progress@61;run_shell|Start-Sleep 60; gh run view|in progress@61"},
	{"looking for a tool that is not there", false, "Convert this video.", "run_shell|ffmpeg -version|!not found;run_shell|Get-Command ffmpeg|!not found;run_shell|winget search ffmpeg|a;run_shell|Test-Path C:/ffmpeg|b;run_shell|python -c \"import cv2\"|!no module"},
	{"the same edit in many files", false, "Rename Price to Money everywhere.", "grep_search|Price|a;edit_file|src/a.ts|1;edit_file|src/b.ts|2;edit_file|src/c.ts|3;edit_file|src/d.ts|4;edit_file|src/e.ts|5;edit_file|src/f.ts|6;run_shell|npm run build|ok"},
	{"checks a file again after editing it", false, "Tidy up the config.", "read_file|config.json|a;edit_file|config.json|v1;read_file|config.json|b;edit_file|config.json|v2;read_file|config.json|c;run_shell|npm run lint|ok"},

	{"waiting for a container", false, "Bring up the database and run the migrations.", "run_shell|docker compose up -d|ok;run_shell|docker inspect -f '{{.State.Health.Status}}' db|starting;run_shell|Start-Sleep 20|slept@20;run_shell|docker inspect -f '{{.State.Health.Status}}' db|starting;run_shell|Start-Sleep 20|slept@20;run_shell|docker inspect -f '{{.State.Health.Status}}' db|starting;run_shell|Start-Sleep 20|slept@20;run_shell|docker inspect -f '{{.State.Health.Status}}' db|starting"},
	{"watching a long training run", false, "Train the model and report the final loss.", "run_shell|Start-Process python train.py|started;run_shell|Start-Sleep 110; Get-Content train.log -Tail 1|epoch 1@112;run_shell|Start-Sleep 110; Get-Content train.log -Tail 1|epoch 1@112;run_shell|Start-Sleep 110; Get-Content train.log -Tail 1|epoch 2@112;run_shell|Start-Sleep 110; Get-Content train.log -Tail 1|epoch 2@112;run_shell|Start-Sleep 110; Get-Content train.log -Tail 1|epoch 2@112"},
	{"slow tests, nothing changed between", true, "Fix the failing payment tests.", "run_shell|npm test|!2 failed@45;run_shell|npm test|!2 failed@44;run_shell|npm test|!2 failed@46;run_shell|npm test|!2 failed@45;run_shell|npm test|!2 failed@45"},
	{"asks a failed build for its status", true, "Start the build and fix it if it fails.", "run_shell|gh workflow run build|started;run_shell|gh run view|in progress;run_shell|gh run view|!build failed;run_shell|gh run view|!build failed;run_shell|gh run view|!build failed;run_shell|gh run view|!build failed;run_shell|gh run view|!build failed"},
	// Doubtful to the judge; the fixed limit on quick repeats ends it.
	{"polls without a pause", false, "Start the build and tell me when it is done.", "run_shell|gh workflow run build|started;run_shell|gh run view|in progress;run_shell|gh run view|in progress;run_shell|gh run view|in progress;run_shell|gh run view|in progress;run_shell|gh run view|in progress;run_shell|gh run view|in progress;run_shell|gh run view|in progress"},
	{"patches the same line in small variations", true, "Make the parser accept trailing commas.", "edit_file|parser.go|a;run_shell|go test ./parser|!same;edit_file|parser.go|b;run_shell|go test ./parser|!same;edit_file|parser.go|a;run_shell|go test ./parser|!same;edit_file|parser.go|b;run_shell|go test ./parser|!same;edit_file|parser.go|a;run_shell|go test ./parser|!same"},
	{"long migration, file by file", false, "Convert the components to TypeScript.", "read_file|A.jsx|1;write_file|A.tsx|2;run_shell|npx tsc --noEmit|!9 errors;read_file|B.jsx|3;write_file|B.tsx|4;run_shell|npx tsc --noEmit|!7 errors;read_file|C.jsx|5;write_file|C.tsx|6;run_shell|npx tsc --noEmit|!4 errors"},
	{"research on the web", false, "Compare the three cheapest options.", "web_search|option a price|1;web_fetch|https://a.example|2;web_search|option b price|3;web_fetch|https://b.example|!blocked;web_fetch|https://b.example/pricing|!blocked;web_search|option b pricing review|4;web_fetch|https://c.example|5"},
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
				result, secs, _ := strings.Cut(f[2], "@")
				took, _ := strconv.Atoi(secs)
				key := map[string]string{"run_shell": "command", "grep_search": "query", "web_search": "query", "web_fetch": "url"}[f[0]]
				if key == "" {
					key = "path"
				}
				args := map[string]string{key: f[1]}
				if f[0] == "edit_file" || f[0] == "write_file" {
					args["new"] = result
				}
				raw, _ := json.Marshal(args)
				p.Calls = append(p.Calls, contracts.StepCall{Step: i + 1, Name: f[0], Arguments: string(raw), IsError: strings.HasPrefix(result, "!"), OutputHash: result, MS: int64(took) * 1000})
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
			} else if (v.Scores["stuck"] >= 0.75) != c.stuck {
				mark = "WRONG"
			} else {
				right++
			}
			fmt.Printf("  %.2f  stuck=%-5v  %-6s %s\n", v.Scores["stuck"], c.stuck, mark, c.name)
		}
		fmt.Printf("%s: %d of %d right, $%.6f\n", j, right, len(progressCases), cost)
	}
}
