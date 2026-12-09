# Follow-up tasks

**Status:** proposed backlog
**Created:** 2026-12-10

These are starting points, not approved work. Refine a task before executing it, record settled
decisions in `docs/DECISIONS.md`, and move the file to `docs/archive/tasks/` when done.

| Task | Status | Why it needs thinking |
|---|---|---|
| [Profiles concept](2026-12-10-profiles-concept.md) | needs thinking | Define what a “profile” actually is before rebuilding it |
| [Session info placement](2026-12-10-session-info-placement.md) | needs thinking | Decide what stats/Inspector UI belongs in core vs a plugin |
| [A2A improvements](2026-12-10-a2a-improvements.md) | proposed | Threat model, auth/defaults, task lifecycle, external-agent UX |
| [Self-extension](2026-12-10-self-extension.md) | proposed | Safe authoring/validation workflow and docs source of truth |
| [Context compaction](2026-12-10-context-compaction.md) | proposed | Preservation of static prefix/cache, summary fidelity, user control |
| [Chat QoL](2026-12-10-chat-qol.md) | proposed | Retry/regenerate, inline rename, scroll-to-bottom, search; prioritize |
| [Decision models](2026-12-10-decision-models.md) | needs thinking | What to decide, accuracy/latency tradeoffs, evaluation, fallback |
| [Additional providers](2026-12-10-providers.md) | proposed | Normalize streaming/tools/caching across provider APIs |
| [Agent loop swapping](2026-12-10-agent-loop-swapping.md) | proposed | `agent.runner` contract, selection UX, compatibility tests |
| [UI reskinning](2026-12-10-ui-reskinning.md) | needs thinking | Token/slot boundaries, layout slots, theme picker verification |
| [Storage upgrade](2026-12-10-storage-upgrade.md) | proposed, conditional | Need evidence that JSON-per-session is the bottleneck |
| [Maintainability splits](2026-12-10-maintainability-splits.md) | proposed, refactor | Split `main.js`/`host.go` without behavior changes |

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
- Keep the task’s status line current: `needs thinking`, `proposed`, `active`, `blocked`, `done`.
- Move completed tasks to `docs/archive/tasks/` and update this index.
