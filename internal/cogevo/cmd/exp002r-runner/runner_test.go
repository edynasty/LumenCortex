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
	if pilot.MaxRequests != 900 || pilot.AllowPaidNetwork {
		t.Fatalf("expected pilot MaxRequests=900 and AllowPaidNetwork=false, got %+v", pilot)
	}

	full := DefaultFullStudyBudget()
	if err := full.Validate(); err != nil {
		t.Fatalf("DefaultFullStudyBudget invalid: %v", err)
	}
	if full.MaxRequests != 4500 || full.AllowPaidNetwork {
		t.Fatalf("expected full MaxRequests=4500 and AllowPaidNetwork=false, got %+v", full)
	}

	// Mismatched arithmetic (reproducing Astra P4-14 720 vs 1080 bug) MUST be rejected.
	badMath := pilot
	badMath.MaxRequests = 720
	if err := badMath.Validate(); err == nil {
		t.Fatalf("expected arithmetic mismatch (720 != 900) to fail validation")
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
	// Verify exact two-sided alpha=0.05 sign test at d=10, p=0.80:
	// Under H0=0.5, 2*(C(10,10)+C(10,9))/1024 = 22/1024 = 0.021484 <= 0.05 (kCrit=9),
	// whereas k=8 would give 2*56/1024 = 0.109375 > 0.05 (NOT valid two-sided 0.05!).
	// Exact two-sided power at p=0.80: P(X>=9) + P(X<=1) = 0.8^10 + 10*0.8^9*0.2 + 0.2^10 + 10*0.2^9*0.8 ~= 0.375814.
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

	// Verify 80% power is reached by d=25 at p=0.80 (two-sided alpha=0.05).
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
	if !proof.RestartPostCapBlockedPass {
		t.Fatalf("CE-12: request after proxy restart MUST remain blocked with 0 extra upstream hits: %+v", proof)
	}
	if !proof.UntaggedRequestBlockedPass || !proof.WrongModelBlockedPass || !proof.NonLoopbackRefusedPass || proof.SharedSub2APIKeyTouched {
		t.Fatalf("safety boundary check failed: %+v", proof)
	}
}

func TestExp002RPairedForkV1V2V3IsolationAndDryRun(t *testing.T) {
	rep, err := buildDryRunReport()
	if err != nil {
		t.Fatalf("buildDryRunReport failed: %v", err)
	}
	if !rep.AllOfflineGatesPass || rep.PaidModelRequestsSent != 0 || rep.ExperimentStatus != "NOT_READY_OFFLINE_DRY_RUN_ONLY" {
		t.Fatalf("dry-run report failed invariants: %+v", rep)
	}
	if len(rep.PairedForkV1V2V3Checks) != 4 {
		t.Fatalf("expected 4 synthetic paired-fork families, got %d", len(rep.PairedForkV1V2V3Checks))
	}
	for _, r := range rep.PairedForkV1V2V3Checks {
		if !r.V1CorrectPatchPass || !r.V1WrongPatchFails || !r.V2ZeroLeakGitScan || !r.V3BranchIsolatedPass {
			t.Fatalf("V1/V2/V3 failed for %s: %+v", r.TaskID, r)
		}
	}
}
