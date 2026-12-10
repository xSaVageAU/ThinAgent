# Context compaction

**Status:** Done (2026-12-11)
**Created:** 2026-12-10
**Area:** `pkg/agentkit`, `plugins/core.agent`, `plugins/core.agent-chat`
**Depends on:** [plugin interface model](../../tasks/active/2026-12-10-plugin-interface-model.md) slice 1 (written contracts)

## Outcome

- Compaction lives in `pkg/agentkit`, so both bundled runners have it. `/compact [focus]` and
  automatic compaction (`autoCompactPercent` of the model's context window, default 80%, 0 = off;
  the window comes from `models.current`'s new `contextLength`, else the `contextWindow` setting).
- The checkpoint is a normal text part with `CheckpointData` (contracts): visible, ordered, stored,
  and it survives restart. History rebuilds start at the last checkpoint; every original message
  stays on disk and on screen.
- The summary comes from one tool-less `llm.complete` over a plain-text transcript (tool outputs
  shortened), with the session's model or `summaryModel`. The last `keepTurns` exchanges (default
  2) stay word for word.
- The checkpoint flag is written only after the summary is complete: a failed or cancelled
  compaction leaves history, the frozen prompt, and the tail notes unchanged.
- Compaction clears `systemPromptSnapshot` and the tail notes, so the first-turn hooks rebuild the
  system prompt from current state. Context that changed during the session moves up into it, and
  the summary follows it at the end of the system prompt: base prompt, current context, summary,
  kept exchanges, new message.
- Found and fixed while doing this: hook tail notes (`<context-update>`) were sent once and never
  stored, so they vanished from context after one turn and broke the cache the turn after. They
  are now stored in session meta (`tailNotes`) and replayed byte for byte.
- Replies record `contextTokens` (the last LLM call's prompt size), since `usage` sums every call.
- Real run (DeepSeek v4.1 Flash, 7 turns): cached tokens grew turn to turn (1152, 1408), `/compact`
  summarised 4 messages and kept 2 exchanges, the next turn recalled facts only the summary held
  with no cache hit, and the turn after was 98% cached again (1920 of 1960).
- Follow-up after the real run: the cache misses came from OpenRouter routing consecutive requests
  to different upstream providers (four in seven requests), not from compaction. The OpenRouter
  plugin now sends the chat id as `session_id` (sticky routing), filters out providers without
  cached-input pricing or below an uptime floor, and records the upstream that answered.
  Compaction now shows as a system notice ("Conversation compacted", summary behind a toggle).
- Not done, no need yet: compacting in the middle of a run that overflows during its tool steps;
  `/compact` is not listed in the slash-command menu (only commands core routes to a plugin are).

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
