# Context compaction

**Status:** Proposed
**Created:** 2026-12-10
**Area:** `plugins/core.agent`
**Depends on:** [plugin interface model](2026-12-10-plugin-interface-model.md) slice 1 (written contracts); the rest can start without it

## Why this exists

Long sessions exceed the model's context window and there is no way to recover except starting a
new chat. Every daily-driver agent needs this.

## What exists already

- `core.agent` freezes the system prompt on turn 1 (`session.meta.systemPromptSnapshot`) and adds
  later context as a tail note on the latest user message, so the prompt prefix stays cacheable.
- Each assistant message carries `meta.usage` (prompt/completion/cached tokens), so the loop knows
  how full the context was on the previous turn without a tokenizer.
- Tool outputs over 12 KB are truncated when history is rebuilt.
- Plugins can contribute slash commands (`contributes.commands`).

## Scope

1. **Manual:** `/compact` summarises the conversation so far into a checkpoint part. Later turns
   send the system prompt, the checkpoint, and the messages after it.
2. **Automatic:** compact when the previous turn's prompt tokens cross a configurable share of the
   model's context length (the provider's `models.list` reports `contextLength`).

Compaction is the agent loop's business, so it lives in `core.agent`, not in core. The persisted
session keeps every original message; compaction only changes what is sent to the model.

## Open questions

- Checkpoint representation: a message part of a new type (e.g. `plugin:core.agent/checkpoint`)
  with its own renderer, or session meta? A part is visible and ordered, which seems right.
- What the summary must preserve: task state, decisions, file paths touched, open problems.
- Which model summarises: the active one, or a cheaper configured one?
- Whether compaction resets `systemPromptSnapshot` (it invalidates the cache anyway).
- Should summarising be an interface `core.agent` defines so another plugin can replace the
  strategy? Only if a second strategy actually appears.

## Done when

- `/compact` works, is visible in the thread, and survives restart.
- Automatic compaction triggers at the configured threshold and can be turned off.
- A failed or cancelled compaction leaves the session unchanged.
- The original history is still on disk and still rendered.

## References

- `plugins/core.agent/main.go` (`runAgent`, `buildMessages`)
- `plugins/core.memory/main.go` (`agent.beforeTurn` tail notes)
- `plugins/core.provider.openrouter/main.go` (`models.list`)
