# Architecture

This file describes **how the code works today**, including where it falls short of the goal.
Where the project is going is in [`VISION.md`](VISION.md); the work to get there is in
[`tasks/`](tasks/README.md).

## Overview

```mermaid
flowchart LR
  subgraph App["the app (one process)"]
    Shell["window<br/>regions · views · actions"]
    Ops["operations<br/>Host.Do"]
    Core["core<br/>chats · projects · runs · agents<br/>settings · secrets · storage"]
    subgraph CP["core plugins (compiled in)"]
      Engine["core.agent"]
      LLM["core.provider.openrouter"]
      Tools["core.tools.dev · core.tools.web · core.mcp<br/>core.memory · core.self-extend"]
      Overseer["core.overseer"]
      Other["core.git · core.session-info<br/>core.model-picker · core.a2a.server"]
    end
  end
  TP["third-party plugins<br/>(folders, own processes)"]
  Shell --> Ops --> Core
  TP -->|"overrides"| Ops
  TP -->|"api.core.override"| Shell
  TP -->|"replaces"| CP
  Core -->|agent.runner| Engine
  Engine -->|llm.provider| LLM
  Engine -->|tools.provider| Tools
  Engine -->|tool.beforeCall| Overseer
  CP --> Ops
```

There are three kinds of thing:

- **Core**: the app process. Go services in `internal/` and the embedded frontend in
  `frontend/src/`. It knows chats, projects, runs, and agents, and it runs plugins.
- **Core plugins**: the parts that make up the default product (the agent engine, the model
  provider, tools, panels). Go packages in `core/`, compiled into the exe. Settings shows them by
  topic, not as plugins.
- **Third-party plugins**: folders with a `plugin.json` in the user's plugins folder, written by the
  user, by someone else, or by an agent. The Plugins page is about these only.

Core plugins and third-party plugins have the same manifest, speak the same protocol, and use the
same host API. The difference is how they ship, and which way replacement goes: **a third-party plugin
can wrap or replace anything core or a core plugin does.** See
[Changing what the app does](#changing-what-the-app-does).

## Core

Go (`internal/`):

| Area | Owns | Where |
|---|---|---|
| Chat domain | `Project` (a main folder, where commands start, plus optional other folders), `Session`, `Message`, `Part`; the `Run` state machine and run events (`StartRun`, `RetryRun`, which re-runs the last user message and replaces the reply after it); slash-command routing; `Storage` and its on-disk form, one folder per session | `internal/chat` |
| Operations | Everything core does on request, by name, and the override chain (`operations.go`); the operations themselves (`hostops.go`, `chatops.go`) | `internal/plugins` |
| Agents | The list of agents, defaults per tab, resolving an agent to an engine (`agents.go`); running a turn (`runner.go`) | `internal/plugins` |
| Plugin host | Discovery, manifest parsing, start/stop, replacement, hot reload (`lifecycle.go`, `transport.go`); the interface registry: definitions, provider resolution, hook pipeline, event fan-out, problems (`registry.go`); serving `/plugins/<id>/ui/**` | `internal/plugins` |
| Settings | Flat dotted-key JSON store (`appearance.*`, `agents.*`, `plugin.<id>.*`, `role.<interface>`, `plugins.disabled`) | `internal/settings` |
| Secrets | Per-plugin credentials, DPAPI-encrypted | `internal/secrets` |
| Ops | Data layout, child-process registry and orphan reaping, name/version constants | `internal/paths`, `internal/procreg`, `internal/appinfo` |
| Wiring | Window, Wails services, folder dialog, the `-safe` flag | `main.go` |

`pkg/rpc` is the JSON-RPC peer, `pkg/sdk` is the Go plugin SDK, `pkg/contracts` holds the wire
types of every interface, and `pkg/agentkit` is the loop code agent engines share (history
rebuild, tool discovery and calls, the streaming LLM/tool loop). All are importable by plugins.
`core/core.go` lists the core plugins; they import only `pkg/`.

Frontend (`frontend/src`):

| File | Owns |
|---|---|
| `parts.js` | The registry of regions, views, and actions, and their overrides |
| `operation.js` | The one way the frontend asks core for something (`operation(name, params)`) |
| `main.js` | Top bar, sidebar (projects, sessions, title search, rename), thread rendering, composer, run-event handling, Copy and Retry actions |
| `agents.js` | The agent selector in the composer, and Settings > Agents |
| `topics.js`, `pluginsettings.js` | Settings pages by topic with a card per plugin; the controls of declared settings |
| `settings.js` | Stored settings, appearance, themes, the Settings page and its list of pages |
| `hub.js` | The Plugins page: third-party plugins, what each changes, and what plugins can change |
| `projectdialog.js` | Edit project dialog: name, folders, which one is main |
| `inlineedit.js`, `scrollbutton.js`, `slashmenu.js` | Inline rename field; the scroll-to-bottom button (auto-scroll follows the stream only while the view is at the bottom); the composer's slash-command menu |
| `markdown.js`, `toolcard.js`, `notice.js` | Renderers for `text`, `tool_call`, and `notice` parts |
| `plugins.js` | Plugin UI loader and the `api` object |
| `modes.js` | Full-window mode registry and lifecycle |
| `inspector.js` | Inspector section registry and panel |
| `views.js`, `widgets.js`, `menu.js` | View switching, DOM helpers, app menu and About |

## Changing what the app does

The rule: when core does something one way, a plugin can say to do it another way. There are five ways
in, from narrow to wide.

| To change | Use | Scope |
|---|---|---|
| Who answers | `contributes.agents` in the manifest | An agent; the id of a built-in one redefines it |
| What the window shows or does | `api.core.override(name, fn)` in the UI module | A region, view, or action |
| What core does for anyone who asks | `overrides` in the manifest | An operation |
| One of the app's own plugins | `replaces` in the manifest | The whole plugin |
| The whole workspace | `api.modes.register`, or overriding the region `window` | — |

Plugins > Extension points lists every name and which plugins override it.

### Operations

Everything core does on request is a named operation in `Host.ops`: `sessions.list`, `chat.startRun`,
`settings.put`, `storage.session.save`, and so on. The frontend, core plugins, and third-party plugins
all go through `Host.Do(ctx, caller, name, params)`, so an override holds for every caller.

A plugin lists operations under `overrides`, with an optional `priority` (ascending, then by id).
Its backend receives `override.run {operation, params, caller}` and answers:

- `{handled: true, result}`: done, this is the result;
- `{params}`: go on, with these params instead;
- `{}`: go on.

"On" is the next plugin in line, then core. When a plugin that overrides an operation calls that
operation itself, the call starts *after* it in line, so it reaches what it wraps and never itself.
`onBehalfOf` in the params then names the caller to act for, which matters for operations about the
caller's own data (`settings.get`, `secrets.get`, `state.*`). An override that returns an error fails
the operation, naming the plugin. One whose process dies is passed over.

Storage is an operation too: `chat.Storage` is wrapped so that each step goes through `storage.*` when
something overrides it, and straight to disk when nothing does. Overriding them all moves chats and
projects elsewhere.

**What cannot be overridden** is what runs plugins in the first place: `plugins.*`, `process.*`,
`stream.event`, `core.operations`, and `log`, plus turning a plugin on or off, opening the window, and
finding the data folder. That is what guarantees that a plugin can always be turned off. The list is
fixed by `TestEveryOperationCanBeOverridden`, which also checks that all the others can be.

### Regions, views, and actions

`frontend/src/parts.js` names the parts of the interface:

- a **region** is an area of the window (`sidebar`, `chat.composer`, `topbar`). An override is
  `(next, root, ctx) => cleanup`. Core's own children stay in the document, hidden, while a plugin draws
  in `root`, so core code can go on updating them; `next(el)` moves them into `el`.
- a **view** builds or describes something (`chat.message`, `chat.toolCard`, `settings.pages`). An
  override is `(next, ...args) => result`.
- an **action** is something the app does (`chat.send`, `view.show`, `app.key`). Same form.

The newest override runs first. One that throws is logged with its plugin's name and skipped, so core's
version is used; if it had already called `next()`, that result stands, so nothing happens twice.
Everything is undone when the plugin stops.

A plugin that draws `chat.message` itself can give the element an `_update(message)` function, called as
the reply grows. Without one the message is built again.

### Replacing a plugin

A plugin with `"replaces": ["core.git"]` stands in for that plugin while it runs. The original stops
(state `replaced`), calls addressed to its id go to the replacement, agents that name its tools get the
replacement's, and its hooks, `required` ones included, leave the pipeline. When the replacement is
turned off, fails to start, or dies, the original starts again.

An id that is already in use is an error that points to `replaces`, never a silent takeover.

### Safe mode

`ThinAgent.exe -safe` starts without third-party plugins and without changing which are turned on. It is
the way back from a plugin that makes the app unusable.

## Agents

An agent is data (`pkg/contracts/agent.go`): name, description, instructions, tools, model, provider,
and an engine. The engine is the `agent.runner` plugin that runs it; empty means the
selected one. Tools are `"*"`, a `tools.provider` plugin's id for all of its tools, or tool names.

Agents come from core plugins, then third-party plugins, then the user (`agents.custom` in the
settings); a later one takes the place of an earlier one with the same id. `core.agent` contributes
**Coding** (all tools, the default for Projects) and **Chat** (web and MCP tools, the default for Chats). A
third-party engine that no agent uses is listed as an agent of its own.

A chat's agent is its session's `meta.agent`, else the default of its tab: the user's choice
(`agents.default`), else the first agent whose `tab` says so, else any that can run. A chosen agent that
is gone or whose engine is not running is an error that says so, never a silent substitute. With no
agent at all, the run fails and points to Settings > Agents.

On first start after an update, the settings of the two earlier runner plugins (`core.agent`,
`core.agent-chat`) are turned into changes to these agents (`carryOverAgentSettings`). The old settings
stay in place.

## Core plugins

| Plugin | Settings page | Provides | UI |
|---|---|---|---|
| `core.agent` | Agents | `agent.runner`, the engine. Runs whichever agent it is given: builds the prompt from the agent's instructions, the date, and the project's folders with each folder's `AGENTS.md` (or `CLAUDE.md`); offers the agent's tools; runs the `agent.beforeTurn`, `tool.beforeCall`, and `agent.afterStep` hooks; freezes the system prompt per session and agent; stores tail notes; compacts on `/compact` or near the context limit, also in the middle of a run; has no step limit (see [Long runs](#long-runs)). Loop from `pkg/agentkit`. Contributes the agents Coding and Chat | — |
| `core.provider.openrouter` | Models | `llm.provider`. OpenRouter streaming, tool calls, model catalogue, usage and cost. Keeps each chat on one upstream provider (`session_id`), skips providers without cached-input pricing or below an uptime floor, and reports which upstream answered. Also `decision.provider`, through OpenRouter's alpha decisions endpoint (default model `typesafe/jev-1.14`). The API key is entered by hand or comes from [sign-in](#openrouter-sign-in) | Sign-in button below the API key field |
| `core.model-picker` | Models | — | Composer model picker across every `llm.provider`: catalogues, favorites, choosing the model and provider |
| `core.tools.dev` | Tools | `tools.provider`. `read_file`, `write_file`, `edit_file`, `list_dir`, `grep_search`, `run_shell`. Every tool refuses without a project; file tools stay inside its folders unless a `tool.beforeCall` handler approved the call. `run_shell` only starts in the main folder: the command itself is not confined | — |
| `core.tools.web` | Tools | `tools.provider`. `web_search` (Tavily or Brave Search, API key in its settings) and `web_fetch` (a page's readable text; local and private-network addresses refused unless allowed) | — |
| `core.mcp` | Integrations | `tools.provider`. The tools of the MCP servers the user added. See [MCP servers](#mcp-servers) | Its Settings card: the list of servers |
| `core.overseer` | Tools | `tool.beforeCall`, required: checks each tool call before it runs. `agent.afterStep`: redirects or stops a run that makes no progress. See [Overseer](#overseer) | Inspector: the chat's checked actions, redirects, and stops |
| `core.self-extend` | Tools | `tools.provider` and `agent.beforeTurn`. Plugin guide (including every overridable part and operation), plugin status, file access inside the user plugins directory | — |
| `core.memory` | Memory | `tools.provider` and `agent.beforeTurn`. Global and project Markdown memories, indexed in the prompt | Inspector |
| `core.git` | Panels | `git.status`, `git.diff` for its own UI | Inspector: branch, ahead/behind, line stats, diff viewer |
| `core.session-info` | Panels | — | Usage badges, composer context/cost pill, Inspector sections including the tool list from every `tools.provider`, context use against the provider's window (`models.current`), and a Compact now button |
| `core.a2a.server` | Integrations | Local A2A HTTP server; subscribes to run events | A2A mode |

A core plugin is an `sdk.Core`: its `plugin.json` and `ui/` embedded, and an `sdk.Plugin` that serves the
same JSON-RPC protocol over an in-memory pipe instead of stdio. A panic in one becomes an error of that
call. A core plugin can be turned off in Settings; the ones the product depends on say what is lost
(`offNote`) and ask first.

`examples/plugins/` holds small third-party plugins to copy from. They are not part of the app.

`cmd/a2a-mcp` is a separate stdio MCP server that bridges MCP clients to the A2A plugin. It is not
a plugin and not part of the app binary.

## Plugin contract

### Discovery

Core plugins come from `core.Plugins()`. Third-party plugins are folders in, in this order:

1. each folder in `$THINAGENT_PLUGIN_DIRS`, for developing one elsewhere
2. `<data folder>/plugins`, the user's plugins folder

A second plugin with an id already in use fails with an error.

### Manifest

```json
{
  "id": "example.plugin",
  "name": "Example",
  "version": "0.1.0",
  "apiVersion": "0",
  "backend": { "command": "bin/example", "args": [] },
  "ui": { "entry": "ui/index.js" },
  "replaces": ["core.git"],
  "overrides": [{ "operation": "session.delete", "priority": 0 }],
  "settingsPage": "tools",
  "defines": [{ "interface": "example.search", "kind": "service", "cardinality": "many", "version": 1 }],
  "provides": [
    { "interface": "tools.provider", "version": 1 },
    { "interface": "agent.beforeTurn", "version": 1, "priority": 50 },
    { "interface": "run.finished", "version": 1 }
  ],
  "consumes": [{ "interface": "llm.provider", "version": 1, "optional": true }],
  "contributes": {
    "commands": [{ "name": "example", "description": "Do a thing" }],
    "agents": [{ "id": "reviewer", "name": "Reviewer", "prompt": "You review code.", "tools": ["read_file"] }],
    "settings": [{ "key": "enabled", "type": "bool", "label": "Enabled", "default": true }],
    "themes": [{ "id": "nord", "label": "Nord", "dark": true, "vars": { "bg": "#2e3440" } }]
  }
}
```

Every part is optional. `backend.command` is relative to the plugin directory (`.exe` is appended
on Windows); a bare name such as `node` or `python` is looked up on `PATH`. `replaces` and
`overrides` are described under [Changing what the app does](#changing-what-the-app-does), `agents`
under [Agents](#agents). `settingsPage` puts the plugin's card on a Settings page (`agents`, `models`,
`tools`, `memory`, `panels`, `connections`, or a new name, which makes a page); `offNote` is what the
user is told before turning it off. Setting types are `bool`, `string`, `number` (with `min`/`max`/`step`), `enum`, and `secret`.
A command takes `name`, `description`, optional `usage`, and optional `runner: true` (see
[Slash commands](#slash-commands)).

`defines` entries need `interface` and `kind` (`service`, `hook`, `event`); `cardinality` (`one`,
`many`) applies to services and defaults to `one`; `version` defaults to 1. `provides` entries take
an optional `version`, `default` (services), `priority` and `required` (hooks), and `description`. A definition
may have a `label` and a `settingsPage`: what to call it, and where the user chooses between several
providers of a `one` service. `consumes`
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
| `agent.run` `{streamId, session, project, agent}` | Sent to the engine of the session's agent for each run |
| `override.run` `{operation, params, caller}` | For each operation the plugin overrides |
| `hook.run` `{hook, payload}` | For each hook the plugin provides |
| `command.run` `{command, args, sessionId}` | For a slash command the plugin declares |
| `event` `{topic, payload}` | Notification for each event the plugin provides (subscribes to) |
| `stream.event` `{streamId, payload}` | Chunks of a stream the plugin started with `service.stream` |
| anything else | Forwarded from another plugin's `service.call` (for example `tools.list`, `llm.complete`), or from the plugin's own UI `api.call` |

Plugin to host: every [operation](#operations) by its name. `core.operations` lists them with a
description. The scope the host enforces, where there is one:

| Method | Scope |
|---|---|
| `settings.get`, `settings.set`, `state.get`, `state.set` | The calling plugin's own keys. `settings.all` and `settings.put` reach every setting |
| `secrets.get` | The calling plugin's own secrets. `secrets.set` and `secrets.has` take a `pluginId` |
| `chat.startRun` `{sessionId?, projectId?, text, agent?, owned?, ownerLabel?}` | Any session. `owned` makes the caller the session's owner; it cannot name another plugin |
| `service.call`, `service.stream` `{interface?, pluginId?, method, params}` | Any running plugin and any method. With `interface` the selected provider is used (see [Resolution](#resolution)); with `pluginId` the selection is bypassed. `role` is accepted as the old name of `interface` |
| `hook.run` `{hook, payload, skip?}` → `{handled, pluginId, result}` | Any hook pipeline; `skip` lists plugins to leave out |
| `stream.event` `{streamId, payload}` | Routed by `streamId` only |
| `ui.emit` `{name, data}` | Event to this plugin's own UI |
| `process.track`, `process.untrack` | Child PID must belong to the calling backend |

### UI API

A plugin UI module exports `activate(api)` and may return a cleanup function. Everything registered
through `api` is removed on reload or disable.

| API | Purpose |
|---|---|
| `api.core.override(name, fn)`, `parts()` | Wrap or replace a region, view, or action; list them |
| `api.core.call(name, ...args)`, `operation(name, params)` | Run an action or view; a core operation, as this plugin |
| `api.core.state()`, `onState(cb)` | What the app shows: projects, sessions, the open one, tab, view, running replies, agents |
| `api.topbar.add(el, {side, order})` | Element in the top bar |
| `api.composer.add(el, {order})` | Control in the bar under the composer |
| `api.messages.decorate(fn)` | Add UI to each rendered message |
| `api.messages.registerRenderer(type, fn)` | Render a message part type (or `"*"`). Newest registration wins |
| `api.inspector.addSection(def)` | Section in the right-side Inspector |
| `api.settings.all/get/set/onChange`, `addPage(section)` | Own settings (declared ones with defaults; `get` also reads undeclared keys the plugin stored); custom Settings page, which replaces a page with the same id |
| `api.modes.register({id, label, activate(root, ctx)})` | Full-window mode |
| `api.chat.getSession()`, `onSessionChange(cb)`, `onEvent(cb)` | Observe the open session; every event of every run |
| `api.chat.send(text)` | Send text in the open chat as if the user typed it (runs on the chat's agent); rejects when no chat is open or a reply is running |
| `api.ui` | Core `el` and widget helpers, `markdown()`, `toolCard()` |
| `api.storage.get/set/delete(key)` | Per-plugin JSON state (`plugin-data/<id>/state.json`) |
| `api.events.on(name, cb, {plugin?})` | Events from this plugin's backend (`ui.emit`), or from another plugin's with `plugin` |
| `api.call(method, params)` | Call this plugin's own backend |
| `api.services.list(iface)`, `active(iface)` | Running providers of an interface; the selected provider |
| `api.services.call(iface \| {pluginId}, method, params)` | Call another plugin's service, resolved like `service.call` |
| `api.services.select(iface, pluginId)` | Choose the provider of a cardinality-one service (`role.<iface>`), checked like a binding |
| `api.services.onChange(cb)` | Plugins started, stopped or reloaded, a provider was selected, or a plugin's settings changed |
| `api.requestRender()` | Re-render the thread |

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
subscribes to every event.

Core defines the interfaces of the default product (`internal/plugins/registry.go`), including those
between core plugins, so an engine or a provider can be swapped without taking a definition with it.
Plugins define more for each other.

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
  `{payload}` to change fields of the payload for those after it (fields it leaves out stay as they are), `{handled, result}` to stop the pipeline, or `{}`.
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

The Plugins page and Settings show them on the plugin, and `plugins.status` includes them, so an agent
sees them through `core.self-extend`. The Wails method `Interfaces()` returns every interface with its
definer, providers, consumers, and selected provider.

### Inventory

| Interface | Kind | Provided by | Consumed by |
|---|---|---|---|
| `agent.runner` | service, one | `core.agent` | core |
| `chat.beforeSend` | hook | none | core |
| `run.started`, `part.added`, `part.delta`, `part.updated`, `run.finished` | event | `core.a2a.server` | — |
| `llm.provider` | service, one | `core.provider.openrouter` | `core.agent`, `core.model-picker`, `core.overseer` |
| `tools.provider` | service, many | `core.tools.dev`, `core.memory`, `core.self-extend`, `core.tools.web`, `core.mcp` | `core.agent`, `core.session-info` |
| `agent.beforeTurn` | hook | `core.memory`, `core.self-extend` | `core.agent` |
| `tool.beforeCall` | hook | `core.overseer` | `core.agent` |
| `agent.afterStep` | hook | `core.overseer` | `core.agent` |
| `decision.provider` | service, one | `core.provider.openrouter` | `core.overseer` |

Core defines all of them. `llm.provider` is version 2; the rest are version 1.

### Contracts

**`agent.runner`** (`pkg/contracts/run.go`). For each run core calls `agent.run` `RunRequest
{streamId, session, project, agent}` on the engine of the session's agent (see [Agents](#agents)). An
engine follows `agent`: its prompt, tools, and model; `agent.options` are its own.
The session's last message is the user's new turn. The runner sends `stream.event` chunks (`RunChunk`) on `streamId` and returns when done:

| Chunk `type` | Fields | Effect |
|---|---|---|
| `part.added` | `part` | Adds a part to the assistant message |
| `part.delta` | `partId`, `delta` | Appends to the part's text |
| `part.updated` | `part` | Replaces the part with the same id |
| `meta` | `key`, `value` | Sets a key on the assistant message's `meta` |

A part is `{id, type, text, data}`. Core renders `text` (Markdown, with tables), `reasoning`, `tool_call`, and
`notice`. A notice (`NoticeData {title, status: running|done|error, detailLabel?, agentNote?}`) is a system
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
- Assistant message `meta.runner`, `meta.agent`, `meta.agentName`: the engine and the agent that
  produced the reply. Written by core.
- Session `meta.systemPromptSnapshot`: the first turn's system prompt, reused byte for byte so
  provider prompt caches keep working.
- Session `meta.promptAgent`: which agent, and which version of it, the frozen prompt was built for.
  Another agent, or a change to its instructions, builds a new one.
- Session `meta.projectState` (`ProjectState {folders, instructions}`): the folders and instruction
  files (path → content hash) the prompt currently reflects. When they change mid-session the
  runner sends the difference as a tail note instead of rewriting the frozen prompt. Shown by
  `core.session-info`.
- Session `meta.tailNotes`: user message id → the context note a runner appended to it (a hook's
  `tailNote`). History rebuilds replay each note, so earlier turns stay byte-identical and the
  update stays in context.
- Checkpoint part (`CheckpointData`): a part (a `notice` from `core.agent`; any type is
  recognised) whose data includes `{checkpoint: true, summary,
  keepFrom?, command?, resume?}`. History rebuilds start at the last checkpoint: the summary is appended to
  the system prompt, then come the messages from `keepFrom` (or the request) on, without a
  `/compact` request, then the rest of that reply and everything after. Earlier messages stay
  stored and rendered.

**Runs and sessions** (`pkg/contracts/run.go`). Core's `StartRun` (frontend) and the host method
`chat.startRun` take optional `StartRunOptions`, stored in the session's meta and kept for later
runs of the session:

- `agent` (session `meta.agent`): the id of the agent to use from now on. It must exist and its engine
  must be running. Absent keeps the session's; an empty id goes back to the default of its tab.
  Sessions from earlier versions may have `meta.bindings["agent.runner"]` instead, which is still
  read.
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

#### OpenRouter sign-in

`core/openrouter/signin.go` is OpenRouter's OAuth PKCE flow. `auth.start` opens the browser and returns;
OpenRouter sends the user back to `http://localhost:<free port>/callback`, and the code from there is
exchanged for an ordinary API key, saved as the `apiKey` secret in place of the previous one. The port is
open only while a sign-in waits, 10 minutes at most. The UI reads `auth.status` when `auth.changed` is
emitted, and `auth.cancel` ends the wait. Sign-in is offered only while the base URL is OpenRouter's.
Clearing the key does not revoke it at OpenRouter.

**`decision.provider`** (`pkg/contracts/decision.go`). `decisions.decide DecideRequest {model?, state,
questions, zeroRetention?, sessionId?}` → `DecideResult {model, answers, cost?}`. Each question is
yes/no (`{instructions, yes?, no?}`) and its answer the probability of yes, 0 to 1. A question left
unanswered fails the call.

**`tools.provider`** (`pkg/contracts/llm.go`). `tools.list {}` → `{tools: [ToolDef]}` (OpenAI
function tools); `tools.call ToolCallRequest {name, arguments, projectRoot, projectId,
projectFolders?, approved?}` (`projectRoot` is the main folder, `projectFolders` the others;
`approved` means a `tool.beforeCall` handler cleared this exact call) → `{output, isError}`. A runner merges the tools of every provider; when two offer the same name the
first provider wins (defaults first, then by id). A provider whose tools change while it runs may
`ui.emit` `tools.updated`; `core.session-info` listens for it.

**Hooks** (`pkg/contracts/hooks.go`).

| Hook | Payload | A handler may |
|---|---|---|
| `chat.beforeSend` | `{sessionId, projectId, text}` | Rewrite `text`, or handle it: `result.text` is shown instead of a run |
| `agent.beforeTurn` | `{sessionId, project, systemPrompt, isFirstTurn, sessionMeta}` | Change `systemPrompt` (used on the first turn only) or set `tailNote`, appended to the latest user message |
| `tool.beforeCall` | `{name, arguments, pluginId, projectRoot, projectFolders, sessionId, conversation, approved?}`; `conversation` is the recent user and assistant text, without tool output | Handle it with `result {output, isError}` to replace the call (an empty output blocks it), or pass it on with `approved: true`. Name and arguments cannot be changed |
| `agent.afterStep` | `{sessionId, step, calls, notes, conversation}`; `calls` are the latest finished tool calls with the start of their output and a hash of all of it, `notes` what the run was told before | Set `note`, a message to the agent before its next step, or `stop`, the reason to end the run |

**Run events** (`pkg/contracts/events.go`). The payload is `RunEvent {type, runId, sessionId,
messageId, partId?, part?, delta?, status?, error?, source?, meta?}`.

### Answers that are cut off

An `llm.provider` sets `cutOff` in the result of `llm.complete` when an answer ended before the model was
done: `length` (the model's output limit), `filter` (a content filter), or `error` (the provider failed or
the connection was lost; `cutOffDetail` says how). What arrived is still returned. OpenRouter's counts as
complete only with a finish reason or `[DONE]`.

`agentkit.Loop` never runs the tool calls of such an answer, since they may be half-written. After `length`
and `error` it tells the agent to go on where it stopped, up to five times in a row; the user sees a notice.
After that, and after `filter`, the reply ends as an error that says it is incomplete, and
`agentkit.History` tells the agent so on the next turn. A summary for compaction that is cut off is not used.

### Saving a running reply

A reply is written to its session every three seconds while it changes (less often when a chat is so large
that saving is slow), and once more when it ends. Closing the app ends its runs and saves them as
`interrupted`. After a crash the stored reply still says `streaming`; a session is read with such a reply,
which no run is writing, as `interrupted`. Tool calls left open get an error result that says the outcome
is unknown, and `agentkit.History` tells the agent that the reply was cut off.

Changes to a stored session read it, change it, and write it back under one lock (`editMu` in
`internal/chat/service.go`). A plugin that overrides a `storage.*` operation is called with that lock held,
so it must not wait for `session.*` or `chat.*` operations there; other `storage.*` operations are fine.

### Slash commands

After `chat.beforeSend`, text starting with `/` is matched against `contributes.commands` and sent
to the owning backend as `command.run`.

A command declared with `runner: true` is only listed: it reaches the session's agent runner as a
normal message, and the runner handles it. `core.agent` declares `/compact [focus]` this
way (see "Compaction" below).

Typing `/` at the start of a message opens the composer's slash menu (`slashmenu.js`): every
running plugin's commands, de-duplicated by name and filtered as you type. Arrow keys move, Tab or
Enter completes `/name `, Escape closes.

### Compaction

`core.agent` does it through `pkg/agentkit`, which other engines can use. On `/compact`, or at the start of a turn when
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


### Long runs

A run has no step limit: it goes on until the model answers without calling a tool. `pkg/agentkit`
keeps that workable in two ways.

- **Compaction on the way.** After each step the size of the next request is estimated. Once it passes
  `autoCompactPercent` of the context window, everything so far, the current reply included, is
  summarised into a checkpoint with `resume: true`. The run goes on from the system prompt with the
  summary, the user's request word for word, and a note to continue rather than start over. If the
  summary fails, the run continues as it was and tries again some steps later.
- **`agent.afterStep`.** Plugins can send the agent a note or end the run. A note becomes a separate
  message marked `[Automatic message from the app]`, which the system prompt explains; it is stored as
  `agentNote` on a notice, so the user sees it and later turns replay it. An ended run gets one last
  model call, whose tool calls are ignored, to report to the user.

What to redirect or stop is the [Overseer](#overseer)'s decision, or that of any plugin with this hook.
With none, a run ends only when the model or the user ends it.

### Modes

The default mode is the chat shell. `api.modes.register` adds a mode whose `activate(root, ctx)`
builds a whole workspace inside `root` and returns a teardown function. `ctx` is
`{id, label, pluginId, exit(), ui}`. The top bar, window controls, and theme variables stay in
place, so themes apply automatically. The active mode is persisted as `modes.active`. The
top bar's Modes dropdown and the app menu list registered modes.

## Hot reload

The host polls every 0.7 s. A change to `plugin.json`, the backend binary, a relative script
argument, or anything under `ui/` restarts that plugin and bumps its `rev`; the frontend
re-imports the UI module with `?v=rev` after disposing the old registrations.

## Customization

- **Declarative settings:** rendered from the manifest, on the Settings page the plugin names and on
  the Plugins page for third-party ones, stored as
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
| `plugins/` | Third-party plugins | user, `core.self-extend` |
| `plugins-removed/` | Plugins removed on the Plugins page | core |
| `plugin-data/<id>/` | Plugin data dir, `cache/`, `state.json` | that plugin |
| `processes.json` | Tracked backend and child PIDs | core |
| `webview2/` | WebView2 profile and cache; not user data | WebView2 |

DPAPI ties `secrets.json` to one Windows account on one PC. Data moved to another PC keeps everything
except the API keys, which must be entered again.

## Installer

`go run ./cmd/build -installer` builds the app, copies it to `bin/package`, and compiles `build/windows/nsis/project.nsi` into
`bin/ThinAgent-<arch>-installer.exe`. It installs per user, without administrator rights, and
installs WebView2 if it is missing.

- The user picks the app folder and, on a separate page, the data folder: the default, `data` inside
  the app folder (portable), or any other folder. A folder that already holds other files gets a
  subfolder. Changing the data folder on a later run offers to copy the existing data.
- An update replaces the exe and keeps the data folder, third-party plugins included. It removes the
  `plugins/` folder next to the exe that earlier versions installed.
- Uninstalling asks before deleting data and removes only files the app or installer created.
- Silent switches are listed at the top of `project.nsi`.

## Processes and security

- Backend PIDs and plugin-started children (registered through `process.track`) are recorded with
  their creation times. On launch the app stops entries left by a dead instance; on shutdown it
  stops its own.
- A third-party backend is a process of its own: crash isolation and language freedom. It is **not** a
  sandbox: plugins are trusted code, all plugin UIs share one webview and DOM with the shell, and a
  plugin can override any operation, `secrets.set` included. Installing one means trusting it.
- Secrets are the exception: scoped per plugin, encrypted with DPAPI, never in `settings.json`.

## A2A

`core.a2a.server` listens on `127.0.0.1` (default port 19420) so external agents can send
messages, stream runs, inspect tasks, and list projects. A bearer token is optional. It can create
a project from a path (`autoCreateProject`). Its mode shows server status and delegated sessions;
it starts those sessions as their owner (`ownerLabel` names the delegating agent), so the
default sidebar lists them apart. On start it claims sessions delegated before owners existed
(those with only `meta["a2a.source"]`).

## MCP servers

`core.mcp` (`core/mcpclient`) is a Model Context Protocol client, built on the official Go SDK. The
user adds servers under Settings > Integrations, with a form or by importing the `mcpServers` JSON that
other MCP clients use. A server is a local program (stdio) or remote (streamable HTTP, or the older SSE).

- **Tools** are offered as `mcp__<server>__<tool>`, shortened with a hash above 64 characters. An agent
  gets them through `*`, `core.mcp`, or a tool's name; each can be turned off in the server list. The
  [Overseer](#overseer) judges every call with its model, since what a server says about its own tools
  is not proof. Results are text, up to 32 KB; images and audio are only mentioned.
- **Connections** start with the plugin. A run waits up to 15 seconds for servers that are starting.
  Nothing polls: a lost connection is made again by the next call or run, a failed one at most every 30
  seconds. Local servers run in a Windows job object, so their child processes end with them, also when
  the app crashes.
- **Storage:** the setting `plugin.core.mcp.servers` has everything but the values of environment
  variables and headers, the OAuth client secret, and tokens, which are in the secrets store. Arguments
  and URLs are not encrypted. No method of the plugin returns a secret.
- **Sign-in** follows the MCP authorization specification: discovery, automatic client registration or
  a configured client ID, PKCE, refresh. The browser opens only on the button Sign in, and returns to
  `http://localhost:19421/callback`. Servers with an `Authorization` header, and SSE ones, do not use it.

## Overseer

`core.overseer` checks the tool calls of every agent `core.agent` runs, so the user is not asked to approve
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

**Progress.** After each step (`progress.go`) it looks for calls in a row that repeat earlier ones and
return the same results, and for a row of failures. On such a sign, and every 25 steps without one, the
same judge is asked whether the agent is stuck; it sees the calls and whether each failed or repeated a
result, not the output. A stuck agent gets a note. If it is still stuck after two notes, the run is
stopped. Without a judge, only the signs count; and twelve quick repeats in a row count whatever
the judge says. A repeated call that takes ten seconds or more is likely a wait, so only the judge can count it.
`TestProgressEval` runs a judge over labelled runs.

It is a safety net, not a sandbox. It sees a command, not what a script behind it does; the fixed
list can be written around; the model can be wrong.

`core/overseer/cases.json` holds labelled cases and `TestOverseerEval` runs a judge over them
with real calls. Run it after changing the questions, the limits, or the default model.

## Known gaps

1. **The host API has few limits.** `stream.event` has no ownership check; `hook.run` has no
   re-entrancy guard; any plugin can run any hook, not only the ones it consumes.
2. **A crashed third-party backend stays failed** until one of its files changes or it is reloaded by
   hand (what it replaced takes over meanwhile). While a `required` hook handler is in that state, every
   call it checks is blocked.
3. **Self-extension cannot build compiled backends** and cannot read a plugin's logs.
4. **An interface override lasts as long as the page.** Core loads the interface first and plugins
   after it, so on start core's own version shows for a moment.
5. **Some of the frontend is still one file.** `main.js` holds the sidebar, thread, and composer.
6. **MCP support is tools only.** Prompts, resources, server instructions, and requests from a server to
   the user (elicitation) are not used.
