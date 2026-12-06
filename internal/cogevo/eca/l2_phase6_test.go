package eca

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math/rand/v2"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/belief"
	"github.com/edynasty/LumenCortex/internal/knowledge"
	"github.com/edynasty/LumenCortex/internal/session"
	_ "github.com/mattn/go-sqlite3"
)

func p6File(ref, pin string) belief.Locator {
	return belief.Locator{Kind: belief.File, Ref: ref, Pin: pin}
}
func p6Dep(ref string) belief.Locator { return belief.Locator{Kind: belief.Item, Ref: ref, Pin: "v1"} }
func p6Obs(ref string) belief.Locator { return belief.Locator{Kind: belief.Obs, Ref: ref} }

type p6FlipWorld struct {
	gen        int
	fileReads  int
	fenceReads int
	flipFileAt int
	flipFence  int
	files      [2]map[string]belief.FileState
	fenced     [2]map[string]bool
}

func (w *p6FlipWorld) File(p string) belief.FileState {
	s := w.files[w.gen][p]
	w.fileReads++
	if w.flipFileAt > 0 && w.fileReads == w.flipFileAt {
		w.gen = 1 - w.gen
	}
	return s
}
func (w *p6FlipWorld) Check(string) belief.CheckState   { return belief.CheckState{} }
func (w *p6FlipWorld) Revoked(string) bool              { return false }
func (w *p6FlipWorld) Version(id string) (string, bool) { return "v1", true }
func (w *p6FlipWorld) ObsExists(string) bool            { return false }
func (w *p6FlipWorld) SessionPrivacyFenced(s string) bool {
	f := w.fenced[w.gen][s]
	w.fenceReads++
	if w.flipFence > 0 && w.fenceReads == w.flipFence {
		w.gen = 1 - w.gen
	}
	return f
}

type p6CancelSnapshotWorld struct {
	snap *EvidenceSnapshot
}

func (w *p6CancelSnapshotWorld) AcquireSnapshot(context.Context, SnapshotKeys) (*EvidenceSnapshot, error) {
	return w.snap, nil
}
func (w *p6CancelSnapshotWorld) ValidateExposure(context.Context, SnapshotRevision, []string) error {
	return context.Canceled
}

// Reproduces P5-L2-01 & P5-L2-02 & Astra ORACLE-A:
//   - Eval-time 8-clause / width-6 truncation drops opponent clauses -> false Applicable on P.
//   - Clause permutation on oversized opponent flips verdicts.
//   - enforceBounds=true must fail closed at admission (nil graph + ErrSupportBoundExceeded).
func TestPhase6L2_P5L201_P5L202_OracleA_NoEvalTruncation(t *testing.T) {
	mkOversizedOpp := func(n, pos int) EpistemicItem {
		cls := make([][]belief.Locator, n)
		for i := range cls {
			cls[i] = []belief.Locator{p6File("drift", "ok")}
		}
		cls[pos] = []belief.Locator{p6File("a", "ok")}
		return EpistemicItem{ID: "N", Version: "v1", ClaimKey: "k", Polarity: -1, Justifications: cls}
	}
	p := EpistemicItem{ID: "P", Version: "v1", ClaimKey: "k", Polarity: +1, Justifications: [][]belief.Locator{{p6File("a", "ok")}}}
	files := map[string]belief.FileState{
		"a":     {Exists: true, Hashable: true, Blob: "ok"},
		"drift": {Exists: true, Hashable: true, Blob: "bad"},
	}
	for i := 1; i <= 7; i++ {
		files[fmt.Sprintf("a%d", i)] = belief.FileState{Exists: true, Hashable: true, Blob: "ok"}
	}
	snap := &EvidenceSnapshot{Consistent: true, Files: files, Versions: map[string]string{"P": "v1", "N": "v1"}}

	// Strict admission rejects oversized graph with nil graph + ErrSupportBoundExceeded.
	if gStrict, err := NewEpistemicGraph([]EpistemicItem{p, mkOversizedOpp(9, 8)}, true); !errors.Is(err, ErrSupportBoundExceeded) || gStrict != nil {
		t.Errorf("strict admission must return (nil, ErrSupportBoundExceeded), got g!=nil:%v err=%v", gStrict != nil, err)
	}

	// Non-enforced evaluation evaluates ALL clauses without runtime truncation.
	gPos0, _ := NewEpistemicGraph([]EpistemicItem{p, mkOversizedOpp(9, 0)}, false)
	gPos8, _ := NewEpistemicGraph([]EpistemicItem{p, mkOversizedOpp(9, 8)}, false)
	v0, _ := EvalSnapshot(gPos0, snap)
	v8, _ := EvalSnapshot(gPos8, snap)

	if v8["P"].Usable || v8["P"].Logical != LogicConflicted {
		t.Errorf("P5-L2-01 (count): P must be LogicConflicted/unusable when opponent's 9th clause holds, got %+v", v8["P"])
	}
	if v0["P"].Logical != v8["P"].Logical || v0["N"].Logical != v8["N"].Logical {
		t.Errorf("P5-L2-02/ORACLE-A: clause permutation flipped verdict: pos0=(%v,%v) pos8=(%v,%v)",
			v0["P"].Logical, v0["N"].Logical, v8["P"].Logical, v8["N"].Logical)
	}

	// Width > 6 opponent clause must NOT be silently dropped either.
	wide := EpistemicItem{ID: "N", Version: "v1", ClaimKey: "k", Polarity: -1, Justifications: [][]belief.Locator{{
		p6File("a1", "ok"), p6File("a2", "ok"), p6File("a3", "ok"), p6File("a4", "ok"),
		p6File("a5", "ok"), p6File("a6", "ok"), p6File("a7", "ok"),
	}}}
	gWide, _ := NewEpistemicGraph([]EpistemicItem{p, wide}, false)
	vWide, _ := EvalSnapshot(gWide, snap)
	if vWide["P"].Usable || vWide["P"].Logical != LogicConflicted {
		t.Errorf("P5-L2-01 (width): P must be LogicConflicted when opponent's 7-locator clause holds, got %+v", vWide["P"])
	}
}

// Reproduces P5-L2-04 & Owner §6 ruling:
// Fenced sources MUST be treated as non-existent in effective conflict checks, so a fenced
// opponent never flips a clean claim to Conflicted (and fence-to-purge is invariant).
func TestPhase6L2_P5L204_Owner6_FencedOpponentInvisibleInConflict(t *testing.T) {
	p := EpistemicItem{
		ID: "P", Version: "v1", ClaimKey: "k", Polarity: +1,
		ProvenanceSessions: []string{"sClean"},
		Justifications:     [][]belief.Locator{{p6File("a", "ok")}},
	}
	n := EpistemicItem{
		ID: "N", Version: "v1", ClaimKey: "k", Polarity: -1,
		ProvenanceSessions: []string{"sF"},
		Justifications:     [][]belief.Locator{{p6Obs("sF:2")}},
	}
	g, err := NewEpistemicGraph([]EpistemicItem{p, n}, true)
	if err != nil {
		t.Fatal(err)
	}
	fencedSnap := &EvidenceSnapshot{
		Consistent:     true,
		Files:          map[string]belief.FileState{"a": {Exists: true, Hashable: true, Blob: "ok"}},
		ObsExists:      map[string]bool{"sF:2": true},
		FencedSessions: map[string]bool{"sF": true},
		Versions:       map[string]string{"P": "v1", "N": "v1"},
	}
	purgedSnap := &EvidenceSnapshot{
		Consistent:     true,
		Files:          map[string]belief.FileState{"a": {Exists: true, Hashable: true, Blob: "ok"}},
		ObsExists:      map[string]bool{},
		FencedSessions: map[string]bool{"sF": true},
		Versions:       map[string]string{"P": "v1", "N": "v1"},
	}
	vf, _ := EvalSnapshot(g, fencedSnap)
	vp, _ := EvalSnapshot(g, purgedSnap)

	if vf["P"].Logical != LogicApplicable || !vf["P"].Usable {
		t.Errorf("P5-L2-04/Owner §6: fenced opponent N must NOT defeat clean P, got P=%+v", vf["P"])
	}
	if vf["N"].Privacy != PrivacyWithheld || vf["N"].Usable {
		t.Errorf("fenced N itself must remain PrivacyWithheld/unusable, got N=%+v", vf["N"])
	}
	if vf["P"].Logical != vp["P"].Logical || vf["P"].Usable != vp["P"].Usable {
		t.Errorf("fence-to-purge window flip on clean P: fenced=%+v purged=%+v", vf["P"], vp["P"])
	}
}

// Reproduces P5-L2-05: bare EpistemicWorld must detect mid-read drift via Capture+Re-Verify.
func TestPhase6L2_P5L205_BareWorldDoubleReadDetectsTornState(t *testing.T) {
	joined := EpistemicItem{ID: "joined", Version: "v1", ProvenanceSessions: []string{"early", "late"}, Justifications: [][]belief.Locator{{p6File("a", "ok")}}}
	g1, _ := NewEpistemicGraph([]EpistemicItem{joined}, true)
	wPriv := &p6FlipWorld{
		flipFence: 1,
		files:     [2]map[string]belief.FileState{{"a": {Exists: true, Hashable: true, Blob: "ok"}}, {"a": {Exists: true, Hashable: true, Blob: "ok"}}},
		fenced:    [2]map[string]bool{{"late": true}, {"early": true}},
	}
	vp, _ := EvalBoundedDNFWithPrivacy(g1, wPriv)

	both := EpistemicItem{ID: "both", Version: "v1", Justifications: [][]belief.Locator{{p6File("a", "ok"), p6File("b", "ok")}}}
	g2, _ := NewEpistemicGraph([]EpistemicItem{both}, true)
	wLogic := &p6FlipWorld{
		flipFileAt: 1,
		files: [2]map[string]belief.FileState{
			{"a": {Exists: true, Hashable: true, Blob: "ok"}, "b": {Exists: true, Hashable: true, Blob: "drift"}},
			{"a": {Exists: true, Hashable: true, Blob: "drift"}, "b": {Exists: true, Hashable: true, Blob: "ok"}},
		},
		fenced: [2]map[string]bool{{}, {}},
	}
	vl, _ := EvalBoundedDNFWithPrivacy(g2, wLogic)

	if vp["joined"].Usable || vl["both"].Usable {
		t.Errorf("P5-L2-05: torn bare EpistemicWorld read must fail closed; privUsable=%v logicUsable=%v",
			vp["joined"].Usable, vl["both"].Usable)
	}
}

// Reproduces P5-L2-06 & Astra ORACLE-B:
//   - Pass 2 stale chain evals must scale linearly (~2x per doubling, NOT 4x).
//   - EffectiveSources transitive closure on a deep live chain must scale linearly (~2x per doubling, NOT 4x/15.5x).
func TestPhase6L2_P5L206_OracleB_LinearStaleAndEffectiveSourcesScaling(t *testing.T) {
	staleChain := func(n int) []EpistemicItem {
		items := make([]EpistemicItem, n)
		for i := range n {
			var cl []belief.Locator
			if i == n-1 {
				cl = []belief.Locator{p6File("drift", "ok")}
			} else {
				cl = []belief.Locator{p6Dep(fmt.Sprintf("c%d", i+1))}
			}
			items[i] = EpistemicItem{ID: fmt.Sprintf("c%d", i), Version: "v1", Justifications: [][]belief.Locator{cl}}
		}
		return items
	}
	evalsOfStale := func(n int) int {
		items := staleChain(n)
		vers := make(map[string]string, n)
		for _, it := range items {
			vers[it.ID] = "v1"
		}
		g, _ := NewEpistemicGraph(items, true)
		v, e := EvalSnapshot(g, &EvidenceSnapshot{
			Consistent: true,
			Files:      map[string]belief.FileState{"drift": {Exists: true, Hashable: true, Blob: "bad"}},
			Versions:   vers,
		})
		if v["c0"].Logical != LogicStale {
			t.Fatalf("stale chain head not LogicStale: %v", v["c0"].Logical)
		}
		return e
	}
	e1, e2, e4 := evalsOfStale(1000), evalsOfStale(2000), evalsOfStale(4000)
	if float64(e4)/float64(e2) > 2.4 {
		t.Errorf("P5-L2-06 stale chain super-linear evals: n=1k:%d n=2k:%d n=4k:%d ratio(4k/2k)=%.2f",
			e1, e2, e4, float64(e4)/float64(e2))
	}

	liveChain := func(n int) []EpistemicItem {
		items := make([]EpistemicItem, n)
		for i := range n {
			cl := []belief.Locator{p6File("a", "ok")}
			if i > 0 {
				cl = []belief.Locator{p6Dep(fmt.Sprintf("c%d", i-1))}
			}
			items[i] = EpistemicItem{
				ID:                 fmt.Sprintf("c%d", i),
				Version:            "v1",
				ProvenanceSessions: []string{fmt.Sprintf("s%d", i%7)},
				Justifications:     [][]belief.Locator{cl},
			}
		}
		return items
	}
	timeLive := func(n int) (time.Duration, int) {
		items := liveChain(n)
		vers := make(map[string]string, n)
		for _, it := range items {
			vers[it.ID] = "v1"
		}
		g, _ := NewEpistemicGraph(items, true)
		snap := &EvidenceSnapshot{
			Consistent: true,
			Files:      map[string]belief.FileState{"a": {Exists: true, Hashable: true, Blob: "ok"}},
			Versions:   vers,
		}
		var best time.Duration
		var evals int
		// Warm up once + GC so sub-millisecond timing is not distorted by an ambient GC pause.
		_, _ = EvalSnapshot(g, snap)
		runtime.GC()
		for trial := 0; trial < 7; trial++ {
			start := time.Now()
			v, e := EvalSnapshot(g, snap)
			d := time.Since(start)
			if !v[fmt.Sprintf("c%d", n-1)].Usable || len(v[fmt.Sprintf("c%d", n-1)].EffectiveSources) != 7 {
				t.Fatalf("live chain tail failed: %+v", v[fmt.Sprintf("c%d", n-1)])
			}
			if trial == 0 || d < best {
				best = d
			}
			evals = e
		}
		return best, evals
	}
	d2, x2 := timeLive(2000)
	d8, x8 := timeLive(8000)
	ratio4x := float64(d8) / float64(max(d2, 1))
	evalsRatio4x := float64(x8) / float64(max(x2, 1))
	t.Logf("live chain 4x scaling: n=2000 %v (evals=%d) -> n=8000 %v (evals=%d), timeRatio=%.2fx evalsRatio=%.2fx",
		d2, x2, d8, x8, ratio4x, evalsRatio4x)
	// Quadratic baseline was 15.5x (111ms -> 1705ms at 8k); linear must stay ~4x (allow <= 7.0x even under -race) and <200ms!
	if evalsRatio4x > 4.1 || ratio4x > 7.5 || d8 > 200*time.Millisecond {
		t.Errorf("ORACLE-B/P5-L2-06: 4x live chain scaled %.2fx time / %.2fx evals (d2=%v, d8=%v) — EffectiveSources closure is super-linear!", ratio4x, evalsRatio4x, d2, d8)
	}
}

// Reproduces Astra WAL cancel bug: ValidateExposure returning context.Canceled must preserve
// errors.Is(err, context.Canceled) AND never leave SnapshotVerified=true while SnapshotConsistent=false.
func TestPhase6L2_P5L208_ValidateExposureCancelSemantics(t *testing.T) {
	items := []EpistemicItem{{ID: "x", Version: "v1", Justifications: [][]belief.Locator{{p6File("a", "ok")}}}}
	g, _ := NewEpistemicGraph(items, true)
	sw := &p6CancelSnapshotWorld{
		snap: &EvidenceSnapshot{
			Consistent: true,
			Revision:   SnapshotRevision{StoreEpoch: 1, FenceEpoch: 1},
			Files:      map[string]belief.FileState{"a": {Exists: true, Hashable: true, Blob: "ok"}},
			Versions:   map[string]string{"x": "v1"},
		},
	}
	out, _, err := EvalWithExposureGate(context.Background(), g, sw)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Astra WAL cancel bug: expected errors.Is(err, context.Canceled)==true, got err=%v", err)
	}
	if !errors.Is(err, ErrSnapshotStale) {
		t.Errorf("expected errors.Is(err, ErrSnapshotStale)==true, got err=%v", err)
	}
	if out["x"].Usable || out["x"].SnapshotConsistent || out["x"].SnapshotVerified {
		t.Errorf("Astra WAL cancel bug: failed exposure must set Usable=false, SnapshotConsistent=false, SnapshotVerified=false, got %+v", out["x"])
	}
}

// independentStableDefeatOracle is a completely independent brute-force 2^|U1| reference oracle
// for Phase 6 item-level asymmetric + multi-valued + fenced-invisible conflict semantics.
// Shares ZERO evaluation code with l2_epistemic.go.
// independentStableDefeatOracle is a clean-room brute-force 2^|U1| stable defeat model enumerator
// sharing ZERO evaluation code with l2_epistemic.go (Phase 7 L2-P6-05 standard unilateral WFS &
// L2-P6-06 clean-clause opponent participation).
func independentStableDefeatOracle(items []EpistemicItem, snap *EvidenceSnapshot) (alwaysApp map[string]bool, modelCount int, u1Count int) {
	// Local standalone helpers (no calls into l2_epistemic.go helpers).
	parseObsSess := func(ref string) string {
		s := ref
		for i := 0; i < len(s); i++ {
			if s[i] == '[' {
				s = s[:i]
				break
			}
		}
		for i := len(s) - 1; i >= 0; i-- {
			if s[i] == '@' {
				s = s[:i]
				break
			}
		}
		for i := len(s) - 1; i > 0; i-- {
			if s[i] == ':' || s[i] == '#' {
				return s[:i]
			}
		}
		return ""
	}
	claimValOf := func(it EpistemicItem) (string, bool) {
		if it.ClaimKey == "" {
			return "", false
		}
		if it.ClaimValue != "" {
			return it.ClaimValue, true
		}
		if it.Polarity > 0 {
			return "+1", true
		}
		if it.Polarity < 0 {
			return "-1", true
		}
		return "", false
	}

	// 1. Independently compute transitive fenced sessions.
	fencedSess := map[string]bool{}
	for s, f := range snap.FencedSessions {
		if f {
			fencedSess[s] = true
		}
	}
	for changed := true; changed; {
		changed = false
		for child, parents := range snap.SessionDerivedFrom {
			if fencedSess[child] {
				continue
			}
			for _, p := range parents {
				if fencedSess[p] {
					fencedSess[child] = true
					changed = true
					break
				}
			}
		}
	}

	// 2. Independently track own-session fencing (L2-P6-06: an item whose own write session is fenced
	// cannot participate in conflict checks; an item with clean own write session can contest via
	// purely clean clauses even if another corroborating clause cites a fenced Obs/Item).
	ownFenced := map[string]bool{}
	for _, it := range items {
		for _, s := range it.ProvenanceSessions {
			if fencedSess[s] {
				ownFenced[it.ID] = true
			}
		}
	}

	// 3. Independent full-clause (NO truncation!) Horn grounding.
	hasClause := func(it EpistemicItem, app map[string]bool, cleanOnly bool) bool {
		if cleanOnly && ownFenced[it.ID] {
			return false
		}
		for _, cl := range it.Justifications {
			if len(cl) == 0 {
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
					if cleanOnly && fencedSess[parseObsSess(l.Ref)] {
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

	ground := func(blocked map[string]bool, cleanOnly bool) map[string]bool {
		app := map[string]bool{}
		for changed := true; changed; {
			changed = false
			for _, it := range items {
				if app[it.ID] || blocked[it.ID] || it.Withdrawn || snap.WithdrawnItems[it.ID] || len(it.Justifications) == 0 {
					continue
				}
				if cleanOnly && ownFenced[it.ID] {
					continue
				}
				if hasClause(it, app, cleanOnly) {
					app[it.ID] = true
					changed = true
				}
			}
		}
		return app
	}

	conflicts := func(attacker, target EpistemicItem) bool {
		if attacker.Withdrawn || snap.WithdrawnItems[attacker.ID] || target.Withdrawn || snap.WithdrawnItems[target.ID] {
			return false
		}
		if ownFenced[attacker.ID] || ownFenced[target.ID] {
			return false
		}
		if attacker.ClaimKey == "" || attacker.ClaimKey != target.ClaimKey {
			return false
		}
		va, oka := claimValOf(attacker)
		vt, okt := claimValOf(target)
		if !oka || !okt || va == vt {
			return false
		}
		if !attacker.ValidTime.Overlaps(target.ValidTime) {
			return false
		}
		// Core AssessCognition rule: weaker evidence cannot override stronger evidence.
		return attacker.EvidenceRank >= target.EvidenceRank
	}

	// Standard unilateral defeat operator Phi_std(S): target is defeated iff a cleanly grounded
	// opposing attacker exists in ground(S, cleanOnly=true).
	phi := func(blocked map[string]bool) map[string]bool {
		mClean := ground(blocked, true)
		supClean := map[string]bool{}
		for _, it := range items {
			if !it.Withdrawn && !snap.WithdrawnItems[it.ID] && hasClause(it, mClean, true) {
				supClean[it.ID] = true
			}
		}
		out := map[string]bool{}
		for _, target := range items {
			for _, attacker := range items {
				if supClean[attacker.ID] && conflicts(attacker, target) {
					out[target.ID] = true
					break
				}
			}
		}
		return out
	}

	u1 := phi(map[string]bool{})
	var candidates []string
	for id := range u1 {
		candidates = append(candidates, id)
	}
	slices.Sort(candidates)
	u1Count = len(candidates)

	var models []map[string]bool
	total := 1 << len(candidates)
	for mask := 0; mask < total; mask++ {
		s := map[string]bool{}
		for j, id := range candidates {
			if mask&(1<<j) != 0 {
				s[id] = true
			}
		}
		ps := phi(s)
		eq := len(ps) == len(s)
		if eq {
			for id := range s {
				if !ps[id] {
					eq = false
					break
				}
			}
		}
		if eq {
			models = append(models, ground(s, false))
		}
	}

	alwaysApp = make(map[string]bool, len(items))
	if len(models) == 0 {
		return alwaysApp, 0, u1Count
	}
	for _, it := range items {
		alwaysApp[it.ID] = true
	}
	for _, m := range models {
		for _, it := range items {
			if !m[it.ID] {
				alwaysApp[it.ID] = false
			}
		}
	}
	return alwaysApp, len(models), u1Count
}

// Verifies Owner §6: Extend Core AssessCognition (EvidenceRank asymmetry, multi-valued Assertion,
// multi-hop conflict propagation, fenced invisibility, and no CandidateOnly -> Current promotion).
func TestPhase6L2_Owner6_AsymmetricEvidenceRankAndCoreBridge(t *testing.T) {
	scope := knowledge.Scope{Kind: knowledge.ScopeProject, OwnerID: "proj1", ProjectID: "proj1"}
	a8080 := &knowledge.Assertion{Kind: knowledge.AssertPortValue, Target: "api", Value: "8080"}
	a9090 := &knowledge.Assertion{Kind: knowledge.AssertPortValue, Target: "api", Value: "9090"}
	a7070 := &knowledge.Assertion{Kind: knowledge.AssertPortValue, Target: "api", Value: "7070"}

	// Case 1: Strong Current (rank 3, port=8080) vs Weak CandidateOnly (rank 1, port=9090) +
	// dependent child of weak claim -> Strong stays Current/Usable, Weak becomes Conflict,
	// dependent child of weak becomes Unknown (multi-hop extension of Core AssessCognition!).
	inputs := []CoreNodeAssessmentInput{
		{
			Node:              knowledge.Node{ID: "strong", Version: 1, Status: "active", SessionID: "s1", Scope: scope, Assertion: a8080},
			BaseApplicability: knowledge.Current,
		},
		{
			Node:              knowledge.Node{ID: "weak", Version: 1, Status: "active", SessionID: "s2", Scope: scope, Assertion: a9090},
			BaseApplicability: knowledge.CandidateOnly,
		},
		{
			Node: knowledge.Node{
				ID: "child_of_weak", Version: 1, Status: "active", SessionID: "s2", Scope: scope,
				Dependencies: []knowledge.NodeRef{{ID: "weak", Version: 1}},
			},
			BaseApplicability: knowledge.Current,
		},
		{
			Node: knowledge.Node{
				ID: "child_of_strong", Version: 1, Status: "active", SessionID: "s1", Scope: scope,
				Dependencies: []knowledge.NodeRef{{ID: "strong", Version: 1}},
			},
			BaseApplicability: knowledge.Current,
		},
	}
	v1, proj1, err := ExtendCoreAssessment(inputs, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !v1["strong"].Usable || proj1["strong"] != knowledge.Current {
		t.Fatalf("weak evidence must NOT defeat strong claim: v=%+v proj=%v", v1["strong"], proj1["strong"])
	}
	if v1["weak"].Logical != LogicConflicted || proj1["weak"] != knowledge.Conflict {
		t.Fatalf("strong claim must defeat weak claim: v=%+v proj=%v", v1["weak"], proj1["weak"])
	}
	if v1["child_of_weak"].Usable || proj1["child_of_weak"] != knowledge.Unknown {
		t.Fatalf("dependent of defeated weak claim must not stay Current/Usable: v=%+v proj=%v", v1["child_of_weak"], proj1["child_of_weak"])
	}
	if !v1["child_of_strong"].Usable || proj1["child_of_strong"] != knowledge.Current {
		t.Fatalf("dependent of undefeated strong claim must stay Current/Usable: v=%+v proj=%v", v1["child_of_strong"], proj1["child_of_strong"])
	}

	// Case 2: Equal-rank 3-way multi-valued conflict (8080 rank 3 vs 7070 rank 3) -> BOTH Conflict,
	// unless 7070's session is fenced -> 8080 stays Current (Owner §6 fenced-invisible rule!).
	inputs2 := []CoreNodeAssessmentInput{
		{Node: knowledge.Node{ID: "n8080", Version: 1, Status: "active", SessionID: "s1", Scope: scope, Assertion: a8080}, BaseApplicability: knowledge.Current},
		{Node: knowledge.Node{ID: "n7070", Version: 1, Status: "active", SessionID: "sF", Scope: scope, Assertion: a7070}, BaseApplicability: knowledge.Current},
		{Node: knowledge.Node{ID: "cand_only", Version: 1, Status: "active", SessionID: "s1", Scope: scope}, BaseApplicability: knowledge.CandidateOnly},
	}
	_, projClean, err := ExtendCoreAssessment(inputs2, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if projClean["n8080"] != knowledge.Conflict || projClean["n7070"] != knowledge.Conflict {
		t.Fatalf("equal-rank multi-valued conflict expected both Conflict, got %+v", projClean)
	}
	if projClean["cand_only"] != knowledge.CandidateOnly {
		t.Fatalf("CandidateOnly must never be promoted to Current, got %v", projClean["cand_only"])
	}
	vFenced, projFenced, err := ExtendCoreAssessment(inputs2, map[string]bool{"sF": true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !vFenced["n8080"].Usable || projFenced["n8080"] != knowledge.Current || projFenced["n7070"] != knowledge.Withdrawn {
		t.Fatalf("fenced peer n7070 must be invisible to clean n8080: v=%+v proj=%+v", vFenced["n8080"], projFenced)
	}
}

// Verifies P5-L2-03: closed-world semantics exposes ContestedUnverified when an opposing
// non-fenced item of >= EvidenceRank is LogicUnknown, and stays false otherwise.
func TestPhase6L2_P5L203_ClosedWorldContestedUnverified(t *testing.T) {
	p := EpistemicItem{ID: "P", Version: "v1", ClaimKey: "k", Polarity: +1, EvidenceRank: 2, Justifications: [][]belief.Locator{{p6File("a", "ok")}}}
	nUnk := EpistemicItem{ID: "N", Version: "v1", ClaimKey: "k", Polarity: -1, EvidenceRank: 2, Justifications: [][]belief.Locator{{{Kind: belief.Check, Ref: "c"}}}}
	nWeakUnk := EpistemicItem{ID: "N", Version: "v1", ClaimKey: "k", Polarity: -1, EvidenceRank: 1, Justifications: [][]belief.Locator{{{Kind: belief.Check, Ref: "c"}}}}
	snap := &EvidenceSnapshot{
		Consistent: true,
		Files:      map[string]belief.FileState{"a": {Exists: true, Hashable: true, Blob: "ok"}},
		Checks:     map[string]belief.CheckState{"c": {Known: false}},
		Versions:   map[string]string{"P": "v1", "N": "v1"},
	}

	g1, _ := NewEpistemicGraph([]EpistemicItem{p, nUnk}, true)
	v1, _ := EvalSnapshot(g1, snap)
	if !v1["P"].Usable || !v1["P"].ContestedUnverified {
		t.Fatalf("expected P Usable=true with ContestedUnverified=true on >= rank Unknown opponent, got %+v", v1["P"])
	}

	g2, _ := NewEpistemicGraph([]EpistemicItem{p, nWeakUnk}, true)
	v2, _ := EvalSnapshot(g2, snap)
	if !v2["P"].Usable || v2["P"].ContestedUnverified {
		t.Fatalf("weaker Unknown opponent cannot contest stronger P, got %+v", v2["P"])
	}
}

// Verifies independent brute-force 2^|U1| Stable Defeat Model Oracle across:
//   - 1,500 random graphs with asymmetric EvidenceRank, multi-valued ClaimValue, and fenced sessions
//   - 1,000 over-bound graphs (9-11 clauses, width 1-8) with enforceBounds=false (0 unsafe, 0 flips!)
//   - OPUS-ECA-37 minimal repro & ORACLE-C zero-model GraphHasUndecidedCycle certificate
//   - ORACLE-D separated shuffle RNG stream
func TestPhase6L2_IndependentAsymmetricFencedOracleAndOverBoundDifferential(t *testing.T) {
	genRng := rand.New(rand.NewPCG(20261203, 600001))
	shufRng := rand.New(rand.NewPCG(20261203, 600002))

	// 1. 1,500 random asymmetric-rank + multi-valued + fenced-session graphs.
	vals := []string{"vA", "vB", "vC"}
	zeroModels, uniqueModels, multiModels, exactCertViolations, unsafeCount := 0, 0, 0, 0, 0
	for gi := 0; gi < 1500; gi++ {
		numKeys := 2 + genRng.IntN(2)
		numItems := 2*numKeys + 2
		items := make([]EpistemicItem, numItems)
		vers := make(map[string]string, numItems)
		for i := 0; i < numItems; i++ {
			id := fmt.Sprintf("x%d", i)
			vers[id] = "v1"
			it := EpistemicItem{
				ID:           id,
				Version:      "v1",
				EvidenceRank: 1 + genRng.IntN(3),
			}
			if i < 2*numKeys {
				it.ClaimKey = fmt.Sprintf("k%d", i/2)
				it.ClaimValue = vals[genRng.IntN(len(vals))]
			}
			if genRng.Float64() < 0.25 {
				it.ProvenanceSessions = []string{"sF"}
			} else {
				it.ProvenanceSessions = []string{"sC"}
			}
			nCl := 1 + genRng.IntN(2)
			for c := 0; c < nCl; c++ {
				if genRng.Float64() < 0.45 {
					it.Justifications = append(it.Justifications, []belief.Locator{p6File("a", "ok")})
				} else {
					d := genRng.IntN(numItems)
					if d == i {
						it.Justifications = append(it.Justifications, []belief.Locator{p6File("a", "ok")})
					} else {
						it.Justifications = append(it.Justifications, []belief.Locator{p6Dep(fmt.Sprintf("x%d", d))})
					}
				}
			}
			items[i] = it
		}
		snap := &EvidenceSnapshot{
			Consistent:     true,
			Files:          map[string]belief.FileState{"a": {Exists: true, Hashable: true, Blob: "ok"}},
			FencedSessions: map[string]bool{"sF": true},
			Versions:       vers,
		}
		alwaysApp, mCount, _ := independentStableDefeatOracle(items, snap)
		switch {
		case mCount == 0:
			zeroModels++
		case mCount == 1:
			uniqueModels++
		default:
			multiModels++
		}
		g, err := NewEpistemicGraph(items, true)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := EvalSnapshot(g, snap)

		// Permutation invariance with separated shuffle RNG (ORACLE-D).
		if gi < 300 {
			shuf := slices.Clone(items)
			shufRng.Shuffle(len(shuf), func(a, b int) { shuf[a], shuf[b] = shuf[b], shuf[a] })
			gS, _ := NewEpistemicGraph(shuf, true)
			gotS, _ := EvalSnapshot(gS, snap)
			for _, it := range items {
				if got[it.ID].Logical != gotS[it.ID].Logical || got[it.ID].Usable != gotS[it.ID].Usable {
					t.Fatalf("order dependence on asymmetric graph %d item %s", gi, it.ID)
				}
			}
		}

		// Certificate check (ORACLE-C): if GraphHasUndecidedCycle == false (L* == U*), then
		// mCount MUST be 1 and WFS MUST match the unique model with ZERO omissions!
		hasUndecided := got["x0"].GraphHasUndecidedCycle
		if !hasUndecided {
			if mCount != 1 {
				exactCertViolations++
				t.Fatalf("L*==U* certificate violated on graph %d: mCount=%d", gi, mCount)
			}
			for _, it := range items {
				if (got[it.ID].Logical == LogicApplicable) != alwaysApp[it.ID] {
					exactCertViolations++
					t.Fatalf("L*==U* exactness violated on graph %d item %s", gi, it.ID)
				}
			}
		} else if mCount == 0 {
			// Expected: every zero-model graph has GraphHasUndecidedCycle==true!
		}
		if mCount > 0 {
			for _, it := range items {
				if got[it.ID].Logical == LogicApplicable && !alwaysApp[it.ID] {
					unsafeCount++
					t.Fatalf("SOUNDNESS VIOLATION on asymmetric graph %d item %s", gi, it.ID)
				}
			}
		}
	}
	t.Logf("Phase 6 Independent Asymmetric+Fenced Oracle (1500 graphs): unsafe=%d exactCertViolations=%d zero=%d unique=%d multi=%d",
		unsafeCount, exactCertViolations, zeroModels, uniqueModels, multiModels)

	// 2. 1,000 over-bound graphs (9-11 clauses, width up to 8) -> 0 unsafe, 0 clause-order flips (P5-L2-01/02/ORACLE-A)!
	files := map[string]belief.FileState{
		"a":     {Exists: true, Hashable: true, Blob: "ok"},
		"drift": {Exists: true, Hashable: true, Blob: "bad"},
	}
	for gi := 0; gi < 1000; gi++ {
		nCl := 9 + genRng.IntN(3)
		cls := make([][]belief.Locator, nCl)
		for c := 0; c < nCl; c++ {
			w := 1 + genRng.IntN(8)
			cl := make([]belief.Locator, w)
			allOK := genRng.Float64() < 0.15
			for j := 0; j < w; j++ {
				if allOK {
					cl[j] = p6File("a", "ok")
				} else {
					cl[j] = p6File("drift", "ok")
				}
			}
			cls[c] = cl
		}
		items := []EpistemicItem{
			{ID: "P", Version: "v1", ClaimKey: "k", Polarity: +1, Justifications: [][]belief.Locator{{p6File("a", "ok")}}},
			{ID: "N", Version: "v1", ClaimKey: "k", Polarity: -1, Justifications: cls},
		}
		snap := &EvidenceSnapshot{Consistent: true, Files: files, Versions: map[string]string{"P": "v1", "N": "v1"}}
		alwaysApp, mCount, _ := independentStableDefeatOracle(items, snap)
		g1, _ := NewEpistemicGraph(items, false)
		v1, _ := EvalSnapshot(g1, snap)

		revCls := slices.Clone(cls)
		slices.Reverse(revCls)
		itemsRev := []EpistemicItem{items[0], {ID: "N", Version: "v1", ClaimKey: "k", Polarity: -1, Justifications: revCls}}
		g2, _ := NewEpistemicGraph(itemsRev, false)
		v2, _ := EvalSnapshot(g2, snap)

		if v1["P"].Logical != v2["P"].Logical || v1["N"].Logical != v2["N"].Logical {
			t.Fatalf("P5-L2-02/ORACLE-A over-bound clause flip at gi=%d", gi)
		}
		if mCount > 0 && v1["P"].Logical == LogicApplicable && !alwaysApp["P"] {
			t.Fatalf("P5-L2-01 over-bound unsafe Applicable at gi=%d", gi)
		}
	}
}

// Verifies P5-L2-08 non-test SQLiteSnapshotWorld: WorkspaceFingerprint drift rejection &
// fail-closed derived_origins error propagation.
func TestPhase6L2_P5L208_SQLiteNonTestAdapterFingerprintAndErrorFailClosed(t *testing.T) {
	ctx := context.Background()
	st, err := session.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	g, _ := NewEpistemicGraph([]EpistemicItem{
		{ID: "f1", Version: "v1", Justifications: [][]belief.Locator{{p6File("a", "ok")}}},
	}, true)

	curFP := "fp_rev_1"
	sw := &SQLiteSnapshotWorld{
		DBPath:   st.Path(),
		Files:    map[string]belief.FileState{"a": {Exists: true, Hashable: true, Blob: "ok"}},
		Versions: map[string]string{"f1": "v1"},
		WorkspaceFingerprinter: func(context.Context) (string, error) {
			return curFP, nil
		},
		OnAfterAcquire: func() {
			curFP = "fp_rev_2" // workspace mutated before exposure!
		},
	}
	v, _, err := EvalWithExposureGate(ctx, g, sw)
	if !errors.Is(err, ErrSnapshotStale) || v["f1"].Usable || v["f1"].SnapshotVerified {
		t.Fatalf("expected ErrSnapshotStale on WorkspaceFingerprint drift, got err=%v v=%+v", err, v["f1"])
	}

	// Corrupt/missing derived_origins table must fail closed in AcquireSnapshot (never swallowed).
	badDBPath := t.TempDir() + "/missing_derived.db"
	rawDB, err := sql.Open("sqlite3", badDBPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rawDB.Exec(`CREATE TABLE source_fences (epoch INTEGER, scope_kind TEXT, scope_ref TEXT)`); err != nil {
		t.Fatal(err)
	}
	rawDB.Close()

	swBad := &SQLiteSnapshotWorld{DBPath: badDBPath}
	vBad, _, err := EvalWithExposureGate(ctx, g, swBad)
	if err == nil || vBad["f1"].Usable {
		t.Fatalf("P5-L2-08: missing derived_origins table must fail closed, got err=%v v=%+v", err, vBad["f1"])
	}
}
