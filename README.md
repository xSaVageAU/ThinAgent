# ThinAgent

A minimal, hackable Windows desktop AI agent. A thin Go + Wails v3 core (window, projects,
sessions, streaming runs, plugin host) with everything that makes it an agent supplied by plugins.

- **Core:** Go + [Wails v3](https://v3alpha.wails.io/), Windows-only. No provider, agent loop, or
  tool is built in.
- **Plugins:** separate processes speaking JSON-RPC over stdio, plus ES-module UI, hot-reloaded
  without restarting the app.
- **Bundled plugins:** agent loop, OpenRouter provider, dev tools, Git, memory, session stats,
  A2A server, self-extension, an overseer that checks risky actions before they run, and a
  reference mode.

## Status

Working daily driver. The current focus is making plugin interfaces first-class so plugins can
build on each other; see [docs/ROADMAP.md](docs/ROADMAP.md).

**New contributor or agent? Start with [AGENTS.md](AGENTS.md).**

## Requirements

Windows 10/11, Go 1.26+, Node, and the [wails3 CLI](https://v3alpha.wails.io/getting-started/installation/).

## Commands

```sh
wails3 dev                          # hot-reloading dev mode
wails3 build                        # production build into bin/ThinAgent.exe
go build -o build.exe ./cmd/build   # compile the all-in-one builder
go run ./cmd/build                  # same thing without a binary: plugins + app
go run ./cmd/build -installer       # plugins + app + installer in bin/ (winget install NSIS.NSIS)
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
| [AGENTS.md](AGENTS.md) | Handoff: commands, code map, gotchas, renaming |
| [docs/VISION.md](docs/VISION.md) | Where the project is going: goal, what belongs in core, principles |
| [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) | How it works today: core, plugins, plugin contract, known gaps |
| [docs/ROADMAP.md](docs/ROADMAP.md) | Order of work |
| [docs/tasks/](docs/tasks/README.md) | Proposed and active tasks |
| [docs/DECISIONS.md](docs/DECISIONS.md) | Decision log |
| [docs/archive/](docs/archive/README.md) | Completed tasks |
