# Roadmap

Scope: a private-first, Windows-only desktop daily driver. Task details are in
[`tasks/`](tasks/README.md); the reasoning behind the order is in [`VISION.md`](VISION.md).

## Now: set the foundation

- **[Plugin interface model](tasks/active/2026-12-10-plugin-interface-model.md).** Interfaces
  with an owner, a declaration, and a version; plugins building on plugins; per-run runner
  binding; plugin UI access to other plugins. Proven by a second agent loop and a mode that drives
  one.

## Next: daily-driver features

Each of these also exercises the interface model.

- **[A second LLM provider](tasks/proposed/2026-12-10-providers.md):** OpenAI-compatible first,
  then Anthropic direct.
- **[Self-extension](tasks/proposed/2026-12-10-self-extension.md):** the agent can see why its
  plugin failed and iterate.

## Any time

Independent of the above.

- **[A2A](tasks/proposed/2026-12-10-a2a-improvements.md):** safer defaults, lifecycle tests, bridge
  setup.
- **[Local token counting](tasks/proposed/2026-12-10-token-counting.md):** estimates from a
  plugin-provided interface.

## Later

Direction, not yet tasks.

- Core's own host methods become interfaces it provides, on the same path plugins use.
- The default chat shell becomes a mode like any other.
- Capability enforcement, hung off the interfaces a plugin declares it needs.

## Done

- Windows desktop shell: frameless window, top bar, app menu, Settings, Plugin Hub.
- Projects and sessions with typed message parts, streaming runs, cancellation.
- Plugin host: process lifecycle, hot reload, JSON-RPC, roles, hooks, events, settings, secrets,
  per-plugin storage, UI slots, full-window modes.
- Installer that ships the bundled plugins and lets the user choose the app and data folders.
- Bundled plugins: agent loop, OpenRouter provider with a provider-agnostic model picker, dev
  tools, Git, memory, session stats, A2A server with the `cmd/a2a-mcp` bridge, self-extension.
- Cleanup: Windows-only, demo plugins removed, Markdown/tool cards/Copy in core, rename to
  ThinAgent, one folder per session.
- [Chat quality-of-life](archive/tasks/2026-12-10-chat-qol.md): retry, inline rename,
  scroll-to-bottom, sidebar search.
- [Context compaction](archive/tasks/2026-12-10-context-compaction.md): `/compact` and automatic
  compaction; the system prompt is rebuilt from current context at each checkpoint.

## Not doing for now

See the non-goals in [`VISION.md`](VISION.md).
