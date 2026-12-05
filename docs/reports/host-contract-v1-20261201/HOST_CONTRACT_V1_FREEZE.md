# Stable Host Contract v1 — freeze record (HP-P0)

**State:** FROZEN, 2026-12-01, under [ADR-0026](../../adr/0026-host-platform-and-stable-host-contract.md) and the [Owner approval](../../adr/governance/host-platform-owner-approval-2026-12-01.md).
**Contract source of truth:** package `hostapi` at code commit `6a826de1c11eda2f292ee59e2ae3a47f0b4358c5` on `feat/core-host-contract-v1`. The prose below summarizes; when they differ, the Go package and its generated schema win.

| Artifact | Path | How it is kept honest |
|---|---|---|
| Go contract | `hostapi/*.go` | Imports only the standard library (`TestContractPackagesImportOnlyTheStandardLibrary`) |
| Machine-readable schema | `hostapi/schema/host-api-v1.json` (`$id` `lc.hostapi.v1`, JSON Schema 2020-12 plus `x-open-enum`) | Generated from the DTOs; `TestSchemaMatchesTheDTOs` fails on any drift |
| Wire fixtures | `hostapi/testdata/v1/*.json` (46, one per contract type) | Append-only; each must decode strictly and round-trip (`TestV1WireFixturesStillDecode`) |
| Behaviour fixture | `host/v1client_fixture_test.go` | A frozen v1 client that must compile and run unchanged against real Core |
| Decisions | [DESIGN_DECISION_REGISTER.frozen.json](DESIGN_DECISION_REGISTER.frozen.json) | HP-01..HP-24 all FROZEN, option A |
| Frontier | [DESIGN_FRONTIER.json](DESIGN_FRONTIER.json) | FROZEN / READY / IMPLEMENTED / VERIFIED / BLOCKED |

## 1. Method catalog (Host API 1.0)

| Method | Kind | Capability | Request → Response | Safe to resend |
|---|---|---|---|---|
| `host.handshake` | query | `host.handshake.v1` | HandshakeRequest → HandshakeResponse | yes |
| `workspace.describe` | query | `workspace.describe.v1` | DescribeWorkspaceRequest → WorkspaceView | yes |
| `session.create` | command | `sessions.write.v1` | CreateSessionRequest → SessionView | **no** |
| `session.list` | query | `sessions.read.v1` | ListSessionsRequest → SessionPage | yes |
| `session.get` | query | `sessions.read.v1` | GetSessionRequest → SessionView | yes |
| `session.messages` | query | `sessions.read.v1` | MessagesRequest → MessagePage | yes |
| `session.updateUi` | command | `sessions.write.v1` | UpdateSessionUIRequest → SessionView | yes |
| `session.delete` | command | `sessions.delete.v1` | DeleteSessionRequest → DeleteSessionResult | **no** |
| `execution.start` | command | `execution.start.v1` | StartExecutionRequest → CommandReceipt | yes (same commandId) |
| `execution.cancel` | command | `execution.cancel.v1` | CancelExecutionRequest → CancelExecutionResult | yes |
| `execution.get` | query | `execution.read.v1` | GetExecutionRequest → RunView | yes |
| `execution.receipt` | query | `execution.read.v1` | ReceiptRequest → CommandReceipt | yes |
| `jobs.list` / `jobs.get` / `jobs.output` | query | `jobs.read.v1` | ListJobsRequest → JobPage / JobRequest → JobView / JobRequest → JobOutputView | yes |
| `jobs.cancel` | command | `jobs.cancel.v1` | JobRequest → JobView | yes |
| `task.state.get` | query | `tasks.state.read.v1` | TaskStateRequest → TaskStateView | yes |
| `events.query` | query | `events.session.query.v1` | QueryEventsRequest → EventPage | yes |
| `events.subscribe` | stream | `events.session.subscribe.v1` | SubscribeEventsRequest → StreamItem… | yes |
| `tools.capabilities` | query | `tools.capabilities.v1` | ToolCapabilitiesRequest → ToolCapabilityList | yes |
| `files.read` | query | `files.read.v1` | ReadFileRequest → FileView | yes |
| `checks.get` | query | `checks.approval.read.v1` | CheckApprovalRequest → CheckApprovalView | yes |
| `checks.approve` | command | `checks.approval.write.v1` | ApproveChecksRequest → CheckApprovalView | **no** |
| `plugins.list` | query | `plugins.catalog.v1` | PluginsRequest → PluginCatalogView | yes |
| `subagents.tree` | query | `agents.subagents.read.v1` | SubagentTreeRequest → SubagentTree | yes |

"Safe to resend" is the catalog's `idempotent` flag. A non-idempotent command that fails with an `after_reconcile` code must be reconciled by reading state, never resent blindly.

The domains of the brief are covered by these methods where Core has a stable, product-used operation (Workspace, Session, Execution, Agent via `subagents.tree`, Task, Events, Tools, Permissions via checks and grants, Plugins read). Debug, Cognitive and Configuration are deliberately not in v1 (§6).

## 2. Identity, time, paging, revision

- **IDs** are opaque strings. `workspaceId` is `ws_` + 32 hex of the canonical workspace path's SHA-256 prefix; a client never derives or parses it. Session, run and job ids are Core's own; run ids are unique, so a run id alone names one run.
- **Time** is RFC 3339 UTC (`time.Time`). v1 DTOs carry no duration fields.
- **Paging** (newest-first for sessions, backwards for transcripts, forward for events):
  - `session.list`: `pageToken` ← previous `nextPageToken`; empty token ends.
  - `session.messages`: `before` ← previous `nextBefore`; `0` means newest. A page with `hasMore` always has `nextBefore >= 1`; the last page has `nextBefore = 0`.
  - `events.query`: `after` ← last applied cursor; `nextCursor` advances past filtered-out events.
  - `limit` 0 means the method default; values are clamped to `maxPageItems` (200).
- **Revisions** (`FileView.revision`, `TaskStateView.revision`) are opaque equality tokens for comparison and future CAS only; they are not ordered and must not be parsed.

## 3. Errors

Every failure is one `Error {code, message, retry, diagnosticId?, details?}`. Clients decide from `code` and `retry`; `message` is for people and never carries provider bodies, DSNs, credentials or raw internal errors.

| Retry class | Meaning | Codes |
|---|---|---|
| `never` | Same request fails the same way | INVALID_ARGUMENT, PAYLOAD_TOO_LARGE, NOT_FOUND, NOT_AUTHENTICATED, PERMISSION_DENIED, WORKSPACE_UNTRUSTED, IDEMPOTENCY_CONFLICT, CURSOR_SCOPE_MISMATCH, SCHEMA_TOO_NEW, NOT_SUPPORTED, VERSION_INCOMPATIBLE |
| `after_refresh` | Re-read authoritative state, then decide | RUN_HELD, CAPACITY_EXCEEDED, LEASE_CONFLICT, PRECONDITION_FAILED, STALE_EPOCH, CURSOR_EXPIRED |
| `after_reconcile` | An effect may have happened; read the receipt/run first | RECONCILIATION_REQUIRED, OUTCOME_UNKNOWN, SERVER_DRAINING, UNAVAILABLE, DEADLINE_EXCEEDED, CANCELLED, INTERNAL |
| `same_command` | Nothing admitted; same commandId may be resent | (defined for v1 transports; no v1 code currently uses it) |

An unknown code is handled by its `retry` field, else as `INTERNAL`.

## 4. Capability discovery and authority

The handshake returns every capability the server knows, each with three independent facts: `supported` (implemented), `available` (dependencies work now), `permitted` (this principal may use it now). A client calls only `usable` (all three) capabilities; `requiredCapabilities` in the handshake makes the server refuse instead of letting the client fall back. Every call re-checks the grant, and Core re-checks its own rules (trust, approval digest, policy ceilings, leases).

Authority is never read from a request: the actor of an approval is the server's configured principal; workspace trust is read from the user's configuration (`WorkspaceView.trusted` is a view, not a grant); approvals bind to the server-computed `setDigest`; leases, recovery grants and plugin permissions are not representable in v1 requests.

## 5. Events

`EventEnvelope {cursor?, id, type, schemaVersion, reliability, sessionId?, runId?, workerId?, taskId?, phase?, at, data?, dataBytes?, dataOmitted?}`. `durable` events come from Core's runtime event store and carry an opaque `c1.` cursor bound to workspace and session; `live` events carry none and are hints. Stream items are `event` or `gap`. A client subscribes, then queries history after its last applied cursor; `CURSOR_EXPIRED` means rebuild from authoritative reads. Event data over 64 KiB is omitted with its size. Events are never authority; state is read through queries.

## 6. Unknowns, deprecation and versions

- Requests: unknown fields are `INVALID_ARGUMENT` (a constraint the server does not understand is never ignored).
- Responses: unknown fields are ignored; unknown enum values are kept and treated conservatively (status not terminal, job possibly active).
- Events: unknown types ask for a refresh; a newer `schemaVersion` makes the view read-only until rebuilt.
- Within major 1: only optional fields, new methods, new capabilities and new codes, negotiated by the handshake. Breaking changes need major 2; the current and previous majors are maintained for at least one product minor and 90 days, whichever is longer. Security revocations refuse with a stable code.

**Defined but unsupported in v1** (reported in every handshake with the phase that brings them): `commands.receipts.durable.v1` (HP-P2), `daemon.detach.v1` (HP-P2), `recovery.native-child.v1` (HP-P3), `terminal.attach.v1`, `lsp.v1`, `debug.dap.v1`, `plugins.manage.v1`, `plugins.declarative.v1` (HP-P4), `tasks.state.edit.v1`, `files.write.cas.v1`, `configuration.v1`, `cognitive.v1` (not in Host API v1).

## 7. Limits

`maxRequestBytes` 1 MiB · `maxMessageContentBytes` 1 MiB (larger rows: `contentOmitted` + `contentBytes`) · `maxPageBytes` 4 MiB (page ends early with `hasMore`) · `maxPageItems` 200 · `maxEventDataBytes` 64 KiB.

## 8. Handoff to Desktop

Desktop programs against `hostclient` + `hostapi` at this commit; see [DESKTOP_INTEGRATION_HANDOFF.md](DESKTOP_INTEGRATION_HANDOFF.md). Desktop must not define its own copy of these DTOs.
