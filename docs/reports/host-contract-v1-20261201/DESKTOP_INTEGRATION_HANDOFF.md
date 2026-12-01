# Desktop integration handoff — Stable Host Contract v1

**For:** Desktop adapter work (HP-P5 cutover is not authorized yet; this note lets UI work target the frozen contract now).
**Core:** `feat/core-host-contract-v1` at code commit `6a826de1c11eda2f292ee59e2ae3a47f0b4358c5`. Desktop production code was not changed; Desktop `main` was `4a6c2f3` when this note was written.

## How to consume it

1. Depend on `hostapi` (DTOs, codes, capabilities) and `hostclient` (client, tracker). Do not import `runtime` or `internal/*` from the adapter, and do not copy the DTOs.
2. Build one adapter (HP-05), not per-panel calls:
   ```go
   emb, err := host.NewEmbedded(host.Config{Engine: eng, Supervisor: sup,
       Principal: host.Principal{Name: "desktop-user"}, Grants: nil /* nil = every supported capability */})
   c, err := hostclient.Dial(ctx, emb, "desktop", version, hostapi.CapSessionsRead, hostapi.CapExecutionStart)
   ```
   `host` is the only package that touches `runtime`; when the daemon arrives (HP-P2) only the `Transport` changes.
3. Gate UI on `c.Capability(name).Usable()`; show `supported/available/permitted` separately. A visible capability is not authority.
4. Start runs with a fresh `commandId` per user intent and keep it until the receipt is settled. On `after_reconcile` errors read `execution.receipt` / `execution.get`; never resend a non-idempotent command blindly. `RECONCILIATION_REQUIRED` after a restart means: read the session, not retry.
5. Events: `events.subscribe`, then `events.query` after the tracker's `After()` (last applied) cursor; call `MarkApplied` only after the UI state is updated. On `CURSOR_EXPIRED`, a `gap`, an unknown required event or a newer schema, rebuild from queries (`ObserveStream` / `ObserveHistory` / `HandleQueryError` return the action).
6. Treat unknown enum values conservatively (`SessionStatus.Terminal()` is false and `JobState.Active()` is true for unknown values) and decide errors by `hostapi.CodeOf(err)` / retry class, never by message text.

## Desktop App methods → v1

| Desktop `App` methods | v1 method | Notes |
|---|---|---|
| `GetState`, `OpenWorkspace` (read side) | `host.handshake`, `workspace.describe` | trust is reported; `TrustWorkspace` stays a direct user-config action until a later contract |
| `ListSessions`, `GetSession`, `CreateSession*`, `UpdateSessionUI`, `DeleteSession` | `session.list/get/create/updateUi/delete` | delete reports the worktree action Core took |
| `MessagePage`, `RecentMessages` | `session.messages` | `before = 0` is newest; oversized rows arrive with `contentOmitted` |
| `StartAgent`, `ContinueAgent` | `execution.start` | input attachments beyond text are not in v1 |
| `Stop`/cancel paths, `CancelSubtree` (root run) | `execution.cancel` | bound to a run id; subtree cancel of children is not in v1 |
| `GetTaskState` | `task.state.get` | edits (`SetTaskBrief`, `EditTaskNote`, `EditTaskReference`) are `tasks.state.edit.v1`, unsupported |
| `GetSubagentTree` | `subagents.tree` | |
| `GetToolPermissions` (read), capabilities views | `tools.capabilities` | saving permissions is configuration, not in v1 |
| `GetSessionChecks` approval, `AcceptCheck` approval | `checks.get`, `checks.approve` | actor is the server principal; results/artifacts stay direct |
| `Plugins` | `plugins.list` | `SetPluginEnabled` is `plugins.manage.v1` (HP-P4) |
| jobs panel | `jobs.list/get/output/cancel` | |
| file viewer (read) | `files.read` | writes are `files.write.cas.v1`, unsupported |

## Not in v1 (keep the current direct path until its phase)

- Terminal (`Terminal*`, `RunShell`) → HP-P4 `terminal.attach.v1`.
- LSP (`StartLSP`, `StopLSP`, `GetLSP*`), DAP → HP-P4.
- MCP, skills, agents, providers, credentials, concurrency, reasoning catalogs, config state → configuration contract, not in v1.
- Git and worktree operations (`Git*`, `SessionGit*`, `*SessionWorktree`, `Worktree*`), checkpoints, import, thread notes, effective prompt, workflow gates, proposed tasks → not in v1.
- Native-child recovery through the host → HP-P3.
- Native OS UI (`Pick*`, `RevealInFinder`, `TitleBarDoubleClick`, `SetMenuLocale`) is Desktop's own and never part of Core's contract.

Desktop's UI acceptance (HP-22 ownership) stays with Desktop; Core's gates only prove the contract and adapter.
