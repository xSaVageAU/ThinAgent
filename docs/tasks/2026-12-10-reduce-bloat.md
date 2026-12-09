# Reduce bloat: Windows-only, plugin pruning, docs cleanup

**Status:** Complete (Phases 1–4)
**Created:** 2026-12-10
**Last updated:** 2026-12-10
**Owner:** agent (executes after review)
**Reviewer:** user

This is a living task document. Update the checkboxes and the Progress log as work lands.
Record new findings instead of rewriting history. Do not silently delete untracked work.

## Locked decisions

- Windows-only: remove macOS/Linux/Android/iOS build assets and shims.
- Keep **A2A** (`core.a2a.server` + `cmd/a2a-mcp`); further A2A work is a separate effort.
- Keep **self-extension** (`core.self-extend`); it will be developed further.
- Move **markdown rendering** into core.
- Move **tool cards** into core; keep `core.session-info` for now as an optional stats/Inspector plugin.
- Delete **`core.profiles`** for now; revisit what a “profile” should be later.
- Delete demo plugins: clock, slash commands, message actions, themes-extra.
- Move the **Copy** button into core; do **not** carry over the character count.
- Fold the extra themes into core.
- Merge `docs/PLUGINS.md` and `docs/CUSTOMIZATION.md` into `docs/ARCHITECTURE.md`.
- Fold `docs/RENAMING.md` into `AGENTS.md`.

## Non-blocking defaults

These are defaults unless you want them changed. They do not block work.

| Item | Default |
|---|---|
| A2A enabled by default | Yes, bundled in `plugins/`; can revisit when improving A2A |
| Copy button scope | All messages, matching the current plugin behavior |
| `core.session-info` display name | Renamed to "Session Stats"; plugin id stays `core.session-info` |
| `EchoResponder` fallback | Keep for development and tests |
| MSIX product identifier | Fix to `com.hearthproject.hearth` from `build/config.yml` |
| Task doc discoverability | Link `docs/tasks/` from `AGENTS.md` during the docs rewrite |
| Orphaned profiles data | Leave `plugin-data/core.profiles/` on disk; harmless |

## Goal

Make this a Windows-only desktop app with a small, intentional bundled plugin set and
documentation that matches the code.

Success means:

- Only Windows build assets, tasks, and Go platform shims remain.
- Markdown and tool cards render without an optional plugin.
- `core.session-info` remains only for usage stats and Inspector sections.
- Demo/test plugins and `core.profiles` are gone.
- A2A and self-extension remain as first-class in-progress features.
- Docs describe the current code and do not repeat the same design in three files.
- `wails3 build` produces `bin/Hearth.exe`, the app opens, and plugin-backed chat still works.

## Non-goals

- No plugin protocol redesign.
- No A2A feature work in this cleanup; track that separately.
- No self-extension redesign in this cleanup.
- No redesign of profiles; the concept is explicitly deferred.
- No deletion of user data, settings, secrets, sessions, or plugin data.
- No full-suite run while edits are still in flight. Verify once per phase.
- No decision to keep macOS/Linux/Android/iOS “just in case”.

## Start here

Execute in this order:

1. **Phase 1 — Windows-only prune.** Isolated, low risk, removes 66 files / 5.5 MB.
2. **Phase 2 — Plugin prune.** No blocking decisions remain.
3. **Phase 3 — Docs rewrite.** Do last, once the plugin set and Windows scope are real.
4. **Phase 4 — Hygiene and final verification.** Clean disk artifacts, verify build and UI.

Do not start Phase 2 before Phase 1 is green.

## Phase 1 — Windows-only prune

Status: **complete** (2026-12-10)

Target: no non-Windows build directories, task branches, or Go `!windows` shims.

- [x] Remove `build/android/`, `build/ios/`, `build/darwin/` (5.2 MB), `build/linux/`, `build/docker/`, `build/appicon.icon/`.
- [x] Keep `build/windows/`, `build/appicon.png`, `build/config.yml`, `build/Taskfile.yml`.
- [x] `Taskfile.yml`: remove `GOOS`, the `darwin`/`linux`/`ios`/`android` includes, the `GOOS` dispatch, and `build:server`/`run:server`/`build:docker`/`run:docker`/`setup:docker`.
- [x] `build/Taskfile.yml`: remove `ios:device:list`, `ios:run:device`, `frontend:vendor:puppertino`, `build:server`, `run:server`, `build:docker`, `run:docker`, `setup:docker`.
- [x] `build/Taskfile.yml`: remove mac arguments from `generate:icons`; generate only `windows/icon.ico`.
- [x] Optional: collapse `yarn`/`pnpm`/`bun` branches to npm only.
- [x] `build/windows/Taskfile.yml`: remove `CROSS_IMAGE`, `build:docker`, the non-Windows CGO dispatch, and `platforms: [linux, darwin]` cleanup branches.
- [x] Keep native build, NSIS, MSIX, and signing.
- [x] `build/config.yml`: remove the iOS block, macOS `cfBundleIconName` comment, commented file associations, and “Other data”.
- [x] `main.go`: remove the `runtime` import and `runtime.GOOS` check; set `Frameless: true`; remove `Mac` options and `MacWindow` fields.
- [x] Delete `internal/plugins/procattr_other.go`.
- [x] Delete `internal/secrets/protect_other.go`.
- [x] Simplify `scripts/build-plugins/main.go` to always append `.exe`.
- [x] Remove `frontend/public/bg-desktop.jpg`, `bg-mobile.jpg`, and `wails.png`; fix the favicon link in `frontend/index.html`.
- [x] Optional: remove `viewport-fit=cover`.
- [x] Update stale references in `VISION.md`, `DECISIONS.md`, `AGENTS.md`, and `README.md`.
- [x] Remove the `.is-mac` CSS rules and the `navigator.platform` macOS branch.

Verification:

- [x] `wails3 build` succeeds.
- [x] Launch `bin/Hearth.exe`; window title `Hearth`, process responding, frameless title bar visible.
- [x] `go test ./internal/... ./pkg/...` passes.
- [x] `go build ./...` passes.

Result: `build/` now contains only `Taskfile.yml`, `appicon.png`, `config.yml`, and `windows/`.
`Taskfile.yml` exposes only `build`/`package`/`run`/`dev` plus MSIX tools. The app builds to
`bin/Hearth.exe` and launches.

Risk: `wails3 update build-assets` regenerates all platform directories. The task is retained
with a warning summary; prune non-Windows output afterward if it is ever run.

## Phase 2 — Plugin prune and consolidation

Status: **complete** (2026-12-10). Result: 8 plugin directories remain.

Settled set:

```text
core.agent
core.provider.openrouter
core.tools.dev
core.git
core.memory
core.self-extend
core.a2a.server
core.session-info
```

`cmd/a2a-mcp` stays as the companion MCP→A2A bridge.

### Disposition

| Plugin | Lines | Action | Reason |
|---|---:|---|---|
| `core.agent` | 598 | Keep | The actual `agent.runner`. |
| `core.provider.openrouter` | 475 | Keep | The actual `llm.provider`. |
| `core.tools.dev` | 492 | Keep | The actual `tools.provider`. |
| `core.git` | 705 | Keep | Coherent daily-driver feature; one backend + Inspector section. |
| `core.memory` | 1011 | Keep | Real feature; large but not redundant. |
| `core.self-extend` | 426 | Keep | Will be developed further; do not delete. |
| `core.a2a.server` | 1455 | Keep | Will be developed further; do not delete. |
| `cmd/a2a-mcp` | 534 | Keep | Companion to A2A; do not delete. |
| `core.session-info` | 472 | Keep, but shrink | Move the `tool_call` renderer (`ui/index.js:155`) into core. Keep usage badge, composer pill, and Inspector sections for now. |
| `core.markdown` | 233 | Move to core | `ui/index.js:183` registers the `text` renderer; without it assistant replies are plain text. |
| `core.profiles` | 577 | Delete for now | Wraps `settings.export`/`settings.apply` (`main.go:151,211`); profile concept is deferred. |
| `hearth.clock` | 40 | Delete | Description says it tests the top bar slot. |
| `hearth.msg-actions` | 41 | Delete; move Copy | Move the Copy button into core message UI; omit the character count. |
| `hearth.slash` | 118 | Delete | Tests process + JSON-RPC; used as a host-test fixture. |
| `hearth.themes-extra` | 33 | Fold into core | Move the three theme maps into `frontend/public/style.css` + `frontend/src/settings.js`; plugin theme API stays. |

### Work

Status: **complete** (2026-12-10).

- [x] Do **not** delete `plugins/core.a2a.server/`, `cmd/a2a-mcp/`, `plugins/core.self-extend/`, or `plugins/core.session-info/`.
- [x] Delete `plugins/core.profiles/`; keep the `settings.addPage` API for future use.
- [x] Delete `plugins/hearth.clock/`.
- [x] Delete `plugins/hearth.slash/`.
- [x] Delete `plugins/hearth.msg-actions/` after moving Copy into core.
- [x] Add a core message Copy button; copy the same text the plugin copied; no character-count setting.
- [x] Fold `hearth.themes-extra` theme maps into `frontend/src/settings.js` and `frontend/public/style.css`; delete the plugin.
- [x] Move markdown rendering to `frontend/src/markdown.js`; keep a built-in fallback and `registerRenderer` for overrides.
- [x] Move the `tool_call` card renderer from `core.session-info` into core UI (`frontend/src/toolcard.js`).
- [x] Split the injected style block in `core.session-info`: tool-card CSS moves to core; usage/Inspector styles stay.
- [x] Leave the `core.session-info` usage badge, composer pill, and Environment/Context/Tools/Files Inspector sections in the plugin for now.
- [x] Rewrite the host integration test to use the test binary as its own backend fixture; no demo plugin dependency.
- [x] Reviewed stale `plugins.disabled` / profile references; left as-is because they are harmless.
- [x] Rename the `core.session-info` display name to “Session Stats”; keep the plugin id to preserve settings keys.
- [x] Migrate legacy `appearance.theme = plugin:hearth.themes-extra:<id>` selections to the matching built-in theme.

Verification:

- [x] `go run ./scripts/build-plugins` — 7 backends built (session-info is UI-only).
- [x] `go test ./internal/... ./pkg/...` — passed.
- [x] `wails3 build` — passed.
- [x] Launch with clean data — `Hearth` window responding; all 7 backend processes spawned (`a2a-server`, `agent`, `devtools`, `gitplugin`, `memory`, `openrouter`, `selfextend`).
- [x] UI Automation on a seeded session — Markdown heading/bold/inline code, Copy action, usage badge, and `read_file` tool card were present in the Hearth window tree.
- [x] No deleted plugin IDs remain in `plugins/`; no code references to the removed plugin IDs remain.
- [x] Theme definitions are present in `settings.js` + `style.css`; build succeeds. Visual Settings theme selection was not directly driven.

Result: 8 plugin directories remain. `core.markdown`, `core.profiles`, `hearth.clock`, `hearth.msg-actions`, `hearth.slash`, and `hearth.themes-extra` are gone. Markdown, tool cards, Copy, and the extra themes now live in core. The host test uses the test binary as a process-level fixture.

Risk: moving renderers into core trades swappability for fewer moving parts. Keep the
`registerRenderer` override so a plugin can still replace the default.

## Phase 3 — Docs consolidation

Status: **complete** (2026-12-10).

Result: `README.md`, `AGENTS.md`, `docs/VISION.md`, `docs/ARCHITECTURE.md`, `docs/ROADMAP.md`,
`docs/DECISIONS.md`, and `docs/tasks/`. `PLUGINS.md`, `CUSTOMIZATION.md`, and `RENAMING.md` were
folded in and deleted. The plugin contract now lives only in `ARCHITECTURE.md`.

Target: 6 core docs plus `docs/tasks/`, no stale claims, one plugin contract.

| File | Action |
|---|---|
| `README.md` | Rewrite status, Windows requirements, commands, docs table. Keep it one screen. |
| `AGENTS.md` | Rewrite map/commands/gotchas/current focus; remove duplicated roadmap and housekeeping; include the renaming section and a `docs/tasks/` pointer. |
| `docs/VISION.md` | Keep, trim to why/what/strategy/non-goals. Remove mobile scaffolding. |
| `docs/ARCHITECTURE.md` | Absorb `PLUGINS.md` + `CUSTOMIZATION.md`: layers, roles/hooks, manifest, backend RPC, UI API, settings, themes, storage. |
| `docs/ROADMAP.md` | Compress to Done / Now / Later / Not doing. Remove completed phase checkboxes. |
| `docs/DECISIONS.md` | Keep ADR-lite; append decisions; fix dead links; mark multi-OS decision superseded. |
| `docs/CUSTOMIZATION.md` | Delete after merge. |
| `docs/PLUGINS.md` | Delete after merge. |
| `docs/RENAMING.md` | Fold into `AGENTS.md`; delete the standalone file. |

Stale claims resolved in Phase 3:

- `AGENTS.md:8` “no agent loop yet” — false; `core.agent` exists.
- `AGENTS.md:34` “4 sample plugins” — 14 directories exist today.
- `AGENTS.md:57` mojibake ellipsis — already `…`; remove the task.
- `README.md:13` prototype/4 sample plugins — stale.
- `docs/PLUGINS.md:3` 4 sample plugins; `:30` “Rust sample: TODO”.
- `docs/CUSTOMIZATION.md:3` draft; `:25` “Next step when plugins start” — plugins exist.
- `docs/ROADMAP.md` completed phases still presented as open work.
- `docs/VISION.md:27` “Wails scaffolding exists” for mobile — remove.
- `docs/DECISIONS.md:15` multi-OS title bar; update or supersede.
- `docs/DECISIONS.md:9` links to deleted `CUSTOMIZATION.md`.

Verification:

- [x] Every docs table link resolves (Node link check).
- [x] `rg` for deleted plugin/doc names, “no agent loop”, and “4 sample” outside the task doc returns only intentional ADR history.
- [x] `AGENTS.md` map matches the actual directories and commands.

## Phase 4 — Hygiene

Status: **complete** (2026-12-10).

- [x] Fixed the MSIX identifier to `com.hearthproject.hearth`; also aligned `build/windows/wails.exe.manifest`, `build/windows/info.json`, `build/config.yml`, and the NSIS default version to `0.0.1`.
- [x] Added `frontend/dist/.gitkeep`; the Vite `closeBundle` hook restores it after `emptyOutDir`.
- [x] Removed `plugins/core.a2a.server/bin/a2a-server.exe~`; kept `bin/a2a-mcp.exe` as the A2A bridge.
- [x] Kept `EchoResponder` as a development/test fallback.
- [x] Optional maintainability split reviewed and deferred; not part of this cleanup.

Verification:

- [x] `wails3 build` succeeds with the updated metadata.
- [x] `frontend/dist/.gitkeep` still exists after a production build.
- [x] Built exe metadata reports version `0.0.1`, product name `Hearth`, and the app description.
- [x] App launches (window `Hearth`, responding).
- [x] No `*.exe~` backups remain.

## Definition of done

- [x] Build directories: only `build/windows` plus shared config/icons.
- [x] Taskfiles: no non-Windows targets, no server/Docker targets.
- [x] Go: no `!windows` shims; no `runtime.GOOS` branch in `main.go`.
- [x] Plugins: 8 retained; demo/test plugins and `core.profiles` gone; A2A and self-extension present.
- [x] Renderers: markdown and tool cards work without optional plugins.
- [x] `core.session-info` remains as the stats/Inspector plugin.
- [x] Copy button works in core; no character count.
- [x] Themes from `hearth.themes-extra` available as built-in themes.
- [x] Docs: 6 core docs plus `docs/tasks/`, no dead links, no stale “no agent loop”/“4 samples”.
- [x] `wails3 build` succeeds and the app opens with a working agent chat.
- [x] `go test ./internal/...` passes.
- [x] No untracked experiment deleted; A2A and `cmd/a2a-mcp` retained.

## Risks / notes

- `wails3 update build-assets` can recreate deleted platform directories.
- A2A and `cmd/a2a-mcp` are currently untracked. Keep them and make sure they are committed as part of the A2A work.
- Deleting `core.profiles` leaves orphaned `plugin-data/core.profiles/` on disk and stale profile settings keys; harmless, but remove the directory if convenient.
- Deleting plugins leaves stale IDs in `plugins.disabled`; harmless.
- The host integration test now uses the test binary as its own plugin backend; no demo plugin is required.
- Moving renderers into core grows the frontend; keep the override seam to preserve extensibility.
- `core.session-info` is retained tentatively. Revisit whether its stats/Inspector sections belong in core later.
- Only Windows compilation will be exercised after Phase 1. That is intentional.

## Progress log

| Date | Change | By |
|---|---|---|
| 2026-12-10 | Created task document from repo audit | agent |
| 2026-12-10 | Reviewed decisions: keep A2A + self-extend; move renderers; remove demos; fold themes; move Copy; merge docs | user |
| 2026-12-10 | Updated task to reflect locked decisions; marked profiles/session-info/renaming as remaining questions | agent |
| 2026-12-10 | Deleted profiles for now; kept session-info as stats plugin; folded renaming into AGENTS; all blocking decisions settled | user + agent |
| 2026-12-10 | Phase 1 complete: removed non-Windows build dirs/tasks/shims/assets; `wails3 build`, `go build ./...`, focused tests, and window launch verified | agent |
| 2026-12-10 | Phase 2 complete: removed 6 plugins; moved markdown/tool cards/Copy/themes into core; rewrote host fixture; build, tests, launch, plugin spawn, and UI Automation verified | agent |
| 2026-12-10 | Phase 3 complete: consolidated docs into README/AGENTS/VISION/ARCHITECTURE/ROADMAP/DECISIONS; folded and deleted PLUGINS/CUSTOMIZATION/RENAMING; links checked | agent |
| 2026-12-10 | Phase 4 complete: aligned Windows/MSIX/exe metadata, added preserved dist placeholder, removed stale backup; build, exe metadata, and launch verified | agent |
