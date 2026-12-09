# Deeper UI reskinning and layouts

**Status:** Needs thinking
**Created:** 2026-12-10
**Area:** Frontend / themes / slots
**Origin:** `docs/ROADMAP.md` Later
**Depends on:** core renderer/plugin boundaries

## Why this exists

Themes already map CSS variables, and plugins can add CSS and UI contributions. “Deeper reskinning”
needs a clear boundary: tokens, slots, or a full layout override — without every theme becoming a
fork of `main.js`.

## Questions to resolve

- What is the theme token contract (`--bg`, `--surface`, `--accent-rgb`, radii, spacing, fonts)?
- Which layout regions are slots: sidebar, composer, Inspector, message frame, settings page?
- Can a plugin replace the chat layout, or only decorate it?
- How do core renderers (Markdown, tool cards, Copy) remain themed?
- How is contrast/accessibility checked?
- Does the theme picker need import/export, previews, or live editing?
- How is the theme picker itself visually verified (residual item from the archived cleanup)?
- How are plugin CSS scopes/isolation handled to avoid collisions?

## Candidate directions

1. **Token-first** — expand CSS variables and document them; no layout changes.
2. **Slot-first** — add layout regions and keep core rendering intact.
3. **Layout plugin** — a full shell replacement for power users, with a stable API.
4. **Theme builder** — visual editor over tokens, exporting a manifest.

## Constraints

- Do not break core chat rendering or plugin UI.
- Themes should be data, not duplicated app code.
- Keep Windows desktop constraints (frameless window, WebView2).
- Verify actual theme switching, not just CSS presence.

## Tentative done

- A documented token/slot boundary.
- At least one non-trivial layout/theme example.
- Theme picker visually verified.
- Accessibility/contrast notes.

## References

- `frontend/public/style.css`
- `frontend/src/settings.js`
- `frontend/src/plugins.js`
- `docs/ARCHITECTURE.md` (customization)
