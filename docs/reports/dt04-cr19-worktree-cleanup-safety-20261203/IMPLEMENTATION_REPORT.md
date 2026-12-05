# DT04-CR-19 — Implementation Report (Final Contract Closure)

- **Requirement:** `DT04-CR-19` (P1, blocks Desktop HB-S08 Gate A).
- **Successor Implementer:** Gemini 4 Neon High (production contract closure takeover on top of Opus 5.5's first pass `3a31c69f` / `12917fc2`). **No independent PASS claimed.**
- **Branch:** `fix/core-dt04-cr19-worktree-cleanup-safety-20261203`
- **Worktree:** `wt/core-dt04-cr19-worktree-cleanup-safety-20261203`
- **Original Core Baseline:** `9ccc20075de0f07d472e2d250348a4cb66df616c` / tree `e593758203bd14fa50c567178dd4fd956f8f8f9b`
- **Opus First-Pass Commits (preserved untouched):** code `3a31c69fa9abf394793a34aff9ad53cad9dac6d8` / tree `10326f103cd786bde27515763d7e3431409df045`, evidence `12917fc285bd1b580972c82ce777cb6db1f26610`
- **Final Contract Closure Code Commit:** `4ea710e1f3e3357f9a058ad5b74ffdd02bbd8819` / tree `e54b578d40662bef20dee6157a9737b8c32dcd46`

## Summary of Workpacks Implemented (Increment `12917fc2..4ea710e1`)

| Workpack | Files Changed / Added | Summary |
|---|---|---|
| **A. Unified Preconditions** | `internal/repository/worktree_tree_witness.go`, `internal/repository/worktree.go`, `runtime/worktree_safety.go`, `cmd/lcx-go/main.go`, `runtime/dt04_cr19_worktree_cleanup_test.go` | Added `WorktreeTreeWitness`, `ComputeWorktreeTreeWitness`, `opaqueRootIdentity`, `GitPruneWorktreesNow`, `ErrInvalidCleanupOptions`, `WorktreeInspection.{RuntimeKind, CheckoutIdentity, TreeWitness}` + `Expectation()`, unified `WorktreeExpectation` across `Default`, `KeepBranch`, and `Discard` on both `DeleteSession` and `RemoveSessionWorktree`, `validateCleanupOptions`, `inspectionDrifted` during job drain, `IgnoredTruncated` fail-closed guard on all modes, and CLI `--expect <head> <status-digest>`. |
| **B. Host API 1.3 Formal Consumer Contract** | `hostapi/version.go`, `hostapi/worktree_v13.go`, `hostapi/types.go`, `hostapi/methods.go`, `hostapi/contract_test.go`, `hostapi/fixtures_test.go`, `hostapi/schema/host-api-v1.3.json`, `hostapi/testdata/v1.3/{WorktreeExpectation,WorktreeRefusalDetails}.json`, `host/worktree_refusal_v13.go`, `host/errors.go`, `host/handlers.go`, `hostclient/client.go`, `host/dt04_cr19_delete_test.go`, `hostclient/negotiation_test.go` | Bumped `APIMinor=3`, added `CapSessionDeleteConfirm` (`sessions.delete.confirm.v1`), additive `DeleteSessionRequest.{Expect, RequiredCapabilities}`, additive `DeleteSessionResult.{IgnoredFiles, Quarantined}`, sanitized opt-in `WorktreeRefusalDetails` (open enum `WorktreeRefusalReason`, zero raw paths, gated by `holdGrantGeneration`), version/capability negotiation hiding 1.3 caps on 1.0–1.2, `requireUsable` (`NOT_SUPPORTED` vs `PERMISSION_DENIED`), and `hostclient` local guard preventing silent drop on pre-1.3 servers. Frozen 1.0–1.2 schemas & fixtures verified 0 diff against `9ccc2007`. |
| **C. Recoverable Quarantine Vault & Residual Write-Window Closure** | `runtime/worktree_quarantine_vault.go`, `runtime/engine.go`, `runtime/worktree_safety.go`, `cmd/lcx-go/main.go`, `runtime/dt04_cr19_residual_window_test.go` | Replaced immediate irreversible `git worktree remove` with bounded `.lc-quarantine-vault` (`MaxEntries=32`, `MaxBytes=256 MiB`, `Retention=7d`, `wt_quarantine_vault` lock): atomic same-FS staging + post-move `ComputeWorktreeTreeWitness` re-verification + rollback on late pre-commit writes + `GitPruneWorktreesNow`. Added `List`/`Inspect`/`Restore`/`Purge` (witness-CAS)/`Prune` (safe GC never evicts `drifted` entries) + CLI `lcx-go worktree quarantine <list\|inspect\|restore\|purge\|prune>`. Added real OS subprocess open-FD, live `cwd`, deterministic job-drain/service-stop, and real `SIGKILL` recovery tests. |
| **D. Receipt Stage/Side-Effect Classification Contract** | `runtime/worktree_safety.go`, `runtime/dt04_cr19_receipt_stage_test.go` | Exported `DeleteStage` (`preflight`, `job_drain`, `replan`, `execute_cleanup`, `privacy_fence`, `purge`), `CleanupEffectError` (preserving `Unwrap()`), `CleanupErrorClassification`, and fail-closed `ClassifyCleanupError(err)`. Accurately tracks `JobsCancelled`, `SideEffectStarted`, `QuarantineKept`, `DirectoryRemoved`, `Quarantined`, and `PrivacyFenced` across all failure points; documented exact HP-P2 `3f1d3adf` integration patch in `RECEIPT_AND_RECOVERY_CONTRACT.md`. |
| **E. Real Desktop `5b6d7995` Consumer Verification & ADR** | `docs/adr/0005-session-worktree-ownership-and-deletion.md`, `logs/desktop-5b6d7995-consumer-verify.log` | Verified isolated Desktop `5b6d7995` full `internal/backend` `-race` suite (`139.390s` PASS) including unmodified `TestOpusTCResidualWindowAfterRereadIsCoreCR19` and Host API 1.3 consumer contract test; Desktop repo untouched. Updated ADR-0005 to match final contract. |

## Test Changes Disclosure (`lc-testing` §5)

| File & Line | Previous Assertion | Updated Assertion | Justification |
|---|---|---|---|
| `runtime/dt04_cr19_worktree_cleanup_test.go:364` (`TestCR19IncompleteInspectionRefusesConfirmations`) | Asserted that `Default` mode with `Expect` set was rejected as invalid (`Expect` was previously KeepBranch-only in Opus's first pass). | Asserts `Default + Expect` is accepted as an option and still fails closed with `ErrWorktreeIgnored` (never widens `Default`), while empty `Expect` and conflicting `Discard + Expect` are rejected with `ErrInvalidCleanupOptions`. | Required by **Planner Ruling #4** (Workpack A): unified `WorktreeExpectation` applies across `Default`, `KeepBranch`, and `Discard`, constraining target identity without widening `Default`. |

*(Opus's earlier test update in `runtime/worktree_safety_test.go` at `3a31c69f`—updating bare `KeepBranch` over ignored entries to expect refusal—remains unchanged.)*

## Verification Summary (on Frozen Candidate `4ea710e1`)

- **Formatting & Module Integrity (`logs/gates-4ea710e1.log`):** `gofmt -l` clean (`0`), `go mod verify` PASS (`all modules verified`).
- **Build & Vet (`logs/gates-4ea710e1.log`):** `go build ./...` PASS, `go vet ./...` (darwin/arm64) PASS, `GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build ./...` PASS, `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build ./...` PASS, CR-19 touched packages Linux/Windows `CGO_ENABLED=0 go vet` PASS.
  - **Truthful platform limitation:** Full-repo cross-OS `CGO_ENABLED=0 go vet ./...` exits 1 exclusively on pre-existing cgo-only sqlite3 test symbols in untouched packages (`internal/migrate/worktree_confirmation_crash_test.go:176`, `internal/session/checkpoint_write_lock_test.go:124`); identical to baseline `9ccc2007`.
- **Full Normal Test Suite (`logs/go-test-normal-final.log`):** `env -u GOFLAGS go test -count=1 -timeout 45m ./...` → **ALL PACKAGES PASS** (`runtime`: `887.531s`).
- **Full Race Test Suite (`logs/go-test-race-final.log`):** `env -u GOFLAGS go test -race -count=1 -timeout 60m ./...` → **ALL PACKAGES PASS, ZERO DATA RACES** (`runtime`: `1194.665s`).
- **Mutation Suite (`probes/mutants_v2.py`, `logs/mutants-v2.log`, `logs/mutants-v2-rerun3.log`):** **20/20 KILLED** (`m0` baseline `SURVIVED`; `m1`–`m20` all `KILLED` by behavioral test failures).
- **Isolated Real Desktop `5b6d7995` Verification (`logs/desktop-5b6d7995-consumer-verify.log`):** `go test -v -count=1 -race ./internal/backend` → **PASS (`139.390s`)**.
- **Local Release Check (`logs/release-check-final.log`):** `./scripts/release-check.sh --mode local --allow-dirty --skip-tests` → **OK** on `4ea710e1` (plus clean-tree re-run after Commit #2).

## Remaining Known Boundaries

1. Native Linux and native Windows test suites were not run on this macOS host (cross-built + CR-19 packages vetted only; `inspection_other.go` lacks inode/ctime on non-Unix).
2. HP-P2 `3f1d3adf` receipt integration tests must be added on the integrated branch when CR-19 and HP-P2 are merged (`RECEIPT_AND_RECOVERY_CONTRACT.md`).
3. Desktop HB-S08 Gate A remains open pending independent review of this Core candidate and Desktop's own production adoption/acceptance.
