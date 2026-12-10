# Vision

## What it is

A minimal, hackable Windows desktop AI agent, private-first, built as a daily driver.

A thin core owns the window, projects and sessions, streaming runs, settings, secrets, and the
plugin host. Everything that makes it an *agent* is a plugin: the agent loop, the LLM provider,
tools, Git, memory, stats, A2A, and self-extension.

## Why it exists

CLI agents (OpenCode, OhMyPi, and others) are good fallbacks when hitting limits on commercial
tools, but a CLI limits the UX. Most desktop AI apps are either too niche or too heavy and locked
down. This is a clean desktop workspace with the real power under the hood, where any part can be
replaced.

## The goal: a thin core, infinitely hackable through plugins

Two things should be true:

1. **The core is small and has no opinion about AI.** It could host a different product built
   from a different set of plugins.
2. **Plugins build on each other, not only on core.** A plugin can offer interfaces to other
   plugins, so a new mode can reuse an existing agent loop, and a new agent loop can reuse existing
   tools, memory, and providers.

## Core and plugins

There are two kinds of thing, **core** and **plugins**.

Plugins differ only by origin:

- **Bundled plugins** ship in the repo's `plugins/` folder and make up the default product.
- **User plugins** live in the user's data folder, written by the user or by the agent.

Origin affects how a plugin is shipped and updated. It gives no extra power: bundled plugins use
the same public interfaces as user plugins, with no private backdoors.

A **library plugin** is not a separate tier. It is a plugin whose main job is to offer interfaces
to other plugins.

### What belongs in core

Something belongs in core only if at least one of these holds:

1. **Plugins cannot coordinate without it.** The plugin host, the interface registry, sessions and
   runs as the shared record that the agent, the UI, and A2A all work on.
2. **It needs the app process's privileges.** The window, secrets, child-process control, the data
   layout.
3. **It is a UI primitive every interface would otherwise copy.** Theme tokens, Markdown, the
   tool-call card, DOM helpers.

Everything else is a plugin, even if every user will have it installed. "Everyone needs it" is a
reason to bundle a plugin, not a reason to put it in core.

### Interfaces

- An interface is a named contract: a service, a hook pipeline, or an event.
- Every interface has an **owner**: core, or the plugin whose code calls it. The agent loop owns
  "tools provider" and "before turn"; core does not, because core never calls them.
- A plugin declares what it defines, what it provides, and what it needs, so the app can show how
  plugins fit together and what is missing.
- Shared *code* is a library compiled into plugins. A runtime interface is for *behaviour* that
  should be swappable.

The code does not fully match this yet. `ARCHITECTURE.md` lists the gaps, and the
[plugin interface model](tasks/proposed/2026-12-10-plugin-interface-model.md) task closes them.

## Strategy: derivative-driven

Do not design a plugin platform in the abstract. Build the real thing, a daily-driver coding
agent, as plugins, and let each interface be pulled into existence by a plugin that needs it.

- An interface with one implementation is a guess. A second implementation (a second provider, a
  second agent loop, a mode that drives a loop) is the test.
- If this becomes a public release, the daily driver lifts out as its own bundle of plugins.

## Principles

1. **Thin core, no AI domain.** See the core test above.
2. **No private backdoors.** Bundled plugins use only what user plugins can use.
3. **Swappable and composable.** Single-provider services can be replaced, multi-provider services
   and hook pipelines compose.
4. **Live-modifiable.** Enable, disable, edit, and hot-reload plugins without restarting.
5. **Language-agnostic by protocol.** Backends are separate processes speaking JSON-RPC over stdio.
6. **Self-extending.** The agent can write and repair user plugins.
7. **Grounded work only.** A feature or task needs a real need behind it: something missing in
   daily use, or something this document requires.

## Non-goals (for now)

- Mobile or web targets; any OS other than Windows.
- Hosted services, accounts, sync, or a plugin marketplace.
- Sandboxing or capability enforcement. Plugins are trusted code.
- Plugin SDKs for languages other than Go.
