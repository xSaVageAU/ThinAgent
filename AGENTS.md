# ThinAgent - contributor / agent handoff

Read this first, then `docs/VISION.md` and `docs/ARCHITECTURE.md`. Name tokens and the rename
procedure are documented in [Renaming](#renaming).

## What this is

Minimal Windows desktop AI chat app (Go + Wails v3, vanilla JS frontend). Tiny core = window,
projects/sessions, streaming chat, settings, secrets, plugin host. The agent loop, LLM provider,
dev tools, Git, memory, stats, A2A server, and self-extension are bundled plugins.

Core UI primitives that every chat needs — Markdown, tool-call cards, and the Copy action — live
in the frontend. Plugins can still override renderers through `api.messages.registerRenderer`.

## Run / build / test

```sh
wails3 dev                          # dev mode with hot reload (frontend + Go)
wails3 build                        # builds frontend + bin/ThinAgent.exe
go build -o build.exe ./cmd/build   # compile the all-in-one builder: plugins + app
go build -o test.exe ./cmd/test     # compile the test runner: plugin backends + go test
go run ./scripts/build-plugins      # compile Go plugin backends (plugins/*/bin is gitignored)
go test ./internal/... ./pkg/...    # focused tests; plugin integration tests need built backends
wails3 generate bindings            # REQUIRED after changing exported methods on a Wails service
go run ./scripts/rename -name X -dry
```

A bare `go build` has no frontend assets and gives a blank "no index.html" error. Use
`wails3 build` / `wails3 dev`.

## Map

| Path | Purpose |
|---|---|
| `main.go` | wiring: services, plugin host, asset middleware, frameless Windows window |
| `internal/chat` | projects/sessions, JSON-per-session store, typed parts, async run lifecycle, slash routing |
| `internal/plugins` | manifest, host (spawn, JSON-RPC, 0.7s poll hot reload), roles/hooks, asset middleware |
| `internal/pluginbuild` | manifest discovery + per-language backend builders (`build.exe`, `scripts/build-plugins`) |
|`internal/procreg`|child-process registry: records backend and plugin child PIDs, reaps orphans on launch, clears on shutdown|
| `internal/settings` | flat dotted-key JSON store (`appearance.*`, `plugin.<id>.*`, `plugins.disabled`) |
| `internal/secrets` | per-plugin secrets store, DPAPI-encrypted on Windows |
| `internal/paths` | canonical data layout; `THINAGENT_DATA_DIR` for isolated instances |
| `internal/appinfo` | name/version/license constants + About data |
| `pkg/rpc`, `pkg/sdk` | JSON-RPC peer; Go plugin SDK |
| `frontend/src/main.js` | chat/session rendering, streaming events, Copy action, window controls |
| `frontend/src/modes.js` | full-window plugin modes, `#mode-root` lifecycle, app-menu Modes submenu |
| `frontend/src/modelpicker.js` | core model picker: provider/favorites filters, `models.list` per provider |
| `frontend/src/markdown.js` | core Markdown renderer |
| `frontend/src/toolcard.js` | core tool-call card renderer |
| `frontend/src/plugins.js` | plugin UI loader + `api` object given to `activate(api)` |
| `frontend/src/settings.js` | appearance, theme registry, declarative plugin settings/pages |
| `frontend/src/hub.js` | plugin hub: browse, enable/disable, reload, configure |
| `frontend/src/inspector.js` | right-side Inspector section registry |
| `frontend/src/views.js`, `widgets.js`, `menu.js` | view switcher, DOM helpers, app menu/About |
| `frontend/public/style.css` | all styling, built-in themes, core renderer styles |
| `plugins/` | 8 bundled plugins (see `docs/ARCHITECTURE.md`) |
| `cmd/a2a-mcp` | MCP→A2A bridge for external agents |
| `cmd/build` | `build.exe`: compiles plugin backends (per-language builders; Go today), then runs `wails3 build` |
| `cmd/test` | `test.exe`: rebuilds plugin backends, then runs `go test` (`./...` by default) |
| `build/windows` | Windows icon, manifest, NSIS/MSIX assets |
| `docs/tasks/` | `proposed/` ideas and `active/` work, with an index in `README.md` |
| `docs/archive/` | archive of completed tasks |
| `scripts/build-plugins` | compile Go plugin backends |
| `scripts/rename` | replace the placeholder name |

## Gotchas

- Windows-only. There are no non-Windows build dirs or `!windows` shims.
- `wails3 update build-assets` regenerates all Wails platforms; prune non-Windows output if run.
- PowerShell 5.1: `Set-Content -Encoding utf8` writes a BOM; use `-Encoding ascii`/`[IO.File]::WriteAllText`.
  The host tolerates a BOM in `plugin.json`, but keep files clean.
- Script execution is disabled on the dev machine: write tooling in Go, not `.ps1`.
- Wails services must be pointers (`application.NewService(&T{})`); exported fields are not bound,
  exported methods are.
- `frontend/bindings` is generated and contains the module path; regenerate after renaming.
- `wails3 build` sometimes reports exit code 1 when piped through PowerShell; check
  `bin/ThinAgent.exe` timestamp instead.
- Plugin dev: rebuilding a backend binary or editing `ui/**`/`plugin.json` reloads it live.
- Host integration tests now use the test binary as their own plugin backend; other plugin tests
  still need `go run ./scripts/build-plugins`.

## Current focus

The cleanup task is archived at `docs/archive/tasks/2026-12-10-reduce-bloat.md` (complete).
Proposed work is tracked in `docs/tasks/proposed/`, work in progress in `docs/tasks/active/`;
`docs/ROADMAP.md` lists priorities.

A2A and self-extension are current development areas. Their interfaces and docs should stay in
`docs/ARCHITECTURE.md`, not in separate plugin docs.

## Renaming

Name tokens (all case variants are handled):

| Token | Meaning |
|---|---|
| `ThinAgent` / `thinagent` / `THINAGENT` | Product name (display / identifiers, binaries / constants) |
| `thinagent-project` | GitHub org (Go module: `github.com/thinagent-project/thinagent`) |
| `com.thinagentproject.thinagent` | Bundle identifier (in `build/config.yml`) — set manually |
| `ThinAgent Project` | Company name in build metadata — set manually |

```sh
go run ./scripts/rename -name Ember -org ember-ai -dry   # preview
go run ./scripts/rename -name Ember -org ember-ai        # apply
```

Afterwards regenerate bindings with `wails3 generate bindings`. If build assets need refreshing,
run `wails3 task common:update:build-assets` and prune non-Windows directories afterward.

The script leaves `docs/archive/**`, `docs/DECISIONS.md`, and `frontend/src/settings.js` alone on
purpose: history, past decisions, and legacy saved-value matchers (`plugin:<oldname>.*`) must not
be rewritten. Edit those by hand, and update the script's `oldName`/`oldOrg` constants so the next
rename starts from the current name.

Rule for contributors: **never hardcode a different spelling of the name** (e.g. "ThinAgent-App",
"thinagenty") so the script stays reliable. Prefer `internal/appinfo` constants over repeating the name.
