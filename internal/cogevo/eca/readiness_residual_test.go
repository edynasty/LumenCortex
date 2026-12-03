package eca

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/belief"
	"github.com/edynasty/LumenCortex/internal/cogevo/monitor"
	"github.com/edynasty/LumenCortex/internal/knowledge"
)

// TestReadiness_P7L201_MultiHopWeakestPremiseAndStatusQualifiedAndExperienceOrigin verifies Carbon P7-L2-01:
//  1. Multi-hop weakest-premise EvidenceRank & BaseApplicability clamping along Dependencies.
//  2. StatusQualified is treated as lifecycle-inactive (Stale, Usable=false), matching Core runtime/cognitive_assessment.go:144.
//  3. Experience.Origin.Source.SessionID (and validation/use provenance) is included in ProvenanceSessions and fenced.
func TestReadiness_P7L201_MultiHopWeakestPremiseAndStatusQualifiedAndExperienceOrigin(t *testing.T) {
	scope := knowledge.Scope{Kind: knowledge.ScopeWorkspace, WorkspaceID: "ws1"}
	aWal := &knowledge.Assertion{Kind: knowledge.AssertConfigValue, Target: "db.yml", Key: "mode", Value: "wal"}
	aDel := &knowledge.Assertion{Kind: knowledge.AssertConfigValue, Target: "db.yml", Key: "mode", Value: "delete"}

	// (1) Multi-hop weakest-premise: A(CandidateOnly=1) <- B(Current=3) <- B2(Current=3, mode=wal) vs C(Current=3, mode=delete).
	// Also B_solo(Current=3) depending on A(CandidateOnly=1) with no conflict, and U_dep(Current=3) depending on U(Unknown=2).
	inputs := []CoreNodeAssessmentInput{
		{
			Node:              knowledge.Node{ID: "A_cand", Version: 1, Status: "active", Scope: scope},
			BaseApplicability: knowledge.CandidateOnly,
		},
		{
			Node: knowledge.Node{
				ID: "B_mid", Version: 1, Status: "active", Scope: scope,
				Dependencies: []knowledge.NodeRef{{ID: "A_cand", Version: 1}},
			},
			BaseApplicability: knowledge.Current,
		},
		{
			Node: knowledge.Node{
				ID: "B2_leaf", Version: 1, Status: "active", Scope: scope,
				Assertion:    aWal,
				Dependencies: []knowledge.NodeRef{{ID: "B_mid", Version: 1}},
			},
			BaseApplicability: knowledge.Current,
		},
		{
			Node: knowledge.Node{
				ID: "C_strong", Version: 1, Status: "active", Scope: scope,
				Assertion: aDel,
			},
			BaseApplicability: knowledge.Current,
		},
		{
			Node: knowledge.Node{
				ID: "B_solo", Version: 1, Status: "active", Scope: scope,
				Dependencies: []knowledge.NodeRef{{ID: "A_cand", Version: 1}},
			},
			BaseApplicability: knowledge.Current,
		},
		{
			Node:              knowledge.Node{ID: "U_unk", Version: 1, Status: "active", Scope: scope},
			BaseApplicability: knowledge.Unknown,
		},
		{
			Node: knowledge.Node{
				ID: "U_child", Version: 1, Status: "active", Scope: scope,
				Dependencies: []knowledge.NodeRef{{ID: "U_unk", Version: 1}},
			},
			BaseApplicability: knowledge.Current,
		},
	}

	verdicts, proj, err := ExtendCoreAssessment(inputs, nil, nil)
	if err != nil {
		t.Fatalf("ExtendCoreAssessment: %v", err)
	}
	// C_strong (rank 3) MUST NOT be defeated by B2_leaf (clamped to rank 1 via A_cand).
	if proj["C_strong"] != knowledge.Current || !verdicts["C_strong"].Usable {
		t.Errorf("P7-L2-01: C_strong (Current) was defeated by CandidateOnly-backed B2_leaf: proj=%v v=%+v", proj["C_strong"], verdicts["C_strong"])
	}
	if proj["B2_leaf"] != knowledge.Conflict || verdicts["B2_leaf"].Usable {
		t.Errorf("P7-L2-01: B2_leaf (clamped rank 1) must be defeated by C_strong -> Conflict, got proj=%v v=%+v", proj["B2_leaf"], verdicts["B2_leaf"])
	}
	// Standalone B_solo depending on CandidateOnly MUST NOT stay Current/Usable.
	if proj["B_solo"] != knowledge.CandidateOnly || verdicts["B_solo"].Usable {
		t.Errorf("P7-L2-01: B_solo depending on CandidateOnly must clamp to CandidateOnly/Usable=false, got proj=%v v=%+v", proj["B_solo"], verdicts["B_solo"])
	}
	// Standalone U_child depending on Unknown MUST NOT stay Current/Usable.
	if proj["U_child"] != knowledge.Unknown || verdicts["U_child"].Usable {
		t.Errorf("P7-L2-01: U_child depending on Unknown must clamp to Unknown/Usable=false, got proj=%v v=%+v", proj["U_child"], verdicts["U_child"])
	}

	// (2) StatusQualified MUST project to Stale / Usable=false (Core runtime/cognitive_assessment.go:144).
	inputsQual := []CoreNodeAssessmentInput{
		{
			Node:              knowledge.Node{ID: "qual_node", Version: 1, Status: knowledge.StatusQualified, Scope: scope, Assertion: aWal},
			BaseApplicability: knowledge.Current,
		},
		{
			Node:              knowledge.Node{ID: "active_peer", Version: 1, Status: "active", Scope: scope, Assertion: aDel},
			BaseApplicability: knowledge.Current,
		},
	}
	vQ, projQ, err := ExtendCoreAssessment(inputsQual, nil, nil)
	if err != nil {
		t.Fatalf("ExtendCoreAssessment(StatusQualified): %v", err)
	}
	if projQ["qual_node"] != knowledge.Stale || vQ["qual_node"].Usable {
		t.Errorf("P7-L2-01: StatusQualified must project Stale/Usable=false, got proj=%v v=%+v", projQ["qual_node"], vQ["qual_node"])
	}
	if projQ["active_peer"] != knowledge.Current || !vQ["active_peer"].Usable {
		t.Errorf("P7-L2-01: inactive StatusQualified node must not contest active_peer, got proj=%v v=%+v", projQ["active_peer"], vQ["active_peer"])
	}

	// (3) Experience.Origin.Source.SessionID MUST be captured in ProvenanceSessions & withheld when fenced.
	inputsExp := []CoreNodeAssessmentInput{
		{
			Node: knowledge.Node{
				ID: "exp_node", Version: 1, Status: "active", Scope: scope,
				SessionID: "s_clean_writer",
				Experience: &knowledge.Experience{
					Origin: knowledge.ExperienceOrigin{
						Source: knowledge.SourceRef{SessionID: "s_exp_origin_secret"},
					},
				},
			},
			BaseApplicability: knowledge.Current,
		},
	}
	vE, projE, err := ExtendCoreAssessment(inputsExp, map[string]bool{"s_exp_origin_secret": true}, nil)
	if err != nil {
		t.Fatalf("ExtendCoreAssessment(ExperienceOrigin): %v", err)
	}
	if vE["exp_node"].Privacy != PrivacyWithheld || vE["exp_node"].Usable || projE["exp_node"] != knowledge.Withdrawn {
		t.Errorf("P7-L2-01: fenced Experience.Origin.Source.SessionID was not withheld: proj=%v v=%+v", projE["exp_node"], vE["exp_node"])
	}
}

// TestReadiness_P7L202_CleanNonStaleClauseUpstreamPrivacyWithheld verifies Carbon P7-L2-02:
// an Unknown opponent whose only clauses depend on PrivacyWithheld items MUST NOT trigger
// ContestedUnverified on a clean Applicable peer.
func TestReadiness_P7L202_CleanNonStaleClauseUpstreamPrivacyWithheld(t *testing.T) {
	items := []EpistemicItem{
		{
			ID:                 "P_clean",
			Version:            "v1",
			ClaimKey:           "k1",
			ClaimValue:         "val_p",
			EvidenceRank:       3,
			ProvenanceSessions: []string{"s_clean"},
			Justifications:     [][]belief.Locator{{{Kind: belief.File, Ref: "a", Pin: "ok"}}},
		},
		{
			ID:                 "dep_fenced",
			Version:            "v1",
			ProvenanceSessions: []string{"s_fenced"},
			Justifications:     [][]belief.Locator{{{Kind: belief.Check, Ref: "chk_unk"}}},
		},
		{
			ID:                 "N_clean_writer_unk",
			Version:            "v1",
			ClaimKey:           "k1",
			ClaimValue:         "val_n",
			EvidenceRank:       3,
			ProvenanceSessions: []string{"s_clean"},
			Justifications:     [][]belief.Locator{{{Kind: belief.Item, Ref: "dep_fenced", Pin: "v1"}}},
		},
	}
	g, err := NewEpistemicGraph(items, true)
	if err != nil {
		t.Fatalf("NewEpistemicGraph: %v", err)
	}
	snap := &EvidenceSnapshot{
		Consistent:     true,
		Files:          map[string]belief.FileState{"a": {Exists: true, Hashable: true, Blob: "ok"}},
		Checks:         map[string]belief.CheckState{"chk_unk": {Known: false}},
		Versions:       map[string]string{"P_clean": "v1", "dep_fenced": "v1", "N_clean_writer_unk": "v1"},
		FencedSessions: map[string]bool{"s_fenced": true},
	}
	verdicts, _ := EvalSnapshot(g, snap)
	if !verdicts["P_clean"].Usable {
		t.Fatalf("expected P_clean Usable=true, got %+v", verdicts["P_clean"])
	}
	if verdicts["P_clean"].ContestedUnverified {
		t.Errorf("P7-L2-02: clean P_clean had ContestedUnverified=true leaked from opponent depending solely on PrivacyWithheld dep_fenced")
	}

	// Positive control: adding a second clean non-fenced unknown clause on N_clean_writer_unk MUST set ContestedUnverified=true.
	items[2].Justifications = append(items[2].Justifications, []belief.Locator{{Kind: belief.Check, Ref: "chk_unk"}})
	g2, err := NewEpistemicGraph(items, true)
	if err != nil {
		t.Fatalf("NewEpistemicGraph(2): %v", err)
	}
	v2, _ := EvalSnapshot(g2, snap)
	if !v2["P_clean"].ContestedUnverified {
		t.Errorf("P7-L2-02 positive control: clean unknown clause on opponent should set ContestedUnverified=true")
	}
}

type stubSnapWorld struct {
	snap *EvidenceSnapshot
}

func (s *stubSnapWorld) AcquireSnapshot(_ context.Context, _ SnapshotKeys) (*EvidenceSnapshot, error) {
	return s.snap, nil
}

func (s *stubSnapWorld) ValidateExposure(_ context.Context, _ SnapshotRevision, _ []string) error {
	return nil
}

// TestReadiness_L2P609_OversizedDiagnosticAndResourceBoundsFailClosed verifies:
//  1. Diagnostic graphs exceeding MaxGraphItems or MaxGraphLocators (enforceBounds=false) are rejected by EvalWithExposureGate.
//  2. Deep chains exceeding MaxGraphDistinctSessions or MaxSourceClosureEntries fail closed in EvalWithExposureGate with ErrResourceLimitExceeded.
func TestReadiness_L2P609_OversizedDiagnosticAndResourceBoundsFailClosed(t *testing.T) {
	// (1) 16,385 items admitted with enforceBounds=false MUST fail closed in EvalWithExposureGate!
	manyItems := make([]EpistemicItem, MaxGraphItems+1)
	for i := range manyItems {
		manyItems[i] = EpistemicItem{
			ID:             fmt.Sprintf("it_%d", i),
			Version:        "v1",
			Justifications: [][]belief.Locator{{{Kind: belief.File, Ref: "f1", Pin: "ok"}}},
		}
	}
	gBig, err := NewEpistemicGraph(manyItems, false)
	if err != nil {
		t.Fatalf("diagnostic NewEpistemicGraph(16385, false) failed: %v", err)
	}
	sw := &stubSnapWorld{snap: &EvidenceSnapshot{
		Consistent: true,
		Files:      map[string]belief.FileState{"f1": {Exists: true, Hashable: true, Blob: "ok"}},
	}}
	vBig, _, err := EvalWithExposureGate(context.Background(), gBig, sw)
	if !errors.Is(err, ErrSupportBoundExceeded) {
		t.Fatalf("L2-P6-09: EvalWithExposureGate MUST reject >MaxGraphItems diagnostic graph with ErrSupportBoundExceeded, got %v", err)
	}
	if vBig["it_0"].Usable || vBig["it_0"].SnapshotVerified {
		t.Errorf("L2-P6-09: failed-closed oversized graph leaked Usable/SnapshotVerified: %+v", vBig["it_0"])
	}

	// (2) Distinct session chain exceeding MaxSourceClosureEntries (800 items * 800 distinct sessions => ~320,400 entries > 262,144)
	// MUST fail closed in EvalWithExposureGate with ErrResourceLimitExceeded.
	const chainN = 800
	chain := make([]EpistemicItem, chainN)
	versions := make(map[string]string, chainN)
	for i := 0; i < chainN; i++ {
		id := fmt.Sprintf("c_%d", i)
		versions[id] = "v1"
		var just [][]belief.Locator
		if i == 0 {
			just = [][]belief.Locator{{{Kind: belief.File, Ref: "f1", Pin: "ok"}}}
		} else {
			just = [][]belief.Locator{{{Kind: belief.Item, Ref: fmt.Sprintf("c_%d", i-1), Pin: "v1"}}}
		}
		chain[i] = EpistemicItem{
			ID:                 id,
			Version:            "v1",
			ProvenanceSessions: []string{fmt.Sprintf("s_%d", i)},
			Justifications:     just,
		}
	}
	gChain, err := NewEpistemicGraph(chain, true)
	if err != nil {
		t.Fatalf("NewEpistemicGraph(chain): %v", err)
	}
	swChain := &stubSnapWorld{snap: &EvidenceSnapshot{
		Consistent: true,
		Files:      map[string]belief.FileState{"f1": {Exists: true, Hashable: true, Blob: "ok"}},
		Versions:   versions,
	}}
	vChain, _, err := EvalWithExposureGate(context.Background(), gChain, swChain)
	if !errors.Is(err, ErrResourceLimitExceeded) {
		t.Fatalf("deep-chain resource bound: expected ErrResourceLimitExceeded, got %v", err)
	}
	for _, id := range []string{"c_0", "c_799"} {
		if vChain[id].Usable || vChain[id].SnapshotConsistent || vChain[id].SnapshotVerified {
			t.Errorf("deep-chain fail-closed violated for %s: %+v", id, vChain[id])
		}
	}
}

type mapDerivedWorld map[string][]string

func (m mapDerivedWorld) SessionDerivedFrom(sessionID string) []string { return m[sessionID] }

// TestReadiness_L2P608_ExpandSessionKeysAndRevokedMissingObs verifies L2-P6-08 helper & Obs Revoked parity.
func TestReadiness_L2P608_ExpandSessionKeysAndRevokedMissingObs(t *testing.T) {
	dw := mapDerivedWorld{
		"s_child":       {"s_parent"},
		"s_parent":      {"s_grandparent"},
		"s_grandparent": {"s_child"}, // cycle safety
	}
	got := ExpandSessionKeys([]string{"s_child"}, dw)
	want := []string{"s_child", "s_grandparent", "s_parent"}
	if !slices.Equal(got, want) {
		t.Fatalf("ExpandSessionKeys: got %v, want %v", got, want)
	}

	// Revoked + physically missing Obs returns LogicStale (matching File/Check/Item).
	g, err := NewEpistemicGraph([]EpistemicItem{{
		ID:             "obs_rev",
		Version:        "v1",
		Justifications: [][]belief.Locator{{{Kind: belief.Obs, Ref: "s1:9"}}},
	}}, true)
	if err != nil {
		t.Fatalf("NewEpistemicGraph: %v", err)
	}
	loc := belief.Locator{Kind: belief.Obs, Ref: "s1:9"}
	snap := &EvidenceSnapshot{
		Consistent: true,
		ObsExists:  map[string]bool{},
		Revoked:    map[string]bool{loc.Key(): true},
	}
	v, _ := EvalSnapshot(g, snap)
	if v["obs_rev"].Logical != LogicStale || v["obs_rev"].Usable {
		t.Errorf("revoked+missing Obs expected LogicStale/Usable=false, got %+v", v["obs_rev"])
	}
}

// TestReadiness_P6AUDL403_MissingLineageFailClosed verifies that omitting LineageRoot at either
// origin synthesis or interventional feedback fails closed and NEVER promotes Candidate -> Validated.
func TestReadiness_P6AUDL403_MissingLineageFailClosed(t *testing.T) {
	calls := []monitor.Call{
		{Batch: 1, Tool: "bash", Args: "pytest tests/test_s.py", Result: "ModuleNotFoundError: No module named 'scipy'", Outcome: monitor.Failed},
		{Batch: 2, Tool: "read_file", Args: "path: pyproject.toml", Result: "dependencies = ['numpy'] # missing scipy", Outcome: monitor.OK},
		{Batch: 3, Tool: "edit_file", Args: "path: pyproject.toml", Result: "ok", Outcome: monitor.OK, Mutating: true},
		{Batch: 4, Tool: "bash", Args: "pytest tests/test_s.py", Result: "1 passed", Outcome: monitor.OK},
	}
	pre := []knowledge.Assertion{{Kind: "file_exists", Target: "pyproject.toml", Value: "present"}}
	ver := knowledge.Assertion{Kind: "symbol_signature", Target: "tests/test_s.py", Key: "suite", Value: "passed"}
	now := time.Date(2026, 12, 3, 14, 0, 0, 0, time.UTC)

	// (1) Origin has LineageRoot, feedback omits LineageRoot -> MUST fail closed (stay SchemaCandidate).
	ep1, ok := ExtractContrastiveEpisode("sess_child_a", calls, pre, ver)
	if !ok {
		t.Fatalf("expected episode")
	}
	ep1.LineageRoot = "root_shared_1"
	sc1, err := SynthesizeSchema(ep1)
	if err != nil {
		t.Fatalf("SynthesizeSchema: %v", err)
	}
	ApplyInterventionalFeedbackWithPolicy(&sc1, InterventionalFeedback{
		SessionID:       "sess_child_b",
		LineageRoot:     "", // omitted!
		ProbeMatched:    true,
		RepairAttempted: true,
		VerifiedSuccess: true,
		ObservedAt:      now,
	})
	if sc1.State != SchemaCandidate {
		t.Fatalf("P6-AUD-L4-03: omitting fb.LineageRoot MUST fail closed (stay Candidate), got %s", sc1.State)
	}

	// (2) Origin omits LineageRoot -> even if feedback provides a LineageRoot, origin lineage is unknown so MUST fail closed.
	ep2, _ := ExtractContrastiveEpisode("sess_unknown_orig", calls, pre, ver)
	ep2.LineageRoot = ""
	sc2, err := SynthesizeSchema(ep2)
	if err != nil {
		t.Fatalf("SynthesizeSchema(2): %v", err)
	}
	ApplyInterventionalFeedbackWithPolicy(&sc2, InterventionalFeedback{
		SessionID:       "sess_other",
		LineageRoot:     "root_other",
		ProbeMatched:    true,
		RepairAttempted: true,
		VerifiedSuccess: true,
		ObservedAt:      now,
	})
	if sc2.State != SchemaCandidate {
		t.Fatalf("P6-AUD-L4-03: missing origin LineageRoot MUST fail closed (stay Candidate), got %s", sc2.State)
	}

	// (3) Positive control: both origin and feedback have distinct explicit LineageRoot -> promotes to SchemaValidated.
	ApplyInterventionalFeedbackWithPolicy(&sc1, InterventionalFeedback{
		SessionID:       "sess_indep_ok",
		LineageRoot:     "root_independent_ok",
		ProbeMatched:    true,
		RepairAttempted: true,
		VerifiedSuccess: true,
		ObservedAt:      now,
	})
	if sc1.State != SchemaValidated {
		t.Fatalf("P6-AUD-L4-03 positive control: distinct explicit LineageRoots should promote to SchemaValidated, got %s", sc1.State)
	}
}
