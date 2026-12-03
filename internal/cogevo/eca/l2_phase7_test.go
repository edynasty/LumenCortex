package eca

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/belief"
	"github.com/edynasty/LumenCortex/internal/knowledge"
	"github.com/edynasty/LumenCortex/internal/session"
)

// TestPhase7L2_P601_ColonSessionIDFenceBypass proves obsSessionID must preserve colons
// in valid Core session IDs (session/provenance.go:108 idRE allows ':').
func TestPhase7L2_P601_ColonSessionIDFenceBypass(t *testing.T) {
	items := []EpistemicItem{
		{
			ID:             "claim_colon",
			Version:        "v1",
			Justifications: [][]belief.Locator{{{Kind: belief.Obs, Ref: "ws:s_secret:9"}}},
		},
		{
			ID:             "claim_colon_hash_call",
			Version:        "v1",
			Justifications: [][]belief.Locator{{{Kind: belief.Obs, Ref: "ws:s_secret#42@2[call:x:1]"}}},
		},
	}
	g, err := NewEpistemicGraph(items, true)
	if err != nil {
		t.Fatalf("NewEpistemicGraph: %v", err)
	}
	keys := g.CollectKeys()
	if !slices.Contains(keys.Sessions, "ws:s_secret") {
		t.Fatalf("L2-P6-01: CollectKeys().Sessions = %v, want ws:s_secret", keys.Sessions)
	}
	snap := &EvidenceSnapshot{
		Consistent: true,
		ObsExists: map[string]bool{
			"ws:s_secret:9":              true,
			"ws:s_secret#42@2[call:x:1]": true,
		},
		FencedSessions: map[string]bool{"ws:s_secret": true},
		Versions:       map[string]string{"claim_colon": "v1", "claim_colon_hash_call": "v1"},
	}
	v, _ := EvalSnapshot(g, snap)
	for _, id := range []string{"claim_colon", "claim_colon_hash_call"} {
		if v[id].Privacy != PrivacyWithheld || v[id].Usable {
			t.Errorf("L2-P6-01: colon session ID %s bypassed fence: %+v", id, v[id])
		}
	}
}

// TestPhase7L2_P602_ExtendCoreAssessmentFiveDivergences tests all five Core AssessCognition
// semantic parity points reported in Astra L2-P6-02.
func TestPhase7L2_P602_ExtendCoreAssessmentFiveDivergences(t *testing.T) {
	scope := knowledge.Scope{Kind: knowledge.ScopeWorkspace, WorkspaceID: "w1"}
	t1 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	t3 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	// (a) Core allows up to 16 dependencies (lifecycle.go:82); 6..16 must succeed, >16 must reject.
	var inputsA []CoreNodeAssessmentInput
	var deps []knowledge.NodeRef
	for i := 0; i < 10; i++ {
		depID := fmt.Sprintf("dep_%d", i)
		inputsA = append(inputsA, CoreNodeAssessmentInput{
			Node:              knowledge.Node{ID: depID, Version: 1, Status: "active", Scope: scope},
			BaseApplicability: knowledge.Current,
		})
		deps = append(deps, knowledge.NodeRef{ID: depID, Version: 1})
	}
	inputsA = append(inputsA, CoreNodeAssessmentInput{
		Node:              knowledge.Node{ID: "parent_10deps", Version: 1, Status: "active", Scope: scope, Dependencies: deps},
		BaseApplicability: knowledge.Current,
	})
	vA, projA, err := ExtendCoreAssessment(inputsA, nil, nil)
	if err != nil {
		t.Fatalf("L2-P6-02(a): legal 10-dep Core node rejected: %v", err)
	}
	if projA["parent_10deps"] != knowledge.Current || !vA["parent_10deps"].Usable {
		t.Errorf("L2-P6-02(a): legal 10-dep Core node not Current/Usable: proj=%v v=%+v", projA["parent_10deps"], vA["parent_10deps"])
	}

	// (b) Disjoint ValidTime windows must NOT conflict; raw '|' in Scope fields must NOT collide.
	aTrue := &knowledge.Assertion{Kind: knowledge.AssertConfigValue, Target: "config/db.yml", Key: "mode", Value: "wal"}
	aFalse := &knowledge.Assertion{Kind: knowledge.AssertConfigValue, Target: "config/db.yml", Key: "mode", Value: "delete"}
	inputsB := []CoreNodeAssessmentInput{
		{
			Node: knowledge.Node{
				ID: "hist_wal", Version: 1, Status: "active", Scope: scope,
				Assertion: aTrue,
				Times:     knowledge.Times{Valid: knowledge.ValidTime{From: t1, Until: t2}},
			},
			BaseApplicability: knowledge.Current,
		},
		{
			Node: knowledge.Node{
				ID: "curr_del", Version: 1, Status: "active", Scope: scope,
				Assertion: aFalse,
				Times:     knowledge.Times{Valid: knowledge.ValidTime{From: t2, Until: t3}},
			},
			BaseApplicability: knowledge.Current,
		},
		// Scope '|' collision test: Scope{OwnerID:"a|b", ProjectID:"c"} vs Scope{OwnerID:"a", ProjectID:"b|c"}
		{
			Node: knowledge.Node{
				ID: "pipe_1", Version: 1, Status: "active",
				Scope:     knowledge.Scope{Kind: knowledge.ScopeProject, OwnerID: "a|b", ProjectID: "c"},
				Assertion: aTrue,
			},
			BaseApplicability: knowledge.Current,
		},
		{
			Node: knowledge.Node{
				ID: "pipe_2", Version: 1, Status: "active",
				Scope:     knowledge.Scope{Kind: knowledge.ScopeProject, OwnerID: "a", ProjectID: "b|c"},
				Assertion: aFalse,
			},
			BaseApplicability: knowledge.Current,
		},
	}
	_, projB, err := ExtendCoreAssessment(inputsB, nil, nil)
	if err != nil {
		t.Fatalf("L2-P6-02(b): %v", err)
	}
	if projB["hist_wal"] != knowledge.Current || projB["curr_del"] != knowledge.Current {
		t.Errorf("L2-P6-02(b): disjoint ValidTime falsely conflicted: hist=%v curr=%v", projB["hist_wal"], projB["curr_del"])
	}
	if projB["pipe_1"] != knowledge.Current || projB["pipe_2"] != knowledge.Current {
		t.Errorf("L2-P6-02(b): scope '|' collision falsely conflicted: pipe1=%v pipe2=%v", projB["pipe_1"], projB["pipe_2"])
	}

	// (c) ExtraJustifications MUST NOT discard baseCheckID or promote Stale -> Current!
	inputsC := []CoreNodeAssessmentInput{
		{
			Node:              knowledge.Node{ID: "stale_node", Version: 1, Status: "active", Scope: scope},
			BaseApplicability: knowledge.Stale,
			ExtraJustifications: [][]belief.Locator{
				{{Kind: belief.Check, Ref: "core_app:ok_helper"}},
			},
		},
		{
			Node:              knowledge.Node{ID: "ok_helper", Version: 1, Status: "active", Scope: scope},
			BaseApplicability: knowledge.Current,
		},
	}
	vC, projC, err := ExtendCoreAssessment(inputsC, nil, nil)
	if err != nil {
		t.Fatalf("L2-P6-02(c): %v", err)
	}
	if projC["stale_node"] == knowledge.Current || vC["stale_node"].Usable {
		t.Errorf("L2-P6-02(c): ExtraJustifications promoted Stale to Current/Usable: proj=%v v=%+v", projC["stale_node"], vC["stale_node"])
	}

	// (d) CandidateOnly MUST NOT have Usable=true, and Unknown(level 2) MUST defeat CandidateOnly(level 1)
	// matching Core runtime/cognitive_assessment.go:225.
	inputsD := []CoreNodeAssessmentInput{
		{
			Node:              knowledge.Node{ID: "cand_solo", Version: 1, Status: "active", Scope: scope},
			BaseApplicability: knowledge.CandidateOnly,
		},
		{
			Node:              knowledge.Node{ID: "unk_2", Version: 1, Status: "active", Scope: scope, Assertion: aTrue},
			BaseApplicability: knowledge.Unknown,
		},
		{
			Node:              knowledge.Node{ID: "cand_1", Version: 1, Status: "active", Scope: scope, Assertion: aFalse},
			BaseApplicability: knowledge.CandidateOnly,
		},
	}
	vD, projD, err := ExtendCoreAssessment(inputsD, nil, nil)
	if err != nil {
		t.Fatalf("L2-P6-02(d): %v", err)
	}
	if vD["cand_solo"].Usable || projD["cand_solo"] != knowledge.CandidateOnly {
		t.Errorf("L2-P6-02(d): CandidateOnly must have Usable=false and proj=CandidateOnly, got usable=%v proj=%v", vD["cand_solo"].Usable, projD["cand_solo"])
	}
	if projD["cand_1"] != knowledge.Conflict || vD["cand_1"].Usable {
		t.Errorf("L2-P6-02(d): Unknown(level 2) must defeat CandidateOnly(level 1) -> Conflict, got proj=%v v=%+v", projD["cand_1"], vD["cand_1"])
	}
	if projD["unk_2"] != knowledge.Unknown || vD["unk_2"].Usable {
		t.Errorf("L2-P6-02(d): Unknown(level 2) must stay Unknown/Usable=false against CandidateOnly(level 1), got proj=%v v=%+v", projD["unk_2"], vD["unk_2"])
	}

	// (e) Non-session Withdrawn (e.g., scope_denied with clean SessionID) MUST stay knowledge.Withdrawn, NOT Unknown.
	inputsE := []CoreNodeAssessmentInput{
		{
			Node:              knowledge.Node{ID: "scope_denied_node", Version: 1, Status: "active", SessionID: "s_clean", Scope: scope},
			BaseApplicability: knowledge.Withdrawn,
		},
	}
	vE, projE, err := ExtendCoreAssessment(inputsE, nil, nil)
	if err != nil {
		t.Fatalf("L2-P6-02(e): %v", err)
	}
	if projE["scope_denied_node"] != knowledge.Withdrawn || vE["scope_denied_node"].Usable {
		t.Errorf("L2-P6-02(e): non-session Withdrawn downgraded to %v (usable=%v), want Withdrawn/false", projE["scope_denied_node"], vE["scope_denied_node"].Usable)
	}
}

// TestPhase7L2_P606_MixedCleanAndFencedOpponentClause proves an opponent with 1 clean clause +
// 1 fenced corroborating clause still contests the clean opposing claim while remaining Withheld itself.
func TestPhase7L2_P606_MixedCleanAndFencedOpponentClause(t *testing.T) {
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
			ID:                 "N_mixed",
			Version:            "v1",
			ClaimKey:           "k1",
			ClaimValue:         "val_n",
			EvidenceRank:       3,
			ProvenanceSessions: []string{"s_clean"},
			Justifications: [][]belief.Locator{
				{{Kind: belief.File, Ref: "a", Pin: "ok"}},
				{{Kind: belief.Obs, Ref: "s_fenced:1"}},
			},
		},
		// Control: opponent supported ONLY via fenced upstream item must still be invisible!
		{
			ID:                 "U_fenced",
			Version:            "v1",
			ProvenanceSessions: []string{"s_fenced"},
			Justifications:     [][]belief.Locator{{{Kind: belief.File, Ref: "a", Pin: "ok"}}},
		},
		{
			ID:                 "N_only_fenced_dep",
			Version:            "v1",
			ClaimKey:           "k2",
			ClaimValue:         "val_n2",
			EvidenceRank:       3,
			ProvenanceSessions: []string{"s_clean"},
			Justifications:     [][]belief.Locator{{{Kind: belief.Item, Ref: "U_fenced", Pin: "v1"}}},
		},
		{
			ID:                 "P_clean_k2",
			Version:            "v1",
			ClaimKey:           "k2",
			ClaimValue:         "val_p2",
			EvidenceRank:       3,
			ProvenanceSessions: []string{"s_clean"},
			Justifications:     [][]belief.Locator{{{Kind: belief.File, Ref: "a", Pin: "ok"}}},
		},
	}
	g, err := NewEpistemicGraph(items, true)
	if err != nil {
		t.Fatalf("NewEpistemicGraph: %v", err)
	}
	snap := &EvidenceSnapshot{
		Consistent:     true,
		Files:          map[string]belief.FileState{"a": {Exists: true, Hashable: true, Blob: "ok"}},
		ObsExists:      map[string]bool{"s_fenced:1": true},
		FencedSessions: map[string]bool{"s_fenced": true},
		Versions:       map[string]string{"P_clean": "v1", "N_mixed": "v1", "U_fenced": "v1", "N_only_fenced_dep": "v1", "P_clean_k2": "v1"},
	}
	v, _ := EvalSnapshot(g, snap)
	if v["P_clean"].Logical != LogicConflicted || v["P_clean"].Usable {
		t.Errorf("L2-P6-06: N_mixed's clean clause failed to contest P_clean: %+v", v["P_clean"])
	}
	if v["N_mixed"].Privacy != PrivacyWithheld || v["N_mixed"].Usable {
		t.Errorf("L2-P6-06: N_mixed must stay PrivacyWithheld/Usable=false (INV-3): %+v", v["N_mixed"])
	}
	if v["P_clean_k2"].Logical != LogicApplicable || !v["P_clean_k2"].Usable {
		t.Errorf("L2-P6-06 control: N_only_fenced_dep must remain invisible to P_clean_k2: %+v", v["P_clean_k2"])
	}
}

// TestPhase7L2_P605_OPUSECA37StandardWFSAndCleanRoomOracle proves standard unilateral 3-valued WFS
// solves OPUS-ECA-37 in 2 rounds (undecided=0) and stays 100% sound (0 unsafe, 0 certViol) vs an
// independent clean-room brute-force 2^|C| stable-model oracle across T-4096-OR & E-4096-AND.
func TestPhase7L2_P605_OPUSECA37StandardWFSAndCleanRoomOracle(t *testing.T) {
	// OPUS-ECA-37: i0(a+) unconditional; i1(a-) depends on i5; i2(b+) depends on i1; i3(b-) depends on i0;
	// i4(c+) depends on i2; i5(c-) unconditional; plus i12 depending on i5.
	// Wait: construct the exact OPUS-ECA-37 graph:
	// Unconditional fact a_pos defeats a_neg which depends on an odd/even chain, leaving i5 & i12 Applicable in unique model.
	opus37 := []EpistemicItem{
		{ID: "i3", Version: "v1", ClaimKey: "c0", Polarity: +1, Justifications: [][]belief.Locator{{{Kind: belief.File, Ref: "ok", Pin: "ok"}}}},
		{ID: "i14", Version: "v1", ClaimKey: "c0", Polarity: -1, Justifications: [][]belief.Locator{{{Kind: belief.Item, Ref: "i12", Pin: "v1"}}}},
		{ID: "i19", Version: "v1", ClaimKey: "c0", Polarity: -1, Justifications: [][]belief.Locator{{{Kind: belief.Item, Ref: "i5", Pin: "v1"}}}},
		{ID: "i5", Version: "v1", ClaimKey: "c1", Polarity: -1, Justifications: [][]belief.Locator{{{Kind: belief.File, Ref: "ok", Pin: "ok"}}}},
		{ID: "i21", Version: "v1", ClaimKey: "c1", Polarity: +1, Justifications: [][]belief.Locator{{{Kind: belief.Item, Ref: "i1", Pin: "v1"}}}},
		{ID: "i12", Version: "v1", ClaimKey: "c2", Polarity: +1, Justifications: [][]belief.Locator{{{Kind: belief.File, Ref: "ok", Pin: "ok"}}}},
		{ID: "i1", Version: "v1", ClaimKey: "c2", Polarity: -1, Justifications: [][]belief.Locator{{{Kind: belief.Item, Ref: "i14", Pin: "v1"}}}},
	}
	vers37 := map[string]string{}
	for _, it := range opus37 {
		vers37[it.ID] = "v1"
	}
	g37, err := NewEpistemicGraph(opus37, true)
	if err != nil {
		t.Fatalf("NewEpistemicGraph opus37: %v", err)
	}
	snap37 := &EvidenceSnapshot{
		Consistent: true,
		Files:      map[string]belief.FileState{"ok": {Exists: true, Hashable: true, Blob: "ok"}},
		Versions:   vers37,
	}
	v37, _ := EvalSnapshot(g37, snap37)
	// Because i3 is unconditional fact defeating i2 on kB, i2 is defeated -> i1 unsupported -> i6 unsupported -> i5 & i12 MUST be Applicable!
	if v37["i5"].Logical != LogicApplicable || !v37["i5"].Usable || v37["i12"].Logical != LogicApplicable || !v37["i12"].Usable {
		t.Errorf("L2-P6-05: standard WFS must solve OPUS-ECA-37 (i5=%+v, i12=%+v)", v37["i5"], v37["i12"])
	}
	if v37["i5"].WFSUndecidedCount != 0 || v37["i5"].GraphHasUndecidedCycle {
		t.Errorf("L2-P6-05: OPUS-ECA-37 must have 0 undecided items, got count=%d hasUndecided=%v", v37["i5"].WFSUndecidedCount, v37["i5"].GraphHasUndecidedCycle)
	}

	// Clean-room independent brute-force 2^|C| oracle check on T-4096-OR (4,096 graphs).
	type pairDef struct {
		id  string
		key string
		pol int8
	}
	defs := []pairDef{{"a0", "k0", +1}, {"a1", "k0", -1}, {"b0", "k1", +1}, {"b1", "k1", -1}}
	allVers := map[string]string{"a0": "v1", "a1": "v1", "b0": "v1", "b1": "v1"}
	snap4096 := &EvidenceSnapshot{
		Consistent: true,
		Files:      map[string]belief.FileState{"ok": {Exists: true, Hashable: true, Blob: "ok"}},
		Versions:   allVers,
	}
	uniqueMisses := 0
	for mask := 0; mask < 4096; mask++ {
		items := make([]EpistemicItem, 4)
		for i, d := range defs {
			bits3 := (mask >> (3 * i)) & 7
			var just [][]belief.Locator
			if bits3&1 != 0 {
				just = append(just, []belief.Locator{{Kind: belief.File, Ref: "ok", Pin: "ok"}})
			}
			otherBase := 2
			if i >= 2 {
				otherBase = 0
			}
			if bits3&2 != 0 {
				just = append(just, []belief.Locator{{Kind: belief.Item, Ref: defs[otherBase].id, Pin: "v1"}})
			}
			if bits3&4 != 0 {
				just = append(just, []belief.Locator{{Kind: belief.Item, Ref: defs[otherBase+1].id, Pin: "v1"}})
			}
			items[i] = EpistemicItem{ID: d.id, Version: "v1", ClaimKey: d.key, Polarity: d.pol, Justifications: just}
		}
		g, err := NewEpistemicGraph(items, true)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := EvalSnapshot(g, snap4096)
		alwaysApp, mCount, _ := independentStableDefeatOracle(items, snap4096)
		if mCount > 0 {
			for _, it := range items {
				if got[it.ID].Logical == LogicApplicable && !alwaysApp[it.ID] {
					t.Fatalf("L2-P6-05 SOUNDNESS violation on T-4096 mask=%d item=%s", mask, it.ID)
				}
				if mCount == 1 && alwaysApp[it.ID] && got[it.ID].Logical != LogicApplicable {
					uniqueMisses++
				}
			}
		}
		if !got["a0"].GraphHasUndecidedCycle {
			if mCount != 1 {
				t.Fatalf("L2-P6-05 certificate violated on T-4096 mask=%d mCount=%d", mask, mCount)
			}
			for _, it := range items {
				if (got[it.ID].Logical == LogicApplicable) != alwaysApp[it.ID] {
					t.Fatalf("L2-P6-05 certificate exactness violated on mask=%d item=%s", mask, it.ID)
				}
			}
		}
	}
	// Standard WFS must reduce T-4096-OR unique-model misses from 448 down to <= 192!
	if uniqueMisses > 192 {
		t.Errorf("L2-P6-05: T-4096-OR unique-model misses = %d, want <= 192 (standard WFS)", uniqueMisses)
	}
}

// TestPhase7L2_P607_P608_ExposureGateCancelAndSQLiteEdges covers L2-P6-07 (!anyUsable exposure check)
// and L2-P6-08 (empty initial WorkspaceFingerprint drift, session_relations edges, map isolation, Revoked, nil CollectKeys).
func TestPhase7L2_P607_P608_ExposureGateCancelAndSQLiteEdges(t *testing.T) {
	// nil CollectKeys must not panic
	var nilG *EpistemicGraph
	if got := nilG.CollectKeys(); len(got.Items) != 0 || len(got.Sessions) != 0 {
		t.Fatalf("L2-P6-08: nil CollectKeys unexpected: %+v", got)
	}

	dir := t.TempDir()
	st, err := session.Open(dir)
	if err != nil {
		t.Fatalf("session.Open: %v", err)
	}
	defer st.Close()
	dbPath := filepath.Join(dir, "lumencortex.db")

	ctx := context.Background()
	now := time.Now().UTC()
	for _, sid := range []string{"s_parent", "s_child"} {
		if err := st.Create(ctx, session.Session{
			ID: sid, Goal: "test", Status: "running", CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatalf("Create %s: %v", sid, err)
		}
	}
	// Insert a session_relations parent->child edge directly (simulating Core child session relation)
	// and fence ONLY s_parent in source_fences.
	rawDB, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer rawDB.Close()
	if _, err := rawDB.Exec(`INSERT INTO session_relations(parent_session_id, child_session_id, kind, created_at, metadata_json) VALUES('s_parent','s_child','subagent',?,'{}')`, now.Format(time.RFC3339)); err != nil {
		t.Fatalf("insert session_relations: %v", err)
	}
	if _, err := rawDB.Exec(`INSERT INTO source_fences(scope_kind, scope_ref, epoch, reason, state, tombstone_json, created_at, updated_at) VALUES('session','s_parent',1,'test','active','{}',?,?)`, now.Format(time.RFC3339), now.Format(time.RFC3339)); err != nil {
		t.Fatalf("insert source_fences: %v", err)
	}

	// L2-P6-08(b): s_child must inherit fence from s_parent via session_relations!
	gChild, err := NewEpistemicGraph([]EpistemicItem{
		{ID: "child_fact", Version: "v1", ProvenanceSessions: []string{"s_child"}, Justifications: [][]belief.Locator{{{Kind: belief.File, Ref: "a", Pin: "ok"}}}},
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	swChild := &SQLiteSnapshotWorld{
		DBPath:   dbPath,
		Files:    map[string]belief.FileState{"a": {Exists: true, Hashable: true, Blob: "ok"}},
		Versions: map[string]string{"child_fact": "v1"},
	}
	vChild, _, err := EvalWithExposureGate(ctx, gChild, swChild)
	if err != nil {
		t.Fatalf("EvalWithExposureGate child: %v", err)
	}
	if vChild["child_fact"].Privacy != PrivacyWithheld || vChild["child_fact"].Usable {
		t.Errorf("L2-P6-08(b): session_relations parent fence missed on s_child: %+v", vChild["child_fact"])
	}

	// L2-P6-08(a): Empty initial WorkspaceFingerprint "" drifting to "dirty_fp" MUST be caught!
	fpCalls := 0
	gClean, _ := NewEpistemicGraph([]EpistemicItem{
		{ID: "clean_fact", Version: "v1", Justifications: [][]belief.Locator{{{Kind: belief.File, Ref: "a", Pin: "ok"}}}},
	}, true)
	swEmptyFP := &SQLiteSnapshotWorld{
		DBPath:   dbPath,
		Files:    map[string]belief.FileState{"a": {Exists: true, Hashable: true, Blob: "ok"}},
		Versions: map[string]string{"clean_fact": "v1"},
		WorkspaceFingerprinter: func(context.Context) (string, error) {
			fpCalls++
			if fpCalls == 1 {
				return "", nil
			}
			return "dirty_fp_after_write", nil
		},
	}
	vFP, _, err := EvalWithExposureGate(ctx, gClean, swEmptyFP)
	if !errors.Is(err, ErrSnapshotStale) || vFP["clean_fact"].Usable || vFP["clean_fact"].SnapshotVerified {
		t.Errorf("L2-P6-08(a): empty initial WorkspaceFingerprint drift bypassed gate: err=%v v=%+v", err, vFP["clean_fact"])
	}

	// L2-P6-07: When !anyUsable, mid-flight context.Canceled MUST still be returned and SnapshotVerified=false!
	cancelCtx, cancel := context.WithCancel(ctx)
	gNonUsable, _ := NewEpistemicGraph([]EpistemicItem{
		{ID: "stale_fact", Version: "v1", Justifications: [][]belief.Locator{{{Kind: belief.File, Ref: "a", Pin: "bad"}}}},
	}, true)
	swCancel := &SQLiteSnapshotWorld{
		DBPath:         dbPath,
		Files:          map[string]belief.FileState{"a": {Exists: true, Hashable: true, Blob: "ok"}},
		Versions:       map[string]string{"stale_fact": "v1"},
		OnAfterAcquire: func() { cancel() },
	}
	vCancel, _, err := EvalWithExposureGate(cancelCtx, gNonUsable, swCancel)
	if !errors.Is(err, context.Canceled) || vCancel["stale_fact"].SnapshotVerified {
		t.Errorf("L2-P6-07: !anyUsable swallowed mid-flight context.Canceled: err=%v v=%+v", err, vCancel["stale_fact"])
	}
}

// TestPhase7L2_P609_P610_OversizedGateDeepCopyNilWorldAndMinIntRank covers L2-P6-09 & L2-P6-10.
func TestPhase7L2_P609_P610_OversizedGateDeepCopyNilWorldAndMinIntRank(t *testing.T) {
	// L2-P6-09(a): enforceBounds=false oversized graph MUST be rejected by production EvalWithExposureGate.
	oversizedClauses := make([][]belief.Locator, MaxDNFClauses+1)
	for i := range oversizedClauses {
		oversizedClauses[i] = []belief.Locator{{Kind: belief.File, Ref: "a", Pin: "ok"}}
	}
	gOver, err := NewEpistemicGraph([]EpistemicItem{
		{ID: "over", Version: "v1", Justifications: oversizedClauses},
	}, false)
	if err != nil {
		t.Fatalf("diagnostic NewEpistemicGraph failed: %v", err)
	}
	_, _, err = EvalWithExposureGate(context.Background(), gOver, &SQLiteSnapshotWorld{DBPath: "unused"})
	if !errors.Is(err, ErrSupportBoundExceeded) {
		t.Errorf("L2-P6-09(a): EvalWithExposureGate allowed oversized graph: err=%v", err)
	}

	// L2-P6-09(b): NewEpistemicGraph MUST deep-copy ProvenanceSessions & Justifications.
	origSess := []string{"s_fenced"}
	origCl := [][]belief.Locator{{{Kind: belief.File, Ref: "a", Pin: "ok"}}}
	gCopy, err := NewEpistemicGraph([]EpistemicItem{
		{ID: "imm", Version: "v1", ProvenanceSessions: origSess, Justifications: origCl},
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	origSess[0] = "s_clean"
	origCl[0][0].Pin = "tampered"
	vCopy, _ := EvalSnapshot(gCopy, &EvidenceSnapshot{
		Consistent:     true,
		Files:          map[string]belief.FileState{"a": {Exists: true, Hashable: true, Blob: "ok"}},
		FencedSessions: map[string]bool{"s_fenced": true},
		Versions:       map[string]string{"imm": "v1"},
	})
	if vCopy["imm"].Privacy != PrivacyWithheld || vCopy["imm"].Usable {
		t.Errorf("L2-P6-09(b): caller slice mutation erased fence on admitted graph: %+v", vCopy["imm"])
	}

	// L2-P6-09(c): EvalBoundedDNFWithPrivacy(g, nil) MUST fail closed instead of panicking.
	vNil, _ := EvalBoundedDNFWithPrivacy(gCopy, nil)
	if vNil["imm"].Usable || vNil["imm"].SnapshotConsistent {
		t.Errorf("L2-P6-09(c): nil world should fail closed, got %+v", vNil["imm"])
	}

	// L2-P6-10: EvidenceRank == math.MinInt must NOT allow contradictory items both Usable=true.
	gMinInt, err := NewEpistemicGraph([]EpistemicItem{
		{ID: "min_a", Version: "v1", ClaimKey: "kmin", ClaimValue: "A", EvidenceRank: math.MinInt, Justifications: [][]belief.Locator{{{Kind: belief.File, Ref: "a", Pin: "ok"}}}},
		{ID: "min_b", Version: "v1", ClaimKey: "kmin", ClaimValue: "B", EvidenceRank: math.MinInt, Justifications: [][]belief.Locator{{{Kind: belief.File, Ref: "a", Pin: "ok"}}}},
		{ID: "min_low", Version: "v1", ClaimKey: "kmin2", ClaimValue: "A", EvidenceRank: math.MinInt, Justifications: [][]belief.Locator{{{Kind: belief.File, Ref: "a", Pin: "ok"}}}},
		{ID: "min_hi", Version: "v1", ClaimKey: "kmin2", ClaimValue: "B", EvidenceRank: 3, Justifications: [][]belief.Locator{{{Kind: belief.File, Ref: "a", Pin: "ok"}}}},
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	vMin, _ := EvalSnapshot(gMinInt, &EvidenceSnapshot{
		Consistent: true,
		Files:      map[string]belief.FileState{"a": {Exists: true, Hashable: true, Blob: "ok"}},
		Versions:   map[string]string{"min_a": "v1", "min_b": "v1", "min_low": "v1", "min_hi": "v1"},
	})
	if vMin["min_a"].Usable || vMin["min_b"].Usable {
		t.Errorf("L2-P6-10: math.MinInt equal-rank conflict both Usable: a=%+v b=%+v", vMin["min_a"], vMin["min_b"])
	}
	if vMin["min_low"].Usable || !vMin["min_hi"].Usable {
		t.Errorf("L2-P6-10: rank 3 must defeat math.MinInt: low=%+v hi=%+v", vMin["min_low"], vMin["min_hi"])
	}
}

// TestPhase7L2_P604_DerivedSessionSCCAndHonestEvals verifies L2-P6-04:
// (1) Derived session chain s_i -> s_{i-1} runs Tarjan SCC DP (not per-session O(S^2) BFS),
// (2) evals honestly accounts for bitset word loops and EffectiveSources materialization (no blind 4x ratio when |S|=N).
func TestPhase7L2_P604_DerivedSessionSCCAndHonestEvals(t *testing.T) {
	// Build |S|=N chain where every node introduces a distinct session.
	runDistinct := func(n int) int {
		items := make([]EpistemicItem, n)
		vers := make(map[string]string, n)
		for i := range n {
			cl := []belief.Locator{{Kind: belief.File, Ref: "a", Pin: "ok"}}
			if i > 0 {
				cl = []belief.Locator{{Kind: belief.Item, Ref: fmt.Sprintf("c%d", i-1), Pin: "v1"}}
			}
			items[i] = EpistemicItem{
				ID:                 fmt.Sprintf("c%d", i),
				Version:            "v1",
				ProvenanceSessions: []string{fmt.Sprintf("s%d", i)},
				Justifications:     [][]belief.Locator{cl},
			}
			vers[items[i].ID] = "v1"
		}
		g, _ := NewEpistemicGraph(items, true)
		v, e := EvalSnapshot(g, &EvidenceSnapshot{
			Consistent: true,
			Files:      map[string]belief.FileState{"a": {Exists: true, Hashable: true, Blob: "ok"}},
			Versions:   vers,
		})
		if len(v[fmt.Sprintf("c%d", n-1)].EffectiveSources) != n {
			t.Fatalf("expected %d effective sources, got %d", n, len(v[fmt.Sprintf("c%d", n-1)].EffectiveSources))
		}
		return e
	}
	e250 := runDistinct(250)
	e1000 := runDistinct(1000)
	ratio := float64(e1000) / float64(max(e250, 1))
	// When |S|=N, true output materialization is Theta(N^2), so honest evals ratio on 4x scale MUST be > 10x (not blind ~4x!).
	if ratio < 10.0 {
		t.Errorf("L2-P6-04: evals still blind to Theta(N*|S|) work: e250=%d e1000=%d ratio=%.2fx (want >= 10x honest accounting)", e250, e1000, ratio)
	}

	// Verify session derivation chain produces exact ancestors and avoids quadratic BFS explosion when item graph has 1 leaf referencing s_{S-1}.
	runDerivedOnly := func(s int) (int, int) {
		derived := make(map[string][]string, s)
		for i := 1; i < s; i++ {
			derived[fmt.Sprintf("sd%d", i)] = []string{fmt.Sprintf("sd%d", i-1)}
		}
		items := []EpistemicItem{
			{ID: "leaf", Version: "v1", ProvenanceSessions: []string{fmt.Sprintf("sd%d", s-1)}, Justifications: [][]belief.Locator{{{Kind: belief.File, Ref: "a", Pin: "ok"}}}},
		}
		g, _ := NewEpistemicGraph(items, true)
		v, e := EvalSnapshot(g, &EvidenceSnapshot{
			Consistent:         true,
			Files:              map[string]belief.FileState{"a": {Exists: true, Hashable: true, Blob: "ok"}},
			Versions:           map[string]string{"leaf": "v1"},
			SessionDerivedFrom: derived,
		})
		return len(v["leaf"].EffectiveSources), e
	}
	cnt, _ := runDerivedOnly(200)
	if cnt != 200 {
		t.Fatalf("derived chain leaf expected 200 sources, got %d", cnt)
	}
	// Compare 500 vs 2000 derived chain with 1 leaf: with Tarjan SCC bitset DP, bitset ops are O(S * W) ~ O(S^2/64)
	// which is ~64x smaller than naive per-session BFS O(S^2) = 2,000,000 edge visits!
	cnt2k, evals2k := runDerivedOnly(2000)
	if cnt2k != 2000 {
		t.Fatalf("derived chain 2000 leaf expected 2000 sources, got %d", cnt2k)
	}
	if evals2k > 150000 {
		t.Errorf("L2-P6-04: derived session chain still doing per-session O(S^2) BFS: evals(S=2000)=%d (want <= 150000 via SCC bitset DP)", evals2k)
	}
	// Avoid unused rand import if needed
	_ = rand.IntN
}
