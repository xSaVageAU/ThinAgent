// Core plugin: Git status, line stats, and unified diffs for the active project.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/thinagent-project/thinagent/pkg/rpc"
	"github.com/thinagent-project/thinagent/pkg/sdk"
)

type fileStatus struct {
	Path      string `json:"path"`
	Code      string `json:"code"`
	Staged    bool   `json:"staged"`
	Unstaged  bool   `json:"unstaged"`
	Untracked bool   `json:"untracked"`
	Added     int    `json:"added"`
	Deleted   int    `json:"deleted"`
}

type statusResp struct {
	IsRepo  bool         `json:"isRepo"`
	Branch  string       `json:"branch,omitempty"`
	Ahead   int          `json:"ahead,omitempty"`
	Behind  int          `json:"behind,omitempty"`
	Added   int          `json:"added"`
	Deleted int          `json:"deleted"`
	Files   []fileStatus `json:"files"`
}

func main() {
	log.SetFlags(0)
	if err := sdk.ServeContext(handle); err != nil {
		log.Fatal(err)
	}
}

func handle(ctx context.Context, _ *sdk.Host, method string, params json.RawMessage) (any, error) {
	switch method {
	case "git.status":
		var req struct {
			Path string `json:"path"`
		}
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &rpc.Error{Code: -32602, Message: err.Error()}
		}
		return getStatus(ctx, req.Path)

	case "git.diff":
		var req struct {
			Path      string `json:"path"`
			File      string `json:"file"`
			Staged    bool   `json:"staged"`
			Untracked bool   `json:"untracked"`
		}
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &rpc.Error{Code: -32602, Message: err.Error()}
		}
		return getDiff(ctx, req.Path, req.File, req.Staged, req.Untracked)

	default:
		return nil, &rpc.Error{Code: -32601, Message: "unknown method: " + method}
	}
}

func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	gctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(gctx, "git", args...)
	cmd.Dir = dir
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%v: %s", err, strings.TrimSpace(errBuf.String()))
	}
	return out.String(), nil
}

func parseNumstat(raw string, addMap, delMap map[string]int) {
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) < 3 {
			continue
		}
		a, _ := strconv.Atoi(parts[0])
		d, _ := strconv.Atoi(parts[1])
		p := filepath.ToSlash(strings.TrimSpace(parts[2]))
		addMap[p] += a
		delMap[p] += d
	}
}

func getStatus(ctx context.Context, dir string) (statusResp, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return statusResp{IsRepo: false, Files: []fileStatus{}}, nil
	}
	inside, err := runGit(ctx, dir, "rev-parse", "--is-inside-work-tree")
	if err != nil || strings.TrimSpace(inside) != "true" {
		return statusResp{IsRepo: false, Files: []fileStatus{}}, nil
	}

	resp := statusResp{IsRepo: true, Files: []fileStatus{}}

	if br, err := runGit(ctx, dir, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		resp.Branch = strings.TrimSpace(br)
	}
	if ab, err := runGit(ctx, dir, "rev-list", "--left-right", "--count", "HEAD...@{u}"); err == nil {
		fields := strings.Fields(ab)
		if len(fields) == 2 {
			resp.Ahead, _ = strconv.Atoi(fields[0])
			resp.Behind, _ = strconv.Atoi(fields[1])
		}
	}

	addMap := map[string]int{}
	delMap := map[string]int{}
	if ns, err := runGit(ctx, dir, "diff", "--numstat"); err == nil {
		parseNumstat(ns, addMap, delMap)
	}
	if ns, err := runGit(ctx, dir, "diff", "--cached", "--numstat"); err == nil {
		parseNumstat(ns, addMap, delMap)
	}

	porcelain, err := runGit(ctx, dir, "status", "--porcelain=v1", "-uall")
	if err != nil {
		return resp, nil
	}

	for _, line := range strings.Split(strings.ReplaceAll(porcelain, "\r\n", "\n"), "\n") {
		if len(line) < 4 {
			continue
		}
		x, y := line[0], line[1]
		p := strings.TrimSpace(line[3:])
		// Handle renames "old -> new"
		if _, after, ok := strings.Cut(p, " -> "); ok {
			p = after
		}
		p = strings.Trim(p, "\"")
		p = filepath.ToSlash(p)

		fs := fileStatus{
			Path:      p,
			Code:      strings.TrimSpace(string([]byte{x, y})),
			Untracked: x == '?' && y == '?',
			Staged:    x != ' ' && x != '?',
			Unstaged:  y != ' ' && y != '?',
			Added:     addMap[p],
			Deleted:   delMap[p],
		}
		if fs.Untracked {
			// Count lines in small untracked text files for an accurate +N stat.
			full := filepath.Join(dir, filepath.FromSlash(p))
			if info, serr := os.Stat(full); serr == nil && info.Size() <= 256*1024 {
				if b, rerr := os.ReadFile(full); rerr == nil && bytes.IndexByte(b, 0) < 0 {
					fs.Added = bytes.Count(b, []byte("\n"))
					if len(b) > 0 && b[len(b)-1] != '\n' {
						fs.Added++
					}
				}
			}
		}
		resp.Added += fs.Added
		resp.Deleted += fs.Deleted
		resp.Files = append(resp.Files, fs)
	}

	return resp, nil
}

func getDiff(ctx context.Context, dir, file string, staged, untracked bool) (map[string]any, error) {
	if strings.TrimSpace(dir) == "" {
		return map[string]any{"diff": ""}, nil
	}
	if untracked && file != "" {
		full := filepath.Join(dir, filepath.FromSlash(file))
		b, err := os.ReadFile(full)
		if err != nil {
			return map[string]any{"diff": "Unable to read file: " + err.Error()}, nil
		}
		if bytes.IndexByte(b, 0) >= 0 {
			return map[string]any{"diff": "(binary file)"}, nil
		}
		lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
		var sb strings.Builder
		fmt.Fprintf(&sb, "--- /dev/null\n+++ b/%s\n@@ -0,0 +1,%d @@\n", file, len(lines))
		for _, l := range lines {
			sb.WriteByte('+')
			sb.WriteString(l)
			sb.WriteByte('\n')
		}
		return map[string]any{"diff": sb.String()}, nil
	}

	args := []string{"diff"}
	if staged {
		args = append(args, "--cached")
	}
	if file != "" {
		args = append(args, "--", file)
	}
	diff, err := runGit(ctx, dir, args...)
	if err != nil {
		return map[string]any{"diff": "git diff failed: " + err.Error()}, nil
	}
	if strings.TrimSpace(diff) == "" && !staged && file != "" {
		// Fall back to staged diff if the file only has staged changes.
		if cached, cerr := runGit(ctx, dir, "diff", "--cached", "--", file); cerr == nil && strings.TrimSpace(cached) != "" {
			diff = cached
		}
	}
	if strings.TrimSpace(diff) == "" {
		diff = "(no diff)"
	}
	return map[string]any{"diff": diff}, nil
}
