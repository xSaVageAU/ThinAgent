// Package agent is the core plugin core.agent: the engine that runs agents
// (provides "agent.runner"). It follows the agent it is given - prompt, model,
// provider, tools - tells the model about the project's folders and their
// AGENTS.md / CLAUDE.md, runs the agent.beforeTurn and tool.beforeCall hooks, and
// calls the llm.provider until the work is done.
//
// Its manifest also contributes the two agents the app starts with, Coding and
// Chat. They are only data; see contracts.Agent.
package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"github.com/thinagent-project/thinagent/pkg/agentkit"
	"github.com/thinagent-project/thinagent/pkg/contracts"
	"github.com/thinagent-project/thinagent/pkg/rpc"
	"github.com/thinagent-project/thinagent/pkg/sdk"
)

// fallback is used when a run names no agent.
var fallback = contracts.Agent{
	ID:     "default",
	Name:   "Assistant",
	Prompt: "You are a helpful, concise assistant.",
	Tools:  []string{"*"},
}

var streams agentkit.Streams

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
		return run(ctx, host, req)
	default:
		return nil, &rpc.Error{Code: -32601, Message: "unknown method: " + method}
	}
}

// now is replaced in tests.
var now = time.Now

func today() string { return now().Format("Monday, 2 January 2006") }

// systemPrompt is a chat's first prompt: the agent's own prompt, whose words
// count as instructions, the project with its instruction files, and the date.
func systemPrompt(ag *contracts.Agent, hasTools bool, proj *contracts.Project, instr []agentkit.Instructions) string {
	parts := []string{strings.TrimSpace(ag.Prompt)}
	if hasTools {
		parts = append(parts, agentkit.SourceRules)
	}
	parts = append(parts, agentkit.ProjectPrompt(proj, instr), "Today's date: "+today()+".")
	kept := parts[:0]
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, "\n\n")
}

// promptAgent says what the frozen system prompt was built for.
type promptAgent struct {
	Key  string `json:"key"` // agent id and a hash of its prompt and tools
	Date string `json:"date"`
}

func promptKey(ag *contracts.Agent) string {
	sum := sha256.Sum256([]byte(ag.Prompt + "\x00" + strings.Join(ag.Tools, "\x00")))
	return ag.ID + ":" + hex.EncodeToString(sum[:8])
}

func readPromptAgent(sess contracts.Session) (promptAgent, bool) {
	var p promptAgent
	b, _ := json.Marshal(sess.Meta[contracts.SessionMetaPromptAgent])
	_ = json.Unmarshal(b, &p)
	return p, p.Key != ""
}

func run(ctx context.Context, host *sdk.Host, req contracts.RunRequest) (any, error) {
	sess := req.Session
	ag := req.Agent
	if ag == nil {
		ag = &fallback
	}
	loop := &agentkit.Loop{
		Host:     host,
		Streams:  &streams,
		Req:      req,
		Provider: ag.Provider,
		Model:    ag.Model,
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
	window := agentkit.ContextLength(ctx, host, ag.Provider, ag.Model, cs.ContextWindow)
	if isCommand || agentkit.ShouldCompact(sess, window, cs.AutoPercent) {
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

	loop.Tools = agentkit.DiscoverTools(ctx, host, ag)
	msgs := prompt(ctx, host, req.Project, ag, loop.Tools, &sess)

	loop.BeforeToolCall = agentkit.ToolHook(host, loop) // plugins may block or approve a call
	loop.AfterStep = agentkit.StepHook(host, loop)      // plugins may steer the run or end it
	// A long run can fill the context window before it is done, so it is compacted
	// on the way, under the same setting.
	if cs.AutoPercent > 0 {
		loop.ContextLimit = window * cs.AutoPercent / 100
		loop.Recompact = func(ctx context.Context) ([]contracts.ChatMessage, error) {
			// The reply so far includes the checkpoint of a compaction above, if any.
			soFar := req.Session
			soFar.Meta = sess.Meta
			soFar.Messages = append(append([]contracts.Message(nil), req.Session.Messages...), loop.Reply())
			if _, did, err := loop.Compact(ctx, soFar, agentkit.CompactOptions{Model: cs.SummaryModel, Resume: true}); err != nil || !did {
				return nil, err
			}
			// Loop.Reply now ends with the checkpoint, as the stored reply will.
			soFar.Messages[len(soFar.Messages)-1] = loop.Reply()
			agentkit.ResetSessionMeta(ctx, host, &soFar, contracts.SessionMetaSystemPromptSnapshot, contracts.SessionMetaTailNotes)
			fresh := prompt(ctx, host, req.Project, ag, loop.Tools, &soFar)
			sess.Meta = soFar.Meta
			return fresh, nil
		}
	}
	if err := loop.Run(ctx, msgs); err != nil {
		if ctx.Err() == nil {
			loop.Finish() // what was used so far still counts
		}
		return nil, err
	}
	return loop.Finish(), nil
}

// prompt builds the messages for the model from the session, and stores in its
// meta what later turns need to build the same ones again.
func prompt(ctx context.Context, host *sdk.Host, proj *contracts.Project, ag *contracts.Agent, tools agentkit.Toolset, sess *contracts.Session) []contracts.ChatMessage {
	// Preserve KV prompt caching: freeze the system prompt on the first turn, and
	// on later turns keep it byte-for-byte identical while appending any context
	// deltas to the latest user message via "tailNote" (stored, so later turns
	// replay it identically). Switching agents, or editing this one, starts over.
	snapshot, _ := sess.Meta[contracts.SessionMetaSystemPromptSnapshot].(string)
	built, known := readPromptAgent(*sess)
	isFirstTurn := snapshot == "" || (known && built.Key != promptKey(ag))
	sysPrompt := snapshot
	instr := agentkit.LoadInstructions(proj)
	var notes []string
	if isFirstTurn {
		sysPrompt = systemPrompt(ag, len(tools.Defs) > 0, proj, instr)
		agentkit.RecordProject(ctx, host, sess, proj, instr)
	} else {
		notes = append(notes, agentkit.ProjectNote(ctx, host, sess, proj, instr))
		if known && built.Date != today() {
			notes = append(notes, "Today's date is now "+today()+".")
		}
	}
	if mark := (promptAgent{Key: promptKey(ag), Date: today()}); mark != built {
		agentkit.SetSessionMeta(ctx, host, sess, contracts.SessionMetaPromptAgent, map[string]any{"key": mark.Key, "date": mark.Date})
	}

	var hookRes contracts.HookRunResult
	_ = host.CallContext(ctx, "hook.run", contracts.HookRunRequest{
		Hook: contracts.AgentBeforeTurn,
		// A tool plugin this agent may not use should not talk about its tools.
		Skip: tools.Unused,
		Payload: contracts.BeforeTurnPayload{
			SessionID:    sess.ID,
			Project:      proj,
			SystemPrompt: sysPrompt,
			IsFirstTurn:  isFirstTurn,
			SessionMeta:  sess.Meta,
			Agent:        ag,
		},
	}, &hookRes)
	if !hookRes.Handled && hookRes.Result != nil {
		if isFirstTurn {
			if sp, ok := hookRes.Result["systemPrompt"].(string); ok && sp != "" {
				sysPrompt = sp
			}
		}
		if tn, ok := hookRes.Result["tailNote"].(string); ok {
			notes = append(notes, strings.TrimSpace(tn))
		}
	}

	if isFirstTurn && sess.ID != "" {
		agentkit.SetSessionMeta(ctx, host, sess, contracts.SessionMetaSystemPromptSnapshot, sysPrompt)
	}
	if u := agentkit.LastUser(*sess); u != nil {
		agentkit.SetTailNote(ctx, host, sess, u.ID, joinNotes(notes))
	}
	return agentkit.History(*sess, sysPrompt)
}

func joinNotes(notes []string) string {
	kept := notes[:0]
	for _, n := range notes {
		if n != "" {
			kept = append(kept, n)
		}
	}
	return strings.Join(kept, "\n\n")
}
