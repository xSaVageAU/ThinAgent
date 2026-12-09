# Self-extension: make agent-authored plugins safe and useful

**Status:** Proposed
**Created:** 2026-12-10
**Area:** `core.self-extend`
**Origin:** `docs/ROADMAP.md` Next
**Depends on:** plugin API stability

## Why this exists

`core.self-extend` gives the agent a plugin-authoring guide, live plugin status, and scoped access
to the user plugins directory. It is retained as an active development area but the workflow is
still loose.

## Questions to resolve

- What exactly may the agent write: manifest only, UI module, Go/Node backend, or all of them?
- How are generated plugins validated before they run (manifest schema, JS syntax, backend build)?
- What is the safe scope: user plugins directory only, per-plugin data, no project files?
- Should generated plugins be disabled/opt-in until the user approves them?
- How does the agent test a plugin and observe failures?
- How does hot reload interact with partially written files?
- Should the authoring guide be generated from the real manifest/API schema instead of embedded text?
- What is the undo/rollback story for a bad plugin?
- Do we expose capability prompts or trust the private-first model for now?

## Candidate workflow

1. Agent reads schema/guide.
2. Agent scaffolds manifest + optional UI/backend in a user plugin directory.
3. Validator checks manifest, entry paths, JS syntax, and backend build.
4. Plugin loads disabled or in a review state.
5. User enables it; agent can read logs/status and iterate.
6. Rollback removes the plugin directory or restores a previous snapshot.

## Constraints

- Plugins remain trusted code; do not pretend out-of-process is a sandbox.
- Do not let the agent escape the user plugins directory.
- Keep `docs/ARCHITECTURE.md` as the source of truth for the plugin contract.
- Never store secrets in generated plugin files.

## Tentative done

- A workflow spec and validation rules.
- Schema-backed authoring reference.
- A safe test/rollback path.
- One end-to-end generated plugin example that passes validation.

## References

- `plugins/core.self-extend/`
- `docs/ARCHITECTURE.md` (`Plugin contract`)
- `pkg/sdk`
