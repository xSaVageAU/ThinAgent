package contracts

// ---- Hook pipelines ----
//
// Whoever runs a hook calls the host method hook.run with HookRunRequest. The host
// sends hook.run (HookRequest) to each provider in ascending priority, then id.
// A provider answers with HookResponse: Payload to change payload fields (the ones
// it leaves out stay as they were),
// Handled + Result to stop the pipeline, or {} to pass the payload on unchanged.
// A provider that fails is skipped and logged.

// HookRunRequest is the params of the host method hook.run.
type HookRunRequest struct {
	Hook    string `json:"hook"`
	Payload any    `json:"payload"`
	// Skip lists plugins whose handlers should not run this time. An engine uses
	// it for tool plugins the agent may not use, so they add nothing to its prompt.
	Skip []string `json:"skip,omitempty"`
}

// HookRunResult is the result of the host method hook.run. When Handled is false,
// Result is the payload after every provider has run.
type HookRunResult struct {
	Handled  bool           `json:"handled"`
	PluginID string         `json:"pluginId,omitempty"` // the provider that handled it
	Result   map[string]any `json:"result"`
}

// HookRequest is what a provider receives as hook.run.
type HookRequest struct {
	Hook    string         `json:"hook"`
	Payload map[string]any `json:"payload"`
}

// HookResponse is what a provider returns from hook.run.
type HookResponse struct {
	Handled bool           `json:"handled,omitempty"`
	Result  map[string]any `json:"result,omitempty"`
	Payload map[string]any `json:"payload,omitempty"`
}

// chat.beforeSend (defined and run by core) payload. Providers may rewrite Text,
// or handle the message: Result {"text": reply} is shown instead of a run.
type BeforeSendPayload struct {
	SessionID string `json:"sessionId"`
	ProjectID string `json:"projectId,omitempty"`
	Text      string `json:"text"`
}

// agent.beforeTurn (defined by core, run by a runner before each
// run) payload. Providers may change SystemPrompt (used on the first turn only,
// then frozen in session meta "systemPromptSnapshot") and set TailNote, which is
// appended to the latest user message. Handled is ignored.
type BeforeTurnPayload struct {
	SessionID    string         `json:"sessionId"`
	Project      *Project       `json:"project,omitempty"`
	SystemPrompt string         `json:"systemPrompt"`
	IsFirstTurn  bool           `json:"isFirstTurn"`
	SessionMeta  map[string]any `json:"sessionMeta,omitempty"`
	Agent        *Agent         `json:"agent,omitempty"`
	TailNote     string         `json:"tailNote,omitempty"`
}

// tool.beforeCall (defined by core, run by a runner before each
// tool call) payload. A provider that handles it replaces the call: Result is a
// ToolCallResult; an empty output means "blocked". A provider that has checked
// the call may pass the payload on with Approved set, which lets the tool act
// beyond its usual limits (ToolCallRequest.Approved).
type BeforeCallPayload struct {
	Name           string   `json:"name"`
	Arguments      string   `json:"arguments"`
	PluginID       string   `json:"pluginId,omitempty"` // the tool's provider
	ProjectRoot    string   `json:"projectRoot,omitempty"`
	ProjectFolders []string `json:"projectFolders,omitempty"`
	SessionID      string   `json:"sessionId,omitempty"`
	// Conversation is what the user and the assistant recently said, without
	// tool calls or output. Only user turns carry the user's wishes.
	Conversation []ConversationTurn `json:"conversation,omitempty"`
	Approved     bool               `json:"approved,omitempty"`
}

// agent.afterStep (defined by core, run by an engine after each step whose tool
// calls are done, before the next model call) payload. There is no limit on the
// number of steps; this hook is where a run is steered or ended. A provider may set
//   - Note, to tell the agent something before it goes on, or
//   - Stop, the reason to end the run: the agent gets one last model call, without
//     tools, to report to the user.
//
// Handled is ignored. A provider that fails is skipped, so the run goes on.
type AfterStepPayload struct {
	SessionID    string             `json:"sessionId,omitempty"`
	Step         int                `json:"step"`                   // model calls so far in this run
	Calls        []StepCall         `json:"calls"`                  // the latest tool calls, oldest first
	Notes        []StepNote         `json:"notes,omitempty"`        // earlier notes of this run
	Conversation []ConversationTurn `json:"conversation,omitempty"` // as in BeforeCallPayload
	Note         string             `json:"note,omitempty"`
	Stop         string             `json:"stop,omitempty"`
}

// StepCall is one finished tool call.
type StepCall struct {
	Step      int    `json:"step"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
	IsError   bool   `json:"isError,omitempty"`
	Output    string `json:"output,omitempty"` // the beginning only
	// OutputHash is the same for two calls with the same complete output.
	OutputHash string `json:"outputHash"`
	MS         int64  `json:"ms,omitempty"` // how long it took
}

// StepNote is a note given to the agent after a step.
type StepNote struct {
	Step int    `json:"step"`
	Text string `json:"text"`
}

// ConversationTurn is one message's text.
type ConversationTurn struct {
	Role string `json:"role"` // "user" | "assistant"
	Text string `json:"text"`
}

// SessionMetaTailNotes maps a user message id to the context note a runner
// appended to it (map[string]string), so history rebuilds replay the note and
// the prompt stays byte-identical from turn to turn.
const SessionMetaTailNotes = "tailNotes"

// SessionMetaProjectState is the session meta key where a runner records what
// it has told the model about the project (ProjectState). UIs may show it.
const SessionMetaProjectState = "projectState"

// ProjectState is the project context a session's prompt currently reflects.
type ProjectState struct {
	Folders      []string          `json:"folders,omitempty"`
	Instructions map[string]string `json:"instructions,omitempty"` // instruction file path -> content hash
}

// Map converts s to the generic form stored in session meta.
func (s ProjectState) Map() map[string]any { return toMap(s) }

// SessionMetaSystemPromptSnapshot is the session meta key a runner uses to keep
// the first turn's system prompt byte-identical across turns.
const SessionMetaSystemPromptSnapshot = "systemPromptSnapshot"

// SessionMetaPromptAgent is the session meta key where an engine records which
// agent, prompt, and date the snapshot was built for, so that switching or
// editing the agent rebuilds it.
const SessionMetaPromptAgent = "promptAgent"
