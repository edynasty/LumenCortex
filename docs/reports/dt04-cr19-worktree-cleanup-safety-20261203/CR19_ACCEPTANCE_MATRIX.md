# DT04-CR-19 — Acceptance matrix

Status: **PASS** = covered by a test run green after the last code edit (`logs/02-green-candidate-final.log`, `logs/gates/`); **PASS (existing)** = pre-existing test, run in the full suite; **PARTIAL** = covered with a stated gap; **N/A** = does not exist on this baseline. Real Git repositories and the real filesystem throughout; no mocks.

| ID | Scenario | Test(s) | Status |
|---|---|---|---|
| AC01 | ignored `.env` added after confirmation | `TestCR19BareKeepBranchNeverDeletesIgnoredEntries`, `TestCR19ConfirmationsGoStaleOnEveryProtectedChange/new_ignored_file`, RED probe `TestCR19ProbeBareKeepBranchAfterTheCheck` | PASS (RED on `9ccc2007`) |
| AC02 | HEAD changes after confirmation | `TestCR19ConfirmationsGoStaleOnEveryProtectedChange/HEAD_moves` | PASS |
| AC03 | digest / protected content changes | `…/same-size_rewrite_inside_an_ignored_directory_with_the_mtime_restored`, RED probe `TestCR19ProbeDiscardAfterSameSizeRewrite` | PASS (RED on `9ccc2007`) on darwin; linux by build tag, not run natively |
| AC04 | checkout path moved or replaced | `TestCR19LinkAtTheBoundPathIsNotTheCheckout`, `TestCR19ReplacedCheckoutDoesNotInheritTheConfirmation`, RED probe `TestCR19ProbeDiscardAfterCheckoutReplaced` | PASS (RED on `9ccc2007`) |
| AC05 | owner → uncertain / borrower / none | `TestCR19OwnerConfirmationIsRefusedAfterTheRoleChanges` (real `git switch`), `TestCR19ConfirmationNeedsTheOwnerBinding` (borrower, none: plan level) | PASS; borrower transition at plan level only |
| AC06 | write after Desktop's last check, before dispatch | Desktop `3170af81` `TestOpusTCResidualWindowAfterRereadIsCoreCR19`, original probe, unmodified, embedded candidate Core (`logs/03-desktop-residual-window-probe-final.log`): refused `PRECONDITION_FAILED`, `.env` kept | PASS |
| AC07 | change between Core's last check and removal | `TestCR19WriteBeforeRemovalIsCaughtInQuarantine` (4 modes, deterministic hook after the move), `TestCR19RecreatedPathIsNeverOverwritten` | PASS; open-descriptor writer not covered (documented limit) |
| AC08 | last write during job drain / resource stop | pre-existing replan after `checkWorkspaceJobs`; any later write before the move is caught by the same quarantine check as AC07 | PARTIAL: no dedicated barrier at LSP/MCP stop |
| AC09 | branch ref moves after confirmation | `TestCR19BranchDeletionIsBoundToTheInspectedTip` | PASS |
| AC10 | file added/changed inside ignored directory | `…/new_file_inside_an_ignored_directory`, `TestWorktreeDigestSurvivesTheQuarantineAndSeesNestedIgnoredEdits`, RED probe `TestCR19ProbeDiscardAfterNestedIgnoredFile` | PASS (RED on `9ccc2007`) |
| AC11 | legitimate default | `TestWorktreeCleanupMatrix`, `TestDeleteSessionCleansItsWorktree` | PASS (existing) |
| AC12 | legitimate KeepBranch | `TestCR19ConfirmedKeepBranchRemovesTheConfirmedCheckout`, `TestIgnoredFilesStopTheSafeDefault/keep_branch_removes_them_only_as_confirmed` | PASS |
| AC13 | legitimate Discard | `TestWorktreeCleanupMatrix`, `TestCR19HostKeepBranchCannotDeleteIgnoredEntries` (confirmed discard via Host) | PASS |
| AC14 | Delete and Remove agree | every CR-19 runtime test runs both entry points (`cleanupEntries`); one `planCleanup`/`executeCleanup` | PASS |
| AC15 | Host grant revoked | `TestHostDeleteGrantLinearization` | PASS (existing) |
| AC16 | repeated commandId | `session.delete` has no command ID on `9ccc2007` | N/A; HP-P2 integration (`RECEIPT_AND_RECOVERY_CONTRACT.md`) |
| AC17 | crash during cleanup | `TestCR19InterruptedQuarantineIsRecovered` (state a dead cleanup leaves, simulated by `git worktree move`); purge crash tests unchanged | PARTIAL: no process kill inside the quarantine step |
| AC18 | restart recovery | same test: a fresh call recovers before inspecting; no confirmation persisted | PASS |
| AC19 | result `IgnoredFiles` truthful | `TestCR19ConfirmedKeepBranchRemovesTheConfirmedCheckout` (list = deleted entries); truncated list cannot bind (`TestCR19IncompleteInspectionRefusesConfirmations`) | PASS in runtime; Host 1.2 result has no field (`HOST_API_COMPATIBILITY.md` P-1) |
| AC20 | old Host client | `TestCR19HostKeepBranchCannotDeleteIgnoredEntries` (RED on `9ccc2007`) | PASS; KeepBranch-over-ignored narrowed for Host clients until P-1 |

## Mutation check (final: `logs/06-mutants-final.log`, all 13 killed; history `05`, `05b`, `05c`)

13 mutants on the new guards, each run against its targeted tests in an isolated copy; an unmutated control passes. All 13 KILLED by a failing test (not by a build failure). m4 was retargeted after the first run showed a duplicated runtime-level guard; the duplicate was removed (`05b`).

| Mutant | Killed by |
|---|---|
| m1 bare KeepBranch deletes ignored | `TestCR19BareKeepBranch…`, `TestIgnoredFilesStopTheSafeDefault` |
| m2 no tree witness | `TestCR19ConfirmationsGoStale…`, `TestCR19ReplacedCheckout…` |
| m3 quarantine not verified | `TestCR19WriteBeforeRemoval…` |
| m4 move over an existing destination | `TestCR19RecreatedPath…` |
| m5 no quarantine recovery | `TestCR19InterruptedQuarantine…` |
| m6 branch deleted under another checkout | `TestCR19BranchDeletion…` |
| m7 branch delete without CAS | `TestCR19BranchDeletion…` |
| m8 incomplete inspection honoured | `TestCR19IncompleteInspection…` |
| m9 Expect mismatch ignored | `TestCR19ConfirmationsGoStale…` |
| m10 witness bound ignored | `TestWorktreeDigestPastTheBound…` |
| m11 Host error mapping dropped | `TestCR19HostKeepBranch…` |
| m12 confirmation applied to uncertain binding | `TestCR19OwnerConfirmation…`, `TestCR19ConfirmationNeedsTheOwner…` |
| m13 confirmation applied without a worktree | `TestCR19ConfirmationNeedsTheOwner…` |
