// Package contracts holds the wire types of the interfaces that plugins and core
// use to talk to each other. Each type documents the interface it belongs to and
// which side writes it. The reference for every interface (methods, cardinality,
// definer) is the "Interfaces" section of docs/ARCHITECTURE.md.
//
// These are plain JSON shapes: any language can speak them. Go plugins import this
// package so that both sides of an interface compile against the same definition.
package contracts

// Interface names. A plugin declares them in its manifest under
// defines / provides / consumes.
const (
	// Defined by core.
	AgentRunner      = "agent.runner"    // service, one: agent.run
	ChatBeforeSend   = "chat.beforeSend" // hook, run by core before commands and the runner
	EventRunStarted  = "run.started"     // event
	EventPartAdded   = "part.added"      // event
	EventPartDelta   = "part.delta"      // event
	EventPartUpdated = "part.updated"    // event
	EventRunFinished = "run.finished"    // event

	// Defined by core.agent-contracts.
	LLMProvider     = "llm.provider"     // service, one: llm.complete, models.list, models.current, models.select
	ToolsProvider   = "tools.provider"   // service, many: tools.list, tools.call
	AgentBeforeTurn = "agent.beforeTurn" // hook, run by an agent runner
	ToolBeforeCall  = "tool.beforeCall"  // hook, run by an agent runner
)

// Version of each interface described in this package.
const (
	AgentRunnerVersion     = 1
	ChatBeforeSendVersion  = 1
	RunEventsVersion       = 1
	LLMProviderVersion     = 2
	ToolsProviderVersion   = 1
	AgentBeforeTurnVersion = 1
	ToolBeforeCallVersion  = 1
)
