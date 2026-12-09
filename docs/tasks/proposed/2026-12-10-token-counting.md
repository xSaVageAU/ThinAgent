# Local token counting

**Status:** Proposed
**Created:** 2026-12-10
**Area:** core tokenizer + UI estimates (Inspector, system prompt / memory / tool definitions)
**Origin:** conversation, 2026-12-10
**Depends on:** none (implementation details undecided)

## Why this exists

Today we cannot answer "how many tokens does this cost?" without calling a provider. We want a
local tokenizer so the app can show estimates for the pieces it assembles before a request:
system prompt, memories, tool definitions, AGENTS.md, conversation history, compaction input/output.

## Idea in one line

Bundle a local tokenizer (candidate: the Rust crate `tiktoken-rs`) and use it to estimate token
counts for individual prompt fragments and totals, so the UI can show sizes without a live API call.

## Questions to resolve (when work starts)

- Which tokenizers/encodings we actually need, and what to do for providers that are not
  OpenAI-compatible (approximation? per-provider tables? model metadata?).
- Where counting runs: a Go helper, a sidecar/bindings around the Rust crate, or a pure-Go
  alternative; whether the Rust dependency is acceptable given the Windows-only Go host.
- What the estimate is attached to: system prompt, memory blocks, tool schemas, session history,
  compaction summaries, or a per-request total.
- Where it surfaces: Inspector section, composer/context meter, a plugin "tokens" pane, or all.
- Cost implications (USD) are explicitly out of scope until token counts exist.
- Caching: counts are cheap but history is long; decide when to recompute.

## Constraints / non-goals

- Estimates only; never a source of truth for billing or truncation decisions.
- No network calls for counting.
- Do not block message sending or the agent loop on tokenization.
- Core stays provider-agnostic; any provider-specific tokenizer choice must be pluggable.

## Tentative done (very rough)

- A reusable count function usable by core and plugins.
- Estimates shown for the static prefix pieces (system prompt, memory, tools) and history.
- A short doc note on which tokenizer is used and how accurate it is.
