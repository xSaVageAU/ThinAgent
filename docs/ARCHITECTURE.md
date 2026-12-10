# Architecture

This file describes **how the code works today**, including where it falls short of the goal.
Where the project is going is in [`VISION.md`](VISION.md); the work to get there is in
[`tasks/`](tasks/README.md).

## Overview

```mermaid
flowchart LR
  subgraph Core["core (one process: Go + Wails v3 + webview)"]
    Chat["chat service<br/>projects · sessions · runs"]
    Host["plugin host<br/>lifecycle · roles · hooks · events<br/>settings · secrets · state"]
    Shell["frontend shell<br/>chat UI · settings · hub<br/>slots · modes"]
  end
  Chat -->|agent.runner| Agent["core.agent"]
  Agent -->|llm.provider| LLM["core.provider.openrouter"]
  Agent -->|tools.provider| Tools["core.tools.dev<br/>core.memory<br/>core.self-extend"]
  Agent -->|agent.beforeTurn<br/>tool.beforeCall| Tools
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
app) or *user* (in `%AppData%\ThinAgent\plugins`, written by the user or by the agent through
`core.self-extend`, `user.*` ids by convention). The host does not distinguish them: it never
inspects the id prefix or the directory, and every plugin gets the same host API.

## Core

Go (`internal/`):

| Area | Owns | Where |
|---|---|---|
| Chat domain | `Project`, `Session`, `Message`, `Part`; one folder per session on disk; the `Run` state machine and run events; slash-command routing | `internal/chat` |
| Plugin host | Discovery, manifest parsing, spawn/stop, hot reload, JSON-RPC, role registry, hook pipeline, event fan-out, per-plugin state, serving `/plugins/<id>/ui/**` | `internal/plugins` |
| Settings | Flat dotted-key JSON store (`appearance.*`, `plugin.<id>.*`, `role.<role>`, `models.*`, `plugins.disabled`) | `internal/settings` |
| Secrets | Per-plugin credentials, DPAPI-encrypted | `internal/secrets` |
| Ops | Data layout, child-process registry and orphan reaping, name/version constants | `internal/paths`, `internal/procreg`, `internal/appinfo` |
| Wiring | Window, Wails services, folder dialog, delegation of runs to the active `agent.runner` | `main.go` |

`pkg/rpc` is the JSON-RPC peer and `pkg/sdk` is the Go plugin SDK. Both are importable by plugins.

Frontend (`frontend/src`):

| File | Owns |
|---|---|
| `main.js` | Top bar, sidebar (projects, sessions), thread rendering, composer, run-event handling, Copy action |
| `markdown.js`, `toolcard.js` | Renderers for `text` and `tool_call` parts |
| `modelpicker.js` | Composer model picker across `llm.provider` plugins |
| `plugins.js` | Plugin UI loader and the `api` object |
| `modes.js` | Full-window mode registry and lifecycle |
| `inspector.js` | Inspector section registry and panel |
| `settings.js` | Appearance, themes, settings pages |
| `hub.js` | Plugin Hub: list, enable/disable, reload, settings, secrets |
| `views.js`, `widgets.js`, `menu.js` | View switching, DOM helpers, app menu and About |

When no `agent.runner` plugin is running, core falls back to `chat.EchoResponder`. The executable
alone is an echo chat shell.

## Bundled plugins

| Plugin | Backend | Provides | UI |
|---|---|---|---|
| `core.agent` | Go | `agent.runner`. Streaming loop: merges tools from every `tools.provider`, calls the active `llm.provider`, runs the `agent.beforeTurn` and `tool.beforeCall` hooks | — |
| `core.provider.openrouter` | Go | `llm.provider`. OpenRouter streaming, tool calls, model catalogue, usage and cost | — |
| `core.tools.dev` | Go | `tools.provider`. `read_file`, `write_file`, `edit_file`, `list_dir`, `grep_search`, `run_shell`, scoped to the project root unless `allowOutsideProject` | — |
| `core.memory` | Go | `tools.provider` and `agent.beforeTurn`. Global and project Markdown memories; injects `AGENTS.md` / `CLAUDE.md` | Inspector |
| `core.self-extend` | Go | `tools.provider` and `agent.beforeTurn`. Plugin guide, plugin status, file access inside the user plugins directory | — |
| `core.git` | Go | `git.status`, `git.diff` for its own UI | Inspector: branch, ahead/behind, line stats, diff viewer |
| `core.session-info` | — | — | Usage badges, composer context/cost pill, Inspector sections (display name "Session Stats") |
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
5. `<user config>/ThinAgent/plugins` (the user plugins directory)

### Manifest

```json
{
  "id": "example.plugin",
  "name": "Example",
  "version": "0.1.0",
  "apiVersion": "0",
  "backend": { "command": "bin/example", "language": "go" },
  "ui": { "entry": "ui/index.js" },
  "contributes": {
    "roles": [{ "role": "tools.provider" }],
    "hooks": [{ "hook": "agent.beforeTurn", "priority": 50 }],
    "events": ["run.finished"],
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

### Backend protocol

Newline-delimited JSON-RPC 2.0 over stdin/stdout. stderr is logged by the host. Go plugins use
`pkg/sdk`; any language can implement the protocol.

Host to plugin:

| Method | When |
|---|---|
| `initialize` `{apiVersion, pluginDir, dataDir, cacheDir}`, `shutdown` | Lifecycle |
| `agent.run` `{streamId, session, project}` | Sent to the active `agent.runner` for each run |
| `tools.list`, `tools.call` | Sent to `tools.provider` plugins |
| `hook.run` `{hook, payload}` | For each hook the plugin declares |
| `command.run` `{command, args, sessionId}` | For a slash command the plugin declares |
| `event` `{topic, payload}` | Notification for each subscribed event topic |
| `stream.event` `{streamId, payload}` | Chunks of a stream the plugin started with `service.stream` |
| anything else | Forwarded from another plugin's `service.call`, or from the plugin's own UI `api.call` |

Plugin to host, with the scope the host actually enforces:

| Method | Scope |
|---|---|
| `sessions.list`, `session.get` | All sessions, full content |
| `session.setMeta` | Any session, any key |
| `projects.list`, `projects.create` | All projects; can create any path |
| `chat.startRun` `{sessionId, projectId, text}`, `chat.cancelRun`, `chat.activeRuns` | Any run |
| `settings.get` | Own `plugin.<id>.*` keys only |
| `settings.export`, `settings.apply` | **All** settings, read and replace |
| `secrets.get` | Own plugin id only |
| `service.list` `{role}`, `service.call`, `service.stream` | Any running plugin and any method. With `role` the active provider is used; with `pluginId` the selection is bypassed |
| `hook.run` `{hook, payload}` | Any hook pipeline |
| `stream.event` `{streamId, payload}` | Routed by `streamId` only |
| `ui.emit` `{name, data}` | Event to this plugin's own UI |
| `plugins.status`, `plugins.reload` | Full plugin inventory; reload any plugin |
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
| `api.settings.all/get/set/onChange`, `addPage(section)` | Own settings; custom Settings page |
| `api.modes.register({id, label, activate(root, ctx)})` | Full-window mode |
| `api.chat.getSession()`, `onSessionChange(cb)` | Observe the open session |
| `api.ui` | Core `el` and widget helpers, `markdown()`, `toolCard()` |
| `api.storage.get/set/delete(key)` | Per-plugin JSON state (`plugin-data/<id>/state.json`) |
| `api.events.on(name, cb)` | Events from this plugin's backend (`ui.emit`) |
| `api.call(method, params)` | Call this plugin's own backend |
| `api.requestRender()` | Re-render the thread |

There is no slot for the sidebar, chat header, message action row, or composer input. A mode is
the way to replace the workspace.

## Interfaces between core and plugins

### Roles

A plugin declares `contributes.roles[]`. The selected provider for a role is the settings key
`role.<role>`; when unset or not running, the first running provider is used (those marked
`default` first, then by id).

| Role | Called by | Selection |
|---|---|---|
| `agent.runner` | core (`main.go`) | one active |
| `llm.provider` | `core.agent`; core model picker for `models.list` | one active |
| `tools.provider` | `core.agent`; core Hub for display | all running providers are merged; first owner of a tool name wins |

### Hooks

A plugin declares `contributes.hooks[]` with a priority. The host calls each provider in ascending
priority, then id. A provider returns `{payload}` to pass a changed payload on, or
`{handled, result}` to stop the pipeline.

| Hook | Run by | Purpose |
|---|---|---|
| `chat.beforeSend` | core | Rewrite or answer the user's text before commands and the runner |
| `agent.beforeTurn` | `core.agent` | Change the system prompt (first turn) or add a tail note |
| `tool.beforeCall` | `core.agent` | Intercept, rewrite, or block a tool call |

### Events

A backend subscribes with `contributes.events` (topics or `"*"`). Core emits every run event:
`run.started`, `part.added`, `part.delta`, `part.updated`, `run.finished`. The payload is the Go
`chat.RunEvent` struct.

### Slash commands

After `chat.beforeSend`, text starting with `/` is matched against `contributes.commands` and sent
to the owning backend as `command.run`. No bundled plugin contributes one today.

### Runs and message parts

For each run core calls `agent.run` on the active runner with a `streamId`. The runner sends
`stream.event` chunks: `part.added`, `part.delta`, `part.updated`, and `meta` (`{key, value}`,
stored on the assistant message).

A part is `{id, type, text, data}`. Core renders `text` (Markdown), `reasoning`, and `tool_call`.
Other types go to a plugin renderer, or are shown as raw text/JSON. The convention for plugin part
types is `plugin:<id>/<kind>`.

Two data shapes are relied on across the boundary:

- `tool_call.data` = `{callId, name, arguments, status: "running"|"done"|"error", output}`.
  Written by `core.agent`, rendered by core.
- `message.meta` = `{model, usage, steps}` written by `core.agent` and read by
  `core.session-info`; `durationMs` written by core.

### Model picker and provider contract

The model picker lists every running `llm.provider`, calls its `models.list`, and on selection
writes `plugin.<id>.model` and `role.llm.provider`. Favorites are stored in `models.favorites`.

A provider implements:

- `models.list` `{sort, refresh}` → `[{id, name, contextLength?, promptPrice?, completionPrice?,
  categories?}]`. `sort` is `most-popular`, `newest`, or `top-weekly` and may be ignored.
- `llm.complete` `{streamId, messages, tools?}` → `{model, content, toolCalls, usage}`, streaming
  `text.delta` and `reasoning.delta` chunks. Messages and tools are in OpenAI chat format. The
  provider reads its own `model` setting.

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

Everything is under `<UserConfigDir>/ThinAgent`, or `$THINAGENT_DATA_DIR`:

| Path | Contents | Written by |
|---|---|---|
| `settings.json` | All settings | core and plugins |
| `secrets.json` | DPAPI-encrypted per-plugin credentials | core |
| `sessions/` | `_projects.json` and one `<sessionId>/session.json` per chat | core |
| `plugins/` | User plugins | user, `core.self-extend` |
| `plugin-data/<id>/` | Plugin data dir, `cache/`, `state.json` | that plugin |
| `processes.json` | Tracked backend and child PIDs | core |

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
those sessions carry `meta["a2a.source"]` and are hidden from the default sidebar.

## Known gaps

Where the code falls short of [`VISION.md`](VISION.md). Items 1 to 6 are the subject of the
[plugin interface model](tasks/proposed/2026-12-10-plugin-interface-model.md) task.

1. **Interfaces have no owner.** `llm.provider`, `tools.provider`, `agent.beforeTurn`, and
   `tool.beforeCall` exist only inside `core.agent`. A replacement runner silently drops them.
2. **Interfaces are not declared.** No cardinality, version, or dependency information. Role and
   hook names are bare strings spread over `main.go`, `internal/chat`, and `core.agent`.
3. **Data shapes are implicit.** `tool_call.data` and `message.meta` have no schema.
4. **Core knows plugin vocabulary.** The model picker hardcodes the `llm.provider` contract;
   `main.js` hardcodes `a2a.source`.
5. **Plugin UI cannot reach other plugins.** `api.call` is own-backend only.
6. **Runner selection is global.** `chat.startRun` cannot choose a runner per run or session.
7. **The host API is wider than intended.** `settings.export` / `settings.apply` let any plugin
   read and replace all settings; `stream.event` has no ownership check; `hook.run` has no
   re-entrancy guard.
8. **Bundled plugins are not packaged.** The binary embeds only the frontend. Without a `plugins/`
   folder next to it, the app is an echo shell.
9. **User plugins cannot override bundled ones.** Bundled directories are searched first and
   duplicates are dropped without a message.
10. **A crashed backend stays failed** until one of its files changes or it is reloaded by hand.
11. **Self-extension cannot build compiled backends** and cannot read a plugin's logs.
