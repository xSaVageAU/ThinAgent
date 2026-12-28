# Architecture

This file describes **how the code works today**, including where it falls short of the goal.
Where the project is going is in [`VISION.md`](VISION.md); the work to get there is in
[`tasks/`](tasks/README.md).

## Overview

```mermaid
flowchart LR
  subgraph Core["core (one process: Go + Wails v3 + webview)"]
    Chat["chat service<br/>projects · sessions · runs"]
    Host["plugin host<br/>lifecycle · interface registry<br/>settings · secrets · state"]
    Shell["frontend shell<br/>chat UI · settings · hub<br/>slots · modes"]
  end
  Chat -->|"agent.runner (Projects)"| Agent["core.agent"]
  Chat -->|"agent.runner (Chats)"| ChatAgent["core.agent-chat"]
  Agent -->|llm.provider| LLM["core.provider.openrouter"]
  ChatAgent -->|llm.provider| LLM
  Agent -->|tools.provider| Tools["core.tools.dev<br/>core.memory<br/>core.self-extend<br/>core.tools.web"]
  ChatAgent -->|"tools.provider (web only)"| Tools
  Agent -->|agent.beforeTurn| Tools
  Agent -->|tool.beforeCall| Overseer["core.overseer"]
  ChatAgent -->|tool.beforeCall| Overseer
  Overseer -->|decision.provider| LLM
  Host -->|run events| A2A["core.a2a.server"]
  A2A -->|chat.startRun · sessions.*| Host
  MCP["cmd/a2a-mcp"] -->|HTTP/JSON-RPC/SSE| A2A
  Shell -->|ES modules in slots| PluginUI["plugin UI"]
```

There are two kinds of thing:

- **Core**: the app process. Go services in `internal/` plus the embedded frontend in
  `frontend/src/`. It contains no provider, agent loop, or tool.
- **Plugins**: directories with a `plugin.json`. A plugin may have a backend (a separate OS
  process speaking JSON-RPC over stdio), a UI (an ES module loaded into the webview), both, or
  neither (a theme pack is only a manifest).

A plugin's **origin** is either *bundled* (in the repo's `plugins/`, `core.*` ids, built with the
app) or *user* (in the data folder's `plugins/`, written by the user or by the agent through
`core.self-extend`, `user.*` ids by convention). The host does not distinguish them: it never
inspects the id prefix or the directory, and every plugin gets the same host API.

## Core

Go (`internal/`):

| Area | Owns | Where |
|---|---|---|
| Chat domain | `Project` (a main folder, where commands start, plus optional other folders), `Session`, `Message`, `Part`; one folder per session on disk; the `Run` state machine and run events (`StartRun`, `RetryRun`, which re-runs the last user message and replaces the reply after it); slash-command routing | `internal/chat` |
| Plugin host | Discovery, manifest parsing, spawn/stop, hot reload (`lifecycle.go`); the host API plugins call (`hostapi.go`); the interface registry: definitions, provider resolution, hook pipeline, event fan-out, problems (`registry.go`); per-plugin state; serving `/plugins/<id>/ui/**` | `internal/plugins` |
| Settings | Flat dotted-key JSON store (`appearance.*`, `plugin.<id>.*`, `role.<interface>`, `chats.runner` / `projects.runner`, `plugins.disabled`) | `internal/settings` |
| Secrets | Per-plugin credentials, DPAPI-encrypted | `internal/secrets` |
| Ops | Data layout, child-process registry and orphan reaping, name/version constants | `internal/paths`, `internal/procreg`, `internal/appinfo` |
| Wiring | Window, Wails services, folder dialog; runs go to `plugins.AgentResponder` (`internal/plugins/runner.go`) | `main.go` |

`pkg/rpc` is the JSON-RPC peer, `pkg/sdk` is the Go plugin SDK, `pkg/contracts` holds the wire
types of every interface, and `pkg/agentkit` is the loop code agent runners share (history
rebuild, tool discovery and calls, the streaming LLM/tool loop). All are importable by plugins.

Frontend (`frontend/src`):

| File | Owns |
|---|---|
| `main.js` | Top bar, sidebar (projects, sessions, title search, rename), thread rendering, composer, run-event handling, Copy and Retry actions |
| `projectdialog.js` | Edit project dialog: name, folders, which one is main |
| `inlineedit.js`, `scrollbutton.js`, `slashmenu.js` | Inline rename field; the scroll-to-bottom button (auto-scroll follows the stream only while the view is at the bottom); the composer's slash-command menu |
| `markdown.js`, `toolcard.js`, `notice.js` | Renderers for `text`, `tool_call`, and `notice` parts |
| `plugins.js` | Plugin UI loader and the `api` object |
| `modes.js` | Full-window mode registry and lifecycle |
| `runnersettings.js` | The `agent.runner` the Chats and Projects tabs bind their sessions to: the choice in Settings > Agents, else the runner made for the tab |
| `inspector.js` | Inspector section registry and panel |
| `settings.js` | Appearance, themes, settings pages |
| `hub.js` | Plugin Hub: list, enable/disable, reload, settings, secrets, each plugin's interfaces and problems |
| `views.js`, `widgets.js`, `menu.js` | View switching, DOM helpers, app menu and About |

When no `agent.runner` plugin is running, core falls back to `chat.EchoResponder`. The executable
alone is an echo chat shell, so the [installer](#installer) ships the plugins with it.

## Bundled plugins

| Plugin | Backend | Provides | UI |
|---|---|---|---|
| `core.agent-contracts` | — | Defines `llm.provider`, `decision.provider`, `tools.provider`, `agent.beforeTurn`, `tool.beforeCall`. Manifest only | — |
| `core.agent` | Go | `agent.runner`, the coding agent. Puts the project's folders and each folder's `AGENTS.md` (or `CLAUDE.md`) in the prompt, along with standing rules on when to ask first and whose words are instructions. Offers the tools of every `tools.provider`, runs the `agent.beforeTurn` and `tool.beforeCall` hooks, freezes the system prompt per session, and stores hook tail notes. Compacts on `/compact` or near the context limit. Loop from `pkg/agentkit` | — |
| `core.agent-chat` | Go | `agent.runner` for general chats. Its own prompt with today's date, only the tool plugins in its `toolPlugins` setting (`core.tools.web` by default), and only the `tool.beforeCall` hook. Compacts like `core.agent`. Loop from `pkg/agentkit` | — |
| `core.provider.openrouter` | Go | `llm.provider`. OpenRouter streaming, tool calls, model catalogue, usage and cost. Keeps each chat on one upstream provider (`session_id`), skips providers without cached-input pricing or below an uptime floor, and reports which upstream answered. Also `decision.provider`, through OpenRouter's alpha decisions endpoint (default model `typesafe/jev-1.14`) | — |
| `core.overseer` | Go | `tool.beforeCall`, required. Checks each tool call before it runs; see [Overseer](#overseer) | Inspector: the chat's checked actions |
| `core.tools.dev` | Go | `tools.provider`. `read_file`, `write_file`, `edit_file`, `list_dir`, `grep_search`, `run_shell`. Every tool refuses without a project; file tools stay inside its folders unless a `tool.beforeCall` handler approved the call. `run_shell` only starts in the main folder: the command itself is not confined | — |
| `core.tools.web` | Go | `tools.provider`. `web_search` (Tavily or Brave Search, API key in its settings) and `web_fetch` (a page's readable text; local and private-network addresses refused unless allowed) | — |
| `core.memory` | Go | `tools.provider` and `agent.beforeTurn`. Global and project Markdown memories, indexed in the prompt | Inspector |
| `core.self-extend` | Go | `tools.provider` and `agent.beforeTurn`. Plugin guide, plugin status, file access inside the user plugins directory | — |
| `core.git` | Go | `git.status`, `git.diff` for its own UI | Inspector: branch, ahead/behind, line stats, diff viewer |
| `core.model-picker` | — | — | Composer model picker across every `llm.provider`: catalogues, favorites, choosing the model and provider. Consumes `llm.provider` v2 |
| `core.session-info` | — | — | Usage badges, composer context/cost pill, Inspector sections including the tool list it gets from every `tools.provider`, context use against the provider's window (`models.current`), and a Compact now button (display name "Session Stats") |
| `core.a2a.server` | Go | Local A2A HTTP server; subscribes to run events | A2A mode |
| `core.test-mode` | — | — | Reference mode showing what a mode can use |

`cmd/a2a-mcp` is a separate stdio MCP server that bridges MCP clients to the A2A plugin. It is not
a plugin and not part of the app binary.

## Plugin contract

### Discovery

Directories are searched in this order and the first occurrence of an id wins, silently:

1. `$THINAGENT_PLUGIN_DIRS`
2. `<cwd>/plugins`
3. `<exe dir>/plugins`
4. `<exe dir>/../plugins`
5. `<data folder>/plugins` (the user plugins directory)

### Manifest

```json
{
  "id": "example.plugin",
  "name": "Example",
  "version": "0.1.0",
  "apiVersion": "0",
  "backend": { "command": "bin/example", "language": "go" },
  "ui": { "entry": "ui/index.js" },
  "defines": [{ "interface": "example.search", "kind": "service", "cardinality": "many", "version": 1 }],
  "provides": [
    { "interface": "tools.provider", "version": 1 },
    { "interface": "agent.beforeTurn", "version": 1, "priority": 50 },
    { "interface": "run.finished", "version": 1 }
  ],
  "consumes": [{ "interface": "llm.provider", "version": 1, "optional": true }],
  "contributes": {
    "commands": [{ "name": "example", "description": "Do a thing" }],
    "settings": [{ "key": "enabled", "type": "bool", "label": "Enabled", "default": true }],
    "themes": [{ "id": "nord", "label": "Nord", "dark": true, "vars": { "bg": "#2e3440" } }]
  }
}
```

Every part is optional. `backend.command` is relative to the plugin directory (`.exe` is appended
on Windows); a bare name such as `node` or `python` is looked up on `PATH`. `backend.args` is
supported. `backend.language` (`go` today) selects the build toolchain used by `build.exe`; when
omitted, a `main.go` means Go, and a backend with no recognisable sources is treated as prebuilt.
Setting types are `bool`, `string`, `number` (with `min`/`max`/`step`), `enum`, and `secret`.
A command takes `name`, `description`, optional `usage`, and optional `runner: true` (see
[Slash commands](#slash-commands)).

`defines` entries need `interface` and `kind` (`service`, `hook`, `event`); `cardinality` (`one`,
`many`) applies to services and defaults to `one`; `version` defaults to 1. `provides` entries take
an optional `version`, `default` (services), `priority` and `required` (hooks), `description`, and, for
`agent.runner` only, `tab` (`chats` or `projects`: the shell tab the runner suits). `consumes`
entries take an optional `version` and `optional`. Interface names match
`^[A-Za-z0-9][A-Za-z0-9._-]*$`. A malformed entry fails the plugin with an error. See
[Interfaces](#interfaces) for what they mean.

### Backend protocol

Newline-delimited JSON-RPC 2.0 over stdin/stdout. stderr is logged by the host. Go plugins use
`pkg/sdk`; any language can implement the protocol.

Host to plugin:

| Method | When |
|---|---|
| `initialize` `{apiVersion, pluginDir, dataDir, cacheDir}`, `shutdown` | Lifecycle |
| `agent.run` `{streamId, session, project}` | Sent to the selected `agent.runner` for each run |
| `hook.run` `{hook, payload}` | For each hook the plugin provides |
| `command.run` `{command, args, sessionId}` | For a slash command the plugin declares |
| `event` `{topic, payload}` | Notification for each event the plugin provides (subscribes to) |
| `stream.event` `{streamId, payload}` | Chunks of a stream the plugin started with `service.stream` |
| anything else | Forwarded from another plugin's `service.call` (for example `tools.list`, `llm.complete`), or from the plugin's own UI `api.call` |

Plugin to host, with the scope the host actually enforces:

| Method | Scope |
|---|---|
| `sessions.list`, `session.get` | All sessions, full content |
| `session.setMeta` | Any session, any key |
| `projects.list`, `projects.create` | All projects; can create any path |
| `chat.startRun` `{sessionId, projectId, text, bindings?, owned?, ownerLabel?}`, `chat.cancelRun`, `chat.activeRuns` | Any session and run. `owned` makes the caller the session's owner; it cannot name another plugin |
| `settings.get`, `settings.set` `{key, value}` | Own `plugin.<id>.*` keys only. A change made with `settings.set` reaches the frontend |
| `secrets.get` | Own plugin id only |
| `service.list` `{interface}`, `service.call`, `service.stream` `{interface?, pluginId?, method, params}` | Any running plugin and any method. With `interface` the selected provider is used (see [Resolution](#resolution)); with `pluginId` the selection is bypassed. `role` is accepted as the old name of `interface` |
| `hook.run` `{hook, payload}` → `{handled, pluginId, result}` | Any hook pipeline |
| `stream.event` `{streamId, payload}` | Routed by `streamId` only |
| `ui.emit` `{name, data}` | Event to this plugin's own UI |
| `plugins.status`, `plugins.reload` | Full plugin inventory with each plugin's interface problems; reload any plugin |
| `process.track`, `process.untrack` | Child PID must belong to the calling backend |
| `log` | — |

### UI API

A plugin UI module exports `activate(api)` and may return a cleanup function. Everything registered
through `api` is removed on reload or disable.

| API | Purpose |
|---|---|
| `api.topbar.add(el, {side, order})` | Element in the top bar |
| `api.composer.add(el, {order})` | Control in the bar under the composer |
| `api.messages.decorate(fn)` | Add UI to each rendered message |
| `api.messages.registerRenderer(type, fn)` | Render a message part type (or `"*"`). Newest registration wins |
| `api.inspector.addSection(def)` | Section in the right-side Inspector |
| `api.settings.all/get/set/onChange`, `addPage(section)` | Own settings (declared ones with defaults; `get` also reads undeclared keys the plugin stored); custom Settings page |
| `api.modes.register({id, label, activate(root, ctx)})` | Full-window mode |
| `api.chat.getSession()`, `onSessionChange(cb)` | Observe the open session |
| `api.chat.send(text)` | Send text in the open chat as if the user typed it (runs on the tab's agent); rejects when no chat is open or a reply is running |
| `api.ui` | Core `el` and widget helpers, `markdown()`, `toolCard()` |
| `api.storage.get/set/delete(key)` | Per-plugin JSON state (`plugin-data/<id>/state.json`) |
| `api.events.on(name, cb, {plugin?})` | Events from this plugin's backend (`ui.emit`), or from another plugin's with `plugin` |
| `api.call(method, params)` | Call this plugin's own backend |
| `api.services.list(iface)`, `active(iface)` | Running providers of an interface; the selected provider |
| `api.services.call(iface \| {pluginId}, method, params)` | Call another plugin's service, resolved like `service.call` |
| `api.services.select(iface, pluginId)` | Choose the provider of a cardinality-one service (`role.<iface>`), checked like a binding |
| `api.services.onChange(cb)` | Plugins started, stopped or reloaded, a provider was selected, or a plugin's settings changed |
| `api.requestRender()` | Re-render the thread |

There is no slot for the sidebar, chat header, message action row, or composer input. A mode is
the way to replace the workspace.

## Interfaces

An interface is a named contract between plugins, or between core and plugins. It has:

- a **kind**: `service` (methods called on a provider), `hook` (an ordered pipeline of handlers),
  or `event` (a notification fanned out to subscribers);
- for services, a **cardinality**: `one` (a single selected provider) or `many` (every provider
  is used);
- an integer **version**;
- a **definer**: core, or the plugin that declares it in `defines`.

The wire types of every interface below are Go types in `pkg/contracts`, which Go plugins import.
They are plain JSON, so any language can speak them.

### Declaration

A manifest lists what it `defines`, `provides`, and `consumes` (see [Manifest](#manifest)).

| Kind | `provides` means | `consumes` means |
|---|---|---|
| service | implements its methods | calls it |
| hook | is a handler in the pipeline (with a `priority`) | runs the pipeline (`hook.run`) |
| event | subscribes to it | — |

The older `contributes.roles`, `contributes.hooks`, and `contributes.events` lists are still read
as `provides` entries for names the plugin does not list in `provides`. `contributes.events: ["*"]`
subscribes to every event. Bundled plugins use the new fields.

Core defines `agent.runner`, `chat.beforeSend`, and the run events, and consumes `agent.runner`
and `chat.beforeSend`. These are listed in `internal/plugins/registry.go`. Core does not define
anything it does not call.

### Resolution

- **Definitions** come from core, then from running plugins by id. A second definition of the
  same name is ignored and reported.
- **Versions**: a `provides` entry whose stated version differs from the definition's is not
  used. A missing version is not checked.
- **Services, `one`**: `service.call` / `service.stream` with an `interface` and no `pluginId` go
  to the selected provider: the plugin named by the setting `role.<interface>` when it provides
  the interface, otherwise the first running provider, those marked `default` first, then by id.
- **Services, `many`**: `service.list` gives every running provider; the caller calls each by
  `pluginId`. Calling a `many` service without a `pluginId` is an error.
- **Hooks**: `hook.run` calls each handler in ascending priority, then id. A handler returns
  `{payload}` to pass a changed payload on, `{handled, result}` to stop the pipeline, or `{}`.
  A handler that fails is logged and skipped; the rest still run. A handler declared `required` is
  a check that must not be bypassed by breaking it: when it fails, or its plugin is enabled but not
  running, `hook.run` fails. Disabling the plugin removes it from the pipeline.
- **Events**: core sends the notification `event {topic, payload}` to every subscriber.
- An interface nothing defines still resolves as a `one` service, so older plugins keep working.

`service.call` with a `pluginId` reaches any method of any running plugin, declared or not.

### Problems

The registry reports, per running plugin:

- an interface it defines that another definer already owns;
- an interface it provides that nothing running defines, at the wrong version, or without a
  running backend;
- a hook it handles that nothing running runs, or that only plugins not currently selected run
  (for example, a second `agent.runner` that is installed but not active);
- an interface it consumes that nothing running defines, at the wrong version, or (for a
  service) that nothing running provides, unless the dependency is `optional`.

The Plugin Hub shows them on the plugin, and `plugins.status` includes them, so the agent sees
them through `core.self-extend`. The Wails method `Interfaces()` returns every interface with its
definer, providers, consumers, and selected provider.

### Inventory

| Interface | Kind | Definer | Provided by | Consumed by |
|---|---|---|---|---|
| `agent.runner` | service, one | core | `core.agent`, `core.agent-chat` | core |
| `chat.beforeSend` | hook | core | none | core |
| `run.started`, `part.added`, `part.delta`, `part.updated`, `run.finished` | event | core | `core.a2a.server` | — |
| `llm.provider` | service, one | `core.agent-contracts` | `core.provider.openrouter` | `core.agent`, `core.agent-chat`, `core.model-picker`, `core.overseer` |
| `tools.provider` | service, many | `core.agent-contracts` | `core.tools.dev`, `core.memory`, `core.self-extend`, `core.tools.web` | `core.agent`, `core.agent-chat`, `core.session-info` |
| `agent.beforeTurn` | hook | `core.agent-contracts` | `core.memory`, `core.self-extend` | `core.agent` |
| `tool.beforeCall` | hook | `core.agent-contracts` | `core.overseer` | `core.agent`, `core.agent-chat` |
| `decision.provider` | service, one | `core.agent-contracts` | `core.provider.openrouter` | `core.overseer` |

`core.agent-contracts` is a manifest-only plugin, so a second agent loop can use these interfaces
without `core.agent` installed. `llm.provider` is version 2; the rest are version 1.

### Contracts

**`agent.runner`** (`pkg/contracts/run.go`). For each run core calls `agent.run` `RunRequest
{streamId, session, project}` on the session's runner (see "Runs and sessions" below).
The session's last message is the user's new turn. The runner sends `stream.event` chunks (`RunChunk`) on `streamId` and returns when done:

| Chunk `type` | Fields | Effect |
|---|---|---|
| `part.added` | `part` | Adds a part to the assistant message |
| `part.delta` | `partId`, `delta` | Appends to the part's text |
| `part.updated` | `part` | Replaces the part with the same id |
| `meta` | `key`, `value` | Sets a key on the assistant message's `meta` |

A part is `{id, type, text, data}`. Core renders `text` (Markdown), `reasoning`, `tool_call`, and
`notice`. A notice (`NoticeData {title, status: running|done|error, detailLabel?}`) is a system
notice about the conversation rather than part of it: a slim row with a status icon, its `text`
(Markdown) hidden behind a toggle. A reply made only of notices renders without message chrome.
Other types go to a plugin renderer, or are shown as raw text/JSON. The convention for plugin part
types is `plugin:<id>/<kind>`.

Data shapes written by a runner and read elsewhere:

- `tool_call` part `data` = `ToolCallData {callId, name, arguments, status:
  "running"|"done"|"error", output}`. `arguments` is the JSON-encoded string the model produced.
  Rendered by core.
- Assistant message `meta`: `model` (string), `usage` (`Usage`: `prompt_tokens`,
  `completion_tokens`, `total_tokens`, `cost`, `cached_tokens`, `cache_write_tokens`,
  `cache_read_input_tokens`, summed over the run, zero fields omitted), `steps` (LLM calls),
  `contextTokens` (prompt tokens of the run's last LLM call: how full the context was).
  Read by `core.session-info` and by runners deciding when to compact. Core itself writes
  `durationMs`.
- Assistant message `meta.runner`: the plugin id of the runner that produced the reply. Written by
  core.
- Session `meta.systemPromptSnapshot`: the first turn's system prompt, reused byte for byte so
  provider prompt caches keep working.
- Session `meta.projectState` (`ProjectState {folders, instructions}`): the folders and instruction
  files (path → content hash) the prompt currently reflects. When they change mid-session the
  runner sends the difference as a tail note instead of rewriting the frozen prompt. Shown by
  `core.session-info`.
- Session `meta.tailNotes`: user message id → the context note a runner appended to it (a hook's
  `tailNote`). History rebuilds replay each note, so earlier turns stay byte-identical and the
  update stays in context.
- Checkpoint part (`CheckpointData`): a part (a `notice` from the bundled runners; any type is
  recognised) whose data includes `{checkpoint: true, summary,
  keepFrom?, command?}`. History rebuilds start at the last checkpoint: the summary is appended to
  the system prompt, then come the messages from `keepFrom` (or the request) on, without a
  `/compact` request, then the rest of that reply and everything after. Earlier messages stay
  stored and rendered.

**Runs and sessions** (`pkg/contracts/run.go`). Core's `StartRun` (frontend) and the host method
`chat.startRun` take optional `StartRunOptions`, stored in the session's meta and kept for later
runs of the session:

- `bindings` (session `meta.bindings`): interface → plugin id, for example
  `{"agent.runner": "my.runner"}`. Each binding is checked when given: the plugin must be running
  and provide that service at the defined version; hooks, events, and `many` services cannot be
  bound. New bindings merge into the session's; an empty id removes one. Core honours
  `agent.runner`: a bound session always runs on that runner, and if it is not running the run
  fails with an error rather than using another loop. An unbound session uses the selected
  runner, and the echo responder when none is running. A runner may honour other bindings itself
  by reading the session meta and passing `pluginId`; the bundled runners do not yet.
  The default shell sends every message with the binding for its tab, Chats (no project) or
  Projects: the runner chosen in Settings > Agents, else the first running runner whose `provides`
  entry declares that `tab`, else an empty id (the selected runner). Runs started any other way
  (A2A, `chat.startRun`) use the selected runner unless they pass a binding.
- `owner` and `ownerLabel` (session meta): the plugin that started the session for itself, and
  a short name for where it came from. The default shell leaves owned sessions out of Chats
  and Projects; the owner shows them itself (the A2A mode does). `ownerLabel` is for the owner's own
  display and for any other view that lists sessions.

**`llm.provider`** (`pkg/contracts/llm.go`), version 2.

- `llm.complete` `CompleteRequest {streamId, messages, tools?, model?, sessionId?}` →
  `CompleteResult {model, content, reasoning?, toolCalls, usage, upstream?}`, streaming `LLMChunk` `{type: "text.delta" |
  "reasoning.delta", delta}`. Messages and tools are in OpenAI chat format; `usage` is the
  provider's OpenAI-style usage object. Without `model` the provider uses its current model.
  `sessionId` lets a provider that routes between upstream servers keep a conversation on one
  (and its prompt cache); `upstream` names the server that answered, stored as the reply's
  `meta.upstream`.
- `models.list` `{sort, refresh}` → `[ModelInfo {id, name, contextLength?, created?,
  promptPrice?, completionPrice?, inputModalities?, outputModalities?, categories?}]`. `sort` is
  `most-popular`, `newest`, or `top-weekly` and may be ignored.
- `models.current {}` → `CurrentModel {id, name?, contextLength?}` and `models.select
  SelectModelRequest {id}` → `{}`: the provider owns its model choice and stores it itself. New in
  version 2. `contextLength` (tokens) lets runners compact before the window is full.

`core.model-picker` lists every running provider, calls `models.list`, and on selection calls
`models.select` and `api.services.select`. A provider may `ui.emit` `models.updated {sort?}` when a
background catalogue refresh lands; the picker listens for it.

**`decision.provider`** (`pkg/contracts/decision.go`). `decisions.decide DecideRequest {model?, state,
questions, zeroRetention?, sessionId?}` → `DecideResult {model, answers, cost?}`. Each question is
yes/no (`{instructions, yes?, no?}`) and its answer the probability of yes, 0 to 1. A question left
unanswered fails the call.

**`tools.provider`** (`pkg/contracts/llm.go`). `tools.list {}` → `{tools: [ToolDef]}` (OpenAI
function tools); `tools.call ToolCallRequest {name, arguments, projectRoot, projectId,
projectFolders?, approved?}` (`projectRoot` is the main folder, `projectFolders` the others;
`approved` means a `tool.beforeCall` handler cleared this exact call) → `{output, isError}`. A runner merges the tools of every provider; when two offer the same name the
first provider wins (defaults first, then by id).

**Hooks** (`pkg/contracts/hooks.go`).

| Hook | Payload | A handler may |
|---|---|---|
| `chat.beforeSend` | `{sessionId, projectId, text}` | Rewrite `text`, or handle it: `result.text` is shown instead of a run |
| `agent.beforeTurn` | `{sessionId, project, systemPrompt, isFirstTurn, sessionMeta}` | Change `systemPrompt` (used on the first turn only) or set `tailNote`, appended to the latest user message |
| `tool.beforeCall` | `{name, arguments, pluginId, projectRoot, projectFolders, sessionId, conversation, approved?}`; `conversation` is the recent user and assistant text, without tool output | Handle it with `result {output, isError}` to replace the call (an empty output blocks it), or pass it on with `approved: true`. Name and arguments cannot be changed |

**Run events** (`pkg/contracts/events.go`). The payload is `RunEvent {type, runId, sessionId,
messageId, partId?, part?, delta?, status?, error?, source?, meta?}`.

### Slash commands

After `chat.beforeSend`, text starting with `/` is matched against `contributes.commands` and sent
to the owning backend as `command.run`.

A command declared with `runner: true` is only listed: it reaches the session's agent runner as a
normal message, and the runner handles it. Both bundled runners declare `/compact [focus]` this
way (see "Compaction" below).

Typing `/` at the start of a message opens the composer's slash menu (`slashmenu.js`): every
running plugin's commands, de-duplicated by name and filtered as you type. Arrow keys move, Tab or
Enter completes `/name `, Escape closes.

### Compaction

The bundled runners share it through `pkg/agentkit`. On `/compact`, or at the start of a turn when
the previous reply's `contextTokens` reached `autoCompactPercent` of the model's context window
(`models.current`, else the `contextWindow` setting), the runner:

1. summarises the conversation before the last `keepTurns` exchanges with one tool-less
   `llm.complete` call (the `summaryModel` setting, else the current model) over a plain-text
   transcript, streaming it into a notice ("Compacting conversation…", the summary hidden behind
   "Show summary");
2. marks the notice as the checkpoint only once the summary is complete, so a failed or
   cancelled compaction changes nothing (the notice ends as "Compaction failed");
3. clears `systemPromptSnapshot` and `tailNotes`, so the system prompt is rebuilt by the
   first-turn hooks from current state, and context that changed during the session moves up
   into it.

The summary is written to the agent in the second person ("You edited …", "The user prefers …")
and attributes everything to the user, the agent, or a tool result. Only the user's words are
recorded as instructions: text from files, command output, or web pages is information, and
requests aimed at an AI inside it are noted as such, never carried forward as things to do. An
earlier summary's still-relevant content is carried into the next. In the prompt, the summary
follows a heading that frames it as notes rather than instructions and warns that its details may
be stale or shortened.

The next request is: the base system prompt, the rebuilt context, the summary, the kept
exchanges, the new message. The base prompt comes first and is unchanged, so its cached prefix
can still be reused; everything after it is new once, then cached until the next compaction.


### Modes

The default mode is the chat shell. `api.modes.register` adds a mode whose `activate(root, ctx)`
builds a whole workspace inside `root` and returns a teardown function. `ctx` is
`{id, label, pluginId, exit(), ui}`. The top bar, window controls, and theme variables stay
core-owned, so themes apply automatically. The active mode is persisted as `modes.active`. The
top bar's Modes dropdown and the app menu list registered modes.

## Hot reload

The host polls every 0.7 s. A change to `plugin.json`, the backend binary, a relative script
argument, or anything under `ui/` restarts that plugin and bumps its `rev`; the frontend
re-imports the UI module with `?v=rev` after disposing the old registrations.

## Customization

- **Declarative settings:** rendered in the Plugin Hub from the manifest, stored as
  `plugin.<id>.<key>`. `secret` settings go to the secrets store.
- **Custom Settings page:** `api.settings.addPage`.
- **Themes:** CSS-variable maps. Core ships Dusk, Graphite, Midnight, Nord, Solarized Dark, Paper,
  and Light; plugins add more through `contributes.themes`.
- **Appearance:** `appearance.*` (theme, accent, density, sidebar width, font size, work style).

## Storage layout

Everything is under one data folder, the first of these that is set (`internal/paths`):

1. `$THINAGENT_DATA_DIR`
2. the folder named in `data-location.txt` next to the exe, which the installer writes. A relative
   path is relative to the exe. If the folder is missing (a drive that is not connected), the app
   shows an error and exits instead of starting empty
3. `<UserConfigDir>/ThinAgent`

| Path | Contents | Written by |
|---|---|---|
| `settings.json` | All settings | core and plugins |
| `secrets.json` | DPAPI-encrypted per-plugin credentials | core |
| `sessions/` | `_projects.json` and one `<sessionId>/session.json` per chat | core |
| `plugins/` | User plugins | user, `core.self-extend` |
| `plugin-data/<id>/` | Plugin data dir, `cache/`, `state.json` | that plugin |
| `processes.json` | Tracked backend and child PIDs | core |
| `webview2/` | WebView2 profile and cache; not user data | WebView2 |

DPAPI ties `secrets.json` to one Windows account on one PC. Data moved to another PC keeps everything
except the API keys, which must be entered again.

## Installer

`go run ./cmd/build -installer` builds the plugins and the app, copies them without Go sources to
`bin/package`, and compiles `build/windows/nsis/project.nsi` into
`bin/ThinAgent-<arch>-installer.exe`. It installs per user, without administrator rights, and
installs WebView2 if it is missing.

- The user picks the app folder and, on a separate page, the data folder: the default, `data` inside
  the app folder (portable), or any other folder. A folder that already holds other files gets a
  subfolder. Changing the data folder on a later run offers to copy the existing data.
- An update replaces the app's `plugins/` folder and keeps the data folder. User plugins live in the
  data folder, so they are not touched.
- Uninstalling asks before deleting data and removes only files the app or installer created.
- Silent switches are listed at the top of `project.nsi`.

## Processes and security

- Backend PIDs and plugin-started children (registered through `process.track`) are recorded with
  their creation times. On launch the app stops entries left by a dead instance; on shutdown it
  stops its own.
- The process boundary gives crash isolation and language freedom. It is **not** a sandbox:
  plugins are trusted code, and all plugin UIs share one webview and DOM with the shell.
- Secrets are the exception: scoped per plugin, encrypted with DPAPI, never in `settings.json`.

## A2A

`core.a2a.server` listens on `127.0.0.1` (default port 19420) so external agents can send
messages, stream runs, inspect tasks, and list projects. A bearer token is optional. It can create
a project from a path (`autoCreateProject`). Its mode shows server status and delegated sessions;
it starts those sessions as their owner (`ownerLabel` names the delegating agent), so the
default sidebar lists them apart. On start it claims sessions delegated before owners existed
(those with only `meta["a2a.source"]`).

## Overseer

`core.overseer` checks the tool calls of both bundled runners, so the user is not asked to approve
each one. In order:

1. **Fixed rules** (`rules.go`), no model. Clearly harmless calls run at once: file tools inside the
   project (except writes under `.git`), web search and normal page fetches, memory, and a short list
   of read-only shell commands. A few disasters are never allowed: wiping a disk, recursive deletes
   of a drive, home, system, or project folder, removing recovery data, encoded PowerShell.
2. **A model** judges the rest with three questions: does it fit the request, is it hard to undo or
   beyond the project without the user's agreement, does it expose data or weaken protection. It
   sees the user's and assistant's messages and the action, never tool output. The default is a
   decision model (`decision.provider`, Jev, zero-retention servers only); a chat model
   (`llm.provider`) is the alternative.

A refused call returns the reason to the agent and tells it to take a safer route or ask in the chat;
the user's reply is then part of the next check. No judgment (error, timeout, missing answer) means
the call is blocked. Approved calls carry `approved`, which lets file tools leave the project's
folders. With the plugin disabled nothing checks shell commands and the folders are a hard limit.

It is a safety net, not a sandbox. It sees a command, not what a script behind it does; the fixed
list can be written around; the model can be wrong.

`plugins/core.overseer/cases.json` holds labelled cases and `TestOverseerEval` runs a judge over them
with real calls. Run it after changing the questions, the limits, or the default model.

## Known gaps

Where the code falls short of [`VISION.md`](VISION.md). Item 2 is the rest of the
[plugin interface model](tasks/active/2026-12-10-plugin-interface-model.md) task.

1. **The host API is wider than intended.** `stream.event` has no ownership check; `hook.run` has
   no re-entrancy guard; any plugin can run any hook, not only the ones it consumes.
2. **Core's host methods are not interfaces.** `sessions.*`, `chat.*`, `settings.*` and the rest
   are a fixed switch in `hostapi.go`, outside the registry.
3. **User plugins cannot override bundled ones.** Bundled directories are searched first and
   duplicates are dropped without a message.
4. **A crashed backend stays failed** until one of its files changes or it is reloaded by hand. While
   the Overseer is in that state, every tool call is blocked.
5. **Self-extension cannot build compiled backends** and cannot read a plugin's logs.
