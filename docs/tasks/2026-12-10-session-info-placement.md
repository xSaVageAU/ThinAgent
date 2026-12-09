# Session info: decide what stays in core vs plugin

**Status:** Needs thinking
**Created:** 2026-12-10
**Area:** Frontend / plugin boundary
**Origin:** `docs/archive/tasks/2026-12-10-reduce-bloat.md` decision #17
**Depends on:** none

## Why this exists

Markdown rendering and tool cards moved into core. `core.session-info` was kept for usage badges,
the composer context/cost pill, and the Environment/Context/Tools/Files Inspector sections. That
split was explicitly temporary.

## Questions to resolve

- Are usage badges and the composer pill **core chat UI** or optional stats?
- Should Inspector sections remain plugin-contributed, or become core sections?
- Is one plugin still right, or should stats and Inspector be separate plugins?
- Who owns the `showUsage` setting after any move?
- What happens if the stats plugin is disabled or fails to load?

## Candidate shapes

1. **Keep as-is** — plugin owns stats/Inspector; tool cards stay core.
2. **Move usage into core** — badge + composer pill are always-on; keep Inspector plugin.
3. **Move everything into core** — delete `core.session-info`.
4. **Split** — `core.session-stats` and `core.inspector`/core sections.

## Constraints

- Basic chat must render without optional plugins.
- Plugins can still override renderers and add Inspector sections.
- Avoid duplicate usage UI if a plugin also decorates messages.

## Tentative done

- A decision recorded in `docs/DECISIONS.md`.
- Code moved or retained to match.
- UI Automation check that usage, tool cards, Copy, and Inspector still render.

## References

- `plugins/core.session-info/`
- `frontend/src/main.js`
- `frontend/src/markdown.js`
- `frontend/src/toolcard.js`
- `frontend/src/inspector.js`
