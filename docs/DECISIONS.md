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
