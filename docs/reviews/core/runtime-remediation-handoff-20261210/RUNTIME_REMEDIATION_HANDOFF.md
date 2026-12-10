# LumenCortex Core 2.0 — Runtime Remediation Handoff

- **Handoff Date:** 2026-12-10
- **Gate Status:** `RUNTIME_REGRESSION_UNRESOLVED` (`runtimeCausality`: `BASELINE_FAILURE_SUPPORTED_BY_EVIDENCE`)
- **Non-Mutation Notice:** Zero Runtime, Session, Migrate, or Evaluator production code changes were authorized or applied during D5_F4_R2 closure or publication. This document hands off the pre-existing Runtime failures as an independent workstream.

---

## 1. Exact Source & Evidence Identities

### Git Source Identities
- **Pre-ENG01–08 Baseline:** `6bdbb4fdafa552aa0b973e593836f8907f95f8ff`
- **ENG01–08 Source Candidate:** `1b43f0fddbd523f3b04af8b571750784263cb7b8` (Tree: `172f628cccc67da22e3aa53d1818a0686de50821`)
- **Three-P2 Production Candidate:** `1d19e3df5edca8848ed7d62f520f52c92b1b14f8` (Tree: `3f79b8947c2be69006ac83fbe52991a2aba4b1ef`)
- **Final Closed D5 Candidate (`cac6b671`):** `cac6b671d12e4ce31c1615b0c560662632e0c0d0` (Tree: `0a0b13ec9619017da4f94e1c250c7ffad964302a`) — zero non-test changes in `runtime/`, `internal/session/`, `internal/migrate/`, `internal/evaluator/` across `6bdbb4fd..cac6b671` (only test additions in `runtime/catalog_eng_remediation_test.go`, SHA-256 `f9241bebf070a1a3171c1fc0652427b661ce87b7f9a2c5908e4e85847507791d`)
- **Astra Final Evidence Child:** `cc7a4c5797a5b865c7b50bf5923e5677d48a2dfb` (Tree: `8afecb07efadd44ca47e541fb24286677a71f35a`)
- **`main` Reference (Untouched):** `955e3f2a5cdd25088c7660c09d31521c3739d421`
- **Frozen HP2-OBS02 Anchor (Untouched / Not Integrated):** `604db79988d06eabe055a69958cd40dfa9d00e5a` (Tree: `fdf71709cc61e1772760ddf23b9df0ed6130bb3c`)

### Exact Runtime / Session File SHA-256 Hashes Verified on `cac6b671`
| File | SHA-256 | Role in Defect / Timeouts |
|---|---|---|
| `runtime/supervisor.go` | `33d1d893a076ee33ad2e5171d3f6247ba640b1092adf4099fe665a2a3f0c489a` | `RunSupervisor` deferred cleanup (`lines 369-404`) |
| `runtime/child_retention_deletion_test.go` | `85b05c17636cf6278418d0f5323d38da0d6174986dd73ddb5b1b01959ce8b52d` | `TestNativeChildRetentionAndLateResumeAfterDeletion` (`lines 19, 130-138`) |
| `internal/session/relations.go` | `b96f14a27662df410020c18d668cde406a4d5c001249373f303569b562b1a833` | `pruneCheckpoints` 200-row rolling SQL prune (`lines 211-235`) |
| `runtime/context_space_t3_test.go` | `724ecba7be88ea56afcf6049e71f2a9199642b76beca7e5810eb43ea4f142b11` | `TestT3B_CausalAuthorshipConcurrencyAndIgnoredFilesMatrix` (`lines 321-357`) |
| `runtime/cognitive_reverification_test.go` | `dca655d6acfad6ba94abfd9e6555fb6c2ee85874300d88e1bd3b216ece875bd2` | `TestCognitiveReverificationPreservesOriginalInvalidation` (`lines 9-55`) |
| `runtime/catalog_eng_remediation_test.go` | `f9241bebf070a1a3171c1fc0652427b661ce87b7f9a2c5908e4e85847507791d` | Preserved D5 regressions (`TestEngRem03FreshEmptyHistoricalImage`, `TestEngRem04RefreshContendedRoot`, `TestEngRem07AuxiliaryWorkspaceIsolation`) |

### Preserved Evidence Artifacts & SHA-256 Checksums
1. **180-entry ENG01–08 Patch Evidence (`manifestSHA256`: `7d7596104f1bec6ab671f399040dbb902b05ceb9776b6a45d145e3a0e239e22c`)** under `wt/core-d5-f4-r2-neon-eng01-08-remediation-20261210-patch/bench/evidence/core-d5-f4-r2-neon-eng01-08-remediation-20261210/`:
   - `raw_logs/224.jsonl`: `9578d47c6065402224a4962b4e513e66d047c6bef52821f2f49014bedf0a7e77` (+ `raw_logs/224.receipt.json`)
   - `raw_logs/234.jsonl`: `e43c04fccbc87aa0fa19da080389c087d658edbfa3fe08238f88bb705ea7ffb3` (+ `raw_logs/234.receipt.json`)
   - `raw_logs/282-runtime-retention-baseline.jsonl`: `0afd296c8222422a3bc0d6fb22ef6319ab4ca33f7b98a9ce0782e1a53d3d7387`
   - `raw_logs/282-runtime-retention-loose-successor.jsonl`: `1128838c0b84685db2f7f1ef153c7300f76bedee3cc997eb513d77bd0dfa18e1`
   - `raw_logs/282-runtime-retention.receipt.json`
2. **Neon ENG01–08 Targeted Review (`manifestSHA256`: `b50f5a77c93141bfaccc1c6a39db58457dbfb53bc2dba01ed1f3f8ce44df4812`)** under `bench/evidence/core-d5-f4-r2-eng01-08-neon-targeted-review-20261210/`:
   - `RUNTIME_CAUSALITY_REVIEW.md`: `66119b47f042ba1e48cb7868875ce228a5c708caa0444a0ba1683bc158a356b9`
   - `raw_logs/17_runtime_log_analysis.log`: `96263218fc0811dbbe839fccf2ea1d42719334a582b9fa6a0911deb4a9a2cd1f`
   - `raw_logs/18_runtime_baseline_witness.log`: `61a8ed8ab009c741d7a55fb668592df0abb4cc51fabee3f8e3bfb3f4f877ed06`
   - `probes_new/runtime__neon_runtime_causality_witness_test.go`: `f3fa2ed12fc64a19a10f5548987ed283b81157253452034765f94b2f6e3f0187`
3. **ENG01–08 Continuation-v2 Attribution (`SHA-256`: `2bd34270dd396ab8365a91d436c8bc0d9751f8bf938850f9edb2c8ea99976575`)**:
   - `bench/evidence/core-d5-f4-r2-neon-eng01-08-remediation-20261210-continuation-v2/RUNTIME_FAILURE_ATTRIBUTION.md`

---

## 2. Known Checkpoint Retention Baseline Defect (`199` Ordinary Checkpoints)

- **Observed failure (`raw_logs/234.jsonl`, elapsed `2.09s`):**
  `TestNativeChildRetentionAndLateResumeAfterDeletion` failed with `child_retention_deletion_test.go:138: after-resume: retained 199 ordinary checkpoints` (expected `200`).
- **Root-cause mechanism in unchanged baseline code:**
  1. `runtime/supervisor.go:374-404` deletes the finished run from `s.runs` (`delete(s.runs, sessionID)` at `L376`, satisfying Opus O07 `ActiveHere==false` at `L369-371`) **before** invoking `testHookBeforeStopCheckpoint()` (`L396-398`), `s.engine.checkpointSubagentStop(opts.parentSessionID, sessionID, runErr)` (`L399`), and `close(run.done)` (`L403`).
  2. `runtime/child_retention_deletion_test.go:130-138` calls `runs.Cancel(child)` (`L130`), polls `waitInactive(t, runs, child)` (`L133`, which inspects `runs.Active(child)` -> `s.runs`), then calls `prune(peer, "after-resume")` (`L138`) to insert `202` rows expecting the latest `200` `"after-resume"` rows to survive.
  3. `internal/session/relations.go:211-235` (`pruneCheckpoints`) enforces `LIMIT 200` **across all checkpoint reasons combined** for `session_id = ?`, exempting only `agent.start`, `agent.admission`, and `child.launch_aborted` (`subagent.stopped` is **not** exempt).
  4. When the child's stop goroutine yields after `delete(s.runs, child)` (`L376`) until `prune(peer, "after-resume")` completes, the delayed `checkpointSubagentStop` appends a `subagent.stopped` checkpoint on `parent` and re-runs `pruneCheckpoints`, evicting one `"after-resume"` row and leaving `199`.
- **Classification:** `BASELINE_FAILURE_SUPPORTED_BY_EVIDENCE`.

---

## 3. Two Unresolved 12-Minute Package Timeout Cases

Neither timeout has been resolved; isolated passes never close the unfiltered `./runtime` gate:

1. **Normal Package Timeout (`raw_logs/224.jsonl`):**
   - Command: `go test -count=1 -json -timeout=12m ./runtime`
   - Result: Exit `1`, binary elapsed `720.634s` (launcher `734.276s`), `1,635` JSONL lines, `234` top-level started, `230` PASS, `3` SKIP, `0` assertion failures.
   - Unfinished at `12m0s` timeout panic (`4` tests): active **`TestT3B_CausalAuthorshipConcurrencyAndIgnoredFilesMatrix`** (`runtime/context_space_t3_test.go:321`, goroutine `408268` runnable + `database/sql.OpenDB`; test creates a git repo, calls `useRuntimeMCP(t, workspace, filepath.Join(workspace, "build", "mcp.secret"))`, `openEngineAt(t, workspace)`, `engine.MCPStart(...)`), plus co-unfinished `TestCapabilityExecutionArms`, `TestHelperChildRecoveryGrantCrash`, `TestHelperCognitionPosture`.
2. **Race Package Timeout (`raw_logs/234.jsonl`):**
   - Command: `go test -race -count=1 -json -timeout=12m ./runtime`
   - Result: Exit `1`, binary elapsed `720.708s` (`720.707s` in JSONL), `1,583` JSONL lines, `215` top-level started, `210` PASS, `3` SKIP, `1` assertion failure (`TestNativeChildRetentionAndLateResumeAfterDeletion` at `2.09s`), `0` `WARNING: DATA RACE`.
   - Unfinished at `12m0s` timeout panic (`4` tests): active **`TestCognitiveReverificationPreservesOriginalInvalidation`** (`runtime/cognitive_reverification_test.go:9`, goroutines active across `internal/jobs.(*Manager).Start`, `internal/diag.Open`, `internal/schedule.(*Scheduler).Start`, `os/exec.(*Cmd).Start`, `runtime.(*Engine).startDiagnosticsBridge`), plus co-unfinished `TestCapabilityExecutionArms`, `TestHelperChildRecoveryGrantCrash`, `TestHelperCognitionPosture`.
- Note: In `224` and `234`, `224` hit `12m` with `0` assertions failed, and in `234` the `199` checkpoint assertion failed at `2.09s` independently of the remaining `~718s` leading to timeout. All three added D5 Runtime regressions (`TestEngRem03/04/07`) passed in both historical runs.

---

## 4. Existing Reproduction Evidence

- **Deterministic Baseline Witness (`18_runtime_baseline_witness.log`, `runtime__neon_runtime_causality_witness_test.go`):** Uses existing `testHookBeforeStopCheckpoint` in `TestNeonRuntimeCausalityWitness_AfterResume199` to hold `checkpointSubagentStop` until `peer.store.AppendCheckpoint(..., "after-resume", ...)` inserts `202` rows, then releases and verifies exact eviction to `199`:
  - Untouched baseline `6bdbb4fd` (`-race`): `PASS` (`0.80s`, `BASELINE_WITNESS_EXIT=0` — reproduces `199` deterministically).
  - Successor `1b43f0fd` (`-race`): `PASS` (`0.77s`, `SUCCESSOR_WITNESS_EXIT=0` — reproduces `199` deterministically).
- **Non-reproducing isolated runs (timing-sensitive):**
  - `282-runtime-retention-baseline.jsonl` (`20.219s`, exit `0`) & `282-runtime-retention-loose-successor.jsonl` (`4.493s`, exit `0`).
  - Neon unmodified `TestNativeChildRetentionAndLateResumeAfterDeletion -race -count=3`: `3/3 PASS` on `6bdbb4fd` (`4.835s`) and `3/3 PASS` on `1b43f0fd` (`5.042s`).
  - These confirm timing skew hides the bug in isolated runs; neither cancels `234.jsonl`.

---

## 5. Required Investigations & Regression Tests

1. **Checkpoint Ordering / Retention Fix & Permanent Regression Suite:**
   - Decide between (a) explicit ordering/join semantics for `subagent.stopped` parent checkpoint visibility (while **preserving** Opus O07 at `runtime/supervisor.go:369-371` so `ActiveHere==false` allows immediate workflow gate / successor `Start` without spurious `RUN_HELD`), and/or (b) `pruneCheckpoints` retention / reason isolation in `internal/session/relations.go` so an interleaved `subagent.stopped` checkpoint cannot silently reduce another test/reason rolling window below expected bounds, and/or waiting on stop-checkpoint quiescence in retention tests if contractually intentional.
   - Promote deterministic barrier coverage (matching `TestNeonRuntimeCausalityWitness_AfterResume199`) into permanent Normal & `-race` tests verifying both Opus O07 (`ActiveHere==false` before slow checkpoint if required) and no `after-resume` eviction down to `199`.
   - Re-verify unmodified `TestNativeChildRetentionAndLateResumeAfterDeletion` (`-race -count=10`) plus Opus O07 tests.
2. **Normal (`224`) & Race (`234`) 12-Minute Timeout Diagnosis & Resolution:**
   - Profile per-test wall-clock durations across all `967` top-level `./runtime` tests in both Normal and `-race` modes (`-json`) to separate total suite budget exhaustion (`>234` of `967` tests completed in 12m under loaded/full-package execution) from concrete hangs, lock contention, or teardown leaks.
   - Audit `TestT3B_CausalAuthorshipConcurrencyAndIgnoredFilesMatrix` (`database/sql` / Git / `engine.MCPStart` teardown under concurrency) and `TestCognitiveReverificationPreservesOriginalInvalidation` (`os/exec`, `jobs.Manager`, `diag.Open`, `schedule.Scheduler`, `startDiagnosticsBridge` lifecycle/teardown).
   - Investigate why `TestCapabilityExecutionArms`, `TestHelperChildRecoveryGrantCrash`, and `TestHelperCognitionPosture` remained unfinished at timeout in both `224.jsonl` and `234.jsonl` (parallel subtests / helper subprocesses / outer waiter).
   - Fix root causes (without weakening assertions, skipping tests, or masking failures), and close `RUNTIME_REGRESSION_UNRESOLVED` only upon full unfiltered `go test -count=1 ./runtime` and `go test -race -count=1 ./runtime` passing with `0` failures, `0` timeouts, and `0` data races.

---

## 6. Dependencies on HP2 & Final Integration

- **Preservation across Runtime work:** Keep Runtime changes isolated to Runtime/Session lifecycle and timeout/test stabilization; preserve D5 Config/MCP catalog authority invariants and `TestEngRem03FreshEmptyHistoricalImage`, `TestEngRem04RefreshContendedRoot`, `TestEngRem07AuxiliaryWorkspaceIsolation`.
- **HP2 Integration Dependency (`HP2_NOT_INTEGRATED`):**
  - Frozen HP2-OBS02 anchor commit `604db79988d06eabe055a69958cd40dfa9d00e5a` has **not** yet been integrated with D5 (`ba5e8ca2`/`cac6b671`).
  - Prior merge-tree analysis (`bench/evidence/core-d5-unified-authority-20261208/HP2_INTEGRATION_HANDOFF.md`) and v2.1 design review (`bench/evidence/core-d5-f4-r2-revised-neon-review-v2.1-20261209/HP2_COMPATIBILITY_REVIEW.md`) establish a single overlapping production file (`internal/mcp/registry.go`: `PrepareReloadScope` / `PrepareReloadScopeForCommand` and `Close` release cleanup) plus daemon cutover alignment (`internal/daemon/daemon.go` `GlobalEffect.verifyCleanup` deduplication per Engine target, `handleMCPConfigUpdate` error/retry handling with six-outcome save semantics, and strict disjointness so Catalog persistence errors never create false HP2 `cleanup_pending`).
  - Authorized HP2 + D5 integration requires running combined schedules `X1`–`X3` and Normal + `-race` suites across `internal/mcp`, `internal/daemon`, `host`, `internal/toolset`, and `runtime`.
- **Sequencing to Release / Deployment Admission (`D5_F4_R2_DEPLOYMENT_ADMISSION_BLOCKED`):**
  1. Resolve `RUNTIME_REGRESSION_UNRESOLVED` (checkpoint race + unfiltered Normal/Race `./runtime` pass).
  2. Perform separately authorized D5 + HP2 combined integration and pass combined Normal/`-race` verification.
  3. Execute unexecuted global gates on the final combined SHA: `Full Repository Normal/Race`, `Hosted CI`, `Native Linux`, and `Native Windows` before lifting `D5_F4_R2_DEPLOYMENT_ADMISSION_BLOCKED` or considering `main` merge or release.
