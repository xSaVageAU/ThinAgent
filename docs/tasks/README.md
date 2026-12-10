# Tasks

Open work lives in two folders:

- [`proposed/`](proposed/) — not started.
- [`active/`](active/) — being implemented.

Finished tasks move to [`docs/archive/tasks/`](../archive/).

## Active

| Task | Status |
|---|---|
| [Plugin interface model](active/2026-12-10-plugin-interface-model.md) | Slices 1–5 done; slice 6 waits for a need (task 1 below) |

## Proposed

In recommended order. The first task sets the direction for the rest.

| # | Task | What it delivers | Depends on |
|---|---|---|---|
| 1 | [Plugin interface model](active/2026-12-10-plugin-interface-model.md) | Interfaces with an owner, declaration, and version; plugins building on plugins; per-run binding; UI access to other plugins | — |
| 2 | [Context compaction](proposed/2026-12-10-context-compaction.md) | `/compact` and automatic compaction in `core.agent` | 1 (contracts only) |
| 3 | [A second LLM provider](proposed/2026-12-10-providers.md) | OpenAI-compatible provider, then Anthropic direct | 1 (contracts only) |
| 4 | [Self-extension](proposed/2026-12-10-self-extension.md) | Agent can see why its plugin failed, validate, and iterate | partly 1 |
| 5 | [Chat quality-of-life](proposed/2026-12-10-chat-qol.md) | Retry, inline rename, scroll-to-bottom, sidebar search | — |
| 6 | [A2A](proposed/2026-12-10-a2a-improvements.md) | Safer defaults, task lifecycle tests, bridge setup docs | — |
| 7 | [Local token counting](proposed/2026-12-10-token-counting.md) | Token estimates from a plugin-provided interface | 1 for cross-plugin use |

Tasks 5 and 6 are independent and can be done at any time.

## Rules for this list

- **A task needs a real need behind it**: something missing in daily use, or something the
  direction in [`docs/VISION.md`](../VISION.md) requires. Ideas without one are not kept here.
  If a dropped idea becomes a real need, write a new task then.
- A task is a thinking aid, not a spec. Rewrite it freely when work starts.
- Architecture decisions go in [`docs/DECISIONS.md`](../DECISIONS.md).
- Starting work: move the file to `active/`, set `**Status:** Active`, list it under Active above.
- Blocked: stays in `active/` with `**Status:** Blocked` and what it waits on.
- Done: move the file to `docs/archive/tasks/`, add it to `docs/archive/README.md`, remove it here.

## Dropped on 2026-12-10

Removed during a review of the task list because nothing concrete was driving them. The files are
in git history.

| Task | Why it was dropped |
|---|---|
| Agent loop swapping | Merged into the plugin interface model, which is the same problem stated more generally |
| Session info placement | Answered by the core test in `VISION.md`: it stays a plugin. The real issue, the undocumented `message.meta` contract, is in the plugin interface model |
| Maintainability splits | `host.go` is split as part of the plugin interface model; `main.js` is split as part of chat QoL |
| Profiles concept | No defined problem. The leftover `settings.export` / `settings.apply` host methods are handled in the plugin interface model |
| Decision models | Speculative: no decision that currently needs a separate model |
| UI reskinning | Modes already let a plugin own the whole workspace; no concrete reskin is waiting on more |
| Storage upgrade | No evidence that JSON-per-session is slow |
