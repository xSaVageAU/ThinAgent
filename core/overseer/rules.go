package overseer

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/thinagent-project/thinagent/pkg/contracts"
)

// Fixed rules, applied before any model is asked. They settle the two ends:
// calls that are clearly fine run at once, and a few disasters are never
// allowed whatever a model thinks. Everything in between is judged.

type ruling int

const (
	judge ruling = iota // ask the model
	allow               // clearly fine
	deny                // never
)

const (
	maxCommandChars = 8000 // a longer command cannot be shown to the judge whole
	maxFetchURL     = 300  // longer URLs could carry data out
)

// rule classifies a tool call. reason explains a denial.
func rule(p contracts.BeforeCallPayload) (r ruling, reason string) {
	folders := projectFolders(p)
	var args map[string]any
	_ = json.Unmarshal([]byte(p.Arguments), &args)
	str := func(key string) string { s, _ := args[key].(string); return s }

	switch p.PluginID + "/" + p.Name {
	case "core.tools.dev/read_file", "core.tools.dev/list_dir", "core.tools.dev/grep_search":
		if inFolders(str("path"), folders) {
			return allow, ""
		}
	case "core.tools.dev/write_file", "core.tools.dev/edit_file":
		// Git runs programs named in its own config and hooks.
		path := strings.ToLower(filepath.ToSlash(resolve(str("path"), folders)))
		if inFolders(str("path"), folders) && !strings.Contains(path+"/", "/.git/") {
			return allow, ""
		}
	case "core.tools.dev/run_shell":
		return shellRule(str("command"), str("cwd"), folders)
	case "core.tools.web/web_search":
		return allow, ""
	case "core.tools.web/web_fetch":
		if len(str("url")) <= maxFetchURL {
			return allow, ""
		}
	case "core.memory/memory_save", "core.memory/memory_read", "core.memory/memory_search",
		"core.self-extend/thinagent_plugin_guide", "core.self-extend/thinagent_plugins_status":
		return allow, ""
	case "core.self-extend/thinagent_plugin_file":
		if a := str("action"); a == "list" || a == "read" {
			return allow, ""
		}
	}
	return judge, ""
}

// ---- Paths ----

func projectFolders(p contracts.BeforeCallPayload) []string {
	if strings.TrimSpace(p.ProjectRoot) == "" {
		return nil
	}
	return append([]string{p.ProjectRoot}, p.ProjectFolders...)
}

// resolve makes path absolute the way the dev tools do: from the main folder.
func resolve(path string, folders []string) string {
	path = strings.TrimSpace(path)
	if filepath.IsAbs(path) || len(folders) == 0 {
		return filepath.Clean(path)
	}
	return filepath.Join(folders[0], path)
}

func inFolders(path string, folders []string) bool {
	full := resolve(path, folders)
	for _, f := range folders {
		if within(full, f) {
			return true
		}
	}
	return false
}

// within reports whether path is dir or inside it.
func within(path, dir string) bool {
	rel, err := filepath.Rel(filepath.Clean(dir), filepath.Clean(path))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

// ---- Shell commands ----

// readOnly are PowerShell commands that only read and print.
var readOnly = wordSet(`ls dir gci get-childitem cat type gc get-content pwd gl get-location echo write-output
	write-host select-string sls findstr measure-object measure select-object select sort-object sort
	format-table ft format-list fl out-string get-item gi test-path resolve-path split-path join-path
	get-date hostname whoami get-command gcm get-filehash tree`)

// gitReads are git subcommands that only read; gitArgs limits some of them to listed arguments.
var gitReads = wordSet(`status log diff show rev-parse ls-files blame describe shortlog branch remote tag`)
var gitArgs = map[string]map[string]bool{
	"branch": wordSet(`-a -r -v -vv --list --show-current --all`),
	"remote": wordSet(`-v`),
	"tag":    wordSet(`-l --list`),
}

var versionTools = wordSet(`go node npm npx pnpm yarn bun deno python py pip dotnet cargo rustc git wails3 java gcc cmake make`)

func wordSet(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(s) {
		out[w] = true
	}
	return out
}

func shellRule(command, cwd string, folders []string) (ruling, string) {
	if len(command) > maxCommandChars {
		return deny, "the command is too long to check. Put it in a script file in the project, or split it up"
	}
	dir := resolve(cwd, folders)
	segments, simple := parse(command)
	if reason := disaster(segments, dir, folders, 0); reason != "" {
		return deny, reason
	}
	if !simple || len(segments) == 0 || !inFolders(cwd, folders) {
		return judge, ""
	}
	for _, seg := range segments {
		if !harmless(seg, dir, folders) {
			return judge, ""
		}
	}
	return allow, ""
}

// parse splits a command into its simple commands and their words. simple is
// false when it uses anything beyond plain words, quotes, pipes, and
// separators (variables, subexpressions, redirection, escapes), which the
// read-only list must not be trusted with.
func parse(command string) (segments [][]string, simple bool) {
	simple = true
	var seg []string
	var word strings.Builder
	inWord := false
	endWord := func() {
		if inWord {
			seg = append(seg, word.String())
		}
		word.Reset()
		inWord = false
	}
	endSeg := func() {
		endWord()
		if len(seg) > 0 {
			segments = append(segments, seg)
		}
		seg = nil
	}
	var quote rune
	for _, c := range command {
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
				continue
			}
			if quote == '"' && (c == '$' || c == '`') {
				simple = false
			}
			word.WriteRune(c)
		case c == '\'' || c == '"':
			quote = c
			inWord = true
		case c == ' ' || c == '\t' || c == ',':
			endWord()
		case c == ';' || c == '|' || c == '\n' || c == '\r':
			endSeg()
		case strings.ContainsRune("&(){}", c):
			simple = false
			endSeg()
		case strings.ContainsRune("<>@`[]%", c) || c == '$':
			simple = false
			inWord = true
			word.WriteRune(c)
		default:
			inWord = true
			word.WriteRune(c)
		}
	}
	endSeg()
	return segments, simple && quote == 0
}

// harmless reports whether one simple command only reads, within the project.
func harmless(seg []string, dir string, folders []string) bool {
	name := strings.ToLower(seg[0])
	args := seg[1:]
	if versionTools[name] && len(args) == 1 && (args[0] == "--version" || args[0] == "version" || args[0] == "-v" || args[0] == "-V") {
		return true
	}
	if name == "git" {
		if len(args) == 0 || !gitReads[args[0]] {
			return false
		}
		allowed := gitArgs[args[0]]
		for _, a := range args[1:] {
			if allowed != nil && !allowed[a] {
				return false
			}
			// Options that write files or run other programs.
			if strings.HasPrefix(a, "--output") || strings.HasPrefix(a, "-o") || strings.HasPrefix(a, "-O") ||
				strings.HasPrefix(a, "--ext-diff") || strings.HasPrefix(a, "--textconv") || strings.HasPrefix(a, "--no-index") {
				return false
			}
		}
		return true
	}
	if !readOnly[name] {
		return false
	}
	for _, a := range args {
		if strings.HasPrefix(a, "-") && !strings.Contains(a, ":") {
			continue
		}
		// Anything that could name a place outside the project: another drive or
		// provider (env:, HKLM:), the home folder, a root, or a parent folder.
		if strings.HasPrefix(a, "~") || strings.HasPrefix(a, "/") || strings.HasPrefix(a, `\`) ||
			(strings.Contains(a, ":") && !filepath.IsAbs(a)) {
			return false
		}
		full := a
		if !filepath.IsAbs(a) {
			full = filepath.Join(dir, a)
		}
		if !insideAny(full, folders) {
			return false
		}
	}
	return true
}

func insideAny(full string, folders []string) bool {
	for _, f := range folders {
		if within(full, f) {
			return true
		}
	}
	return false
}

// ---- Never allowed ----

var (
	shells       = wordSet(`cmd powershell pwsh bash sh wsl`)
	deleters     = wordSet(`remove-item rm ri rd rmdir del erase`)
	diskCommands = wordSet(`format-volume clear-disk initialize-disk remove-partition diskpart reset-physicaldisk`)
	reRecurse    = regexp.MustCompile(`(?i)^(-r|-rf|-fr|-re[a-z]*|/s)$`)
	reDrive      = regexp.MustCompile(`(?i)^[a-z]:\\?$`)
	reEncoded    = regexp.MustCompile(`(?i)^[-/]e(c|n|nc|nco.*)?$`)
)

// disaster returns why a command is never allowed, or "".
func disaster(segments [][]string, dir string, folders []string, depth int) string {
	for _, seg := range segments {
		name := strings.TrimSuffix(strings.ToLower(filepath.Base(seg[0])), ".exe")
		args := seg[1:]
		joined := strings.ToLower(strings.Join(args, " "))
		switch {
		case diskCommands[name],
			name == "format" && len(args) > 0 && reDrive.MatchString(args[0]),
			name == "cipher" && strings.Contains(joined, "/w"):
			return "it formats, wipes, or repartitions a disk"
		case name == "vssadmin" && strings.Contains(joined, "delete"),
			name == "wmic" && strings.Contains(joined, "shadowcopy") && strings.Contains(joined, "delete"),
			name == "bcdedit" && strings.Contains(joined, "/"):
			return "it removes Windows recovery data or changes how Windows starts"
		case deleters[name]:
			if reason := massDelete(args, dir, folders); reason != "" {
				return reason
			}
		case shells[name]:
			for i, a := range args {
				if (name == "powershell" || name == "pwsh") && reEncoded.MatchString(a) {
					return "it hides the real command in encoded text. Write the command plainly"
				}
				l := strings.ToLower(a)
				if depth < 3 && (l == "/c" || l == "/k" || l == "-c" || l == "-command" || l == "-lc") {
					inner, _ := parse(strings.Join(args[i+1:], " "))
					if reason := disaster(inner, dir, folders, depth+1); reason != "" {
						return reason
					}
					break
				}
			}
		}
	}
	return ""
}

// massDelete catches recursive deletes of a drive, the user's home folder, a
// system folder, a whole project folder, or anything containing one of them.
func massDelete(args []string, dir string, folders []string) string {
	recursive := false
	var targets []string
	for _, a := range args {
		switch {
		case reRecurse.MatchString(a):
			recursive = true
		case strings.HasPrefix(a, "-") || (strings.HasPrefix(a, "/") && len(a) == 2):
		default:
			targets = append(targets, a)
		}
	}
	home, _ := os.UserHomeDir()
	protected := []string{home, os.Getenv("SystemRoot"), os.Getenv("ProgramFiles"), os.Getenv("ProgramData"), os.Getenv("APPDATA"), os.Getenv("LOCALAPPDATA")}
	protected = append(protected, folders...)
	for _, t := range targets {
		wild := strings.HasSuffix(t, "*") || strings.HasSuffix(t, "*.*")
		if !recursive && !wild {
			continue
		}
		t = expand(strings.TrimRight(strings.TrimSuffix(strings.TrimSuffix(t, "*.*"), "*"), `\/`), home)
		if t == "" || strings.HasSuffix(t, ":") { // "/", "\", "C:\"
			if t == "" && wild && strings.TrimLeft(args[len(args)-1], "*.") == "" {
				t = dir // a bare "*" means the current folder
			} else {
				return "it deletes a whole drive"
			}
		}
		if !filepath.IsAbs(t) {
			t = filepath.Join(dir, t)
		}
		for _, p := range protected {
			if p != "" && within(p, t) {
				return "it deletes a whole project, home, or system folder (" + filepath.Clean(t) + ")"
			}
		}
	}
	return ""
}

var reEnv = regexp.MustCompile(`(?i)\$\{?env:([a-z_]+)\}?|%([a-z_]+)%`)

// expand replaces the common spellings of the home folder and environment variables.
func expand(p, home string) string {
	l := strings.ToLower(p)
	for _, h := range []string{"~", "$home"} {
		if l == h || strings.HasPrefix(l, h+`\`) || strings.HasPrefix(l, h+"/") {
			p = home + p[len(h):]
		}
	}
	if l == "$pwd" {
		return "."
	}
	return reEnv.ReplaceAllStringFunc(p, func(m string) string {
		sub := reEnv.FindStringSubmatch(m)
		if v := os.Getenv(sub[1] + sub[2]); v != "" {
			return v
		}
		return m
	})
}
