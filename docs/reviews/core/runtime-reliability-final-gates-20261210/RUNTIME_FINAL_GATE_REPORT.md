# LumenCortex Core — Complete Unfiltered Runtime Gates Report

**Executor:** Gemini 4 Neon High (`effort: high`)  
**Planner & Acceptance Authority:** GPT-6.2 Sol  
**Targeted Independent Review Basis:** `CORE_RUNTIME_NEON_TARGETED_INDEPENDENT_PASS` (manifest `3e7146af73be7096a079a8a0174c78a2403b6f3832169cb29b73f0777696c1fa`)  
**Runtime Darwin Gate Closure:** **BOTH COMPLETE UNFILTERED GATES PASSED (`058e1e2b41952e8f30125f30654cc619685c6c09`)**

---

## 1. Immutable Source & Pre-Existing Evidence Identities

- **Branch:** `fix/core-runtime-reliability-astra-20261210`
- **Production Source Commit (unchanged):** `058e1e2b41952e8f30125f30654cc619685c6c09`
- **Production Source Tree:** `6832c9749dfe884750802074cc08fbb92be0c06e`
- **D5 Published Baseline (parent):** `d7711826c91ff487d1f6d6e4ca9d99aecf95159b`
- **Astra Evidence Commit:** `3f4452438f36ad5f45aaa624b7c7687b98400da5` (`80/80` `SHA256SUMS` = `d94aae2c2d2c47fd4a23557401a6c8c46d95c3e613e5541d6663b53d35bebe3a`)
- **HP2 Integration Anchor:** `604db79988d06eabe055a69958cd40dfa9d00e5a` (`NOT_INTEGRATED`)
- **Main Branch (`LumenCortex-Core`):** `955e3f2a5cdd25088c7660c09d31521c3739d421` (`Main merge and release: NOT_AUTHORIZED`)
- **Isolated Execution Environment:** Clean `git archive` export of `058e1e2b` in `/tmp/lc-neon-rt-final-058e1e2b` (`go1.26.5 darwin/arm64`, `CGO_ENABLED=1`, `macOS-27.0.1-arm64-arm-64bit`, `ulimit -n 1048575`), deleted cleanly after Race completion with `0` stray processes.

---

## 2. Sequential Unfiltered Gate Results

| Gate | Command | Start -> End (UTC) | Package Elapsed | Wall Time | Exit Code | Inventory Executed | Outcomes (`PASS` / `FAIL` / `SKIP`) | Subtests (`PASS` / `FAIL` / `SKIP`) | `WARNING: DATA RACE` |
|---|---|---|---:|---:|---:|---:|---|---|---:|
| **Full Runtime Normal** | `CGO_ENABLED=1 go test -json -count=1 -timeout=75m ./runtime` | `2026-12-10T15:02:47Z` -> `15:19:40Z` | `1011.93s` (~`16m52s`) | `1013.029s` | `0` | `969 / 969` | `942` / `0` / `27` | `551` / `0` / `0` | `0` |
| **Full Runtime Race** | `CGO_ENABLED=1 go test -json -race -count=1 -timeout=90m ./runtime` | `2026-12-10T15:20:01Z` -> `15:45:55Z` | `1539.131s` (~`25m39s`) | `1554.514s` | `0` | `969 / 969` | `942` / `0` / `27` | `551` / `0` / `0` | `0` |

### Paired Normal vs Race Runtime Characteristics
- Across all `942` passing top-level tests: Normal sum `1,010.28s`, Race sum `1,535.42s`, aggregate Race/Normal ratio `1.520x`, median `1.419x`, p90 `2.099x`.
- Both modes finished well inside the `75m` and `90m` provisional budgets because tests `235..969` averaged much shorter per-test durations than the heavy cognition cluster sampled in historical `224.jsonl`/`234.jsonl`.
- Both stderr logs (`01_runtime_full_normal.stderr.txt`, `02_runtime_full_race.stderr.txt`) were `0` bytes with `0` non-JSON lines.

---

## 3. Focused Verification of Remediation & CR19 Gate Blocker

| Top-Level Test | Normal Status / Elapsed | Race Status / Elapsed |
|---|---:|---:|
| `TestCR19ScopeClosure_NeonAdversarialProbesRefusedPreEffect` | `pass` (`1.84s`) | `pass` (`2.20s`) |
| `  /P1_no_rollback_kidnap_of_third_object` | `pass` (`0.61s`) | `pass` (`0.74s`) |
| `  /P2_no_cross_workspace_stranding` | `pass` (`0.62s`) | `pass` (`0.74s`) |
| `  /P3_P4_no_stale_path_or_vault_reentry_on_explicit_restore` | `pass` (`0.61s`) | `pass` (`0.72s`) |
| All `71` `TestCR19*` top-level tests | `71/71 pass` | `71/71 pass` |
| `TestNativeChildRetentionAndLateResumeAfterDeletion` | `pass` (`0.71s`) | `pass` (`0.99s`) |
| `TestChildStopCheckpointOwnershipBoundary` | `pass` (`0.31s`) | `pass` (`0.38s`) |
| `TestChildStopCheckpointAfterRelease` | `pass` (`0.57s`) | `pass` (`0.78s`) |
| `TestChildStopCheckpointPersistenceFailure` | `pass` (`0.33s`) | `pass` (`0.40s`) |

---

## 4. Test Inventory & Legitimate Skip Reconciliation (`27 / 969`)

Static `go test ./runtime -list '^Test'` recorded `969` top-level tests (`raw_logs/00_static_inventory.txt`, SHA-256 `13771e921b0defc2115bec897e5055c219ade6e948ce7d7e52108322696cf8f0`). All `969` produced terminal outcomes in both Normal and Race (`missing=[]`, `unexpected=[]`), with identical `27` legitimate skips in both modes:

- **Subprocess helper entrypoints (14 tests, `helper process only` / child body):** `TestFakeDAPAdapterHelper`, `TestHelperChildRecoveryGrantCrash`, `TestHelperCognitionPosture`, `TestHelperCrashAfterATool`, `TestHelperCrashAtRequestPoint`, `TestHelperCrashAtToolPoint`, `TestHelperCrossProcess`, `TestHelperE1JobEngine`, `TestHelperHoldRun`, `TestHelperKillDuringDeletion`, `TestHelperNativeChildRecoveryOwner`, `TestHelperOpenWorkspace`, `TestHelperPausedEffectInspection`, `TestHelperRuntimeMCPServer`, `TestP2OpusF01EngineCloseSlowReaderChild` — wait: that's **15** subprocess helper/child entrypoints (`TestP2OpusF01EngineCloseSlowReaderChild` + 13 `TestHelper*` + `TestFakeDAPAdapterHelper`).
- **Environment/external-runtime gated tests (10 tests):** Real LLDB (`TestAgentLoopDebugsRealLLDB`, `TestDebugEngineRealGrantRevocationAndDurableEvents`, `TestDebugEngineRealPreparedAttach`, `TestRealLLDBAdapterCrashIsLost`, `TestRealLLDBExceptionStopCarriesInfo` — `LC_TEST_LLDB`); Real Delve (`TestAgentLoopDebugsRealDelve`, `TestDelveExceptionStop` — `LC_TEST_DELVE`); Python shared-kernel / scientific runtime (`TestAgentScientificWorkflowPassesIndependentCheckAfterLanguageRoundTrip`, `TestFailedChildStartRevokesTheSharedKernelGrant`, `TestScenarioCExecutionChildSharedKernelAndReview` — `LCX_TEST_PYTHON`).
- **Opt-in deterministic / perf baseline gates (2 tests):** `TestCapabilityExecutionArms` (`explicit deterministic experiment`) and `TestT1PerfBaseline` (`LCX_T1_PERF=1`).
- *(15 + 10 + 2 = 27 exact total legitimate skips, `0` mandatory tests omitted.)*

---

## 5. Raw Artifacts & Checksums

| File | Bytes | SHA-256 |
|---|---:|---|
| `raw_logs/00_static_inventory.txt` | `44,588` | `13771e921b0defc2115bec897e5055c219ade6e948ce7d7e52108322696cf8f0` |
| `raw_logs/01_runtime_full_normal.jsonl` | `1,415,899` | `6c19a3eaeeb4d6332c553938a62aa1ac8f41b595d86a9f10ca235d74ca4cc637` |
| `raw_logs/01_runtime_full_normal.meta.json` | `567` | `6061181cb0188603e96f951c81eaebc0462284102e1c0eeee15e7a36fa676044` |
| `raw_logs/01_runtime_full_normal.stderr.txt` | `0` | `e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855` |
| `raw_logs/02_runtime_full_race.jsonl` | `1,415,914` | `09be9737f31b2cae4a1fb5a4dcaa7c1fa7366eab58690590ebe161eadf4c31c4` |
| `raw_logs/02_runtime_full_race.meta.json` | `571` | `b1c10fc3a348c7534a80bdc37ad26d4c616137cb9141a09cc2a1c0a82ad4c4d3` |
| `raw_logs/02_runtime_full_race.stderr.txt` | `0` | `e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855` |

---

## 6. Remaining Gates & HP2 Integration Readiness

- **Closed on `058e1e2b` (Darwin arm64):** Targeted independent Runtime review (`CORE_RUNTIME_NEON_TARGETED_INDEPENDENT_PASS`), full unfiltered `./runtime` Normal (`PASS`), full unfiltered `./runtime` Race (`PASS`), closing `RUNTIME_REGRESSION_UNRESOLVED`.
- **HP2 integration readiness:** The Runtime reliability prerequisite on Darwin is **READY / CLOSED** on `058e1e2b`; HP2 integration itself remains `NOT_INTEGRATED` (`604db79988d06eabe055a69958cd40dfa9d00e5a` untouched) and awaits explicit Sol/Owner authorization.
- **Preserved unrun/blocked gates:** `D5_F4_R2: CLOSED_AND_PUBLISHED` (`d7711826`), Full-repository Normal/Race (`NOT_RUN`), Hosted CI (`NOT_RUN`), Native Linux (`NOT_RUN`), Native Windows (`NOT_RUN`), Deployment admission (`BLOCKED`), Main merge (`NOT_AUTHORIZED`), Release (`NOT_AUTHORIZED`).
