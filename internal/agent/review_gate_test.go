package agent

import (
	"context"
	"errors"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/evaluator"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/protocol"
)

type resultReviewer struct {
	result  verify.ReviewResult
	err     error
	calls   int
	request verify.ReviewRequest
}

func (r *resultReviewer) Review(_ context.Context, req verify.ReviewRequest) (verify.ReviewResult, error) {
	r.calls++
	r.request = req
	return r.result, r.err
}

func TestInvalidReviewBlocksCompletionAndKeepsUsage(t *testing.T) {
	for _, test := range []struct {
		name     string
		findings []verify.ReviewFinding
		err      error
	}{
		{"contradictory pass", []verify.ReviewFinding{{Severity: verify.SeverityMajor, Issue: "wrong result"}}, nil},
		{"unknown severity", []verify.ReviewFinding{{Severity: "unrecognized", Issue: "wrong result"}}, nil},
		{"empty issue", []verify.ReviewFinding{{Severity: verify.SeverityMinor}}, nil},
		{"failed response with usage", nil, errors.New("invalid response")},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := newRunningStore("review")
			provider := &scriptedProvider{responses: []protocol.ProviderResponse{
				{Message: protocol.Message{Content: "done"}},
				{Message: protocol.Message{Content: "still done"}},
			}}
			reviewer := &resultReviewer{result: verify.ReviewResult{
				Passed: true, Source: verify.SourceIndependent, Model: "test/review", RequestID: "review-1",
				Findings: test.findings, Usage: protocol.Usage{TotalTokens: 47}, CostKnown: true, CostUSD: 0.125,
			}, err: test.err}
			loop := Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}, Reviewer: reviewer}
			result, err := loop.Run(context.Background(), "review", Options{
				Session: testRef, MaxSteps: 5, Verification: VerificationOptions{Review: true, RequireIndependent: true, MaxRepairs: 1},
			})
			if !errors.Is(err, ErrSemanticUnverified) || result.Status != StatusInterrupted {
				t.Fatalf("invalid review accepted: result=%+v err=%v", result, err)
			}
			if reviewer.calls != 1 || result.Usage.TotalTokens != 47 || result.Spend.KnownCostUSD != 0.125 {
				t.Fatalf("rejected review accounting: calls=%d usage=%+v spend=%+v", reviewer.calls, result.Usage, result.Spend)
			}
			record := store.ts.Verification
			if record == nil || record.Review == nil || record.Review.Passed || record.Review.RequestID != "review-1" {
				t.Fatalf("failed review was lost: %+v", record)
			}
			if len(completionBlocked(store)) != 1 {
				t.Fatalf("missing bounded repair feedback: %+v", completionBlocked(store))
			}
		})
	}
}

func TestReviewFailureCanBeRepairedWithFreshHostEvidence(t *testing.T) {
	for _, test := range []struct {
		name, fingerprint string
		hostPass          bool
	}{
		{"unchanged", "before", true},
		{"unknown fingerprint", "", true},
		{"changed without evidence", "after", false},
		{"verified repair", "after", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := newRunningStore("repair-review")
			fingerprint := "before"
			reviewer := &resultReviewer{result: verify.ReviewResult{Passed: false, Source: verify.SourceIndependent,
				Findings: []verify.ReviewFinding{{Severity: verify.SeverityMajor, Issue: "the result is wrong"}}}}
			loop := Loop{Store: store, Reviewer: reviewer, Evidence: func(context.Context) (taskstate.Evidence, error) {
				return taskstate.Evidence{Fingerprint: fingerprint}, nil
			}}
			r := &run{ts: store.ts, spend: &Spend{}}
			opts := Options{Verification: VerificationOptions{Review: true, RequireIndependent: true, MaxRepairs: 2}}
			feedback, cause := loop.verificationGate(context.Background(), "repair-review", r, opts, 1, "done", nil, nil)
			if feedback == "" || cause != nil {
				t.Fatalf("first failed review: %q %v", feedback, cause)
			}
			fingerprint = test.fingerprint
			if test.hostPass {
				loop.Verifier = &scriptedVerifier{results: [][]verify.Verdict{{{Level: verify.LevelSemantic, Source: verify.SourceIndependent, Status: verify.StatusPassed, Check: "real-host-check"}}}}
			}
			feedback, cause = loop.verificationGate(context.Background(), "repair-review", r, opts, 2, "repaired", nil, nil)
			wantPass := test.fingerprint == "after" && test.hostPass
			if (feedback == "" && cause == nil) != wantPass {
				t.Fatalf("feedback=%q cause=%v wantPass=%v", feedback, cause, wantPass)
			}
			if reviewer.calls != 1 || r.ts.Verification.Review == nil || r.ts.Verification.Review.Passed {
				t.Fatal("review retried or failed history erased")
			}
		})
	}
}

func TestUnadmittedReviewFailureDoesNotInventModelRequest(t *testing.T) {
	store := newRunningStore("unadmitted-review")
	loop := Loop{Store: store, Reviewer: &resultReviewer{
		result: verify.ReviewResult{AttemptState: verify.ReviewAttemptPreSendRefused},
		err:    errors.New("no configured reviewer"),
	}}
	r := &run{ts: store.ts, spend: &Spend{}}
	feedback, cause := loop.verificationGate(context.Background(), "unadmitted-review", r,
		Options{Verification: VerificationOptions{Review: true, RequireIndependent: true, MaxRepairs: 1}}, 1, "done", nil, nil)
	if feedback == "" || cause != nil {
		t.Fatalf("failure did not block: %q %v", feedback, cause)
	}
	if r.spend.ModelRequests != 0 || r.spend.UnknownCostRequests != 0 || r.spend.KnownTokens != 0 {
		t.Fatalf("invented consumption: %+v", r.spend)
	}
}

// An optional review is a host advisory: a negative opinion is recorded and reported on the review event, but it
// neither compels another model step nor blocks completion, and it never becomes a hard repair.
func TestOptionalReviewAdvisesOnceWithoutCertifyingItself(t *testing.T) {
	for _, test := range []struct {
		name            string
		checks          *scriptedChecks
		verifier        *scriptedVerifier
		requireSemantic bool
		budget          config.Budget
		reviews         int
		skipped         int
	}{
		{name: "no gate", reviews: 1},
		{name: "required build passing", checks: &scriptedChecks{verdicts: []evaluator.Verdict{{Result: evaluator.Result{Check: "build", Kind: evaluator.KindBuild, Status: evaluator.StatusPassed}, Passed: true}}}, reviews: 1},
		{name: "hard semantic already satisfied", requireSemantic: true,
			verifier: &scriptedVerifier{results: [][]verify.Verdict{{{Level: verify.LevelSemantic, Source: verify.SourceApprovedSpec, Check: "approved", Status: verify.StatusPassed}}}}, reviews: 1},
		{name: "no model budget for the opinion", budget: config.Budget{MaxModelRequests: 1}, skipped: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := newRunningStore("optional-review")
			provider := &scriptedProvider{responses: []protocol.ProviderResponse{{Message: protocol.Message{Content: "done"}}}}
			reviewer := &resultReviewer{result: verify.ReviewResult{Passed: false, Source: verify.SourceIndependent, Model: "test/review", RequestID: "review-1",
				Findings: []verify.ReviewFinding{{Severity: verify.SeverityMajor, Issue: "the answer skips the cited file"}}}}
			var reviewEvents, skippedEvents []map[string]any
			loop := Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}, Reviewer: reviewer, Emit: func(e Event) {
				switch e.Type {
				case "verification.review":
					reviewEvents = append(reviewEvents, e.Data)
				case "verification.review_skipped":
					skippedEvents = append(skippedEvents, e.Data)
				}
			}}
			if test.checks != nil {
				loop.Checks = test.checks
			}
			if test.verifier != nil {
				loop.Verifier = test.verifier
			}
			result, err := loop.Run(context.Background(), "optional-review", Options{
				Session: testRef, MaxSteps: 1, Budget: test.budget,
				Verification: VerificationOptions{Review: true, RequireSemantic: test.requireSemantic},
			})
			if err != nil || result.Status != StatusCompleted || result.Final != "done" {
				t.Fatalf("optional opinion blocked completion: result=%+v err=%v", result, err)
			}
			if blocked := completionBlocked(store); len(blocked) != 0 {
				t.Fatalf("advisory compelled a correction: %+v", blocked)
			}
			if reviewer.calls != test.reviews || len(reviewEvents) != test.reviews || len(skippedEvents) != test.skipped {
				t.Fatalf("reviews calls=%d events=%d skipped=%d, want %d %d %d", reviewer.calls, len(reviewEvents), len(skippedEvents), test.reviews, test.reviews, test.skipped)
			}
			if test.skipped == 1 && skippedEvents[0]["reason"] != "budget" {
				t.Fatalf("skip reason=%v, want budget", skippedEvents[0]["reason"])
			}
			record := store.ts.Verification
			if test.reviews == 0 {
				if record != nil && record.Review != nil {
					t.Fatalf("a refused opinion was recorded: %+v", record.Review)
				}
				return
			}
			if reviewEvents[0]["advisory"] != true || reviewEvents[0]["passed"] != false {
				t.Fatalf("review event = %+v, want advisory and failed", reviewEvents[0])
			}
			if record == nil || record.Review == nil || record.Review.Passed {
				t.Fatalf("failed optional review was not recorded: %+v", record)
			}
			if len(record.Attempts) != 0 {
				t.Fatalf("advisory created a hard repair attempt: %+v", record.Attempts)
			}
		})
	}
}
