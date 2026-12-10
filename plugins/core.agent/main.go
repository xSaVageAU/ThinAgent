// Core plugin: Default streaming agent loop (provides "agent.runner").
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

	"github.com/thinagent-project/thinagent/pkg/contracts"
	"github.com/thinagent-project/thinagent/pkg/rpc"
	"github.com/thinagent-project/thinagent/pkg/sdk"
)

const (
	defaultSystemPrompt = "You are a helpful, concise AI coding assistant. Use available tools when needed to inspect or modify files in the active project."
	defaultMaxSteps     = 15
)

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
		var req contracts.RunRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &rpc.Error{Code: -32602, Message: "invalid params: " + err.Error()}
		}
		return runAgent(ctx, host, req)

	default:
		return nil, &rpc.Error{Code: -32601, Message: "unknown method: " + method}
	}
}

func getSystemPrompt(host *sdk.Host, proj *contracts.Project) string {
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

func discoverTools(ctx context.Context, host *sdk.Host) ([]contracts.ToolDef, map[string]string) {
	var providers []struct {
		PluginID string `json:"pluginId"`
	}
	if err := host.CallContext(ctx, "service.list", map[string]string{"interface": contracts.ToolsProvider}, &providers); err != nil {
		return nil, nil
	}
	var allTools []contracts.ToolDef
	owners := map[string]string{}
	for _, p := range providers {
		var res contracts.ToolsListResult
		err := host.CallContext(ctx, "service.call", map[string]any{
			"pluginId": p.PluginID,
			"method":   "tools.list",
			"params":   map[string]any{},
		}, &res)
		if err != nil {
			continue
		}
		for _, t := range res.Tools {
			name := t.Function.Name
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

func buildMessages(sess contracts.Session, sysPrompt string) []contracts.ChatMessage {
	out := []contracts.ChatMessage{{Role: "system", Content: sysPrompt}}
	for _, m := range sess.Messages {
		if m.Role == "user" {
			text := m.Text
			if text == "" {
				text = joinTextParts(m.Parts)
			}
			if strings.TrimSpace(text) != "" {
				out = append(out, contracts.ChatMessage{Role: "user", Content: text})
			}
			continue
		}
		if m.Role != "assistant" {
			continue
		}
		if len(m.Parts) == 0 {
			if strings.TrimSpace(m.Text) != "" {
				out = append(out, contracts.ChatMessage{Role: "assistant", Content: m.Text})
			}
			continue
		}

		// Reconstruct interleaved assistant text + tool_call / tool result turns
		// so the model retains full visibility of prior tool calls across turns.
		var (
			curText    strings.Builder
			curCalls   []contracts.ToolCall
			curResults []contracts.ChatMessage
		)
		flush := func() {
			if curText.Len() == 0 && len(curCalls) == 0 {
				return
			}
			out = append(out, contracts.ChatMessage{Role: "assistant", Content: curText.String(), ToolCalls: curCalls})
			out = append(out, curResults...)
			curText.Reset()
			curCalls = nil
			curResults = nil
		}

		for _, p := range m.Parts {
			switch p.Type {
			case contracts.PartText:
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
			case contracts.PartToolCall:
				d := contracts.ParseToolCallData(p.Data)
				if d.Name == "" {
					continue
				}
				callID := d.CallID
				if callID == "" {
					callID = p.ID
				}
				args := d.Arguments
				if strings.TrimSpace(args) == "" {
					args = "{}"
				}
				output := d.Output
				if len(output) > 12*1024 {
					output = output[:12*1024] + "\n... [truncated in history]"
				}
				curCalls = append(curCalls, contracts.ToolCall{
					ID:       callID,
					Type:     "function",
					Function: contracts.ToolCallFunction{Name: d.Name, Arguments: args},
				})
				curResults = append(curResults, contracts.ChatMessage{Role: "tool", ToolCallID: callID, Content: output})
			}
		}
		flush()
	}
	return out
}

func joinTextParts(parts []contracts.Part) string {
	var sb strings.Builder
	for _, p := range parts {
		if p.Type == contracts.PartText && p.Text != "" {
			if sb.Len() > 0 {
				sb.WriteByte('\n')
			}
			sb.WriteString(p.Text)
		}
	}
	return sb.String()
}

func runAgent(ctx context.Context, host *sdk.Host, req contracts.RunRequest) (any, error) {
	maxSteps := getMaxSteps(host)
	projectRoot := ""
	projectID := ""
	if req.Project != nil {
		projectRoot = req.Project.RootPath
		projectID = req.Project.ID
	}
	emit := func(c contracts.RunChunk) { _ = host.EmitStream(req.StreamID, c) }

	// Preserve KV prompt caching: freeze msgs[0] (system prompt) on Turn 1, and on
	// Turn 2+ keep msgs[0] byte-for-byte identical while appending any context deltas
	// to the tail of the latest user message via "tailNote".
	snapshot, hasSnapshot := req.Session.Meta[contracts.SessionMetaSystemPromptSnapshot].(string)
	isFirstTurn := !hasSnapshot || snapshot == ""
	sysPrompt := snapshot
	if isFirstTurn {
		sysPrompt = getSystemPrompt(host, req.Project)
	}

	var hookRes contracts.HookRunResult
	_ = host.CallContext(ctx, "hook.run", contracts.HookRunRequest{
		Hook: contracts.AgentBeforeTurn,
		Payload: contracts.BeforeTurnPayload{
			SessionID:    req.Session.ID,
			Project:      req.Project,
			SystemPrompt: sysPrompt,
			IsFirstTurn:  isFirstTurn,
			SessionMeta:  req.Session.Meta,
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
			"key":   contracts.SessionMetaSystemPromptSnapshot,
			"value": sysPrompt,
		}, nil)
	}

	msgs := buildMessages(req.Session, sysPrompt)
	if tailNote != "" && len(msgs) > 1 {
		// Append context deltas to the latest user message so the entire prior prefix stays cached.
		for i := len(msgs) - 1; i >= 1; i-- {
			if msgs[i].Role == "user" {
				if cur, ok := msgs[i].Content.(string); ok {
					msgs[i].Content = cur + "\n\n" + tailNote
				}
				break
			}
		}
	}

	tools, toolOwners := discoverTools(ctx, host)

	var (
		partCounter int
		usage       contracts.Usage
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
			var chunk contracts.LLMChunk
			if json.Unmarshal(raw, &chunk) != nil || chunk.Delta == "" {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			var id *string
			var partType string
			switch chunk.Type {
			case contracts.ChunkReasoningDelta:
				id, partType = &reasonID, contracts.PartReasoning
			case contracts.ChunkTextDelta:
				id, partType = &textID, contracts.PartText
			default:
				return
			}
			if *id == "" {
				*id = nextPartID()
				emit(contracts.RunChunk{Type: contracts.ChunkPartAdded, Part: &contracts.Part{ID: *id, Type: partType}})
			}
			emit(contracts.RunChunk{Type: contracts.ChunkPartDelta, PartID: *id, Delta: chunk.Delta})
		})

		llmReq := contracts.CompleteRequest{StreamID: subID, Messages: msgs, Tools: tools}
		var resp contracts.CompleteResult
		err := host.CallContext(ctx, "service.stream", map[string]any{
			"interface": contracts.LLMProvider,
			"method":    "llm.complete",
			"streamId":  subID,
			"params":    llmReq,
		}, &resp)
		streams.Delete(subID)
		if err != nil {
			return nil, err
		}

		if resp.Model != "" {
			lastModel = resp.Model
		}
		if resp.Usage != nil {
			usage.Add(resp.Usage)
		}

		if len(resp.ToolCalls) == 0 {
			break
		}

		// Record assistant turn with tool_calls in conversation history.
		msgs = append(msgs, contracts.ChatMessage{Role: "assistant", Content: resp.Content, ToolCalls: resp.ToolCalls})

		// Execute each tool call and stream its part status to the UI.
		for _, tc := range resp.ToolCalls {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			tcPartID := nextPartID()
			tcData := contracts.ToolCallData{
				CallID:    tc.ID,
				Name:      tc.Function.Name,
				Arguments: tc.Function.Arguments,
				Status:    contracts.ToolRunning,
			}
			emit(contracts.RunChunk{Type: contracts.ChunkPartAdded, Part: &contracts.Part{ID: tcPartID, Type: contracts.PartToolCall, Data: tcData.Map()}})

			var result contracts.ToolCallResult

			// Allow plugins on "tool.beforeCall" to intercept or block a tool call.
			var tcHook contracts.HookRunResult
			_ = host.CallContext(ctx, "hook.run", contracts.HookRunRequest{
				Hook: contracts.ToolBeforeCall,
				Payload: contracts.BeforeCallPayload{
					Name:        tc.Function.Name,
					Arguments:   tc.Function.Arguments,
					ProjectRoot: projectRoot,
				},
			}, &tcHook)

			if tcHook.Handled {
				result.Output, _ = tcHook.Result["output"].(string)
				result.IsError, _ = tcHook.Result["isError"].(bool)
				if result.Output == "" {
					result = contracts.ToolCallResult{Output: "Tool call blocked by hook.", IsError: true}
				}
			} else if owner := toolOwners[tc.Function.Name]; owner == "" {
				result = contracts.ToolCallResult{Output: "Unknown tool: " + tc.Function.Name, IsError: true}
			} else {
				terr := host.CallContext(ctx, "service.call", map[string]any{
					"pluginId": owner,
					"method":   "tools.call",
					"params": contracts.ToolCallRequest{
						Name:        tc.Function.Name,
						Arguments:   tc.Function.Arguments,
						ProjectRoot: projectRoot,
						ProjectID:   projectID,
					},
				}, &result)
				if terr != nil {
					result = contracts.ToolCallResult{Output: "Tool error: " + terr.Error(), IsError: true}
				}
			}

			tcData.Status = contracts.ToolDone
			if result.IsError {
				tcData.Status = contracts.ToolError
			}
			tcData.Output = result.Output
			emit(contracts.RunChunk{Type: contracts.ChunkPartUpdated, Part: &contracts.Part{ID: tcPartID, Type: contracts.PartToolCall, Data: tcData.Map()}})

			msgs = append(msgs, contracts.ChatMessage{Role: "tool", ToolCallID: tc.ID, Content: result.Output})
		}
	}

	if lastModel != "" {
		emit(contracts.RunChunk{Type: contracts.ChunkMeta, Key: contracts.MetaModel, Value: lastModel})
	}
	if !usage.IsZero() {
		emit(contracts.RunChunk{Type: contracts.ChunkMeta, Key: contracts.MetaUsage, Value: usage})
	}
	emit(contracts.RunChunk{Type: contracts.ChunkMeta, Key: contracts.MetaSteps, Value: steps})
	return contracts.RunResult{OK: true, Model: lastModel, Steps: steps}, nil
}
