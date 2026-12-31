package agentkit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"

	"github.com/thinagent-project/thinagent/pkg/contracts"
	"github.com/thinagent-project/thinagent/pkg/sdk"
)

// ToolHook returns a Loop.BeforeToolCall that runs the tool.beforeCall hook, so
// plugins can block, replace, or approve each call. When a required handler
// cannot run, the call is blocked.
func ToolHook(host *sdk.Host, loop *Loop) func(context.Context, *contracts.ToolCallRequest) (contracts.ToolCallResult, bool) {
	conversation := Conversation(loop.Req.Session)
	return func(ctx context.Context, req *contracts.ToolCallRequest) (contracts.ToolCallResult, bool) {
		var res contracts.HookRunResult
		err := host.CallContext(ctx, "hook.run", contracts.HookRunRequest{
			Hook: contracts.ToolBeforeCall,
			Payload: contracts.BeforeCallPayload{
				Name:           req.Name,
				Arguments:      req.Arguments,
				PluginID:       loop.Tools.Owner(req.Name),
				ProjectRoot:    req.ProjectRoot,
				ProjectFolders: req.ProjectFolders,
				SessionID:      loop.Req.Session.ID,
				Conversation:   conversation,
			},
		}, &res)
		if err != nil {
			return contracts.ToolCallResult{Output: "Blocked: a check that must run before this tool call failed (" + err.Error() + "). The call was not made.", IsError: true}, true
		}
		if !res.Handled {
			req.Approved, _ = res.Result["approved"].(bool)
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
}

// ---- After each step ----

const (
	maxStepCalls  = 60  // tool calls remembered for agent.afterStep
	maxStepOutput = 600 // characters of each one's output
)

func (l *Loop) recordCall(tc contracts.ToolCall, res contracts.ToolCallResult, took time.Duration) {
	sum := sha256.Sum256([]byte(res.Output))
	out := res.Output
	if r := []rune(out); len(r) > maxStepOutput {
		out = string(r[:maxStepOutput]) + "…"
	}
	l.calls = append(l.calls, contracts.StepCall{
		Step: l.step, Name: tc.Function.Name, Arguments: tc.Function.Arguments,
		IsError: res.IsError, Output: out, OutputHash: hex.EncodeToString(sum[:8]), MS: took.Milliseconds(),
	})
	if n := len(l.calls); n > maxStepCalls {
		l.calls = append([]contracts.StepCall(nil), l.calls[n-maxStepCalls:]...)
	}
}

// StepHook returns a Loop.AfterStep that runs the agent.afterStep hook, so plugins
// can steer a run or end it. When the hook cannot run, the agent goes on.
func StepHook(host *sdk.Host, loop *Loop) func(context.Context, int) (note, stop string) {
	conversation := Conversation(loop.Req.Session)
	var notes []contracts.StepNote
	return func(ctx context.Context, step int) (string, string) {
		var res contracts.HookRunResult
		if err := host.CallContext(ctx, "hook.run", contracts.HookRunRequest{
			Hook: contracts.AgentAfterStep,
			Payload: contracts.AfterStepPayload{
				SessionID:    loop.Req.Session.ID,
				Step:         step,
				Calls:        loop.calls,
				Notes:        notes,
				Conversation: conversation,
			},
		}, &res); err != nil || res.Handled {
			return "", ""
		}
		note, _ := res.Result["note"].(string)
		stop, _ := res.Result["stop"].(string)
		note, stop = strings.TrimSpace(note), strings.TrimSpace(stop)
		if note != "" {
			notes = append(notes, contracts.StepNote{Step: step, Text: note})
		}
		return note, stop
	}
}

const (
	maxConversationTurns = 16
	maxUserTurnChars     = 4000
	maxAssistantChars    = 1500
)

// Conversation extracts what the user and the assistant recently said to each
// other, oldest first: no tool calls, tool output, or reasoning. Long messages
// keep their end, where a question or a decision usually is.
func Conversation(sess contracts.Session) []contracts.ConversationTurn {
	var out []contracts.ConversationTurn
	for i := len(sess.Messages) - 1; i >= 0 && len(out) < maxConversationTurns; i-- {
		m := sess.Messages[i]
		limit := maxUserTurnChars
		if m.Role != "user" {
			limit = maxAssistantChars
		}
		text := joinTextParts(m.Parts)
		if text == "" {
			text = m.Text
		}
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		if r := []rune(text); len(r) > limit {
			text = "[...] " + string(r[len(r)-limit:])
		}
		out = append(out, contracts.ConversationTurn{Role: m.Role, Text: text})
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}
