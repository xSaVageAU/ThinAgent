// Package contracts holds the wire types of the interfaces that plugins and core
// use to talk to each other. Each type documents the interface it belongs to and
// which side writes it. The reference for every interface (methods, cardinality,
// definer) is the "Interfaces" section of docs/ARCHITECTURE.md.
//
// These are plain JSON shapes: any language can speak them. Go plugins import this
// package so that both sides of an interface compile against the same definition.
package contracts

// Interface names. A plugin declares them in its manifest under
// defines / provides / consumes. Core defines these; plugins may define more.
const (
	AgentRunner      = "agent.runner"     // service, one: agent.run
	LLMProvider      = "llm.provider"     // service, one: llm.complete, models.list, models.current, models.select
	ToolsProvider    = "tools.provider"   // service, many: tools.list, tools.call
	ChatBeforeSend   = "chat.beforeSend"  // hook, run by core before commands and the agent
	AgentBeforeTurn  = "agent.beforeTurn" // hook, run by an agent engine
	ToolBeforeCall   = "tool.beforeCall"  // hook, run by an agent engine
	AgentAfterStep   = "agent.afterStep"  // hook, run by an agent engine
	EventRunStarted  = "run.started"      // event
	EventPartAdded   = "part.added"       // event
	EventPartDelta   = "part.delta"       // event
	EventPartUpdated = "part.updated"     // event
	EventRunFinished = "run.finished"     // event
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
	AgentAfterStepVersion  = 1
)
