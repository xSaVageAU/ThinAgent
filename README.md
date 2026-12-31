# ThinAgent

A minimal, hackable Windows desktop AI agent. It is complete out of the box, and every part of it can be
swapped: whatever the app does or shows, a plugin can do or show instead.

- **Agents** are configuration: instructions, tools, and a model. Two come with the app, Coding and
  Chat; make your own in Settings.
- **Core plugins** are the app's own parts, compiled in: agent engine, OpenRouter provider, file and
  shell tools, web tools, Git, memory, chat details, A2A server, plugin building, and an overseer that
  checks risky actions before they run.
- **Third-party plugins** are folders you drop in. They can add agents, tools, and panels, and wrap or
  replace anything above, from one button to the model provider or where chats are stored. Backends are
  separate processes speaking JSON-RPC over stdio in any language; UI is an ES module; changes apply
  without a restart. See [`examples/plugins`](examples/plugins/README.md).

If a plugin makes the app unusable, start it with `ThinAgent.exe -safe`.

## Status

Working daily driver. See [docs/ROADMAP.md](docs/ROADMAP.md) for what is next.

**New contributor or agent? Start with [AGENTS.md](AGENTS.md).**

## Requirements

Windows 10/11, Go 1.26+, Node, and the [wails3 CLI](https://v3alpha.wails.io/getting-started/installation/).

## Commands

```sh
wails3 dev                          # hot-reloading dev mode
wails3 build                        # production build into bin/ThinAgent.exe
go run ./cmd/build -installer       # the same, plus the installer in bin/ (winget install NSIS.NSIS)
go test ./...                       # all tests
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
