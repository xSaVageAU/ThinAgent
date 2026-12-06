# Renaming the placeholder

Placeholder tokens (all case variants are handled):

| Token | Meaning |
|---|---|
| `Hearth` / `hearth` / `HEARTH` | Product name (display / identifiers, binaries / constants) |
| `hearth-project` | GitHub org (Go module: `github.com/hearth-project/hearth`) |
| `com.hearthproject.hearth` | Bundle identifier (in `build/config.yml`) - set manually |
| `Hearth Project` | Company name in build metadata - set manually |

```sh
go run ./scripts/rename -name Ember -org ember-ai -dry   # preview
go run ./scripts/rename -name Ember -org ember-ai        # apply
```

Afterwards: `wails3 task common:update:build-assets` (regenerates platform assets from `build/config.yml`),
then `go build ./...`. Generated `frontend/bindings` are skipped; regenerate them with `wails3 generate bindings`.

Rule for contributors: **never hardcode a different spelling of the name** (e.g. "Hearth-App", "hearthy") so the
script stays reliable. Prefer a single constant in Go (`internal/appinfo`) over repeating the name.

