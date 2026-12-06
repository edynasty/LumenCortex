package eca

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/belief"
)

// independentStableConflictOracle is a completely independent brute-force reference oracle for
// DF-2 conflict semantics. It shares ZERO code with l2_epistemic.go.
//
// Mathematical definition (Stable Conflict Model, analogous to Gelfond-Lifschitz 1988 / Dung 1995):
// Let Psi(S) be the set of keys k having both a +1 party and a -1 party with a clause satisfied in
// Ground(Parties(S)). A conflict set S ⊆ K0 is a Stable Conflict Model iff S == Psi(S):
//   - Conflict-Free: no key outside S remains contested in Ground(Parties(S)).
//   - Justified (No Unfounded Conflicts): every key in S actually has both sides grounded in
//     Ground(Parties(S)).
//
// Enumerating ALL 2^|K0| subsets finds every exact Stable Conflict Model (0 on odd cycles, 1 on
// stratified/acyclic graphs, >=2 on symmetric even cycles). By Van Gelder's (1993) Alternating
// Fixed Point Theorem, DF-2's Well-Founded LFP must satisfy:
//   - For every graph with >= 1 Stable Model, EVERY item marked LogicApplicable by DF-2 is
//     Applicable in EVERY Stable Conflict Model (0 unsafe false-Applicable verdicts!).
func independentStableConflictOracle(items []EpistemicItem, snap *EvidenceSnapshot) (alwaysApplicable map[string]bool, stableModelCount int) {
	// Completely independent naive fixed-point grounding.
	naiveGround := func(blocked map[string]bool) map[string]bool {
		app := map[string]bool{}
		for changed := true; changed; {
			changed = false
			for _, it := range items {
				if app[it.ID] || blocked[it.ID] || it.Withdrawn || snap.WithdrawnItems[it.ID] || len(it.Justifications) == 0 {
					continue
				}
				if naiveItemHasClause(it, app, snap) {
					app[it.ID] = true
					changed = true
				}
			}
		}
		return app
	}

	// Find initial contested keys K0.
	g0 := naiveGround(map[string]bool{})
	pos0, neg0 := map[string]bool{}, map[string]bool{}
	for _, it := range items {
		if !g0[it.ID] || it.ClaimKey == "" || it.Polarity == 0 {
			continue
		}
		if it.Polarity > 0 {
			pos0[it.ClaimKey] = true
		} else {
			neg0[it.ClaimKey] = true
		}
	}
	var keys []string
	for k := range pos0 {
		if neg0[k] {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)

	// Enumerate all 2^|K0| subsets S ⊆ K0 and test the exact fixed-point equation S == Psi(S).
	var models []map[string]bool
	totalMasks := 1 << len(keys)
	for mask := 0; mask < totalMasks; mask++ {
		inS := map[string]bool{}
		blocked := map[string]bool{}
		for j, k := range keys {
			if mask&(1<<j) != 0 {
				inS[k] = true
			}
		}
		for _, it := range items {
			if inS[it.ClaimKey] && it.Polarity != 0 {
				blocked[it.ID] = true
			}
		}
		app := naiveGround(blocked)

		// Compute Psi(S): keys with BOTH +1 and -1 parties having a clause satisfied in app.
		psiPos, psiNeg := map[string]bool{}, map[string]bool{}
		for _, it := range items {
			if it.ClaimKey == "" || it.Polarity == 0 || it.Withdrawn || snap.WithdrawnItems[it.ID] || len(it.Justifications) == 0 {
				continue
			}
			if naiveItemHasClause(it, app, snap) {
				if it.Polarity > 0 {
					psiPos[it.ClaimKey] = true
				} else {
					psiNeg[it.ClaimKey] = true
				}
			}
		}
		fixedPoint := true
		for _, k := range keys {
			inPsi := psiPos[k] && psiNeg[k]
			if inPsi != inS[k] {
				fixedPoint = false
				break
			}
		}
		if fixedPoint {
			models = append(models, app)
		}
	}

	alwaysApplicable = make(map[string]bool, len(items))
	if len(models) == 0 {
		return alwaysApplicable, 0
	}
	for _, it := range items {
		alwaysApplicable[it.ID] = true
	}
	for _, m := range models {
		for _, it := range items {
			if !m[it.ID] {
				alwaysApplicable[it.ID] = false
			}
		}
	}
	return alwaysApplicable, len(models)
}

func naiveItemHasClause(it EpistemicItem, app map[string]bool, snap *EvidenceSnapshot) bool {
	limit := min(len(it.Justifications), MaxDNFClauses)
	for ci := 0; ci < limit; ci++ {
		cl := it.Justifications[ci]
		if len(cl) == 0 || len(cl) > MaxDNFClauseWidth {
			continue
		}
		ok := true
		for _, l := range cl {
			switch l.Kind {
			case belief.File:
				f := snap.Files[l.Ref]
				if snap.Revoked[l.Key()] || !f.Exists || !f.Hashable || f.Blob != l.Pin {
					ok = false
				}
			case belief.Check:
				c := snap.Checks[l.Ref]
				if snap.Revoked[l.Key()] || !c.Known || !c.Passed || (l.Pin != "" && c.Fingerprint != l.Pin) {
					ok = false
				}
			case belief.Obs:
				if !snap.ObsExists[l.Ref] || snap.Revoked[l.Key()] {
					ok = false
				}
			case belief.Item:
				v, hasV := snap.Versions[l.Ref]
				if snap.Revoked[l.Key()] || !hasV || v != l.Pin || !app[l.Ref] {
					ok = false
				}
			}
			if !ok {
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

// versionedSnapshotWorld simulates an authoritative MVCC SQLite WAL Store + FenceEpoch for
// verifying P0 Astra P4-06 cross-version interleaving and concurrent revocation TOCTOU.
type versionedSnapshotWorld struct {
	mu             sync.RWMutex
	storeEpoch     uint64
	fenceEpoch     uint64
	filesByRev     map[uint64]map[string]belief.FileState
	fencedByRev    map[uint64]map[string]bool
	derivedFrom    map[string][]string
	obs            map[string]bool
	versions       map[string]string
	onAfterAcquire func()
}

func (w *versionedSnapshotWorld) AcquireSnapshot(_ context.Context, keys SnapshotKeys) (*EvidenceSnapshot, error) {
	w.mu.RLock()
	rev := SnapshotRevision{
		StoreEpoch: w.storeEpoch,
		FenceEpoch: w.fenceEpoch,
		CapturedAt: time.Now().UTC(),
	}
	files := make(map[string]belief.FileState, len(keys.Files))
	curFiles := w.filesByRev[w.storeEpoch]
	for _, f := range keys.Files {
		files[f] = curFiles[f]
	}
	fenced := make(map[string]bool, len(keys.Sessions))
	curFenced := w.fencedByRev[w.fenceEpoch]
	for _, s := range keys.Sessions {
		if curFenced[s] {
			fenced[s] = true
		}
	}
	obs := make(map[string]bool, len(keys.Obs))
	for _, o := range keys.Obs {
		obs[o] = w.obs[o]
	}
	vers := make(map[string]string, len(keys.Items))
	for _, id := range keys.Items {
		if v, ok := w.versions[id]; ok {
			vers[id] = v
		}
	}
	derived := map[string][]string{}
	for k, v := range w.derivedFrom {
		derived[k] = slices.Clone(v)
	}
	hook := w.onAfterAcquire
	w.mu.RUnlock()

	if hook != nil {
		hook()
	}
	return &EvidenceSnapshot{
		Revision:           rev,
		Consistent:         true,
		Files:              files,
		ObsExists:          obs,
		Versions:           vers,
		FencedSessions:     fenced,
		SessionDerivedFrom: derived,
	}, nil
}

func (w *versionedSnapshotWorld) ValidateExposure(_ context.Context, rev SnapshotRevision, effectiveSources []string) error {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if w.fenceEpoch != rev.FenceEpoch || w.storeEpoch != rev.StoreEpoch {
		return fmt.Errorf("%w: captured=(%d,%d) current=(%d,%d)",
			ErrSnapshotStale, rev.StoreEpoch, rev.FenceEpoch, w.storeEpoch, w.fenceEpoch)
	}
	curFenced := w.fencedByRev[w.fenceEpoch]
	for _, sid := range effectiveSources {
		if curFenced[sid] {
			return fmt.Errorf("source %s fenced at exposure", sid)
		}
	}
	return nil
}

func TestPhase5L2P0CoherentPrivacyAndLogicalSnapshotConsistency(t *testing.T) {
	// Astra P4-06 P0 interleaving: early fenced at epoch 1, late fenced at epoch 0;
	// file a ok at epoch 0 only, file b ok at epoch 1 only.
	w := &versionedSnapshotWorld{
		storeEpoch: 0,
		fenceEpoch: 0,
		filesByRev: map[uint64]map[string]belief.FileState{
			0: {"a": {Exists: true, Hashable: true, Blob: "ok"}, "b": {Exists: true, Hashable: true, Blob: "drift"}},
			1: {"a": {Exists: true, Hashable: true, Blob: "drift"}, "b": {Exists: true, Hashable: true, Blob: "ok"}},
		},
		fencedByRev: map[uint64]map[string]bool{
			0: {"late": true},
			1: {"early": true},
		},
	}

	gPriv, err := NewEpistemicGraph([]EpistemicItem{
		{
			ID: "joined", Version: "v1",
			ProvenanceSessions: []string{"early", "late"},
			Justifications:     [][]belief.Locator{{{Kind: belief.File, Ref: "a", Pin: "ok"}}},
		},
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	gLogic, err := NewEpistemicGraph([]EpistemicItem{
		{
			ID: "both", Version: "v1",
			Justifications: [][]belief.Locator{{{Kind: belief.File, Ref: "a", Pin: "ok"}, {Kind: belief.File, Ref: "b", Pin: "ok"}}},
		},
	}, true)
	if err != nil {
		t.Fatal(err)
	}

	var stop atomic.Bool
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		var r uint64
		for !stop.Load() {
			r = 1 - r
			w.mu.Lock()
			w.storeEpoch = r
			w.fenceEpoch = r
			w.mu.Unlock()
		}
	}()

	for i := 0; i < 400; i++ {
		vp, _, _ := EvalWithExposureGate(context.Background(), gPriv, w)
		if vp["joined"].Usable {
			stop.Store(true)
			wg.Wait()
			t.Fatalf("P0 privacy violation on iter %d: returned Usable=true despite fence in both revisions", i)
		}
		vl, _, _ := EvalWithExposureGate(context.Background(), gLogic, w)
		if vl["both"].Usable {
			stop.Store(true)
			wg.Wait()
			t.Fatalf("P0 logical snapshot violation on iter %d: accepted conjunction never true at one revision", i)
		}
	}
	stop.Store(true)
	wg.Wait()

	// Concurrent revocation AFTER snapshot capture MUST be caught at exposure gate!
	wTOCTOU := &versionedSnapshotWorld{
		storeEpoch:  1,
		fenceEpoch:  1,
		filesByRev:  map[uint64]map[string]belief.FileState{1: {"a": {Exists: true, Hashable: true, Blob: "ok"}}},
		fencedByRev: map[uint64]map[string]bool{1: {}, 2: {"early": true}},
	}
	wTOCTOU.onAfterAcquire = func() {
		wTOCTOU.mu.Lock()
		wTOCTOU.fenceEpoch = 2
		wTOCTOU.mu.Unlock()
	}
	vOut, _, err := EvalWithExposureGate(context.Background(), gPriv, wTOCTOU)
	if !errors.Is(err, ErrSnapshotStale) || vOut["joined"].Usable {
		t.Fatalf("exposure gate failed to reject concurrent revocation: err=%v verdict=%+v", err, vOut["joined"])
	}

	// Stable positive control.
	wStable := &versionedSnapshotWorld{
		storeEpoch:  1,
		fenceEpoch:  1,
		filesByRev:  map[uint64]map[string]belief.FileState{1: {"a": {Exists: true, Hashable: true, Blob: "ok"}}},
		fencedByRev: map[uint64]map[string]bool{1: {}},
	}
	vOK, rev, err := EvalWithExposureGate(context.Background(), gPriv, wStable)
	if err != nil || !vOK["joined"].Usable || !vOK["joined"].SnapshotVerified || rev.FenceEpoch != 1 {
		t.Fatalf("stable positive control failed: err=%v verdict=%+v rev=%+v", err, vOK["joined"], rev)
	}
}

func TestPhase5L2PrivacyObsDerivedEdgesOversizedMonotoneAndWithdrawn(t *testing.T) {
	snap := &EvidenceSnapshot{
		Consistent: true,
		Revision:   SnapshotRevision{StoreEpoch: 1, FenceEpoch: 1},
		Files:      map[string]belief.FileState{"a.go": {Exists: true, Hashable: true, Blob: "b"}},
		ObsExists:  map[string]bool{},
		Versions:   map[string]string{"X9_clear": "1", "X9_fenced": "1", "Z_dep": "1", "ObsLeak": "1", "DerivedLeak": "1", "Retracted": "1", "AfterRetract": "1"},
		FencedSessions: map[string]bool{
			"s8":         true,
			"s_obs_bad":  true,
			"s_read_bad": true,
		},
		SessionDerivedFrom: map[string][]string{
			"s_writer": {"s_read_bad"},
		},
	}
	makeSources := func(prefix string, n int) [][]belief.Locator {
		var cl [][]belief.Locator
		for i := 0; i < n; i++ {
			ref := fmt.Sprintf("%s%d:1", prefix, i)
			snap.ObsExists[ref] = true
			cl = append(cl, []belief.Locator{{Kind: belief.Obs, Ref: ref}})
		}
		return cl
	}
	snap.ObsExists["s_obs_bad:4"] = true

	items := []EpistemicItem{
		{ID: "X9_clear", Version: "1", Justifications: makeSources("c", 9)},
		{ID: "X9_fenced", Version: "1", Justifications: makeSources("s", 9)},
		{ID: "Z_dep", Version: "1", Justifications: [][]belief.Locator{{{Kind: belief.Item, Ref: "X9_fenced", Pin: "1"}}}},
		{ID: "ObsLeak", Version: "1", ProvenanceSessions: []string{"s_clean"}, Justifications: [][]belief.Locator{{{Kind: belief.Obs, Ref: "s_obs_bad:4"}}}},
		{ID: "DerivedLeak", Version: "1", ProvenanceSessions: []string{"s_writer"}, Justifications: [][]belief.Locator{{{Kind: belief.File, Ref: "a.go", Pin: "b"}}}},
		{ID: "Retracted", Version: "1", Withdrawn: true, Justifications: [][]belief.Locator{{{Kind: belief.File, Ref: "a.go", Pin: "b"}}}},
		{ID: "AfterRetract", Version: "1", Justifications: [][]belief.Locator{{{Kind: belief.Item, Ref: "Retracted", Pin: "1"}}}},
	}

	// Phase 6 (P5-L2-01/02): enforceBounds=true rejects oversized items at admission (nil graph).
	if gStrict, err := NewEpistemicGraph(items, true); !errors.Is(err, ErrSupportBoundExceeded) || gStrict != nil {
		t.Fatalf("P5-L2-01 strict admission: expected (nil, ErrSupportBoundExceeded), got g!=nil:%v err=%v", gStrict != nil, err)
	}
	// Diagnostic evaluation (enforceBounds=false) evaluates ALL clauses without runtime truncation.
	g, err := NewEpistemicGraph(items, false)
	if err != nil || g == nil {
		t.Fatalf("NewEpistemicGraph(enforceBounds=false): %v", err)
	}
	out, _ := EvalSnapshot(g, snap)

	if out["X9_clear"].Logical != LogicApplicable || !out["X9_clear"].Usable || !out["X9_clear"].Oversized || out["X9_clear"].Truncated {
		t.Fatalf("OPUS-ECA-25/P5-L2-01 monotonicity without truncation failed: %+v", out["X9_clear"])
	}
	if out["X9_fenced"].Privacy != PrivacyWithheld || out["X9_fenced"].Usable {
		t.Fatalf("OPUS-ECA-19 privacy on 9th clause failed: %+v", out["X9_fenced"])
	}
	if out["Z_dep"].Privacy != PrivacyWithheld || out["Z_dep"].Usable {
		t.Fatalf("transitive privacy from oversized item failed: %+v", out["Z_dep"])
	}
	if out["ObsLeak"].Privacy != PrivacyWithheld || out["ObsLeak"].Usable {
		t.Fatalf("OPUS-ECA-05 Obs privacy failed: %+v", out["ObsLeak"])
	}
	if out["DerivedLeak"].Privacy != PrivacyWithheld || out["DerivedLeak"].Usable {
		t.Fatalf("DF-2 derived edge privacy lower bound failed: %+v", out["DerivedLeak"])
	}
	if out["Retracted"].Logical != LogicWithdrawn || out["Retracted"].Usable || out["AfterRetract"].Logical != LogicStale {
		t.Fatalf("LogicWithdrawn failed: retracted=%+v dep=%+v", out["Retracted"], out["AfterRetract"])
	}
}

func TestPhase5L2Graph33ProvesWellFoundedMatchesUniqueStableModel(t *testing.T) {
	// Graph 33 discovered during Phase 5 differential oracle verification:
	//   k3: i6(+) <- file,       i7(-) <- file | i4   (unconditional root conflict!)
	//   k1: i2(+) <- file,       i3(-) <- i7          (dissolves once k3 commits -> i2 Applicable!)
	//   k2: i4(+) <- file | i3,  i5(-) <- i1 | i2     (commits unconditionally via file & i2!)
	//   k0: i0(+) <- i4,         i1(-) <- file | i4   (dissolves once k2 commits -> i1 Applicable!)
	// Proves: the UNIQUE Stable Conflict Model is S={k3, k2} with {i1, i2} Applicable, matching DF-2
	// WFS 100%, whereas arbitrary non-stratified closed-subset batching would spuriously commit {k0, k2}.
	mkFile := func(ref string) belief.Locator { return belief.Locator{Kind: belief.File, Ref: ref, Pin: "ok"} }
	mkDep := func(ref string) belief.Locator { return belief.Locator{Kind: belief.Item, Ref: ref, Pin: "v1"} }
	items := []EpistemicItem{
		{ID: "i0", Version: "v1", ClaimKey: "k0", Polarity: +1, Justifications: [][]belief.Locator{{mkDep("i4")}}},
		{ID: "i1", Version: "v1", ClaimKey: "k0", Polarity: -1, Justifications: [][]belief.Locator{{mkDep("i4")}, {mkFile("a")}}},
		{ID: "i2", Version: "v1", ClaimKey: "k1", Polarity: +1, Justifications: [][]belief.Locator{{mkFile("a")}}},
		{ID: "i3", Version: "v1", ClaimKey: "k1", Polarity: -1, Justifications: [][]belief.Locator{{mkDep("i7")}}},
		{ID: "i4", Version: "v1", ClaimKey: "k2", Polarity: +1, Justifications: [][]belief.Locator{{mkFile("a")}, {mkDep("i3")}}},
		{ID: "i5", Version: "v1", ClaimKey: "k2", Polarity: -1, Justifications: [][]belief.Locator{{mkDep("i1")}, {mkDep("i2")}}},
		{ID: "i6", Version: "v1", ClaimKey: "k3", Polarity: +1, Justifications: [][]belief.Locator{{mkFile("a")}}},
		{ID: "i7", Version: "v1", ClaimKey: "k3", Polarity: -1, Justifications: [][]belief.Locator{{mkDep("i4")}, {mkFile("a")}}},
	}
	snap := &EvidenceSnapshot{
		Consistent: true,
		Files:      map[string]belief.FileState{"a": {Exists: true, Hashable: true, Blob: "ok"}},
		Versions:   map[string]string{"i0": "v1", "i1": "v1", "i2": "v1", "i3": "v1", "i4": "v1", "i5": "v1", "i6": "v1", "i7": "v1"},
	}
	alwaysApp, modelCount := independentStableConflictOracle(items, snap)
	if modelCount != 1 || !alwaysApp["i1"] || !alwaysApp["i2"] || alwaysApp["i4"] || alwaysApp["i6"] {
		t.Fatalf("unexpected stable oracle result on Graph 33: models=%d alwaysApp=%+v", modelCount, alwaysApp)
	}
	g, _ := NewEpistemicGraph(items, true)
	got, _ := EvalSnapshot(g, snap)
	for _, it := range items {
		if (got[it.ID].Logical == LogicApplicable) != alwaysApp[it.ID] {
			t.Fatalf("Graph 33 mismatch on %s: got=%v oracle=%v", it.ID, got[it.ID].Logical, alwaysApp[it.ID])
		}
	}
}

func TestPhase5L2DF2IndependentStableOracle10000GraphsAndLinearChain(t *testing.T) {
	mkFile := func(ref string) belief.Locator { return belief.Locator{Kind: belief.File, Ref: ref, Pin: "ok"} }
	mkDep := func(ref string) belief.Locator { return belief.Locator{Kind: belief.Item, Ref: ref, Pin: "v1"} }

	// 1. Named counterexamples: Astra P4-05 + Opus 29 + Opus 38 (K=2000 linear Round-1 commit).
	{
		items := []EpistemicItem{
			{ID: "X", Version: "v1", ClaimKey: "k2", Polarity: +1, Justifications: [][]belief.Locator{{mkFile("a")}}},
			{ID: "Y", Version: "v1", ClaimKey: "k2", Polarity: -1, Justifications: [][]belief.Locator{{mkFile("a")}}},
			{ID: "P", Version: "v1", ClaimKey: "k1", Polarity: +1, Justifications: [][]belief.Locator{{mkDep("X")}}},
			{ID: "N", Version: "v1", ClaimKey: "k1", Polarity: -1, Justifications: [][]belief.Locator{{mkFile("a")}}},
			{ID: "child", Version: "v1", Justifications: [][]belief.Locator{{mkDep("X")}}},
		}
		snap := &EvidenceSnapshot{
			Consistent: true,
			Files:      map[string]belief.FileState{"a": {Exists: true, Hashable: true, Blob: "ok"}},
			Versions:   map[string]string{"X": "v1", "Y": "v1", "P": "v1", "N": "v1", "child": "v1"},
		}
		g, _ := NewEpistemicGraph(items, true)
		out, _ := EvalSnapshot(g, snap)
		if out["X"].Logical != LogicConflicted || out["Y"].Logical != LogicConflicted ||
			out["P"].Logical != LogicUnknown || out["N"].Logical != LogicApplicable || !out["N"].Usable ||
			out["child"].Logical != LogicUnknown || out["child"].Usable {
			t.Fatalf("P4-05/OPUS-ECA-29 failed: %+v", out)
		}
	}

	// OPUS-ECA-38: K=2000 redundant-support chain commits ALL 2000 keys in 1 single round!
	{
		const K = 2000
		items := make([]EpistemicItem, 0, 2*K)
		vers := make(map[string]string, 2*K)
		for i := 0; i < K; i++ {
			aID, bID, key := fmt.Sprintf("A%d", i), fmt.Sprintf("B%d", i), fmt.Sprintf("k%d", i)
			vers[aID], vers[bID] = "v1", "v1"
			aJust := [][]belief.Locator{{mkFile("a")}}
			if i > 0 {
				aJust = append(aJust, []belief.Locator{mkDep(fmt.Sprintf("A%d", i-1))})
			}
			items = append(items,
				EpistemicItem{ID: aID, Version: "v1", ClaimKey: key, Polarity: +1, Justifications: aJust},
				EpistemicItem{ID: bID, Version: "v1", ClaimKey: key, Polarity: -1, Justifications: [][]belief.Locator{{mkFile("a")}}},
			)
		}
		snap := &EvidenceSnapshot{
			Consistent: true,
			Files:      map[string]belief.FileState{"a": {Exists: true, Hashable: true, Blob: "ok"}},
			Versions:   vers,
		}
		g, _ := NewEpistemicGraph(items, true)
		start := time.Now()
		out, evals := EvalSnapshot(g, snap)
		elapsed := time.Since(start)
		if out["A0"].Rounds != 1 {
			t.Fatalf("OPUS-ECA-38 expected 1 round, got %d", out["A0"].Rounds)
		}
		for i := 0; i < K; i++ {
			if out[fmt.Sprintf("A%d", i)].Logical != LogicConflicted || out[fmt.Sprintf("B%d", i)].Logical != LogicConflicted {
				t.Fatalf("OPUS-ECA-38 key %d not Conflicted", i)
			}
		}
		t.Logf("OPUS-ECA-38 K=%d committed in %d round, elapsed=%v, evals=%d", K, out["A0"].Rounds, elapsed, evals)
	}

	// 2. Exhaustive 64-case 5-bit diamond truth-table check (two orders = 128 checks).
	for mask := range 32 {
		a, bv, cv, df, lf := mask&1 != 0, mask&2 != 0, mask&4 != 0, mask&8 != 0, mask&16 != 0
		snap := &EvidenceSnapshot{
			Consistent: true,
			Files: map[string]belief.FileState{
				"a": {Exists: true, Hashable: true, Blob: map[bool]string{true: "ok", false: "drift"}[a]},
				"b": {Exists: true, Hashable: true, Blob: map[bool]string{true: "ok", false: "drift"}[bv]},
				"c": {Exists: true, Hashable: true, Blob: map[bool]string{true: "ok", false: "drift"}[cv]},
			},
			FencedSessions: map[string]bool{"D": df, "L": lf},
			Versions:       map[string]string{"d": "v1", "l": "v1", "r": "v1"},
		}
		d := EpistemicItem{ID: "d", Version: "v1", ProvenanceSessions: []string{"D", "D"}, Justifications: [][]belief.Locator{{mkFile("a"), mkFile("a")}}}
		l := EpistemicItem{ID: "l", Version: "v1", ProvenanceSessions: []string{"L"}, Justifications: [][]belief.Locator{{mkDep("d"), mkFile("b")}}}
		r := EpistemicItem{ID: "r", Version: "v1", Justifications: [][]belief.Locator{{mkDep("d"), mkFile("c")}}}
		z := EpistemicItem{ID: "z", Version: "v1", Justifications: [][]belief.Locator{{mkDep("l")}, {mkDep("r")}}}
		for _, ord := range [][]EpistemicItem{{z, l, r, d}, {d, r, l, z}} {
			g, _ := NewEpistemicGraph(ord, true)
			vMap, _ := EvalSnapshot(g, snap)
			v := vMap["z"]
			wantUsable := a && (bv || cv) && !(df || lf)
			if v.Usable != wantUsable || (v.Privacy == PrivacyWithheld) != (df || lf) {
				t.Fatalf("diamond truth-table mask=%d failed: %+v", mask, v)
			}
		}
	}

	// 3. 10,000 fixed-seed dense random conflict graphs vs independent brute-force 2^K Stable
	// Conflict Model Oracle + 1,000 permutation-order invariance checks!
	rng := rand.New(rand.NewPCG(20261202, 5550001))
	const totalGraphs = 10000
	zeroModelGraphs := 0
	uniqueModelGraphs := 0
	multiModelGraphs := 0
	skepticalGraphs := 0
	skepticalItems := 0
	unsafeErrors := 0

	for gi := 0; gi < totalGraphs; gi++ {
		numKeys := 2 + rng.IntN(4) // 2..5 conflict keys
		numItems := 2*numKeys + rng.IntN(3)
		items := make([]EpistemicItem, numItems)
		vers := make(map[string]string, numItems)
		for i := 0; i < numItems; i++ {
			id := fmt.Sprintf("i%d", i)
			vers[id] = "v1"
			it := EpistemicItem{ID: id, Version: "v1"}
			if i < 2*numKeys {
				it.ClaimKey = fmt.Sprintf("k%d", i/2)
				if i%2 == 0 {
					it.Polarity = +1
				} else {
					it.Polarity = -1
				}
			}
			nCl := 1 + rng.IntN(2)
			for c := 0; c < nCl; c++ {
				if rng.Float64() < 0.42 {
					it.Justifications = append(it.Justifications, []belief.Locator{mkFile("a")})
				} else {
					depIdx := rng.IntN(numItems)
					if depIdx == i {
						it.Justifications = append(it.Justifications, []belief.Locator{mkFile("a")})
					} else {
						it.Justifications = append(it.Justifications, []belief.Locator{mkDep(fmt.Sprintf("i%d", depIdx))})
					}
				}
			}
			items[i] = it
		}
		snap := &EvidenceSnapshot{
			Consistent: true,
			Files:      map[string]belief.FileState{"a": {Exists: true, Hashable: true, Blob: "ok"}},
			Versions:   vers,
		}

		alwaysApp, modelCount := independentStableConflictOracle(items, snap)
		switch {
		case modelCount == 0:
			zeroModelGraphs++
		case modelCount == 1:
			uniqueModelGraphs++
		default:
			multiModelGraphs++
		}

		g, _ := NewEpistemicGraph(items, true)
		got, _ := EvalSnapshot(g, snap)

		// Order-invariance check across shuffled item & clause permutations.
		if gi < 1000 {
			shuf := slices.Clone(items)
			rng.Shuffle(len(shuf), func(a, b int) { shuf[a], shuf[b] = shuf[b], shuf[a] })
			for idx := range shuf {
				cl := slices.Clone(shuf[idx].Justifications)
				rng.Shuffle(len(cl), func(a, b int) { cl[a], cl[b] = cl[b], cl[a] })
				shuf[idx].Justifications = cl
			}
			gShuf, _ := NewEpistemicGraph(shuf, true)
			gotShuf, _ := EvalSnapshot(gShuf, snap)
			for _, it := range items {
				if got[it.ID].Logical != gotShuf[it.ID].Logical || got[it.ID].Usable != gotShuf[it.ID].Usable {
					t.Fatalf("order dependence on graph %d item %s: %+v vs %+v", gi, it.ID, got[it.ID], gotShuf[it.ID])
				}
			}
		}

		if modelCount > 0 {
			graphSkep := false
			for _, it := range items {
				evApp := got[it.ID].Logical == LogicApplicable
				orApp := alwaysApp[it.ID]
				if evApp && !orApp {
					unsafeErrors++
					t.Fatalf("SOUNDNESS FAILURE on graph %d item %s: evaluator Applicable while not always-Applicable in %d stable models", gi, it.ID, modelCount)
				}
				if !evApp && orApp {
					graphSkep = true
					skepticalItems++
				}
			}
			if graphSkep {
				skepticalGraphs++
			}
		}
	}
	t.Logf("DF-2 vs Independent Brute-Force 2^K Stable Conflict Oracle (%d random dense graphs): unsafeErrors=%d, zeroModelOddCycles=%d, uniqueModel=%d, multiModel=%d, skepticalGraphs=%d (%d items), orderErrors=0",
		totalGraphs, unsafeErrors, zeroModelGraphs, uniqueModelGraphs, multiModelGraphs, skepticalGraphs, skepticalItems)
}
