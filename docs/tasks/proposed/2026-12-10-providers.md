# Additional LLM providers

**Status:** Proposed
**Created:** 2026-12-10
**Area:** `llm.provider` plugins
**Origin:** `docs/ROADMAP.md` Later
**Depends on:** provider contract

## Why this exists

OpenRouter is the only provider. Direct Anthropic, OpenAI, and local/Ollama providers are queued,
and each has different streaming, tool-call, cache, and auth behavior.

## Questions to resolve

- What is the minimum `llm.provider` contract: messages, tools, streaming deltas, usage, errors?
- How are provider-specific tool schemas normalized without losing fidelity?
- How do cache controls (Anthropic `cache_control`, OpenAI cached tokens) fit the shared message model?
- Where does model metadata live: provider plugin, settings, or core?
- How is provider selection exposed: global setting, per-session, or composer switcher?
- How are secrets and base URLs configured per provider?
- What conformance tests must every provider pass?

## Candidate providers

1. Anthropic direct (streaming + tools + cache).
2. OpenAI direct.
3. Local/Ollama (no key, different model lifecycle).
4. OpenAI-compatible base URL as a generic option.

## Constraints

- Do not hardcode providers in core.
- Preserve OpenRouter behavior and existing settings keys.
- Provider errors must surface as usable assistant errors, not silent failures.
- Keep secrets in the per-plugin secrets store.

## Tentative done

- A documented provider contract and conformance test.
- One additional provider implemented end-to-end.
- Composer/model-selection UX that does not hardcode a provider.
- Docs for adding another provider.

## Progress

- 2026-12-10: provider-agnostic core model picker (`frontend/src/modelpicker.js`) landed. Providers
  expose `models.list`, declare a `model` setting, and are selected via `role.llm.provider`;
  favorites live in `models.favorites`. OpenRouter is still the only provider.

## References

- `plugins/core.provider.openrouter/`
- `plugins/core.agent/`
- `docs/ARCHITECTURE.md` (roles, plugin contract)
