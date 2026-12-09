# Profiles: define what a “profile” is

**Status:** Needs thinking
**Created:** 2026-12-10
**Area:** Settings / configuration
**Origin:** `docs/archive/tasks/2026-12-10-reduce-bloat.md` decision #18
**Depends on:** none

## Why this exists

`core.profiles` was deleted because it was a 577-line snapshot wrapper around
`settings.export`/`settings.apply`, and “profile” was never defined. The concept may return, but
only after deciding what it is meant to solve.

## Questions to resolve

- Is a profile a **settings snapshot** (plugin enablement + settings + appearance), a **persona**
  (system prompt/model/temperature), a **workspace preset** (project + tool policy), or a **layered**
  combination?
- Is it global, per-project, or per-session?
- Do secrets ever belong in a profile? (Current answer should be no.)
- What happens on activation to running agents, open chats, and plugin processes?
- How are missing/removed plugins and stale settings handled?
- Is import/export needed, or is a profile only local?
- Where does the UI live: Settings, Plugin Hub, or a dedicated page?

## Candidate shapes

1. **Snapshot** — named copy of selected settings; apply replaces current settings.
2. **Persona** — prompt/model/temperature only; leaves plugins and appearance alone.
3. **Workspace preset** — project path + tool policy + prompt.
4. **Layered profile** — base settings plus persona/workspace overlays.

## Constraints

- Secrets stay in the secrets store, never in exported profiles.
- Activation must respect plugin enable/disable and hot-reload semantics.
- Profiles should be data, not executable code.
- Keep the `settings.addPage` API available for the eventual UI.

## Tentative done

- A written definition and non-goals for “profile”.
- A data model and activation semantics.
- A decision on UI placement and secret handling.
- A migration story for existing settings if snapshots return.

## References

- `docs/archive/tasks/2026-12-10-reduce-bloat.md`
- `internal/settings`
- `frontend/src/settings.js`
- `internal/plugins/host.go` (`settings.export`, `settings.apply`)
