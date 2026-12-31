package mcpclient

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/thinagent-project/thinagent/pkg/agentkit"
	"github.com/thinagent-project/thinagent/pkg/contracts"
)

const (
	maxToolName    = 64 // the limit of the OpenAI tool format
	maxOutputBytes = 32 * 1024
)

// tool is a server's tool: its own name, and how agents see it.
type tool struct {
	name string
	def  contracts.ToolDef
}

var notToolChar = regexp.MustCompile(`[^A-Za-z0-9_-]`)

func slug(name string) string { return notToolChar.ReplaceAllString(name, "_") }

// toolName is the name agents use: mcp__<server>__<tool>, as in other MCP clients.
// unique adds a hash, for names that would be too long or the same.
func toolName(server, name string, unique bool) string {
	full := "mcp__" + slug(server) + "__" + slug(name)
	if len(full) <= maxToolName && !unique {
		return full
	}
	sum := sha256.Sum256([]byte(server + "\x00" + name))
	suffix := "_" + hex.EncodeToString(sum[:4])
	return full[:min(len(full), maxToolName-len(suffix))] + suffix
}

func listTools(ctx context.Context, server string, session *mcp.ClientSession) ([]tool, error) {
	if init := session.InitializeResult(); init != nil && init.Capabilities != nil && init.Capabilities.Tools == nil {
		return nil, nil
	}
	var out []tool
	seen := map[string]bool{}
	for t, err := range session.Tools(ctx, nil) {
		if err != nil {
			return nil, err
		}
		name := toolName(server, t.Name, false)
		if seen[name] {
			name = toolName(server, t.Name, true)
		}
		seen[name] = true
		desc := t.Description
		if desc == "" {
			desc = t.Title
		}
		out = append(out, tool{name: t.Name, def: contracts.ToolDef{Type: "function", Function: contracts.ToolDefFunc{
			Name: name, Description: desc, Parameters: parameters(t.InputSchema),
		}}})
	}
	return out, nil
}

// parameters is the input schema in the form model APIs accept: always an object
// that says which properties it has.
func parameters(schema any) map[string]any {
	in, _ := schema.(map[string]any)
	out := maps.Clone(in)
	if out == nil {
		out = map[string]any{}
	}
	delete(out, "$schema")
	if out["type"] == nil {
		out["type"] = "object"
	}
	if out["properties"] == nil {
		out["properties"] = map[string]any{}
	}
	return out
}

func (m *manager) toolDefs(ctx context.Context) []contracts.ToolDef {
	servers := m.ready(ctx)
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []contracts.ToolDef{}
	for _, s := range servers {
		for _, t := range s.tools {
			if !slices.Contains(s.cfg.DisabledTools, t.name) {
				out = append(out, t.def)
			}
		}
	}
	return out
}

func (m *manager) callTool(ctx context.Context, name, arguments string) (contracts.ToolCallResult, error) {
	fail := func(format string, a ...any) (contracts.ToolCallResult, error) {
		return contracts.ToolCallResult{Output: fmt.Sprintf(format, a...), IsError: true}, nil
	}
	s, t, ok := m.find(name)
	if !ok {
		return fail("Unknown tool: %s. Its MCP server may be disabled or removed.", name)
	}
	args := map[string]any{}
	if strings.TrimSpace(arguments) != "" {
		if err := json.Unmarshal([]byte(arguments), &args); err != nil {
			return fail("Invalid arguments: %v", err)
		}
	}
	limit := time.Duration(agentkit.SettingInt(m.host, "callTimeout", 300, 1)) * time.Second
	callCtx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	res, err := m.call(callCtx, s, &mcp.CallToolParams{Name: t.name, Arguments: args})
	switch {
	case ctx.Err() != nil:
		return contracts.ToolCallResult{}, ctx.Err()
	case errors.Is(callCtx.Err(), context.DeadlineExceeded):
		return fail("The MCP server %q did not answer within %s. The outcome is unknown.", s.name, limit)
	case err != nil:
		return fail("MCP server %q: %v", s.name, err)
	}
	return contracts.ToolCallResult{Output: truncate(resultText(res)), IsError: res.IsError}, nil
}

// resultText is a result as text, the only form a tool result has in the app.
func resultText(res *mcp.CallToolResult) string {
	var parts []string
	for _, c := range res.Content {
		switch c := c.(type) {
		case *mcp.TextContent:
			parts = append(parts, c.Text)
		case *mcp.ImageContent:
			parts = append(parts, fmt.Sprintf("[image, %s, %d bytes: cannot be shown]", c.MIMEType, len(c.Data)))
		case *mcp.AudioContent:
			parts = append(parts, fmt.Sprintf("[audio, %s, %d bytes: cannot be played]", c.MIMEType, len(c.Data)))
		case *mcp.ResourceLink:
			parts = append(parts, strings.TrimSpace(fmt.Sprintf("[resource] %s %s", c.URI, c.Name)))
		case *mcp.EmbeddedResource:
			if r := c.Resource; r != nil {
				if r.Text != "" {
					parts = append(parts, r.URI+"\n"+r.Text)
				} else {
					parts = append(parts, fmt.Sprintf("[resource %s, %s, %d bytes]", r.URI, r.MIMEType, len(r.Blob)))
				}
			}
		}
	}
	// Servers repeat structured content as text; only one that does not needs it here.
	if len(parts) == 0 && res.StructuredContent != nil {
		if b, err := json.Marshal(res.StructuredContent); err == nil {
			return string(b)
		}
	}
	if len(parts) == 0 {
		return "(no output)"
	}
	return strings.Join(parts, "\n")
}

func truncate(s string) string {
	if len(s) <= maxOutputBytes {
		return s
	}
	cut := maxOutputBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + fmt.Sprintf("\n... [truncated %d bytes]", len(s)-cut)
}
