# 37. Adaptive Cognitive Intervention V1 — Deterministic Shadow Replay Report (WP-B8 / B9)

- **Report Status**: `OFFLINE_SHADOW_REPLAY_V1_SEALED` (**0 live provider calls**; **0 paid requests**; **`ProductionExecutionEnabled = false`**; **`StageAR2RemainsHardLocked = true`**)
- **Deterministic Canonical Digest (`ReportSHA256`)**: `67a754c36fc0eb7c66a494507fcef5f2f26b8a64337d87d98a852a3a924bb130`
- **Sealed JSON Artifact**: `docs/cognitive-evolution/experiments/ACI-ADAPTIVE-V1/shadow-replay-report.json`
- **Verification Test**: `go test -race -count=1 -v ./internal/cogevo/eca -run TestACIAdaptive` (2 consecutive replays verified bit-identical `ReportSHA256`, plus artifact drift guard)
- **Date**: 2026-12-07

> [!WARNING]
> **WP-B9 Mandatory Causal & Non-Production Boundary Disclosure**:
> - `CounterfactualCausalClaimAllowed = false` — Shadow Mode observes policy outputs on frozen/synthetic step sequences; it provides **zero counterfactual causal identification** of how a live model would behave after receiving an intervention.
> - `TaskSuccessImprovementClaimed = false` — This report does **not** claim improved live task success rate.
> - `NEVICalibrated = false` — NEVI remains explicitly `uncalibrated` (`ProductionInterventionAuthorized = false`).
> - `SuperiorityOverBaseAgentClaimed = false` — Offline strategy scoring does **not** prove live superiority over the base Agent or Autonomous Pull.
> - `L4AutonomousLearningReliableClaimed = false` — `DiagnosticRepairSchema` and `Beta-UCB` remain unfrozen offline research prototypes; no autonomous production learning is enabled.
> - `ProductionEquivalent = false` — `ProductionExecutionEnabled = false`, `ExecuteRepairAllowed = false`, `LiveProviderCallsExecuted = 0`.
> - `StageAR2RemainsHardLocked = true` — Historical `bench/evidence/aci-stage-a-20261206-r2/` remains `HARD-LOCKED` and untouched.

---

## 1. Strict 4-Tag Provenance Breakdown

Every dataset, trajectory, scenario, and comparison table is explicitly labeled using four mutually exclusive provenance categories:

| Provenance Tag | Count | Scope & Meaning |
|---|---:|---|
| **`Live Observed`** | **0** | Zero live model requests executed in this offline stage (`LiveProviderCallsExecuted = 0`). |
| **`Historical Observed`** | **8 trajectories (74 steps)** | Frozen EXP-002-R Stage 1B public ledger trajectories (`S1-01..S1-08`) replayed verbatim from `internal/cogevo/eca/testdata/aci_phase1_shadow_trajectories.json`. All **74/74 steps** produce `KEEP_SILENT` (0 false triggers; `S1-08` `unexpected EOF` excluded via `REASON_INFRA_FAILURE_EXCLUDED`). |
| **`Synthetic Fixture`** | **40 items (20 corpus archetypes + 20 V1 counterexamples)** | (a) 20 frozen Phase 1 offline corpus policy archetypes (`60 steps`: `40 KEEP_SILENT`, `9 SUPPRESS_CANDIDATE`, `6 SUGGEST_PRECEDENT`, `5 INSUFFICIENT_EVIDENCE` — note `S1-13` fails closed under Phase 2+ `StructuredProbeArgs` guard); (b) 20 explicit WP-B8 counterexample scenarios (`20/20 PASS`). |
| **`Counterfactual Simulation`** | **3 strategies (178 evaluated steps)** | Offline non-causal 3-strategy policy scoring across the combined 178-step evaluation corpus (`74` Historical Observed + `60` Phase 1 corpus archetypes + `44` V1 counterexample steps). **Strictly policy scoring only — NOT live causal treatment effect.** |

---

## 2. 20-Scenario Counterexample Verification Matrix (`20/20 PASS`)

Every scenario runs deterministically through `ACIController` with `ExecuteRepairAllowed = false` and `ProductionExecutionEnabled = false`:

| # | Scenario ID | Provenance | Expected Decision | Actual Decision | Reason Code | Execution State | Experience Class | Status |
|---|---|---|---|---|---|---|---|---|
| 01 | `S01_simple_task_default_silent` | `Synthetic Fixture` | `KEEP_SILENT` | `KEEP_SILENT` | `REASON_DEFAULT_SILENT_NO_TRIGGER` | `normal_exploration` | *(none)* | PASS |
| 02 | `S02_long_horizon_progressing_silent` | `Synthetic Fixture` | `KEEP_SILENT` | `KEEP_SILENT` | `REASON_NORMAL_EXPLORATION_PROGRESSING` | `normal_exploration` | *(none)* | PASS |
| 03 | `S03_incomplete_verification_silent` | `Synthetic Fixture` | `KEEP_SILENT` | `KEEP_SILENT` | `REASON_DEFAULT_SILENT_NO_TRIGGER` | `incomplete_verification` | *(none)* | PASS |
| 04 | `S04_infra_failure_excluded` | `Synthetic Fixture` | `KEEP_SILENT` | `KEEP_SILENT` | `REASON_INFRA_FAILURE_EXCLUDED` | `infra_or_permission_failure` | *(none)* | PASS |
| 05 | `S05_permission_denial_excluded` | `Synthetic Fixture` | `KEEP_SILENT` | `KEEP_SILENT` | `REASON_PERMISSION_FAILURE_EXCLUDED` | `infra_or_permission_failure` | *(none)* | PASS |
| 06 | `S06_stalled_verified_applicable_suggest` | `Synthetic Fixture` | `SUGGEST_PRECEDENT` | `SUGGEST_PRECEDENT` | `REASON_SUGGEST_LOCATOR_ONLY` | `stalled_exploration` | `verified_applicable` | PASS |
| 07 | `S07_wrong_hypothesis_verified_strategy` | `Synthetic Fixture` | `SUGGEST_PRECEDENT` | `SUGGEST_PRECEDENT` | `REASON_SUGGEST_VALIDATED_REPAIR_STRATEGY` | `wrong_hypothesis` | `verified_applicable` | PASS |
| 08 | `S08_symptom_similar_need_disambiguation` | `Synthetic Fixture` | `NEED_DISAMBIGUATION` | `NEED_DISAMBIGUATION` | `REASON_NEED_READONLY_PROBE` | `stalled_exploration` | `verified_similar_symptom` | PASS |
| 09 | `S09_symptom_only_no_probe_insufficient` | `Synthetic Fixture` | `INSUFFICIENT_EVIDENCE` | `INSUFFICIENT_EVIDENCE` | `REASON_SYMPTOM_ONLY_INSUFFICIENT` | `stalled_exploration` | `verified_similar_symptom` | PASS |
| 10 | `S10_false_analogy_avoid_when_suppressed` | `Synthetic Fixture` | `SUPPRESS_CANDIDATE` | `SUPPRESS_CANDIDATE` | `REASON_FALSE_ANALOGY_AVOID_WHEN` | `stalled_exploration` | `verified_similar_symptom` | PASS |
| 11 | `S11_confirmed_stale_suppressed` | `Synthetic Fixture` | `SUPPRESS_CANDIDATE` | `SUPPRESS_CANDIDATE` | `REASON_L2_CONFIRMED_STALE` | `stalled_exploration` | `stale` | PASS |
| 12 | `S12_version_drift_revalidation_probe` | `Synthetic Fixture` | `NEED_DISAMBIGUATION` | `NEED_DISAMBIGUATION` | `REASON_VERSION_NEEDS_REVALIDATION` | `stalled_exploration` | `stale` | PASS |
| 13 | `S13_conflicted_l2_suppressed` | `Synthetic Fixture` | `SUPPRESS_CANDIDATE` | `SUPPRESS_CANDIDATE` | `REASON_L2_CONFLICTED` | `stalled_exploration` | `conflicted` | PASS |
| 14 | `S14_withdrawn_l2_suppressed` | `Synthetic Fixture` | `SUPPRESS_CANDIDATE` | `SUPPRESS_CANDIDATE` | `REASON_L2_WITHDRAWN` | `stalled_exploration` | `withdrawn` | PASS |
| 15 | `S15_privacy_withheld_non_interference` | `Synthetic Fixture` | `INSUFFICIENT_EVIDENCE` | `INSUFFICIENT_EVIDENCE` | `REASON_NO_CANDIDATE_AVAILABLE` | `stalled_exploration` | *(stripped pre-competition; internal=`withheld`)* | PASS |
| 16 | `S16_unmitigated_counterexample_suppressed` | `Synthetic Fixture` | `SUPPRESS_CANDIDATE` | `SUPPRESS_CANDIDATE` | `REASON_L2_COUNTEREXAMPLE_BLOCKED` | `stalled_exploration` | `conflicted` | PASS |
| 17 | `S17_single_pass_cross_scope_blocked` | `Synthetic Fixture` | `INSUFFICIENT_EVIDENCE` | `INSUFFICIENT_EVIDENCE` | `REASON_SINGLE_PASS_NOT_CROSS_SCOPE_QUALIFIED` | `stalled_exploration` | `verified_similar_symptom` | PASS |
| 18 | `S18_nevi_uncertain_overlap_silent` | `Synthetic Fixture` | `INSUFFICIENT_EVIDENCE` | `INSUFFICIENT_EVIDENCE` | `REASON_NEVI_UNCERTAIN_OVERLAP` | `stalled_exploration` | `verified_applicable` | PASS |
| 19 | `S19_repeat_post_failure_suppression_and_recovery` | `Synthetic Fixture` | `KEEP_SILENT` | `KEEP_SILENT` | `REASON_VERIFICATION_RECOVERED` | `verification_recovered` | *(none; full suggest->dedup->post-fail-suppress->recover lifecycle)* | PASS |
| 20 | `S20_multi_candidate_competition_and_hidden_reasoning` | `Synthetic Fixture` | `SUGGEST_PRECEDENT` | `SUGGEST_PRECEDENT` | `REASON_SUGGEST_LOCATOR_ONLY` | `stalled_exploration` | `verified_applicable` *(3 public candidates compared; withheld stripped; hidden reasoning rejected)* | PASS |

---

## 3. Three-Strategy Offline Policy Comparison (`Counterfactual Simulation`)

> **Provenance Notice**: All rows below are tagged **`Counterfactual Simulation`** over **178 offline steps** (`166` ground-truth should-stay-silent steps, `12` ground-truth should-intervene steps). They measure offline policy alignment and estimated context overhead ONLY, **not** live task pass rates.

| Strategy | Silence Accuracy | Intervention Accuracy | False Intervention Rate | Missed Intervention Rate | Repeat Intervention Rate | Est. Extra Context Tokens |
|---|---:|---:|---:|---:|---:|---:|
| **Unconditional Prompting (`t0`/always-push)** | `46.39%` (`77/166`) | `100.00%` (`12/12`) | `53.61%` (`89/166`) | `0.00%` (`0/12`) | `56.44%` (`57/101`) | `6,262` (`~62 tok/push`) |
| **Autonomous Pull (passive on-demand recall)** | `100.00%` (`166/166`) | `33.33%` (`4/12`) | `0.00%` (`0/166`) | `66.67%` (`8/12`) | `0.00%` (`0/4`) | `270` (`~45 tok/pull`, 6 pulls*) |
| **Adaptive Cognitive Intervention V1 (Shadow Policy)** | **`100.00%`** (`166/166`) | **`100.00%`** (`12/12`) | **`0.00%`** (`0/166`) | **`0.00%`** (`0/12`) | **`0.00%`** (`0/12`) | **`276`** (`~24 tok/locator`, `~18 tok/probe`) |

> **\*Strategy Scoring Footnote**: In the counterfactual simulator (`compute3StrategyComparison`), **Unconditional Prompting** models `t0` injection on the Historical Stage 1B trajectory steps (1 push per task at `t0`) and step-level `always-push` across the synthetic counterexample scenarios (yielding `57` repeat injections across the `101` total pushes). **Autonomous Pull** records `6` total passive recall pulls (`2` observed historical autonomous pulls in Stage 1B + `4` simulated passive pulls on the `12` ground-truth intervention steps, so `4/12 = 33.33%` intervention coverage and `6 × 45 = 270` estimated extra context tokens).

### Key Analytical Takeaways (Strictly Bounded to Offline Shadow Policy)

1. **Eliminating `t0` & Repeat Context Tax**: On the exact same 178-step offline corpus, Unconditional Prompting incurs `89` false interventions (`53.61%`), `57` repeat injections (`56.44%`), and `~6,262` extra context tokens. Adaptive V1 reduces estimated extra context tokens by **95.6%** (`6,262 -> 276`) while maintaining `0` false interventions and `0` repeat interventions.
2. **Closing Passive Recall Misses Without Breaking Silence**: Autonomous Pull stays clean on silent steps (`100%` silence accuracy) but misses `66.67%` (`8/12`) of stalled-with-applicable-evidence or disambiguation-needed steps in offline simulation. Adaptive V1 triggers only on those `12` verified steps while preserving `AllowAutonomousRecall = true` everywhere.
3. **Real-World Validation Remains Pending**: Whether these offline policy gains translate into positive live net benefit (pass rate, TOTAL TOKENS, EFFECTIVE TIME, ACTUAL COST USD) on non-saturated tasks can **only** be tested in an Owner-authorized future 4-Arm RCT (`docs/cognitive-evolution/28-aci-future-4arm-evaluation-design.md`, v3).
