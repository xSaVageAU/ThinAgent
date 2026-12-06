# Architecture

```mermaid
flowchart LR
  subgraph Core["Core (Go + Wails v3 Microkernel)"]
    UI["Webview shell<br/>projects, sessions, chat, slots"]
    Host["Plugin host<br/>(lifecycle, hot reload, secrets)"]
    Bus["Event bus, Hooks &<br/>Service/Role Registry"]
    Store["Projects, Sessions &<br/>Run state"]
  end
  UI <--> Bus
  Host <--> Bus
  Bus <--> Store
  Host -- "JSON-RPC / stdio" --> P1["Core Plugin: agent"]
  Host -- "JSON-RPC / stdio" --> P2["Core Plugin: openrouter"]
  Host -- "JSON-RPC / stdio" --> P3["Core Plugin: dev tools"]
  Host -- "JSON-RPC / stdio" --> P4["Custom / 3rd-party plugins"]
```

## Layers
- **Core (microkernel)** owns the window, layout/theming, `Project` & `Session` persistence, the async `Run` streaming state machine, the OS-backed secrets store, and the plugin host + bus/registries. It has no hardcoded AI providers, agent loops, or tools.
- **Core Plugins (bundled derivative)** ship with the app and provide the daily-driver experience (`core.provider.openrouter`, `core.agent`, `core.tools.dev`, `core.session-info`). They use the exact same public APIs as any other plugin.
- **Plugin processes** are separate OS processes speaking newline-delimited JSON-RPC 2.0 over stdio (`pkg/rpc`). Reload = stop + respawn that one process. Keep the transport behind an interface so in-process pipes or sockets remain possible later.
- **Plugin UI** is web code (ES modules) served by core under `/plugins/<id>/...` and dynamically `import()`ed into declared **slots** (top bar, sidebar panels, composer, message part renderers, custom settings pages).

## Extension Model (3 tiers)
To keep plugins composable and avoid imperative "plugin A disables plugin B" conflicts:
1. **Single-Owner Roles (Swappable Slots):** For capabilities where one implementation runs at a time (e.g. `agent.runner`, `llm.provider`, a renderer for a specific message part type). Core maintains a registry + active selection (global or per-session), falling back to the default core plugin if a replacement is removed.
2. **Multi-Owner Pipelines (Composable Hooks):** Ordered middleware where many plugins can observe, transform, or short-circuit (e.g. `chat.beforeSend`, `agent.buildContext`, `tool.beforeCall`, `tool.afterCall`).
3. **Sub-Slots inside Core Plugins:** Core plugins delegate sub-features (e.g. context compaction, tool approval) to named sub-slots on the service registry, using their own built-in default only when no other plugin is selected.

## What a plugin can contribute
- **Roles / Services:** `agent.runner`, `llm.provider`, `tools.provider`, or custom named services callable by other plugins via core.
- **Hooks & Events:** Ordered pipeline hooks + pub/sub event subscriptions (`session.*`, `run.*`, `settings.changed`, ...).
- **Commands:** Slash commands (routed via `chat.beforeSend`).
- **UI & Themes:** Declared slots, typed message-part renderers, declarative settings schemas, and CSS variable themes.
- **Storage & Secrets:** Per-plugin data directory + per-plugin secrets store (API keys).

## Hot reload
- Backend plugins: file watcher -> restart process -> re-register contributions.
- Frontend contributions: bump module URL (`?v=rev`) and re-mount cleanly via disposers.
- Core itself: normal `wails3 dev` workflow.

## Security stance
Out-of-process gives crash isolation, **not** sandboxing. Because this is private-first, plugins are trusted code for now — **except** API keys/secrets, which live in an OS-backed secrets store scoped per plugin (never plaintext `settings.json`). Manifest capability enforcement and OS/WASM sandboxing can be layered in before self-extension or public distribution.

## Storage layout (`internal/paths`)
All runtime data lives under `<UserConfigDir>/Hearth` (or `$HEARTH_DATA_DIR` for isolated/portable instances):
- `settings.json` — flat dotted-key core & plugin settings (profile-snapshottable).
- `secrets.json` — DPAPI-encrypted per-plugin credentials (never exported).
- `sessions/` — `_projects.json` + one `<sessionId>.json` per chat.
- `plugins/` — user-installed & self-extended plugin directories.
- `plugin-data/<pluginId>/` — durable plugin `dataDir` (plus `cache/` passed as `cacheDir`, and `state.json` backing UI-only `api.storage`).

