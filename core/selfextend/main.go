// Core plugin: Self-Extension Helper — queryable ThinAgent plugin guide, live plugin status,
// and safe file operations scoped strictly to ThinAgent's user plugins directory.
package selfextend

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/thinagent-project/thinagent/pkg/rpc"
	"github.com/thinagent-project/thinagent/pkg/sdk"
)

var idRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

func handle(ctx context.Context, host *sdk.Host, method string, params json.RawMessage) (any, error) {
	switch method {
	case "hook.run":
		var req struct {
			Hook    string         `json:"hook"`
			Payload map[string]any `json:"payload"`
		}
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, err
		}
		if req.Hook == "agent.beforeTurn" {
			isFirst, _ := req.Payload["isFirstTurn"].(bool)
			if isFirst {
				sp, _ := req.Payload["systemPrompt"].(string)
				note := "\n\nYou can extend ThinAgent itself by creating or editing plugins (UI widgets, themes, tools, slash commands, Inspector sections, Settings pages). Call `thinagent_plugin_guide` before creating or modifying a ThinAgent plugin."
				return map[string]any{"payload": map[string]any{"systemPrompt": sp + note}}, nil
			}
		}
		return map[string]any{}, nil

	case "tools.list":
		return map[string]any{"tools": toolDefs()}, nil

	case "tools.call":
		var req struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, &rpc.Error{Code: -32602, Message: err.Error()}
		}
		out, isErr := executeTool(ctx, host, req.Name, req.Arguments)
		return map[string]any{"output": out, "isError": isErr}, nil

	default:
		return nil, &rpc.Error{Code: -32601, Message: "unknown method: " + method}
	}
}

func toolDefs() []map[string]any {
	fn := func(name, desc string, props map[string]any, req []string) map[string]any {
		return map[string]any{
			"type": "function",
			"function": map[string]any{
				"name":        name,
				"description": desc,
				"parameters": map[string]any{
					"type":       "object",
					"properties": props,
					"required":   req,
				},
			},
		}
	}
	return []map[string]any{
		fn("thinagent_plugin_guide", "Read ThinAgent's plugin authoring reference (manifest schema, UI API, replacing or wrapping what the app does and shows, agents, CSS theme tokens, stdio JSON-RPC backend protocol, and examples).",
			map[string]any{
				"topic": map[string]any{
					"type":        "string",
					"enum":        []string{"overview", "manifest", "ui-api", "change-core", "backend-rpc", "themes", "examples"},
					"description": "Guide section to read (default: overview)",
				},
			}, []string{}),
		fn("thinagent_plugins_status", "Inspect all discovered ThinAgent plugins (id, dir, state: running/disabled/failed/replaced, error message, unmet needs) and the userPluginsDir path.",
			map[string]any{}, []string{}),
		fn("thinagent_plugin_file", "Create, read, list, delete, or reload files inside ThinAgent's user plugins directory (<userPluginsDir>/<pluginId>/). Changes hot-reload automatically.",
			map[string]any{
				"action":   map[string]any{"type": "string", "enum": []string{"list", "read", "write", "delete", "reload"}, "description": "Operation to perform"},
				"pluginId": map[string]any{"type": "string", "description": "Plugin ID folder name (lowercase alphanumeric + . _ -, e.g. user.pomodoro)"},
				"path":     map[string]any{"type": "string", "description": "Relative file path inside the plugin folder (e.g. plugin.json, ui/index.js, main.py)"},
				"content":  map[string]any{"type": "string", "description": "File content (for action=write)"},
			}, []string{"action", "pluginId"}),
	}
}

func getUserPluginsDir(ctx context.Context, host *sdk.Host) (string, error) {
	var res struct {
		UserPluginsDir string `json:"userPluginsDir"`
	}
	if err := host.CallContext(ctx, "plugins.status", nil, &res); err != nil {
		return "", err
	}
	if strings.TrimSpace(res.UserPluginsDir) == "" {
		return "", errors.New("userPluginsDir unavailable")
	}
	return res.UserPluginsDir, nil
}

func resolvePluginFile(userDir, pluginID, relPath string) (string, error) {
	if !idRe.MatchString(pluginID) {
		return "", fmt.Errorf("invalid pluginId %q (must match ^[a-z0-9][a-z0-9._-]*$)", pluginID)
	}
	pluginRoot := filepath.Join(userDir, pluginID)
	if strings.TrimSpace(relPath) == "" {
		return pluginRoot, nil
	}
	if filepath.IsAbs(relPath) {
		return "", errors.New("path must be relative to the plugin folder")
	}
	full := filepath.Clean(filepath.Join(pluginRoot, filepath.FromSlash(relPath)))
	rel, err := filepath.Rel(pluginRoot, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("path %q escapes plugin folder", relPath)
	}
	return full, nil
}

func executeTool(ctx context.Context, host *sdk.Host, name string, rawArgs json.RawMessage) (string, bool) {
	var argStr string
	if json.Unmarshal(rawArgs, &argStr) == nil && strings.TrimSpace(argStr) != "" {
		rawArgs = json.RawMessage(argStr)
	}
	if len(bytes.TrimSpace(rawArgs)) == 0 {
		rawArgs = json.RawMessage("{}")
	}

	switch name {
	case "thinagent_plugin_guide":
		var a struct {
			Topic string `json:"topic"`
		}
		_ = json.Unmarshal(rawArgs, &a)
		text := guideFor(a.Topic)
		if strings.EqualFold(strings.TrimSpace(a.Topic), "change-core") {
			text += operationList(ctx, host)
		}
		return text, false

	case "thinagent_plugins_status":
		var res struct {
			UserPluginsDir string `json:"userPluginsDir"`
			Plugins        []struct {
				ID      string `json:"id"`
				Name    string `json:"name"`
				Dir     string `json:"dir"`
				State   string `json:"state"`
				Error   string `json:"error"`
				Enabled bool   `json:"enabled"`
				Rev     int    `json:"rev"`

				Core       bool   `json:"core"`
				ReplacedBy string `json:"replacedBy"`
				Problems   []struct {
					Message string `json:"message"`
				} `json:"problems"`
			} `json:"plugins"`
		}
		if err := host.CallContext(ctx, "plugins.status", nil, &res); err != nil {
			return "plugins.status failed: " + err.Error(), true
		}
		var sb strings.Builder
		fmt.Fprintf(&sb, "userPluginsDir: %s\n\nPlugins (%d):\n", res.UserPluginsDir, len(res.Plugins))
		for _, p := range res.Plugins {
			line := fmt.Sprintf("- %s (%s): state=%s", p.ID, p.Name, p.State)
			if p.Core {
				line += " (part of the app)"
			} else {
				line += fmt.Sprintf(" rev=%d dir=%s", p.Rev, p.Dir)
			}
			if p.ReplacedBy != "" {
				line += " replacedBy=" + p.ReplacedBy
			}
			if p.Error != "" {
				line += " ERROR=" + p.Error
			}
			sb.WriteString(line + "\n")
			for _, pr := range p.Problems {
				sb.WriteString("    PROBLEM: " + pr.Message + "\n")
			}
		}
		return sb.String(), false

	case "thinagent_plugin_file":
		var a struct {
			Action   string `json:"action"`
			PluginID string `json:"pluginId"`
			Path     string `json:"path"`
			Content  string `json:"content"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return "invalid arguments: " + err.Error(), true
		}
		if a.Action == "reload" {
			_ = host.CallContext(ctx, "plugins.reload", map[string]string{"id": a.PluginID}, nil)
			return "Triggered reload for " + a.PluginID, false
		}
		userDir, err := getUserPluginsDir(ctx, host)
		if err != nil {
			return err.Error(), true
		}
		full, err := resolvePluginFile(userDir, a.PluginID, a.Path)
		if err != nil {
			return err.Error(), true
		}

		switch a.Action {
		case "list":
			var sb strings.Builder
			_ = filepath.WalkDir(full, func(p string, d fs.DirEntry, werr error) error {
				if werr != nil || p == full {
					return nil
				}
				rel, _ := filepath.Rel(full, p)
				suffix := ""
				if d.IsDir() {
					suffix = "/"
				}
				fmt.Fprintf(&sb, "%s%s\n", filepath.ToSlash(rel), suffix)
				return nil
			})
			if sb.Len() == 0 {
				return "(no files in " + full + ")", false
			}
			return sb.String(), false

		case "read":
			b, err := os.ReadFile(full)
			if err != nil {
				return err.Error(), true
			}
			return string(b), false

		case "write":
			if strings.TrimSpace(a.Path) == "" {
				return "path is required for write", true
			}
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				return err.Error(), true
			}
			if err := os.WriteFile(full, []byte(a.Content), 0o644); err != nil {
				return err.Error(), true
			}
			_ = host.CallContext(ctx, "plugins.reload", map[string]string{"id": a.PluginID}, nil)
			return fmt.Sprintf("Wrote %d bytes to %s (hot-reload triggered)", len(a.Content), full), false

		case "delete":
			if err := os.RemoveAll(full); err != nil {
				return err.Error(), true
			}
			_ = host.CallContext(ctx, "plugins.reload", map[string]string{"id": ""}, nil)
			return "Deleted " + full, false

		default:
			return "unknown action: " + a.Action, true
		}

	default:
		return "unknown tool: " + name, true
	}
}

// operationList describes the operations a plugin can override, as core has them now.
func operationList(ctx context.Context, host *sdk.Host) string {
	var ops []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Fixed       bool   `json:"fixed"`
	}
	if err := host.CallContext(ctx, "core.operations", nil, &ops); err != nil {
		return "\n\n(could not list the operations: " + err.Error() + ")"
	}
	var sb strings.Builder
	sb.WriteString("\n\n## Core operations (for \"overrides\", api.core.operation, and backend calls)\n")
	for _, op := range ops {
		if !op.Fixed {
			fmt.Fprintf(&sb, "- %s: %s\n", op.Name, op.Description)
		}
	}
	return sb.String()
}

func guideFor(topic string) string {
	switch strings.ToLower(strings.TrimSpace(topic)) {
	case "change-core":
		return `# Changing what the app does and shows
Nothing in the app is off limits. If core does something one way, a plugin can do it another way. Pick the smallest of these that fits:

1. An agent (instructions, tools, model): only plugin.json with contributes.agents. Using the id of a built-in agent ("coding", "chat") redefines it.
2. Part of the interface: api.core.override(name, fn) in ui/index.js. Names are listed below; api.core.parts() returns them too.
   - view or action: fn(next, ...args) => result. next() is core's own (or the next plugin's) and returns its result; next(...changed) passes changed arguments.
   - region: fn(next, root, ctx) => cleanup. Draw into root. next(el) shows core's own version inside el (or root); leave it out to replace it.
   Changes are undone when the plugin stops. An override that throws is skipped and core's own is used.
   - api.core.state() / api.core.onState(cb): { projects, sessions, session, projectId, tab, view, running, agents, agent }, for drawing your own sidebar or chat.
   - api.core.call(name, ...args): run an action, e.g. api.core.call("chat.open", id). api.core.operation(name, params): a core operation.
   - api.chat.onEvent(cb): every step of every reply, for drawing messages yourself.
3. Something core does, for every caller (the window, agents, other plugins): "overrides": [{ "operation": "session.delete", "priority": 0 }] in plugin.json. The backend receives
   "override.run" { operation, params, caller } and answers { "handled": true, "result": ... } to do it itself, {} to let core do it, or { "params": {...} } to let core do it with other params.
   To change core's result: call the operation yourself (your own calls go past your override; add "onBehalfOf": caller to the params to keep the caller), then answer handled with the changed result.
   The storage.* operations are where chats and projects are kept: override them all to keep them elsewhere.
4. A whole built-in plugin (the Git panel, the model provider, the agent engine): "replaces": ["core.git"] in plugin.json. The original stops while yours runs, calls to it come to you, and it returns when yours stops. thinagent_plugins_status lists the ids.
5. A whole interface of your own: api.modes.register({ id, label, activate(root, ctx) }), or override the region "window".

## Regions
- chat: The open chat: header, messages, and message box
- chat.composer: The message box and the controls under it
- chat.header: The line above the messages
- chat.messages: The messages of the open chat
- inspector: The side panel on the right
- sidebar: The list of chats and projects
- topbar: The title bar, with its menus and window buttons
- window: The whole window, below the title bar

## Views
- about: About dialog
- chat.activity: What a reply in progress says it is doing
- chat.agentPicker: The agent button under the message box; gets the button and the agent
- chat.commands: The list of slash commands
- chat.empty: What a chat without messages shows
- chat.message: A whole message
- chat.messageActions: The buttons under a message
- chat.notice: Notice about the conversation, such as a compaction
- chat.part: Any piece of a message: text, reasoning, a tool call, a notice
- chat.text: Text of a reply
- chat.toolCard: Card of a tool call
- chat.toolLabel: What a running tool call is called, such as Reading main.go
- chat.workSummary: The line that sums up a group of tool calls
- inspector.sections: Which side panel sections show, and in what order
- markdown: Markdown to HTML
- plugins.details: The details of a plugin on the Plugins page
- project.dialog: Dialog for a project's name and folders
- settings.control: The control of one plugin setting
- settings.page: The whole Settings page
- settings.pages: Which settings pages there are
- settings.pluginCard: The card of a plugin on a settings page
- settings.section: The contents of a settings page
- sidebar.session: A chat in the sidebar

## Actions
- app.key: Keyboard shortcuts of the app; gets the keydown event
- appearance.apply: Put the theme, colours, and sizes in effect; gets the values
- chat.delete: Delete a chat
- chat.new: Start a new chat
- chat.open: Open a chat
- chat.rename: Rename a chat
- chat.retry: Run the last message again
- chat.send: Send a message in the open chat
- chat.setAgent: Choose the agent of the open chat; an empty id follows the tab's default
- chat.stop: Stop the reply in the open chat
- inspector.toggle: Show or hide the side panel
- mode.show: Switch to a full-window mode, or back
- operation: Every request the interface makes to core, by operation name
- project.add: Add a project
- project.delete: Remove a project
- project.edit: Edit a project
- sidebar.toggle: Show or hide the sidebar
- tab.select: Switch between Chats and Projects
- view.show: Switch between chat, settings, and plugins
- window.control: Minimise (min), maximise (max), or close the window`

	case "manifest":
		return `# ThinAgent Plugin Manifest (plugin.json)
Every plugin is a directory containing plugin.json (id must match ^[a-z0-9][a-z0-9._-]*$, apiVersion MUST be "0").
All parts (backend, ui, defines, provides, consumes, contributes) are optional.
Interfaces: a plugin defines, provides (implements), and consumes (calls) named interfaces. The Plugins page and thinagent_plugins_status show unmet needs.
The older contributes.roles / contributes.hooks / contributes.events lists still work as provides entries.
- Theme-only plugin: only plugin.json with contributes.themes
- UI-only plugin: plugin.json + ui/index.js (ES module exporting activate(api))
- Backend plugin: plugin.json + backend process speaking newline-delimited JSON-RPC 2.0 on stdin/stdout

{
  "id": "user.example",
  "name": "Example Plugin",
  "version": "0.1.0",
  "description": "What this plugin does.",
  "apiVersion": "0",
  "backend": { "command": "node", "args": ["index.js"] }, // or "python", ["main.py"], or "bin/myexe"
  "ui": { "entry": "ui/index.js" },
  "replaces": ["core.git"],                      // stand in for a plugin of the app; see topic "change-core"
  "overrides": [{ "operation": "session.delete" }], // take over what core does; see topic "change-core"
  "settingsPage": "tools",                       // also show this plugin's settings on a Settings page: agents, models, tools, memory, panels, connections, or a new name
  "provides": [                                  // interfaces this plugin implements
    { "interface": "tools.provider", "version": 1, "description": "..." }, // or "llm.provider", or "agent.runner"
    { "interface": "agent.beforeTurn", "version": 1, "priority": 50 },     // hook handler; or "chat.beforeSend", "tool.beforeCall"
    { "interface": "run.finished", "version": 1 }                          // event subscription
  ],
  "consumes": [                                  // interfaces this plugin calls or runs
    { "interface": "llm.provider", "version": 2 },
    { "interface": "tools.provider", "version": 1, "optional": true }
  ],
  "defines": [                                   // interfaces this plugin owns, for other plugins
    { "interface": "user.example.thing", "kind": "service", "cardinality": "one", "version": 1 } // kind: service|hook|event; cardinality: one|many
  ],
  "contributes": {
    "themes":   [{ "id": "nord", "label": "Nord", "dark": true, "vars": { "bg": "#2e3440", ... } }],
    "commands": [{ "name": "ping", "description": "Reply pong" }], // add "runner": true to only list it (the agent runner handles it)
    "agents":   [{ "id": "reviewer", "name": "Reviewer", "description": "...", "prompt": "You review code...", "tools": ["read_file", "core.tools.web"], "model": "", "maxSteps": 20 }],
                                                                   // tools: "*", a plugin id for all its tools, or tool names; "engine" pins an agent.runner plugin; "options" are passed to it
    "events":   ["*"],                                                 // subscribe to every run event
    "settings": [
      { "key": "enabled", "type": "bool", "label": "Enabled", "default": true },
      { "key": "mode", "type": "enum", "label": "Mode", "default": "a", "options": [{"value":"a","label":"A"}] },
      { "key": "count", "type": "number", "label": "Count", "default": 10, "min": 1, "max": 100, "step": 1 },
      { "key": "label", "type": "string", "label": "Label", "default": "" },
      { "key": "apiKey", "type": "secret", "label": "API Key" } // encrypted via OS DPAPI
    ]
  }
}`

	case "ui-api":
		return `# ThinAgent Plugin UI API (ui/index.js)
Export: export function activate(api) { ...; return () => cleanup(); }
Everything registered via api is auto-disposed on hot-reload; return a cleanup function for custom <style> tags or timers.

Available on api (to change what the app itself shows or does, read topic "change-core": api.core):
- api.id                                         // plugin id string
- api.topbar.add(el, { side: "left"|"right", order: 0 })
- api.composer.add(el, { order: 0 })             // bar below chat composer
- api.inspector.addSection({ id, title, order, render(el, ctx) })
    // ctx = { session, project, agent, plugins, getSetting }
- api.settings.all() / .get(key) / .set(key, val) / .onChange(cb)
- api.settings.addPage({ id, label, subtitle, order, render(container) })  // the id of a built-in page replaces it
- api.messages.decorate(fn(messageEl, message))  // append UI to each message
- api.messages.registerRenderer(partType, fn(part, message) => HTMLElement|null)
    // Optional: attach el._update = (part, message) => ... for live streaming updates!
- api.chat.getSession() / .onSessionChange(cb(session))
- api.chat.send(text)                             // send in the open chat as if the user typed it
- api.storage.get(key) / .set(key, val) / .delete(key) // persistent JSON state in plugin-data/<id>/state.json
- api.requestRender()                            // re-render chat view
- api.call(method, params)                       // JSON-RPC call to this plugin's own backend
- api.services.list(iface) / .active(iface)      // providers of an interface; the selected one
- api.services.call(iface | {pluginId}, method, params) // call another plugin's service
- api.services.select(iface, pluginId)          // choose the provider of a one-provider service
- api.services.onChange(cb)                     // providers or their settings changed
- api.events.on(name, cb, { plugin })           // events from another plugin's backend
- api.settings.get(key) also reads undeclared keys this plugin stored with api.settings.set`

	case "backend-rpc":
		return `# ThinAgent Backend Protocol (newline-delimited JSON-RPC 2.0 on stdio)
Each message is one JSON line terminated by \n. Log ONLY to stderr (stdout is the RPC channel).
Backends can be compiled binaries ("command": "bin/foo") OR PATH runtimes ("command": "node", "args": ["index.js"] or "command": "python", "args": ["main.py"]).

Host -> Plugin requests:
- "initialize" { apiVersion, pluginDir, dataDir, cacheDir } -> {}   (REQUIRED: respond immediately on startup!)
- "shutdown" null -> null                                  (exit cleanly)
- "command.run" { command, args, sessionId } -> { text }   (for contributes.commands)
- "tools.list" {} -> { tools: [OpenAI function schemas] }  (when providing "tools.provider")
- "tools.call" { name, arguments, projectRoot, projectId, projectFolders? } -> { output, isError }
- "hook.run" { hook, payload } -> { payload?, handled?, result? }
- "override.run" { operation, params, caller }              (for each operation in "overrides"; see topic "change-core")
- "agent.run" { streamId, session, project, agent }         (when providing "agent.runner")
- "event" { topic, payload }                               (notification for each event interface provided)
- Custom methods called by your own UI via api.call(method, params)

Plugin -> Host requests:
- "settings.get" { key } -> value                          (scoped to this plugin)
- "secrets.get" { key } -> { value, found }                (scoped to this plugin)
- "sessions.list" / "session.get" { id } / "session.setMeta" { id, key, value }
- "projects.list"
- "agents.list" {} -> { agents, defaults }
- "chat.startRun" { sessionId?, projectId?, text, agent?: "agent id", owned?, ownerLabel? } -> { runId, messageId, session }
    (the agent sticks to the session; owned sessions are left out of Chats/Projects; show them yourself)
- every other core operation; topic "change-core" lists them
- "service.list" { interface } / "service.call" { interface?, pluginId?, method, params } / "service.stream" { interface?, pluginId?, method, streamId, params }
- "hook.run" { hook, payload } -> { handled, pluginId, result }   (run a hook pipeline; failing handlers are skipped)
- "plugins.status" (includes each plugin's interface problems) / "plugins.reload" { id }
- "log" { message }`

	case "themes":
		return `# ThinAgent CSS Theme Tokens
Theme-only plugins only need plugin.json with contributes.themes[].vars (keys without leading "--"):
- bg             Main chat background
- sidebar-bg     Left sidebar & right Inspector background
- surface        Cards, bubbles, composer, menus
- surface-hover  Hover state
- surface-active Selected / active state
- border         Subtle hairline borders (e.g. "rgba(255, 255, 255, 0.08)")
- text           Primary text
- muted          Secondary text
- faint          Timestamps / subtle hints
- accent-rgb     RGB triplet, e.g. "124, 156, 255" (used as rgb(var(--accent-rgb)))
- on-accent      Text color on accent buttons`

	case "examples":
		return `# Minimal UI-Only Plugin Example (e.g. user.timer)
1. plugin.json:
{
  "id": "user.timer", "name": "Focus Timer", "version": "0.1.0", "apiVersion": "0",
  "ui": { "entry": "ui/index.js" }
}
2. ui/index.js:
export function activate(api) {
  const btn = document.createElement("button");
  btn.textContent = "25:00";
  btn.style.cssText = "--wails-draggable:no-drag;border:1px solid var(--border);background:var(--surface);color:var(--text);border-radius:7px;padding:2px 8px;font-size:12px;cursor:pointer";
  let left = 1500, timer = null;
  const draw = () => btn.textContent = Math.floor(left/60) + ":" + String(left%60).padStart(2,"0");
  btn.onclick = () => {
    if (timer) { clearInterval(timer); timer = null; return; }
    timer = setInterval(() => { if (--left <= 0) { clearInterval(timer); timer = null; } draw(); }, 1000);
  };
  api.topbar.add(btn, { side: "right", order: 5 });
  return () => { if (timer) clearInterval(timer); };
}

# Minimal Node.js Backend Example (zero compile step!)
1. plugin.json:
{
  "id": "user.hello", "name": "Hello Cmd", "version": "0.1.0", "apiVersion": "0",
  "backend": { "command": "node", "args": ["index.js"] },
  "contributes": { "commands": [{ "name": "hello", "description": "Say hi" }] }
}
2. index.js:
const rl = require("readline").createInterface({ input: process.stdin });
rl.on("line", (line) => {
  const m = JSON.parse(line);
  const reply = (result) => process.stdout.write(JSON.stringify({ jsonrpc: "2.0", id: m.id, result }) + "\n");
  if (m.method === "initialize") return reply({});
  if (m.method === "shutdown") { reply(null); process.exit(0); }
  if (m.method === "command.run") return reply({ text: "Hello " + (m.params.args || "world") + "!" });
});`

	default:
		return `# ThinAgent Self-Extension Overview
ThinAgent discovers plugins in its userPluginsDir (by default %AppData%/ThinAgent/plugins) and hot-reloads changes automatically (~0.7s).
Workflow to build or edit a ThinAgent plugin:
1. Call thinagent_plugin_guide with topics: "manifest", "ui-api", "change-core", "backend-rpc", "themes", or "examples" as needed. Read "change-core" whenever the user wants the app itself to look or work differently.
2. Call thinagent_plugins_status to see existing plugins, errors, and userPluginsDir.
3. Use thinagent_plugin_file(action="write", pluginId="user.<name>", path="plugin.json", content=...) and ui/index.js (or index.js / main.py for zero-compile Node/Python backends).
4. Wait ~1s or call thinagent_plugins_status to verify state="running" (if state="failed", read the error field and fix it!).
Note: Prefix custom user plugin IDs with "user." (e.g. "user.pomodoro") so they never collide with the app's own "core.*" plugins. To take the place of one of those, use "replaces" rather than its id.`
	}
}
