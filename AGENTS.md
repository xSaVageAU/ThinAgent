# ThinAgent - contributor / agent handoff

Read this first, then `docs/VISION.md` (direction) and `docs/ARCHITECTURE.md` (how it works today). Name tokens and the rename
procedure are documented in [Renaming](#renaming).

## What this is

Minimal Windows desktop AI chat app (Go + Wails v3, vanilla JS frontend). Tiny core = window,
projects/sessions, streaming chat, settings, secrets, plugin host. The agent loop, LLM provider,
dev tools, Git, memory, stats, A2A server, and self-extension are bundled plugins.

Core UI primitives that every chat needs — Markdown, tool-call cards, and the Copy action — live
in the frontend. Plugins can still override renderers through `api.messages.registerRenderer`.

## Rules of the road

- **Core or plugin?** Apply the test in `docs/VISION.md`: core only if plugins cannot coordinate
  without it, it needs the app process's privileges, or it is a UI primitive every interface would
  copy. Otherwise it is a plugin. When unsure, it is a plugin.
- **No private backdoors.** Bundled plugins (`plugins/core.*`) may use only what a user plugin can.
  The `core.` id prefix is historical; those plugins are not core.
- **No AI vocabulary in core.** Core must not learn new role, hook, tool, or meta-key names that
  belong to a plugin. The existing leaks are listed under Known gaps in `docs/ARCHITECTURE.md`;
  do not add to them.
- **Docs:** `VISION.md` is direction, `ARCHITECTURE.md` is the present. Change `ARCHITECTURE.md`
  in the same change as the code it describes, and remove a Known gap when it is closed.
- **Tasks need a real need.** Do not add speculative tasks to `docs/tasks/`.
- Much of the existing code and the pre-2026-12-10 docs were machine-written and not closely
  reviewed. Check the code before trusting a comment or an old doc claim.

## Run / build / test

```sh
wails3 dev                          # dev mode with hot reload (frontend + Go)
wails3 build                        # builds frontend + bin/ThinAgent.exe
go build -o build.exe ./cmd/build   # compile the all-in-one builder: plugins + app
go run ./cmd/build -installer       # plugins + app + bin/ThinAgent-amd64-installer.exe (needs NSIS)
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
| `internal/plugins` | manifest, lifecycle (spawn, 0.7s poll hot reload), host API, interface registry (defines/provides/consumes, hooks, events, problems), asset middleware |
| `internal/pluginbuild` | manifest discovery + per-language backend builders (`build.exe`, `scripts/build-plugins`) |
|`internal/procreg`|child-process registry: records backend and plugin child PIDs, reaps orphans on launch, clears on shutdown|
| `internal/settings` | flat dotted-key JSON store (`appearance.*`, `plugin.<id>.*`, `plugins.disabled`) |
| `internal/secrets` | per-plugin secrets store, DPAPI-encrypted on Windows |
| `internal/paths` | canonical data layout; `data-location.txt` next to the exe (written by the installer), `THINAGENT_DATA_DIR` for isolated instances |
| `internal/appinfo` | name/version/license constants + About data |
| `pkg/rpc`, `pkg/sdk`, `pkg/contracts`, `pkg/agentkit` | JSON-RPC peer; Go plugin SDK; wire types of every interface; shared agent-runner loop |
| `frontend/src/main.js` | chat/session rendering, streaming events, Copy/Retry, sidebar search and rename, window controls |
| `frontend/src/modes.js` | full-window plugin modes, `#mode-root` lifecycle, app-menu Modes submenu |
| `frontend/src/runnersettings.js` | Settings > Agents: which `agent.runner` the Chats and Projects tabs use |
| `frontend/src/markdown.js` | core Markdown renderer |
| `frontend/src/toolcard.js` | core tool-call card renderer |
| `frontend/src/plugins.js` | plugin UI loader + `api` object given to `activate(api)` |
| `frontend/src/settings.js` | appearance, theme registry, declarative plugin settings/pages |
| `frontend/src/hub.js` | plugin hub: browse, enable/disable, reload, configure |
| `frontend/src/inspector.js` | right-side Inspector section registry |
| `frontend/src/views.js`, `widgets.js`, `menu.js` | view switcher, DOM helpers, app menu/About |
| `frontend/public/style.css` | all styling, built-in themes, core renderer styles |
| `plugins/` | 14 bundled plugins (see `docs/ARCHITECTURE.md`) |
| `cmd/a2a-mcp` | MCP→A2A bridge for external agents |
| `cmd/build` | `build.exe`: compiles plugin backends (per-language builders; Go today), then runs `wails3 build`; `-installer` also packages both with NSIS |
| `cmd/test` | `test.exe`: rebuilds plugin backends, then runs `go test` (`./...` by default) |
| `build/windows` | Windows icon, manifest, NSIS installer script (`nsis/project.nsi`); the MSIX assets are unused |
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

The first priority is the plugin interface model
(`docs/tasks/active/2026-12-10-plugin-interface-model.md`): interfaces with an owner and a
declaration, so plugins can build on each other. Most other tasks depend on it. `docs/ROADMAP.md`
gives the order; `docs/tasks/README.md` is the task index.

Plugin interfaces and contracts are documented in `docs/ARCHITECTURE.md`, not in per-plugin docs.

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
