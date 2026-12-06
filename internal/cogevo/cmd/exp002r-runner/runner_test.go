package main

import (
	"math"
	"testing"
)

func TestExp002RBudgetSingleAuthorityAndOfflineLock(t *testing.T) {
	pilot := DefaultPilotBudget()
	if err := pilot.Validate(); err != nil {
		t.Fatalf("DefaultPilotBudget invalid: %v", err)
	}
	if pilot.BranchMaxRequests != 900 || pilot.PreforkMaxRequests != 250 || pilot.RecoveryReserveRequests != 150 || pilot.MaxRequests != 1300 || pilot.AllowPaidNetwork {
		t.Fatalf("unexpected pilot budget authority: %+v", pilot)
	}

	full := DefaultFullStudyBudget()
	if err := full.Validate(); err != nil {
		t.Fatalf("DefaultFullStudyBudget invalid: %v", err)
	}
	if full.ForkCount != 120 || full.BranchMaxRequests != 5400 || full.PreforkMaxRequests != 1500 || full.RecoveryReserveRequests != 600 || full.MaxRequests != 7500 || full.AllowPaidNetwork {
		t.Fatalf("unexpected full study budget authority: %+v", full)
	}

	// Legacy contradictory or mismatched budgets (720, 900, 1080, 4500) MUST fail validation.
	for _, badCap := range []int{720, 900, 1080, 4500} {
		badMath := pilot
		badMath.MaxRequests = badCap
		if err := badMath.Validate(); err == nil {
			t.Fatalf("expected legacy/mismatched MaxRequests=%d to fail validation", badCap)
		}
	}

	// Paid network unlock MUST be rejected while NOT_READY.
	paid := pilot
	paid.AllowPaidNetwork = true
	if err := paid.Validate(); err == nil {
		t.Fatalf("expected AllowPaidNetwork=true to fail validation")
	}

	// Alternate model MUST be rejected.
	wrongModel := pilot
	wrongModel.ModelID = "claude-opus-5.5"
	if err := wrongModel.Validate(); err == nil {
		t.Fatalf("expected alternate model ID to fail validation")
	}
}

func TestExp002RExactTwoSidedSignTestPower(t *testing.T) {
	c10 := ExactTwoSidedSignTestPower(10, 0.80, 0.05)
	if c10.CriticalMinWins != 9 {
		t.Fatalf("expected two-sided kCrit=9 for d=10 alpha=0.05, got %+v", c10)
	}
	if math.Abs(c10.ExactSizeAlpha-(22.0/1024.0)) > 1e-9 {
		t.Fatalf("unexpected exact two-sided alpha size: got %.9f want %.9f", c10.ExactSizeAlpha, 22.0/1024.0)
	}
	if math.Abs(c10.ExactPower-0.375814) > 1e-4 {
		t.Fatalf("unexpected exact two-sided power for d=10 p=0.80: got %.6f", c10.ExactPower)
	}

	c25 := ExactTwoSidedSignTestPower(25, 0.80, 0.05)
	if c25.ExactPower < 0.80 || c25.ExactSizeAlpha > 0.05 {
		t.Fatalf("expected >=80%% two-sided power at d=25 p=0.80, got %+v", c25)
	}
}

func TestExp002RHardRequestCapLoopbackAndRestartPersistence(t *testing.T) {
	proof, err := RunHardCapLoopbackProof(12)
	if err != nil {
		t.Fatalf("RunHardCapLoopbackProof failed: %v", err)
	}
	if proof.ActualUpstreamHits != 12 {
		t.Fatalf("CE-12: expected EXACTLY 12 upstream hits, got %d (%+v)", proof.ActualUpstreamHits, proof)
	}
	if proof.RejectedWithHTTP429 != 5 {
		t.Fatalf("CE-12: expected 5 requests hard-rejected with HTTP 429, got %d (%+v)", proof.RejectedWithHTTP429, proof)
	}
	if !proof.RestartPostCapBlockedPass || !proof.PersistFailClosed503Pass || !proof.DuplicateJSONKeyBlockedPass ||
		!proof.UntaggedRequestBlockedPass || !proof.MalformedTagBlockedPass || !proof.DuplicateIDBlockedPass ||
		!proof.WrongModelBlockedPass || !proof.BranchStepCapBlockedPass || !proof.RecoverySeparateCountPass ||
		!proof.NonLoopbackRefusedPass || !proof.Gateway18080RefusedPass ||
		proof.MaxObservedInFlight > 2 || proof.UpstreamAuthHeadersObserved != 0 || !proof.LedgerSeqStrictlyMonotonic {
		t.Fatalf("Phase 6 loopback safety boundary proof failed: %+v", proof)
	}
}

func TestExp002RPairedForkV1V2V3IsolationAndDryRun(t *testing.T) {
	rep, err := buildDryRunReport("2026-12-03T00:00:00Z")
	if err != nil {
		t.Fatalf("buildDryRunReport failed: %v", err)
	}
	if !rep.AllOfflineGatesPass || rep.ExperimentStatus != "NOT_READY_OFFLINE_PREFLIGHT_ONLY" || rep.LoopbackHardCapProof.ExternalNetworkDialAttempts != 0 {
		t.Fatalf("dry-run report failed invariants: %+v", rep)
	}
	if len(rep.PairedForkV1V2V3Checks) != 4 {
		t.Fatalf("expected 4 synthetic paired-fork families, got %d", len(rep.PairedForkV1V2V3Checks))
	}
	for _, r := range rep.PairedForkV1V2V3Checks {
		if !r.V1GoodPatchBehaviorPass || !r.V1WrongPlusAnswerLineFails || !r.V1StalePatchFails || !r.V1BlindEditPatchFails ||
			!r.V2CleanCandidatePass || !r.V2PositiveUntrackedDetected || !r.V2PositiveGitHistoryDetected ||
			!r.V3SnapshotBindsHeadAndMode || !r.V3BranchIsolatedPass || !r.V3LocatorOnlyZeroProsePass || !r.V3EqualBytePlaceboExactPass {
			t.Fatalf("Phase 6 V1/V2/V3 behavioral/non-vacuous check failed for %s: %+v", r.TaskID, r)
		}
	}
}
