# Roadmap

Scope: a private-first, Windows-only desktop daily driver. Proposed work lives in
[`docs/tasks/proposed/`](tasks/proposed/), work in progress in [`docs/tasks/active/`](tasks/active/);
the completed cleanup task is archived at
[`docs/archive/tasks/2026-12-10-reduce-bloat.md`](archive/tasks/2026-12-10-reduce-bloat.md).

## Done

- Windows desktop shell: frameless window, custom top bar, app menu, About, Settings, Plugin Hub.
- Projects and sessions with typed message parts, async streaming runs, and cancellation.
- Plugin host: process lifecycle, hot reload, JSON-RPC, roles, ordered hooks, settings, secrets,
  per-plugin storage, core renderers, composer/Inspector/settings slots.
- Daily-driver plugins: OpenRouter provider, default agent loop, dev tools, Git, memory, session stats.
- A2A server plugin and the `cmd/a2a-mcp` MCP bridge.
- Self-extension helper for plugin authoring, status, and user-plugin files.
- Bloat cleanup: Windows-only build/task/shim prune; demo plugins removed; Markdown, tool cards, Copy,
  and extra themes moved into core; docs consolidated.
- Phase 4 hygiene: aligned Windows/MSIX/exe metadata, added `frontend/dist/.gitkeep`, removed stale backup.

## Next

- **A2A improvements:** make the local server more useful for external agents, tighten auth/defaults,
  and keep its docs in `docs/ARCHITECTURE.md`.
- **Self-extension experiments:** improve how the agent authors and manages user plugins.
- **Context compaction:** `/compact` plus keeping a static system prefix while rebuilding dynamic state.
- **Chat QoL:** retry/regenerate, inline chat rename, scroll-to-bottom button, sidebar chat search.

## Later

- Decision models (`decision.provider`) for fast tool-call guardrails, model routing, and memory scoring.
- Additional providers (Anthropic direct, OpenAI, local/Ollama) and swappable agent loops.
- Deeper UI reskinning and custom layouts.
- Storage upgrade (index or SQLite) if large sessions slow down listing.
- Revisit what a “profile” should mean; `core.profiles` was removed for now.

## Not doing for now

- Mobile/web targets.
- Hosted services, accounts, sync, or a public plugin marketplace.
- OS/WASM sandboxing or non-Go SDKs before the private daily driver is solid.
