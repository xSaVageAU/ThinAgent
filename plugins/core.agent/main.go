// Core plugin: Default streaming agent loop (implements the "agent.runner" role).
// Discovers tools.provider plugins, calls the active llm.provider, executes tool calls, and streams parts back.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/thinagent-project/thinagent/pkg/rpc"
	"github.com/thinagent-project/thinagent/pkg/sdk"
)

const (
	defaultSystemPrompt = "You are a helpful, concise AI coding assistant. Use available tools when needed to inspect or modify files in the active project."
	defaultMaxSteps     = 15
)

type part struct {
	ID   string         `json:"id"`
	Type string         `json:"type"`
	Text string         `json:"text,omitempty"`
	Data map[string]any `json:"data,omitempty"`
}

type message struct {
	ID    string `json:"id"`
	Role  string `json:"role"`
	Parts []part `json:"parts"`
	Text  string `json:"text"`
}

type session struct {
	ID        string         `json:"id"`
	ProjectID string         `json:"projectId,omitempty"`
	Title     string         `json:"title"`
	Messages  []message      `json:"messages"`
	Meta      map[string]any `json:"meta,omitempty"`
}

type project struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	RootPath string `json:"rootPath"`
}

type runReq struct {
	StreamID string   `json:"streamId"`
	Session  session  `json:"session"`
	Project  *project `json:"project,omitempty"`
}

type toolCall struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	Func struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

var (
	streams   sync.Map // subStreamID -> func(json.RawMessage)
	streamSeq atomic.Int64
)

func main() {
	log.SetFlags(0)
	if err := sdk.ServeContext(handle); err != nil {
		log.Fatal(err)
	}
}

func handle(ctx context.Context, host *sdk.Host, method string, params json.RawMessage) (any, error) {
	switch method {
	case "stream.event":
		var ev struct {
			StreamID string          `json:"streamId"`
			Payload  json.RawMessage `json:"payload"`
		}
		if json.Unmarshal(params, &ev) == nil && ev.StreamID != "" {
			if fn, ok := streams.Load(ev.StreamID); ok {
				fn.(func(json.RawMessage))(ev.Payload)
			}
		}
		return nil, nil

	case "agent.run":
		var req runReq
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &rpc.Error{Code: -32602, Message: "invalid params: " + err.Error()}
		}
		return runAgent(ctx, host, req)

	default:
		return nil, &rpc.Error{Code: -32601, Message: "unknown method: " + method}
	}
}

func getSystemPrompt(host *sdk.Host, proj *project) string {
	prompt := defaultSystemPrompt
	var v any
	if err := host.Call("settings.get", map[string]string{"key": "systemPrompt"}, &v); err == nil {
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			prompt = strings.TrimSpace(s)
		}
	}
	if proj != nil && proj.RootPath != "" {
		prompt += fmt.Sprintf("\n\nActive project: %s\nProject root: %s", proj.Name, proj.RootPath)
	}
	return prompt
}

func getMaxSteps(host *sdk.Host) int {
	var v any
	if err := host.Call("settings.get", map[string]string{"key": "maxSteps"}, &v); err == nil {
		if f, ok := v.(float64); ok && f >= 1 {
			return int(f)
		}
	}
	return defaultMaxSteps
}

func discoverTools(ctx context.Context, host *sdk.Host) ([]map[string]any, map[string]string) {
	var providers []struct {
		PluginID string `json:"pluginId"`
	}
	if err := host.CallContext(ctx, "service.list", map[string]string{"role": "tools.provider"}, &providers); err != nil {
		return nil, nil
	}
	var allTools []map[string]any
	owners := map[string]string{}
	for _, p := range providers {
		var res struct {
			Tools []map[string]any `json:"tools"`
		}
		err := host.CallContext(ctx, "service.call", map[string]any{
			"pluginId": p.PluginID,
			"method":   "tools.list",
			"params":   map[string]any{},
		}, &res)
		if err != nil {
			continue
		}
		for _, t := range res.Tools {
			fn, _ := t["function"].(map[string]any)
			name, _ := fn["name"].(string)
			if name == "" {
				continue
			}
			if _, exists := owners[name]; !exists {
				owners[name] = p.PluginID
				allTools = append(allTools, t)
			}
		}
	}
	return allTools, owners
}

func buildMessages(sess session, sysPrompt string) []map[string]any {
	out := []map[string]any{
		{"role": "system", "content": sysPrompt},
	}
	for _, m := range sess.Messages {
		if m.Role == "user" {
			text := m.Text
			if text == "" {
				text = joinTextParts(m.Parts)
			}
			if strings.TrimSpace(text) != "" {
				out = append(out, map[string]any{"role": "user", "content": text})
			}
			continue
		}
		if m.Role != "assistant" {
			continue
		}
		if len(m.Parts) == 0 {
			if strings.TrimSpace(m.Text) != "" {
				out = append(out, map[string]any{"role": "assistant", "content": m.Text})
			}
			continue
		}

		// Reconstruct interleaved assistant text + tool_call / tool result turns
		// so the model retains full visibility of prior tool calls across turns.
		var (
			curText    strings.Builder
			curCalls   []map[string]any
			curResults []map[string]any
		)
		flush := func() {
			if curText.Len() == 0 && len(curCalls) == 0 {
				return
			}
			msg := map[string]any{"role": "assistant", "content": curText.String()}
			if len(curCalls) > 0 {
				msg["tool_calls"] = curCalls
			}
			out = append(out, msg)
			out = append(out, curResults...)
			curText.Reset()
			curCalls = nil
			curResults = nil
		}

		for _, p := range m.Parts {
			switch p.Type {
			case "text":
				if p.Text == "" {
					continue
				}
				if len(curCalls) > 0 {
					flush()
				}
				if curText.Len() > 0 {
					curText.WriteByte('\n')
				}
				curText.WriteString(p.Text)
			case "tool_call":
				name, _ := p.Data["name"].(string)
				if name == "" {
					continue
				}
				callID, _ := p.Data["callId"].(string)
				if callID == "" {
					callID = p.ID
				}
				args, _ := p.Data["arguments"].(string)
				if strings.TrimSpace(args) == "" {
					args = "{}"
				}
				output, _ := p.Data["output"].(string)
				if len(output) > 12*1024 {
					output = output[:12*1024] + "\n... [truncated in history]"
				}
				curCalls = append(curCalls, map[string]any{
					"id":   callID,
					"type": "function",
					"function": map[string]any{
						"name":      name,
						"arguments": args,
					},
				})
				curResults = append(curResults, map[string]any{
					"role":         "tool",
					"tool_call_id": callID,
					"content":      output,
				})
			}
		}
		flush()
	}
	return out
}

func joinTextParts(parts []part) string {
	var sb strings.Builder
	for _, p := range parts {
		if p.Type == "text" && p.Text != "" {
			if sb.Len() > 0 {
				sb.WriteByte('\n')
			}
			sb.WriteString(p.Text)
		}
	}
	return sb.String()
}

func addNum(dst map[string]any, src map[string]any, key string) {
	v, ok := src[key].(float64)
	if !ok {
		return
	}
	cur, _ := dst[key].(float64)
	dst[key] = cur + v
}

func runAgent(ctx context.Context, host *sdk.Host, req runReq) (any, error) {
	maxSteps := getMaxSteps(host)
	projectRoot := ""
	projectID := ""
	if req.Project != nil {
		projectRoot = req.Project.RootPath
		projectID = req.Project.ID
	}

	// Preserve KV prompt caching: freeze msgs[0] (system prompt) on Turn 1, and on
	// Turn 2+ keep msgs[0] byte-for-byte identical while appending any context deltas
	// to the tail of the latest user message via "tailNote".
	snapshot, hasSnapshot := req.Session.Meta["systemPromptSnapshot"].(string)
	isFirstTurn := !hasSnapshot || snapshot == ""
	sysPrompt := snapshot
	if isFirstTurn {
		sysPrompt = getSystemPrompt(host, req.Project)
	}

	var hookRes struct {
		Handled bool           `json:"handled"`
		Result  map[string]any `json:"result"`
	}
	_ = host.CallContext(ctx, "hook.run", map[string]any{
		"hook": "agent.beforeTurn",
		"payload": map[string]any{
			"sessionId":    req.Session.ID,
			"project":      req.Project,
			"systemPrompt": sysPrompt,
			"isFirstTurn":  isFirstTurn,
			"sessionMeta":  req.Session.Meta,
		},
	}, &hookRes)

	var tailNote string
	if !hookRes.Handled && hookRes.Result != nil {
		if isFirstTurn {
			if sp, ok := hookRes.Result["systemPrompt"].(string); ok && sp != "" {
				sysPrompt = sp
			}
		}
		if tn, ok := hookRes.Result["tailNote"].(string); ok && strings.TrimSpace(tn) != "" {
			tailNote = strings.TrimSpace(tn)
		}
	}

	if isFirstTurn && req.Session.ID != "" {
		_ = host.CallContext(ctx, "session.setMeta", map[string]any{
			"id":    req.Session.ID,
			"key":   "systemPromptSnapshot",
			"value": sysPrompt,
		}, nil)
	}

	msgs := buildMessages(req.Session, sysPrompt)
	if tailNote != "" && len(msgs) > 1 {
		// Append context deltas to the latest user message so the entire prior prefix stays cached.
		for i := len(msgs) - 1; i >= 1; i-- {
			if msgs[i]["role"] == "user" {
				if cur, ok := msgs[i]["content"].(string); ok {
					msgs[i]["content"] = cur + "\n\n" + tailNote
				}
				break
			}
		}
	}

	tools, toolOwners := discoverTools(ctx, host)

	var (
		partCounter int
		totalUsage  = map[string]any{}
		lastModel   string
		steps       int
	)
	nextPartID := func() string {
		partCounter++
		return fmt.Sprintf("%s-p%d", req.StreamID, partCounter)
	}

	for step := 0; step < maxSteps; step++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		steps = step + 1
		subID := fmt.Sprintf("llm-%d", streamSeq.Add(1))

		var (
			mu       sync.Mutex
			reasonID string
			textID   string
		)
		streams.Store(subID, func(raw json.RawMessage) {
			var chunk struct {
				Type  string `json:"type"`
				Delta string `json:"delta"`
			}
			if json.Unmarshal(raw, &chunk) != nil || chunk.Delta == "" {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			switch chunk.Type {
			case "reasoning.delta":
				if reasonID == "" {
					reasonID = nextPartID()
					_ = host.EmitStream(req.StreamID, map[string]any{
						"type": "part.added",
						"part": map[string]any{"id": reasonID, "type": "reasoning", "text": ""},
					})
				}
				_ = host.EmitStream(req.StreamID, map[string]any{
					"type":   "part.delta",
					"partId": reasonID,
					"delta":  chunk.Delta,
				})
			case "text.delta":
				if textID == "" {
					textID = nextPartID()
					_ = host.EmitStream(req.StreamID, map[string]any{
						"type": "part.added",
						"part": map[string]any{"id": textID, "type": "text", "text": ""},
					})
				}
				_ = host.EmitStream(req.StreamID, map[string]any{
					"type":   "part.delta",
					"partId": textID,
					"delta":  chunk.Delta,
				})
			}
		})

		llmParams := map[string]any{
			"streamId": subID,
			"messages": msgs,
		}
		if len(tools) > 0 {
			llmParams["tools"] = tools
		}

		var resp struct {
			Model     string         `json:"model"`
			Content   string         `json:"content"`
			ToolCalls []toolCall     `json:"toolCalls"`
			Usage     map[string]any `json:"usage"`
		}
		err := host.CallContext(ctx, "service.stream", map[string]any{
			"role":     "llm.provider",
			"method":   "llm.complete",
			"streamId": subID,
			"params":   llmParams,
		}, &resp)
		streams.Delete(subID)
		if err != nil {
			return nil, err
		}

		if resp.Model != "" {
			lastModel = resp.Model
		}
		if resp.Usage != nil {
			addNum(totalUsage, resp.Usage, "prompt_tokens")
			addNum(totalUsage, resp.Usage, "completion_tokens")
			addNum(totalUsage, resp.Usage, "total_tokens")
			addNum(totalUsage, resp.Usage, "cost")
			if det, ok := resp.Usage["prompt_tokens_details"].(map[string]any); ok {
				addNum(totalUsage, det, "cached_tokens")
				addNum(totalUsage, det, "cache_write_tokens")
			}
			addNum(totalUsage, resp.Usage, "cache_read_input_tokens")
		}

		if len(resp.ToolCalls) == 0 {
			break
		}

		// Record assistant turn with tool_calls in conversation history.
		msgs = append(msgs, map[string]any{
			"role":       "assistant",
			"content":    resp.Content,
			"tool_calls": resp.ToolCalls,
		})

		// Execute each tool call and stream its part status to the UI.
		for _, tc := range resp.ToolCalls {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			tcPartID := nextPartID()
			tcData := map[string]any{
				"callId":    tc.ID,
				"name":      tc.Func.Name,
				"arguments": tc.Func.Arguments,
				"status":    "running",
			}
			_ = host.EmitStream(req.StreamID, map[string]any{
				"type": "part.added",
				"part": map[string]any{"id": tcPartID, "type": "tool_call", "data": tcData},
			})

			var (
				output  string
				isError bool
			)

			// Allow plugins on "tool.beforeCall" to intercept or block a tool call.
			var tcHook struct {
				Handled bool           `json:"handled"`
				Result  map[string]any `json:"result"`
			}
			_ = host.CallContext(ctx, "hook.run", map[string]any{
				"hook": "tool.beforeCall",
				"payload": map[string]any{
					"name":        tc.Func.Name,
					"arguments":   tc.Func.Arguments,
					"projectRoot": projectRoot,
				},
			}, &tcHook)

			if tcHook.Handled {
				output, _ = tcHook.Result["output"].(string)
				isError, _ = tcHook.Result["isError"].(bool)
				if output == "" {
					output = "Tool call blocked by hook."
					isError = true
				}
			} else if owner := toolOwners[tc.Func.Name]; owner == "" {
				output = "Unknown tool: " + tc.Func.Name
				isError = true
			} else {
				var tres struct {
					Output  string `json:"output"`
					IsError bool   `json:"isError"`
				}
				terr := host.CallContext(ctx, "service.call", map[string]any{
					"pluginId": owner,
					"method":   "tools.call",
					"params": map[string]any{
						"name":        tc.Func.Name,
						"arguments":   tc.Func.Arguments,
						"projectRoot": projectRoot,
						"projectId":   projectID,
					},
				}, &tres)
				if terr != nil {
					output = "Tool error: " + terr.Error()
					isError = true
				} else {
					output = tres.Output
					isError = tres.IsError
				}
			}

			tcData["status"] = "done"
			if isError {
				tcData["status"] = "error"
			}
			tcData["output"] = output
			_ = host.EmitStream(req.StreamID, map[string]any{
				"type": "part.updated",
				"part": map[string]any{"id": tcPartID, "type": "tool_call", "data": tcData},
			})

			msgs = append(msgs, map[string]any{
				"role":         "tool",
				"tool_call_id": tc.ID,
				"content":      output,
			})
		}
	}

	if lastModel != "" {
		_ = host.EmitStream(req.StreamID, map[string]any{"type": "meta", "key": "model", "value": lastModel})
	}
	if len(totalUsage) > 0 {
		_ = host.EmitStream(req.StreamID, map[string]any{"type": "meta", "key": "usage", "value": totalUsage})
	}
	_ = host.EmitStream(req.StreamID, map[string]any{"type": "meta", "key": "steps", "value": steps})
	return map[string]any{"ok": true, "model": lastModel, "steps": steps}, nil
}
