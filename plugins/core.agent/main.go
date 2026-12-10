// Core plugin: the coding agent loop (provides "agent.runner").
// Offers the tools of every tools.provider, runs the agent.beforeTurn and
// tool.beforeCall hooks, and calls the selected llm.provider until done.
// The loop itself is pkg/agentkit, shared with other runners.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"github.com/thinagent-project/thinagent/pkg/agentkit"
	"github.com/thinagent-project/thinagent/pkg/contracts"
	"github.com/thinagent-project/thinagent/pkg/rpc"
	"github.com/thinagent-project/thinagent/pkg/sdk"
)

const (
	defaultSystemPrompt = "You are a helpful, concise AI coding assistant. Use available tools when needed to inspect or modify files in the active project."
	defaultMaxSteps     = 15
)

var streams agentkit.Streams

func main() {
	log.SetFlags(0)
	if err := sdk.ServeContext(handle); err != nil {
		log.Fatal(err)
	}
}

func handle(ctx context.Context, host *sdk.Host, method string, params json.RawMessage) (any, error) {
	switch method {
	case "stream.event":
		streams.Handle(params)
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
	prompt := agentkit.SettingString(host, "systemPrompt", defaultSystemPrompt)
	if proj != nil && proj.RootPath != "" {
		prompt += fmt.Sprintf("\n\nActive project: %s\nProject root: %s", proj.Name, proj.RootPath)
	}
	return prompt
}

func runAgent(ctx context.Context, host *sdk.Host, req contracts.RunRequest) (any, error) {
	// Preserve KV prompt caching: freeze the system prompt on the first turn, and
	// on later turns keep it byte-for-byte identical while appending any context
	// deltas to the latest user message via "tailNote".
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
		if tn, ok := hookRes.Result["tailNote"].(string); ok {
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

	msgs := agentkit.History(req.Session, sysPrompt)
	agentkit.AppendToLastUser(msgs, tailNote)

	loop := &agentkit.Loop{
		Host:     host,
		Streams:  &streams,
		Req:      req,
		MaxSteps: agentkit.SettingInt(host, "maxSteps", defaultMaxSteps, 1),
		Tools:    agentkit.DiscoverTools(ctx, host, nil),
	}
	// Plugins on "tool.beforeCall" may intercept or block a tool call.
	loop.BeforeToolCall = func(ctx context.Context, tc contracts.ToolCall) (contracts.ToolCallResult, bool) {
		var res contracts.HookRunResult
		_ = host.CallContext(ctx, "hook.run", contracts.HookRunRequest{
			Hook: contracts.ToolBeforeCall,
			Payload: contracts.BeforeCallPayload{
				Name:        tc.Function.Name,
				Arguments:   tc.Function.Arguments,
				ProjectRoot: loop.ProjectRoot(),
			},
		}, &res)
		if !res.Handled {
			return contracts.ToolCallResult{}, false
		}
		out := contracts.ToolCallResult{}
		out.Output, _ = res.Result["output"].(string)
		out.IsError, _ = res.Result["isError"].(bool)
		if out.Output == "" {
			out = contracts.ToolCallResult{Output: "Tool call blocked by hook.", IsError: true}
		}
		return out, true
	}

	if err := loop.Run(ctx, msgs); err != nil {
		return nil, err
	}
	return loop.Finish(), nil
}
