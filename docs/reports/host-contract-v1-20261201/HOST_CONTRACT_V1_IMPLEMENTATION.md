# Stable Host Contract v1 — implementation record (HP-P1)

**State:** `HOST_CONTRACT_V1_READY_FOR_INDEPENDENT_REVIEW` — implemented and self-verified by the implementer. Not independently reviewed; no part of this record is independent acceptance.

| Item | Value |
|---|---|
| Branch | `feat/core-host-contract-v1` (pushed, tracks `origin/feat/core-host-contract-v1`) |
| Baseline | RC3 main `d0e631d4830ee82b2f1e91bc1367e8b1915928da` (= `main` = `origin/main` at start) |
| Design import | `404745b` docs(host): import the Host Platform design package verbatim |
| Contract commit | `65ad445` feat(hostapi): freeze the Stable Host Contract v1 and its client |
| Code commit (tested) | `6a826de1c11eda2f292ee59e2ae3a47f0b4358c5`, tree `cdfd4574615f8a5f3e4e0475b56960bd5e1b6a03` |
| Docs/evidence | the commit that adds this directory; it changes no Go file |

## Packages

| Package | Role | Depends on |
|---|---|---|
| `hostapi` | Contract: catalog, DTOs, codes, capabilities, events, limits, `Transport` | standard library only |
| `hostclient` | Typed `Client` over any `Transport`; event `Tracker` (received vs applied cursor, dedupe, resync) | `hostapi` + standard library |
| `host` | Facade + Embedded adapter (`host.Embedded` implements `hostapi.Transport`) | `hostapi`, `runtime` |

No existing package moved. Desktop is untouched.

## Facade → Core mapping (one runtime, one store)

| Method | Core call |
|---|---|
| `host.handshake`, `workspace.describe` | `Engine.StateInfo`, `config.Load` (trust read, never granted) |
| `session.create` / `get` / `list` / `updateUi` / `delete` | `Engine.NewSession`, `Engine.Session`, `Engine.ListSessions`, `Engine.UpdateSessionUI`, `Engine.DeleteSession` |
| `session.messages` | `Engine.MessagePage` (before `0` → Core's newest page; bounded by content/page limits) |
| `execution.start` | receipt reservation → `RunSupervisor.StartRun` (returns the committed run id) |
| `execution.cancel` | `Engine.RunIdentity` precondition → `RunSupervisor.CancelRun(session, run)` |
| `execution.get` / `execution.receipt` | `Engine.RunIdentity`, `RunSupervisor.ActiveRun`; outcome derived from the session row of that run |
| `jobs.*` | `Engine.Jobs`, `Engine.Job`, `Engine.JobOutput`, `Engine.CancelJob` |
| `task.state.get` | `Engine.TaskState` |
| `events.query` / `events.subscribe` | `Engine.QueryRuntimeEvents`, `Engine.SubscribeRuntimeEvents` |
| `tools.capabilities` | `Engine.Capabilities` |
| `files.read` | `Engine.ReadWorkspaceFile` / `Engine.SessionReadWorkspaceFile` |
| `checks.get` / `checks.approve` | `Engine.CheckApprovalState`, `Engine.ApproveChecks` (actor = configured principal) |
| `plugins.list` | `Engine.Plugins` |
| `subagents.tree` | `RunSupervisor.SubagentTree` |

### Core changes (additive, no behaviour change)

- `runtime/engine.go`: `RunIdentity` — the session row's `CurrentRunID`, `RunEpoch`, status and error read together, so a status belongs to that run and another Engine's newer run is visible.
- `runtime/supervisor.go`: `StartRun` (Start that also returns the run id its transaction committed), `CancelRun` (cancel only if that run is still the active one), `ActiveRun`. `Start`/`Cancel` keep their signatures and behaviour; `Cancel` now shares `cancelLocked`.
- `internal/toolset/path.go`: `ErrPathEscape` sentinel wrapped into the two existing escape errors; message text unchanged.

## What the adapter owns

Only the process-scoped receipt table: `commandId → (intent digest, run id | rejection)`. A command id is reserved before Start, so concurrent or later duplicates never start a second run. The table is bounded by rotating the command namespace (4096 entries); commands of a retired namespace or another instance are `RECONCILIATION_REQUIRED`. Outcomes are always read from Core.

## Authority

- Principal and grants come from `host.Config` set by the trusted embedding code; `SetGrants` revokes from the next call and ends open streams at their next item.
- Strict request decoding (unknown fields refused), workspace scope check on every call, `MaxRequestBytes`.
- Core keeps every rule: trust (ADR-0013), approval digest (ADR-0017), policy ceilings, run lock, leases, recovery and cognition posture.

## Status by contract area

| Area | Implemented in v1 | Defined only / later |
|---|---|---|
| Catalog, DTOs, schema, fixtures | yes | — |
| Error codes and mapping | yes | `same_command` class has no v1 code yet |
| Capability discovery (supported/available/permitted) | yes | — |
| Events: durable history, live stream, gaps, cursor scope, expiry | yes | periodic budgeted re-verification of subscriptions (HP-P3) |
| Idempotent start, receipts | process-scoped | durable receipts (HP-P2) |
| Workspace isolation | one served workspace, others refused | multi-workspace host (HP-P3) |
| Daemon transport, local auth, detach | — | HP-P2 |
| Recovery through the host | — | HP-P3 (Core recovery itself unchanged) |
| PTY, LSP, DAP, plugin management/contributions | — | HP-P4 |
| Task State edits, CAS file writes, configuration, cognition | — | not in v1 |
| Desktop cutover | — | HP-P5 |

## Defect found and fixed during implementation

The parity test `TestSessionsThroughTheHostAreCoreSessions` showed `session.messages` with `before = 0` returning nothing: Core's `MessagePage` treats a negative bound as "newest" and `0` as "before seq 0". The adapter now maps `0` to Core's newest page, normalizes `nextBefore` to `0` on the last page, and the contract documents that a page with `hasMore` always has `nextBefore >= 1`. Covered by the paging walk in that test and by `TestMessagePagesAreBoundedAndNeverSkipARow`.

## Limitations

- Receipts do not survive a host restart (HP-P2).
- Embedded runs end with the host's supervisor; nothing runs after Desktop exits.
- Verified on macOS arm64 only (see compatibility results).
