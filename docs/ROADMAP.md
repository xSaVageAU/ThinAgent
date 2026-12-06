# Roadmap

Strategy: build the **first real derivative** (our daily-driver OpenRouter + DeepSeek desktop agent) as bundled core plugins, letting its real needs pull core's interfaces into shape.

## Phase 0 - Foundations
- [x] Wails v3 scaffold, placeholder name + rename script
- [x] License: MIT
- [x] Core vision & architecture direction settled (`VISION.md`, `DECISIONS.md`)

## Phase 1 - Shell
- [x] Chat window + sessions sidebar with echo responder (`chat.Responder` seam)
- [x] Local session persistence (JSON files in user config dir)
- [x] Custom frameless title bar, theming, settings dialog, app menu

## Phase 2 - Core Primitives (what the first derivative needs)
- [x] Plugin host prototype: spawn/stop/reload processes, UI loader, top bar + message slots, hot reload, declarative settings, 4 sample plugins
- [ ] **Projects & structured data model:** add `Project` (workspace folder) alongside `Session`; evolve `Message` from plain `Text` to typed `Parts` + `Meta`; move from blocking `SendMessage` to async streaming `Run` lifecycle (`StartRun` / `CancelRun`, concurrent sessions)
- [ ] **Broker & protocol upgrades:** cancellable RPC contexts + streaming notifications in `pkg/rpc`; core Event bus, ordered Hook pipeline (migrate `/commands` to `chat.beforeSend`), and Service/Role registry for plugin-to-plugin calls via core
- [ ] **Secrets & basic safety:** OS-backed per-plugin secrets store (for API keys, separate from plaintext `settings.json`); remove unrestricted `api.raw.get`
- [ ] **Frontend extension contract:** incremental/part-based chat rendering (replace full `replaceChildren()`), plugin part renderers, composer/sidebar/`settings.page` slots, and user approval/prompt dialogs

## Phase 3 - First Derivative (Minimum Viable Daily Driver)
Bundled core plugins using only public APIs:
- [ ] `core.provider.openrouter` — OpenRouter API (streaming, tool calls, model selection, token/cost usage)
- [ ] `core.agent` — default `agent.runner` loop (provider -> tools -> stream back, with hooks & sub-slots for compaction/approval)
- [ ] `core.tools.dev` — Pi-style minimal coding toolset (`read`, `write`, `edit`, `shell` scoped to active project)
- [ ] `core.session-info` — UI plugin for live context window % and session token/cost stats

## Phase 4 - Daily-Driver Polish & Hackability
- [ ] Additional providers (Anthropic, OpenAI, local/Ollama) & swappable agent loops
- [ ] Deeper UI reskinning & custom layouts
- [ ] Self-extension: let the agent author/edit plugins for its own workspace
- [ ] Storage upgrade (index or SQLite) if large agent sessions slow down session listing

## Phase 5 - Ecosystem (only if/when made public)
- [ ] Split derivative cleanly from core repo; pick final name & repo
- [ ] Non-Go reference plugin (Rust) & standalone protocol spec
- [ ] Plugin install/uninstall UI, capability/permission prompts, sandboxing review
