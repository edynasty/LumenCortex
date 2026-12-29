package agent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/evaluator"
	"github.com/edynasty/LumenCortex/internal/session"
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

func TestPartialReviewDoesNotCertifyLongAnswer(t *testing.T) {
	for _, scope := range []verify.ReviewScope{{}, {Coverage: verify.CoveragePartial, Uncovered: []verify.ByteRange{{From: 4096, To: 18000}}}} {
		store := newRunningStore("scope")
		final := strings.Repeat("a", 18000) + " critical tail"
		p := &scriptedProvider{responses: []protocol.ProviderResponse{answerOf(final), answerOf("again")}}
		reviewer := &resultReviewer{result: verify.ReviewResult{Passed: true, Scope: scope}}
		loop := Loop{Models: testModels(p), Store: store, Tools: fakeTools{}, Reviewer: reviewer}
		result, err := loop.Run(t.Context(), "scope", Options{Session: testRef, MaxSteps: 3, Verification: VerificationOptions{RequireIndependent: true, Review: true, MaxRepairs: 1}})
		if !errors.Is(err, ErrSemanticUnverified) || reviewer.calls != 1 || result.Report.Passed || len(p.seen) != 2 {
			t.Fatalf("partial pass %+v calls=%d err=%v", result, reviewer.calls, err)
		}
		if got := completionBlocked(store); len(got) != 1 || !strings.Contains(got[0].Content, "incomplete_coverage") {
			t.Fatalf("repair did not identify missing coverage: %v", got)
		}
	}
}

func TestEvidenceGapRepairsBeforeReviewer(t *testing.T) {
	store := newRunningStore("artifacts")
	p := &scriptedProvider{responses: []protocol.ProviderResponse{answerOf("Updated `wrong.go`"), answerOf("Updated `ok.go`")}}
	reviewer := &resultReviewer{result: verify.ReviewResult{Passed: true, RequestID: "rq-ok"}}
	facts := verify.RunEvidence{Executions: []verify.ExecutionFact{{ID: "exec:1", Outcome: "completed"}}, Artifacts: []verify.ArtifactFact{{ID: "file:1", Path: "ok.go", ExecutionID: "exec:1", Verified: true, Exists: true, Change: "changed"}}}
	loop := Loop{Models: testModels(p), Store: store, Tools: fakeTools{}, Reviewer: reviewer, ReviewEvidence: func(context.Context, session.RunOwner) (verify.RunEvidence, error) { return facts, nil }}
	result, err := loop.Run(t.Context(), "artifacts", Options{Session: testRef, MaxSteps: 3, Verification: VerificationOptions{RequireIndependent: true, Review: true, MaxRepairs: 1}})
	if err != nil || result.Final != "Updated `ok.go`" || !result.Report.Passed || reviewer.calls != 1 || len(reviewer.request.Links) != 1 || reviewer.request.Links[0].Evidence[0] != "file:1" {
		t.Fatalf("wrong review: %+v err=%v calls=%d request=%+v", result, err, reviewer.calls, reviewer.request)
	}
	if got := completionBlocked(store); len(got) != 1 || !strings.Contains(got[0].Content, `"kind":"missing_diff","ref":"wrong.go"`) {
		t.Fatalf("repair did not name the false claim: %v", got)
	}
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
			feedback, cause := loop.verificationGate(context.Background(), &store.state, r, opts, 1, "done", nil, nil)
			if feedback == "" || cause != nil {
				t.Fatalf("first failed review: %q %v", feedback, cause)
			}
			fingerprint = test.fingerprint
			if test.hostPass {
				loop.Verifier = &scriptedVerifier{results: [][]verify.Verdict{{{Level: verify.LevelSemantic, Source: verify.SourceIndependent, Status: verify.StatusPassed, Check: "real-host-check"}}}}
			}
			feedback, cause = loop.verificationGate(context.Background(), &store.state, r, opts, 2, "repaired", nil, nil)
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

func TestAcceptedReviewOnlyCoversTheReviewedProposal(t *testing.T) {
	for _, tc := range []struct {
		name, initial, current, final, brief string
		seq                                  int64
		pass                                 bool
	}{
		{"same check from cache", "a", "a", "done", "", 1, true},
		{"new check evidence", "a", "a", "done", "", 2, false},
		{"different answer", "a", "a", "actually not done", "", 1, false},
		{"new objective", "a", "a", "done", "also deliver the charts", 1, false},
		{"changed files", "a", "b", "done", "", 1, false},
		{"unreadable now", "a", "", "done", "", 1, false},
		{"unreadable at review", "", "a", "done", "", 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newRunningStore("repeat")
			fingerprint := tc.initial
			reviewer := &resultReviewer{result: verify.ReviewResult{Passed: true}}
			loop := Loop{Store: store, Reviewer: reviewer, Evidence: func(context.Context) (taskstate.Evidence, error) {
				return taskstate.Evidence{Fingerprint: fingerprint}, nil
			}}
			r := &run{ts: store.ts, spend: &Spend{}}
			opts := Options{Verification: VerificationOptions{Review: true, RequireIndependent: true}}
			checks := []evaluator.Verdict{{Result: evaluator.Result{Check: "build", Kind: evaluator.KindBuild, Status: evaluator.StatusPassed, Seq: 1}, Passed: true, Tail: "build succeeded"}}
			if feedback, cause := loop.verificationGate(t.Context(), &store.state, r, opts, 1, "done", nil, checks); feedback != "" || cause != nil {
				t.Fatalf("initial proposal: %q %v", feedback, cause)
			}
			fingerprint, r.ts.Brief = tc.current, tc.brief
			checks[0].Tail, checks[0].Reused, checks[0].Result.Seq = "", true, tc.seq
			feedback, cause := loop.verificationGate(t.Context(), &store.state, r, opts, 2, tc.final, nil, checks)
			if cause != nil || (feedback == "") != tc.pass || reviewer.calls != 1 || (r.ts.Verification.Status == "passed") != tc.pass {
				t.Fatalf("second proposal: feedback=%q cause=%v reviews=%d record=%+v", feedback, cause, reviewer.calls, r.ts.Verification)
			}
		})
	}
}

// A changed answer cannot borrow a decisive review. An optional Stop probe
// must not turn that pass into an unverified run, but a host veto still wins.
func TestStopProbePreservesSingleReviewPass(t *testing.T) {
	for _, tc := range []struct {
		name         string
		verification VerificationOptions
		veto         bool
		wantFinal    string
	}{
		{"independent", VerificationOptions{RequireIndependent: true}, false, "checked"},
		{"semantic", VerificationOptions{RequireSemantic: true}, false, "checked"},
		{"advisory", VerificationOptions{}, false, "revised"},
		{"host veto", VerificationOptions{RequireIndependent: true}, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hooks, err := verify.NewRegistry(verify.Version)
			if err != nil {
				t.Fatal(err)
			}
			stops := 0
			if err := hooks.Register(&lifecycleTestHook{id: "audit", version: 1, events: []verify.Event{verify.EventStop},
				run: func(_ context.Context, req verify.Request) (verify.Result, error) {
					stops++
					if stops == 1 && (tc.veto || req.Detail["probeBudgetAvailable"] != false) {
						return verify.Result{Decision: verify.DecisionDeny, Feedback: "check the assumption"}, nil
					}
					return verify.Result{Decision: verify.DecisionContinue}, nil
				}}); err != nil {
				t.Fatal(err)
			}
			store := newRunningStore("probe-review")
			provider := &scriptedProvider{responses: []protocol.ProviderResponse{answer("checked"), answer("revised"), answer("retry")}}
			reviewer := &resultReviewer{result: verify.ReviewResult{Passed: true, Source: verify.SourceIndependent}}
			loop := Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}, Hooks: hooks, Reviewer: reviewer}
			opts := tc.verification
			opts.Review, opts.MaxRepairs = true, 1
			result, err := loop.Run(t.Context(), store.state.ID, Options{Session: testRef, MaxSteps: 6, Verification: opts})
			if reviewer.calls != 1 || stops == 0 {
				t.Fatalf("review calls=%d stop decisions=%d", reviewer.calls, stops)
			}
			if tc.veto {
				if !errors.Is(err, ErrSemanticUnverified) || result.Status != StatusInterrupted {
					t.Fatalf("changed answer bypassed required review: %+v, %v", result, err)
				}
			} else if err != nil || result.Status != StatusCompleted || result.Final != tc.wantFinal {
				t.Fatalf("result=%+v err=%v, want %q", result, err, tc.wantFinal)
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
	feedback, cause := loop.verificationGate(context.Background(), &store.state, r,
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
