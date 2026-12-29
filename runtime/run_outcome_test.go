package runtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/verify"
)

func beginOutcomeRun(t *testing.T, e *Engine, id, status string, contract bool) session.RunOwner {
	t.Helper()
	ctx := t.Context()
	start := session.RunStart{RunID: "receipt-" + filepath.Base(t.Name())}
	if contract {
		state := taskstate.State{
			Delivery:       &DeliveryContract{Files: []DeliveryFile{{Path: "result.txt"}}},
			DeliveryResult: &DeliveryResult{RunID: start.RunID, Status: DeliveryPending},
		}
		raw, err := state.Encode()
		if err != nil {
			t.Fatal(err)
		}
		start.TaskState = &session.TaskStateWrite{Reason: taskstate.ReasonStart, JSON: raw}
	}
	row, _, err := e.store.BeginRun(ctx, id, start)
	if err != nil {
		t.Fatal(err)
	}
	owner := session.RunOwner{SessionID: id, RunID: row.CurrentRunID, Epoch: row.RunEpoch}
	if status != "running" {
		if err := e.store.Update(ctx, id, session.Patch{Owner: &owner, Status: &status}); err != nil {
			t.Fatal(err)
		}
	}
	return owner
}

func checkReceiptReport() verify.Report {
	return verify.Report{
		Passed: true, Scope: verify.ReviewScope{Coverage: verify.CoverageChunked},
		Levels:      map[verify.Level]verify.Status{verify.LevelExecution: verify.StatusPassed, verify.LevelFinal: verify.StatusPassed},
		EvidenceIDs: []string{"check:contract@eval:1"},
	}
}

func TestRunOutcomeTerminalStatesAndCoverage(t *testing.T) {
	e, id := notebookEngine(t)
	for _, tc := range []struct {
		name, status        string
		verified, delivered bool
	}{
		{"no_verifier", "completed", false, false},
		{"no_evidence", "completed", false, false},
		{"instruction_only", "completed", false, false},
		{"partial", "completed", false, false},
		{"uncovered", "completed", false, false},
		{"gap", "completed", false, false},
		{"check_only", "completed", true, false},
		{"check_not_artifact", "completed", true, false},
		{"artifact", "completed", true, true},
		{"stale_artifact", "completed", true, false},
		{"missing_fingerprint", "completed", true, false},
		{"cancelled_cleanup", "completed", true, false},
		{"failed", "failed", false, false},
		{"interrupted", "interrupted", false, false},
		{"waiting_gate", "waiting_gate", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			owner := beginOutcomeRun(t, e, id, tc.status, false)
			report := checkReceiptReport()
			switch tc.name {
			case "no_verifier", "failed", "interrupted", "waiting_gate":
				report = verify.Report{}
			case "no_evidence":
				report.EvidenceIDs = nil
			case "instruction_only":
				report.EvidenceIDs = []string{"steer:0123456789abcdef01234567"}
			case "partial":
				report.Scope.Coverage = verify.CoveragePartial
			case "uncovered":
				report.Scope.Uncovered = []verify.ByteRange{{From: 9, To: 18}}
			case "gap":
				report.Gaps = []verify.Gap{{Kind: "unresolved_check"}}
			case "check_not_artifact":
				report.Levels[verify.LevelArtifact] = verify.StatusPassed
			case "artifact", "cancelled_cleanup", "stale_artifact", "missing_fingerprint":
				report.Levels[verify.LevelArtifact] = verify.StatusPassed
				report.EvidenceIDs = append(report.EvidenceIDs, "file:0123456789abcdef01234567")
				evaluator, err := e.sessionEvaluator(ctx, id)
				if err != nil {
					t.Fatal(err)
				}
				env, err := evaluator.Environment(ctx)
				if err != nil || env.String() == "" {
					t.Fatalf("fixture fingerprint: %v %v", env, err)
				}
				state, err := e.loadTaskState(ctx, id)
				if err != nil {
					t.Fatal(err)
				}
				state.Verification = &taskstate.VerificationRecord{Status: "passed", Fingerprint: env.String()}
				if tc.name == "missing_fingerprint" {
					state.Verification.Fingerprint = ""
				}
				if _, err := e.putTaskState(ctx, id, taskstate.ReasonStep, state, 0, nil); err != nil {
					t.Fatal(err)
				}
				if tc.name == "stale_artifact" {
					if err := os.WriteFile(filepath.Join(e.workspace, "post-hook.txt"), []byte("changed"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				if tc.name == "cancelled_cleanup" {
					cancelled, cancel := context.WithCancel(ctx)
					cancel()
					ctx = cancelled
				}
			}
			if _, err := e.recordRunOutcome(ctx, owner, tc.status, report, nil, true, nil); err != nil {
				t.Fatal(err)
			}
			got, err := e.RunOutcome(t.Context(), id, 0)
			if err != nil || got.RunEpoch != owner.Epoch || got.RunID != owner.RunID || got.Facts.Status != tc.status || got.TaskCompleted != (tc.status == "completed") || got.VerificationPassed != tc.verified || got.DeliverySucceeded != tc.delivered || got.Coverage != report.Scope.Coverage {
				t.Fatalf("outcome: %+v %v", got, err)
			}
		})
	}
}

func TestRunOutcomeFailureBeforeReceiptAndAccessFence(t *testing.T) {
	ctx := t.Context()
	e, id := notebookEngine(t)
	owner := beginOutcomeRun(t, e, id, "running", false)
	// A terminal write that failed did not own a durable completion.
	if got, err := e.recordRunOutcome(ctx, owner, "completed", checkReceiptReport(), nil, true, nil); !errors.Is(err, session.ErrRunSuperseded) || got.TaskCompleted {
		t.Fatalf("uncommitted terminal: %+v %v", got, err)
	}
	if _, err := e.store.Reconcile(ctx, id); err != nil {
		t.Fatal(err)
	}
	if got, err := e.RunOutcome(ctx, id, 0); !errors.Is(err, session.ErrNotFound) || got.TaskCompleted {
		t.Fatalf("crashed owner recovered as settled: %+v %v", got, err)
	}
	if _, err := e.recordRunOutcome(ctx, owner, "interrupted", verify.Report{}, nil, false, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.RevokeSession(ctx, id, "withdrawn"); err != nil {
		t.Fatal(err)
	}
	if got, err := e.RunOutcome(ctx, id, owner.Epoch); !errors.Is(err, session.ErrFenced) || got.RunID != "" {
		t.Fatalf("withdrawn receipt: %+v %v", got, err)
	}
}

func TestRunOutcomeRetryBindsPreexistingReviewedFile(t *testing.T) {
	ctx := t.Context()
	e, id := notebookEngine(t)
	file := filepath.Join(e.workspace, "report.json")
	const valid = `{"ok":true}`
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(valid)
	result, err := e.runAgentWith(ctx, id, completingProvider("The report is available."), AgentOptions{
		Input: "Inspect the existing report.", Policy: "workspace", MaxSteps: 2,
		Delivery:     &DeliveryContract{Files: []DeliveryFile{{Path: "report.json"}}},
		Review:       &ReviewOptions{Enabled: true, Model: bind(e, &reviewProvider{})},
		Verification: &VerificationOptions{RequireIndependent: true},
	})
	out := result.Outcome
	if err != nil || !out.DeliverySucceeded || out.Facts.Levels[verify.LevelArtifact] == verify.StatusPassed || len(out.Facts.EvidenceIDs) != 1 {
		t.Fatalf("review-only baseline: %+v %v", out, err)
	}
	retry := func(want bool) {
		t.Helper()
		delivery, err := e.VerifyDelivery(ctx, id)
		if err != nil || delivery.Status != DeliveryVerified {
			t.Fatalf("existence contract: %+v %v", delivery, err)
		}
		got, err := e.RunOutcome(ctx, id, out.RunEpoch)
		if err != nil || !got.TaskCompleted || !got.VerificationPassed || got.DeliverySucceeded != want {
			t.Fatalf("want delivery success %t: %+v %v", want, got, err)
		}
	}
	write(`{"ok":oops}`)
	retry(false)
	write(valid)
	retry(true)
	claim, err := e.AddSessionClaim(ctx, id, ClaimView{Kind: "contract", Statement: "The report is approved.", Required: true})
	if err != nil {
		t.Fatal(err)
	}
	// Neither a fabricated check nor a real review without a claim link
	// can retroactively prove a required claim added after the gate.
	for _, ref := range []string{"check:never-ran@eval:999", out.Facts.EvidenceIDs[0]} {
		if _, err := e.SettleSessionClaim(ctx, id, claim.ID, "confirmed", []string{ref}, "host"); err != nil {
			t.Fatal(err)
		}
		retry(false)
	}
}

func TestRunOutcomeDeliveryRequiresExactClaimWitnesses(t *testing.T) {
	for _, kind := range []string{"bound", "unlinked", "unobserved", "extra_locator"} {
		t.Run(kind, func(t *testing.T) {
			ctx := t.Context()
			e, id := notebookEngine(t)
			owner := beginOutcomeRun(t, e, id, "completed", true)
			if err := os.WriteFile(filepath.Join(e.workspace, "result.txt"), []byte("ready"), 0600); err != nil {
				t.Fatal(err)
			}
			report := checkReceiptReport()
			const second, other = "check:second@eval:2", "check:other@eval:3"
			refs := []string{report.EvidenceIDs[0], second}
			report.EvidenceIDs = append(report.EvidenceIDs, other)
			if kind != "unobserved" {
				report.EvidenceIDs = append(report.EvidenceIDs, second)
			}
			fp, err := e.workspaceFingerprint(ctx, id)
			if err != nil || fp == "" {
				t.Fatalf("workspace fingerprint: %q %v", fp, err)
			}
			claim, err := e.AddSessionClaim(ctx, id, ClaimView{Kind: "contract", Statement: "Both conditions hold.", Required: true, Status: "confirmed", Fingerprint: fp, Evidence: refs})
			if err != nil {
				t.Fatal(err)
			}
			state, err := e.loadTaskState(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			state.Verification = &taskstate.VerificationRecord{Status: "passed", Fingerprint: fp}
			if _, err := e.putTaskState(ctx, id, taskstate.ReasonStep, state, 0, nil); err != nil {
				t.Fatal(err)
			}
			link := verify.Link{ClaimID: claim.ID, Evidence: refs}
			switch kind {
			case "unlinked":
				link.ClaimID = "final:0"
			case "extra_locator":
				link.Evidence = refs[:1]
			}
			report.Links = []verify.Link{link}
			initial := e.settleDelivery(ctx, owner)
			got, err := e.recordRunOutcome(ctx, owner, "completed", report, initial, true, nil)
			if err != nil || !got.VerificationPassed || got.DeliverySucceeded != (kind == "bound") {
				t.Fatalf("initial claim proof: %+v %v", got, err)
			}
			if kind != "bound" {
				return
			}
			for _, proof := range [][]string{refs[:1], {refs[0], other}, refs} {
				if _, err := e.SettleSessionClaim(ctx, id, claim.ID, "revalidated", proof, "host"); err != nil {
					t.Fatal(err)
				}
				if result, err := e.VerifyDelivery(ctx, id); err != nil || result.Status != DeliveryVerified {
					t.Fatalf("retry: %+v %v", result, err)
				}
				got, err := e.RunOutcome(ctx, id, owner.Epoch)
				if err != nil || got.DeliverySucceeded != (len(proof) == 2 && proof[1] == second) {
					t.Fatalf("retry using %v: %+v %v", proof, got, err)
				}
			}
		})
	}
}

func TestRunOutcomeDeliveryRetryRequiresCleanBaseline(t *testing.T) {
	for _, kind := range []string{"clean", "cleanup_failure", "unverified", "crash", "receipt_fault"} {
		t.Run(kind, func(t *testing.T) {
			e, id := notebookEngine(t)
			ctx := t.Context()
			owner := beginOutcomeRun(t, e, id, "completed", true)
			first := e.settleDelivery(ctx, owner)
			if first.Status != DeliveryFailed {
				t.Fatalf("missing document passed: %+v", first)
			}
			report := checkReceiptReport()
			if kind == "unverified" {
				report = verify.Report{}
			}
			if kind == "receipt_fault" {
				faultSQL(t, e, `CREATE TRIGGER reject_terminal_receipt BEFORE INSERT ON session_run_outcomes
					BEGIN SELECT RAISE(ABORT,'terminal receipt failed'); END`)
				if got, err := e.recordRunOutcome(ctx, owner, "completed", report, first, true, nil); err == nil || got.TaskCompleted || got.DeliverySucceeded {
					t.Fatalf("uncommitted receipt returned to caller: %+v %v", got, err)
				}
				faultSQL(t, e, `DROP TRIGGER reject_terminal_receipt`)
			} else if kind != "crash" {
				out, err := e.recordRunOutcome(ctx, owner, "completed", report, first, kind != "cleanup_failure", nil)
				if err != nil || !out.TaskCompleted || out.DeliverySucceeded {
					t.Fatalf("failed contract: %+v %v", out, err)
				}
			}
			if err := os.WriteFile(filepath.Join(e.workspace, "result.txt"), []byte("ready"), 0600); err != nil {
				t.Fatal(err)
			}
			retry, err := e.VerifyDelivery(ctx, id)
			if err != nil || retry.Status != DeliveryVerified {
				t.Fatalf("retry: %+v %v", retry, err)
			}
			got, err := e.RunOutcome(ctx, id, 0)
			if kind == "crash" || kind == "receipt_fault" {
				if !errors.Is(err, session.ErrNotFound) || got.DeliverySucceeded {
					t.Fatalf("retry invented absent baseline: %+v %v", got, err)
				}
				return
			}
			if err != nil || !got.TaskCompleted || got.VerificationPassed != (kind != "unverified") || got.DeliverySucceeded != (kind == "clean") || got.Facts.Delivery != DeliveryVerified {
				t.Fatalf("retry overrode verification or cleanup: %+v %v", got, err)
			}
		})
	}
}
