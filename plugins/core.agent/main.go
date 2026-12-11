// Core plugin: the coding agent loop (provides "agent.runner").
// Tells the model about the project's folders and their AGENTS.md / CLAUDE.md,
// offers the tools of every tools.provider, runs the agent.beforeTurn and
// tool.beforeCall hooks, and calls the selected llm.provider until done.
// The loop itself is pkg/agentkit, shared with other runners.
package main

import (
	"context"
	"encoding/json"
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

// systemPrompt is the first turn's prompt: the user's prompt setting, the
// standing rules, and the project with its instruction files.
func systemPrompt(host *sdk.Host, proj *contracts.Project, instr []agentkit.Instructions) string {
	prompt := agentkit.SettingString(host, "systemPrompt", defaultSystemPrompt) +
		"\n\n## How to work\n" + agentkit.ActionRules + "\n" + agentkit.SourceRules
	if p := agentkit.ProjectPrompt(proj, instr); p != "" {
		prompt += "\n\n" + p
	}
	return prompt
}

func runAgent(ctx context.Context, host *sdk.Host, req contracts.RunRequest) (any, error) {
	sess := req.Session
	loop := &agentkit.Loop{
		Host:     host,
		Streams:  &streams,
		Req:      req,
		MaxSteps: agentkit.SettingInt(host, "maxSteps", defaultMaxSteps, 1),
	}

	// Compaction: "/compact [focus]", or automatically when the last reply used
	// most of the model's context window. A checkpoint replaces the earlier
	// conversation with a summary; the frozen system prompt and the tail notes are
	// then rebuilt from current state, so context that changed during the session
	// (memories, project instructions) moves up into the system prompt.
	cs := agentkit.LoadCompactSettings(host)
	var lastText string
	if u := agentkit.LastUser(sess); u != nil {
		lastText = u.Text
	}
	focus, isCommand := agentkit.ParseCompactCommand(lastText)
	if isCommand || agentkit.ShouldCompact(sess, agentkit.ContextLength(ctx, host, cs.ContextWindow), cs.AutoPercent) {
		cp, did, err := loop.Compact(ctx, sess, agentkit.CompactOptions{
			KeepTurns: cs.KeepTurns,
			Focus:     focus,
			Model:     cs.SummaryModel,
			Command:   isCommand,
		})
		if err != nil {
			return nil, err
		}
		if did {
			agentkit.ResetSessionMeta(ctx, host, &sess, contracts.SessionMetaSystemPromptSnapshot, contracts.SessionMetaTailNotes)
			sess = agentkit.ApplyCheckpoint(sess, cp)
		} else if isCommand {
			loop.Notice("Nothing to compact yet: the conversation is still short", contracts.NoticeDone)
		}
		if isCommand {
			return loop.Finish(), nil
		}
	}

	// Preserve KV prompt caching: freeze the system prompt on the first turn, and
	// on later turns keep it byte-for-byte identical while appending any context
	// deltas to the latest user message via "tailNote" (stored, so later turns
	// replay it identically).
	snapshot, hasSnapshot := sess.Meta[contracts.SessionMetaSystemPromptSnapshot].(string)
	isFirstTurn := !hasSnapshot || snapshot == ""
	sysPrompt := snapshot
	instr := agentkit.LoadInstructions(req.Project)
	var projectNote string
	if isFirstTurn {
		sysPrompt = systemPrompt(host, req.Project, instr)
		agentkit.RecordProject(ctx, host, &sess, req.Project, instr)
	} else {
		projectNote = agentkit.ProjectNote(ctx, host, &sess, req.Project, instr)
	}

	var hookRes contracts.HookRunResult
	_ = host.CallContext(ctx, "hook.run", contracts.HookRunRequest{
		Hook: contracts.AgentBeforeTurn,
		Payload: contracts.BeforeTurnPayload{
			SessionID:    sess.ID,
			Project:      req.Project,
			SystemPrompt: sysPrompt,
			IsFirstTurn:  isFirstTurn,
			SessionMeta:  sess.Meta,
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

	if isFirstTurn && sess.ID != "" {
		_ = host.CallContext(ctx, "session.setMeta", map[string]any{
			"id":    sess.ID,
			"key":   contracts.SessionMetaSystemPromptSnapshot,
			"value": sysPrompt,
		}, nil)
	}
	if u := agentkit.LastUser(sess); u != nil {
		agentkit.SetTailNote(ctx, host, &sess, u.ID, strings.TrimSpace(projectNote+"\n\n"+tailNote))
	}

	msgs := agentkit.History(sess, sysPrompt)
	loop.Tools = agentkit.DiscoverTools(ctx, host, nil)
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
