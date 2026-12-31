# Local token counting

**Status:** Proposed
**Created:** 2026-12-10
**Area:** new plugin providing a token-count interface; Inspector and composer UI
**Origin:** user request, 2026-12-10
**Depends on:** [plugin interface model](../../archive/tasks/2026-12-10-plugin-interface-model.md) (done) for cross-plugin use; a single-plugin version does not

## Why this exists

The app cannot answer "how many tokens does this cost?" without calling a provider. A local
tokenizer would let it show estimates for the pieces assembled before a request: system prompt,
memories, tool definitions, `AGENTS.md`, conversation history, and compaction input and output.

## Idea

Bundle a local tokenizer and use it to estimate token counts for individual prompt fragments and
totals, so the UI can show sizes with no network call.

## Where it belongs

Not in core: core has no AI domain, and a tokenizer is provider-specific. It fits as a plugin
that provides a small interface, for example `tokens.count({model, texts[]}) -> counts[]`, which
`core.session-info`, `core.memory`, and the agent loop can consume. That makes it a first real
case of one plugin offering an interface to others.

## Open questions

- **Tokenizer.** Candidate: the Rust crate `tiktoken-rs`, which would run as the plugin's backend
  process (a plugin backend can be any language, so no Rust in the Go host). A pure-Go tiktoken
  port would avoid a second toolchain in the build. Compare accuracy and build cost.
- **Non-OpenAI models.** Tiktoken encodings are only exact for OpenAI models. For others, is an
  approximation with a stated error margin acceptable? Probably yes: these are estimates.
- **What gets counted.** The system prompt and tool schemas are assembled inside `core.agent`, so
  the loop must either expose them or ask for the count itself and publish it in `message.meta`.
- **Where it shows.** Inspector section, composer context meter, or both.
- **Caching.** History is long and mostly unchanged between turns; count incrementally.

## Constraints

- Estimates only. Never the source of truth for billing or for truncation decisions; the
  provider's reported usage stays authoritative.
- No network calls for counting.
- Never block sending a message or the agent loop on tokenisation.
- Cost in USD is out of scope until counts exist.

## Done when

- A count interface other plugins can call.
- Estimates shown for the static prefix pieces (system prompt, memory, tools) and for history.
- A short note in the docs on which tokenizer is used and how accurate it is.
