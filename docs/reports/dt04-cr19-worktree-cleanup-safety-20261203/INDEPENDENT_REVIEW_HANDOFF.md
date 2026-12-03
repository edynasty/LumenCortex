# DT04-CR-19 — Independent review handoff

Implementer: Claude Opus 5.5 (`local-anthropic/combo/claude-opus-5-5`). Implementer status: `DT04_CR19_CORE_READY_FOR_INDEPENDENT_REVIEW`. No independent PASS claimed. Reviewers per brief: Gemini Neon (engineering), GPT-6.2 Sol (contract and security). Scope: the CR-19 increment and affected boundaries only.

## Identity

| | |
|---|---|
| Branch | `fix/core-dt04-cr19-worktree-cleanup-safety-20261203` |
| Baseline | `9ccc20075de0f07d472e2d250348a4cb66df616c` / tree `e593758203bd14fa50c567178dd4fd956f8f8f9b` |
| Code commit | `3a31c69fa9abf394793a34aff9ad53cad9dac6d8` / tree `10326f103cd786bde27515763d7e3431409df045` |
| Evidence commit | the commit adding this directory (HEAD of the branch at handoff) |
| Diff to review | `git diff 9ccc2007 3a31c69fa9abf394793a34aff9ad53cad9dac6d8` (13 files; `hostapi`/`hostclient` untouched) |
| Push | Same branch name on `origin` (no force, no tag, no PR, no merge), per the workspace rule that a commit means a push |

## Review focus

1. `planCleanup` (`runtime/worktree_safety.go`): every path that can delete ignored, dirty or unapplied state requires a matching confirmation, or the state is absent from an inspection made under the lease.
2. `removeQuarantined` / `verifyQuarantine` / `moveBack` / `recoverQuarantine`: no path removes a checkout that failed verification; no move-back overwrites or nests; recovery never deletes.
3. `writeTreeWitness` (`internal/repository/worktree_tree_witness.go`): links not followed, bounds enforced, and `Unverifiable` prevents binding.
4. The `ErrWorktreeOwnership`/`ErrWorktreeBusy` post-effect errors from `executeCleanup` vs HP-P2's receipt classifier (`RECEIPT_AND_RECOVERY_CONTRACT.md`): an integration requirement, not fixable on this branch.
5. Host behaviour for 1.0–1.2 clients and the requested Planner decision P-1 (`HOST_API_COMPATIBILITY.md`).

## How to reproduce

```bash
# RED on the baseline (expected: 5 FAIL)
git archive 9ccc2007 | tar -x -C /tmp/base
cp docs/reports/dt04-cr19-worktree-cleanup-safety-20261203/probes/cr19_red_probe.go.txt /tmp/base/runtime/cr19_red_probe_test.go
cp host/dt04_cr19_delete_test.go /tmp/base/host/
(cd /tmp/base && go test -count=1 -run TestCR19Probe ./runtime; go test -count=1 -run TestCR19 ./host)
# GREEN on the candidate
go test -count=1 -run 'TestCR19|TestWorktreeDigest|TestIgnoredFilesStopTheSafeDefault' ./runtime ./host ./internal/repository
# mutation check
python3 docs/reports/dt04-cr19-worktree-cleanup-safety-20261203/probes/mutants.py "$PWD"
```

## Evidence index

`ROOT_CAUSE_AND_REFERENCE_RESEARCH.md`, `ARCHITECTURE_DECISION.md`, `CLEANUP_AUTHORITY_AND_STATE_MACHINE.md`, `FILESYSTEM_CONCURRENCY_BOUNDARIES.md`, `HOST_API_COMPATIBILITY.md`, `RECEIPT_AND_RECOVERY_CONTRACT.md`, `CR19_ACCEPTANCE_MATRIX.md`, `IMPLEMENTATION_REPORT.md`, `DESKTOP_CONSUMER_HANDOFF.md`, `TEST_RECEIPT.json`, `logs/`, `probes/`, `SHA256SUMS`.

## Not run

Native linux and windows tests, hosted CI, `release-check --mode release`, a process kill inside the quarantine step, and an HP-P2 integrated build.

## Unchanged by this task

HB_S08_CORE_CONSUMER_INDEPENDENT_PASS, RC3 CORE_PASS, Host API 1.2 acceptance, HP-P2 candidates and gates, DT04-CR-18. Desktop HB-S08 Gate A is **not** claimed: it needs the exact production consumer acceptance.
