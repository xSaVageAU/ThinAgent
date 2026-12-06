# Hearth

> **Hearth is a placeholder name.** See [docs/RENAMING.md](docs/RENAMING.md) to replace it in one command.

A minimal, hackable desktop AI agent app. Tiny core (window, projects & sessions, streaming chat, plugin host); everything else — agent loop, LLM providers (OpenRouter, etc.), dev tools, session stats, and UI tweaks — is a plugin.

- **Core:** Go + [Wails v3](https://v3alpha.wails.io/) microkernel desktop shell.
- **Core Plugins (the derivative):** Bundled plugins built on the public APIs to form a clean daily-driver agent (like OhMyPi on top of pi, in a desktop UI reminiscent of Antigravity / Claude Code).
- **Plugins:** Separate processes speaking JSON-RPC over stdio + ES module UI, hot-reloaded at runtime without restarting.

## Status

Prototype. Done: chat + sessions UI, theming/settings, custom title bar, working plugin host with hot reload and 4 sample plugins. Next: core primitives (projects, streaming/parts, bus/hooks/registry, secrets), then the first daily-driver plugins (OpenRouter, default agent loop, dev tools, session info). **New contributor or agent? Start with [AGENTS.md](AGENTS.md).**

## Docs

| Doc | Purpose |
|---|---|
| [AGENTS.md](AGENTS.md) | Handoff: map, commands, gotchas, next steps |
| [docs/VISION.md](docs/VISION.md) | Use case, strategy, principles, non-goals |
| [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) | Microkernel + core plugins design and 3-tier extension model |
| [docs/CUSTOMIZATION.md](docs/CUSTOMIZATION.md) | Settings / theming / plugin customization design |
| [docs/PLUGINS.md](docs/PLUGINS.md) | Current plugin manifest + protocol implementation |
| [docs/ROADMAP.md](docs/ROADMAP.md) | Phased plan to the daily-driver derivative |
| [docs/DECISIONS.md](docs/DECISIONS.md) | Decision log (ADR-lite) |
| [docs/RENAMING.md](docs/RENAMING.md) | Replacing the placeholder name |

## Develop

Requires Go 1.26+, Node, and the [wails3 CLI](https://v3alpha.wails.io/getting-started/installation/).

```sh
wails3 dev      # hot-reloading dev mode
wails3 build    # production build into bin/Hearth.exe
```

> `frontend/dist` is not committed. Running a bare `go build` gives a blank "no index.html" error. Always use `wails3 build` / `wails3 dev` (they build the frontend first).
