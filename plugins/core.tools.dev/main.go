// Core plugin: Pi-style minimal dev tools (read_file, write_file, edit_file, list_dir, run_shell).
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/thinagent-project/thinagent/pkg/rpc"
	"github.com/thinagent-project/thinagent/pkg/sdk"
)

const maxOutputBytes = 32 * 1024

func main() {
	log.SetFlags(0)
	if err := sdk.ServeContext(handle); err != nil {
		log.Fatal(err)
	}
}

func handle(ctx context.Context, host *sdk.Host, method string, params json.RawMessage) (any, error) {
	switch method {
	case "tools.list":
		return map[string]any{"tools": toolDefs()}, nil
	case "tools.call":
		var req struct {
			Name        string          `json:"name"`
			Arguments   json.RawMessage `json:"arguments"`
			ProjectRoot string          `json:"projectRoot"`
			Folders     []string        `json:"projectFolders"`
		}
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &rpc.Error{Code: -32602, Message: "invalid params: " + err.Error()}
		}
		out, isErr := execute(ctx, host, req.Name, req.Arguments, req.ProjectRoot, req.Folders)
		return map[string]any{"output": out, "isError": isErr}, nil
	default:
		return nil, &rpc.Error{Code: -32601, Message: "unknown method: " + method}
	}
}

func toolDefs() []map[string]any {
	fn := func(name, desc string, props map[string]any, req []string) map[string]any {
		return map[string]any{
			"type": "function",
			"function": map[string]any{
				"name":        name,
				"description": desc,
				"parameters": map[string]any{
					"type":       "object",
					"properties": props,
					"required":   req,
				},
			},
		}
	}
	shellDesc := "Run a shell command, starting in the project's main folder, and return stdout/stderr + exit code."
	if runtime.GOOS == "windows" {
		shellDesc += " Shell is Windows PowerShell 5.1 (not bash): do not use '&&' or '||' (use ';' and check $LASTEXITCODE or $?), and use PowerShell cmdlets instead of POSIX flags."
	} else {
		shellDesc += " Shell is POSIX sh (" + runtime.GOOS + ")."
	}
	return []map[string]any{
		fn("read_file", "Read a text file with line numbers. Relative paths resolve against the project's main folder; use absolute paths for its other folders.",
			map[string]any{
				"path":       map[string]any{"type": "string", "description": "File path"},
				"start_line": map[string]any{"type": "integer", "description": "1-based start line (optional)"},
				"end_line":   map[string]any{"type": "integer", "description": "1-based end line inclusive (optional)"},
			}, []string{"path"}),
		fn("write_file", "Create or overwrite a file with the given content (creates parent directories).",
			map[string]any{
				"path":    map[string]any{"type": "string", "description": "File path"},
				"content": map[string]any{"type": "string", "description": "Full file content"},
			}, []string{"path", "content"}),
		fn("edit_file", "Replace an exact unique string in a file.",
			map[string]any{
				"path":     map[string]any{"type": "string", "description": "File path"},
				"old_text": map[string]any{"type": "string", "description": "Exact existing text to replace"},
				"new_text": map[string]any{"type": "string", "description": "Replacement text"},
			}, []string{"path", "old_text", "new_text"}),
		fn("list_dir", "List files and subdirectories in a directory (skips .git and node_modules).",
			map[string]any{
				"path":      map[string]any{"type": "string", "description": "Directory path (default: the project's main folder)"},
				"max_depth": map[string]any{"type": "integer", "description": "Maximum depth (default: 2, max: 4)"},
			}, []string{}),
		fn("grep_search", "Search for a text or regex pattern across files in one project folder (skips .git, node_modules, and binary files).",
			map[string]any{
				"pattern": map[string]any{"type": "string", "description": "Search pattern (regex or plain text)"},
				"path":    map[string]any{"type": "string", "description": "Optional subdirectory or file to search (default: the project's main folder)"},
				"regex":   map[string]any{"type": "boolean", "description": "Treat pattern as regex (default: false = case-insensitive substring)"},
			}, []string{"pattern"}),
		fn("run_shell", shellDesc,
			map[string]any{
				"command": map[string]any{"type": "string", "description": "Command to execute"},
				"cwd":     map[string]any{"type": "string", "description": "Optional working directory (default: the project's main folder)"},
			}, []string{"command"}),
	}
}

func getBoolSetting(host *sdk.Host, key string, def bool) bool {
	var v any
	if host.Call("settings.get", map[string]string{"key": key}, &v) == nil {
		if b, ok := v.(bool); ok {
			return b
		}
	}
	return def
}

func getFloatSetting(host *sdk.Host, key string, def float64) float64 {
	var v any
	if host.Call("settings.get", map[string]string{"key": key}, &v) == nil {
		if f, ok := v.(float64); ok {
			return f
		}
	}
	return def
}

const errNoProject = "dev tools need a project folder, and this chat has none. Ask the user to continue in a chat inside a project (Projects tab)."

// resolvePath makes p absolute (relative paths start at the main folder) and
// checks that it is in one of the project's folders, main first, unless the
// user allowed paths outside them. folders is never empty.
func resolvePath(host *sdk.Host, p string, folders []string) (string, error) {
	p = strings.TrimSpace(p)
	full := filepath.Clean(folders[0])
	if filepath.IsAbs(p) {
		full = filepath.Clean(p)
	} else if p != "" {
		full = filepath.Join(folders[0], p)
	}
	for _, f := range folders {
		rel, err := filepath.Rel(filepath.Clean(f), full)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			return full, nil
		}
	}
	if getBoolSetting(host, "allowOutsideProject", false) {
		return full, nil
	}
	return "", fmt.Errorf("path %q is outside the project's folders (%s)", p, strings.Join(folders, ", "))
}

func truncate(s string) string {
	if len(s) <= maxOutputBytes {
		return s
	}
	return s[:maxOutputBytes] + fmt.Sprintf("\n... [truncated %d bytes]", len(s)-maxOutputBytes)
}

func execute(ctx context.Context, host *sdk.Host, name string, rawArgs json.RawMessage, projectRoot string, otherFolders []string) (string, bool) {
	// Arguments may arrive as a JSON-encoded string or a JSON object.
	var argStr string
	if json.Unmarshal(rawArgs, &argStr) == nil && strings.TrimSpace(argStr) != "" {
		rawArgs = json.RawMessage(argStr)
	}
	if len(bytes.TrimSpace(rawArgs)) == 0 {
		rawArgs = json.RawMessage("{}")
	}

	// A project says where the agent works. Without one there is no sensible
	// place to start or limit to keep to, so every tool refuses.
	if strings.TrimSpace(projectRoot) == "" {
		return errNoProject, true
	}
	folders := append([]string{projectRoot}, otherFolders...)

	switch name {
	case "read_file":
		var a struct {
			Path      string `json:"path"`
			StartLine int    `json:"start_line"`
			EndLine   int    `json:"end_line"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return "invalid arguments: " + err.Error(), true
		}
		full, err := resolvePath(host, a.Path, folders)
		if err != nil {
			return err.Error(), true
		}
		b, err := os.ReadFile(full)
		if err != nil {
			return err.Error(), true
		}
		lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
		start := a.StartLine
		if start < 1 {
			start = 1
		}
		end := a.EndLine
		if end <= 0 || end > len(lines) {
			end = len(lines)
		}
		if start > len(lines) {
			return fmt.Sprintf("start_line %d exceeds file length (%d lines)", start, len(lines)), true
		}
		var sb strings.Builder
		for i := start; i <= end; i++ {
			fmt.Fprintf(&sb, "%d: %s\n", i, lines[i-1])
		}
		return truncate(sb.String()), false

	case "write_file":
		var a struct {
			Path    string `json:"path"`
			Content string `json:"content"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return "invalid arguments: " + err.Error(), true
		}
		full, err := resolvePath(host, a.Path, folders)
		if err != nil {
			return err.Error(), true
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err.Error(), true
		}
		if err := os.WriteFile(full, []byte(a.Content), 0o644); err != nil {
			return err.Error(), true
		}
		return fmt.Sprintf("Wrote %d bytes to %s", len(a.Content), full), false

	case "edit_file":
		var a struct {
			Path    string `json:"path"`
			OldText string `json:"old_text"`
			NewText string `json:"new_text"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return "invalid arguments: " + err.Error(), true
		}
		if a.OldText == "" {
			return "old_text must not be empty", true
		}
		full, err := resolvePath(host, a.Path, folders)
		if err != nil {
			return err.Error(), true
		}
		b, err := os.ReadFile(full)
		if err != nil {
			return err.Error(), true
		}
		src := string(b)
		n := strings.Count(src, a.OldText)
		if n == 0 {
			return "old_text not found in " + full, true
		}
		if n > 1 {
			return fmt.Sprintf("old_text matched %d times in %s; provide more surrounding context", n, full), true
		}
		updated := strings.Replace(src, a.OldText, a.NewText, 1)
		if err := os.WriteFile(full, []byte(updated), 0o644); err != nil {
			return err.Error(), true
		}
		return "Edited " + full, false

	case "list_dir":
		var a struct {
			Path     string `json:"path"`
			MaxDepth int    `json:"max_depth"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return "invalid arguments: " + err.Error(), true
		}
		full, err := resolvePath(host, a.Path, folders)
		if err != nil {
			return err.Error(), true
		}
		maxDepth := a.MaxDepth
		if maxDepth <= 0 {
			maxDepth = 2
		}
		if maxDepth > 4 {
			maxDepth = 4
		}
		var sb strings.Builder
		count := 0
		_ = filepath.WalkDir(full, func(p string, d fs.DirEntry, werr error) error {
			if werr != nil {
				return nil
			}
			if p == full {
				return nil
			}
			name := d.Name()
			if d.IsDir() && (name == ".git" || name == "node_modules" || name == ".wails" || name == ".task") {
				return filepath.SkipDir
			}
			rel, _ := filepath.Rel(full, p)
			depth := strings.Count(rel, string(os.PathSeparator)) + 1
			if depth > maxDepth {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			suffix := ""
			if d.IsDir() {
				suffix = "/"
			}
			fmt.Fprintf(&sb, "%s%s\n", filepath.ToSlash(rel), suffix)
			count++
			if count >= 200 {
				sb.WriteString("... [truncated at 200 entries]\n")
				return fs.SkipAll
			}
			return nil
		})
		if sb.Len() == 0 {
			return "(empty directory)", false
		}
		return sb.String(), false

	case "grep_search":
		var a struct {
			Pattern string `json:"pattern"`
			Path    string `json:"path"`
			Regex   bool   `json:"regex"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return "invalid arguments: " + err.Error(), true
		}
		if strings.TrimSpace(a.Pattern) == "" {
			return "pattern must not be empty", true
		}
		full, err := resolvePath(host, a.Path, folders)
		if err != nil {
			return err.Error(), true
		}
		var re *regexp.Regexp
		if a.Regex {
			re, err = regexp.Compile(a.Pattern)
			if err != nil {
				return "invalid regex: " + err.Error(), true
			}
		}
		needle := strings.ToLower(a.Pattern)
		var sb strings.Builder
		matches := 0
		const maxMatches = 100
		_ = filepath.WalkDir(full, func(p string, d fs.DirEntry, werr error) error {
			if werr != nil {
				return nil
			}
			if d.IsDir() {
				name := d.Name()
				if name == ".git" || name == "node_modules" || name == ".wails" || name == ".task" || name == "bin" || name == "dist" {
					return filepath.SkipDir
				}
				return nil
			}
			info, ierr := d.Info()
			if ierr != nil || info.Size() > 512*1024 {
				return nil
			}
			b, rerr := os.ReadFile(p)
			if rerr != nil || bytes.IndexByte(b, 0) >= 0 {
				return nil // skip binary files
			}
			rel, _ := filepath.Rel(full, p)
			if rel == "." {
				rel = filepath.Base(p)
			}
			lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
			for i, line := range lines {
				hit := false
				if re != nil {
					hit = re.MatchString(line)
				} else {
					hit = strings.Contains(strings.ToLower(line), needle)
				}
				if hit {
					trimmed := strings.TrimSpace(line)
					if len(trimmed) > 200 {
						trimmed = trimmed[:200] + "…"
					}
					fmt.Fprintf(&sb, "%s:%d: %s\n", filepath.ToSlash(rel), i+1, trimmed)
					matches++
					if matches >= maxMatches {
						sb.WriteString("... [truncated at 100 matches]\n")
						return fs.SkipAll
					}
				}
			}
			return nil
		})
		if matches == 0 {
			return "No matches found.", false
		}
		return truncate(sb.String()), false

	case "run_shell":
		var a struct {
			Command string `json:"command"`
			Cwd     string `json:"cwd"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return "invalid arguments: " + err.Error(), true
		}
		if strings.TrimSpace(a.Command) == "" {
			return "command is empty", true
		}
		dir := projectRoot
		if strings.TrimSpace(a.Cwd) != "" {
			var err error
			dir, err = resolvePath(host, a.Cwd, folders)
			if err != nil {
				return err.Error(), true
			}
		}
		timeoutSec := getFloatSetting(host, "shellTimeoutSec", 30)
		if timeoutSec < 5 {
			timeoutSec = 5
		}
		runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
		defer cancel()

		var cmd *exec.Cmd
		if runtime.GOOS == "windows" {
			cmd = exec.CommandContext(runCtx, "powershell", "-NoProfile", "-NonInteractive", "-Command", a.Command)
		} else {
			cmd = exec.CommandContext(runCtx, "sh", "-c", a.Command)
		}
		if dir != "" {
			cmd.Dir = dir
		}
		var buf bytes.Buffer
		cmd.Stdout = &buf
		cmd.Stderr = &buf
		if err := cmd.Start(); err != nil {
			if runCtx.Err() == context.DeadlineExceeded {
				return truncate(fmt.Sprintf("[timed out after %.0fs]", timeoutSec)), true
			}
			return err.Error(), true
		}
		pid := cmd.Process.Pid
		if err := host.TrackProcess(pid, sdk.ProcessInfo{Label: "run_shell", Exe: cmd.Path, Dir: dir}); err != nil {
			log.Printf("track run_shell: %v", err)
		}
		err := cmd.Wait()
		if err := host.UntrackProcess(pid); err != nil {
			log.Printf("untrack run_shell: %v", err)
		}
		out := strings.TrimRight(buf.String(), "\r\n")
		if err != nil {
			if runCtx.Err() == context.DeadlineExceeded {
				return truncate(out + fmt.Sprintf("\n[timed out after %.0fs]", timeoutSec)), true
			}
			if out == "" {
				return err.Error(), true
			}
			return truncate(out + "\n[exit error: " + err.Error() + "]"), true
		}
		if out == "" {
			return "(no output, exit 0)", false
		}
		return truncate(out), false

	default:
		return "unknown tool: " + name, true
	}
}
