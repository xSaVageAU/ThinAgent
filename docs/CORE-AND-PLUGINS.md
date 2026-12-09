# Core, core plugins, drop-in plugins

A descriptive snapshot of the current boundaries (2026-12-10), for thinking about architecture.
Normative docs stay in [`VISION.md`](VISION.md) and [`ARCHITECTURE.md`](ARCHITECTURE.md); this file
records what the code actually does today, including where the stated boundary leaks.

## 1. The three words

| Tier | What it means in the repo | Evidence |
|---|---|---|
| **Core** | In-process Go service set + the embedded frontend. Owns the window, Projects/Sessions, run lifecycle, settings, secrets, plugin host, and the chat UI shell. Contains no AI domain. | `internal/`, `frontend/src/`, `main.go` |
| **Core (bundled) plugins** | Directories under `plugins/` with `core.*` ids, compiled by `scripts/build-plugins`, maintained with core. They provide the agent loop, provider, tools, Git, memory, stats, A2A, self-extension. | `plugins/*/plugin.json` |
| **Drop-in plugins** | Anything else discovered from a plugin directory, usually `%AppData%\ThinAgent\plugins`; authored by the user or by the agent through `core.self-extend`; `user.*` id convention. | `main.go:pluginDirs`, `internal/paths` |

**There is no mechanical difference between the last two.** The host has no notion of "core",
"bundled", "trusted", or "official": `internal/plugins` never inspects the id prefix, the directory
of origin, or a manifest flag. `Host` sees only `Manifest` + `Plugin` (state, dir, rev, enabled).
`rg 'core\.' internal/plugins` (non-test) has no hits.

What actually distinguishes a bundled plugin:

1. Its directory is earlier in the search path, so its id wins collisions.
2. Its `core.` id prefix is a convention (self-extend tells the agent to use `user.` to avoid it).
3. Its Go backend is built by a repo script; drop-ins typically ship Node/Python scripts or none.
4. It may assume other bundled plugins exist, by hardcoded id or by implicit message shapes.

## 2. Discovery and shipping

Search order (`main.go:pluginDirs`), first id wins, silently:

1. `$THINAGENT_PLUGIN_DIRS` (path-list split; `$HEARTH_PLUGIN_DIRS` fallback)
2. `<cwd>/plugins`
3. `<exe>/plugins`
4. `<exe>/../plugins`
5. `<UserConfigDir>/ThinAgent/plugins` — this is `userPluginsDir`, reported by `plugins.status`

Consequences:

- A user plugin cannot override a bundled `core.*` plugin by reusing its id: an earlier directory wins
  and the later copy is ignored with no UI signal.
- Bundled plugins are **not embedded in the binary**. `main.go` embeds only `frontend/dist`; the build
  taskfiles have no plugin-copy step; `plugins/*/bin/` is gitignored. A dev checkout resolves
  `bin/ThinAgent.exe` → `<repo>/plugins` via rule 4. A packaged exe without a sibling `plugins/`
  folder discovers nothing and every run falls back to `chat.EchoResponder` (`main.go`).
- Moving or deleting `plugins/` therefore changes the product from "agent" to "chat shell" without
  any code change.

## 3. What core owns

Go (`internal/`):

| Area | Owns | Key symbols |
|---|---|---|
| Chat domain | `Project`, `Session`, `Message`, `Part` schema; JSON-per-session persistence; `Run` state machine; run events; slash-command routing after `chat.beforeSend` | `internal/chat/{types,store,service}.go`, `StreamResponder`, `RunSink`, `CommandRunner` |
| Plugin host | Discovery, manifest parsing, spawn/stop, 0.7 s hot reload, JSON-RPC, role registry, hook pipeline, event fanout, tool listing, per-plugin state, `/plugins/<id>/ui/**` serving | `internal/plugins/{host,manifest,service}.go` |
| Settings | Flat dotted-key JSON store (`appearance.*`, `plugin.<id>.*`, `role.<role>`, `plugins.disabled`) | `internal/settings` |
| Secrets | Per-plugin credentials, DPAPI-encrypted | `internal/secrets` |
| Ops | Data layout, child-process registry + orphan reaping, identity constants | `internal/paths`, `internal/procreg`, `internal/appinfo` |
| Wiring | Window, Wails services (`chatSvc`, plugin service, prefs, appinfo), dialog, event emission, `agent.runner` delegation | `main.go`, `pluginAgentResponder` |

Protocol libraries: `pkg/rpc` (newline-delimited JSON-RPC 2.0 peer) and `pkg/sdk` (Go backend loop).

Frontend (`frontend/src`):

| File | Owns |
|---|---|
| `main.js` | Window chrome/top bar, sidebar + projects/sessions, chat header, thread rendering, composer, stop/send, work drawer, per-message actions (Copy is core), run-event handling, right-side Inspector toggle |
| `markdown.js` | Markdown part rendering |
| `toolcard.js` | `tool_call` part rendering |
| `inspector.js` | Inspector section registry + panel |
| `settings.js` | Appearance settings, built-in themes, accent/density, settings section registry, plugin theme merge |
| `hub.js` | Plugin Hub: list, enable/disable, stored settings, secrets entry |
| `plugins.js` | ES-module loader, `activate(api)` slots, renderer/decorator registries, revision-based reload |
| `modes.js` | Full-window mode registry, `#mode-root` lifecycle, app-menu Modes submenu, persisted `modes.active` |
| `views.js`, `widgets.js`, `menu.js` | View switching, DOM helpers, app menu/About |

Not in core: any provider, agent loop, tool implementation, Git, memory, token/cost stats UI, A2A
server, or plugin authoring knowledge. Core knows the *names* of seams (below) but not their behavior.

## 4. The seams

### 4.1 Roles (string-named services)

`Manifest.Contributes.Roles[]` with `{role, default, description}`. Selection is the settings key
`role.<role>` (a plugin id). `Host.ActiveProvider` returns the selected running provider, else the
first running provider (defaults first, then plugin id). The `default` flag is only sort order; it is
not a persisted preference.

| Role | Selection reality | Default provider |
|---|---|---|
| `agent.runner` | single: `main.go:pluginAgentResponder` calls the active one | `core.agent` |
| `llm.provider` | single: `core.agent` calls the active one | `core.provider.openrouter` |
| `tools.provider` | **multi in practice**: both `Host.Tools()` and `core.agent` enumerate *all* providers and merge their tools; the role has no active selection and no `default` | `core.tools.dev`, `core.memory`, `core.self-extend` |

`ARCHITECTURE.md` describes `tools.provider` as single-owner; the implementation treats it as a
fan-in. Any `service.call` can target a non-active plugin directly, so role selection does not gate
plugin-to-plugin calls.

### 4.2 Hooks (ordered pipelines)

`Manifest.Contributes.Hooks[]` with `{hook, priority}`. `Host.RunHook` calls every running provider in
ascending priority then plugin id; a plugin returns `{payload}` to transform for the next, or
`{handled, result}` to short-circuit.

| Hook | Called by | Purpose |
|---|---|---|
| `chat.beforeSend` | core (`internal/chat/service.go`) | rewrite or answer the outgoing user text before commands/responder |
| `agent.beforeTurn` | `core.agent` | rewrite the system prompt / add a tail note before the model call |
| `tool.beforeCall` | `core.agent` | intercept, rewrite, or block a tool call |

Only `chat.beforeSend` is a core contract. The other two exist because the bundled agent loop
implements them; a replacement `agent.runner` can silently ignore `agent.beforeTurn` / `tool.beforeCall`.

### 4.3 Events

A backend declares `contributes.events` topics (or `"*"`). Core emits each `chat.RunEvent` as
`host.Emit(ev.Type, ev)` (`main.go`): `run.started`, `part.added`, `part.delta`, `part.updated`,
`run.finished`. Payloads are the Go `RunEvent` struct; there is no schema or versioning. Consumers
today: `core.a2a.server` (streams runs to external agents).

### 4.4 Commands

A manifest `contributes.commands[]` entry makes `/name args` available. Core routes slash text only
after `chat.beforeSend` reports unhandled (`internal/chat/service.go`), then calls the owning backend's
`command.run`. No bundled plugin currently contributes a command.

### 4.5 Tools

Fully dynamic: a `tools.provider` backend answers `tools.list` (OpenAI function schemas) and
`tools.call` (`{name, arguments, projectRoot, projectId}` → `{output, isError}`). Core never sees tool
names except to display them in the Plugin Hub (`Host.Tools`). `core.agent` builds an ownership map
name → provider and dispatches accordingly.

### 4.6 UI slots

Registered from `ui/index.js` via `activate(api)`; every registration is auto-disposed on reload or
disable. Core owns the shell; plugins fill these holes only:

| Slot | API | Removable by core? |
|---|---|---|
| Top bar left/right | `api.topbar.add(el, {side, order})` | yes |
| Bar under the composer | `api.composer.add(el, {order})` | yes |
| Message decoration | `api.messages.decorate(fn)` | yes |
| Message part renderer | `api.messages.registerRenderer(type, fn)` (or `"*"`) | yes |
| Inspector sections | `api.inspector.addSection(def)` | yes |
| Settings pages | `api.settings.addPage(section)` | yes |
| Themes | `contributes.themes` (CSS variables) | yes |
| Full-window mode | `api.modes.register({id, label, activate(root, ctx)})` | yes — hides `#mode-root` and falls back to the default shell |

The default mode is the chat shell plus all slots above. A registered mode takes over `#mode-root`
with its own interface; the top bar, window controls, and theme variables remain core. There is still
no slot for: the sidebar/session list, chat header, message action row (Copy is hardcoded), composer
input itself, or layout/panes inside the default shell — a mode is the escape hatch and owns its whole
workspace instead of patching the shell. Part renderers are matched newest-first, so load order (not a
priority field) decides who wins a type.

### 4.7 Message parts

`Part{id, type, text, data}` (`internal/chat/types.go`). Core renders `text` (Markdown), `reasoning`
(plain text), and `tool_call` (`toolcard.js`); anything else is rendered by a plugin renderer, else
shown as a `part-<type>` block containing `text` or pretty-printed `data`. The documented plugin
convention is `plugin:<id>/<kind>` — a comment, not enforced code.

Implicit shape contracts that cross the boundary today:

- `tool_call.data` = `{callId, name, arguments, status: "running"|"done"|"error", output}`. Written by
  `core.agent`, read by core's `toolcard.js` and by the work drawer in `main.js`.
- `message.meta` = `{model, usage, steps}`. Written by `core.agent` (`meta` stream chunks), read by
  `core.session-info` UI. No core type mentions these keys.

### 4.8 Settings, secrets, storage

| Surface | Key | Backing |
|---|---|---|
| Declarative settings | `plugin.<id>.<key>` | `settings.json`; defaults come from the manifest, applied in `frontend/src/settings.js:pluginSettings` |
| Secrets (`type: "secret"`) | per plugin id | `secrets.json`, DPAPI; `secrets.get` is scoped to the calling plugin |
| Per-plugin state | any key | `plugin-data/<id>/state.json` via `api.storage` / plugin service |
| Durable/cache dirs | — | `dataDir`, `cacheDir` handed to the backend in `initialize` |

`settings.get` is scoped to the caller's own prefix; `settings.export` / `settings.apply` are not
(see next section).

## 5. What any enabled plugin can do to core

Backend → host methods (`handleHostCall`), with the scoping the host actually applies:

| Method | Scope |
|---|---|
| `sessions.list`, `session.get` | all sessions, full content |
| `session.setMeta` | any session, any key |
| `projects.list`, `projects.create` | all projects, create arbitrary paths |
| `chat.startRun`, `chat.cancelRun`, `chat.activeRuns` | start/cancel runs, including synthetic sessions |
| `settings.get` | own `plugin.<id>.*` only |
| `settings.export` | **all** settings, including `role.*`, `plugins.disabled`, other plugins' keys |
| `settings.apply` | **replace all** settings; can change role selection and disable peers |
| `secrets.get` | own plugin id only |
| `service.list`, `service.call`, `service.stream` | any running plugin, any method; `pluginId` bypasses the active-role selection |
| `hook.run` | trigger any hook pipeline; the caller is also in its own pipeline (no reentrancy guard) |
| `plugins.status`, `plugins.reload` | full plugin inventory with dirs and errors; reload any plugin |
| `stream.event` | routed by `streamId` alone — no check that the caller owns that stream |
| `process.track` / `process.untrack` | child PID must be owned by the calling backend's process |

Frontend plugins run in the same webview and get no isolation: module JS can query and mutate the
whole DOM and subscribe to the app's events. `ui.entry` files are the only ones served
(`/plugins/<id>/ui/**`, `no-store`), but that is a path rule, not a permission model.

Net: the process boundary gives crash isolation and language freedom, not a capability boundary.
This matches the deferred-sandboxing stance in the decision log.

## 6. Bundled plugin inventory

| Plugin | Backend | Roles | Hooks | UI | Notes / current assumptions |
|---|---|---|---|---|---|
| `core.agent` | Go | `agent.runner` (default) | calls `agent.beforeTurn`, `tool.beforeCall` | — | Merges every `tools.provider`; calls active `llm.provider` via `service.stream`; emits text/reasoning/tool_call parts and `model`/`usage`/`steps` meta |
| `core.provider.openrouter` | Go | `llm.provider` (default) | — | — | SSE streaming, tool calls, usage/cost; `models.list` catalogue consumed by the core model picker; secret `apiKey` |
| `core.tools.dev` | Go | `tools.provider` | — | — | `read_file`, `write_file`, `edit_file`, `list_dir`, `run_shell`; project-root scoped unless `allowOutsideProject` |
| `core.git` | Go | — | — | Inspector | Branch/ahead-behind, line stats, diff viewer; backend methods take `project.rootPath` from the Inspector context |
| `core.memory` | Go | `tools.provider` | `agent.beforeTurn` (50) | Inspector | Global/project Markdown memories; injects `AGENTS.md`/`CLAUDE.md` |
| `core.self-extend` | Go | `tools.provider` | `agent.beforeTurn` (80) | — | Plugin reference/status; file CRUD **only** inside `userPluginsDir`; triggers reload |
| `core.session-info` | none | — | — | message badges, composer pill, Inspector | Reads the undocumented `message.meta` contract |
| `core.a2a.server` | Go | — | — | — | HTTP/JSON-RPC/SSE on 127.0.0.1 (default 19420), optional bearer secret; subscribes to all run events; uses `chat.startRun`, `sessions.*`, `projects.*` |

Not a plugin: `cmd/a2a-mcp`, a separate stdio MCP→A2A bridge binary (`bin/a2a-mcp.exe`).

## 7. Data ownership

| Path | Writer |
|---|---|
| `settings.json` | core (`appearance.*`, `models.*`, `role.*`, `plugins.disabled`, and the picker's `plugin.<id>.model`) and plugins (`plugin.<id>.*`) |
| `secrets.json` | core, keyed per plugin id |
| `sessions/` (`_projects.json`, `<id>/session.json`) | core only; plugins mutate through host methods |
| `plugin-data/<id>/state.json`, `cache/`, data | that plugin |
| `%AppData%\ThinAgent\plugins\` | user / `core.self-extend` |

## 8. Shape of the current system

```mermaid
flowchart LR
  subgraph Core["core (in-process)"]
    Chat["chat service<br/>projects · sessions · runs<br/>chat.beforeSend · /commands"]
    Host["plugin host<br/>roles · hooks · events<br/>settings · secrets · state"]
    Shell["frontend shell<br/>sidebar · thread · composer<br/>inspector · settings · hub"]
  end
  Chat -->|chat.beforeSend| Host
  Chat -->|agent.runner: agent.run| Agent["core.agent"]
  Agent -->|tools.provider: tools.list/call| Tools["core.tools.dev<br/>core.memory<br/>core.self-extend"]
  Agent -->|llm.provider: llm.complete| LLM["core.provider.openrouter"]
  Agent -->|agent.beforeTurn<br/>tool.beforeCall| Memory["core.memory"]
  Host -->|run.* events| A2A["core.a2a.server"]
  A2A -->|chat.startRun · sessions.*| Host
  Shell -->|ui slots · api.storage · api.call| Plugins["plugin UI modules"]
  Plugins -->|JSON-RPC| Host
```

## 9. Where the boundary is blurry today

Facts, not recommendations:

1. **Tier is path + naming, not policy.** Any plugin gets the full host API; nothing records "this is a
   core plugin" beyond its id and directory.
2. **Bundled ≠ shipped.** Plugin discovery is path-dependent and the build has no packaging step for
   `plugins/`; the executable alone is an echo chat shell.
3. **Id collisions are silent, order-dependent, and unfixable from the user dir** (bundled dirs are
   searched first).
4. **The role vocabulary is stringly typed and split across owners**: `agent.runner` in `main.go`,
   `chat.beforeSend` in `internal/chat`, and `tools.provider` / `llm.provider` / `agent.beforeTurn` /
   `tool.beforeCall` only in `plugins/core.agent`. No registry or constants module lists them.
5. **Two cross-plugin contracts are undocumented in core**: `tool_call.data` and `message.meta`. Core UI
   renders the first; `core.session-info` renders the second.
6. **Role selection does not constrain service calls.** `service.call` with an explicit `pluginId`
   reaches any plugin regardless of `role.*`.
7. **Stream ids are an open channel.** `stream.event` has no ownership check, so a plugin can inject
   payloads into another plugin's active stream if it knows or guesses the id.
8. **Settings are globally readable and replaceable** via `settings.export` / `settings.apply`, which
   is a stronger capability than the declared "no imperative plugin-disables-plugin" stance.
9. **Swapping the agent loop silently drops hook support.** `agent.beforeTurn` and `tool.beforeCall`
   are conventions a new `agent.runner` must re-implement; nothing in core enforces or advertises them.
10. **Failure is sticky.** A backend that exits is marked `failed`; the 0.7 s scan only restarts a plugin
    when its file signature or enabled flag changes, so a crash needs a file edit or a manual reload.
11. **Self-extension can only author what needs no compile step** (UI modules, Node/Python backends).
    Bundled Go backends need `go run ./scripts/build-plugins` outside the app.
12. **UI is one trust domain.** All plugin frontends share the webview with the shell; there is no DOM,
    event, or API isolation between plugins or from core.