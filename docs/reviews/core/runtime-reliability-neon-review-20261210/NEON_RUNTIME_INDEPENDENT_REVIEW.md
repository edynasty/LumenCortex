# LumenCortex Core — Runtime Independent Engineering Review

**Overall Targeted Verdict:** `CORE_RUNTIME_NEON_TARGETED_INDEPENDENT_PASS`  
*(Targeted engineering PASS does NOT close unfiltered full Runtime Normal/Race gates; see [REMAINING_GATES.json](REMAINING_GATES.json).)*

| Role / Attribute | Identity & Value |
|---|---|
| Primary Independent Reviewer | **Gemini 4 Neon High** (`effort: high`) |
| Planner & Final Authority | GPT-6.2 Sol |
| Implementation Owner | GPT-6.2 Astra Ultra (`effort: ultra`) |
| Escalation Reviewer | Claude Opus 5.5 XHigh (**`NOT_REQUIRED`**; see [OPUS_ESCALATION_DECISION.md](OPUS_ESCALATION_DECISION.md)) |
| Candidate Entry Status | `CORE_RUNTIME_REMEDIATION_EVIDENCE_HOLD` |
| Worktree (read-only) | `wt/core-runtime-reliability-astra-20261210` (`fix/core-runtime-reliability-astra-20261210`) |
| Production Source Commit | `058e1e2b41952e8f30125f30654cc619685c6c09` (2026-12-10 21:43:23 +0800 / 13:43:23 UTC) |
| Production Source Tree | `6832c9749dfe884750802074cc08fbb92be0c06e` |
| D5 Published Baseline (Parent) | `d7711826c91ff487d1f6d6e4ca9d99aecf95159b` (tree `6929ad6ab11093dbab2f3cde7bb6219fda645eb8`) |
| Astra Evidence Child Commit | `3f4452438f36ad5f45aaa624b7c7687b98400da5` (tree `c55adc2882f0b09aa723bb3f252d36e81331dbaf`) |
| HP2 Integration Anchor | `604db79988d06eabe055a69958cd40dfa9d00e5a` (tree `fdf71709cc61e1772760ddf23b9df0ed6130bb3c`) |
| Main Branch Observed (`LumenCortex-Core`) | `955e3f2a5cdd25088c7660c09d31521c3739d421` (`Main merge and release: NOT_AUTHORIZED`) |
| Production Delta (`d7711826..058e1e2b`) | `5 files changed, +272/-13` (`runtime/agent.go`, `runtime/supervisor.go`, `runtime/subagents.go`, `runtime/hub_control_test.go`, `runtime/child_stop_checkpoint_test.go`) |
| Verification Toolchain | `go1.26.5 darwin/arm64 CGO_ENABLED=1` (ephemeral clean `git archive` exports in `/tmp`) |

---

## 1. Evidence & Git Integrity Audit

- **Git ancestry & separation verified:** `058e1e2b` descends cleanly from published D5 `d7711826`, O07 commit `2937ab03d983f97af08c05796f7c220b5cf5b4a2`, and CR19 closure `a4f2a700f5eafaa5d2f8ba201c18260c16234e2b`.
- **Evidence isolation verified:** Commit `3f445243` modifies `162` paths, **0** outside `bench/evidence/` and `docs/reviews/`. `wt/core-runtime-reliability-astra-20261210` is clean.
- **Astra manifest & diff parity verified:** `SHA256SUMS` (`d94aae2c2d2c47fd4a23557401a6c8c46d95c3e613e5541d6663b53d35bebe3a`) passed `shasum -a 256 -c` completely; `raw/runtime_source.diff` (`14,452` bytes) is byte-identical to `git diff d7711826..058e1e2b`; all `26/26` Astra `TEST_RECEIPT.json` entries match their raw logs on SHA-256 with `0` mismatches; all four historical `.jsonl` logs match sealed D5 continuation hashes.
- **Evidence precision note (`OBS-RT-02`):** Astra's initial targeted runs ran between `13:40:37Z` and `13:43:20Z` (shortly before `058e1e2b` commit timestamp `13:43:23Z`), while `immutable_lifecycle_{normal,race}` ran post-commit (`13:43:39Z–13:43:48Z`). Neon eliminated any timing ambiguity by re-running `gofmt`, `go vet`, baseline RED, all `15` targeted candidate suites (`55` top-level PASS, `0` FAIL, `0` SKIP, `0` races), and `5` independent mutation checks exclusively from clean post-commit `git archive 058e1e2b` exports.

---

## 2. WP-N1 — Independent Runtime Production Review

### Root Cause Confirmed on Baseline (`d7711826`)
Prior to `058e1e2b`, [`RunSupervisor.start`](file:///Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-runtime-reliability-astra-20261210/runtime/supervisor.go#L351-L412) released the session's run lock (`lock.Release()`), removed the active registration (`delete(s.runs, sessionID)`), published `run.stopped`, and **only afterward** called `checkpointSubagentStop(opts.parentSessionID, sessionID, runErr)` (`runtime/subagents.go:469-491`). That post-release gap allowed two real failures once peers or resumption observed the child as inactive:
1. **Checkpoint retention race (`200 -> 199`):** A peer appended 202 ordinary checkpoints (pruning to the latest 200 in `pruneCheckpoints`, `internal/session/relations.go:211-235`); the delayed `"subagent.stopped"` `AppendCheckpoint` then consumed slot 200 and evicted one ordinary surviving checkpoint (`raw/234.jsonl`: `retained 199 ordinary checkpoints`).
2. **Successor-generation misattribution:** A legitimate native child resume (`RecoverNativeChild`) admitted `Epoch + 1` and marked the child row `status="running"` before the old generation's `checkpointSubagentStop` read `e.store.Get(childID)`, causing the stale generation's `"subagent.stopped"` event and checkpoint to capture `status="running"` instead of `"interrupted"`.

### Candidate Fix Architecture (`058e1e2b`) & Lifecycle Invariants
1. **Run ownership & stop checkpoint ordering (`runtime/supervisor.go:369-388`):** For child runs (`opts.parentSessionID != ""`), `checkpointSubagentStop` now executes **after** `runErr` / terminal child persistence (`prepared.execute(runCtx)`) and lease release, **before** `done()` (`Engine.trackRun` teardown), `lock.Release()`, and `delete(s.runs, sessionID)`. Consequently, neither `peer.DeleteSession` (`temporaryDescendants`, `runtime/worktree_safety.go:1492` -> `e.acquireRun`, returning `ErrRunHeld`) nor `RecoverNativeChild` can observe the child inactive or take the session lock while the parent `"subagent.stopped"` checkpoint is still pending/writing.
2. **Opus O07 lock-release order preserved (`runtime/supervisor.go:379-388`):** `done()` and `lock.Release()` still precede `delete(s.runs, sessionID)`. Pointer comparison (`if current, ok := s.runs[sessionID]; ok && current == run`) prevents a stale cleanup from deleting a successor entry if admitted between `lock.Release()` and `s.mu.Lock()`. Any host observing `ActiveHere == false` can immediately approve a workflow gate or acquire the session lock without spurious `RUN_HELD`.
3. **Public event order & Shutdown join preserved (`runtime/supervisor.go:400-411`, `runtime/engine.go:645-648`):** `checkpointSubagentStop` returns the snapshotted payload map without publishing immediately; `s.engine.events.publish("run.stopped", sessionID, data)` still precedes `s.engine.events.publish("subagent.stopped", opts.parentSessionID, childStop)`. `close(run.done)` and `s.stopping.Done()` close strictly last, ensuring both `RunSupervisor.Close()` (`runtime/supervisor.go:574`) and `Engine.Close()` (`runtime/engine.go:646-648`) wait until `checkpointSubagentStop` and both notifications have completed before closing the bus and SQLite store.
4. **Lock-ordering & deadlock freedom:** Neither `s.mu` nor `e.runsMu` is held during `checkpointSubagentStop` (which performs `e.store.Get` and `e.store.AppendCheckpoint` via SQLite `BEGIN IMMEDIATE` bounded by `_busy_timeout=5000`, `internal/session/relations.go:177-209`). No reverse lock path is introduced; cancellation via `s.Cancel`, `s.CancelRun`, `s.stopChildren`, and `s.Close` operates solely on `s.runs` without waiting for `checkpointSubagentStop` under `s.mu`.
5. **Persistence failure handling (`runtime/subagents.go:485-490`):** If `AppendCheckpoint` fails, `checkpointSubagentStop` does not fabricate a row, retry indefinitely under the run lock, or drop cleanup; it logs `e.log.Warn("subagent.stop_checkpoint_failed", "parentSessionId", parentID, "childSessionId", childID)` and releases ownership cleanly while publishing the truthful terminal `subagent.stopped` event.

---

## 3. WP-N4 — Independent Safe Verification Summary

Full raw receipts and SHA-256 digests are recorded in [TEST_RECEIPT.json](TEST_RECEIPT.json) and `raw_logs/`.

- **Static checks (`01_gofmt.txt`, `02_govet.txt`):** `gofmt -l` returned `0` unformatted files; `go vet ./runtime ./internal/session ./internal/daemon ./host` passed with `0` diagnostics.
- **Behavioral RED proof (`03_baseline_red_normal.jsonl`):** Overlaying candidate `runtime/child_stop_checkpoint_test.go` onto immutable baseline `d7711826` failed **4/4 behavioral assertions** cleanly:
  - `TestChildStopCheckpointOwnershipBoundary` (`L50: ownership released before the parent stop-checkpoint attempt`)
  - `TestChildStopCheckpointAfterRelease/retention` (`L135: joined stop retained 199 ordinary checkpoints; want 200`)
  - `TestChildStopCheckpointAfterRelease/resume` (`L165: old stop was attributed to successor: {"childSessionId":"...","error":"user stopped run: context canceled","status":"running"} (<nil>)`)
  - `TestChildStopCheckpointPersistenceFailure` (`L241: failed terminal checkpoint has no diagnostic`)
- **Targeted GREEN & Preservation (`04`–`18`):** All **`15/15`** targeted runs on clean `git archive 058e1e2b` exports passed (**`55/55`** top-level `PASS`, `0` `FAIL`, `0` `SKIP`, **`0`** `WARNING: DATA RACE`), including:
  - New regression tests Normal & Race (`04`, `05`)
  - Unmodified `TestNativeChildRetentionAndLateResumeAfterDeletion -race -count=10` (**`10/10`**, `11.342s`, `0` races, `06`)
  - Opus O07 host workflow gate Normal & Race (`TestWorkflowGateApprovalThroughTheClient`, `07`, `08`)
  - `12` Runtime O07/O08/Close/Handoff/RunLock/Events lifecycle tests Normal & Race (`09`, `10`)
  - `5` SQLite session checkpoint persistence tests Normal & Race (`11`, `12`)
  - Daemon cancellation Normal & Race (`13`, `14`)
  - Targeted D5 preservation (`TestEngRem03/04/07`) Normal & Race (`15`, `16`)
  - Safe non-effect CR19 contract tests (`TestCR19ScopeClosure_EntryEnumerationRefusesBeforeFirstMove`, `TestCR19ScopeClosure_SafeOperationsAndTruthfulResults`) Normal & Race (`17`, `18`)
- **Independent 5-Mutant Kill Suite (`19_mutant_*.jsonl`, `19_mutants_summary.json`):**
  - `M0_control_unmutated` -> **`SURVIVED`** (control clean)
  - `M1_revert_checkpoint_after_release` (`runtime/supervisor.go`) -> **`KILLED`** (3 assertions: `L50`, `L135`, `L165`)
  - `M2_release_runlock_before_checkpoint` (`runtime/supervisor.go`) -> **`KILLED`** (`L58: peer deletion while stop owns child: <nil>`)
  - `M3_suppress_checkpoint_failure_warn` (`runtime/subagents.go`) -> **`KILLED`** (`L241: failed terminal checkpoint has no diagnostic`)
  - `M4_swap_subagent_stopped_before_run_stopped` (`runtime/supervisor.go`) -> **`KILLED`** (`L231: event order/ownership: stops=0 active=false`)
  - `M5_break_o07_lock_release_after_leave` (`runtime/supervisor.go`) -> **`KILLED`** (2 assertions: `L67`, `L151`)

---

## 4. WP-N2 & WP-N3 Conclusions (Full Details in Companion Reports)

- **Historical timeouts ([TIMEOUT_CAUSALITY_ADJUDICATION.md](TIMEOUT_CAUSALITY_ADJUDICATION.md)):** Both `224.jsonl` (`719.75s` across `233` completed tests, `0` overlaps, `4` total goroutines, Q4 mean drops to `2.047s`) and `234.jsonl` (`718.64s` across `214` completed tests, `0` overlaps, `11` goroutines all owned by active test `374765`, `0` races, `1` real R1 failure fixed by `058e1e2b`) prove **cumulative sequential budget exhaustion** under a `12m0s` limit relative to `969` total tests (~49.89m / ~54.23m naive linear projection). Provisional `75m` Normal and `90m` Race ceilings are reasonable initial measurement budgets, not guaranteed durations because `75.9%` (`735/969`) of `./runtime` remains unmeasured.
- **CR19 blocker ([CR19_VALIDATION_BLOCKER_REVIEW.md](CR19_VALIDATION_BLOCKER_REVIEW.md)):** `runtime.TestCR19ScopeClosure_NeonAdversarialProbesRefusedPreEffect` (`runtime/dt04_cr19_safety_scope_closure_test.go:415-512`) uses isolated `t.TempDir()` fixtures and asserts fail-closed pre-effect refusal (`renameCalls == 0`) with zero live exploit primitives, and `0` commits touched CR19 since `a4f2a700`. The omission was purely a procedural keyword misclassification.

---

## 5. Section 8 Finding Classification

| Category | Count | Details |
|---|---:|---|
| **Confirmed production defects** | **0** | None (`RUNTIME-CHECKPOINT-RETENTION-01` cleanly closed in `058e1e2b`). |
| **Regression-test defects** | **0** | None (`5/5` independent faults killed, `4/4` baseline RED reproduced). |
| **Evidence insufficiency** | **3 items** | Unfiltered `./runtime` Normal (`NOT_RUN_HOLD`); unfiltered `./runtime` Race (`NOT_RUN_HOLD`); Full-repo Normal/Race, Hosted CI, Native Linux & Windows (`NOT_RUN`). |
| **Infrastructure limitations** | **1 item** | Historical `12m0s` package budget undersized for `969` sequential `./runtime` tests; `75.9%` of suite unmeasured in `224`/`234`. |
| **Procedural / governance blockers** | **1 item** | Astra agent execution-boundary misclassification excluding `TestCR19ScopeClosure_NeonAdversarialProbesRefusedPreEffect`. |
| **Non-blocking observations (P3)** | **3 items** | `OBS-RT-01`: Pre-existing `host/handlers.go:641` `ActiveHere` check (`id.Status == "running" && ok`).<br>`OBS-RT-02`: Astra preliminary timestamps (`13:40:37Z–13:43:20Z`) preceded `058e1e2b` commit (`13:43:23Z`); closed by Neon post-commit clean-archive verification.<br>`OBS-RT-03`: `runtime/child_stop_checkpoint_test.go` uses `//go:build cgo` (consistent with existing SQLite trigger tests in `runtime/`). |

---

## 6. Thirteen Separate Verdicts

1. **Checkpoint retention remediation:** `PASS_CLOSED`
2. **Runtime lifecycle correctness:** `PASS_VERIFIED`
3. **O07 compatibility:** `PASS_VERIFIED`
4. **Regression test effectiveness:** `PASS_VERIFIED`
5. **Historical Normal timeout causality:** `CUMULATIVE_BUDGET_EXHAUSTION_SUPPORTED`
6. **Historical Race timeout causality:** `CUMULATIVE_BUDGET_EXHAUSTION_SUPPORTED_WITH_HISTORICAL_RETENTION_DEFECT`
7. **CR19 defensive contract:** `INTACT_AND_UNAFFECTED`
8. **CR19 validation blocker:** `PROCEDURAL_EXECUTION_BOUNDARY_MISCLASSIFICATION_NOT_TECHNICAL`
9. **Adjacent regression preservation:** `PASS_TARGETED_VERIFIED`
10. **Full Runtime Normal:** `NOT_RUN_HOLD`
11. **Full Runtime Race:** `NOT_RUN_HOLD`
12. **Evidence integrity:** `PASS_VERIFIED`
13. **Opus escalation necessity:** `NOT_REQUIRED`

**Preserved Unrelated Gates:** `D5_F4_R2: CLOSED_AND_PUBLISHED` (`d7711826`), `Runtime full gate: HOLD (RUNTIME_REGRESSION_UNRESOLVED)`, `HP2: NOT_INTEGRATED` (`604db799`), `Deployment: BLOCKED`, `Main merge and release: NOT_AUTHORIZED`.
