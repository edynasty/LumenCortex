package eca

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/belief"
	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/internal/cogevo/monitor"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/threadctx"
	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/protocol"
)

// Reproduces P5-L3-01 (P1) & P5-L3-02 (P2):
//   - Core ClaimRejected on required host claim must NOT be reported confirmed (must advise soft hint).
//   - Core ClaimRevalidated, unpinned confirmation, and empty currentFingerprint must match Core ClaimCoverage 1:1.
func TestPhase6L3_P5L301_P5L302_CoreRejectedRevalidatedEmptyFP(t *testing.T) {
	now := time.Now().UTC()
	hostSrc := verify.ClaimSource{Kind: verify.SourceKindHost, Ref: "host"}

	// P5-L3-01: Rejected required host claim!
	tsRej := taskstate.State{
		Claims: []verify.Claim{
			{ID: "h_rej", Statement: "tests pass", Required: true, Status: verify.ClaimRejected, Fingerprint: "fp1", Source: hostSrc, UpdatedAt: now},
		},
	}
	covRej := tsRej.ClaimCoverage("fp1")
	if covRej.Complete() || !slices.Contains(covRej.Missing, "h_rej") {
		t.Fatalf("sanity check failed on Core ClaimCoverage: %+v", covRej)
	}
	gotRej := AssessCompletionGroundingFromCore(tsRej, "fp1", "completed", "All done and fixed.", nil)
	if gotRej.VerificationState == "core_required_claims_confirmed" || !gotRej.SoftHintAdvised {
		t.Errorf("P5-L3-01: Core-rejected required claim reported confirmed/unadvised: %+v", gotRej)
	}

	// P5-L3-02a: ClaimRevalidated at current fingerprint is Confirmed in Core (Complete() == true)!
	tsReval := taskstate.State{
		Claims: []verify.Claim{
			{ID: "h_rev", Statement: "build ok", Required: true, Status: verify.ClaimRevalidated, Fingerprint: "fp1", Source: hostSrc, UpdatedAt: now},
		},
	}
	gotReval := AssessCompletionGroundingFromCore(tsReval, "fp1", "completed", "Done.", nil)
	if gotReval.VerificationState != "core_required_claims_confirmed" || gotReval.SoftHintAdvised || len(gotReval.UnsettledClaimIDs) > 0 {
		t.Errorf("P5-L3-02 (revalidated): ECA diverged from Core ClaimCoverage: %+v", gotReval)
	}

	// P5-L3-02b: Empty currentFingerprint makes pinned confirmation Stale in Core!
	tsPin := taskstate.State{
		Claims: []verify.Claim{
			{ID: "h_pin", Statement: "lint ok", Required: true, Status: verify.ClaimConfirmed, Fingerprint: "fp1", Source: hostSrc, UpdatedAt: now},
		},
	}
	covEmpty := tsPin.ClaimCoverage("")
	gotEmpty := AssessCompletionGroundingFromCore(tsPin, "", "completed", "Done.", nil)
	if !covEmpty.Complete() && (gotEmpty.VerificationState == "core_required_claims_confirmed" || len(gotEmpty.StaleClaimIDs) != covEmpty.Stale) {
		t.Errorf("P5-L3-02 (empty fp): Core stale=%d missing=%v vs ECA state=%s stale=%v unsettled=%v",
			covEmpty.Stale, covEmpty.Missing, gotEmpty.VerificationState, gotEmpty.StaleClaimIDs, gotEmpty.UnsettledClaimIDs)
	}
}

// Reproduces P5-L3-05 & Astra F3-5 (OPEN):
// Read-only or noop shell commands (ls, git status, grep, true, sleep, cd /app && echo passed)
// MUST NOT clear TrailingDomainFailure!
func TestPhase6L3_P5L305_F35_ReadOnlyShellPreservesTrailingFailure(t *testing.T) {
	readOnlyCmds := []string{
		"ls -la",
		"git status",
		"grep -rn foo src/",
		"true",
		"sleep 1",
		"cd /app && echo '3 passed'",
		"cd /app && ls",
	}
	for _, cmd := range readOnlyCmds {
		st := NewL3SessionTracker("s1", "s1")
		st.ObserveCall(monitor.Call{Batch: 1, Tool: "bash", Args: "pytest tests/", Result: "1 failed", Outcome: monitor.Failed})
		if !st.TrailingDomainFailure {
			t.Fatalf("sanity failed: initial domain failure not set")
		}
		st.ObserveCall(monitor.Call{Batch: 2, Tool: "bash", Args: cmd, Result: "ok", Outcome: monitor.OK})
		if !st.TrailingDomainFailure {
			t.Errorf("P5-L3-05/F3-5: read-only/noop command %q wrongly cleared TrailingDomainFailure!", cmd)
		}
	}
}

// Reproduces P5-L3-07: non-domain failures (note_write refusal, ls miss) must NOT make the next
// distinct first domain failure a "repeat" failure.
func TestPhase6L3_P5L307_RepeatFailScopedToDomain(t *testing.T) {
	st := NewL3SessionTracker("s1", "s1")
	st.ObserveCall(monitor.Call{Batch: 1, Tool: "note_write", Args: `{"text":"too long"}`, Result: "note text must be 1-512 bytes", Outcome: monitor.Failed})
	_, _, isRepeat := st.ObserveCall(monitor.Call{Batch: 2, Tool: "bash", Args: "pytest tests/test_a.py", Result: "AssertionError: 1 != 2", Outcome: monitor.Failed})
	if isRepeat {
		t.Errorf("P5-L3-07: prior note_write contract failure caused first domain failure to be flagged isRepeat=true")
	}
}

// Reproduces P5-L3-11: negated / past-resolved phrases must NOT silence Core completion hint as declares_blocker.
func TestPhase6L3_P5L311_NegatedBlockerNotMisclassified(t *testing.T) {
	now := time.Now().UTC()
	ts := taskstate.State{
		Claims: []verify.Claim{
			{ID: "c1", Statement: "tests pass", Required: true, Status: verify.ClaimProposed, Source: verify.ClaimSource{Kind: verify.SourceKindHost, Ref: "host"}, UpdatedAt: now},
		},
	}
	for _, txt := range []string{
		"Nothing is unfinished; implementation is complete.",
		"Previously timed out, now fixed and verified.",
		"No blockers remain, all changes are done.",
	} {
		g := AssessCompletionGroundingFromCore(ts, "fp1", "completed", txt, nil)
		if g.ModelClaim == "declares_blocker" || !g.SoftHintAdvised {
			t.Errorf("P5-L3-11: phrase %q misclassified as declares_blocker (modelClaim=%s softHint=%v)", txt, g.ModelClaim, g.SoftHintAdvised)
		}
	}
}

// Reproduces P5-LOOP-02, P5-LOOP-04, P5-L4-12:
//   - Sibling session sharing the same LineageRoot must be excluded in Edge 1 even if SessionID differs.
//   - Passing call (seq 14, Outcome=OK) MUST NOT emit an L2 counterexample in Edge 4.
func TestPhase6Loop_P5Loop02_P5Loop04_Edge4PassingCallAndLineageRoot(t *testing.T) {
	prior := &corpus.Session{
		ID:   "sess_parent",
		Task: "t1",
		Thread: threadctx.Thread{
			ID: "sess_parent", UpdatedAt: time.Now().Add(-time.Hour),
		},
		Msgs: []protocol.Message{
			{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "c1", Name: "bash", Arguments: json.RawMessage(`{"cmd":"pytest t.py"}`)}}},
			{Role: "tool", Name: "bash", ToolCallID: "c1", Content: "ModuleNotFoundError: No module named 'zq_same_lineage_mod'"},
		},
		Seqs: []int64{1, 2},
	}
	priorCalls := []monitor.Call{
		{Seq: 1, Batch: 1, Tool: "bash", Args: "pytest t.py", Result: "ModuleNotFoundError: No module named 'zq_same_lineage_mod'", Outcome: monitor.Failed},
		{Seq: 2, Batch: 2, Tool: "edit_file", Args: "path: t.py", Result: "ok", Outcome: monitor.OK, Mutating: true},
		{Seq: 3, Batch: 3, Tool: "bash", Args: "pytest t.py", Result: "4 passed", Outcome: monitor.OK},
	}
	active := &corpus.Session{ID: "sess_child_fork", Task: "t1"}
	activeCalls := []monitor.Call{
		{Seq: 10, Batch: 1, Tool: "bash", Args: "pytest t.py", Result: "ModuleNotFoundError: No module named 'zq_same_lineage_mod'", Outcome: monitor.Failed},
		{Seq: 14, Batch: 2, Tool: "bash", Args: "pytest t.py", Result: "4 passed", Outcome: monitor.OK},
	}
	nav := NewNavIndex(NavConfig{CenteredWindow: true, TopK: 5}, []*corpus.Session{prior}, nil, nil, 1)
	lineageMap := map[string]string{
		"sess_parent":     "root_lineage_1",
		"sess_child_fork": "root_lineage_1", // SAME lineage root!
	}
	priorClaim := EpistemicItem{
		ID: "claim_1", Version: "v1", ClaimKey: "k_test", Polarity: +1,
	}
	tr, err := DeprecatedStatelessClosedLoopStep(
		context.Background(), nav,
		map[string][]monitor.Call{"sess_parent": priorCalls},
		lineageMap, active, activeCalls, ArmFirstFailPush, 0, nil,
		priorClaim, 14, // seq 14 is Outcome=OK ("4 passed")!
	)
	if err != nil {
		t.Fatal(err)
	}
	if tr.Edge1Candidate != nil {
		t.Errorf("P5-LOOP-04: same-lineage sibling sess_parent was NOT excluded for sess_child_fork: %+v", tr.Edge1Candidate)
	}
	if tr.Edge4Counterexample != nil {
		t.Errorf("P5-LOOP-02/P5-L4-12: passing call seq=14 ('4 passed') wrongly emitted L2 counterexample: %+v", tr.Edge4Counterexample)
	}
}

// Verifies P5-LOOP-01 (TRUE outcome->decision feedback), P5-LOOP-03 (persistent tracker dedup),
// P5-LOOP-05 (HintID attribution + AuthoredByModel), and P5-LOOP-06 (temporal causal guard).
func TestPhase6Loop_P5Loop01_P5Loop03_P5Loop05_P5Loop06_ClosedFeedbackLoopAndTemporalGuard(t *testing.T) {
	tPast := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	tActive := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	tFuture := time.Date(2026, 12, 1, 14, 0, 0, 0, time.UTC)

	mkPrior := func(id string, endedAt time.Time, mod string) (*corpus.Session, []monitor.Call) {
		s := &corpus.Session{
			ID:     id,
			Task:   "task_past",
			Thread: threadctx.Thread{ID: id, UpdatedAt: endedAt},
			Msgs: []protocol.Message{
				{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "p1", Name: "bash", Arguments: json.RawMessage(`{"cmd":"pytest t.py"}`)}}},
				{Role: "tool", Name: "bash", ToolCallID: "p1", Content: "ModuleNotFoundError: No module named '" + mod + "'"},
			},
			Seqs: []int64{1, 2},
		}
		calls := []monitor.Call{
			{ID: "p1", Seq: 2, Batch: 1, Tool: "bash", Args: "pytest t.py", Result: "ModuleNotFoundError: No module named '" + mod + "'", Outcome: monitor.Failed},
			{ID: "p2", Seq: 3, Batch: 2, Tool: "edit_file", Args: "path: pyproject.toml", Result: "ok", Outcome: monitor.OK, Mutating: true},
			{ID: "p3", Seq: 4, Batch: 3, Tool: "bash", Args: "pytest t.py", Result: "3 passed", Outcome: monitor.OK},
		}
		return s, calls
	}

	// 1. P5-LOOP-06: Future session (endedAt > activeStart) MUST be rejected by temporal causal guard!
	futureSess, futureCalls := mkPrior("sess_future", tFuture, "zq_temporal_future_mod")
	navFuture := NewNavIndex(NavConfig{CenteredWindow: true, TopK: 5}, []*corpus.Session{futureSess}, nil, nil, 1)
	failFuture := monitor.Call{ID: "f1", Seq: 10, Batch: 1, Tool: "bash", Args: "pytest t.py", Result: "ModuleNotFoundError: No module named 'zq_temporal_future_mod'", Outcome: monitor.Failed}
	_, candFuture, err := BuildPrecedentFromNavAtTime(
		context.Background(), navFuture,
		map[string][]monitor.Call{"sess_future": futureCalls},
		map[string]string{"sess_future": "lin_future"}, "lin_active",
		failFuture, nil, map[string]time.Time{"sess_future": tFuture}, tActive, "k_temp",
	)
	if err != nil {
		t.Fatal(err)
	}
	if candFuture != nil {
		t.Fatalf("P5-LOOP-06: temporal guard failed to block future session: %+v", candFuture)
	}

	// 2. Past session (endedAt < activeStart) IS retrieved -> persistent tracker deduplicates across steps (P5-LOOP-03) ->
	//    Edge 4 real verification failure conflicts claim -> Session 3 suppresses pushing same conflicted claim (P5-LOOP-01)!
	pastSess, pastCalls := mkPrior("sess_past", tPast, "zq_closed_loop_mod")
	nav := NewNavIndex(NavConfig{CenteredWindow: true, TopK: 5}, []*corpus.Session{pastSess}, nil, nil, 2)
	coord := NewMinimalLoopCoordinator()
	hist := map[string][]monitor.Call{"sess_past": pastCalls}
	lins := map[string]string{"sess_past": "lin_past", "sess_active": "lin_active", "sess_next": "lin_next"}
	ends := map[string]time.Time{"sess_past": tPast}

	activeSess := &corpus.Session{ID: "sess_active", Task: "task_active"}
	activeCalls := []monitor.Call{
		{ID: "a1", Seq: 10, Batch: 1, Tool: "bash", Args: "pytest t.py", Result: "ModuleNotFoundError: No module named 'zq_closed_loop_mod'", Outcome: monitor.Failed},
		{ID: "a2", Seq: 11, Batch: 2, Tool: "bash", Args: "pytest t.py", Result: "ModuleNotFoundError: No module named 'zq_closed_loop_mod'", Outcome: monitor.Failed},
		{ID: "a3", Seq: 12, Batch: 3, Tool: "edit_file", Args: "path: pyproject.toml", Result: "ok", Outcome: monitor.OK, Mutating: true},
		{ID: "a4", Seq: 13, Batch: 4, Tool: "bash", Args: "pytest t.py", Result: "3 passed", Outcome: monitor.OK},
		{ID: "a5", Seq: 15, Batch: 5, Tool: "bash", Args: "pytest tests/airgap.py", Result: "FAILED: offline mirror rejected wheel", Outcome: monitor.Failed},
	}
	priorClaim := EpistemicItem{
		ID:                 "claim_mod_rule",
		Version:            "v1",
		ClaimKey:           "claim_key_closed_loop",
		Polarity:           +1,
		ProvenanceSessions: []string{"sess_past"},
		Justifications:     [][]belief.Locator{{{Kind: belief.Obs, Ref: "sess_past:2"}}},
	}
	realSnap := &EvidenceSnapshot{
		Consistent: true,
		Revision:   SnapshotRevision{StoreEpoch: 2, FenceEpoch: 2},
		ObsExists:  map[string]bool{"sess_past:2": true, "sess_active:15": true},
		Versions:   map[string]string{"claim_mod_rule": "v1", "ce_sess_active": "v1"},
	}

	// Step 0: pushes Locator-only hint + records HintID on EpisodeNote + AuthoredByModel=true.
	tr0, err := RunClosedLoopStep(
		context.Background(), coord, nav, hist, lins, ends,
		activeSess, tActive, activeCalls, ArmFirstFailPush, 0, nil,
		priorClaim, nil, nil, "Pinned zq_closed_loop_mod in pyproject.toml",
	)
	if err != nil {
		t.Fatal(err)
	}
	if !tr0.Edge2Decision.Triggered || tr0.Edge2Decision.Envelope == nil || !tr0.Edge2Decision.Envelope.LocatorOnly {
		t.Fatalf("expected locator-only hint push on step 0, got %+v", tr0.Edge2Decision)
	}
	if tr0.Edge3EpisodeNote == nil || !tr0.Edge3EpisodeNote.AuthoredByModel || tr0.Edge3EpisodeNote.TriggeredHintID != tr0.Edge2Decision.Envelope.HintID {
		t.Fatalf("P5-LOOP-05: expected AuthoredByModel=true and matching HintID, got %+v", tr0.Edge3EpisodeNote)
	}

	// Step 1 (SAME session, SAME error class): persistent coordinator tracker MUST deduplicate!
	tr1, err := RunClosedLoopStep(
		context.Background(), coord, nav, hist, lins, ends,
		activeSess, tActive, activeCalls, ArmFirstFailPush, 1, nil,
		priorClaim, &activeCalls[4], realSnap, "",
	)
	if err != nil {
		t.Fatal(err)
	}
	if tr1.Edge2Decision.Triggered {
		t.Fatalf("P5-LOOP-03: persistent tracker failed to deduplicate same class on step 1: %+v", tr1.Edge2Decision)
	}
	if tr1.Edge4Counterexample == nil || tr1.Edge4L2VerdictAfter["claim_mod_rule"].Logical != LogicConflicted {
		t.Fatalf("expected Edge 4 failed call seq=15 to mark claim_mod_rule Conflicted: %+v", tr1.Edge4L2VerdictAfter)
	}

	// Feedback Edge A (P5-LOOP-01): Next NEW session sess_next sees same failure -> L2 verdict MUST suppress push!
	nextSess := &corpus.Session{ID: "sess_next", Task: "task_next"}
	nextCalls := []monitor.Call{activeCalls[0]}
	trNext, err := RunClosedLoopStep(
		context.Background(), coord, nav, hist, lins, ends,
		nextSess, tActive.Add(time.Minute), nextCalls, ArmFirstFailPush, 0, nil,
		priorClaim, nil, nil, "",
	)
	if err != nil {
		t.Fatal(err)
	}
	if trNext.Edge2Decision.Triggered || !trNext.Edge2Decision.SuppressedByL2 {
		t.Fatalf("P5-LOOP-01 feedback failed: conflicted claim was still pushed in sess_next! decision=%+v", trNext.Edge2Decision)
	}

	// Feedback Edge B (P5-LOOP-01): Index closed EpisodeNote into L1 -> future session retrieves it via Navigate!
	noteSess, noteCalls := EpisodeNoteToCorpusSession(tr0.Edge3EpisodeNote, tActive.Add(5*time.Minute))
	navWithNote := NewNavIndex(NavConfig{CenteredWindow: true, TopK: 5}, []*corpus.Session{noteSess}, nil, nil, 3)
	_, candFromNote, err := BuildPrecedentFromNavAtTime(
		context.Background(), navWithNote,
		map[string][]monitor.Call{noteSess.ID: noteCalls},
		map[string]string{noteSess.ID: "lin_note"}, "lin_future_reader",
		activeCalls[0], nil,
		map[string]time.Time{noteSess.ID: tActive.Add(5 * time.Minute)},
		tActive.Add(10*time.Minute), "",
	)
	if err != nil {
		t.Fatal(err)
	}
	if candFromNote == nil || candFromNote.SourceSessionID != noteSess.ID {
		t.Fatalf("P5-LOOP-01 note->L1 feedback failed: future session did not retrieve indexed EpisodeNote: %+v", candFromNote)
	}
}

// Verifies Owner §7 explicit separation of all 6 completion states.
func TestPhase6L3_Owner7_SixStateSeparation(t *testing.T) {
	now := time.Now().UTC()
	hostSrc := verify.ClaimSource{Kind: verify.SourceKindHost, Ref: "host"}
	r0, r1 := 0.0, 1.0

	// 1. Runtime completed + model claims success + verification NOT RUN + outcome unknown.
	gNotRun := AssessCompletionGroundingFromCore(taskstate.State{}, "fp1", "completed", "All fixed!", nil)
	if gNotRun.RuntimeStatus != "completed" || gNotRun.ModelClaim != "claims_success" ||
		gNotRun.VerificationOutcome != "not_run" || gNotRun.GroundTruthOutcome != "unknown" {
		t.Fatalf("6-state (not_run/unknown) mismatch: %+v", gNotRun)
	}
	// 2. Verification FAILED + reward_0.
	tsFail := taskstate.State{Claims: []verify.Claim{{ID: "c1", Required: true, Status: verify.ClaimRejected, Source: hostSrc, UpdatedAt: now}}}
	gFail := AssessCompletionGroundingFromCore(tsFail, "fp1", "completed", "Done.", &r0)
	if gFail.VerificationOutcome != "failed" || gFail.GroundTruthOutcome != "reward_0" || !gFail.SoftHintAdvised || gFail.BlocksCompletion {
		t.Fatalf("6-state (failed/reward_0) mismatch: %+v", gFail)
	}
	// 3. Verification PASSED + reward_1.
	tsPass := taskstate.State{Claims: []verify.Claim{{ID: "c1", Required: true, Status: verify.ClaimConfirmed, Fingerprint: "fp1", Source: hostSrc, UpdatedAt: now}}}
	gPass := AssessCompletionGroundingFromCore(tsPass, "fp1", "completed", "Done.", &r1)
	if gPass.VerificationOutcome != "passed" || gPass.GroundTruthOutcome != "reward_1" || gPass.SoftHintAdvised || gPass.BlocksCompletion {
		t.Fatalf("6-state (passed/reward_1) mismatch: %+v", gPass)
	}
}
