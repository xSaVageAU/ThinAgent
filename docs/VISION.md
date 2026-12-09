# Vision

## What it is

A minimal, hackable Windows desktop AI agent — private-first, built as a daily driver. A tiny
core owns the window, projects and sessions, streaming runs, settings, secrets, and the plugin
host. The actual product is a bundled set of **core plugins**: agent loop, OpenRouter provider,
dev tools, Git, memory, stats, A2A, and self-extension.

## Why it exists

CLI agents (OpenCode, OhMyPi, etc.) are good fallbacks when hitting limits on commercial tools
like Claude Code or Antigravity, but CLI UX is limiting. Most desktop AI apps are either too
niche or too heavy and locked down. This is a clean desktop workspace — chat, projects and
sessions, lightweight usage/cost info — with the real power under the hood.

## Strategy: derivative-driven core

Instead of designing an abstract plugin platform in a vacuum, build the first real derivative
(our daily-driver coding agent) alongside the core, putting its features behind plugins that talk
to core's public interfaces.

- Every core interface is pulled into existence by a real plugin that needs it.
- Core stays tiny and domain-agnostic; bundled plugins provide the agent loop, providers, tools,
  stats, and integrations.
- If this becomes a public release later, the derivative can be lifted out as its own plugin bundle.

## Principles

1. **Tiny microkernel core.** Window, layout/theming, Projects & Sessions, Run/streaming lifecycle,
   secrets, plugin host, event bus, hooks, and the service/role registry.
2. **Core UI primitives.** Markdown, tool-call cards, and Copy live in core because every chat needs
   them. Plugins can override renderers through the public API.
3. **Everything else is a plugin.** Bundled plugins use the same public APIs as third-party plugins —
   no private backdoors.
4. **Swappable and tweakable.** Single-owner roles (`agent.runner`, `llm.provider`, `tools.provider`),
   ordered hook pipelines (`chat.beforeSend`, `agent.beforeTurn`, `tool.beforeCall`), and sub-slots
   inside core plugins.
5. **Live-modifiable.** Enable, disable, edit, and hot-reload plugins without restarting the app.
6. **Language-agnostic by protocol.** Out-of-process JSON-RPC over stdio keeps the door open for any
   language; our own plugins start in Go + JS.
7. **Self-extending.** The agent has a bundled self-extension helper and can author user plugins.

## Non-goals (for now)

- Mobile/web targets.
- Hosted services, accounts, sync, or a public plugin marketplace.
- OS sandboxing or multi-language SDKs before the private daily driver is solid.
