# DT04-CR-19 — Acceptance Matrix (Final Contract Closure)

**Candidate:** `4ea710e1f3e3357f9a058ad5b74ffdd02bbd8819` / tree `e54b578d40662bef20dee6157a9737b8c32dcd46`.
**Status Legend:** **PASS** = verified green on frozen candidate `4ea710e1` in both full normal (`logs/go-test-normal-final.log`) and full `-race` (`logs/go-test-race-final.log`) suites; **PASS (existing)** = pre-existing test green in both full suites; **PARTIAL / N/A** = explicit scope boundary documented truthfully. Real Git repositories, real filesystem, real OS subprocesses, and real `SIGKILL` throughout—zero mocks.

| ID | Scenario | Test(s) | Status |
|---|---|---|---|
| AC01 | Ignored `.env` added after confirmation | `TestCR19BareKeepBranchNeverDeletesIgnoredEntries`, `TestCR19ConfirmationsGoStaleOnEveryProtectedChange/new_ignored_file`, `TestCR19UnifiedExpectationPreconditionsAcrossModesAndEntries`, RED probe `logs/01-red-base-9ccc2007.log` | **PASS** (RED on `9ccc2007`) |
| AC02 | HEAD changes after confirmation | `TestCR19ConfirmationsGoStaleOnEveryProtectedChange/HEAD_moves`, `TestCR19UnifiedExpectationPreconditionsAcrossModesAndEntries` | **PASS** |
| AC03 | Digest / protected content changes (incl. same-size rewrite with restored mtime) | `TestCR19ConfirmationsGoStaleOnEveryProtectedChange/same-size_rewrite_inside_an_ignored_directory_with_the_mtime_restored` | **PASS** on darwin (`darwin \|\| linux` build tag; Linux cross-built/vetted only, not run natively) |
| AC04 | Checkout path moved, symlinked, or replaced | `TestCR19LinkAtTheBoundPathIsNotTheCheckout`, `TestCR19ReplacedCheckoutDoesNotInheritTheConfirmation`, `TestCR19UnifiedExpectationPreconditionsAcrossModesAndEntries` (`CheckoutIdentity` mismatch) | **PASS** (RED on `9ccc2007`) |
| AC05 | Role changes (`owner` → `uncertain` / `borrower` / `none`) | `TestCR19OwnerConfirmationIsRefusedAfterTheRoleChanges` (real `git switch`), `TestCR19ConfirmationNeedsTheOwnerBinding`, `TestCR19UnifiedExpectationPreconditionsAcrossModesAndEntries` | **PASS** |
| AC06 | Write after Desktop's last reread, before Host dispatch | Unmodified Desktop `5b6d7995` probe `TestOpusTCResidualWindowAfterRereadIsCoreCR19` + full Desktop `internal/backend` `-race` suite (`139.390s`, `logs/desktop-5b6d7995-consumer-verify.log`) + Opus baseline check on Desktop `3170af81` | **PASS** |
| AC07 | Change between Core's last check and removal (incl. external process open-FD & live `cwd` writes!) | `TestCR19WriteBeforeRemovalIsCaughtInQuarantine`, `TestCR19RecreatedPathIsNeverOverwritten`, `TestCR19RealProcessOpenFDWriteAfterVerifyQuarantineIsCaughtAndPreserved`, `TestCR19RealProcessCWDCreateFileAfterVerifyQuarantineIsCaughtAndPreserved` | **PASS** (before-commit rolled back; post-detach preserved in quarantine vault as `drifted`, immune to safe GC, restorable) |
| AC08 | Late write during job drain and LSP/MCP service stop | `TestCR19DeterministicDriftAtJobDrainAndServiceStop` (deterministic per-Engine hooks at both `job_drain` and `after_stop_services`) | **PASS** |
| AC09 | Branch ref moves or checked out elsewhere after inspection | `TestCR19BranchDeletionIsBoundToTheInspectedTip` | **PASS** |
| AC10 | File added/changed inside ignored directory | `TestCR19ConfirmationsGoStaleOnEveryProtectedChange/new_file_inside_an_ignored_directory`, `TestWorktreeDigestSurvivesTheQuarantineAndSeesNestedIgnoredEdits` | **PASS** (RED on `9ccc2007`) |
| AC11 | Legitimate `Default` (and `Default+Expect` without widening) | `TestWorktreeCleanupMatrix`, `TestDeleteSessionCleansItsWorktree`, `TestCR19UnifiedExpectationPreconditionsAcrossModesAndEntries` | **PASS** |
| AC12 | Legitimate `KeepBranch` (bare and `KeepBranch+Expect`) | `TestCR19ConfirmedKeepBranchRemovesTheConfirmedCheckout`, `TestIgnoredFilesStopTheSafeDefault/keep_branch_removes_them_only_as_confirmed`, `TestCR19HostV13DeleteConfirmExpectRefusalsAndGrants` | **PASS** |
| AC13 | Legitimate `Discard` (runtime & Host) | `TestWorktreeCleanupMatrix`, `TestCR19HostKeepBranchCannotDeleteIgnoredEntries`, `TestCR19HostV13DeleteConfirmExpectRefusalsAndGrants` | **PASS** |
| AC14 | `DeleteSession` and `RemoveSessionWorktree` agree | Unified `cleanupOwnedWorktree` exercised across both entry points in all CR-19 runtime suites | **PASS** |
| AC15 | Host grant enforcement (`CapSessionsDelete` + `CapSessionDeleteConfirm` + revocation) | `TestHostDeleteGrantLinearization`, `TestCR19HostV13VersionAndCapabilityNegotiation`, `TestCR19HostV13DeleteConfirmExpectRefusalsAndGrants` (`PERMISSION_DENIED` vs `NOT_SUPPORTED`, `holdGrantGeneration`) | **PASS** |
| AC16 | Durable receipt stage/side-effect classification & idempotency contract | `TestCR19CleanupErrorStageAndSideEffectClassification` (all 8 stage/flag cases + fail-closed unwrapped sentinel); HP-P2 `3f1d3adf` integration patch documented in `RECEIPT_AND_RECOVERY_CONTRACT.md` | **PASS** for Core stage contract; HP-P2 integrated receipt test deferred to HP-P2 merge |
| AC17 | Real process crash (`SIGKILL`) during quarantine move & vault staging | `TestCR19RealProcessSIGKILLDuringQuarantineAndVaultStagingRecoversWithoutReplay` (`before_vault_move` + `after_vault_move`), `TestCR19RecoveryNeverOverwritesRecreatedOriginalPath` | **PASS** |
| AC18 | Restart recovery & quarantine vault lifecycle | `TestCR19InterruptedQuarantineIsRecovered`, `TestCR19RealProcessSIGKILLDuringQuarantineAndVaultStagingRecoversWithoutReplay`, `TestCR19QuarantineVaultBoundsSafeGCAndWitnessCASPurge` | **PASS** |
| AC19 | Truthful `IgnoredFiles` & `Quarantined` reporting across runtime + Host API 1.3 | `TestCR19ConfirmedKeepBranchRemovesTheConfirmedCheckout`, `TestCR19HostV13DeleteConfirmExpectRefusalsAndGrants`, `TestCR19IncompleteInspectionRefusesConfirmations`, isolated Desktop `5b6d7995` `TestCR19DesktopV13ConsumerContractVerification` | **PASS** |
| AC20 | Pre-1.3 Host client & server compatibility (no silent drop / no leak) | `TestCR19HostKeepBranchCannotDeleteIgnoredEntries`, `TestCR19HostV13VersionAndCapabilityNegotiation`, `TestV12ServerCannotSilentlyDropDeleteExpect`, zero diff on frozen `host-api-v1{,.1,.2}.json` + `testdata/v1{,.1,.2}` | **PASS** |

## Mutation Verification (`probes/mutants_v2.py` — 20/20 KILLED)

Run against isolated copies of the frozen candidate (`logs/mutants-v2.log` + `logs/mutants-v2-rerun3.log`); Opus's historical 13-mutant script (`probes/mutants.py`, `logs/06-mutants-final.log`) is preserved untouched. Unmutated control `m0` `SURVIVED`; all 20 mutants `m1`–`m20` `KILLED` by failing behavioral assertions (zero build-failure false kills):

| Mutant | Guard Under Test | Killing Test(s) |
|---|---|---|
| `m0` | Unmutated baseline control | `SURVIVED` (expected) |
| `m1` | Bare `KeepBranch` deletes ignored | `TestCR19BareKeepBranchNeverDeletesIgnoredEntries`, `TestIgnoredFilesStopTheSafeDefault` |
| `m2` | Tree witness omitted from digest | `TestCR19ConfirmationsGoStaleOnEveryProtectedChange`, `TestCR19ReplacedCheckoutDoesNotInheritTheConfirmation` |
| `m3` | Quarantine verification skipped | `TestCR19WriteBeforeRemovalIsCaughtInQuarantine` |
| `m4` | Move overwrites existing destination | `TestCR19RecreatedPathIsNeverOverwritten` |
| `m5` | Quarantine recovery disabled | `TestCR19RealProcessSIGKILLDuringQuarantineAndVaultStagingRecoversWithoutReplay`, `TestCR19InterruptedQuarantineIsRecovered` |
| `m6` | Branch deleted while checked out elsewhere | `TestCR19BranchDeletionIsBoundToTheInspectedTip` |
| `m7` | Branch deleted without tip CAS | `TestCR19BranchDeletionIsBoundToTheInspectedTip` |
| `m8` | Unbindable/truncated inspection honoured | `TestCR19IncompleteInspectionRefusesConfirmations` |
| `m9` | `Expect` mismatch ignored | `TestCR19ConfirmationsGoStaleOnEveryProtectedChange`, `TestCR19UnifiedExpectationPreconditionsAcrossModesAndEntries` |
| `m10` | Tree witness entry/depth bound ignored | `TestWorktreeDigestPastTheBoundIsUnverifiable` |
| `m11` | Host error mapping dropped | `TestCR19HostKeepBranchCannotDeleteIgnoredEntries`, `TestCR19HostV13DeleteConfirmExpectRefusalsAndGrants` |
| `m12` | Confirmation applied to uncertain binding | `TestCR19OwnerConfirmationIsRefusedAfterTheRoleChanges`, `TestCR19ConfirmationNeedsTheOwnerBinding` |
| `m13` | Confirmation applied without worktree | `TestCR19ConfirmationNeedsTheOwnerBinding` |
| `m14` | `Default+Expect` widens to delete ignored | `TestCR19IncompleteInspectionRefusesConfirmations`, `TestCR19UnifiedExpectationPreconditionsAcrossModesAndEntries` |
| `m15` | Host 1.2 session leaks 1.3 `CapSessionDeleteConfirm` | `TestCR19HostV13VersionAndCapabilityNegotiation` |
| `m16` | `hostclient` drops pre-1.3 `Expect` capability guard | `TestV12ServerCannotSilentlyDropDeleteExpect` |
| `m17` | Post-move vault tree-witness check disabled | `TestCR19RealProcessOpenFDWriteAfterVerifyQuarantineIsCaughtAndPreserved`, `TestCR19RealProcessCWDCreateFileAfterVerifyQuarantineIsCaughtAndPreserved` |
| `m18` | Vault safe GC auto-deletes drifted entry | `TestCR19QuarantineVaultBoundsSafeGCAndWitnessCASPurge` |
| `m19` | Vault quota enforcement disabled | `TestCR19QuarantineVaultBoundsSafeGCAndWitnessCASPurge` |
| `m20` | `ClassifyCleanupError` ignores `SideEffectStarted` flag | `TestCR19CleanupErrorStageAndSideEffectClassification` |
