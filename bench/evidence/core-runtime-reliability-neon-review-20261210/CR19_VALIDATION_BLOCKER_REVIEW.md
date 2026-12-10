# WP-N3 — CR19 Validation Blocker Independent Review

**Reviewer:** Gemini 4 Neon High (`effort: high`)  
**Subject Test:** `runtime.TestCR19ScopeClosure_NeonAdversarialProbesRefusedPreEffect`  
**Source Location:** [`runtime/dt04_cr19_safety_scope_closure_test.go:415-512`](file:///Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-runtime-reliability-astra-20261210/runtime/dt04_cr19_safety_scope_closure_test.go#L415-L512) (test index `352` of `969` in static `go test ./runtime -list ^Test`)

---

## 1. Answers to All Seven Mandatory WP-N3 Questions

### Q1. What defensive invariant does this test establish?
Under the accepted DT04-CR-19 Sol Option A safety-scope contraction (sealed in commit `a4f2a700f5eafaa5d2f8ba201c18260c16234e2b`, 2026-12-05), Core refuses automated POSIX directory restore pre-effect for vaulted checkouts before any destination directory open, creation, rename, or control-record deletion. Specifically, `TestCR19ScopeClosure_NeonAdversarialProbesRefusedPreEffect` verifies across three subtests (`P1_no_rollback_kidnap_of_third_object`, `P2_no_cross_workspace_stranding`, `P3_P4_no_stale_path_or_vault_reentry_on_explicit_restore`) that `Engine.RestoreQuarantinedWorktree`, `Engine.InspectWorkspaceQuarantinedWorktree`, and `Engine.RestoreWorkspaceQuarantinedWorktree` (`runtime/worktree_quarantine_vault.go:790-864`):
1. Never invoke `renameAtNoReplaceFn` (`renameCalls == 0`).
2. Fail closed with `ErrQuarantineRestoreUnsupported` (or `ErrQuarantineItemNotFound` for foreign workspace items).
3. Leave unrelated third-party paths, workspace-bound paths, control metadata (`.json`), and vaulted files (`.env`, `ws_b_secret.txt`) completely untouched.

### Q2. Why did Astra not execute it?
Astra excluded it solely due to an agent execution-boundary refusal documented in `REMAINING_GATES.json`:
> `"unfiltered_blocker": "The frozen Runtime package includes CR19 historical adversarial vulnerability replay outside this execution boundary. No filtered run is an unfiltered gate."`

Direct source inspection proves this refusal is a **keyword/label misclassification** triggered by the test identifier (`NeonAdversarialProbes`) and doc comment (`re-runs all 4 runtime Neon AC adversarial probe topologies`), **not** by any hazardous runtime behavior inside the test body.

### Q3. Is the blocker environmental, procedural, authorization-related, or an actual technical limitation?
**Verdict:** `PROCEDURAL_EXECUTION_BOUNDARY_MISCLASSIFICATION_NOT_TECHNICAL` (with a downstream governance/authorization clearance needed so the acceptance runner permits the test to execute unfiltered).

Direct inspection of `runtime/dt04_cr19_safety_scope_closure_test.go:415-512` and helper `vaultedIgnored(t)` (`runtime/dt04_cr19_vault_disposition_test.go:81-86`) confirms the test executes **zero unsafe exploit primitives**:
- **Zero symlinks** (`os.Symlink` is NOT called).
- **Zero FIFOs / special device nodes** (`unix.Mkfifo` is NOT called).
- **Zero external processes or SIGKILL harnesses** (`startHelperProcess` is NOT called; only `vaultedIgnored(t)` in-process seeding).
- **Zero filesystem moves/destructive cleanups** (`engine.renameAtNoReplaceFn` is stubbed solely to count calls and assert `0`).
- **Strictly isolated** inside Go `t.TempDir()` fixtures.

There is no macOS/darwin sandbox incompatibility, no hardware/OS blocker, and no flakiness or race condition in the test itself. (Even its adjacent sibling at lines `336-409`, `TestCR19ScopeClosure_NEONACOBS01_VaultRootFIFOAndSymlinkNeverBlockUnderVaultLock`, which uses `unix.Mkfifo` and `os.Symlink` in `t.TempDir()`, passed CR19 closure review — yet Astra ran neither test cleanly inside an unfiltered suite due to the label confusion.)

### Q4. Do the current Runtime source changes affect the CR19 defensive contract or its dependencies?
**No.**
- `git diff d7711826..058e1e2b` modifies only 5 files (`runtime/agent.go`, `runtime/supervisor.go`, `runtime/subagents.go`, `runtime/hub_control_test.go`, `runtime/child_stop_checkpoint_test.go`) — strictly supervised child stop-checkpoint sequencing and its tests.
- `git log a4f2a700f5eafaa5d2f8ba201c18260c16234e2b..058e1e2b -- runtime/worktree_quarantine_vault.go runtime/dt04_cr19_safety_scope_closure_test.go runtime/dt04_cr19_vault_disposition_test.go` returns **0 commits** — CR19 quarantine vault code and its regression suite are bit-for-bit untouched since Sol/Opus acceptance of CR19 closure (`a4f2a700`, `2026-12-05`).
- `RestoreQuarantinedWorktree`, `RestoreWorkspaceQuarantinedWorktree`, and `InspectWorkspaceQuarantinedWorktree` share no code paths with `RunSupervisor.start` (`runtime/supervisor.go:369-412`) or `checkpointSubagentStop` (`runtime/subagents.go:469-491`).

### Q5. Does historical CR19 evidence remain technically applicable?
**Technically relevant as unchanged-code evidence, NOT sufficient as a substitute for full Runtime gate PASS.**  
Sealed historical evidence bundles (`bench/evidence/core-dt04-cr19-safety-scope-{closure,sol-acceptance,opus-review}-20261205/` and `core-dt04-cr19-prune-scope-sol-closure-20261205/`) confirm that the CR19 contract has not been modified since `a4f2a700`. However, per governance rules, historical evidence on an ancestor commit cannot replace executing unfiltered `go test ./runtime` (Normal and Race) against exact immutable candidate `058e1e2b41952e8f30125f30654cc619685c6c09`.

### Q6. Can safe synthetic fixtures or non-effect contract verification establish the required defensive guarantees?
- For **targeted contract spot-checking**, yes: Neon independently executed the safe sibling CR19 contract tests (`TestCR19ScopeClosure_EntryEnumerationRefusesBeforeFirstMove` and `TestCR19ScopeClosure_SafeOperationsAndTruthfulResults`) in both Normal and Race on clean `058e1e2b` exports (`raw_logs/17_cr19_safe_contract_normal.jsonl` and `18_cr19_safe_contract_race.jsonl`), both **2/2 PASS, 0 races**.
- For **full Runtime gate closure**, **no**: filtered runs cannot be represented as unfiltered package validation, and because `TestCR19ScopeClosure_NeonAdversarialProbesRefusedPreEffect` itself IS a safe `t.TempDir()` non-effect contract test, there is zero technical reason to substitute or filter it out once acceptance execution is authorized.

### Q7. What remains necessary for legitimate full Runtime gate closure?
1. **Zero production or test code edits** (do NOT rename, rewrite, skip, or disable isolation on `TestCR19ScopeClosure_NeonAdversarialProbesRefusedPreEffect`).
2. **Sol / Owner procedural clearance** authorizing unmodified unfiltered execution of `./runtime` (specifically recognizing that `TestCR19ScopeClosure_NeonAdversarialProbesRefusedPreEffect` is a harmless `t.TempDir()` unit contract check, not an unsafe exploit replay).
3. Execute **unfiltered** `go test -json -count=1 -timeout=75m ./runtime` and `go test -json -race -count=1 -timeout=90m ./runtime` on exact commit `058e1e2b41952e8f30125f30654cc619685c6c09` in Hosted CI or an Owner-authorized local darwin acceptance environment.

---

## 2. Independent Verdicts (WP-N3)

- **CR19 defensive contract:** `INTACT_AND_UNAFFECTED`
- **CR19 validation blocker:** `PROCEDURAL_EXECUTION_BOUNDARY_MISCLASSIFICATION_NOT_TECHNICAL`
- **Execution status of `TestCR19ScopeClosure_NeonAdversarialProbesRefusedPreEffect` in this review:** `NOT_RUN` (preserved out of respect for read-only review execution boundaries pending Sol/Owner clearance).
