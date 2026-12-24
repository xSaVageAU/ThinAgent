// Core plugin: the chat agent loop (provides "agent.runner").
// For general chats: its own prompt, only the tool plugins listed in its
// toolPlugins setting (read-only web tools by default), and no prompt hook. The loop
// is pkg/agentkit, shared with core.agent.
package main

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"time"

	"github.com/thinagent-project/thinagent/pkg/agentkit"
	"github.com/thinagent-project/thinagent/pkg/contracts"
	"github.com/thinagent-project/thinagent/pkg/rpc"
	"github.com/thinagent-project/thinagent/pkg/sdk"
)

const (
	// Keep in step with the systemPrompt default in plugin.json: settings.get returns only stored values.
	defaultSystemPrompt = "You are a helpful, knowledgeable assistant for questions, research, and writing. Be accurate and concise. When an answer depends on current events or specific facts you are not sure of, use web_search, read the most relevant results with web_fetch, and cite the URLs you used. Say so when you could not verify something."
	defaultToolPlugins  = "core.tools.web"
	defaultMaxSteps     = 8
)

var streams agentkit.Streams

func main() {
	log.SetFlags(0)
	if err := sdk.ServeContext(handle); err != nil {
		log.Fatal(err)
	}
}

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

// toolPlugins parses the toolPlugins setting: plugin ids separated by commas or spaces.
func toolPlugins(setting string) map[string]bool {
	out := map[string]bool{}
	for _, id := range strings.FieldsFunc(setting, func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
		out[id] = true
	}
	return out
}

func run(ctx context.Context, host *sdk.Host, req contracts.RunRequest) (any, error) {
	// The date changes the prompt once a day; within a day it stays identical,
	// so provider prompt caches keep working.
	prompt := agentkit.SettingString(host, "systemPrompt", defaultSystemPrompt) +
		"\n\n" + agentkit.SourceRules + "\n\nToday's date: " + time.Now().Format("Monday, 2 January 2006") + "."

	var v any
	allowedSetting := defaultToolPlugins
	if err := host.Call("settings.get", map[string]string{"key": "toolPlugins"}, &v); err == nil {
		if s, ok := v.(string); ok {
			allowedSetting = s // an explicitly empty setting means no tools
		}
	}
	allowed := toolPlugins(allowedSetting)
	tools := agentkit.Toolset{}
	if len(allowed) > 0 {
		tools = agentkit.DiscoverTools(ctx, host, func(id string) bool { return allowed[id] })
	}

	loop := &agentkit.Loop{
		Host:     host,
		Streams:  &streams,
		Req:      req,
		MaxSteps: agentkit.SettingInt(host, "maxSteps", defaultMaxSteps, 1),
		Tools:    tools,
	}
	loop.BeforeToolCall = agentkit.ToolHook(host, loop) // plugins may block or approve a call

	// Compaction: "/compact [focus]", or automatically when the last reply used
	// most of the model's context window.
	sess := req.Session
	cs := agentkit.LoadCompactSettings(host)
	var lastText string
	if u := agentkit.LastUser(sess); u != nil {
		lastText = u.Text
	}
	focus, isCommand := agentkit.ParseCompactCommand(lastText)
	if isCommand || agentkit.ShouldCompact(sess, agentkit.ContextLength(ctx, host, cs.ContextWindow), cs.AutoPercent) {
		cp, did, err := loop.Compact(ctx, sess, agentkit.CompactOptions{
			KeepTurns: cs.KeepTurns, Focus: focus, Model: cs.SummaryModel, Command: isCommand,
		})
		if err != nil {
			return nil, err
		}
		if did {
			sess = agentkit.ApplyCheckpoint(sess, cp)
		} else if isCommand {
			loop.Notice("Nothing to compact yet: the conversation is still short", contracts.NoticeDone)
		}
		if isCommand {
			return loop.Finish(), nil
		}
	}

	if err := loop.Run(ctx, agentkit.History(sess, prompt)); err != nil {
		return nil, err
	}
	return loop.Finish(), nil
}
