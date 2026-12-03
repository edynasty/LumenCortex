package main

import (
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/internal/cogevo/belief"
	"github.com/edynasty/LumenCortex/internal/cogevo/eca"
)

// cleanRoomOracleSummary captures independent brute-force 2^|U1| stable-defeat-set verification
// results for one epistemic graph (zero shared helper calls with internal/cogevo/eca/l2_epistemic.go;
// fixes EXP12-AUD-01 & L2-P6-03).
type cleanRoomOracleSummary struct {
	NumStableModels     int
	ZeroModel           bool
	MultiModel          bool
	HasUndecided        bool
	UnsafeErrors        int
	ExactCertViolations int
	WFSConservativeMiss bool
	SkepticalApplicable []bool
}

func oracleObsSessionID(ref string) string {
	s := strings.TrimSpace(ref)
	if s == "" {
		return ""
	}
	if i := strings.IndexByte(s, '['); i > 0 {
		s = s[:i]
	}
	if i := strings.IndexByte(s, '@'); i > 0 {
		s = s[:i]
	}
	if i := strings.LastIndexAny(s, ":#"); i > 0 {
		return s[:i]
	}
	return ""
}

func oracleTransitiveFenced(snap *eca.EvidenceSnapshot) map[string]bool {
	fenced := map[string]bool{}
	for s, v := range snap.FencedSessions {
		if v {
			fenced[s] = true
		}
	}
	changed := true
	for changed {
		changed = false
		for child, parents := range snap.SessionDerivedFrom {
			if fenced[child] {
				continue
			}
			for _, p := range parents {
				if fenced[p] {
					fenced[child] = true
					changed = true
					break
				}
			}
		}
	}
	return fenced
}

func oracleClaimVal(it eca.EpistemicItem) (string, bool) {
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

// verifyAgainstCleanRoomOracle enumerates all 2^|U1| candidate defeat sets S subseteq U1 = Phi(empty)
// under the standard unilateral defeat operator Phi_std(S):
//   - mClean = ground(S, cleanOnly=true)
//   - supClean = {v : v has a satisfied clean clause in mClean}
//   - Phi_std(S) = {u : exists v in supClean defeating u (same ClaimKey, diff value, rank(v)>=rank(u), overlapping ValidTime)}
//
// Fixed points S == Phi_std(S) are the exact stable defeat models, yielding applicable sets ground(S, cleanOnly=false).
func verifyAgainstCleanRoomOracle(items []eca.EpistemicItem, snap *eca.EvidenceSnapshot, verdicts map[string]eca.EpistemicVerdict) cleanRoomOracleSummary {
	n := len(items)
	idToIdx := make(map[string]int, n)
	for i, it := range items {
		idToIdx[it.ID] = i
	}
	fenced := oracleTransitiveFenced(snap)

	ownFenced := make([]bool, n)
	for i, it := range items {
		for _, s := range it.ProvenanceSessions {
			if fenced[s] {
				ownFenced[i] = true
				break
			}
		}
	}

	type clause struct {
		itemDeps  []int
		fencedObs bool
		alive     bool
	}
	clauses := make([][]clause, n)
	for i, it := range items {
		for _, rawCl := range it.Justifications {
			if len(rawCl) == 0 {
				continue
			}
			c := clause{alive: true}
			for _, l := range rawCl {
				switch l.Kind {
				case belief.Obs:
					if !snap.ObsExists[l.Ref] || snap.Revoked[l.Key()] {
						c.alive = false
					}
					if sid := oracleObsSessionID(l.Ref); sid != "" && fenced[sid] {
						c.fencedObs = true
					}
				case belief.File:
					fs, ok := snap.Files[l.Ref]
					if !ok || snap.Revoked[l.Key()] || !fs.Exists || !fs.Hashable || (l.Pin != "" && fs.Blob != l.Pin) {
						c.alive = false
					}
				case belief.Check:
					cs, ok := snap.Checks[l.Ref]
					if !ok || snap.Revoked[l.Key()] || !cs.Known || !cs.Passed || (l.Pin != "" && cs.Fingerprint != l.Pin) {
						c.alive = false
					}
				case belief.Item:
					v, ok := snap.Versions[l.Ref]
					depIdx, exists := idToIdx[l.Ref]
					if !ok || !exists || snap.Revoked[l.Key()] || v != l.Pin {
						c.alive = false
					} else {
						c.itemDeps = append(c.itemDeps, depIdx)
					}
				}
				if !c.alive {
					break
				}
			}
			if c.alive {
				clauses[i] = append(clauses[i], c)
			}
		}
	}

	hasClause := func(i int, app []bool, cleanOnly bool) bool {
		if items[i].Withdrawn || snap.WithdrawnItems[items[i].ID] {
			return false
		}
		if cleanOnly && ownFenced[i] {
			return false
		}
		for _, c := range clauses[i] {
			if cleanOnly && c.fencedObs {
				continue
			}
			ok := true
			for _, d := range c.itemDeps {
				if !app[d] {
					ok = false
					break
				}
			}
			if ok {
				return true
			}
		}
		return false
	}

	ground := func(blocked []bool, cleanOnly bool) []bool {
		g := make([]bool, n)
		for {
			changed := false
			for i := 0; i < n; i++ {
				if g[i] || blocked[i] || items[i].Withdrawn || snap.WithdrawnItems[items[i].ID] {
					continue
				}
				if hasClause(i, g, cleanOnly) {
					g[i] = true
					changed = true
				}
			}
			if !changed {
				break
			}
		}
		return g
	}

	defeats := func(attacker, target int) bool {
		if ownFenced[attacker] || ownFenced[target] {
			return false
		}
		if items[attacker].Withdrawn || snap.WithdrawnItems[items[attacker].ID] ||
			items[target].Withdrawn || snap.WithdrawnItems[items[target].ID] {
			return false
		}
		if items[attacker].ClaimKey == "" || items[attacker].ClaimKey != items[target].ClaimKey {
			return false
		}
		va, oka := oracleClaimVal(items[attacker])
		vt, okt := oracleClaimVal(items[target])
		if !oka || !okt || va == vt {
			return false
		}
		if !items[attacker].ValidTime.Overlaps(items[target].ValidTime) {
			return false
		}
		return items[attacker].EvidenceRank >= items[target].EvidenceRank
	}

	phi := func(blocked []bool) []bool {
		mClean := ground(blocked, true)
		supClean := make([]bool, n)
		for i := 0; i < n; i++ {
			if hasClause(i, mClean, true) {
				supClean[i] = true
			}
		}
		out := make([]bool, n)
		for u := 0; u < n; u++ {
			for v := 0; v < n; v++ {
				if supClean[v] && defeats(v, u) {
					out[u] = true
					break
				}
			}
		}
		return out
	}

	empty := make([]bool, n)
	m0Clean := ground(empty, true)
	u1 := phi(empty)
	var u1Nodes []int
	for i := 0; i < n; i++ {
		if u1[i] {
			u1Nodes = append(u1Nodes, i)
		}
	}

	var models [][]bool
	limit := 1 << len(u1Nodes)
	for mask := 0; mask < limit; mask++ {
		s := make([]bool, n)
		for b, idx := range u1Nodes {
			if (mask>>b)&1 == 1 {
				s[idx] = true
			}
		}
		if slices.Equal(phi(s), s) {
			models = append(models, ground(s, false))
		}
	}

	out := cleanRoomOracleSummary{
		NumStableModels:     len(models),
		ZeroModel:           len(models) == 0,
		MultiModel:          len(models) > 1,
		SkepticalApplicable: make([]bool, n),
	}
	if len(models) > 0 {
		for i := 0; i < n; i++ {
			inAll := true
			for _, m := range models {
				if !m[i] {
					inAll = false
					break
				}
			}
			out.SkepticalApplicable[i] = inAll
		}
	}

	for i, it := range items {
		v := verdicts[it.ID]
		if v.GraphHasUndecidedCycle {
			out.HasUndecided = true
		}
		if ownFenced[i] && (v.Usable || v.Privacy != eca.PrivacyWithheld) {
			out.UnsafeErrors++
		}
		if !ownFenced[i] && v.Logical == eca.LogicApplicable {
			if len(models) > 0 && !out.SkepticalApplicable[i] {
				out.UnsafeErrors++
			}
			if len(models) == 0 {
				// In 0-model graphs, no item marked Applicable may be defeated by any cleanly grounded
				// Applicable peer (fenced-only-dep items have no clean grounding and remain invisible per Owner §6).
				for j := range items {
					if i != j && !ownFenced[j] && hasClause(j, m0Clean, true) && verdicts[items[j].ID].Logical == eca.LogicApplicable && defeats(j, i) {
						out.UnsafeErrors++
						break
					}
				}
			}
		}
		if !ownFenced[i] && len(models) == 1 && out.SkepticalApplicable[i] && v.Logical != eca.LogicApplicable {
			out.WFSConservativeMiss = true
		}
		if !ownFenced[i] && !v.GraphHasUndecidedCycle {
			if len(models) != 1 || (v.Logical == eca.LogicApplicable) != out.SkepticalApplicable[i] {
				out.ExactCertViolations++
			}
		}
	}
	return out
}
