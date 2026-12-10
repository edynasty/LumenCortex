# WP-N2 — Historical Timeout Causality Adjudication

**Reviewer:** Gemini 4 Neon High (`effort: high`)  
**Scope:** Independent forensic analysis of historical timeout logs `224.jsonl` (Normal) and `234.jsonl` (Race), historical retention runs `282-runtime-retention-{baseline,loose-successor}.jsonl`, and candidate `058e1e2b41952e8f30125f30654cc619685c6c09` suite size.

---

## 1. Historical Log Integrity Verified

All four historical `.jsonl` logs archived in `wt/core-runtime-reliability-astra-20261210/bench/evidence/core-runtime-reliability-astra-20261210/historical/` match their sealed D5 continuation SHA-256 digests verbatim:

| File | Bytes | SHA-256 |
|---|---:|---|
| `historical/224.jsonl` | 368,032 | `9578d47c6065402224a4962b4e513e66d047c6bef52821f2f49014bedf0a7e77` |
| `historical/234.jsonl` | 357,956 | `e43c04fccbc87aa0fa19da080389c087d658edbfa3fe08238f88bb705ea7ffb3` |
| `historical/282-runtime-retention-baseline.jsonl` | 1,414 | `0afd296c8222422a3bc0d6fb22ef6319ab4ca33f7b98a9ce0782e1a53d3d7387` |
| `historical/282-runtime-retention-loose-successor.jsonl` | 1,415 | `1128838c0b84685db2f7f1ef153c7300f76bedee3cc997eb513d77bd0dfa18e1` |

---

## 2. Quantitative Timeline Reconstruction (`224.jsonl` & `234.jsonl`)

| Metric | `224.jsonl` (Normal, `-timeout=12m0s`) | `234.jsonl` (Race, `-timeout=12m0s`) |
|---|---:|---:|
| Top-level tests started | 234 | 215 |
| Top-level PASS | 230 | 210 |
| Top-level SKIP | 3 | 3 |
| Top-level FAIL | 0 | **1** (`TestNativeChildRetentionAndLateResumeAfterDeletion`, 2.09s) |
| Active (unterminated) at 12m alarm | `TestT3B_CausalAuthorshipConcurrencyAndIgnoredFilesMatrix` | `TestCognitiveReverificationPreservesOriginalInvalidation` |
| Active test start offset (from first event) | `720.430s` | `719.368s` |
| Active runtime before panic alarm | `0.204s` (total wall `720.635s`) | `1.346s` (total wall `720.713s`) |
| Sum of completed top-level `Elapsed` | `719.750s` | `718.640s` |
| Overlapping top-level tests | `0` | `0` |
| Max inter-test start/finish gap | `0.0112s` (`sum_pos_gaps = 0.0419s`) | `0.0036s` (`sum_pos_gaps = 0.0137s`) |
| Quartile mean durations Q1 / Q2 / Q3 / Q4 (s) | `0.749` / `3.394` / `6.185` / `2.047` | `1.134` / `3.458` / `4.913` / `3.916` |
| Reported Go data races | `0` | `0` |
| Total live goroutines in panic stack dump | **4** | **11** |

### Explicit SKIP inventory in BOTH logs (identical 3 tests, `0s` elapsed)

1. `TestCapabilityExecutionArms` (`capability_experiment_test.go:19: explicit deterministic experiment`)
2. `TestHelperChildRecoveryGrantCrash` (`child_recovery_grant_unix_test.go:33: helper process only`)
3. `TestHelperCognitionPosture` (`cognition_posture_process_test.go:72: cognition posture helper process only`)

These are deterministic opt-in/subprocess-entrypoint tests whose parent processes explicitly `Skip` in default test runs; they consumed ~`0s` and leaked zero subprocesses or goroutines.

### Panic stack dump inspection at deadline

- **`224.jsonl` (4 goroutines total):**
  1. `goroutine 408854 [running]`: Go `testing` alarm handler emitting the stack trace.
  2. `goroutine 1 [chan receive]`: `testing.(*T).Run` waiting for `TestT3B_CausalAuthorshipConcurrencyAndIgnoredFilesMatrix`.
  3. `goroutine 408268 [runnable]`: active `TestT3B...` (`runtime/context_space_t3_test.go:350`) inside `internal/migrate/syncdir_unix.go:14` (`Fsync`) opening its SQLite workspace store after just `0.204s`.
  4. `goroutine 408272 [select]`: `database/sql.OpenDB` `connectionOpener` created by `goroutine 408268`.
  **Finding:** Zero leftover goroutines from the 233 prior tests; zero blocked locks; zero hung child processes.

- **`234.jsonl` (11 goroutines total):**
  1. `goroutine 375195 [running]`: Go `testing` alarm handler.
  2. `goroutine 1 [chan receive]`: `testing.(*T).Run` waiting for `TestCognitiveReverificationPreservesOriginalInvalidation`.
  3. `goroutine 374765 [runnable]`: active test (`runtime/cognitive_reverification_test.go:20`) evaluating inputs (`internal/evaluator/inputs.go:613`, `syscall.syscall`) after `1.346s`.
  4. `goroutines 374801, 374832, 374836, 374838, 374839, 374840, 374850, 375249`: all 8 background/helper goroutines (`sql.DB`, `schedule.Scheduler`, `runtime.diagnostics`, `diag.Open`, 3 `jobs.Manager` workers, and active `os/exec.(*Cmd).Start`) have `created by ... in goroutine 374765`!
  **Finding:** Zero leftover goroutines from any of the 214 prior tests (including the failed `TestNativeChildRetentionAndLateResumeAfterDeletion` at `242.65s`); zero deadlocks; zero data races (`0` `WARNING: DATA RACE`).

---

## 3. Evaluation of All Seven Candidate Timeout Hypotheses

1. **Deadlock:** **REFUTED** for both runs. Zero overlaps, tiny inter-test gaps (`<= 11.2ms`), both final active goroutines were `[runnable]` (`Fsync` and `syscall`) rather than blocked, and neither run left deadlocked worker goroutines.
2. **Resource / goroutine leaks:** **REFUTED** across the executed prefix. All `233` (`224`) and `214` (`234`) completed tests tore down cleanly: `224` had only `4` total goroutines (2 belonging to the test running for 0.2s) and `234` had `11` total goroutines (all 8 owned by active goroutine `374765`).
3. **Child-process teardown failure:** **NOT SUPPORTED** in the observed prefixes. The 3 helper entrypoints skipped in `0s`; Astra additionally measured process groups in targeted T3B and cognitive teardowns with zero residual child processes. (Note: unexecuted tests 235–969 contain `RealProcess`/helper tests not reached in `224`/`234`.)
4. **Cross-test interference / monotonic degradation:** **REFUTED** in the observed prefixes. In `224.jsonl`, per-test quartile mean durations rose in Q3 (`6.185s`, cognition/fable cluster) and dropped sharply back down in Q4 (`2.047s`), disproving cumulative slowdown across tests. In `234.jsonl`, `TestNativeChildRetentionAndLateResumeAfterDeletion` failed with `retained 199 ordinary checkpoints` due to the genuine post-release race fixed in `058e1e2b` (an internal single-test timing race, not cross-test state pollution).
5. **Excessive cumulative test cost:** **CONFIRMED.** Tests execute strictly sequentially (`0` overlaps across `233` and `214` tests) against a static `./runtime` inventory of `966` tests on baseline / `969` tests on `058e1e2b`. A `720s` (`12m`) package budget allows ~`3.08s/test` average only across ~230 tests — making complete execution mathematically impossible within `12m`.
6. **Race instrumentation overhead:** **PRESENT BUT SECONDARY.** Across the `214` paired top-level tests shared by `224.jsonl` and `234.jsonl`, Race total elapsed (`718.64s`) vs Normal elapsed on the identical `214` tests (`696.54s`) yields an aggregate Race/Normal ratio of **`1.032x`**, with per-test median **`1.162x`** and p90 **`2.047x`**. The modest aggregate ratio confirms most runtime tests are dominated by I/O, SQLite transactions, `fsync`, Git CLI subprocesses, and fixed timers rather than CPU-bound Go memory instrumentation — though individual CPU/concurrency-heavy unmeasured tests in positions 235–969 may exhibit larger Race multipliers.
7. **Environment resource limitations:** **CANNOT BE EXCLUDED AS SECONDARY NOISE**, because concurrent host CPU/disk variance explains minor paired timing dispersion, but cumulative suite cost alone fully accounts for `720s` exhaustion in both `224.jsonl` and `234.jsonl`.

---

## 4. Assessment of Provisional Measurement Budgets (`75m` Normal / `90m` Race)

- **Static suite inventory on `058e1e2b`:** `969` top-level `Test*` functions (`966` baseline + `3` new regression tests in `child_stop_checkpoint_test.go`).
- **Observed fraction executed before `12m` timeout:** `24.1%` (`234/969`) in `224.jsonl`, `22.2%` (`215/969`) in `234.jsonl`. Over **75% (`735` tests)** of package `runtime` — including CR19 (`TestCR19*`), `Experience*`, `Execution*`, `Delivery*`, `Hub*`, `MCP*`, `Engine*`, `RealProcess*` — sits alphabetically after `TestCognitive...` / `TestT3B` and was **never reached or measured** in `224.jsonl`/`234.jsonl`.
- **Naive linear extrapolation:**
  - Normal: `(719.75s / 233) * 969 = 2,993.3s ≈ 49.89 min`
  - Race: `(718.64s / 214) * 969 = 3,254.0s ≈ 54.23 min`
- **Verdict on proposed budgets (`75m` Normal / `90m` Race):**
  - Reasonable **initial single-shot measurement ceilings** (`~1.50x` and `~1.66x` headroom over naive linear projections), **NOT guaranteed sufficient durations**.
  - Because `75.9%` of the test suite is unmeasured (and `TestCR19*`, `Experience*`, `Delivery*`, and subprocess fixtures may have a higher per-test mean or Race multiplier than `Q1–Q4` of `224`/`234`), the authorized unfiltered run MUST emit full `-json` output so that if either `75m` or `90m` still exhausts cleanly, actual per-test durations for tests 235–969 immediately drive exact budget adjustment without guesswork.

---

## 5. Independent Verdicts (WP-N2)

- **Historical Normal timeout causality (`224.jsonl`):** `CUMULATIVE_BUDGET_EXHAUSTION_SUPPORTED`
- **Historical Race timeout causality (`234.jsonl`):** `CUMULATIVE_BUDGET_EXHAUSTION_SUPPORTED_WITH_HISTORICAL_RETENTION_DEFECT`
