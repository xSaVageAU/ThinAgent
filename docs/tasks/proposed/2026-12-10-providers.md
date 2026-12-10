# A second LLM provider

**Status:** Proposed
**Created:** 2026-12-10
**Area:** new `llm.provider` plugin, `plugins/core.agent`
**Depends on:** [plugin interface model](2026-12-10-plugin-interface-model.md) slice 1 (the `llm.provider` contract written down)

## Why this exists

OpenRouter is the only provider, so the `llm.provider` contract has been shaped by one
implementation. A second provider is useful on its own and is the test that the contract is real.

## What exists already

- The core model picker lists every running `llm.provider`, calls its `models.list`, and writes
  `plugin.<id>.model` and `role.llm.provider`. Favorites aggregate across providers.
- `core.agent` sends OpenAI-style `messages` and `tools` to `llm.complete` and expects
  `{model, content, toolCalls, usage}` plus `text.delta` / `reasoning.delta` stream chunks.

## Scope

1. **OpenAI-compatible provider first.** A plugin with a configurable base URL and key. One
   implementation covers OpenAI, DeepSeek, Ollama, LM Studio, and most local servers, and the wire
   format already matches what `core.agent` sends.
2. **Anthropic direct second.** It has a different message format, tool-call shape, and explicit
   cache control, so it is the real test of whether the contract is provider-neutral.

## Open questions

- Is the contract's message format "OpenAI chat format" by definition, with other providers
  translating? That is the cheapest honest answer; write it into the contract if so.
- How does cache control fit? Anthropic needs explicit breakpoints; the frozen system prompt is
  the obvious first one. Does the loop mark it, or does the provider infer it?
- Usage fields differ per provider. Normalise in the provider so `message.meta.usage` has one shape.
- Shared Go code (SSE parsing, tool-call delta assembly) should move to `pkg/` once two providers
  duplicate it, not before.
- Several configured endpoints of the same kind (e.g. OpenAI and a local server): one plugin with
  a list of endpoints, or one plugin instance per endpoint? The host has no notion of instances.

## Done when

- Two providers appear in the model picker and can be switched mid-session.
- Tool calls, streaming, reasoning, cancellation, and usage work on both.
- Provider errors show as a readable error in the thread.
- The `llm.provider` contract in the docs matches both implementations.

## References

- `plugins/core.provider.openrouter/main.go`
- `plugins/core.agent/main.go` (`llm.complete` call, stream chunks)
- `frontend/src/modelpicker.js`
- `docs/ARCHITECTURE.md` (Model picker and provider contract)
