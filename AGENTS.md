# ThinAgent - contributor / agent handoff

Read this first, then `docs/VISION.md` (direction) and `docs/ARCHITECTURE.md` (how it works today). Name tokens and the rename
procedure are documented in [Renaming](#renaming).

## What this is

Minimal Windows desktop AI agent app (Go + Wails v3, vanilla JS frontend). Three kinds of code:

- **core** (`internal/`, `frontend/`): window, projects/sessions, runs, agents, settings, secrets, plugin
  host.
- **core plugins** (`core/`): the default product's parts, compiled into the exe: agent engine, model
  provider, tools, MCP client, Git, memory, stats, A2A server, self-extension.
- **third-party plugins**: folders in the user's data folder. `examples/plugins/` has some to copy.

## Rules of the road

- **Everything is replaceable.** This is the project's one hard rule: a third-party plugin must never
  hit "core doesn't support that". So:
  - Something core does on request is an operation: register it with `h.handle(...)` and call it through
    `operation(...)` in the frontend. `handleFixed` takes it away from plugins; do not add one without
    asking.
  - Something the window shows or does is a part: wrap it in `region`, `view`, or `action`
    (`frontend/src/parts.js`) and add it to the guide in `core/selfextend/main.go` (a test checks).
  - Look up elements once, when the module loads, not by id later: a plugin may have replaced the area.
- **Core or core plugin?** See "Where something belongs" in `docs/VISION.md`.
- **Core plugins import only `pkg/`.** They talk to core through the same protocol as third-party ones,
  so anything they can do, those can too.
- **UI text uses standard application terms**, not conversational phrases: Enable/Disable, Uninstall,
  Dependencies, Default provider, System prompt. Labels are short nouns or verbs; descriptions are one
  factual sentence; errors say what failed and what to do. Do not address the reader ("your", "you").
- **Docs:** `VISION.md` is direction, `ARCHITECTURE.md` is the present. Change `ARCHITECTURE.md`
  in the same change as the code it describes, and remove a Known gap when it is closed.
  `DECISIONS.md` records decisions; add one when you change direction.
- **Tasks need a real need.** Do not add speculative tasks to `docs/tasks/`.
- Much of the existing code and the pre-2026-12-10 docs were machine-written and not closely
  reviewed. Check the code before trusting a comment or an old doc claim.

## Run / build / test

```sh
wails3 dev                          # dev mode with hot reload (frontend + Go)
wails3 build                        # builds frontend + bin/ThinAgent.exe
go run ./cmd/build -installer       # app + bin/ThinAgent-amd64-installer.exe (needs NSIS)
go test ./...                       # all tests; nothing needs building first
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
| `internal/plugins` | operations and overrides (`operations.go`, `hostops.go`, `chatops.go`), agents (`agents.go`, `runner.go`), manifest, lifecycle (start, replace, 0.7s poll hot reload), interface registry (defines/provides/consumes, hooks, events, problems), asset middleware |
| `core/<name>/` | the core plugins: `plugin.json`, `ui/`, Go backend; `core/core.go` lists them |
|`internal/procreg`|child-process registry: records backend and plugin child PIDs, reaps orphans on launch, clears on shutdown|
| `internal/settings` | flat dotted-key JSON store (`appearance.*`, `agents.*`, `plugin.<id>.*`, `plugins.disabled`) |
| `internal/secrets` | per-plugin secrets store, DPAPI-encrypted on Windows |
| `internal/paths` | canonical data layout; `data-location.txt` next to the exe (written by the installer), `THINAGENT_DATA_DIR` for isolated instances |
| `internal/appinfo` | name/version/license constants + About data |
| `pkg/rpc`, `pkg/sdk`, `pkg/contracts`, `pkg/agentkit` | JSON-RPC peer; Go plugin SDK; wire types of every interface; shared agent-runner loop |
| `frontend/src/parts.js`, `operation.js` | named regions, views, and actions with their overrides; the one way to ask core for something |
| `frontend/src/main.js` | chat/session rendering, streaming events, Copy/Retry, sidebar search and rename, window controls |
| `frontend/src/modes.js` | full-window plugin modes, `#mode-root` lifecycle, app-menu Modes submenu |
| `frontend/src/agents.js` | agent picker, Settings > Agents |
| `frontend/src/topics.js`, `pluginsettings.js` | Settings pages by topic with plugin cards; controls of declared settings |
| `frontend/src/markdown.js` | core Markdown renderer |
| `frontend/src/toolcard.js` | core tool-call card renderer |
| `frontend/src/plugins.js` | plugin UI loader + `api` object given to `activate(api)` |
| `frontend/src/settings.js` | stored settings, appearance, theme registry, the Settings page |
| `frontend/src/hub.js` | Plugins page: third-party plugins, what each changes, what plugins can change |
| `frontend/src/inspector.js` | right-side Inspector section registry |
| `frontend/src/views.js`, `widgets.js`, `menu.js` | view switcher, DOM helpers, app menu/About |
| `frontend/public/style.css` | all styling, built-in themes, core renderer styles |
| `examples/plugins/` | third-party plugins to copy from; a test runs them |
| `cmd/a2a-mcp` | MCP→A2A bridge for external agents |
| `cmd/build` | runs `wails3 build`; `-installer` also packages it with NSIS |
| `build/windows` | Windows icon, manifest, NSIS installer script (`nsis/project.nsi`); the MSIX assets are unused |
| `docs/tasks/` | `proposed/` ideas and `active/` work, with an index in `README.md` |
| `docs/archive/` | archive of completed tasks |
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
- Third-party plugin dev: point `THINAGENT_PLUGIN_DIRS` at the folder that holds it; editing its
  backend, `ui/**`, or `plugin.json` reloads it live. Core plugins need an app build.
- Host tests use the test binary as a plugin backend (`TestMain` in `internal/plugins`).
- To try a build next to a running copy, set `THINAGENT_DATA_DIR` to another folder. The A2A port can
  only be used by one of them.

## Current focus

See `docs/ROADMAP.md` for the order and `docs/tasks/README.md` for the task index.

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
