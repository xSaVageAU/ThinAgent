# A2A: task lifecycle and safer defaults

**Status:** Proposed
**Created:** 2026-12-10
**Area:** `plugins/core.a2a.server`, `cmd/a2a-mcp`
**Depends on:** none; per-run binding from the [plugin interface model](2026-12-10-plugin-interface-model.md) would let a client choose a runner

## Why this exists

`core.a2a.server` lets external agents (Claude Code, Antigravity, anything that speaks MCP through
`cmd/a2a-mcp`) delegate work to ThinAgent and watch it run. It works, but it was built quickly and
its defaults and lifecycle have not been thought through.

## What exists already

- HTTP/JSON-RPC/SSE on `127.0.0.1` (default port 19420), optional bearer token stored as a secret.
- Can create a project from a path (`autoCreateProject`), start runs, stream run events.
- An A2A mode showing server status and delegated sessions. Delegated sessions are hidden from the
  default sidebar by a hardcoded check on `meta["a2a.source"]` in core `main.js`.

## Scope

1. **Defaults.** The server is on by default with no token, and any local process can start runs
   that execute shell commands. Decide between off by default, or on with a generated token that
   the MCP bridge reads automatically.
2. **Task lifecycle.** Cancellation, status after the client disconnects, re-attaching to a
   running task, and what a client sees when a run fails. Cover these with tests.
3. **Bridge setup.** A documented, copy-paste way to register `a2a-mcp` with an MCP client, and a
   decision on whether `a2a-mcp.exe` ships next to the app.

## Open questions

- Should `autoCreateProject` accept any path, or only paths under configured roots?
- Concurrent clients and concurrent runs on the same session: reject, queue, or allow?
- Which MCP tools does the bridge really need? Start from what has actually been used.

## Done when

- Enablement and auth defaults are decided, implemented, and described in the plugin's settings.
- Lifecycle tests cover cancel, disconnect, and failure.
- A new MCP client can be connected by following the docs.

## References

- `plugins/core.a2a.server/` (`main.go`, `server.go`, `server_test.go`, `ui/index.js`)
- `cmd/a2a-mcp/`
- `docs/ARCHITECTURE.md` (A2A)
