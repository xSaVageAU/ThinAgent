# Architecture

For a descriptive map of what is actually core, bundled, and user-installed today — including where
those boundaries leak — see [`CORE-AND-PLUGINS.md`](CORE-AND-PLUGINS.md).

```mermaid
flowchart LR
  subgraph Core["Core (Go + Wails v3, Windows)"]
    UI["Webview shell<br/>chat, projects, sessions<br/>core renderers"]
    Host["Plugin host<br/>lifecycle, hot reload, secrets"]
    Bus["Event bus, hooks,<br/>service/role registry"]
    Store["Projects, sessions,<br/>run state"]
  end
  UI <--> Bus
  Host <--> Bus
  Bus <--> Store
  Host -- "JSON-RPC / stdio" --> Agent["core.agent"]
  Host -- "JSON-RPC / stdio" --> Provider["core.provider.openrouter"]
  Host -- "JSON-RPC / stdio" --> Tools["core.tools.dev"]
  Host -- "JSON-RPC / stdio" --> Extras["core.git, core.memory,<br/>core.session-info,<br/>core.self-extend"]
  Host -- "JSON-RPC / stdio" --> A2A["core.a2a.server"]
  MCP["cmd/a2a-mcp"] -- "HTTP/JSON-RPC/SSE" --> A2A
```

## Layers

- **Core (microkernel)** owns the Windows window, layout/theming, `Project` & `Session` persistence,
  the async `Run` streaming state machine, the DPAPI-backed secrets store, the plugin host, event bus,
  ordered hooks, and the service/role registry. It has no hardcoded AI providers, agent loops, or tools.
- **Core UI renderers** live in the frontend: Markdown (`markdown.js`), tool-call cards (`toolcard.js`),
  and the Copy action (`main.js`). `api.messages.registerRenderer` lets a plugin replace a renderer.
- **Bundled plugins** ship in `plugins/` and use the same public APIs as any user plugin:

| Plugin | Contribution |
|---|---|
| `core.agent` | `agent.runner` streaming loop; discovers tools and calls the active provider |
| `core.provider.openrouter` | `llm.provider`; OpenRouter streaming, tool calls, model catalogue, usage/cost |
| `core.tools.dev` | `tools.provider`; project-scoped file, grep, and shell tools |
| `core.git` | Inspector Git status, branch/ahead-behind, line stats, diff viewer |
| `core.memory` | `tools.provider` + `agent.beforeTurn`; global/project Markdown memories and instructions |
| `core.self-extend` | `tools.provider` + `agent.beforeTurn`; plugin guide, status, user-plugin files |
| `core.session-info` | UI-only usage/context pill and Inspector sections (display name "Session Stats") |
| `core.test-mode` | UI-only reference mode: its own full-window interface built from core renderers, theme tokens, storage, and settings |
| `core.a2a.server` | local A2A HTTP/JSON-RPC/SSE server so external agents can delegate tasks, plus an **A2A** mode for server status and delegated sessions |

`cmd/a2a-mcp` is a companion stdio MCP server that bridges MCP clients to the A2A plugin. It is not
a plugin and is not part of the app binary.

- **Plugin processes** are separate OS processes speaking newline-delimited JSON-RPC 2.0 over stdio
  (`pkg/rpc`). Reload = stop + respawn that one process. The transport stays behind an interface so
  in-process pipes or sockets remain possible.
- **Process safeguard:** backend PIDs and plugin-started children (e.g. `run_shell`) are recorded in
  `processes.json` with their Windows creation times (so recycled PIDs are ignored). Plugins register
  children through `process.track`; the host only accepts processes whose parent is the calling
  backend. On launch the app stops entries whose owning app process is gone, then starts enabled
  plugins fresh; on shutdown it stops tracked processes and clears its entries. Another live
  instance's entries are left alone.
- **Plugin UI** is web code (ES modules) served under `/plugins/<id>/...` and dynamically imported
  into slots: top bar, composer bar, message decoration, part renderers, Inspector sections, custom
  Settings pages, and full-window modes.

## Extension model (3 tiers)

1. **Single-owner roles (swappable):** `agent.runner`, `llm.provider`, `tools.provider`, or custom named
   services. Core keeps a registry and active selection, falling back to the bundled default.
2. **Multi-owner pipelines (composable hooks):** ordered middleware where plugins observe, transform,
   or short-circuit. Implemented hooks include `chat.beforeSend`, `agent.beforeTurn`, and
   `tool.beforeCall`.
3. **Sub-slots inside core plugins:** core plugins can delegate sub-features (e.g. compaction, approval)
   to named services, using their built-in default when nothing else is selected.

Plugins can contribute roles/services, hooks/events, slash commands, UI slots, typed message-part
renderers, declarative settings, CSS-variable themes, per-plugin storage, and per-plugin secrets.

## Plugin contract

### Discovery

A plugin is a directory containing `plugin.json`. Directories are searched in order (first id wins):

1. `$THINAGENT_PLUGIN_DIRS`
2. `./plugins`
3. `<exe dir>/plugins`
4. `<exe dir>/../plugins`
5. `<user config>/ThinAgent/plugins`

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
    "commands": [{ "name": "example", "description": "Do a thing" }],
    "settings": [{ "key": "enabled", "type": "bool", "label": "Enabled", "default": true }],
    "themes": [{ "id": "nord", "label": "Nord", "dark": true, "vars": { "bg": "#2e3440" } }]
  }
}
```

Every part is optional: a theme pack is only a manifest; a UI-only plugin has no backend. Backend
commands are relative to the plugin directory and get `.exe` appended on Windows. `backend.args` is
supported. `backend.language` (`go` today) picks the build toolchain used by `build.exe`; when it is
omitted, a `main.go` in the plugin directory means a Go backend, and a backend with neither a
language nor recognizable sources is treated as prebuilt and left alone. A declared language with no
registered builder fails the build by name. Setting types are `bool`, `string`, `number` (with
`min`/`max`/`step`), `enum`, and `secret`.

### Backend protocol

Newline-delimited JSON-RPC 2.0 over stdin/stdout; stderr is logged by the host.

- Host → plugin: `initialize`, `shutdown`, `command.run`, `tools.list`, `tools.call`, `agent.run`,
  `service.call`/`service.stream`, and `hook.run`.
- Plugin → host: `sessions.list`, `session.get`, `session.setMeta`, `projects.list`,
  `projects.create`, `chat.startRun`, `chat.cancelRun`, `chat.activeRuns`, `settings.get`,
  `settings.export`, `settings.apply`, `secrets.get`, `stream.event`, `ui.emit`, `service.list`,
  `service.call`, `service.stream`, `hook.run`, `plugins.status`, `plugins.reload`, and `log`.
  `ui.emit` (`{name, data}`) forwards an event to plugin UIs; it is not a request/response call.

Go plugins use `pkg/sdk` (`sdk.Serve(handler)` or `sdk.ServeContext`). Any language can implement the
same protocol.

### UI API

`activate(api)` returns a cleanup function. Everything registered through `api` is removed on reload.

- `api.topbar.add(el, {side, order})`
- `api.composer.add(el, {order})`
- `api.chat.getSession()`, `api.chat.onSessionChange(cb)`
- `api.settings.all()`, `get(key)`, `set(key, value)`, `onChange(cb)`, `addPage(section)`
- `api.messages.decorate(fn)` and `api.messages.registerRenderer(partType, fn)`
- `api.inspector.addSection(def)`
- `api.modes.register({id, label, description?, order?, activate(root, ctx)})` — full-window mode
- `api.ui` — core `el`/`widgets` helpers plus `markdown()` and `toolCard()` renderers
- `api.storage.get/set/delete(key)` (backed by `plugin-data/<id>/state.json`)
- `api.events.on(name, cb)` — subscribes to this plugin backend's `ui.emit` events; returns an unsubscribe
- `api.requestRender()`
- `api.call(method, params)` (calls this plugin's own backend)

### Model picker and provider contract

The composer model picker is core UI (`frontend/src/modelpicker.js`). It lists every running plugin
contributing the `llm.provider` role, calls each provider's `models.list` method, and writes
`plugin.<id>.model` plus `role.llm.provider` when a row is chosen. Favorites are app settings
(`models.favorites`) keyed by provider id, so the Favorites tab aggregates every running provider.

A provider plugin appears in the picker by contributing `llm.provider`, declaring a `model` setting
that its completion handler reads, and implementing:

- `models.list` — `{sort, refresh}` → `[{id, name, contextLength?, promptPrice?, completionPrice?,
  categories?}]`. `categories` uses the shared type ids: `text`, `image`, `video`, `speech`,
  `decisions`, `embeddings`, `rerank`, `transcription`, `audio`. `sort` is one of
  `most-popular`, `newest`, `top-weekly`; a provider may ignore it.
- `llm.complete` (or the provider's streaming equivalent) — reads `plugin.<id>.model`.

### Modes

The **default mode** is the chat shell: sidebar, thread, composer, inspector, Settings/Hub pages, and
every slot above. `api.modes.register` adds a mode whose `activate(root, ctx)` builds an entire
workspace inside `root`; returning a function tears it down on exit, plugin unload, or reload. `ctx`
provides `{id, label, pluginId, exit(), ui}`.

A mode replaces the `#mode-root` content and hides the default workspace, but the top bar, window
controls, and CSS theme variables stay core-owned, so themes and accent choices apply automatically
and core renderers are reusable via `ctx.ui`. Mode ids only need to be unique per plugin (the registry
keys them as `<pluginId>:<id>`); the active mode is persisted as `modes.active` and restored when its
plugin loads. A `Modes` submenu appears in the ThinAgent app menu once at least one mode is registered
and stays reachable while a mode is active (the rest of the default-shell menu items are hidden).
Modes are UI composition, not a security boundary: plugin UI already shares the webview
and DOM (see [`CORE-AND-PLUGINS.md`](CORE-AND-PLUGINS.md)).

## Customization

- **Declarative settings (default):** manifest fields are rendered in the Plugin Hub and persisted as
  `plugin.<id>.<key>`. Secrets go to the encrypted secrets store, never `settings.json`.
- **Custom Settings page (escape hatch):** `api.settings.addPage` adds a page to the Settings sidebar.
  It still reads/writes through the same settings API.
- **Themes:** CSS-variable maps. Core ships Dusk, Graphite, Midnight, Nord, Solarized Dark, Paper, and
  Light. Plugins can contribute more through `contributes.themes`.
- **Core appearance:** `appearance.*` keys (theme, accent, density, sidebar width, font size, work style)
  are applied by `frontend/src/settings.js` and `frontend/public/style.css`.

Slash commands are routed after the `chat.beforeSend` hook. If no hook handles the text and it starts
with `/`, the host's command registry runs the matching plugin command.

## Hot reload

- Backend plugins: poll `plugin.json`, `ui/**`, and the backend binary (~0.7s). A change restarts that
  plugin only and bumps its `rev`.
- Frontend contributions: re-import the module with `?v=rev` and re-mount through disposers.
- Core itself: normal `wails3 dev` workflow.

## Security stance

Out-of-process gives crash isolation, **not** sandboxing. Plugins are trusted code for now. API keys
and other secrets are the exception: they live in the per-plugin secrets store, DPAPI-encrypted on
Windows, and are never written to `settings.json`. Manifest capability enforcement and OS/WASM
sandboxing can be added before public distribution.

## Storage layout (`internal/paths`)

All runtime data lives under `<UserConfigDir>/ThinAgent` (or `$THINAGENT_DATA_DIR` for isolated/portable
instances):

- `settings.json` — flat dotted-key core and plugin settings.
- `secrets.json` — DPAPI-encrypted per-plugin credentials (never exported).
- `sessions/` — `_projects.json` plus one `<sessionId>/session.json` folder per chat. Flat
  `<sessionId>.json` files from older versions are migrated on startup.
- `plugins/` — user-installed and self-extended plugin directories.
- `plugin-data/<pluginId>/` — durable plugin `dataDir`, disposable `cache/`, and `state.json` backing
  UI-only `api.storage`.

## A2A

`core.a2a.server` exposes a local HTTP/JSON-RPC/SSE endpoint on `127.0.0.1` so external agents can
send messages, stream runs, inspect tasks, and list projects. It auto-creates projects from a path
when enabled and optionally requires a bearer token. `cmd/a2a-mcp` exposes the same surface to MCP
clients such as Claude Code or Antigravity.

The plugin also owns the **A2A** mode (`plugins/core.a2a.server/ui/index.js`): server status,
endpoint, and a list of sessions delegated through A2A. Sessions carrying `meta["a2a.source"]` are
hidden from the default mode's Chats and Projects sidebars, so A2A is reached only through its mode
switch. The mode is a monitor; the server runs independently of it.
