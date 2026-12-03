# DT04-CR-19 — Receipt and recovery contract

## On this branch (`9ccc2007` successor)

`session.delete` has no command ID and no durable Host receipt on this baseline (`hostapi.DeleteSessionRequest` has none). The only durable obligation is the privacy-deletion fence (`BeginPrivacyDeletion`, `cleanup_pending`), which CR-19 does not change: it commits only after the worktree step succeeded.

| Point of refusal | Effects already done | What the caller gets | Recovery |
|---|---|---|---|
| `planCleanup` (matrix, confirmation, role) | none | `*WorktreeRefusal`, `PRECONDITION_FAILED` | none needed |
| Delete: job cancel failed | jobs of the session may be cancelled | the job error (unchanged) | retry |
| `git worktree move` refused (locked, submodules, destination exists) | LSP/MCP stopped (Delete: jobs cancelled) | error; checkout untouched | retry after the cause is resolved |
| `verifyQuarantine` mismatch | LSP/MCP stopped, checkout moved and moved back (Delete: jobs cancelled) | `ErrWorktreeChanged` / `ErrDiscardStale` with the changed inspection | re-inspect, re-confirm |
| move back refused (bound path recreated) | checkout kept under its quarantine name | `ErrWorktreeOwnership` "kept at <quarantine>" | the next cleanup under the lease moves it back once the path is free; until then the binding inspects uncertain |
| `git worktree remove` failed, directory still present | as above | error, after moving back | retry |
| branch checked out elsewhere / tip moved | directory removed | `ErrWorktreeBusy` / ref error; session stays bound | retry converges through the "directory missing" rows |
| crash after the move | checkout under quarantine name | — | `recoverQuarantine` on the next cleanup, before inspection |

Rules kept:

- No confirmation is persisted. A restart or retry inspects again; an old `Expect`/`Discard` applies only if the checkout is still identical (same root inode, entries, ctimes, HEAD).
- Recovery never deletes. It only moves a quarantined checkout back.
- `IgnoredFiles` in the result is the list from the quarantined checkout that matched the plan (`removeQuarantined` returns `status.Ignored` of the verified quarantine); a truncated list never reaches removal.

## Integration requirement with HP-P2 receipts (hard)

HP-P2 (`fix/core-p2-opus-inc-remediation-20261203` `3f1d3adf`, `runtime/worktree_safety.go` `deleteSession`) reserves a delete receipt before job cancel and classifies a worktree-callback error as pre-effect (`rejected`) when `errors.Is(err, ErrWorktreeBusy|Dirty|Unapplied|Ignored|Borrowed|Ownership)`.

The worktree callback (`cleanupOwnedWorktree` → `worktree`) has two stages. (1) After the job drain it replans under the same lease (`checkWorkspaceJobs` → `inspect` → `planCleanup`, pre-existing); refusals there (`ErrWorktreeIgnored`, `ErrWorktreeChanged`, `ErrWorktreeUnbindable`, `ErrDiscardStale`, …) come before any disk work, and HP-P2 already accounts for the job cancel through `cancelledCount`. (2) `executeCleanup`: every error from it is **post-effect** (at least LSP/MCP stopped; possibly checkout moved, kept in quarantine, or directory removed). From stage 2, `ErrWorktreeOwnership` ("kept at quarantine") and `ErrWorktreeBusy` (branch checked out elsewhere, after removal) are in HP-P2's `isPreCleanupRefusal` list and would be recorded as effect-free rejections; `ErrWorktreeChanged`/`ErrDiscardStale` from the quarantine check are not in the list and would be recorded `outcome_unknown`, which is accurate. The planning refusals before the callback (first `planCleanup`) never reach the classifier.

Required at integration: classify by stage, not by error type: an error returned by `executeCleanup` sets `sideEffectStarted = true`; a stage-1 replan refusal keeps the job-cancel accounting. Tests to add on the integrated branch: a quarantine mismatch and a move-back refusal under `DeleteHostSessionWithReceipt` settle `outcome_unknown`; a first-plan refusal settles `rejected`.

Not changed by CR-19: `outcome_unknown` is never rewritten; no automatic replay of a delete.
