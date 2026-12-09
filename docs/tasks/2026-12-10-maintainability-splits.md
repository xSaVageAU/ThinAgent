# Split the two largest core files

**Status:** Proposed, refactor
**Created:** 2026-12-10
**Area:** Frontend / plugin host
**Origin:** `docs/archive/tasks/2026-12-10-reduce-bloat.md` Phase 4 (deferred)
**Depends on:** none

## Why this exists

`frontend/src/main.js` and `internal/plugins/host.go` are each over 1,000 lines. The split was
reviewed during cleanup and deliberately deferred because it is maintainability work, not bloat
removal.

## Questions to resolve

- What are the natural boundaries in `main.js`: chat rendering, streaming events, sessions/sidebar,
  actions, window controls, composer?
- What are the boundaries in `host.go`: lifecycle, scanning, spawning, host RPC, roles/hooks,
  registry, plugin state?
- Which functions are shared enough to need a small internal package or module?
- How do we avoid import cycles and circular state?
- What tests cover the current behavior before and after?

## Candidate splits

### Frontend

- `chat-render.js` — parts, messages, work groups.
- `chat-events.js` — run/stream event handling.
- `sessions.js` — sidebar, projects, rename/delete.
- `window-controls.js` — frameless controls.
- Keep `main.js` as wiring.

### Go

- `host.go` — orchestration.
- `lifecycle.go` — scan/spawn/stop/reload.
- `rpc.go` — host-call handling.
- `registry.go` — roles/hooks/services.
- `state.go` — plugin enable/state/storage.

## Constraints

- No behavior changes.
- Keep public Wails methods and plugin APIs unchanged.
- Run the same tests and a UI smoke check before/after.

## Tentative done

- Files split along documented boundaries.
- No public API changes.
- Tests/build/launch unchanged.

## References

- `frontend/src/main.js`
- `internal/plugins/host.go`
- `docs/archive/tasks/2026-12-10-reduce-bloat.md`
