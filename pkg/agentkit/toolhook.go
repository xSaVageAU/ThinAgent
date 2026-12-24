package agentkit

import (
	"context"
	"strings"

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
