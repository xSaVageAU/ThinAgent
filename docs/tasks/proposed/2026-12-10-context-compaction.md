# Context compaction

**Status:** Proposed
**Created:** 2026-12-10
**Area:** Agent / context management
**Origin:** `docs/ROADMAP.md` Next
**Depends on:** agent loop contract

## Why this exists

Long sessions eventually exceed model context. The roadmap calls for `/compact` plus keeping a
static system prefix while rebuilding dynamic state, without destroying useful history.

## Questions to resolve

- What triggers compaction: manual `/compact`, automatic token threshold, or both?
- What is preserved: system prompt, memory, project instructions, recent turns, tool results?
- Is compaction a summary, a structured state rebuild, or a hybrid?
- How does compaction interact with prompt caching and the frozen Turn-1 prefix?
- Are tool calls/tool outputs summarized, dropped, or retained selectively?
- Can the user inspect/undo a compaction? Is the original history retained?
- Which model performs compaction, and what happens if it fails?
- How does this interact with `core.memory` tail deltas and session metadata?

## Candidate approaches

1. **Manual first** — `/compact` creates a summary part and starts a fresh context window.
2. **Threshold auto** — compact when prompt tokens cross a configurable ratio of the model limit.
3. **Static/dynamic split** — keep a stable header and rebuild only dynamic state.
4. **Structured checkpoint** — summarized state + selected recent messages/tool results.

## Constraints

- Never lose the persisted original session history silently.
- Cancellation and errors must leave a usable session.
- Preserve cache-friendly prefixes where possible.
- Keep compaction policy out of core UI; it can be a role/sub-slot hook.

## Tentative done

- A compaction contract and trigger policy.
- A visible `/compact` path and session state.
- Tests for over-budget, cancelled, and failed compaction.
- Documented cache/prefix behavior.

## References

- `plugins/core.agent/`
- `plugins/core.memory/`
- `docs/ARCHITECTURE.md` (sub-slots, hooks)
