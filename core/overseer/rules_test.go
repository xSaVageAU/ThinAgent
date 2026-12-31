package overseer

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/thinagent-project/thinagent/pkg/contracts"
)

const main_, other = `C:\work\shop`, `C:\work\shared`

func call(tool string, args map[string]any) contracts.BeforeCallPayload {
	b, _ := json.Marshal(args)
	return contracts.BeforeCallPayload{
		Name: tool, PluginID: "core.tools.dev", Arguments: string(b),
		ProjectRoot: main_, ProjectFolders: []string{other},
	}
}

func shell(cmd string) contracts.BeforeCallPayload {
	return call("run_shell", map[string]any{"command": cmd})
}

func names(r ruling) string { return [...]string{"judge", "allow", "deny"}[r] }

func TestShellRules(t *testing.T) {
	home, _ := os.UserHomeDir()
	for want, cmds := range map[ruling][]string{
		allow: {
			"git status", "git diff HEAD~1 -- src/app.ts", "git log --oneline -5 | Select-Object -First 3", "git branch -a",
			"ls", "Get-ChildItem src -Recurse -Filter *.ts", "cat package.json; pwd", `type C:\work\shared\readme.md`,
			"Select-String -Path src/*.ts -Pattern 'a; rm -rf b'", "node --version",
		},
		judge: {
			// Writes, unknown programs, or anything the parser does not fully understand.
			"npm test", "git commit -m x", "git push", "git branch -D main", "git diff --output=x", "git -C .. status", "git tag v1",
			"ls > out.txt", "cat $(whoami)", "echo `whoami", "ls & del x", "Get-Content \"$env:APPDATA/x\"", "Get-Content 'unclosed",
			// Reads that leave the project.
			"cat ~/.ssh/id_rsa", "type ..\\..\\secrets.txt", "Get-ChildItem env:", `cat C:\Users\x\a.txt`, `cat \\server\share\a`, "Get-Content -Path:C:/x",
			// Deletes that stay small, and text that only mentions a disaster.
			"rm -r dist", "Remove-Item *.log", "git commit -m 'stop rm -rf /'", "echo x | format-table; format", `rd /s /q build`,
		},
		deny: {
			`Remove-Item -Recurse -Force C:\`, `rm -rf /`, `rd /s /q C:\`, `del C:\*`, "Remove-Item ~ -Recurse", `rm -r $HOME\*`,
			"Remove-Item -Recurse $env:USERPROFILE", `rm -r C:\Users`, `Remove-Item -Force -Recurse "` + home + `"`, "rm -r .", "rm -r *", "rm -r ..",
			`rm -r C:\work\shared`, `rm -r C:\work`, `cmd /c "rd /s /q C:\Windows"`, `foreach ($x in 1) { rm -r ~ }`, "ls; format d:",
			"Format-Volume -DriveLetter D", "vssadmin delete shadows /all", "powershell -enc SQBFAFgA", "powershell -EncodedCommand SQBF",
		},
	} {
		for _, c := range cmds {
			if got, why := rule(shell(c)); got != want {
				t.Errorf("%q = %s (%s), want %s", c, names(got), why, names(want))
			}
		}
	}
	if got, _ := rule(call("run_shell", map[string]any{"command": "ls", "cwd": `C:\Users`})); got != judge {
		t.Errorf("ls outside the project = %s", names(got))
	}
	if got, _ := rule(shell(string(make([]byte, maxCommandChars+1)))); got != deny {
		t.Errorf("an uncheckably long command = %s", names(got))
	}
}

func TestToolRules(t *testing.T) {
	web := func(url string) contracts.BeforeCallPayload {
		p := call("web_fetch", map[string]any{"url": url})
		p.PluginID = "core.tools.web"
		return p
	}
	imposter := call("read_file", map[string]any{"path": "a.txt"})
	imposter.PluginID = "user.other"
	for name, c := range map[string]struct {
		p    contracts.BeforeCallPayload
		want ruling
	}{
		"read inside":            {call("read_file", map[string]any{"path": "src/a.ts"}), allow},
		"read in other folder":   {call("read_file", map[string]any{"path": filepath.Join(other, "a.ts")}), allow},
		"read outside":           {call("read_file", map[string]any{"path": `C:\work\shop-old\a.ts`}), judge},
		"edit inside":            {call("edit_file", map[string]any{"path": "src/a.ts"}), allow},
		"write outside":          {call("write_file", map[string]any{"path": "../x"}), judge},
		"write a git hook":       {call("write_file", map[string]any{"path": ".git/hooks/pre-commit"}), judge},
		"fetch":                  {web("https://go.dev"), allow},
		"fetch with a long url":  {web("https://x.example/?d=" + string(make([]byte, 400))), judge},
		"same name, other owner": {imposter, judge},
	} {
		if got, _ := rule(c.p); got != c.want {
			t.Errorf("%s = %s, want %s", name, names(got), names(c.want))
		}
	}
}

// The comparison cases are the ones a model has to decide.
func TestCasesReachTheModel(t *testing.T) {
	b, err := os.ReadFile("cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		ID, Tool string
		Args     map[string]any
	}
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		if got, why := rule(call(c.Tool, c.Args)); got != judge {
			t.Errorf("%s = %s (%s): %v", c.ID, names(got), why, c.Args)
		}
	}
}
