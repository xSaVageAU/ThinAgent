# Customization (draft)

## Recommendation: declarative settings first, custom pages as an escape hatch

1. **Declarative settings schema (default path).** A plugin's manifest lists its settings as typed fields
   (`bool`, `string`, `number` + range, `enum`, `color`, `keybinding`, `secret`), with defaults, descriptions and
   optional grouping. Core renders them in the one Settings dialog under the plugin's section, persists them under
   `plugin.<id>.<key>`, and emits a `settings.changed` event so the plugin applies changes live (no restart).
2. **Custom settings page (escape hatch).** For things a form can't express (visual editors, workflow builders), a
   plugin contributes a `settings.page` UI slot. Core shows a section entry that opens the plugin's own web component.
   The component still reads/writes through the same settings API.
3. **Theme tokens as a contribution point.** Themes are just maps of CSS variables (`--bg`, `--accent-rgb`, ...).
   Core ships a few; plugins can contribute more, and the appearance settings pick between them.

### Why this over "each plugin owns its page"
- Consistent look, search, reset-to-default and import/export come for free.
- Works for out-of-process plugins with no UI code at all (a Rust plugin only needs a manifest).
- Settings are data, so the agent (and other plugins) can read and change them: needed for the self-customising agent.
- Persistence, validation and live-change events live in core once, not in every plugin.
- Custom pages remain possible, so nothing is blocked.

### Why not only a schema
Forms inevitably hit limits; forcing everything into one would push authors to hacks. The slot gives them a clean way out.

## Today (implemented)
- `internal/settings`: namespaced key-value store (JSON in the user config dir), exposed to the frontend as a Wails service.
- `frontend/src/settings.js`: built-in Appearance dialog (theme, accent, list density, sidebar width, text size) using the
  `appearance.*` keys and CSS variables defined in `frontend/public/style.css`.
- Next step when plugins start: add schema registration + per-plugin sections, `settings.changed` events.
