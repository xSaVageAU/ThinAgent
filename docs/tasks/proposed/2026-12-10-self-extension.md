# Self-extension: a reliable authoring loop

**Status:** Proposed
**Created:** 2026-12-10
**Area:** `plugins/core.self-extend`, `internal/plugins`
**Depends on:** [plugin interface model](2026-12-10-plugin-interface-model.md) for the guide rewrite; the feedback-loop items do not

## Why this exists

The agent extending its own app is a stated principle (`docs/VISION.md`). `core.self-extend` gives
the agent a plugin guide, plugin status, and file access scoped to the user plugins directory. It
works for simple cases, but the agent cannot see why a plugin failed and the guide can drift from
the real API.

## Problems, in order of pain

1. **No feedback.** The agent can read state and the last error string from `plugins.status`, but
   not the backend's stderr or UI activation errors (those go to the app log and the webview
   console). It writes a plugin and cannot tell why it does not work.
2. **Failure is sticky.** A backend that exits is marked `failed` and stays that way until a
   watched file changes or someone reloads it.
3. **The guide is hand-written text** embedded in `plugins/core.self-extend/main.go`. It
   duplicates `docs/ARCHITECTURE.md` and nothing keeps the two in step.
4. **Half-written plugins load.** Hot reload fires on every file write, so a multi-file plugin is
   started several times while incomplete.
5. **No compiled backends.** The agent can author UI modules and Node/Python backends only. Go
   backends need the repo's build script.

## Scope

- Per-plugin log capture in the host (recent stderr, initialise errors, UI activation errors
  reported back from the frontend), exposed through `plugins.status` or a new method.
- A validate step the agent can call before enabling: manifest parses, entry paths exist, the
  backend starts and answers `initialize`.
- Create new agent-authored plugins disabled, or debounce reload, so partial writes do not run.
- Generate the guide from the same contract source as the docs once the interface model's
  contracts exist. Until then, keep the embedded text short and point at what the host reports.

## Open questions

- Should enabling an agent-authored plugin require the user to click, or is that friction for a
  private single-user app? Plugins run as trusted code either way.
- Rollback: is deleting the directory enough, or keep a previous copy on overwrite?
- Go backends: is it worth letting the agent run `go build` when a Go toolchain is on PATH?

## Done when

- The agent can write a plugin, see exactly why it failed, fix it, and confirm it runs, without
  the user reading logs.
- One example of each kind (UI-only, UI + scripted backend) authored end to end by the agent.

## References

- `plugins/core.self-extend/main.go`
- `internal/plugins/host.go` (`spawn`, `onExit`, `plugins.status`)
- `frontend/src/plugins.js` (`load`)
