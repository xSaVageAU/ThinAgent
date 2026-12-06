# Hearth - contributor / agent handoff

Read this first, then docs/VISION.md. "Hearth" is a placeholder name (see docs/RENAMING.md).

## What this is
Minimal open-source desktop AI chat app (Go + Wails v3, vanilla JS frontend). Tiny core = window, chat, sessions,
settings, plugin host. Everything else is a plugin (any language, out-of-process, hot-reloadable).
There is **no agent loop yet** (deliberate: plugin system first). Replies come from `chat.EchoResponder`.

## Run / build / test
```
wails3 dev                          # dev mode with hot reload (frontend + Go)
wails3 build                        # builds frontend + bin/Hearth.exe (a bare `go build` has no frontend -> blank error)
go run ./scripts/build-plugins      # compile Go plugin backends (plugins/*/bin is gitignored)
go test ./internal/...              # plugin host test needs the plugins built first (skips otherwise)
wails3 generate bindings            # REQUIRED after changing exported methods on any Wails service
go run ./scripts/rename -name X -dry
```

## Map
| Path | Purpose |
|---|---|
| `main.go` | wiring: services, plugin host, asset middleware, window options (frameless on win/linux) |
| `internal/chat` | sessions/messages, JSON-per-session store, `Responder` seam, slash-command routing to plugins |
| `internal/settings` | flat dotted-key JSON store (`appearance.*`, `plugin.<id>.*`, `plugins.disabled`) |
| `internal/plugins` | manifest, host (spawn, JSON-RPC, 0.7s poll hot reload), Wails service, `/plugins/<id>/ui/**` asset middleware |
| `internal/appinfo` | name/version/license constants + About data |
| `pkg/rpc`, `pkg/sdk` | JSON-RPC peer; Go plugin SDK (public, for plugin authors) |
| `frontend/src/main.js` | chat + sessions UI, window controls |
| `frontend/src/plugins.js` | plugin UI loader + `api` object given to `activate(api)` |
| `frontend/src/settings.js` | appearance, theme registry, declarative plugin settings, plugin list |
| `frontend/src/menu.js` | top bar app menu + About |
| `frontend/public/style.css` | all styling; theme = CSS variables, `[data-theme]` blocks |
| `plugins/` | 4 sample plugins (themes, clock, message actions, Go slash commands) |
| `build/` | generated Wails platform assets (android/ios/linux/darwin unused for now) |

## Gotchas
- PowerShell 5.1: `Set-Content -Encoding utf8` writes a BOM; use `-Encoding ascii`/`[IO.File]::WriteAllText`. The host tolerates a BOM in plugin.json, but keep files clean.
- Script execution is disabled on the dev machine: write tooling in Go, not .ps1.
- Wails services must be pointers (`application.NewService(&T{})`); exported *fields* are not bound, exported *methods* are (avoid exporting helper methods on bound services).
- `frontend/bindings` is generated and contains the module path; regenerate after renaming.
- `wails3 build` sometimes reports exit code 1 when piped through PowerShell; check `bin/Hearth.exe` timestamp instead.
- Plugin dev: rebuilding a backend binary or editing `ui/**`/`plugin.json` reloads it live.

## Direction / next steps (priority order)
Strategy: private-first, **derivative-driven core** (see `docs/VISION.md`). Build our daily-driver OpenRouter/DeepSeek agent as bundled core plugins, letting their real needs shape core's interfaces.
1. **Visually verify** the last session's UI work (it was built but never opened by the agent): frameless title bar
   (resize edges, maximize vs taskbar), app menu + About, Settings dialog, clock/Copy/themes/slash plugins.
2. **Core primitives for the first derivative** (`docs/ROADMAP.md` Phase 2):
   - `Project` (workspace folder) alongside `Session`, typed `Message.Parts` + `Meta`, async streaming `Run` lifecycle (`StartRun`/`CancelRun`).
   - `pkg/rpc` cancellation + streaming notifications; core Event bus, ordered Hook pipeline (migrate `/commands` to `chat.beforeSend`), Service/Role registry.
   - OS-backed per-plugin secrets store (for API keys); remove unrestricted `api.raw.get`.
   - Incremental/part-based frontend rendering, part renderers, composer/sidebar/`settings.page` slots, approval dialogs.
3. **First derivative — Minimum Viable Daily Driver** (`docs/ROADMAP.md` Phase 3):
   - Bundled core plugins: `core.provider.openrouter`, `core.agent` (`agent.runner`), `core.tools.dev` (`read`/`write`/`edit`/`shell`), `core.session-info` (usage/context).
4. **Later (Phase 4–5):** self-extension, extra providers/agent loops, deep reskinning; defer non-Go reference plugin (Rust), install UI, sandboxing, and splitting the derivative out of core until/unless released.
5. **Housekeeping:** initial git commit (repo is `git init`ed and staged, nothing committed), fix mojibake ellipsis in `internal/chat/service.go`, remove unused android/ios/linux build scaffolding when sure.

## Open decisions
See `docs/DECISIONS.md` (agent loop = bundled core plugin, Projects in core, 3-tier extension model are now decided; transport remains behind an interface).
