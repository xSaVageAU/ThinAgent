# Decision log

| # | Date | Decision | Status |
|---|---|---|---|
| 1 | 2026-12-06 | Core in Go + Wails v3 | accepted |
| 2 | 2026-12-06 | Core has no agent tools; features come from plugins | accepted |
| 3 | 2026-12-06 | Plugins are out-of-process, any language (Go + JS first for our own plugins) | accepted |
| 4 | 2026-12-06 | Build plugin system before the agent loop | accepted |
| 5 | 2026-12-06 | Placeholder name "Hearth", replaceable via `scripts/rename` | accepted (temporary) |
| 6 | 2026-12-06 | Plugin transport: newline-delimited JSON-RPC 2.0 over stdio (`pkg/rpc`), kept behind an interface | accepted, implemented |
| 7 | 2026-12-07 | Agent loop is a bundled **core plugin** (`agent.runner` role), not hardcoded in core | accepted |
| 8 | 2026-12-06 | License: MIT | accepted |
| 9 | 2026-12-06 | Customization: declarative settings schema + custom `settings.page` slot + CSS theme tokens (see `CUSTOMIZATION.md`) | accepted; schema + themes implemented, `settings.page` slot pending |
| 10 | 2026-12-06 | Plugins hot-reload by watching `plugin.json`, `ui/**` and backend binary; UI re-imported with `?v=rev` | accepted |
| 11 | 2026-12-06 | Frameless window with custom top bar on Windows/Linux; native hidden-inset on macOS | accepted |
| 12 | 2026-12-06 | Plugin slash commands handled before the responder (will migrate to a `chat.beforeSend` hook) | accepted |
| 13 | 2026-12-07 | Private-first, derivative-driven development: build our daily-driver OpenRouter agent as bundled core plugins to shape core's interfaces; defer marketplace, sandboxing, and non-Go SDKs | accepted |
| 14 | 2026-12-07 | `Project` (a folder/workspace on disk) is a lightweight core primitive alongside `Session` | accepted |
| 15 | 2026-12-07 | Extension model: single-owner Roles (swappable), multi-owner Hooks (composable), and sub-slots inside core plugins (no imperative plugin-disables-plugin) | accepted |
