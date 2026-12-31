package contracts

// ---- llm.provider (defined by core) ----
//
// Version 2. Methods:
//   llm.complete   CompleteRequest -> CompleteResult, streaming LLMChunk on StreamID
//   models.list    ModelsListRequest -> []ModelInfo
//   models.current {} -> CurrentModel        (the model llm.complete uses by default)
//   models.select  SelectModelRequest -> {}  (changes it; the provider stores it)
//
// Messages and tools use the OpenAI chat-completions format. The provider owns
// its model choice: llm.complete uses it unless CompleteRequest.Model is set.
// Version 1 had no models.current / models.select.

// ChatMessage is one OpenAI-format chat message.
type ChatMessage struct {
	Role       string     `json:"role"`    // system | user | assistant | tool
	Content    any        `json:"content"` // usually a string
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

// ToolCall is a function call requested by the model.
type ToolCall struct {
	ID       string           `json:"id"`
	Type     string           `json:"type"` // "function"
	Function ToolCallFunction `json:"function"`
}

type ToolCallFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"` // JSON-encoded object
}

// ToolDef is an OpenAI-format function tool definition.
type ToolDef struct {
	Type     string      `json:"type"` // "function"
	Function ToolDefFunc `json:"function"`
}

type ToolDefFunc struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Parameters  any    `json:"parameters,omitempty"` // JSON Schema
}

// CompleteRequest is the params of llm.complete.
type CompleteRequest struct {
	StreamID string        `json:"streamId"`
	Model    string        `json:"model,omitempty"`
	Messages []ChatMessage `json:"messages"`
	Tools    []ToolDef     `json:"tools,omitempty"`
	// SessionID identifies the conversation, so a provider can keep it on the
	// same upstream server and reuse its prompt cache. Optional.
	SessionID string `json:"sessionId,omitempty"`
}

// CompleteResult is the result of llm.complete.
type CompleteResult struct {
	Model     string         `json:"model"`
	Content   string         `json:"content"`
	Reasoning string         `json:"reasoning,omitempty"`
	ToolCalls []ToolCall     `json:"toolCalls,omitempty"`
	Usage     map[string]any `json:"usage,omitempty"` // OpenAI-style usage object; see Usage.Add
	// Upstream is the server that answered, for providers that route between
	// several (OpenRouter: "Wafer", "Alibaba", ...). Optional.
	Upstream string `json:"upstream,omitempty"`
	// CutOff says why the answer ended before the model was done; empty when it is
	// complete. What arrived is in the result, but a tool call may be half-written,
	// so none of a cut-off answer's may be run.
	CutOff string `json:"cutOff,omitempty"`
	// CutOffDetail describes it, e.g. the provider's error message. Optional.
	CutOffDetail string `json:"cutOffDetail,omitempty"`
}

// CompleteResult.CutOff values.
const (
	CutOffLength = "length" // the model's output limit was reached
	CutOffFilter = "filter" // a content filter ended the answer
	CutOffError  = "error"  // the provider failed, or the connection was lost
)

// LLMChunk types.
const (
	ChunkTextDelta      = "text.delta"
	ChunkReasoningDelta = "reasoning.delta"
)

// LLMChunk is one stream.event payload from llm.complete.
type LLMChunk struct {
	Type  string `json:"type"`
	Delta string `json:"delta"`
}

// models.list sort keys. A provider may ignore the sort.
const (
	SortMostPopular = "most-popular"
	SortNewest      = "newest"
	SortTopWeekly   = "top-weekly"
)

// ModelsListRequest is the params of models.list.
type ModelsListRequest struct {
	Sort    string `json:"sort,omitempty"`
	Refresh bool   `json:"refresh,omitempty"` // bypass the provider's cache
}

// ModelInfo is one row of models.list. Only ID and Name are required.
type ModelInfo struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	ContextLength    int      `json:"contextLength,omitempty"`
	Created          int64    `json:"created,omitempty"` // unix seconds
	PromptPrice      string   `json:"promptPrice,omitempty"`
	CompletionPrice  string   `json:"completionPrice,omitempty"`
	InputModalities  []string `json:"inputModalities,omitempty"`
	OutputModalities []string `json:"outputModalities,omitempty"`
	// Categories: text, image, video, speech, decisions, embeddings, rerank,
	// transcription, audio.
	Categories []string `json:"categories,omitempty"`
}

// ---- tools.provider (defined by core) ----
//
// Methods:
//   tools.list {} -> ToolsListResult
//   tools.call ToolCallRequest -> ToolCallResult
//
// Every running provider is used. When two providers offer the same tool name,
// a runner should keep the first (providers are listed defaults first, then by id).

type ToolsListResult struct {
	Tools []ToolDef `json:"tools"`
}

type ToolCallRequest struct {
	Name        string `json:"name"`
	Arguments   string `json:"arguments"`             // JSON-encoded object
	ProjectRoot string `json:"projectRoot,omitempty"` // the project's main folder
	ProjectID   string `json:"projectId,omitempty"`
	// ProjectFolders are the project's other folders, when it has any.
	ProjectFolders []string `json:"projectFolders,omitempty"`
	// Approved is set when a tool.beforeCall handler checked this exact call and
	// cleared it. A tool may then go beyond the limits it otherwise keeps to.
	Approved bool `json:"approved,omitempty"`
}

type ToolCallResult struct {
	Output  string `json:"output"`
	IsError bool   `json:"isError,omitempty"`
}

// CurrentModel is the result of models.current. Name and ContextLength may be
// empty when the provider does not know them.
type CurrentModel struct {
	ID            string `json:"id"`
	Name          string `json:"name,omitempty"`
	ContextLength int    `json:"contextLength,omitempty"` // tokens
}

// SelectModelRequest is the params of models.select.
type SelectModelRequest struct {
	ID string `json:"id"`
}
