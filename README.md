# ThinAgent

A minimal, hackable Windows desktop AI agent. Tiny Go + Wails v3 core (window, projects,
sessions, streaming chat, plugin host); the agent loop, OpenRouter provider, dev tools, Git,
memory, stats, A2A server, and self-extension are bundled plugins.

- **Core:** Go + [Wails v3](https://v3alpha.wails.io/) microkernel desktop shell, Windows-only.
- **Bundled plugins:** `core.agent`, `core.provider.openrouter`, `core.tools.dev`, `core.git`,
  `core.memory`, `core.session-info`, `core.self-extend`, `core.a2a.server`.
- **Plugins:** separate processes speaking JSON-RPC over stdio + ES module UI, hot-reloaded
  without restarting the app.

## Status

Working prototype daily driver. Chat, projects/sessions, streaming agent runs, OpenRouter,
dev tools, Git, memory, session stats, A2A, and self-extension all work. The cleanup and
hardening pass is complete and archived at
[docs/archive/tasks/2026-12-10-reduce-bloat.md](docs/archive/tasks/2026-12-10-reduce-bloat.md);
next work is tracked in [docs/tasks/](docs/tasks/) and [docs/ROADMAP.md](docs/ROADMAP.md).
**New contributor or agent? Start with [AGENTS.md](AGENTS.md).**

## Requirements

Windows 10/11, Go 1.26+, Node, and the [wails3 CLI](https://v3alpha.wails.io/getting-started/installation/).

## Commands

```sh
wails3 dev                          # hot-reloading dev mode
wails3 build                        # production build into bin/ThinAgent.exe
go build -o build.exe ./cmd/build   # compile the all-in-one builder
go run ./cmd/build                  # same thing without a binary: plugins + app
./build.exe -clean                  # wipe built binaries, rebuild everything
go build -o test.exe ./cmd/test     # compile the test runner
./test.exe                          # plugin backends + full go test suite
go run ./scripts/build-plugins      # compile Go plugin backends only
go test ./internal/... ./pkg/...    # focused tests
```

> `frontend/dist` is not committed. Running a bare `go build` gives a blank "no index.html"
> error. Always use `wails3 build` / `wails3 dev` so the frontend is built first.

## Docs

| Doc | Purpose |
|---|---|
| [AGENTS.md](AGENTS.md) | Handoff: commands, map, gotchas, renaming, current focus |
| [docs/VISION.md](docs/VISION.md) | Why it exists, strategy, principles, non-goals |
| [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) | Core, bundled plugins, plugin contract, customization, storage |
| [docs/CORE-AND-PLUGINS.md](docs/CORE-AND-PLUGINS.md) | Current-state boundary map: core vs bundled vs drop-in, seams, capability surface, leaks |
| [docs/ROADMAP.md](docs/ROADMAP.md) | Done / next / later / not doing |
| [docs/DECISIONS.md](docs/DECISIONS.md) | Decision log (ADR-lite) |
| [docs/tasks/](docs/tasks/) | Proposed and active tasks |
| [docs/archive/](docs/archive/) | Archive of completed tasks |
