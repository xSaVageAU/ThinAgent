# Vision

## What it is
A minimal, hackable desktop AI agent app — built **private-first** as a daily driver, with a tiny core and a bundled set of **core plugins** that form the actual product ("the derivative", like OhMyPi on top of pi).

### The real use case
- **Why it exists:** CLI agents (OpenCode, OhMyPi, etc.) are great fallbacks when hitting limits on commercial tools like Claude Code or Antigravity, but CLI UX is limiting. Most desktop AI apps are either too niche or too heavy and locked down.
- **What it feels like:** Clean desktop workspace reminiscent of Antigravity / Claude Code — a chat window, a sidebar for **projects and sessions**, and lightweight session info (context usage, cost/tokens) — while the real power happens under the hood.
- **Models:** Plug in an OpenRouter API key (e.g. DeepSeek and other high price-to-performance models) out of the box, with other providers easy to add as plugins.
- **Customisation:** Infinitely extendable to fit personal workflows, and nearly completely reskinnable via themes and UI plugins.

## Strategy: Derivative-driven Core
Instead of designing an abstract plugin platform in a vacuum, we build **the first real derivative** (our daily-driver coding/AI agent) right alongside the core, putting its features behind plugins that talk to core's public interfaces.
- Every core interface is pulled into existence by a real plugin that needs it.
- Core stays tiny and domain-agnostic; the bundled "core plugins" provide the agent loop, LLM providers, dev tools, and session stats.
- If this ever becomes a public release later, the derivative can be lifted out cleanly as its own plugin bundle on top of the core.

## Principles
1. **Tiny microkernel core.** Core owns the window, layout/theming, Projects & Sessions store, async Run/streaming lifecycle, Secrets store, Plugin host, Event bus, Hook pipeline, and Service/Role registry. No hardcoded LLM providers, agent loops, or coding tools.
2. **Everything else is a plugin.** Shipped "core plugins" use the exact same public APIs as third-party plugins — no private backdoors.
3. **Swappable and tweakable.** Core features are exposed through **single-owner roles** (swap the entire `agent.runner` or `llm.provider`), **multi-owner hook pipelines** (transform context, intercept tool calls, handle `/commands`), and **sub-slots** (override just compaction or approval inside the default agent).
4. **Live-modifiable.** Enable, disable, edit, and hot-reload plugins without restarting the app.
5. **Language-agnostic by protocol.** Out-of-process JSON-RPC over stdio keeps the door open for any language, even though our own core plugins start in Go + JS.
6. **Self-extending (later).** Once the daily driver works, the agent can author and tweak plugins for itself.

## Non-goals (for now)
- Mobile/web targets (Wails scaffolding exists for them; ignore).
- Hosted services, accounts, sync, or a public plugin marketplace.
- Premature OS sandboxing or multi-language SDKs before the private daily driver is solid.
