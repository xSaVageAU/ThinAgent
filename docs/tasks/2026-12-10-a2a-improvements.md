# A2A: make the local bridge more useful

**Status:** Proposed
**Created:** 2026-12-10
**Area:** `core.a2a.server`, `cmd/a2a-mcp`
**Origin:** `docs/ROADMAP.md` Next
**Depends on:** none

## Why this exists

`core.a2a.server` exposes a local HTTP/JSON-RPC/SSE endpoint so external agents can delegate tasks
and monitor runs. `cmd/a2a-mcp` bridges MCP clients to it. Both are retained and expected to evolve.

## Questions to resolve

- What is the threat model for a localhost server that can create projects and start runs?
- Should A2A be enabled by default, opt-in, or default-on with a generated bearer token?
- Which A2A tasks/methods are must-have vs speculative?
- How should task lifecycle work: idempotency keys, cancellation, status, resumability, history?
- Should `projectPath` auto-create projects by default?
- What does the MCP tool surface need (send task, get task, cancel, list projects, stream events)?
- How are multiple external clients and concurrent runs handled?
- What belongs in the UI (status, port, token, recent tasks) vs logs?
- How is the bridge packaged/distributed and documented for Claude Code/Antigravity?

## Candidate next slices

1. Threat model + opt-in/token defaults.
2. Task lifecycle contract and tests.
3. MCP bridge UX and distribution note.
4. A2A docs section and settings descriptions.

## Constraints

- Bind localhost only; no implicit LAN exposure.
- Do not break the existing MCP bridge without a migration path.
- Keep A2A protocol details in `docs/ARCHITECTURE.md`, not a separate plugin doc.
- Runs must still honor cancellation and session persistence.

## Tentative done

- Auth/enablement decision and implementation.
- Tests for task lifecycle and cancellation.
- A documented external-client workflow.
- UI settings that match the security model.

## References

- `plugins/core.a2a.server/`
- `cmd/a2a-mcp/`
- `docs/ARCHITECTURE.md` (`A2A`)
