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
- [x] **Projects & structured data model:** `Project` (workspace folder) alongside `Session`, typed `Message.Parts` + `Meta`, async streaming `Run` lifecycle (`StartRun` / `CancelRun`, concurrent sessions)
- [x] **Broker & protocol upgrades:** cancellable RPC contexts + FIFO streaming notifications in `pkg/rpc`, core Event bus, ordered Hook pipeline, Service/Role registry, `PATH` backend runtimes, `session.setMeta`, `settings.export`/`apply`
- [x] **Secrets & storage:** OS-backed DPAPI per-plugin secrets store (removed `api.raw.get`), canonical `internal/paths` (`HEARTH_DATA_DIR`), plugin `cacheDir`, and UI `api.storage`
- [x] **Frontend extension contract:** incremental/part-based chat rendering, streaming-aware part renderers, switchable work display modes (`Interleaved` / `Drawer` / `Expanded`), `composer`, `inspector`, and `settings.addPage` slots

## Phase 3 - First Derivative (Minimum Viable Daily Driver)
Bundled core plugins using only public APIs:
- [x] `core.provider.openrouter` — OpenRouter API (streaming, tool calls, model switcher, Anthropic `cache_control`, token/cost/cache usage)
- [x] `core.agent` — default `agent.runner` loop (tool discovery, multi-step loop, preserved tool history, frozen Turn-1 system prefix + tail `<context-update>` deltas)
- [x] `core.tools.dev` — Pi-style minimal coding toolset (`read_file`, `write_file`, `edit_file`, `list_dir`, `grep_search`, `run_shell` scoped to active project)
- [x] `core.session-info` — collapsible tool cards, per-message & session usage/cache-hit stats, right-side Inspector sections
- [x] `core.markdown` — streaming-friendly Markdown + copyable code blocks renderer

## Phase 4 - Daily-Driver Polish & Hackability
- [x] `core.git` — Inspector Git status, branch/ahead-behind, staged/modified/untracked files, line stats, collapsible multi-file diff modal
- [x] `core.memory` — scoped Markdown memories (Global & Project) + `AGENTS.md`/`CLAUDE.md` auto-loader + cache-preserving tail deltas + Inspector editor
- [x] `core.profiles` — save/apply/update/delete full plugin + appearance configuration snapshots
- [x] `core.self-extend` — on-demand Hearth plugin authoring guide, live plugin status/errors, and scoped user-plugin file management
- [ ] **Decision models (`decision.provider` role — e.g. Jev 1.14 / TypeSafe AI):** optional fast (~90ms), low-cost discriminative decision layer for:
  - Background "full-send" safety guardrails on `tool.beforeCall` (blocking destructive commands without manual approval popups)
  - Turn-1 automatic model routing (cheap model vs. heavy reasoning model)
  - Memory relevance scoring (scaling `core.memory` to 100+ notes without vector DBs) & smart memory-save gating
  - Turn-1 tool/plugin pruning (deferred tools) & optional visual/UI verification via Jev's image + `Box` outputs
- [ ] Context compaction (`/compact` + keeping static header pinned while rebuilding dynamic state)
- [ ] Chat QoL: retry/regenerate last reply, inline chat rename, floating scroll-to-bottom button, sidebar chat search
- [ ] Additional providers (Anthropic direct, OpenAI, local/Ollama) & swappable agent loops
- [ ] Deeper UI reskinning & custom layouts
- [ ] Storage upgrade (index or SQLite) if large agent sessions slow down session listing

## Phase 5 - Ecosystem (only if/when made public)
- [ ] Split derivative cleanly from core repo; pick final name & repo
- [ ] Non-Go reference plugin (Rust) & standalone protocol spec
- [ ] Plugin install/uninstall UI, capability/permission prompts, sandboxing review
