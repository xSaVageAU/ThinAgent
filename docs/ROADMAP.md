# Roadmap

Scope: a private-first, Windows-only desktop daily driver. Task details are in
[`tasks/`](tasks/README.md); the reasoning behind the order is in [`VISION.md`](VISION.md).

## Next: daily-driver features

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

- Capability enforcement, hung off the interfaces a plugin declares it needs.

## Done

- [Modular core](archive/tasks/2026-12-10-plugin-interface-model.md): core plugins compiled in; every
  core operation and every part of the interface can be wrapped or replaced; agents as configuration;
  Settings by topic; a Plugins page for third-party plugins only.
- Windows desktop shell: frameless window, top bar, app menu, Settings, Plugins page.
- Projects and sessions with typed message parts, streaming runs, cancellation.
- Plugin host: process lifecycle, hot reload, JSON-RPC, roles, hooks, events, settings, secrets,
  per-plugin storage, UI slots, full-window modes.
- Installer that lets the user choose the app and data folders.
- Core plugins: agent engine, OpenRouter provider with a provider-agnostic model picker, dev
  tools, Git, memory, session stats, A2A server with the `cmd/a2a-mcp` bridge, self-extension.
- MCP client: tools from local and remote MCP servers, with sign-in.
- Cleanup: Windows-only, demo plugins removed, Markdown/tool cards/Copy in core, rename to
  ThinAgent, one folder per session.
- [Chat quality-of-life](archive/tasks/2026-12-10-chat-qol.md): retry, inline rename,
  scroll-to-bottom, sidebar search.
- [Context compaction](archive/tasks/2026-12-10-context-compaction.md): `/compact` and automatic
  compaction; the system prompt is rebuilt from current context at each checkpoint.

## Not doing for now

See the non-goals in [`VISION.md`](VISION.md).
