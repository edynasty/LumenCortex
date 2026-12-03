# DT04-CR-19 — Independent Review Handoff (Final Contract Closure)

- **Status:** `DT04_CR19_CORE_READY_FOR_INDEPENDENT_REVIEW`
- **Independent PASS:** **NOT CLAIMED** (implementer never self-signs independent PASS).
- **Implementation History & Reviewer Eligibility:**
  - First pass (`9ccc2007..12917fc2`): implemented by Claude Opus 5.5.
  - Final Contract Closure (`12917fc2..4ea710e1`): implemented by **Gemini 4 Neon High**.
  - **Independent Reviewer Requirement:** Must be an uninvolved reviewer who did not author the production code under review (e.g., **GPT-6.2 Sol** for full independent contract/security/engineering review, and/or Opus restricted strictly to Neon's incremental diff `12917fc2..4ea710e1` per Planner assignment).

## Exact Identity

| Field | Value |
|---|---|
| Branch | `fix/core-dt04-cr19-worktree-cleanup-safety-20261203` |
| Worktree | `wt/core-dt04-cr19-worktree-cleanup-safety-20261203` |
| Original Core Baseline | `9ccc20075de0f07d472e2d250348a4cb66df616c` / tree `e593758203bd14fa50c567178dd4fd956f8f8f9b` |
| Opus First-Pass Code Commit | `3a31c69fa9abf394793a34aff9ad53cad9dac6d8` / tree `10326f103cd786bde27515763d7e3431409df045` |
| Opus First-Pass Evidence Commit | `12917fc285bd1b580972c82ce777cb6db1f26610` |
| **Final Contract Closure Code Commit** | **`4ea710e1f3e3357f9a058ad5b74ffdd02bbd8819`** / tree **`e54b578d40662bef20dee6157a9737b8c32dcd46`** |
| **Final Evidence Commit** | HEAD of `fix/core-dt04-cr19-worktree-cleanup-safety-20261203` (commit immediately following `4ea710e1`) |
| Full CR-19 Code Diff | `git diff 9ccc20075de0f07d472e2d250348a4cb66df616c 4ea710e1f3e3357f9a058ad5b74ffdd02bbd8819 -- ':!docs/reports'` |
| Final Closure Increment Diff | `git diff 12917fc285bd1b580972c82ce777cb6db1f26610 4ea710e1f3e3357f9a058ad5b74ffdd02bbd8819` (25 files) |
| Frozen 1.0–1.2 Schema Check | `git diff 9ccc2007 4ea710e1 -- hostapi/schema/host-api-v1.json hostapi/schema/host-api-v1.1.json hostapi/schema/host-api-v1.2.json hostapi/testdata/v1 hostapi/testdata/v1.1 hostapi/testdata/v1.2` → **empty** |
| Push Scope | Pushed **ONLY** `fix/core-dt04-cr19-worktree-cleanup-safety-20261203` to `origin` (no force-push, no tags, no PR, no merge, no edits to Desktop/HP-P2/`main`) |

## Review Focus Areas

1. **Workpack A — Unified Preconditions (`runtime/worktree_safety.go`, `internal/repository/worktree*.go`):**
   - `Default+Expect` constrains identity without widening `Default` (still refuses dirty/unapplied/ignored/truncated).
   - Empty `Expect` and conflicting `Discard+Expect` rejected with `ErrInvalidCleanupOptions` (`INVALID_ARGUMENT`).
   - `IgnoredTruncated` and `Unverifiable` fail closed on every mode; `CheckoutIdentity` verified under lease, after job drain (`inspectionDrifted`), and in quarantine.
2. **Workpack B — Host API 1.3 Contract (`hostapi/`, `host/`, `hostclient/`):**
   - Frozen `1.0–1.2` schemas/fixtures have zero diff; `1.3` schema/fixtures valid and deterministic.
   - `CapSessionDeleteConfirm` hidden from `1.0–1.2` sessions, gated by `CapSessionsDelete`, distinguishes `NOT_SUPPORTED` vs `PERMISSION_DENIED` (`requireUsable`), and gates `WorktreeRefusalDetails` behind `holdGrantGeneration`.
   - Zero raw filesystem paths in `WorktreeExpectation` or `WorktreeRefusalDetails`.
   - `hostclient` fails locally with `NOT_SUPPORTED` when `Expect`/`RequiredCapabilities` are sent against a pre-1.3 server.
3. **Workpack C — Recoverable Quarantine Vault & Residual Window (`runtime/worktree_quarantine_vault.go`, `runtime/dt04_cr19_residual_window_test.go`):**
   - Atomic same-FS rename + post-move `ComputeWorktreeTreeWitness` check + rollback on late pre-commit writes.
   - Post-detach late writes by external OS processes (open FD / live `cwd`) are preserved in `.lc-quarantine-vault/<id>`, flagged `drifted`, never auto-deleted by safe GC (`PruneQuarantinedWorktrees`), blocked from stale-witness purge (`PurgeQuarantinedWorktree`), and recoverable via `RestoreQuarantinedWorktree`.
   - Real `SIGKILL` recovery (`recoverStagedVaultEntries` + `recoverQuarantine`) never replays deletion and never overwrites a recreated original path.
   - Vault quotas (`MaxEntries=32`, `MaxBytes=256 MiB`) fail closed with `ErrQuarantineVaultFull` (`CAPACITY_EXCEEDED`).
4. **Workpack D — Stage/Side-Effect Receipt Classification (`runtime/worktree_safety.go`, `runtime/dt04_cr19_receipt_stage_test.go`):**
   - `ClassifyCleanupError` fail-closed for unwrapped errors; distinguishes `preflight` vs `replan` (`cancelledJobs > 0`) vs `execute_cleanup` (`QuarantineKept`, `DirectoryRemoved`, `Quarantined`) vs `privacy_fence`/`purge` (`PrivacyFenced`).
   - Exact HP-P2 `3f1d3adf` integration patch documented in `RECEIPT_AND_RECOVERY_CONTRACT.md`.
5. **Workpack E — Isolated Desktop `5b6d7995` Consumer Verification (`logs/desktop-5b6d7995-consumer-verify.log`):**
   - Full `internal/backend` `-race` suite green (`139.390s`) with Desktop repo untouched.

## How to Reproduce

```bash
# 1. Verify frozen 1.0–1.2 schemas/fixtures are untouched
git diff 9ccc20075de0f07d472e2d250348a4cb66df616c 4ea710e1f3e3357f9a058ad5b74ffdd02bbd8819 -- \
  hostapi/schema/host-api-v1.json hostapi/schema/host-api-v1.1.json hostapi/schema/host-api-v1.2.json \
  hostapi/testdata/v1 hostapi/testdata/v1.1 hostapi/testdata/v1.2

# 2. Targeted CR-19 suites (with -race)
env -u GOFLAGS go test -race -count=1 -run 'TestCR19|TestWorktreeDigest|TestIgnoredFilesStopTheSafeDefault|TestV12ServerCannotSilentlyDropDeleteExpect' \
  ./internal/repository ./runtime ./hostapi ./host ./hostclient

# 3. Full contract schema & fixture validation
env -u GOFLAGS go test -race -count=1 ./hostapi ./host ./hostclient

# 4. 20-mutant verification suite
python3 docs/reports/dt04-cr19-worktree-cleanup-safety-20261203/probes/mutants_v2.py "$PWD"

# 5. Full repository normal & race suites
env -u GOFLAGS go test -count=1 -timeout 45m ./...
env -u GOFLAGS go test -race -count=1 -timeout 60m ./...

# 6. Verify evidence checksums
(cd docs/reports/dt04-cr19-worktree-cleanup-safety-20261203 && shasum -a 256 -c SHA256SUMS)
```

## Not Run (Reported Truthfully)

- Native Linux and native Windows test suites (macOS host; cross-compiled + CR-19 packages cross-vetted only; full cross-OS `CGO_ENABLED=0 go vet ./...` hits pre-existing cgo sqlite3 test symbols in `internal/migrate` and `internal/session`).
- Hosted GitHub Actions CI run and `release-check --mode release` (no release tag authorized).
- Combined CR-19 + HP-P2 `3f1d3adf` integration build (frozen HP-P2 worktree intentionally untouched).

## Unchanged by This Task

`HB_S08_CORE_CONSUMER_INDEPENDENT_PASS`, `RC3 CORE_PASS`, Host API 1.0–1.2 frozen contracts, HP-P2 candidates & `BLK-P2-TECH-GATE`, `DT04-CR-18`, Desktop repository (`5b6d7995`), and Core `main`. Desktop HB-S08 Gate A is **not** lifted.
