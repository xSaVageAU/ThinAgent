# Plugins

Status: **working prototype** (host, UI loader, hot reload, declarative settings, 4 sample plugins).
The design rationale lives in ARCHITECTURE.md and CUSTOMIZATION.md.

## Discovery
Each plugin is a directory containing `plugin.json`. Searched in order (first id wins):
`$HEARTH_PLUGIN_DIRS`, `./plugins`, `<exe dir>/plugins`, `<exe dir>/../plugins`, `<user config>/Hearth/plugins`.
Sample plugins live in the repo under `plugins/`.

## Manifest (`plugin.json`)
```json
{
  "id": "hearth.example", "name": "Example", "version": "0.1.0", "apiVersion": "0",
  "backend": { "command": "bin/example" },        // optional: process speaking JSON-RPC on stdio
  "ui": { "entry": "ui/index.js" },               // optional: ES module exporting activate(api)
  "contributes": {
    "themes":   [{ "id": "x", "label": "X", "dark": true, "vars": { "bg": "#000" } }],
    "commands": [{ "name": "roll", "description": "Roll dice" }],
    "settings": [{ "key": "k", "type": "bool|string|number|enum", "label": "...", "default": false }]
  }
}
```
Every plugin part is optional: a theme pack is only a manifest.

## Backend protocol
Newline-delimited JSON-RPC 2.0 over the plugin's stdin/stdout (stderr is logged by the host).
- host -> plugin: `initialize`, `shutdown`, `command.run {command,args,sessionId} -> {text}`
- plugin -> host: `sessions.list`, `settings.get {key}`, `log {message}`
Go plugins use `pkg/sdk` (`sdk.Serve(handler)`); any language works by implementing the above (Rust sample: TODO).

## UI API (`activate(api)`; return a cleanup function)
`api.topbar.add(el, {side, order})`, `api.settings.{all,get,set,onChange}`, `api.messages.decorate(fn)`,
`api.requestRender()`, `api.call(method, params)` (to own backend). Anything registered is removed automatically on reload.

## Hot reload
The host polls `plugin.json`, `ui/**` and the backend binary every ~0.7s. A change restarts that plugin only, bumps its
`rev`, and the frontend re-imports the UI module (`?v=rev`). Enable/disable and manual reload are in Settings > Plugins.

## Sample plugins
| Plugin | Kind | Tests |
|---|---|---|
| `hearth.themes-extra` | manifest only | declarative themes |
| `hearth.clock` | UI only | top bar slot, declarative settings, live setting changes |
| `hearth.msg-actions` | UI only | per-message decoration hook (Copy button) |
| `hearth.slash` | Go backend | process lifecycle, JSON-RPC both ways, slash commands (`/roll /reverse /uuid /stats`) |

Build backends with `go run ./scripts/build-plugins`; rebuilding while the app runs reloads the plugin live.

## Not done yet
Capability enforcement/sandboxing, plugin install/uninstall UI, event bus (`message.added`, ...), sidebar panels and
custom settings pages (slots), non-Go sample (Rust), plugin API versioning policy.
