// Core plugin: Scoped Markdown memory system + project AGENTS.md/CLAUDE.md loader.
// Stores human-readable .md files under <dataDir>/global/ and <dataDir>/projects/<projectId>/.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/thinagent-project/thinagent/pkg/rpc"
	"github.com/thinagent-project/thinagent/pkg/sdk"
)

const maxInstructionsBytes = 16 * 1024

var slugRe = regexp.MustCompile(`[^a-z0-9-]+`)

type memoryEntry struct {
	ID      string `json:"id"`
	Scope   string `json:"scope"` // "global" | "project"
	Title   string `json:"title"`
	Summary string `json:"summary"`
	Content string `json:"content,omitempty"`
	Updated string `json:"updated"`
}

func main() {
	log.SetFlags(0)
	if err := sdk.ServeContext(handle); err != nil {
		log.Fatal(err)
	}
}

func handle(ctx context.Context, host *sdk.Host, method string, params json.RawMessage) (any, error) {
	switch method {
	case "hook.run":
		var req struct {
			Hook    string         `json:"hook"`
			Payload map[string]any `json:"payload"`
		}
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, err
		}
		if req.Hook == "agent.beforeTurn" {
			return handleBeforeTurn(host, req.Payload), nil
		}
		return map[string]any{}, nil

	case "tools.list":
		return map[string]any{"tools": toolDefs()}, nil

	case "tools.call":
		var req struct {
			Name        string          `json:"name"`
			Arguments   json.RawMessage `json:"arguments"`
			ProjectID   string          `json:"projectId"`
			ProjectRoot string          `json:"projectRoot"`
		}
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &rpc.Error{Code: -32602, Message: err.Error()}
		}
		out, isErr := executeTool(host, req.Name, req.Arguments, req.ProjectID)
		return map[string]any{"output": out, "isError": isErr}, nil

	// UI RPC methods
	case "memory.list":
		var req struct {
			ProjectID   string `json:"projectId"`
			ProjectRoot string `json:"projectRoot"`
		}
		_ = json.Unmarshal(params, &req)
		instrName, _ := findInstructions(req.ProjectRoot)
		glob := listMemories(host, "global", "")
		var proj []memoryEntry
		if req.ProjectID != "" {
			proj = listMemories(host, "project", req.ProjectID)
		} else {
			proj = []memoryEntry{}
		}
		return map[string]any{
			"instructionsFile": instrName,
			"global":           glob,
			"project":          proj,
		}, nil

	case "memory.get":
		var req struct {
			Scope     string `json:"scope"`
			ProjectID string `json:"projectId"`
			ID        string `json:"id"`
		}
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, err
		}
		m, err := readMemory(host, req.Scope, req.ProjectID, req.ID)
		if err != nil {
			return nil, err
		}
		return m, nil

	case "memory.save":
		var req struct {
			Scope     string `json:"scope"`
			ProjectID string `json:"projectId"`
			ID        string `json:"id"`
			Title     string `json:"title"`
			Summary   string `json:"summary"`
			Content   string `json:"content"`
		}
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, err
		}
		m, err := saveMemory(host, req.Scope, req.ProjectID, req.ID, req.Title, req.Summary, req.Content)
		if err != nil {
			return nil, err
		}
		return m, nil

	case "memory.delete":
		var req struct {
			Scope     string `json:"scope"`
			ProjectID string `json:"projectId"`
			ID        string `json:"id"`
		}
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, deleteMemory(host, req.Scope, req.ProjectID, req.ID)

	default:
		return nil, &rpc.Error{Code: -32601, Message: "unknown method: " + method}
	}
}

// ----- Hook: agent.beforeTurn ----------------------------------------------

func getBoolSetting(host *sdk.Host, key string, def bool) bool {
	var v any
	if host.Call("settings.get", map[string]string{"key": key}, &v) == nil {
		if b, ok := v.(bool); ok {
			return b
		}
	}
	return def
}

func findInstructions(projectRoot string) (name string, content string) {
	if strings.TrimSpace(projectRoot) == "" {
		return "", ""
	}
	for _, candidate := range []string{"AGENTS.md", "CLAUDE.md"} {
		p := filepath.Join(projectRoot, candidate)
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if len(b) > maxInstructionsBytes {
			b = append(b[:maxInstructionsBytes], []byte("\n... [truncated]")...)
		}
		return candidate, strings.TrimSpace(string(b))
	}
	return "", ""
}

func shortHash(s string) string {
	if s == "" {
		return ""
	}
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:8])
}

func currentMemoryMap(glob, proj []memoryEntry) map[string]string {
	out := make(map[string]string, len(glob)+len(proj))
	for _, m := range glob {
		out["global/"+m.ID] = m.Title + " | " + m.Summary
	}
	for _, m := range proj {
		out["project/"+m.ID] = m.Title + " | " + m.Summary
	}
	return out
}

func saveSessionMemoryState(host *sdk.Host, sessionID, instrHash string, entries map[string]string) {
	if sessionID == "" {
		return
	}
	_ = host.Call("session.setMeta", map[string]any{
		"id":  sessionID,
		"key": "memoryState",
		"value": map[string]any{
			"instructionsHash": instrHash,
			"entries":          entries,
		},
	}, nil)
}

func handleBeforeTurn(host *sdk.Host, payload map[string]any) map[string]any {
	sessionID, _ := payload["sessionId"].(string)
	sysPrompt, _ := payload["systemPrompt"].(string)
	isFirstTurn, okFirst := payload["isFirstTurn"].(bool)
	if !okFirst {
		isFirstTurn = true
	}
	var projectID, projectRoot string
	if proj, ok := payload["project"].(map[string]any); ok && proj != nil {
		projectID, _ = proj["id"].(string)
		projectRoot, _ = proj["rootPath"].(string)
	}

	var instrName, instrContent string
	if getBoolSetting(host, "loadProjectInstructions", true) && projectRoot != "" {
		instrName, instrContent = findInstructions(projectRoot)
	}
	instrHash := shortHash(instrContent)

	glob := listMemories(host, "global", "")
	var proj []memoryEntry
	if projectID != "" {
		proj = listMemories(host, "project", projectID)
	}
	curEntries := currentMemoryMap(glob, proj)

	// Turn 1: inject full project instructions + initial 1-line memory index into systemPrompt
	// and snapshot our state on the session so Turn 2+ never mutates msgs[0].
	if isFirstTurn {
		var extra strings.Builder
		if instrContent != "" {
			fmt.Fprintf(&extra, "\n\n## Project Instructions (%s)\n%s", instrName, instrContent)
		}
		if len(glob) > 0 || len(proj) > 0 || getBoolSetting(host, "autoSaveGuidance", true) {
			extra.WriteString("\n\n## Persistent Memory\n")
			if getBoolSetting(host, "autoSaveGuidance", true) {
				extra.WriteString("You have persistent memory tools (`memory_save`, `memory_read`, `memory_delete`, `memory_search`). ")
				extra.WriteString("Save durable user preferences (scope: global) and project-specific gotchas/decisions (scope: project). ")
				extra.WriteString("Only the 1-line index is shown below; call `memory_read` to inspect full notes when relevant.\n")
			}
			if len(glob) > 0 {
				extra.WriteString("\n### Global memories\n")
				for _, m := range glob {
					fmt.Fprintf(&extra, "- `[global/%s]` **%s**: %s\n", m.ID, m.Title, m.Summary)
				}
			}
			if len(proj) > 0 {
				extra.WriteString("\n### Project memories\n")
				for _, m := range proj {
					fmt.Fprintf(&extra, "- `[project/%s]` **%s**: %s\n", m.ID, m.Title, m.Summary)
				}
			}
		}
		saveSessionMemoryState(host, sessionID, instrHash, curEntries)
		if extra.Len() == 0 {
			return map[string]any{}
		}
		return map[string]any{
			"payload": map[string]any{
				"systemPrompt": sysPrompt + extra.String(),
			},
		}
	}

	// Turn 2+: diff against the session's last-seen memoryState and emit ONLY an append-only
	// tailNote if something changed, keeping the cached system prefix 100% intact.
	prevInstrHash := ""
	prevEntries := map[string]string{}
	if sm, ok := payload["sessionMeta"].(map[string]any); ok {
		if ms, ok := sm["memoryState"].(map[string]any); ok {
			prevInstrHash, _ = ms["instructionsHash"].(string)
			if pe, ok := ms["entries"].(map[string]any); ok {
				for k, v := range pe {
					if s, ok := v.(string); ok {
						prevEntries[k] = s
					}
				}
			}
		}
	}

	var changes []string
	if instrHash != prevInstrHash {
		if instrContent != "" {
			changes = append(changes, fmt.Sprintf("Project instructions (%s) updated:\n%s", instrName, instrContent))
		} else if prevInstrHash != "" {
			changes = append(changes, "Project instructions file was removed.")
		}
	}

	curKeys := make([]string, 0, len(curEntries))
	for k := range curEntries {
		curKeys = append(curKeys, k)
	}
	sort.Strings(curKeys)
	for _, k := range curKeys {
		v := curEntries[k]
		if prev, existed := prevEntries[k]; !existed {
			changes = append(changes, fmt.Sprintf("Added memory `[%s]`: %s", k, v))
		} else if prev != v {
			changes = append(changes, fmt.Sprintf("Updated memory `[%s]`: %s", k, v))
		}
	}

	prevKeys := make([]string, 0, len(prevEntries))
	for k := range prevEntries {
		prevKeys = append(prevKeys, k)
	}
	sort.Strings(prevKeys)
	for _, k := range prevKeys {
		if _, exists := curEntries[k]; !exists {
			changes = append(changes, fmt.Sprintf("Deleted memory `[%s]`", k))
		}
	}

	if len(changes) == 0 {
		return map[string]any{}
	}

	saveSessionMemoryState(host, sessionID, instrHash, curEntries)
	var delta strings.Builder
	delta.WriteString("<context-update>\n")
	for _, c := range changes {
		delta.WriteString("- ")
		delta.WriteString(c)
		delta.WriteByte('\n')
	}
	delta.WriteString("</context-update>")

	return map[string]any{
		"payload": map[string]any{
			"tailNote": delta.String(),
		},
	}
}

// ----- Tools ---------------------------------------------------------------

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
	return []map[string]any{
		fn("memory_save", "Save or update a persistent Markdown memory (global for user preferences/environment, project for repo-specific facts/decisions).",
			map[string]any{
				"scope":   map[string]any{"type": "string", "enum": []string{"global", "project"}, "description": "global or project"},
				"id":      map[string]any{"type": "string", "description": "Optional slug ID (auto-generated from title if omitted; reuse an existing ID to update)"},
				"title":   map[string]any{"type": "string", "description": "Short title"},
				"summary": map[string]any{"type": "string", "description": "Concise 1-line summary shown in the memory index"},
				"content": map[string]any{"type": "string", "description": "Full Markdown details"},
			}, []string{"scope", "title", "summary", "content"}),
		fn("memory_read", "Read the full contents of a saved memory by scope and id.",
			map[string]any{
				"scope": map[string]any{"type": "string", "enum": []string{"global", "project"}},
				"id":    map[string]any{"type": "string", "description": "Memory slug ID from the index"},
			}, []string{"scope", "id"}),
		fn("memory_delete", "Delete an outdated or incorrect memory by scope and id.",
			map[string]any{
				"scope": map[string]any{"type": "string", "enum": []string{"global", "project"}},
				"id":    map[string]any{"type": "string", "description": "Memory slug ID"},
			}, []string{"scope", "id"}),
		fn("memory_search", "Search across saved global and project memories by keyword.",
			map[string]any{
				"query": map[string]any{"type": "string", "description": "Case-insensitive search keyword"},
			}, []string{"query"}),
	}
}

func executeTool(host *sdk.Host, name string, rawArgs json.RawMessage, projectID string) (string, bool) {
	var argStr string
	if json.Unmarshal(rawArgs, &argStr) == nil && strings.TrimSpace(argStr) != "" {
		rawArgs = json.RawMessage(argStr)
	}
	if len(bytes.TrimSpace(rawArgs)) == 0 {
		rawArgs = json.RawMessage("{}")
	}

	switch name {
	case "memory_save":
		var a struct {
			Scope   string `json:"scope"`
			ID      string `json:"id"`
			Title   string `json:"title"`
			Summary string `json:"summary"`
			Content string `json:"content"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return "invalid arguments: " + err.Error(), true
		}
		m, err := saveMemory(host, a.Scope, projectID, a.ID, a.Title, a.Summary, a.Content)
		if err != nil {
			return err.Error(), true
		}
		return fmt.Sprintf("Saved %s memory %q (%s)", m.Scope, m.ID, m.Title), false

	case "memory_read":
		var a struct {
			Scope string `json:"scope"`
			ID    string `json:"id"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return "invalid arguments: " + err.Error(), true
		}
		m, err := readMemory(host, a.Scope, projectID, a.ID)
		if err != nil {
			return err.Error(), true
		}
		return fmt.Sprintf("# %s (%s/%s)\nSummary: %s\nUpdated: %s\n\n%s", m.Title, m.Scope, m.ID, m.Summary, m.Updated, m.Content), false

	case "memory_delete":
		var a struct {
			Scope string `json:"scope"`
			ID    string `json:"id"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return "invalid arguments: " + err.Error(), true
		}
		if err := deleteMemory(host, a.Scope, projectID, a.ID); err != nil {
			return err.Error(), true
		}
		return fmt.Sprintf("Deleted %s memory %q", a.Scope, a.ID), false

	case "memory_search":
		var a struct {
			Query string `json:"query"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return "invalid arguments: " + err.Error(), true
		}
		q := strings.ToLower(strings.TrimSpace(a.Query))
		if q == "" {
			return "query must not be empty", true
		}
		var all []memoryEntry
		all = append(all, listMemoriesFull(host, "global", "")...)
		if projectID != "" {
			all = append(all, listMemoriesFull(host, "project", projectID)...)
		}
		var sb strings.Builder
		hits := 0
		for _, m := range all {
			hay := strings.ToLower(m.ID + "\n" + m.Title + "\n" + m.Summary + "\n" + m.Content)
			if strings.Contains(hay, q) {
				fmt.Fprintf(&sb, "- [%s/%s] %s: %s\n", m.Scope, m.ID, m.Title, m.Summary)
				hits++
			}
		}
		if hits == 0 {
			return "No matching memories found.", false
		}
		return sb.String(), false

	default:
		return "unknown tool: " + name, true
	}
}

// ----- Markdown Store ------------------------------------------------------

func scopeDir(host *sdk.Host, scope, projectID string) (string, error) {
	root := host.DataDir()
	if root == "" {
		return "", errors.New("plugin dataDir not initialized")
	}
	switch scope {
	case "global":
		return filepath.Join(root, "global"), nil
	case "project":
		if strings.TrimSpace(projectID) == "" {
			return "", errors.New("project memory requires an active project")
		}
		return filepath.Join(root, "projects", filepath.Base(projectID)), nil
	default:
		return "", fmt.Errorf("invalid scope %q (must be global or project)", scope)
	}
}

func slugify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = slugRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if len(s) > 48 {
		s = strings.Trim(s[:48], "-")
	}
	if s == "" {
		s = fmt.Sprintf("mem-%d", time.Now().Unix())
	}
	return s
}

func parseMemoryFile(scope, id string, raw []byte) memoryEntry {
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	m := memoryEntry{ID: id, Scope: scope, Title: id}
	if strings.HasPrefix(text, "---\n") {
		if end := strings.Index(text[4:], "\n---\n"); end >= 0 {
			front := text[4 : 4+end]
			m.Content = strings.TrimSpace(text[4+end+5:])
			for _, line := range strings.Split(front, "\n") {
				k, v, ok := strings.Cut(line, ":")
				if !ok {
					continue
				}
				v = strings.TrimSpace(v)
				switch strings.TrimSpace(k) {
				case "title":
					m.Title = v
				case "summary":
					m.Summary = v
				case "updated":
					m.Updated = v
				}
			}
			return m
		}
	}
	m.Content = strings.TrimSpace(text)
	return m
}

func formatMemoryFile(m memoryEntry) []byte {
	var sb strings.Builder
	sb.WriteString("---\n")
	fmt.Fprintf(&sb, "title: %s\n", strings.ReplaceAll(m.Title, "\n", " "))
	fmt.Fprintf(&sb, "summary: %s\n", strings.ReplaceAll(m.Summary, "\n", " "))
	fmt.Fprintf(&sb, "updated: %s\n", m.Updated)
	sb.WriteString("---\n\n")
	sb.WriteString(strings.TrimSpace(m.Content))
	sb.WriteByte('\n')
	return []byte(sb.String())
}

func listMemories(host *sdk.Host, scope, projectID string) []memoryEntry {
	full := listMemoriesFull(host, scope, projectID)
	for i := range full {
		full[i].Content = ""
	}
	return full
}

func listMemoriesFull(host *sdk.Host, scope, projectID string) []memoryEntry {
	dir, err := scopeDir(host, scope, projectID)
	if err != nil {
		return []memoryEntry{}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []memoryEntry{}
	}
	out := make([]memoryEntry, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".md")
		b, rerr := os.ReadFile(filepath.Join(dir, e.Name()))
		if rerr != nil {
			continue
		}
		out = append(out, parseMemoryFile(scope, id, b))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Updated > out[j].Updated })
	return out
}

func readMemory(host *sdk.Host, scope, projectID, id string) (memoryEntry, error) {
	dir, err := scopeDir(host, scope, projectID)
	if err != nil {
		return memoryEntry{}, err
	}
	slug := slugify(id)
	b, err := os.ReadFile(filepath.Join(dir, slug+".md"))
	if err != nil {
		return memoryEntry{}, fmt.Errorf("memory %s/%s not found", scope, slug)
	}
	return parseMemoryFile(scope, slug, b), nil
}

func saveMemory(host *sdk.Host, scope, projectID, id, title, summary, content string) (memoryEntry, error) {
	title = strings.TrimSpace(title)
	summary = strings.TrimSpace(summary)
	if title == "" {
		return memoryEntry{}, errors.New("title is required")
	}
	if summary == "" {
		summary = title
	}
	dir, err := scopeDir(host, scope, projectID)
	if err != nil {
		return memoryEntry{}, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return memoryEntry{}, err
	}
	slug := id
	if strings.TrimSpace(slug) == "" {
		slug = title
	}
	slug = slugify(slug)
	m := memoryEntry{
		ID:      slug,
		Scope:   scope,
		Title:   title,
		Summary: summary,
		Content: strings.TrimSpace(content),
		Updated: time.Now().Format("2006-01-02 15:04"),
	}
	p := filepath.Join(dir, slug+".md")
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, formatMemoryFile(m), 0o644); err != nil {
		return memoryEntry{}, err
	}
	if err := os.Rename(tmp, p); err != nil {
		return memoryEntry{}, err
	}
	return m, nil
}

func deleteMemory(host *sdk.Host, scope, projectID, id string) error {
	dir, err := scopeDir(host, scope, projectID)
	if err != nil {
		return err
	}
	slug := slugify(id)
	err = os.Remove(filepath.Join(dir, slug+".md"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
