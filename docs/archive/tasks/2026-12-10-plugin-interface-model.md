# Plugin interface model

**Status:** Done (2027-01-01). Slice 6 was done differently: core's host methods are named operations that
plugins can override, not interfaces. See "Changing what the app does" in `docs/ARCHITECTURE.md` and
decisions 39–44, which also replace parts of what is described below.
**Created:** 2026-12-10
**Area:** `internal/plugins`, `pkg/sdk`, `frontend/src/plugins.js`, manifests of every bundled plugin
**Depends on:** none

## Progress

**Slices 1 and 2 are done** (2026-12-10).

- Contracts: `pkg/contracts` (Go types) and the Interfaces section of `docs/ARCHITECTURE.md`
  (reference). `core.agent`, `core.provider.openrouter`, and `main.go` use the shared types.
- Manifests declare `defines` / `provides` / `consumes`. The registry (`internal/plugins/registry.go`)
  resolves providers from them, refuses to bind on a version mismatch, rejects calls to a `many`
  service without a `pluginId`, and reports problems in the Hub and `plugins.status`. Legacy
  `contributes.roles/hooks/events` still work. Every bundled plugin is migrated.
- `core.agent-contracts` (manifest only) defines the agent-domain interfaces.
- A failing hook handler is skipped instead of aborting the pipeline.
- `host.go` is split into `host.go`, `lifecycle.go`, `hostapi.go`, `registry.go`.
- `settings.export` / `settings.apply` are removed.
- Decisions 27–30 in `docs/DECISIONS.md` answer the definer, naming, versioning, and prefix
  questions below.

**Slice 3 is done** (2026-12-10).

- `StartRun` / `chat.startRun` take `bindings` and an owner, stored in session meta and kept for
  later runs. Core honours the `agent.runner` binding; a bound session whose runner is not running
  fails instead of using another loop. Each reply records its runner in `meta.runner`.
- Runner dispatch moved from `main.go` to `internal/plugins/runner.go` (`AgentResponder`), with tests.
- Session ownership (`meta.owner`, `meta.ownerLabel`) replaces core's `a2a.source` check. The A2A
  server sets the owner when it starts a run and claims older sessions on start.
- Decision 31 in `docs/DECISIONS.md`.

**Slice 4 is done** (2026-12-10).

- Plugin UIs reach other plugins with `api.services.list/active/call/select/onChange`, resolved
  like backend calls, and can listen to another plugin's events (`api.events.on(..., {plugin})`).
  `api.services.stream` is deferred until something needs it.
- The model picker moved from core into `core.model-picker`. `llm.provider` is version 2
  (`models.current`, `models.select`): the provider owns its model; backends got `settings.set`
  for their own keys. Saved picker filters and favorites are carried over once.
- Session Stats gets the tool list from `tools.provider` itself; `Host.Tools` is gone.
- Core no longer knows any agent vocabulary. Decision 32 in `docs/DECISIONS.md`.

**Slice 5 is done, revised** (2026-12-10).

- The second runner is `core.agent-chat`, the agent for general chats: its own prompt, only the
  tool plugins in its `toolPlugins` setting (the new read-only `core.tools.web`: `web_search`
  via Tavily or Brave, `web_fetch`), no hooks. Shared loop code is `pkg/agentkit`;
  `core.agent` runs on it with no behaviour change.
- The default shell's Chats and Projects tabs each bind their sessions to a runner chosen in
  Settings > Agents, so general chats no longer get the dev tools.
- **Dropped: "a mode that drives a loop of its own choosing".** The real need was general chats
  without dev tools, and a second chat UI in a mode would duplicate the shell. Per-session
  bindings (slice 3) already let any plugin choose a loop through `chat.startRun`. A UI API for
  starting runs waits for a mode that needs one.
- Decision 33 in `docs/DECISIONS.md`.

Next: nothing required. Slice 6 (core's host methods as interfaces) can wait for a need.

## Why this exists

The goal is a thin core that is hackable and reusable through plugins, where plugins can build on
each other and not only on core. The pieces are half there:

- `service.call` with a `pluginId` already reaches any method on any running plugin.
- Roles, hooks, and events already exist as named seams.

What is missing is everything that would make those seams *interfaces*:

1. **No owner.** `llm.provider`, `tools.provider`, `agent.beforeTurn`, and `tool.beforeCall` exist
   only because `core.agent` calls them. Nothing records that. A replacement `agent.runner` silently
   stops running the hooks that `core.memory` and `core.self-extend` rely on.
2. **No declaration.** A manifest can say "I provide role X". It cannot say what X is, whether one
   or many plugins may provide it, which version it speaks, or which interfaces the plugin needs.
   `tools.provider` is documented as single-owner and implemented as a fan-in.
3. **No UI reach.** `api.call` only reaches a plugin's own backend. A mode cannot use another
   plugin's agent loop, tools, or data.
4. **No binding below global.** The runner is one setting (`role.agent.runner`) and
   `chat.startRun` takes only `{sessionId, projectId, text}`. "This mode uses that loop" cannot be
   expressed.
5. **Undocumented data contracts.** `tool_call.data` and `message.meta` (`model`, `usage`, `steps`)
   are written by `core.agent` and read by core UI and `core.session-info` with no schema.
6. **Core knows plugin vocabulary.** `modelpicker.js` hardcodes `llm.provider`, `models.list`, and
   `plugin.<id>.model`. `main.js` hardcodes the `a2a.source` session meta key.

## Target model

### Interfaces have an owner and a shape

An interface is a named contract with:

- a **kind**: `service` (request/response or streaming methods), `hook` (ordered pipeline), or
  `event` (fan-out notification);
- a **cardinality** for services: `one` (an active provider is selected) or `many` (all providers
  are used);
- a **version**;
- a **definer**: core, or the plugin whose code calls it.

A plugin manifest then says three things: which interfaces it **defines**, which it **provides**
(implements), and which it **consumes** (needs). Sketch, not final syntax:

```json
{
  "id": "core.agent",
  "defines": [
    { "interface": "llm.provider",    "kind": "service", "cardinality": "one",  "version": 1 },
    { "interface": "tools.provider",  "kind": "service", "cardinality": "many", "version": 1 },
    { "interface": "agent.beforeTurn", "kind": "hook", "version": 1 },
    { "interface": "tool.beforeCall",  "kind": "hook", "version": 1 }
  ],
  "provides": [{ "interface": "agent.runner", "version": 1 }],
  "consumes": [{ "interface": "llm.provider" }, { "interface": "tools.provider" }]
}
```

With this the host and the Plugin Hub can answer questions they cannot answer today: what does this
plugin need, who implements it, and "`core.memory` hooks into `agent.beforeTurn`, which the active
runner does not run".

A **library plugin** is not a new tier. It is a plugin whose main contribution is `defines` and
`provides`. Any plugin can offer interfaces to others.

### Core is a provider like any other

The methods in `handleHostCall` (`sessions.*`, `projects.*`, `chat.*`, `settings.*`, `secrets.*`,
`plugins.*`) become interfaces that core defines and provides. Plugins reach them the same way they
reach each other. This turns "no private backdoors" from a promise into a property of the design,
and it replaces the hand-written switch in `host.go`.

### Binding is per run, with a global default

`chat.startRun` accepts optional bindings (at least the runner) and stores them in session meta, so
a mode, an A2A client, or a project can use a specific loop without changing the global setting.

### Plugin UI can use interfaces

`api.services.call` / `api.services.stream` in the UI API, with the same resolution rules as the
backend (`service.call`). A mode can then drive another plugin's agent loop.

### Shared code is a library, shared behaviour is an interface

Helpers that every loop would copy (history reconstruction, tool-call bookkeeping, stream chunk
types) go in a Go package under `pkg/`, compiled into each backend. A runtime interface is for
behaviour that should be swappable or live in another process. Do not put helpers behind RPC.

## Interface inventory today

| Name | Kind | Called by | Provided by | Proposed definer |
|---|---|---|---|---|
| `agent.runner` (`agent.run`) | service, one | core (`main.go`) | `core.agent` | core |
| `chat.beforeSend` | hook | core (`internal/chat`) | none | core |
| `run.*`, `part.*` events | event | core | consumed by `core.a2a.server` | core |
| `command.run` | service, by name | core | none | core |
| `llm.provider` (`llm.complete`, `models.list`) | service, one | `core.agent`, core model picker | `core.provider.openrouter` | open, see below |
| `tools.provider` (`tools.list`, `tools.call`) | service, many | `core.agent`, core Hub | `core.tools.dev`, `core.memory`, `core.self-extend` | open, see below |
| `agent.beforeTurn` | hook | `core.agent` | `core.memory`, `core.self-extend` | open, see below |
| `tool.beforeCall` | hook | `core.agent` | none | open, see below |
| `tool_call.data` | data shape | written by `core.agent` | read by core `toolcard.js`, `main.js` | core (it renders it) |
| `message.meta` `model`/`usage`/`steps` | data shape | written by `core.agent` | read by `core.session-info` | same as the agent interfaces |

## Slices

Each slice needs a real consumer, in line with the derivative-driven strategy in `docs/VISION.md`.

1. **Write the contracts down.** One reference for every interface in the table: methods, params,
   results, stream chunk types, data shapes. Shared Go types in `pkg/`. No behaviour change.
2. **Manifest `defines` / `provides` / `consumes`.** The host builds its registry from them,
   reports unmet `consumes` and unrun hooks in the Hub, and keeps reading `contributes.roles` and
   `contributes.hooks` until bundled plugins are migrated. Split `host.go` along the new seams
   while doing this (lifecycle, host API, registry) instead of as a separate refactor.
3. **Per-run binding.** `chat.startRun` options plus session meta.
4. **UI service access.** `api.services.call/stream`.
5. **Prove it.** A second minimal `agent.runner` and a mode that drives a loop of its own choosing,
   both using only public interfaces. Extract shared loop code into `pkg/` when the second runner
   shows what is actually duplicated.
6. **Move core onto the same path.** Core's host methods become interfaces it provides. Remove
   `settings.export` / `settings.apply` (leftovers from the deleted profiles plugin) or scope them.

Slices 1 to 4 are the foundation. 5 is the test that the foundation is right. 6 can wait.

## Open questions

- **Answered (#28):** who defines the agent-domain interfaces? If `core.agent` defines `llm.provider` and
  `tools.provider`, a second runner depends on the first being installed. Options: core defines
  them as "standard contracts" it never calls; a small contracts-only library plugin; or each
  runner declares the ones it supports and names are shared by convention. Leaning towards a
  shared Go package for the types plus a contracts-only plugin for the declaration.
- **Where does the model picker live?** It uses `llm.provider` vocabulary, so by the core test in
  `docs/VISION.md` it belongs with whoever defines that interface, contributed into the composer
  slot. Moving it is cheap once slice 4 exists.
- **Answered (#27): flat.** Naming: flat names (`tools.provider`) or owner-qualified (`core.agent/tools.provider`)?
- **Answered (#30): keep it for now.** The `core.` id prefix. Bundled plugins are not core. Renaming them (`thinagent.*`?) changes
  settings keys and data directories, so it needs a migration. Decide whether it is worth it.
- **Answered (#27): refuse to bind, report, keep loading.** Versioning. Integer per interface is probably enough. What does the host do on mismatch:
  refuse to bind, or warn?
- **Session visibility.** Core hides sessions with `meta["a2a.source"]`. The general form is a
  session owner or a "hidden from default shell" flag set by the plugin that created the session.
- **UI-to-UI interfaces.** Should plugin frontends be able to export components to each other, or
  is backend-level sharing plus `api.ui` enough? No real consumer yet, so not in scope.

## Out of scope

- Capability enforcement and sandboxing. Declared `consumes` is the natural place to hang
  permissions later, but plugins stay trusted code for now.
- Turning the default chat shell into a mode. It is where this leads, not part of this task.

## Done when

- Every interface in the inventory has a written contract and a declared definer.
- A second runner works using only public interfaces (done: `core.agent-chat`). The mode-driven run
  was dropped in slice 5 for lack of a consumer.
- The Hub shows unmet dependencies and hooks that nothing runs.
- The interface-model items in `docs/ARCHITECTURE.md` "Known gaps" are closed (core vocabulary and
  UI access are; core's host methods as interfaces is slice 6).

## References

- `internal/plugins/registry.go` (resolution, `RunHook`, problems), `hostapi.go`, `manifest.go`
- `main.go` (`pluginAgentResponder`)
- `plugins/core.agent/main.go`
- `frontend/src/plugins.js` (`makeApi`), `modelpicker.js`
- `docs/ARCHITECTURE.md` (Interfaces, Known gaps)
