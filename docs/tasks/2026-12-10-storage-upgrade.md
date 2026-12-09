# Storage upgrade: index or SQLite

**Status:** Proposed, conditional
**Created:** 2026-12-10
**Area:** Session persistence
**Origin:** `docs/ROADMAP.md` Later
**Depends on:** evidence of a bottleneck

## Why this exists

Sessions are one JSON file each under `sessions/`, with summaries built by reading every file.
That is simple and portable, but could become slow with large histories or many sessions.

## Questions to resolve

- What is the actual threshold: session count, message count, or file size?
- Is listing, loading, search, or write latency the first bottleneck?
- Is a lightweight index enough, or is SQLite justified?
- If SQLite: single DB vs per-session, schema, migration, backups, concurrent writes?
- How is plugin data (`plugin-data/`) kept separate?
- Do we keep JSON as an export/import format?
- How is atomicity preserved on Windows?
- What happens to existing data on upgrade/downgrade?

## Candidate approaches

1. **Measure first** — benchmark list/get/write with synthetic large sessions.
2. **Index file** — maintain a summary index alongside JSON files.
3. **SQLite** — one database, migrate existing JSON on first run.
4. **Hybrid** — SQLite for sessions/messages, JSON export.

## Constraints

- No data loss on migration.
- Keep `HEARTH_DATA_DIR` portable behavior.
- Do not block the UI on migration.
- No schema change without a migration test.

## Tentative done

- A benchmark and a stated trigger threshold.
- A decision: keep JSON, add index, or move to SQLite.
- Migration/rollback tests if storage changes.

## References

- `internal/chat/store.go`
- `internal/paths`
- `docs/ARCHITECTURE.md` (storage layout)
