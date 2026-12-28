# Decision log

| # | Date | Decision | Status |
|---|---|---|---|
| 1 | 2026-12-06 | Core in Go + Wails v3 | accepted |
| 2 | 2026-12-06 | Core has no agent tools; features come from plugins | accepted |
| 3 | 2026-12-06 | Plugins are out-of-process, any language (Go + JS first for our own plugins) | accepted |
| 4 | 2026-12-06 | Build plugin system before the agent loop | accepted |
| 5 | 2026-12-06 | Placeholder name "Hearth", replaceable via `scripts/rename` | accepted (temporary); superseded by #20 |
| 6 | 2026-12-06 | Plugin transport: newline-delimited JSON-RPC 2.0 over stdio (`pkg/rpc`), kept behind an interface | accepted, implemented |
| 7 | 2026-12-07 | Agent loop is a bundled **core plugin** (`agent.runner` role), not hardcoded in core | accepted |
| 8 | 2026-12-06 | License: MIT | accepted |
| 9 | 2026-12-06 | Customization: declarative settings schema + custom `settings.page` slot + CSS theme tokens (see `ARCHITECTURE.md`) | accepted, implemented |
| 10 | 2026-12-06 | Plugins hot-reload by watching `plugin.json`, `ui/**` and backend binary; UI re-imported with `?v=rev` | accepted |
| 11 | 2026-12-06 | Frameless window with custom top bar on Windows/Linux; native hidden-inset on macOS | accepted; superseded by #16 |
| 12 | 2026-12-06 | Plugin slash commands handled before the responder, after the `chat.beforeSend` hook | accepted, implemented |
| 13 | 2026-12-07 | Private-first, derivative-driven development: build our daily-driver OpenRouter agent as bundled core plugins to shape core's interfaces; defer marketplace, sandboxing, and non-Go SDKs | accepted |
| 14 | 2026-12-07 | `Project` (a folder/workspace on disk) is a lightweight core primitive alongside `Session` | accepted |
| 15 | 2026-12-07 | Extension model: single-owner Roles (swappable), multi-owner Hooks (composable), and sub-slots inside core plugins (no imperative plugin-disables-plugin) | accepted |
| 16 | 2026-12-10 | Windows-only target: remove macOS/Linux/Android/iOS build assets and non-Windows shims; custom frameless title bar on Windows | accepted |
| 17 | 2026-12-10 | Keep A2A (`core.a2a.server` + `cmd/a2a-mcp`) and self-extension; remove demo plugins; move Markdown, tool cards, Copy, and extra themes into core | accepted |
| 18 | 2026-12-10 | Delete `core.profiles` for now; revisit what a profile means later | accepted (deferred) |
| 19 | 2026-12-10 | Consolidate docs into README, AGENTS, VISION, ARCHITECTURE, ROADMAP, and DECISIONS; fold PLUGINS/CUSTOMIZATION/RENAMING into them | accepted |
| 20 | 2026-12-10 | Rename product to "ThinAgent" (`thinagent-project` org, `THINAGENT_*` env vars, `%AppData%\ThinAgent` data root); one-time migration from `Hearth` roots and deprecated `HEARTH_*` env fallbacks; archive, `DECISIONS.md`, and legacy saved-value matchers are hand-edited | accepted, implemented |
| 21 | 2026-12-10 | Two kinds of thing: core and plugins. "Bundled" and "user" are a plugin's origin, not tiers; origin grants no extra host access | accepted |
| 22 | 2026-12-10 | Core admission test: something is core only if plugins cannot coordinate without it, it needs the app process's privileges, or it is a UI primitive every interface would copy (see `VISION.md`) | accepted |
| 23 | 2026-12-10 | Interfaces (services, hooks, events) have an owner: core or the plugin that calls them. Plugins may define interfaces for other plugins; a "library plugin" is an ordinary plugin. Refines #15. Mechanism is the plugin interface model task | accepted as direction; design open |
| 24 | 2026-12-10 | Shared code goes in `pkg/` libraries compiled into plugins; runtime interfaces are for swappable behaviour | accepted |
| 25 | 2026-12-10 | `ARCHITECTURE.md` describes the present only, with a Known gaps list; direction lives in `VISION.md`. `CORE-AND-PLUGINS.md` merged into `ARCHITECTURE.md` | accepted, implemented |
| 26 | 2026-12-10 | Tasks need a real need behind them. Task list pruned from 13 to 7; dropped ones are listed in `docs/tasks/README.md` | accepted, implemented |
| 27 | 2026-12-10 | Interfaces are declared in manifests with `defines`, `provides`, and `consumes`. Names are flat (`tools.provider`); the registry reports duplicate definers. Versions are integers: a provider whose version differs from the definer's is not bound and is reported, but the plugin still loads. Refines #23 | accepted, implemented |
| 28 | 2026-12-10 | The agent-domain interfaces (`llm.provider`, `tools.provider`, `agent.beforeTurn`, `tool.beforeCall`) are defined by `core.agent-contracts`, a manifest-only plugin, with Go types in `pkg/contracts`, so a second runner does not depend on `core.agent` | accepted, implemented |
| 29 | 2026-12-10 | A failing hook handler is skipped and logged; the rest of the pipeline still runs | accepted, implemented |
| 30 | 2026-12-10 | Keep the `core.` prefix on bundled plugin ids for now: renaming needs a data migration and nothing requires it | accepted (deferred) |
| 31 | 2026-12-10 | Interface bindings are per session, given on `StartRun` and kept for later runs. A session bound to a runner that is not running fails instead of falling back. Sessions can have an owner plugin (`meta.owner`), which replaces core's knowledge of `a2a.source` | accepted, implemented |
| 32 | 2026-12-10 | Plugin UIs reach other plugins through `api.services`, resolved like backend calls. The model picker is a plugin (`core.model-picker`); an `llm.provider` owns its model choice (`models.current` / `models.select`, interface version 2), so no plugin writes another's settings. UI streaming waits for a consumer | accepted, implemented |
| 33 | 2026-12-10 | General chats and projects use different agent runners in the same shell, chosen per tab in Settings > Agents and applied as session bindings, instead of separate modes with duplicated chat UIs. `core.agent-chat` offers only read-only tools (`core.tools.web`: Tavily or Brave search, page fetch). Shared runner code is `pkg/agentkit`. The "mode drives its own loop" proof was dropped for lack of a consumer | accepted, implemented |
| 34 | 2026-12-11 | Keep a chat on one OpenRouter upstream through its `session_id` sticky routing, never `provider.order`/`sort` (which turn stickiness off); steer the choice only with `provider.ignore` (no cached-input pricing, low uptime) and `preferred_min_throughput`. Compaction and similar system events render as core `notice` parts, not chat text | accepted, implemented |
| 35 | 2026-12-11 | A runner declares the shell tab it suits (`tab` on its `agent.runner` entry), which is that tab's default until the user picks one, so core never names a plugin. Dev tools always refuse without a project. Refines #33 | accepted, implemented |
| 36 | 2026-12-11 | A project is where the work is: a main folder plus optional others, all described to the agent with their `AGENTS.md` / `CLAUDE.md`. The coding agent loads those files itself, so they no longer depend on the memory plugin. File tools stay inside the project's folders for now; the intent is to replace that limit with a check on risky actions | accepted, implemented (the check is #37) |
| 37 | 2026-12-12 | Risky tool calls are judged by a plugin (`core.overseer`) instead of permission prompts: fixed rules for the clearly harmless and the never allowed, a model for the rest, blocked when no judgment can be made. The agent asks in chat when refused. Default judge is TypeSafe Jev 1.14 through a new `decision.provider` interface: on 88 labelled cases it matched DeepSeek v4.1 Flash (both all correct) at about a seventh of the time and a third of the cost. Adds `required` hook handlers, refining #29. An approved call may leave the project's folders, replacing the `allowOutsideProject` setting | accepted, implemented |
| 38 | 2026-12-29 | One per-user NSIS installer ships the app with its bundled plugins. The app folder and the data folder are chosen separately; the data choice is a `data-location.txt` next to the exe rather than a registry value, relative when the data is inside the app folder, so an install on a removable drive works on any PC and drive letter. A missing data folder is an error, never a silent empty start | accepted, implemented |
