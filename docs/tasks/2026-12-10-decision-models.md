# Decision models (`decision.provider`)

**Status:** Needs thinking
**Created:** 2026-12-10
**Area:** Agent policy / roles
**Origin:** `docs/ROADMAP.md` Later
**Depends on:** agent loop contract, tool hook pipeline

## Why this exists

A fast, cheap discriminative layer could make several agent decisions without a full LLM turn:
tool-call guardrails, model routing, memory relevance, tool pruning, and optional visual checks.
The idea is promising but not yet specified or evaluated.

## Questions to resolve

- Which decisions are worth a separate model? Rank by value/risk.
- What is the latency budget for each decision (~90ms? more)?
- How is confidence represented, and what is the fallback when uncertain?
- Where do guardrails run: `tool.beforeCall`, pre-turn, or both?
- Is model routing per turn, per session, or per task type?
- How is memory relevance scored without an embedding service?
- How are decisions evaluated/regressed (fixtures, labelled examples, online metrics)?
- What data leaves the machine, and does that fit private-first?
- Does this become a role (`decision.provider`) or a set of hooks with a built-in default?

## Candidate first slice

Start with **tool-call guardrails** on `tool.beforeCall`:

- classify destructive/irreversible commands,
- block or require approval,
- deterministic fallback rules when the model is unavailable,
- log decisions for evaluation.

Then model routing, then memory scoring/tool pruning.

## Constraints

- No blocking approval popups for ordinary safe commands.
- Deterministic fallback for every decision.
- Private data stays local unless explicitly configured.
- Decisions must be explainable enough to debug.

## Tentative done

- A role/hook contract.
- One vertical slice with tests and an evaluation set.
- A documented fallback policy.
- A decision on whether to continue to the other use cases.

## References

- `docs/ARCHITECTURE.md` (roles, hooks)
- `plugins/core.agent/` (`tool.beforeCall`)
- `plugins/core.memory/`
