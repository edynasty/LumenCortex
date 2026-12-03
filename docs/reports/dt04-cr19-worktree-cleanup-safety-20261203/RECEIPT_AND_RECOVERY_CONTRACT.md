# DT04-CR-19 — Receipt, Stage Classification & Recovery Contract

## Stage & Side-Effect Classification Contract (`runtime/worktree_safety.go`)

Error sentinel inspection (`errors.Is(err, ErrWorktreeDirty|ErrWorktreeBusy|ErrWorktreeOwnership|...)`) is **not safe** for durable receipt settlement because the exact same sentinel can occur before any side effect (e.g., `ErrWorktreeChanged` in `preflight`) or after irreversible/visible side effects (e.g., `ErrWorktreeChanged` after job cancellation in `replan`, `ErrWorktreeOwnership` when move-back fails leaving `QuarantineKept=true`, or `ErrWorktreeBusy` after the checkout has already been quarantined and detached).

CR-19 introduces an explicit, exported stage & side-effect classification contract:

- `type DeleteStage string`:
  - `DeleteStagePreflight = "preflight"`
  - `DeleteStageJobDrain = "job_drain"`
  - `DeleteStageReplan = "replan"`
  - `DeleteStageExecuteCleanup = "execute_cleanup"`
  - `DeleteStagePrivacyFence = "privacy_fence"`
  - `DeleteStagePurge = "purge"`
- `type CleanupEffectError struct`:
  - `Stage DeleteStage`
  - `SideEffectStarted bool`
  - `JobsCancelled int`
  - `QuarantineKept bool`
  - `DirectoryRemoved bool`
  - `Quarantined bool`
  - `PrivacyFenced bool`
  - `Err error` (`Unwrap()` preserves all underlying `*WorktreeRefusal` and sentinel errors for `errors.Is`/`errors.As`)
- `func ClassifyCleanupError(err error) CleanupErrorClassification`:
  - Returns `{Classified, Stage, ProvablyPreEffect, SideEffectStarted, JobsCancelled, QuarantineKept, DirectoryRemoved, Quarantined, PrivacyFenced}`.
  - **Fail-closed default:** Any non-nil error that does NOT wrap `*CleanupEffectError` returns `Classified=false`, `ProvablyPreEffect=false`, `SideEffectStarted=true` so callers never falsely settle an unknown error as an effect-free `rejected`.

## Stage-by-Stage Settlement Matrix

| Point of Failure | `Stage` | `SideEffectStarted` | `ProvablyPreEffect` | Key Flags | Required Receipt / Recovery Outcome |
|---|---|---|---|---|---|
| Pre-admission Host decode / scope / capability / grant check | (before Core delete) | `false` | `true` (Host pre-admission) | — | `rejected` (no Core cleanup started) |
| Option validation (`ErrInvalidCleanupOptions`) or first `planCleanup` refusal | `preflight` | `false` | `true` | — | `rejected` (zero side effects) |
| Job cancellation error (`cancelledJobs == 0` vs `> 0`) | `job_drain` | `cancelledJobs > 0` | `cancelledJobs == 0` | `JobsCancelled` | `rejected` only if `JobsCancelled == 0`; else `outcome_unknown` |
| Post-drain replan refusal (`ErrWorktreeChanged`, `ErrDiscardStale`, `ErrWorktreeIgnored`, etc.) | `replan` | `cancelledJobs > 0` | `cancelledJobs == 0` | `JobsCancelled` | `rejected` only if `JobsCancelled == 0`; **if `JobsCancelled > 0`, `outcome_unknown`** |
| `stopServices` / `git worktree move` / `verifyQuarantine` mismatch / vault quota refusal (moved back cleanly) | `execute_cleanup` | `true` | `false` | `JobsCancelled` | `outcome_unknown` (never `rejected`: services stopped and/or move attempted) |
| Move-back refused (original path recreated) | `execute_cleanup` | `true` | `false` | `QuarantineKept=true` | `outcome_unknown`; checkout preserved in quarantine/vault until path is free |
| Post-vault-commit branch check/CAS failure (`ErrWorktreeBusy` / ref CAS mismatch) | `execute_cleanup` | `true` | `false` | `DirectoryRemoved=true`, `Quarantined=true` | `outcome_unknown`; retry converges through directory-missing rows while checkout stays recoverable in vault |
| `BeginPrivacyDeletion` failure | `privacy_fence` | `true` | `false` | `DirectoryRemoved`, `Quarantined` | `outcome_unknown`; fence not committed |
| Post-fence purge failure | `purge` | `true` | `false` | `PrivacyFenced=true`, `DirectoryRemoved`, `Quarantined` | Durable `cleanup_pending` (privacy fence committed; retry finishes purge idempotently) |
| Unwrapped / unknown sentinel error | `""` | `true` | `false` | `Classified=false` | Fail closed → `outcome_unknown` |

## Recovery Invariants (Verified in `runtime/dt04_cr19_receipt_stage_test.go` & `runtime/dt04_cr19_residual_window_test.go`)

1. No confirmation (`Expect` / `Discard`) is ever persisted across restarts.
2. Crash recovery (`recoverQuarantine` + `recoverStagedVaultEntries`) never deletes user data and never overwrites a recreated original path.
3. `DeleteSessionResult.IgnoredFiles` reports the exact non-truncated ignored list verified in quarantine; `Quarantined=true` reports vault commit.
4. `outcome_unknown` is never rewritten and never triggers automatic replay of a destructive delete.

## Exact Integration Patch for HP-P2 (`fix/core-p2-opus-inc-remediation-20261203` @ `3f1d3adf`)

HP-P2's frozen worktree (`wt/core-p2-opus-inc-remediation-20261203` @ `3f1d3adf`) was **not modified** by this CR-19 task. When integrating CR-19 into HP-P2, apply the following minimal, exact changes on the integration branch:

1. **`host/receipts_durable.go` (`isProvablyPreEffectError` / delete receipt settlement):**
   - Replace sentinel-based `isProvablyPreEffectError(err)` checks with:
     ```go
     cls := runtime.ClassifyCleanupError(err)
     if cls.PrivacyFenced {
         // Record/preserve durable cleanup_pending resume state; do NOT mark rejected.
     }
     preEffect := cls.ProvablyPreEffect // true ONLY for classified preflight/0-cancel-replan
     ```
   - Keep pre-admission Host transport/decode/grant denials (errors occurring before `DeleteHostSessionWithReceipt` enters `deleteSession`) mapped to `rejected` explicitly via the `effectEntered` flag, never by matching Core worktree sentinels.
2. **`runtime/worktree_safety.go` (`DeleteHostSessionWithReceipt`):**
   - `DeleteHostSessionWithReceipt` already delegates to `deleteSession`; merging CR-19 automatically wraps all 6 stages in `*CleanupEffectError` while keeping `errors.Is`/`errors.As` intact.
3. **`host/handlers.go` / `host/worktree_refusal_v13.go`:**
   - Merge `isV13OnlyAddedCapability` to return `true` for both `hostapi.CapSessionDeleteConfirm` and HP-P2's 1.3 capabilities (`CapDaemonDetach`, `CapReceiptsDurable`, `CapConfiguration`), then regenerate `hostapi/schema/host-api-v1.3.json` once.
4. **Required HP-P2 integration tests to add on the merged branch:**
   - Same `ErrWorktreeChanged` / `ErrDiscardStale` settles `rejected` in `preflight` vs `outcome_unknown` when raised in `replan` after `cancelledJobs > 0` or in `execute_cleanup` (`verifyQuarantine` mismatch).
   - Move-back failure (`QuarantineKept=true`, `ErrWorktreeOwnership`) and post-vault branch CAS failure (`DirectoryRemoved=true`, `Quarantined=true`, `ErrWorktreeBusy`) settle `outcome_unknown`, never `rejected`.
   - Post-fence purge failure (`PrivacyFenced=true`) enters durable `cleanup_pending` and converges idempotently on retry.
