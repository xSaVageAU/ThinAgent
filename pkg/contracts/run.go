package contracts

import "encoding/json"

// ---- agent.runner (defined by core) ----

// Part types core renders itself. Plugin-specific part types use
// "plugin:<id>/<kind>" and need a plugin renderer.
const (
	PartText      = "text"
	PartReasoning = "reasoning"
	PartToolCall  = "tool_call"
	// PartNotice is a system notice about the conversation rather than part of
	// it (for example "Conversation compacted"): a slim row with a title and an
	// optional detail (the part's text, Markdown) hidden until expanded.
	PartNotice = "notice"
)

// Notice statuses.
const (
	NoticeRunning = "running"
	NoticeDone    = "done"
	NoticeError   = "error"
)

// NoticeData is the Data of a "notice" part. A notice may carry more data
// (a checkpoint, for example); core reads only these fields.
type NoticeData struct {
	Title       string `json:"title"`
	Status      string `json:"status,omitempty"`      // NoticeRunning | NoticeDone | NoticeError
	DetailLabel string `json:"detailLabel,omitempty"` // toggle text for the detail, e.g. "Show summary"
	// AgentNote is a message from the app to the agent, given at this point of the
	// reply. History rebuilds repeat it there, so the agent knows what happened.
	AgentNote string `json:"agentNote,omitempty"`
}

// Part is one typed piece of a message.
type Part struct {
	ID   string         `json:"id"`
	Type string         `json:"type"`
	Text string         `json:"text,omitempty"`
	Data map[string]any `json:"data,omitempty"`
}

// StatusInterrupted is the Status of a reply that ended because the app closed or
// crashed. What it had done until then is kept.
const StatusInterrupted = "interrupted"

// StatusError is the Status of a reply that ended with an error; see Message.Error.
const StatusError = "error"

// Message is a stored chat message, as core sends it to a runner.
type Message struct {
	ID     string         `json:"id"`
	Role   string         `json:"role"` // "user" | "assistant"
	Parts  []Part         `json:"parts"`
	Text   string         `json:"text,omitempty"` // concatenated text parts
	At     int64          `json:"at"`             // unix milliseconds
	Source string         `json:"source,omitempty"`
	Status string         `json:"status,omitempty"`
	Error  string         `json:"error,omitempty"`
	Meta   map[string]any `json:"meta,omitempty"`
}

// Session is a chat session, as core sends it to a runner. The last message is
// the user's new turn; the assistant message being produced is not included.
type Session struct {
	ID        string         `json:"id"`
	ProjectID string         `json:"projectId,omitempty"`
	Title     string         `json:"title"`
	Messages  []Message      `json:"messages"`
	CreatedAt int64          `json:"createdAt"`
	UpdatedAt int64          `json:"updatedAt"`
	Meta      map[string]any `json:"meta,omitempty"`
}

// Project is a workspace: a main folder and optionally more folders.
type Project struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	RootPath string   `json:"rootPath"`          // main folder: commands start here
	Folders  []string `json:"folders,omitempty"` // other folders
}

// AllFolders lists the project's folders, the main one first.
func (p *Project) AllFolders() []string {
	if p == nil || p.RootPath == "" {
		return nil
	}
	return append([]string{p.RootPath}, p.Folders...)
}

// RunRequest is the params of agent.run. The runner streams RunChunk payloads
// with stream.event on StreamID and returns when the run is finished.
type RunRequest struct {
	StreamID string   `json:"streamId"`
	Session  Session  `json:"session"`
	Project  *Project `json:"project,omitempty"`
	// Agent is what the user picked: a prompt, a model, tools. An engine should
	// follow it; nil means use the engine's own defaults.
	Agent *Agent `json:"agent,omitempty"`
}

// RunResult is the result of agent.run. Core ignores it apart from the error.
type RunResult struct {
	OK    bool   `json:"ok"`
	Model string `json:"model,omitempty"`
	Steps int    `json:"steps,omitempty"`
}

// RunChunk types.
const (
	ChunkPartAdded   = "part.added"   // Part
	ChunkPartDelta   = "part.delta"   // PartID, Delta: appended to the part's text
	ChunkPartUpdated = "part.updated" // Part: replaces the part with the same id
	ChunkMeta        = "meta"         // Key, Value: stored on the assistant message's meta
)

// RunChunk is one stream.event payload from a runner to core.
type RunChunk struct {
	Type   string `json:"type"`
	Part   *Part  `json:"part,omitempty"`
	PartID string `json:"partId,omitempty"`
	Delta  string `json:"delta,omitempty"`
	Key    string `json:"key,omitempty"`
	Value  any    `json:"value,omitempty"`
}

// ---- tool_call part data (rendered by core) ----

// Tool call statuses.
const (
	ToolRunning = "running"
	ToolDone    = "done"
	ToolError   = "error"
)

// ToolCallData is the Data of a "tool_call" part. Core's tool card renders it;
// a runner reads it back to rebuild history.
type ToolCallData struct {
	CallID    string `json:"callId"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"` // JSON-encoded arguments, as the model produced them
	Status    string `json:"status"`    // ToolRunning | ToolDone | ToolError
	Output    string `json:"output,omitempty"`
}

// Map converts d to the generic form stored in Part.Data.
func (d ToolCallData) Map() map[string]any {
	return toMap(d)
}

// ParseToolCallData reads a tool_call part's Data. Missing fields stay empty.
func ParseToolCallData(data map[string]any) ToolCallData {
	var d ToolCallData
	fromMap(data, &d)
	return d
}

// ---- assistant message meta (written by a runner, read by UI plugins) ----

// Message meta keys a runner sets with ChunkMeta. Core itself writes "durationMs".
const (
	MetaModel      = "model"      // string: model id that produced the reply
	MetaUsage      = "usage"      // Usage
	MetaSteps      = "steps"      // number: LLM calls in this run
	MetaDurationMs = "durationMs" // number, written by core
	// MetaContextTokens is the prompt size of the run's last LLM call: how full
	// the context window was. Usage sums every call, so it overstates this.
	MetaContextTokens = "contextTokens"
	// MetaUpstream is the upstream server that answered the run's last LLM
	// call, when the provider reports it (CompleteResult.Upstream).
	MetaUpstream = "upstream"
)

// ---- Context checkpoints (written and read by runners) ----

// CheckpointData is the Data of a "notice" part that compacts a conversation:
// the part's text shows the summary, and runners rebuilding history start from
// the last checkpoint. Messages before it stay stored and rendered.
//
// History after a checkpoint in assistant message C (reply to user message U):
// the summary, then the messages from KeepFrom (or U when empty) up to C,
// without U when Command is true (a "/compact" request), then the parts of C
// after the checkpoint part, then everything after C.
type CheckpointData struct {
	Checkpoint bool   `json:"checkpoint"`
	Summary    string `json:"summary"`
	KeepFrom   string `json:"keepFrom,omitempty"` // id of the first message kept verbatim
	Command    bool   `json:"command,omitempty"`  // U was a /compact request, not a turn
	// Resume is set when the reply was compacted while the agent was working on
	// it: the summary also covers the part of C before the checkpoint.
	Resume bool `json:"resume,omitempty"`
}

// Map converts d to the generic form stored in Part.Data.
func (d CheckpointData) Map() map[string]any { return toMap(d) }

// ParseCheckpointData reads a part's Data; ok is false when it is not a checkpoint.
func ParseCheckpointData(data map[string]any) (d CheckpointData, ok bool) {
	if data == nil {
		return d, false
	}
	if v, _ := data["checkpoint"].(bool); !v {
		return d, false
	}
	fromMap(data, &d)
	return d, true
}

// Usage is the token and cost total of one run, summed over its LLM calls.
// Fields that are zero were not reported by the provider.
type Usage struct {
	PromptTokens         float64 `json:"prompt_tokens,omitempty"`
	CompletionTokens     float64 `json:"completion_tokens,omitempty"`
	TotalTokens          float64 `json:"total_tokens,omitempty"`
	Cost                 float64 `json:"cost,omitempty"` // USD
	CachedTokens         float64 `json:"cached_tokens,omitempty"`
	CacheWriteTokens     float64 `json:"cache_write_tokens,omitempty"`
	CacheReadInputTokens float64 `json:"cache_read_input_tokens,omitempty"`
}

// IsZero reports whether no field is set.
func (u Usage) IsZero() bool { return u == Usage{} }

// Add accumulates an OpenAI-style usage object as returned by llm.complete
// (with cached tokens under prompt_tokens_details).
func (u *Usage) Add(raw map[string]any) {
	num := func(m map[string]any, k string) float64 {
		v, _ := m[k].(float64)
		return v
	}
	u.PromptTokens += num(raw, "prompt_tokens")
	u.CompletionTokens += num(raw, "completion_tokens")
	u.TotalTokens += num(raw, "total_tokens")
	u.Cost += num(raw, "cost")
	u.CacheReadInputTokens += num(raw, "cache_read_input_tokens")
	if det, ok := raw["prompt_tokens_details"].(map[string]any); ok {
		u.CachedTokens += num(det, "cached_tokens")
		u.CacheWriteTokens += num(det, "cache_write_tokens")
	}
}

func toMap(v any) map[string]any {
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return m
}

func fromMap(m map[string]any, dst any) {
	b, err := json.Marshal(m)
	if err != nil {
		return
	}
	_ = json.Unmarshal(b, dst)
}

// ---- Starting runs (core) ----

// StartRunOptions are the optional settings of a run. They are stored in the
// session's meta and apply to later runs of the session too.
type StartRunOptions struct {
	// Agent is the id of the agent to use from now on. nil keeps the session's
	// agent; "" goes back to the default agent.
	Agent *string `json:"agent,omitempty"`
	// Owner is the plugin id that owns the session. The default chat shell leaves
	// owned sessions out of Chats and Projects; the owner shows them itself.
	Owner string `json:"owner,omitempty"`
	// OwnerLabel is a short display name for where the session came from
	// ("Claude Code"), for views that list owned sessions.
	OwnerLabel string `json:"ownerLabel,omitempty"`
}

// StartRunRequest is the params of the operation chat.startRun. Owned makes the
// calling plugin the session's owner; a plugin cannot name another owner.
type StartRunRequest struct {
	SessionID  string  `json:"sessionId,omitempty"` // empty: new session
	ProjectID  string  `json:"projectId,omitempty"`
	Text       string  `json:"text"`
	Agent      *string `json:"agent,omitempty"` // see StartRunOptions.Agent
	Owned      bool    `json:"owned,omitempty"`
	OwnerLabel string  `json:"ownerLabel,omitempty"`
}

// Session meta keys written by core.
const (
	SessionMetaAgent      = "agent"      // agent id; absent: the default agent
	SessionMetaOwner      = "owner"      // plugin id
	SessionMetaOwnerLabel = "ownerLabel" // display name
)

// Assistant message meta keys core sets to say who produced the reply.
const (
	MetaRunner    = "runner"    // plugin id of the engine (agent.runner)
	MetaAgent     = "agent"     // agent id
	MetaAgentName = "agentName" // the agent's name at the time
)

// Map converts d to the generic form stored in Part.Data.
func (d NoticeData) Map() map[string]any { return toMap(d) }
