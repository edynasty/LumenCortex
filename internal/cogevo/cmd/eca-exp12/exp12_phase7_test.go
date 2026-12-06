package main

import (
	"testing"
)

// TestEXP012Part2_CleanRoomOracleAndActiveEdges verifies EXP12-AUD-01 & L2-P6-03/04/05/06:
//   - T-4096, E-4096, T-10000-pure, AsymFenced-1500, and OverBound-1000 ALL run with active
//     belief.Item Pin+Versions and clean-room 2^|U1| oracle verification (0 unsafe, 0 cert violations).
//   - T-10000-pure finds real undecided/zero-model cycles (> 1,500, not vacuous 0!).
//   - Live chains report honest |S|=1 O(N) (~4x) vs |S|=N O(N^2) (>10x) and dual-SCC S=2000 <= 150k.
//   - Real OPUS-ECA-38 K=2000 (4,000 items, 2,000 keys) passes all-conflicted.
func TestEXP012Part2_CleanRoomOracleAndActiveEdges(t *testing.T) {
	rep := runPart2()
	if rep.T4096ExhaustiveGraphs != 4096 || rep.T4096UnsafeErrors != 0 || rep.T4096ExactCertViolations != 0 {
		t.Fatalf("T-4096 mismatch: %+v", rep)
	}
	if rep.T4096ZeroModelGraphs != 448 || rep.T4096WFSConservativeMisses > 64 {
		t.Fatalf("T-4096 expected active Pin+Versions (448 zero-model, <=64 WFS misses), got zero=%d misses=%d",
			rep.T4096ZeroModelGraphs, rep.T4096WFSConservativeMisses)
	}
	if rep.E4096ExhaustiveGraphs != 4096 || rep.E4096UnsafeErrors != 0 || rep.E4096ExactCertViolations != 0 {
		t.Fatalf("E-4096 mismatch: %+v", rep)
	}
	if rep.T10000PureGraphs != 10000 || rep.T10000PureUnsafeErrors != 0 || rep.T10000PureExactCertViolations != 0 || rep.T10000PureOrderErrors != 0 {
		t.Fatalf("T-10000-pure errors: %+v", rep)
	}
	if rep.T10000PureUndecidedCycleGraphs < 1500 || rep.T10000PureZeroModelGraphs < 1500 {
		t.Fatalf("T-10000-pure item edges appear inactive (undecided=%d zeroModel=%d)",
			rep.T10000PureUndecidedCycleGraphs, rep.T10000PureZeroModelGraphs)
	}
	if rep.AsymFenced1500Graphs != 1500 || rep.AsymFenced1500UnsafeErrors != 0 || rep.AsymFenced1500ExactCertFail != 0 {
		t.Fatalf("AsymFenced-1500 errors: unsafe=%d cert=%d", rep.AsymFenced1500UnsafeErrors, rep.AsymFenced1500ExactCertFail)
	}
	if rep.OverBound1000Graphs != 1000 || rep.OverBound1000UnsafeErrors != 0 || rep.OverBound1000ClauseFlips != 0 || !rep.StrictAdmissionRejectPass {
		t.Fatalf("OverBound-1000 errors: %+v", rep)
	}
	if !rep.LinearChainAllApplicableVerified || rep.LinearChainSingleSessRatio > 4.2 {
		t.Fatalf("|S|=1 live chain scaling failed: app=%v ratio=%.4f", rep.LinearChainAllApplicableVerified, rep.LinearChainSingleSessRatio)
	}
	if rep.DistinctSessionsRatio < 10.0 {
		t.Fatalf("|S|=N honest accounting expected O(N^2) ratio >= 10x, got %.4f", rep.DistinctSessionsRatio)
	}
	if rep.DerivedSessionChainS2000Evals > 150000 {
		t.Fatalf("dual-SCC derived chain S=2000 expected <= 150k evals, got %d", rep.DerivedSessionChainS2000Evals)
	}
	if rep.OX38K2000Items != 4000 || rep.OX38K2000Keys != 2000 || !rep.OX38K2000AllConflictedPass {
		t.Fatalf("OX38 K=2000 failed: items=%d keys=%d pass=%v", rep.OX38K2000Items, rep.OX38K2000Keys, rep.OX38K2000AllConflictedPass)
	}
	if !rep.FencedOpponentCleanPass || !rep.SQLiteMVCCAndCancelErrorPass {
		t.Fatalf("fenced/SQLite checks failed: fenced=%v sqlite=%v", rep.FencedOpponentCleanPass, rep.SQLiteMVCCAndCancelErrorPass)
	}
}
