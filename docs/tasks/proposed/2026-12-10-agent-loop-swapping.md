# Swappable agent loops

**Status:** Proposed
**Created:** 2026-12-10
**Area:** `agent.runner` role
**Origin:** `docs/ROADMAP.md` Later
**Depends on:** provider contract, tool contract

## Why this exists

`core.agent` is the only `agent.runner`. The role exists, but the contract was shaped by one
implementation. A second loop should be able to replace it without private core hooks.

## Questions to resolve

- What is the `agent.run` contract: inputs (session, project, settings), streaming events, errors,
  cancellation, final metadata?
- How are tools discovered and called consistently (`tools.provider`)?
- How is context assembled: system prompt, memory, AGENTS.md, history, compaction?
- Are tool-call/approval policies part of the loop or sub-slots?
- How does role selection work: global, per-session, per-project?
- What compatibility tests must a replacement loop pass?
- How does the UI indicate the active runner and its failures?

## Candidate approaches

1. Document the current `core.agent` contract and build a second minimal runner as a test.
2. Extract shared context/tool utilities into `pkg` so loops do not copy them.
3. Add a role-selection UX in Settings/Plugin Hub.
4. Add a conformance test harness driven by mock provider/tool plugins.

## Constraints

- No private backdoors for bundled loops.
- Preserve streaming part types and cancellation.
- Do not break A2A external runs or session persistence.
- Keep core renderers provider/loop agnostic.

## Tentative done

- Written `agent.runner` contract.
- A second runner that passes the same test fixture.
- Selection/fallback semantics when the active runner is disabled.
- Documented sub-slot boundaries.

## References

- `plugins/core.agent/`
- `pkg/sdk`
- `internal/plugins/host.go` (`CallRoleStream`, `service.stream`)
- `docs/ARCHITECTURE.md` (roles, hooks)
