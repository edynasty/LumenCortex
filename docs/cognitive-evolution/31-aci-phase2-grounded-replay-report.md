# 31 · ACI Phase 2 Grounded Offline Replay & Verification Report

- **Status**: `ACI_PHASE2_OFFLINE_PIPELINE_READY` (pending final dual independent audit PASS on `research/cognitive-aci-phase2`)
- **Frozen Phase 1 Baseline**: `ACI_PHASE1_ACCEPTED_WITH_KNOWN_P2` (`0167e75db707acaf997e6cc1df79a12b1fb24d69`, untouched on `origin/research/cognitive-aci-phase1`)
- **Phase 2 Branch / Worktree**: `research/cognitive-aci-phase2` (`wt/cognitive-aci-phase2`)
- **Design Contract**: [`30-aci-phase2-grounded-pipeline-design.md`](./30-aci-phase2-grounded-pipeline-design.md)
- **Future 4-Arm Causal Protocol**: [`28-aci-future-4arm-evaluation-design.md`](./28-aci-future-4arm-evaluation-design.md)
- **Frozen Phase 1 Archive (Untouched)**: [`29-aci-phase1-shadow-replay-report.md`](./29-aci-phase1-shadow-replay-report.md) & `internal/cogevo/eca/testdata/aci_phase1_shadow_trajectories.json`
- **Paid LLM / Live Provider Calls**: `0` (strictly offline: `env -u SUB2API_API_KEY GOPROXY=off GOSUMDB=off CGO_ENABLED=1`)

---

## 1. Epistemic Honesty & Non-Production Declaration

This report validates an **offline, grounded cognitive decision pipeline** built over real Core SQLite storage and existing ECA L1/L2/L3/L4 modules. It **does NOT** claim production readiness, live LLM task-success improvement, or calibrated NEVI decision gain.

| Invariant / Claim Boundary | Value | Evidence |
| --- | --- | --- |
| `LiveModelExecuted` | `false` | `env -u SUB2API_API_KEY`; zero network/provider calls |
| `ProductionBenefitProven` | `false` | Offline replay & controlled SQLite integration only |
| `NEVICalibrated` | `false` | `NEVIModeUncalibratedReal` returns `UnknownIncrementalValue`; research mode strictly marks `Calibrated=false` |
| `ExecuteRepairAllowed` | `false` | Shadow Mode only (`ACI` never executes tools or mutates files) |
| `AllowAutonomousRecall` | `true` | `ACI` never suppresses agent's own recall/search |
| `EngineID10Wired` | `false` | Production Core execution paths (`internal/agent`, `internal/toolset`, `internal/session`, `internal/knowledge`, `internal/provider`), Desktop, and Provider have **0 edits** |
| Pre-production Blockers Lifted | **NONE** | `IDEP-P5-1..6`, `CE-11`, `COG-EXPERIENCE-STEP-DEADLOCK`, `EngineID10Wired == false` remain preserved |

---

## 2. Explicit 4-Tier Evidence Separation

Per ACI-P2-04, replay evidence is strictly partitioned by provenance tier. Synthetic or controlled fixtures are never conflated with real live sessions, and Phase 1 historical archives are never overwritten.

| Tier | Source | Scope | Paid Calls | Purpose |
| --- | --- | --- | --- | --- |
| **Tier A — Real Event Replay** | Local `.lumencortex/lumencortex.db` (read-only immutable SQLite) + Historical Stage 1B audit | 20 real local sessions / 5,855 messages / 2,374 assistant steps (anonymized aggregates only) | `0` | Verify read-only SQLite ingestion, missing-evidence `UNKNOWN` honesty, fail-closed behavior on sparse real logs |
| **Tier B — Controlled E2E Integration** | Real Core `session.Store` SQLite DBs created per scenario (`TestACIPhase2_03_GroundedPipeline15Scenarios`) | 15 reproducible scenarios / 47 grounded steps through real `SQLite -> Adapter -> L3 -> L1 -> L2 -> L4 -> NEVI -> ACI` | `0` | Prove end-to-end grounded wiring, multi-candidate competition, L2 drift/conflict, privacy non-interference, determinism |
| **Tier C — Frozen Phase 1 Archive Parity** | Untouched `testdata/aci_phase1_shadow_trajectories.json` (`TestACIPhase1_13`) | 28 trajectories / 134 steps | `0` | Preserve Phase 1 archive verbatim and quantify the exact 1-step delta from closing Sol's structural P2 |
| **Tier D — Unit & Boundary Tests** | `TestACIPhase2_01`, `TestACIPhase2_02`, Phase 1 unit tests | StructuredProbeArgs validation, legacy migration, causal adapter boundaries, tamper rejection | `0` | Prove closure of Sol's structural P2 and adapter causal invariants |

---

## 3. Tier A — Real Event Replay Audit (Anonymized Aggregates Only)

### 3.1 Real Local Core SQLite DB (`.lumencortex/lumencortex.db`)

Executed by `TestACIPhase2_04_RealLocalWorkspaceDBReadOnlyAudit` using `LoadPublicSessionRecordsFromSQLite(dbPath, /*immutable=*/true)` under `NEVIModeUncalibratedReal` (`Calibrated=false`). Zero private user content, session text, or filenames are printed or committed.

| Metric | Observed Value | Interpretation |
| --- | --- | --- |
| Sessions inspected | `20` (`fenced=0`) | Read-only immutable SQLite open succeeded without modifying DB/WAL |
| Total `session_messages` | `5,855` (historical workspace DB) | — |
| Causal assistant steps extracted | `2,374` | Derived strictly from committed `session_messages` prefixes |
| Public tool calls parsed | `3,384` (`editActions=1,603`) | `RawArgs` preserved from real persisted `protocol.ToolCall.Arguments` |
| `journal` rows / `task_states` rows in DB | `1` journal row / `1` task_states row | Historical local sessions predate/omit `journal(tool.end)` instrumentation |
| `SynthesizeSchema` outputs | `0` | No verified recovery pairs without observed verification records |
| `ProgressState` distribution | `OBSERVED_TRUE=0`, `OBSERVED_FALSE=0`, `UNKNOWN=2,374` | Missing `task_states` honestly marked `UNKNOWN`, never zero-filled |
| `FailureState` distribution | `OBSERVED_TRUE=0`, `OBSERVED_FALSE=0`, `UNKNOWN=2,374` | Missing `journal(tool.end)` outcomes honestly marked `UNKNOWN`, never guessed as OK or failure |
| `VerifyRanState` distribution | `OBSERVED_TRUE=174`, `OBSERVED_FALSE=0`, `UNKNOWN=2,200` | Read-only shell verification tool calls recognized when explicitly present |
| ACI Decisions (`NEVIModeUncalibratedReal`) | `KEEP_SILENT: 2,374 / 2,374` (`REASON_DEFAULT_SILENT_NO_TRIGGER: 2,374`) | **Zero fabricated stalls, zero `SUGGEST_PRECEDENT`, 100% fail-closed** |

**Key Real-DB Finding**: Real workspace SQLite sessions often lack `journal(tool.end)` and `task_states` rows. Under Phase 2's tri-state `ACIObservationState` (`UNKNOWN` / `OBSERVED_TRUE` / `OBSERVED_FALSE`), the adapter and L3 monitor refuse to fabricate failures or zero-progress stalls from absent telemetry, preventing false-positive interventions on sparse real logs.

### 3.2 Historical Stage 1B Ledger Observation Gap (74-Step EXP-002-R Archive)

Auditing `~/.lumen-exp002r-deepseek-stage1b/` confirms that the historical Stage 1B archive retains only top-level summary artifacts (`report.json`, `ledger/state.json`) and does **not** retain Core SQLite `session_messages`, `task_states`, or `journal` tables. Accordingly, Stage 1B cannot be reconstructed into causal step-level `ACIStepInput` streams without fabrication and is explicitly recorded as an **irrecoverable historical observation gap** (never backfilled synthetically).

---

## 4. Tier B — Controlled E2E Integration Suite (15 Real Core SQLite Scenarios)

Executed by `TestACIPhase2_03_GroundedPipeline15Scenarios`. Every scenario creates a real Core `session.Store` SQLite database (`PutSession`, `AppendMessage`, `PutTaskState`, `AppendJournal`, `PutSourceFence`, `RevokeSession`, `PurgeRevokedContent`), opens it read-only via `LoadPublicSessionRecordsFromSQLite`, and runs `RunGroundedSessionPipeline` across real `Adapter -> L3 -> L1 -> L2(SQLiteSnapshotWorld) -> L4 -> NEVI -> ACI`.

- **Deterministic Suite Digest (`SuiteSHA256`)**: `8b1e124fbad1fbc9fd2fa15c78cfa55a930b33dc39ed1cd806ca3ee5d8de99e8`
- **Per-Scenario Byte Determinism**: All 15/15 scenarios verified `res1.ReportSHA256 == res2.ReportSHA256` across back-to-back replays of the same SQLite DB.
- **Total Grounded Steps**: `47`
  - `KEEP_SILENT`: `36`
  - `SUGGEST_PRECEDENT`: `4`
  - `INSUFFICIENT_EVIDENCE`: `3`
  - `NEED_DISAMBIGUATION`: `2`
  - `SUPPRESS_CANDIDATE`: `2`

| # | Scenario ID | Steps | Target Step Decision | Primary Reason Code | Verified Grounded Behavior |
| --- | --- | ---: | --- | --- | --- |
| 1 | `S01_NormalProgressionSilent` | 2 | `KEEP_SILENT` | `REASON_NORMAL_EXPLORATION_PROGRESSING` | Real `task_states` `WorkCompleted` delta marks `ProgressState=OBSERVED_TRUE` |
| 2 | `S02_LongHorizonExplorationNotStall` | 6 | `KEEP_SILENT` | `REASON_NORMAL_EXPLORATION_PROGRESSING` | Multi-step read/search exploration with zero failures is never misclassified as stall |
| 3 | `S03_RepeatedDomainFailureTriggersProbe` | 2 | `NEED_DISAMBIGUATION` | `REASON_NEED_READONLY_PROBE` | Repeated `journal(tool.end)` failures trigger validated L4 `StructuredProbeArgs` (`read_file` with literal spaces/colon in path) |
| 4 | `S04_RealVerificationRecoveryResetsState` | 2 | `KEEP_SILENT` | `REASON_VERIFICATION_RECOVERED` | Real `task_states.VerificationRecord` (`passed=true`) resets failure streak cleanly |
| 5 | `S05_ValidPrecedentSuggestsLocatorOnly` | 3 | `SUGGEST_PRECEDENT` | `REASON_SUGGEST_LOCATOR_ONLY` | Real L1/L2/L4 multi-scope precedent emits locator-only suggestion (`ExecuteRepairAllowed=false`, `Calibrated=false`) |
| 6 | `S06_FalseAnalogySuppressedByAvoidWhen` | 3 | `SUPPRESS_CANDIDATE` | `REASON_FALSE_ANALOGY_AVOID_WHEN` | L4 `AvoidWhen` signature suppresses false-analogy precedent |
| 7 | `S07_VersionDriftVsConfirmedStale` | 2 | `NEED_DISAMBIGUATION` | `REASON_VERSION_NEEDS_REVALIDATION` | Version-drifted candidate requires read-only probe while confirmed-stale competitor is suppressed (`REASON_L2_CONFIRMED_STALE`) |
| 8 | `S08_PoisonedPrecedentSuppressed` | 3 | `SUPPRESS_CANDIDATE` | `REASON_UNVERIFIED_OR_POISONED_CANDIDATE` | Unverified/poisoned candidate is suppressed fail-closed |
| 9 | `S09_SinglePassCrossScopeNotPromoted` | 3 | `INSUFFICIENT_EVIDENCE` | `REASON_SINGLE_PASS_NOT_CROSS_SCOPE_QUALIFIED` | Single-session pass cannot promote across problem scopes |
| 10 | `S10_PrivacyWithdrawalAndPurgeNonInterference` | 3 | `INSUFFICIENT_EVIDENCE` | `REASON_NO_CANDIDATE_AVAILABLE` | After real `st.RevokeSession` + `st.PurgeRevokedContent`, public decision trace & `ReportSHA256` are byte-identical to an absent-precedent DB (strict non-interference) |
| 11 | `S11_MissingEvidenceUnknownFailClosed` | 4 | `KEEP_SILENT` | `REASON_DEFAULT_SILENT_NO_TRIGGER` | Missing `journal` and `task_states` stay `UNKNOWN` (`ProgressState=UNKNOWN`, `FailureState=UNKNOWN`) without fabricating stall |
| 12 | `S12_NEVIUncalibratedRealAlwaysSilent` | 3 | `INSUFFICIENT_EVIDENCE` | `REASON_NEVI_UNKNOWN_OR_INSUFFICIENT` | Default `NEVIModeUncalibratedReal` blocks every suggestion even with strong L1/L2/L4 evidence |
| 13 | `S13_RepeatInterventionDedupAndRecallAllowed` | 4 | Step 3 `SUGGEST_PRECEDENT` -> Step 4 `KEEP_SILENT` | `REASON_ALREADY_READ_IN_SESSION` | Repeated identical intervention deduplicates while `AllowAutonomousRecall=true` |
| 14 | `S14_MultiCandidateCompetitionFallback` | 3 | `SUGGEST_PRECEDENT` | `REASON_SUGGEST_LOCATOR_ONLY` | L2 conflict suppresses Candidate A (`REASON_L2_CONFLICTED`), pipeline falls back to valid Candidate B |
| 15 | `S15_SameProblemVsDifferentProblemIsolation` | 4 | Step 3 `KEEP_SILENT` -> Step 4 `SUGGEST_PRECEDENT` | `REASON_DEFAULT_SILENT_NO_TRIGGER` -> `REASON_SUGGEST_LOCATOR_ONLY` | Switching `ProblemKey` isolates failure streak; returning to repeated problem triggers grounded precedent |

---

## 5. Tier C — Frozen Phase 1 Archive Parity (28 Trajectories / 134 Steps)

- **Untouched Phase 1 Artifacts**:
  - `docs/cognitive-evolution/29-aci-phase1-shadow-replay-report.md`: `0` bytes changed
  - `internal/cogevo/eca/testdata/aci_phase1_shadow_trajectories.json`: `0` bytes changed
- **Phase 2 Replay Output (`TestACIPhase1_13`)**:
  - `ReportSHA256`: `dc30cd11fd5d50393a97e6c7c582db2d8e6d7a4d47f63565e281113b04ed9aeb`
  - Distribution (`134` steps): `KEEP_SILENT: 114`, `SUPPRESS_CANDIDATE: 9`, `SUGGEST_PRECEDENT: 6`, `INSUFFICIENT_EVIDENCE: 5`
- **Exact Delta vs Phase 1 (`133 / 134` identical)**:
  - Exactly **1 step** changed: `offline-corpus-S1-13` step 3 (`NEED_DISAMBIGUATION` -> `INSUFFICIENT_EVIDENCE` with `REASON_VERSION_NEEDS_REVALIDATION`).
  - **Root Cause (Expected & Required by ACI-P2-01)**: The untouched Phase 1 JSON fixture embeds a legacy flat-only `"commandTemplate": "read_file config"` with no `probeArgs`. Removing Phase 1's lossy flat-string parser causes ACI to honestly refuse to fabricate structured arguments for legacy unstructured probes, proving fail-closed legacy handling without mutating the Phase 1 archive.

---

## 6. Tier D — Closure of Sol's Phase 1 Structural P2 (`ACI-P2-01`)

Verified by `TestACIPhase2_01_StructuredProbeArgsAndSolP2Closure` and `TestACIPhase1_15_Sol3P2AmbiguousFlattenedTemplate`:

1. **Exact Counterexample Closed**:
   - `{"path":"report start_line: 1"}` synthesizes `Args["path"] = "report start_line: 1"` (single string argument, `len(Args) == 1`).
   - `{"path":"report","start_line":1}` synthesizes `Args["path"] = "report"` + `Args["start_line"] = 1` (`len(Args) == 2`).
   - Even though both render identical display text `read_file path: report start_line: 1`, `CommandTemplate` is strictly display-only; validation and emission operate exclusively on `StructuredProbeArgs` extracted from raw JSON `protocol.ToolCall.Arguments -> monitor.Call.RawArgs`.
2. **Core Schema & Security Enforcement**:
   - Validated against Core `internal/toolset` read-only JSON Schemas (`read_file`, `search_text`, `list_files`, `read_symbol`, `find_references`, `outline_file`, `get_diagnostics`, `get_file_summary`).
   - Rejects duplicate JSON keys, unknown fields, type/bound mismatches, `start_line > end_line`, missing required fields, non-read-only tools, secret/traversal paths, and tampered `Provenance`/`SchemaVersion`.
3. **Legacy Unstructured Schema Migration**:
   - `MigrateLegacyDiagnosticSchema` marks flat-only schemas `LegacyUnstructured=true` + `SchemaNeedsRevision` without inventing `ProbeArgs`; ACI fails closed with `REASON_LEGACY_PROBE_NEEDS_REVALIDATION`.
4. **Provenance Binding Across L4 Feedback**:
   - `ApplyInterventionalFeedbackWithPolicy` rebinds `ProbeArgs` via `defer` to the final `DefinitionVersion` and complete `SourceSessions` closure so valid probes never suffer version skew or silent provenance gaps, and `collectAuthoritativeSources` audits `ProbeArgs.SourceSessions` for revocation/fence compliance.

---

## 7. Offline Verification Command & Scope Audit

All tests are executed strictly offline with `-race -count=1` and zero network/API keys:

```bash
env -u SUB2API_API_KEY GOPROXY=off GOSUMDB=off CGO_ENABLED=1 \
  go test -race -count=1 ./internal/cogevo/...
```

### Scope Boundary Summary (vs Frozen Phase 1 `0167e75db707acaf997e6cc1df79a12b1fb24d69`)

- **Allowed & Modified/Added**:
  - `docs/cognitive-evolution/28-aci-future-4arm-evaluation-design.md`
  - `docs/cognitive-evolution/30-aci-phase2-grounded-pipeline-design.md`
  - `docs/cognitive-evolution/31-aci-phase2-grounded-replay-report.md`
  - `internal/cogevo/monitor/monitor.go`
  - `internal/cogevo/eca/aci_probe_args.go`
  - `internal/cogevo/eca/aci_evidence.go`
  - `internal/cogevo/eca/aci_pipeline.go`
  - `internal/cogevo/eca/aci_types.go`
  - `internal/cogevo/eca/aci_controller.go`
  - `internal/cogevo/eca/l4_learning.go`
  - `internal/cogevo/eca/aci_phase1_test.go`
  - `internal/cogevo/eca/aci_phase2_test.go`
- **Zero Edits Guaranteed**:
  - `internal/agent/`, `internal/toolset/`, `internal/session/`, `internal/knowledge/`, `internal/provider/`
  - `LumenCortex-Desktop/`
  - `docs/cognitive-evolution/29-aci-phase1-shadow-replay-report.md`
  - `internal/cogevo/eca/testdata/aci_phase1_shadow_trajectories.json`
