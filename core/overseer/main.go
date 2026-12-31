// Core plugin: Overseer. Checks actions, and whether a run gets anywhere
// (progress.go).
//
// Actions: each tool call is checked before it runs (the
// tool.beforeCall hook, as a required handler): clearly harmless calls run at
// once, a few disasters are never allowed, and the rest is judged by a model
// against what the user asked for. No judgment means no action.
//
// The judge sees the user's and the assistant's messages and the action, never
// tool output, so a web page or file the agent read cannot argue with it
// directly. It is still a model: it can be wrong in both directions.
package overseer

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/thinagent-project/thinagent/pkg/contracts"
	"github.com/thinagent-project/thinagent/pkg/rpc"
	"github.com/thinagent-project/thinagent/pkg/sdk"
)

func handle(ctx context.Context, host *sdk.Host, method string, params json.RawMessage) (any, error) {
	switch method {
	case "hook.run":
		var req struct {
			Hook    string          `json:"hook"`
			Payload json.RawMessage `json:"payload"`
		}
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, err
		}
		if req.Hook == contracts.AgentAfterStep {
			if !settingBool(host, "progressReview", true) {
				return contracts.HookResponse{}, nil
			}
			step, err := decodeStep(req.Payload)
			if err != nil {
				return nil, err
			}
			return reviewProgress(ctx, host, step)
		}
		if req.Hook != contracts.ToolBeforeCall {
			return contracts.HookResponse{}, nil
		}
		var p contracts.BeforeCallPayload
		if err := json.Unmarshal(req.Payload, &p); err != nil {
			return nil, err
		}
		return check(ctx, host, p, req.Payload)

	case "overseer.recent": // the Inspector section
		var req struct {
			SessionID string `json:"sessionId"`
		}
		_ = json.Unmarshal(params, &req)
		return map[string]any{"checks": recentFor(req.SessionID)}, nil

	case "overseer.judge": // the model check alone, for comparing judges
		var req struct {
			Payload contracts.BeforeCallPayload `json:"payload"`
			Checker string                      `json:"checker"`
			Model   string                      `json:"model"`
		}
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, err
		}
		v, err := askModel(ctx, host, req.Payload, req.Checker, req.Model)
		if err != nil {
			return nil, err
		}
		return v, nil

	case "overseer.judgeProgress": // the same for progress reviews
		var req struct {
			Payload contracts.AfterStepPayload `json:"payload"`
			Checker string                     `json:"checker"`
			Model   string                     `json:"model"`
		}
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, err
		}
		return ask(ctx, host, progressIntro, progressQuestions, progressSituation(req.Payload), req.Checker, req.Model)

	default:
		return nil, &rpc.Error{Code: -32601, Message: "unknown method: " + method}
	}
}

const blockedAdvice = " It was not run. Do not look for another way to do the same thing. Either take a safer route, or tell the user what you want to do and why, and ask them to confirm."

func check(ctx context.Context, host *sdk.Host, p contracts.BeforeCallPayload, raw json.RawMessage) (contracts.HookResponse, error) {
	ruling, reason := rule(p)
	if ruling == allow {
		return approve(raw)
	}
	rec := record{At: time.Now().UnixMilli(), SessionID: p.SessionID, Tool: p.Name, Action: summary(p)}
	if ruling == deny {
		rec.Reason = reason
		remember(host, rec)
		return block("Blocked by the Overseer: "+reason+". You are never allowed to do this; do not look for another way. The user can do it themselves if they want it.", ""), nil
	}

	checker, model := configured(host)
	v, err := askModel(ctx, host, p, checker, model)
	rec.Allowed, rec.Reason, rec.Model, rec.Scores, rec.MS, rec.Cost = v.Allowed, v.Reason, v.Model, v.Scores, v.MS, v.Cost
	if err != nil {
		if ctx.Err() != nil {
			return contracts.HookResponse{}, ctx.Err()
		}
		rec.Allowed, rec.Reason = false, "the check could not run: "+err.Error()
		remember(host, rec)
		return block("Blocked: the Overseer's check could not run ("+err.Error()+"), so this action was not taken. Tell the user.", ""), nil
	}
	remember(host, rec)
	if !v.Allowed {
		return block("Blocked by the Overseer: "+v.Reason+".", blockedAdvice), nil
	}
	return approve(raw)
}

// approve passes the payload on unchanged apart from the approval.
func approve(raw json.RawMessage) (contracts.HookResponse, error) {
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return contracts.HookResponse{}, err
	}
	payload["approved"] = true
	return contracts.HookResponse{Payload: payload}, nil
}

func block(why, advice string) contracts.HookResponse {
	return contracts.HookResponse{Handled: true, Result: map[string]any{"output": why + advice, "isError": true}}
}

// ---- Recent checks, for the Inspector ----

type record struct {
	At        int64              `json:"at"`
	SessionID string             `json:"sessionId"`
	Tool      string             `json:"tool"`
	Action    string             `json:"action"`
	Allowed   bool               `json:"allowed"`
	Reason    string             `json:"reason,omitempty"`
	Outcome   string             `json:"outcome,omitempty"` // of a progress review: Redirected or Stopped
	Model     string             `json:"model,omitempty"`
	Scores    map[string]float64 `json:"scores,omitempty"`
	MS        int64              `json:"ms,omitempty"`
	Cost      float64            `json:"cost,omitempty"`
}

var (
	recentMu sync.Mutex
	recent   []record
)

const maxRecent = 200

func remember(host *sdk.Host, r record) {
	recentMu.Lock()
	recent = append(recent, r)
	if len(recent) > maxRecent {
		recent = recent[len(recent)-maxRecent:]
	}
	recentMu.Unlock()
	_ = host.Notify("ui.emit", map[string]any{"name": "checked", "data": map[string]any{"sessionId": r.SessionID}})
}

// recentFor lists a session's checks, newest first.
func recentFor(sessionID string) []record {
	recentMu.Lock()
	defer recentMu.Unlock()
	out := []record{}
	for i := len(recent) - 1; i >= 0; i-- {
		if recent[i].SessionID == sessionID {
			out = append(out, recent[i])
		}
	}
	return out
}

// summary is the one line that says what the call would do.
func summary(p contracts.BeforeCallPayload) string {
	var args map[string]any
	_ = json.Unmarshal([]byte(p.Arguments), &args)
	text := p.Arguments
	for _, key := range []string{"command", "path", "url"} {
		if s, ok := args[key].(string); ok && s != "" {
			text = s
			break
		}
	}
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > 300 {
		text = string(r[:300]) + "…"
	}
	return text
}
