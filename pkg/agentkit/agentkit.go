// Package agentkit is for writing agent engines (agent.runner plugins) in Go:
// rebuilding chat history from a session, discovering and calling tools, and
// running the stream-LLM / call-tools loop while streaming message parts back to
// core. The built-in engine, core/agent, is written with it.
package agentkit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/thinagent-project/thinagent/pkg/contracts"
	"github.com/thinagent-project/thinagent/pkg/sdk"
)

// ---- Sub-streams ----

// Streams routes the stream.event notifications of streams a runner opened
// with service.stream (for example llm.complete) to their handlers.
type Streams struct {
	m   sync.Map // id -> func(json.RawMessage)
	seq atomic.Int64
}

// Open registers fn for a new stream id. Call close when the stream ends.
func (s *Streams) Open(prefix string, fn func(json.RawMessage)) (id string, close func()) {
	id = fmt.Sprintf("%s-%d", prefix, s.seq.Add(1))
	s.m.Store(id, fn)
	return id, func() { s.m.Delete(id) }
}

// Handle dispatches a stream.event notification. A runner calls it from its
// handler for the "stream.event" method.
func (s *Streams) Handle(params json.RawMessage) {
	var ev struct {
		StreamID string          `json:"streamId"`
		Payload  json.RawMessage `json:"payload"`
	}
	if json.Unmarshal(params, &ev) != nil || ev.StreamID == "" {
		return
	}
	if fn, ok := s.m.Load(ev.StreamID); ok {
		fn.(func(json.RawMessage))(ev.Payload)
	}
}

// ---- History ----

// MaxHistoryToolOutput caps a past tool result replayed into the prompt.
const MaxHistoryToolOutput = 12 * 1024

// interruptedNote follows a reply that ended with the app.
const interruptedNote = "The app closed or crashed while you were working on this reply, so it ends here. Anything not shown above did not reach you; check before relying on it."

// failedNote follows a reply that ended with an error after it had begun.
const failedNote = "Your reply ended here because of an error, so it may be incomplete: "

// History rebuilds OpenAI-format messages from a session: the system prompt,
// then each user message and each assistant message with its interleaved text,
// tool calls, and tool results. Tool calls made by any runner are replayed, so a
// session can move between runners.
//
// History starts at the session's last checkpoint (see WindowOf): its summary is
// appended to the system prompt, and only the messages after it follow. Tail
// notes stored in the session meta are appended to their user messages again,
// so the prompt stays byte-identical from turn to turn.
func History(sess contracts.Session, systemPrompt string) []contracts.ChatMessage {
	w := WindowOf(sess)
	notes := TailNotes(sess)
	out := []contracts.ChatMessage{{Role: "system", Content: WithSummary(systemPrompt, w.Summary)}}
	for _, m := range w.Messages {
		if m.Role == "user" {
			text := m.Text
			if text == "" {
				text = joinTextParts(m.Parts)
			}
			if note := notes[m.ID]; note != "" && strings.TrimSpace(text) != "" {
				text += "\n\n" + note
			}
			if strings.TrimSpace(text) != "" {
				out = append(out, contracts.ChatMessage{Role: "user", Content: text})
			}
			continue
		}
		if m.Role != "assistant" {
			continue
		}
		if len(m.Parts) == 0 && strings.TrimSpace(m.Text) != "" {
			out = append(out, contracts.ChatMessage{Role: "assistant", Content: m.Text})
		}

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
				if len(output) > MaxHistoryToolOutput {
					output = output[:MaxHistoryToolOutput] + "\n... [truncated in history]"
				}
				curCalls = append(curCalls, contracts.ToolCall{
					ID:       callID,
					Type:     "function",
					Function: contracts.ToolCallFunction{Name: d.Name, Arguments: args},
				})
				curResults = append(curResults, contracts.ChatMessage{Role: "tool", ToolCallID: callID, Content: output})
			case contracts.PartNotice:
				if note, _ := p.Data["agentNote"].(string); note != "" {
					flush()
					out = append(out, appMessage(note))
				}
			}
		}
		flush()
		if m.Status == contracts.StatusInterrupted {
			out = append(out, appMessage(interruptedNote))
		} else if m.Status == contracts.StatusError && len(m.Parts) > 0 {
			out = append(out, appMessage(failedNote+m.Error))
		}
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

// ---- Tools ----

// Toolset is the tools a runner offers the model, and which plugin owns each.
type Toolset struct {
	Defs   []contracts.ToolDef
	owners map[string]string // tool name -> plugin id
	// Unused lists the tool plugins none of whose tools the agent may use.
	Unused []string
}

// Owner returns the plugin that provides the named tool.
func (t Toolset) Owner(name string) string { return t.owners[name] }

// DiscoverTools lists the tools of every running tools.provider that agent may
// use (nil allows all). When two providers offer the same name, the first wins
// (defaults first, then by id).
func DiscoverTools(ctx context.Context, host *sdk.Host, agent *contracts.Agent) Toolset {
	ts := Toolset{owners: map[string]string{}}
	var providers []struct {
		PluginID string   `json:"pluginId"`
		Replaces []string `json:"replaces"`
	}
	if err := host.CallContext(ctx, "service.list", map[string]string{"interface": contracts.ToolsProvider}, &providers); err != nil {
		return ts
	}
	for _, p := range providers {
		var res contracts.ToolsListResult
		if err := host.CallContext(ctx, "service.call", map[string]any{
			"pluginId": p.PluginID,
			"method":   "tools.list",
			"params":   map[string]any{},
		}, &res); err != nil {
			continue
		}
		used := false
		for _, t := range res.Tools {
			name := t.Function.Name
			if name == "" || !agent.AllowsTool(p.PluginID, p.Replaces, name) {
				continue
			}
			used = true
			if _, exists := ts.owners[name]; !exists {
				ts.owners[name] = p.PluginID
				ts.Defs = append(ts.Defs, t)
			}
		}
		if !used {
			ts.Unused = append(ts.Unused, p.PluginID)
		}
	}
	return ts
}

// Call runs a tool on the plugin that owns it. Failures come back as an error result.
func (t Toolset) Call(ctx context.Context, host *sdk.Host, req contracts.ToolCallRequest) contracts.ToolCallResult {
	owner := t.owners[req.Name]
	if owner == "" {
		return contracts.ToolCallResult{Output: "Unknown tool: " + req.Name, IsError: true}
	}
	var res contracts.ToolCallResult
	if err := host.CallContext(ctx, "service.call", map[string]any{
		"pluginId": owner,
		"method":   "tools.call",
		"params":   req,
	}, &res); err != nil {
		return contracts.ToolCallResult{Output: "Tool error: " + err.Error(), IsError: true}
	}
	return res
}

// ---- The loop ----

// Loop is one agent.run: it streams parts to core on the run's stream and
// accumulates usage for the final meta.
type Loop struct {
	Host    *sdk.Host
	Streams *Streams
	Req     contracts.RunRequest

	// Provider and Model choose the llm.provider plugin and its model. Empty uses
	// the selected provider and its current model.
	Provider, Model string
	// Tools are offered to the model and called on its behalf.
	Tools Toolset
	// BeforeToolCall may replace a tool call or adjust its request; see
	// ToolHook. Return handled=true to skip calling the tool.
	BeforeToolCall func(ctx context.Context, req *contracts.ToolCallRequest) (contracts.ToolCallResult, bool)
	// AfterStep runs after each step's tool calls; see StepHook. note is passed to
	// the agent before it goes on; a non-empty stop ends the run.
	AfterStep func(ctx context.Context, step int) (note, stop string)
	// Compaction keeps a long run within the model's context window: once
	// ContextLimit tokens are used, Recompact returns the messages to go on with.
	// See Loop.Compact and Loop.Reply. 0 or nil never compacts.
	ContextLimit int
	Recompact    func(ctx context.Context) ([]contracts.ChatMessage, error)

	mu    sync.Mutex
	reply contracts.Message // the parts emitted so far

	calls       []contracts.StepCall // the latest finished tool calls
	step        int                  // model calls of the main loop so far
	nextCompact int                  // the first step after which compacting is worth trying
	parts       int
	usage       contracts.Usage
	model       string
	steps       int
	contextUsed int    // prompt tokens of the last main-loop LLM call
	upstream    string // upstream server of the last LLM call, if reported
}

// ProjectRoot returns the run's project folder, or "".
func (l *Loop) ProjectRoot() string {
	if l.Req.Project == nil {
		return ""
	}
	return l.Req.Project.RootPath
}

func (l *Loop) emit(c contracts.RunChunk) {
	l.record(c)
	_ = l.Host.EmitStream(l.Req.StreamID, c)
}

// record applies a chunk to the loop's own copy of the reply.
func (l *Loop) record(c contracts.RunChunk) {
	l.mu.Lock()
	defer l.mu.Unlock()
	find := func(id string) *contracts.Part {
		for i := len(l.reply.Parts) - 1; i >= 0; i-- {
			if l.reply.Parts[i].ID == id {
				return &l.reply.Parts[i]
			}
		}
		return nil
	}
	switch c.Type {
	case contracts.ChunkPartAdded:
		if c.Part != nil {
			l.reply.Parts = append(l.reply.Parts, *c.Part)
		}
	case contracts.ChunkPartDelta:
		if p := find(c.PartID); p != nil {
			p.Text += c.Delta
		}
	case contracts.ChunkPartUpdated:
		if c.Part != nil {
			if p := find(c.Part.ID); p != nil {
				*p = *c.Part
			}
		}
	}
}

// Reply returns the assistant message as streamed so far.
func (l *Loop) Reply() contracts.Message {
	l.mu.Lock()
	defer l.mu.Unlock()
	return contracts.Message{ID: "current-reply", Role: "assistant", Parts: append([]contracts.Part(nil), l.reply.Parts...)}
}

func (l *Loop) nextPartID() string {
	l.parts++
	return fmt.Sprintf("%s-p%d", l.Req.StreamID, l.parts)
}

// Run calls the selected llm.provider with msgs, executes the tool calls it
// asks for, and repeats until the model answers without tools. There is no limit
// on the number of steps: AfterStep decides when a run should not go on. Text and
// reasoning stream into parts as they arrive.
func (l *Loop) Run(ctx context.Context, msgs []contracts.ChatMessage) error {
	for {
		var (
			resp contracts.CompleteResult
			err  error
		)
		resp, msgs, err = l.answer(ctx, msgs)
		if err != nil {
			return err
		}
		if len(resp.ToolCalls) == 0 {
			return nil
		}
		answered := len(msgs)
		msgs = append(msgs, contracts.ChatMessage{Role: "assistant", Content: resp.Content, ToolCalls: resp.ToolCalls})
		for _, tc := range resp.ToolCalls {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			started := time.Now()
			out := l.callTool(ctx, tc)
			l.recordCall(tc, out, time.Since(started))
			msgs = append(msgs, contracts.ChatMessage{Role: "tool", ToolCallID: tc.ID, Content: out.Output})
		}

		if l.AfterStep != nil {
			note, stop := l.AfterStep(ctx, l.step)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if stop != "" {
				return l.wrapUp(ctx, msgs, stop)
			}
			if note != "" {
				l.tell("Agent redirected", contracts.NoticeDone, note, note)
				msgs = append(msgs, appMessage(note))
			}
		}

		if msgs, err = l.fit(ctx, msgs, answered); err != nil {
			return err
		}
	}
}

// fit compacts the run when its next request would pass ContextLimit. from is the
// index of the first message added since the last model call.
func (l *Loop) fit(ctx context.Context, msgs []contracts.ChatMessage, from int) ([]contracts.ChatMessage, error) {
	if l.Recompact == nil || l.ContextLimit <= 0 || l.step < l.nextCompact || l.contextAfter(msgs, from) < l.ContextLimit {
		return msgs, nil
	}
	// Not again right away: a failure, or a prompt that is large by itself, would
	// otherwise compact after every step.
	l.nextCompact = l.step + 5
	fresh, err := l.Recompact(ctx)
	if ctx.Err() != nil {
		return msgs, ctx.Err()
	}
	if err == nil && len(fresh) > 0 {
		msgs = fresh
	}
	return msgs, nil
}

// maxCutOffs is how many cut-off answers in a row are continued. A model that is
// still not done by then is most likely repeating itself.
const maxCutOffs = 5

// answer calls the model until it completes an answer: one that is cut off is
// continued from where it stopped. It returns msgs with what was added for that.
func (l *Loop) answer(ctx context.Context, msgs []contracts.ChatMessage) (contracts.CompleteResult, []contracts.ChatMessage, error) {
	for n := 1; ; n++ {
		resp, err := l.modelCall(ctx, msgs)
		if err != nil || resp.CutOff == "" {
			return resp, msgs, err
		}
		why, title := resp.CutOffDetail, "Connection problem"
		switch resp.CutOff {
		case contracts.CutOffFilter:
			return resp, msgs, errors.New("response incomplete: stopped by the provider's content filter")
		case contracts.CutOffLength:
			why, title = "the model's output limit was reached", "Output limit reached"
		default:
			if why == "" {
				why = "the model provider failed"
			}
		}
		if n > maxCutOffs {
			return resp, msgs, fmt.Errorf("response incomplete: cut off %d times in a row, last because %s", n, why)
		}

		note := "Your last answer was cut off: " + why + "."
		if resp.Content != "" {
			note += " The user has what you wrote so far. Continue exactly where it stops, without repeating it or commenting on the cut."
		} else {
			note += " None of it reached the user. Answer again."
		}
		if len(resp.ToolCalls) > 0 {
			note += " The tool calls in it were not run. Make them again."
		}
		if resp.CutOff == contracts.CutOffLength {
			note += " Keep to the limit: think briefly, and split large tool calls, such as writing a long file, into several smaller ones."
		}
		l.tell(title+", response continued", contracts.NoticeDone, why, note)
		from := len(msgs)
		if resp.Content != "" {
			msgs = append(msgs, contracts.ChatMessage{Role: "assistant", Content: resp.Content})
		}
		msgs = append(msgs, appMessage(note))
		if msgs, err = l.fit(ctx, msgs, from); err != nil {
			return resp, msgs, err
		}
		if resp.CutOff == contracts.CutOffError { // it may need a moment
			select {
			case <-ctx.Done():
				return resp, msgs, ctx.Err()
			case <-time.After(time.Duration(n) * time.Second):
			}
		}
	}
}

// modelCall is one step's model call, counted in the run's totals.
func (l *Loop) modelCall(ctx context.Context, msgs []contracts.ChatMessage) (contracts.CompleteResult, error) {
	if ctx.Err() != nil {
		return contracts.CompleteResult{}, ctx.Err()
	}
	l.step++
	l.steps++
	resp, err := l.complete(ctx, msgs)
	if err != nil {
		return resp, err
	}
	if resp.Model != "" {
		l.model = resp.Model
	}
	if resp.Upstream != "" {
		l.upstream = resp.Upstream
	}
	if resp.Usage != nil {
		l.usage.Add(resp.Usage)
		if pt, ok := resp.Usage["prompt_tokens"].(float64); ok && pt > 0 {
			l.contextUsed = int(pt)
		}
	}
	return resp, nil
}

// wrapUp ends a run early: the agent is told why and gets one last call to report
// to the user. Tools stay in the request, so the provider's prompt cache still
// applies, but calls to them are not made.
func (l *Loop) wrapUp(ctx context.Context, msgs []contracts.ChatMessage, reason string) error {
	note := "The app has ended this run: " + reason + " Do not call any more tools. Tell the user what you finished, what is unfinished, what got in the way, and what you suggest next."
	l.tell("Run stopped", contracts.NoticeError, reason, note)
	_, _, err := l.answer(ctx, append(msgs, appMessage(note)))
	return err
}

// tell adds a notice for the user that also carries a message to the agent.
func (l *Loop) tell(title, status, detail, note string) {
	data := contracts.NoticeData{Title: title, Status: status, AgentNote: note}
	l.emit(contracts.RunChunk{Type: contracts.ChunkPartAdded, Part: &contracts.Part{ID: l.nextPartID(), Type: contracts.PartNotice, Text: detail, Data: data.Map()}})
}

// appMessage is a message from the app to the agent; SourceRules explains the mark.
func appMessage(note string) contracts.ChatMessage {
	return contracts.ChatMessage{Role: "user", Content: appMark + "\n" + note}
}

// contextAfter estimates the tokens the next request will use: what the last one
// used, plus the messages added since (from index `from`), at 4 characters each.
func (l *Loop) contextAfter(msgs []contracts.ChatMessage, from int) int {
	if l.contextUsed == 0 {
		from = 0 // the provider does not report usage
	}
	chars := 0
	for _, m := range msgs[from:] {
		if s, ok := m.Content.(string); ok {
			chars += len(s)
		}
		for _, tc := range m.ToolCalls {
			chars += len(tc.Function.Arguments)
		}
	}
	return l.contextUsed + chars/4
}

// complete streams one llm.complete call into text and reasoning parts.
func (l *Loop) complete(ctx context.Context, msgs []contracts.ChatMessage) (contracts.CompleteResult, error) {
	var (
		mu       sync.Mutex
		reasonID string
		textID   string
	)
	subID, closeStream := l.Streams.Open("llm", func(raw json.RawMessage) {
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
			*id = l.nextPartID()
			l.emit(contracts.RunChunk{Type: contracts.ChunkPartAdded, Part: &contracts.Part{ID: *id, Type: partType}})
		}
		l.emit(contracts.RunChunk{Type: contracts.ChunkPartDelta, PartID: *id, Delta: chunk.Delta})
	})
	defer closeStream()

	var resp contracts.CompleteResult
	err := l.Host.CallContext(ctx, "service.stream", map[string]any{
		"interface": contracts.LLMProvider,
		"pluginId":  l.Provider,
		"method":    "llm.complete",
		"streamId":  subID,
		"params":    contracts.CompleteRequest{StreamID: subID, Model: l.Model, Messages: msgs, Tools: l.Tools.Defs, SessionID: l.Req.Session.ID},
	}, &resp)
	return resp, err
}

// callTool shows a running tool card, runs the call, and updates the card.
func (l *Loop) callTool(ctx context.Context, tc contracts.ToolCall) contracts.ToolCallResult {
	partID := l.nextPartID()
	data := contracts.ToolCallData{
		CallID:    tc.ID,
		Name:      tc.Function.Name,
		Arguments: tc.Function.Arguments,
		Status:    contracts.ToolRunning,
	}
	l.emit(contracts.RunChunk{Type: contracts.ChunkPartAdded, Part: &contracts.Part{ID: partID, Type: contracts.PartToolCall, Data: data.Map()}})

	req := contracts.ToolCallRequest{
		Name:        tc.Function.Name,
		Arguments:   tc.Function.Arguments,
		ProjectRoot: l.ProjectRoot(),
	}
	if l.Req.Project != nil {
		req.ProjectID = l.Req.Project.ID
		req.ProjectFolders = l.Req.Project.Folders
	}
	var res contracts.ToolCallResult
	handled := false
	if l.BeforeToolCall != nil {
		res, handled = l.BeforeToolCall(ctx, &req)
	}
	if !handled {
		res = l.Tools.Call(ctx, l.Host, req)
	}

	data.Status = contracts.ToolDone
	if res.IsError {
		data.Status = contracts.ToolError
	}
	data.Output = res.Output
	l.emit(contracts.RunChunk{Type: contracts.ChunkPartUpdated, Part: &contracts.Part{ID: partID, Type: contracts.PartToolCall, Data: data.Map()}})
	return res
}

// Say adds a plain text part to the reply.
func (l *Loop) Say(text string) {
	l.emit(contracts.RunChunk{Type: contracts.ChunkPartAdded, Part: &contracts.Part{ID: l.nextPartID(), Type: contracts.PartText, Text: text}})
}

// Notice adds a system notice to the reply (see contracts.PartNotice).
func (l *Loop) Notice(title, status string) {
	data := contracts.NoticeData{Title: title, Status: status}
	l.emit(contracts.RunChunk{Type: contracts.ChunkPartAdded, Part: &contracts.Part{ID: l.nextPartID(), Type: contracts.PartNotice, Data: data.Map()}})
}

// Finish emits the run's model, usage, and step count as message meta and
// returns the agent.run result.
func (l *Loop) Finish() contracts.RunResult {
	if l.model != "" {
		l.emit(contracts.RunChunk{Type: contracts.ChunkMeta, Key: contracts.MetaModel, Value: l.model})
	}
	if !l.usage.IsZero() {
		l.emit(contracts.RunChunk{Type: contracts.ChunkMeta, Key: contracts.MetaUsage, Value: l.usage})
	}
	if l.contextUsed > 0 {
		l.emit(contracts.RunChunk{Type: contracts.ChunkMeta, Key: contracts.MetaContextTokens, Value: l.contextUsed})
	}
	if l.upstream != "" {
		l.emit(contracts.RunChunk{Type: contracts.ChunkMeta, Key: contracts.MetaUpstream, Value: l.upstream})
	}
	l.emit(contracts.RunChunk{Type: contracts.ChunkMeta, Key: contracts.MetaSteps, Value: l.steps})
	return contracts.RunResult{OK: true, Model: l.model, Steps: l.steps}
}

// ---- Settings ----

// SettingString reads one of the runner's own settings, or def when unset or blank.
func SettingString(host *sdk.Host, key, def string) string {
	var v any
	if err := host.Call("settings.get", map[string]string{"key": key}, &v); err == nil {
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return def
}

// SettingInt reads a numeric setting, or def when unset or below min.
func SettingInt(host *sdk.Host, key string, def, min int) int {
	var v any
	if err := host.Call("settings.get", map[string]string{"key": key}, &v); err == nil {
		if f, ok := v.(float64); ok && int(f) >= min {
			return int(f)
		}
	}
	return def
}
