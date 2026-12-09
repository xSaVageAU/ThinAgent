# Tasks

**Entry point:** open work lives in two folders, split by lifecycle:

- [`proposed/`](proposed/) — ideas not yet being worked on.
- [`active/`](active/) — tasks currently being implemented.

A task starts as an idea, becomes active when work starts, and moves to `docs/archive/tasks/` when
done. The folder decides the lifecycle; each task's `Status` line mirrors it (`Proposed`, `Active`,
`Blocked`).

## Active

No active tasks. Move a file here from `proposed/` when work starts and set `**Status:** Active`.

## Proposed

| Task | Readiness | Why it needs thinking |
|---|---|---|
| [Profiles concept](proposed/2026-12-10-profiles-concept.md) | needs thinking | Define what a “profile” actually is before rebuilding it |
| [Session info placement](proposed/2026-12-10-session-info-placement.md) | needs thinking | Decide what stats/Inspector UI belongs in core vs a plugin |
| [A2A improvements](proposed/2026-12-10-a2a-improvements.md) | proposed | Threat model, auth/defaults, task lifecycle, external-agent UX |
| [Self-extension](proposed/2026-12-10-self-extension.md) | proposed | Safe authoring/validation workflow and docs source of truth |
| [Context compaction](proposed/2026-12-10-context-compaction.md) | proposed | Preservation of static prefix/cache, summary fidelity, user control |
| [Chat QoL](proposed/2026-12-10-chat-qol.md) | proposed | Retry/regenerate, inline rename, scroll-to-bottom, search; prioritize |
| [Decision models](proposed/2026-12-10-decision-models.md) | needs thinking | What to decide, accuracy/latency tradeoffs, evaluation, fallback |
| [Additional providers](proposed/2026-12-10-providers.md) | proposed | Normalize streaming/tools/caching across provider APIs |
| [Agent loop swapping](proposed/2026-12-10-agent-loop-swapping.md) | proposed | `agent.runner` contract, selection UX, compatibility tests |
| [UI reskinning](proposed/2026-12-10-ui-reskinning.md) | needs thinking | Token/slot boundaries, layout slots, theme picker verification |
| [Storage upgrade](proposed/2026-12-10-storage-upgrade.md) | conditional | Need evidence that JSON-per-session is the bottleneck |
| [Maintainability splits](proposed/2026-12-10-maintainability-splits.md) | refactor | Split `main.js`/`host.go` without behavior changes |
| [Local token counting](proposed/2026-12-10-token-counting.md) | needs thinking | Tokenizer choice (e.g. Rust `tiktoken-rs`), per-provider accuracy, where estimates surface |

## Not tracked yet

These are explicitly outside the current private daily-driver scope:

- Mobile/web targets.
- Hosted services, accounts, sync, or a public marketplace.
- OS/WASM sandboxing and capability enforcement.
- Non-Go plugin SDKs.
- Plugin install/uninstall UI.

## Working agreement

- A task is a thinking aid, not a spec. Rewrite it freely when work starts.
- Settle architecture choices in `docs/DECISIONS.md`.
- A proposed task may be `needs thinking`, `conditional`, or `refactor` (see Readiness above).
  Readiness is not status: everything under `proposed/` is by definition proposed work.
- Starting work: move the file to `active/`, set `**Status:** Active`, and list it in the Active
  section above.
- A blocked task stays in `active/` with `**Status:** Blocked`; note what it waits on.
- Done: move the file to `docs/archive/tasks/`, update `docs/archive/README.md`, and remove it from
  the Active or Proposed table.
