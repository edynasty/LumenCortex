# Adaptive Cognitive Intervention V1 — Design Specification (Work Package B)

> Status: Implemented & Shadow-Ready (`ProductionExecutionEnabled = false`, `ExecuteRepairAllowed = false`, `CalibrationStatus = "uncalibrated"`)  
> Branch: `research/cognitive-consumer-aci-next`  
> Architecture Constraint: Strictly reuses the existing 4-layer ECA stack (`internal/cogevo/eca/`). **Zero 5th cognitive layer, zero second memory DB, zero live model calls, zero auto-repair.**

---

## 1. B1 — Architectural Non-Expansion & Layer Reuse

Adaptive Cognitive Intervention V1 extends the existing ECA components in place without introducing any new cognitive layer, memory store, or production hook:

| Layer | Reused Existing Symbol(s) | V1 Enhancement in `internal/cogevo/eca/` | Hard Boundary |
|---|---|---|---|
| **L1 (Navigator & Locator-Only)** | `NavIndex`, `HintLocator`, `BuildLocatorHintEnvelope`, `ValidateACIMetadataTags` | Multi-candidate ranking & non-leaking comparison audit (`CandidateComparisons`); strict Locator-Only delivery (no full body push) | Never leaks `PrivacyWithheld` or `SourceFenced` candidates into comparisons or traces |
| **L2 (Epistemic Credibility)** | `EpistemicVerdict`, `ApplyL2Verdicts`, `RefreshL2Verdicts`, `SuppressedClaimKeys`, `ContestedUnverified`, `EvidenceRank` | Explicit 7-class `ACIExperienceClass` classifier (`ClassifyACIExperienceClass`); explicit unmitigated counterexample & `ContestedUnverified` checks; full provenance closure | Fail-closed on privacy revocation, missing provenance, or incomplete lineage |
| **L3 (Metacognition & Opportunity)** | `L3SessionTracker`, `ACISessionMonitor` | Explicit 6-state `ACIExecutionState`; tool permission denial exclusion (`ACIFailurePermission`); post-intervention failure suppression; verification-pass recovery reset | Never triggers solely on `StepCount` or fixed `IterativeEditCycles`; never reads hidden reasoning |
| **L4 (Disambiguation & Schema)** | `EvaluateDisambiguatingProbe`, `ValidateStructuredProbeArgs`, `SelectApplicableSchemaForExecution` | Shadow-only applicability gate (`hostApproved = false`) for Level 3 strategy recommendations; read-only structured probes only | No auto-repair (`ExecuteRepairAllowed = false`); no single-pass cross-project/version promotion; `DiagnosticRepairSchema` & `Beta-UCB` remain unfrozen research prototypes |

---

## 2. B2 — L3 Opportunity Detection & 6 Execution States

`ACISessionMonitor` + `ACIController` (`internal/cogevo/eca/aci_types.go`, `aci_controller.go`) explicitly distinguish six public execution states on every step:

1. **`normal_exploration`** (`ExecStateNormalExploration`): Active progress or initial step without unresolved failure/conflict -> `KEEP_SILENT`.
2. **`stalled_exploration`** (`ExecStateStalledExploration`): Adaptive trigger fired under unresolved domain failure (repeated same-problem failures, repeated ineffective strategy, edits without verify improvement, consecutive no-progress steps, or low budget with unresolved stall).
3. **`wrong_hypothesis`** (`ExecStateWrongHypothesis`): Public evidence contradicts current hypothesis (`EvidenceHypothesisConflict == true`).
4. **`infra_or_permission_failure`** (`ExecStateInfraOrPermissionFailure`): Infrastructure/network/provider failure (`ACIFailureInfra`) **or** tool permission denial (`ACIFailurePermission`, e.g., `tool_permission_denied`, `approval_denied`, `denied_by_policy`) -> excluded from cognitive stall (`KEEP_SILENT` with `REASON_INFRA_FAILURE_EXCLUDED` or `REASON_PERMISSION_FAILURE_EXCLUDED`), never incrementing domain failure streaks.
5. **`incomplete_verification`** (`ExecStateIncompleteVerification`): Workspace edits observed without a corresponding verification run yet -> stays silent (`KEEP_SILENT`) rather than firing prematurely on raw edit count.
6. **`verification_recovered`** (`ExecStateVerificationRecovered`): Verification ran and passed -> resets unresolved failure streaks, stall counters, and post-intervention suppression state (`KEEP_SILENT` with `REASON_VERIFICATION_RECOVERED`).

### Post-Intervention Failure Suppression

When a preceding intervention fails (`PostInterventionFailed == true`), `ACISessionMonitor` records the failed candidate ID (`FailedInterventionCandidates`) and suppresses proactive re-intervention on the same problem under the same evidence digest (`REASON_POST_INTERVENTION_FAILURE_SUPPRESSED`, `KEEP_SILENT`, while preserving `AllowAutonomousRecall = true`). Suppression lifts cleanly when verification recovers (`verifyRan && verifyPassed`), the problem switches, or new resolving evidence arrives (`EvidenceDigest` advances).

---

## 3. B3 — L1 Candidate Selection & Privacy-Safe Multi-Candidate Audit

- **Locator-Only Delivery**: Suggestions emit `CognitiveHintEnvelope` with `LocatorOnly = true`, `LineageComplete = true`, validated `SourceSessionIDs`, and bounded non-prose `MetadataTags` validated by `ValidateACIMetadataTags` + `ValidStructuralLabel`. No full precedent body is pushed into context.
- **Privacy Non-Interference**: `PrivacyWithheld` and `SourceFenced` candidates are stripped **before** multi-candidate competition, ranking, or `CandidateComparisons` recording. Public Shadow outputs (including deterministic SHA-256 digests) are bit-for-bit identical whether a withheld/fenced candidate is present or absent.
- **Repeat-Recall & Duplicate Guard**: Exact `(CandidateID, CandidateVersion, EvidenceDigest)` deduplication and in-session read tracking (`ReadPrecedentDigest` / `ReadLocatorDigest`) suppress redundant prompts (`REASON_CANDIDATE_DUPLICATE_UNCHANGED`, `REASON_ALREADY_READ_IN_SESSION`) without ever disabling autonomous recall (`AllowAutonomousRecall = true`).

---

## 4. B4 — L2 Credibility & 7-Class Experience Classification

`ClassifyACIExperienceClass` explicitly maps every candidate to one of seven canonical classes:

| Experience Class | Condition | Default Policy Outcome |
|---|---|---|
| `verified_applicable` | `PrivacyClear`, `Usable`, `LogicApplicable`, `VersionCompatible`, `!Poisoned`, `VerificationPassCount > 0`, required non-symptom disambiguation cues matched, no `AvoidWhen`/counterexample conflict | Eligible for Gate 7 NEVI & Locator-Only `SUGGEST_PRECEDENT` |
| `verified_similar_symptom` | Verified & L2-applicable & version-compatible, not contradicted, but root-cause disambiguation cues not yet satisfied | `NEED_DISAMBIGUATION` (if net-positive structured read-only probe exists) or `INSUFFICIENT_EVIDENCE` — **never** direct suggestion |
| `stale` | `VersionConfirmedStale` / `LogicStale` (suppressed) or `VersionNeedsRevalidation` (requires probe or `INSUFFICIENT_EVIDENCE`) | Never directly suggested without revalidation |
| `conflicted` | `LogicConflicted`, `SuppressedClaimKeys` hit, `UnmitigatedCounterexample`, or `ContestedUnverified` (`>= EvidenceRank` opposing unknown) | `SUPPRESS_CANDIDATE` (or read-only probe / `INSUFFICIENT_EVIDENCE` for `ContestedUnverified`) |
| `withdrawn` | `LogicWithdrawn` | `SUPPRESS_CANDIDATE` (`REASON_L2_WITHDRAWN`) |
| `withheld` | `PrivacyWithheld` or `SourceFenced` | Stripped **before** public competition (zero public trace leakage) |
| `unknown` | Missing/invalid provenance, `LogicUnknown`, `LogicUnsupported`, `VersionUnknown`, `Poisoned`, `VerificationPassCount <= 0`, or `!Usable` | Fail-closed (`SUPPRESS_CANDIDATE` or `INSUFFICIENT_EVIDENCE`) |

---

## 5. B5 — L4 Disambiguation & Strict Learning Boundary

- **Existing Public Evidence First**: Gate 6 evaluates `ObservedPublicCues` via `EvaluateDisambiguatingProbe` and token-boundary cue matching before considering any extra probe (`DisambiguationViaExisting = true`, zero extra probe cost).
- **Structured Read-Only Probes Only**: `NEED_DISAMBIGUATION` (`AuthoritySuggestReadOnlyProbe`) is emitted ONLY when `ValidateStructuredProbeArgs` passes for an allowlisted read-only tool, `SideEffectFree == true`, `ProbeEstimate.ConservativePositive() == true`, and at least one required cue is not yet observed. Legacy flat-only `CommandTemplate` probes fail closed (`REASON_LEGACY_PROBE_NEEDS_REVALIDATION`).
- **Level 3 Strategy Guard**: `AuthorityRecommendRepairStrategy` additionally requires `VerificationPassCount >= 2`, `!RequiresHostGate`, cross-scope revalidation if cross-project/version, AND `SelectApplicableSchemaForExecution(*cand.Schema, obsJoined, obsJoined, false) == true`.
- **Unfrozen Research Prototypes**: `DiagnosticRepairSchema` and `Beta-UCB` remain unfrozen offline research prototypes; no autonomous production learning or workspace mutation is permitted.

---

## 6. B6 — Conservative Interval NEVI (Uncalibrated Shadow Gate)

`EvaluateACINEVI` (`internal/cogevo/eca/aci_types.go`) computes an explicit conservative interval without fabricated constants or double counting:

- **Permanent Uncalibrated Disclosure**: `Calibrated = false`, `CalibrationStatus = "uncalibrated"`, `ProductionInterventionAuthorized = false`, `NEVIProxyCalibrated = false`.
- **Full Cost/Risk Accounting**:
  - Direct cost terms (`CostInterval`): `RetrievalCost`, `DereferenceCost`, `AddedContextCost`, `DisambiguationCost`, plus optional/mandatory-when-requested `VerificationCost` and `ExtraModelStepCost` (with sunk-cost guards `RetrievalAlreadyPaid`, `DereferenceAvoidedAlreadyRead`, `DisambiguationUsedExistingInfo`).
  - Risk terms (`RiskInterval`): `FalseMatchRisk`, `RepeatInterventionRisk`, and `UncertaintyPenalty`.
  - Optional `ApplicabilityInterval` (`[0, 1]` probability bounds) conservatively weights `IncrementalValue`.
- **Completeness & Abstention Reporting**: Reports `InputEvidenceCompleteness` (`[0, 1]`), `MissingInputs`, `ApplicabilityInterval`, `CostInterval`, `RiskInterval`, `RecommendationEligible`, and `SilenceReason`. Any missing, invalid, negative, or zero-overlapping interval fails closed to silence (`NEVIStatusUnknown`, `NEVIStatusConservativeNegative`, or `NEVIStatusUncertainOverlap`).

---

## 7. B7 — Unified 5-State ACI Decision State Machine

Every causal step terminates in exactly one of five auditable states with `ProductionExecutionEnabled = false` and `ExecuteRepairAllowed = false`:

1. `KEEP_SILENT` — Default state (no trigger, normal progress, infra/permission failure excluded, verification recovered, duplicate/already-read suppressed, post-intervention failure suppressed, conservative-negative NEVI, or hidden-reasoning rejected).
2. `INSUFFICIENT_EVIDENCE` — Trigger met, but no usable public candidate, symptom-only similarity without net-positive probe, uncalibrated/uncertain NEVI, or unconfirmed version/cross-scope drift without probe.
3. `NEED_DISAMBIGUATION` — Trigger met, candidate viable, existing evidence insufficient, and a validated structured read-only probe has strictly positive conservative net value (`AuthoritySuggestReadOnlyProbe`).
4. `SUPPRESS_CANDIDATE` — Trigger met, candidate explicitly blocked (missing provenance, withdrawn, conflicted, unmitigated counterexample, confirmed stale, poisoned/unverified, `AvoidWhen` false analogy, failed previous intervention, or metadata prompt-injection violation).
5. `SUGGEST_PRECEDENT` — Trigger met, candidate passed L1/L2/L4/NEVI/metadata gates, emitting a Locator-Only `CognitiveHintEnvelope` (`AuthorityPointHistoricalEvidence` or `AuthorityRecommendRepairStrategy`).
