package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/edynasty/LumenCortex/internal/evaluator"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

// ErrSemanticUnverified ends a run whose completion gate could not be satisfied within its repair
// budget. The task did not fail; its result is unverified, which is a different outcome.
var ErrSemanticUnverified = errors.New("completion gate did not verify the result within its repair budget")

// KindSemanticUnverified is the exit kind of a run that stopped at an unverified completion gate.
const KindSemanticUnverified = "semantic_unverified"

// VerificationOptions configures the final gate (spec §24-25). Zero values keep the existing gate:
// required checks decide execution, and no semantic level is required. A host that sets any of these
// (or supplies a verifier or a reviewer) opts the run into the verification levels, and only such a
// run is offered claim_write.
type VerificationOptions struct {
	// RequireSemantic makes a semantic-level decision a condition of completion. A required host or
	// user claim in Task State also turns it on; a model's own claim never does.
	RequireSemantic bool
	// RequireIndependent makes at least one independent source a condition of the semantic level. It
	// implies RequireSemantic: only an independent source can satisfy it.
	RequireIndependent bool
	// MaxRepairs bounds the feedback → repair → recheck loop. Zero takes DefaultMaxRepairs.
	MaxRepairs int
	// Review enables the single independent review, when the loop has a Reviewer.
	Review bool
}

// An advisory opinion on a read-only answer does not opt the conversation
// into running project commands. Explicit requirements still apply.
func (r *run) advisoryTurn(opts Options) bool {
	return opts.Interactive && r.wf == nil && !r.mutated &&
		!opts.Verification.RequireSemantic && !opts.Verification.RequireIndependent && len(r.ts.RequiredClaims()) == 0
}

// verificationGate adds semantic verification, claim coverage, the single independent
// review and PostVerify hooks to this proposal's already decided required checks.
func (l *Loop) verificationGate(ctx context.Context, state *SessionState, r *run, opts Options, step int64, final string, usage *protocol.Usage, executionVerdicts []evaluator.Verdict) (string, *ExitCause) {
	sessionID, goal := state.ID, r.ts.Objective(state.Goal)
	// The repair budget is the run's own: a new turn starts with a fresh one, however many attempts
	// the previous turn recorded (the record keeps them as history).
	attempt := len(r.attempts) + 1
	execution, semantic := CheckVerdicts(executionVerdicts)
	requireSemantic := opts.Verification.RequireSemantic || len(r.ts.RequiredClaims()) > 0
	// Pin required evidence before any additional commands. Sample only once
	// when the proposal has just one batch of checks.
	var fingerprint string
	if len(executionVerdicts) > 0 {
		fingerprint = l.currentFingerprint(ctx)
	}
	if l.Verifier != nil && !r.advisoryTurn(opts) {
		verified, verifyErr := l.Verifier.Verify(ctx, verify.VerifyRequest{
			SessionID: sessionID, RunID: opts.RunID, Goal: goal, Final: final,
			Attempt: attempt, Claims: r.ts.Claims, Execution: execution,
		})
		if verifyErr != nil {
			// A failed evaluator is not missing evidence that a reviewer can
			// supply. In particular, a fence or store error ends the run.
			l.emit("verification.verifier_failed", sessionID, map[string]any{"step": step, "error": verifyErr.Error()})
			cause := checkFailureExit(ctx, verifyErr)
			return "", &cause
		}
		for _, v := range verified {
			if v.Level == verify.LevelSemantic && v.Source.Trusted() && v.Status == verify.StatusSpecUnapproved {
				return "", &ExitCause{Status: StatusFailed, Kind: KindSpecUnapproved,
					Err: fmt.Errorf("%w: %s", ErrChecksUnapproved, v.Check)}
			}
		}
		if len(verified) > 0 && len(executionVerdicts) > 0 {
			after := l.currentFingerprint(ctx)
			if after != fingerprint {
				// The commands really passed, but not for this proposal. Keep
				// their history and require a fresh decision on the next attempt.
				invalidatePasses(execution)
				invalidatePasses(semantic)
				fingerprint = after
			}
		}
		semantic = append(semantic, verified...)
	}
	if len(executionVerdicts) == 0 {
		fingerprint = l.currentFingerprint(ctx)
	}
	// A confirmation tied to a workspace state that moved is stale: invalidate it first so the gate
	// sees the real coverage and the model is asked to revalidate.
	if changed := r.ts.InvalidateStaleClaims(fingerprint, time.Now().UTC()); len(changed) > 0 {
		l.emit("verification.claims_invalidated", sessionID, map[string]any{"step": step, "claims": changed})
	}

	var facts verify.RunEvidence
	if l.ReviewEvidence != nil && (opts.Verification.Review || requireSemantic || opts.Verification.RequireIndependent || r.mutated) {
		var err error
		facts, err = l.ReviewEvidence(ctx, opts.RecoveryOwner)
		if err != nil {
			return "", storeExit(err)
		}
	}
	proof := verify.AssessProposal(final, facts, r.ts.Claims, execution, semantic)
	gateIn := verify.GateInput{
		Execution:          execution,
		Proof:              &proof,
		Semantic:           semantic,
		Claims:             r.ts.Claims,
		CurrentFingerprint: fingerprint,
		RequireSemantic:    requireSemantic,
		RequireIndependent: opts.Verification.RequireIndependent,
		MaxRepairs:         opts.Verification.MaxRepairs,
		Attempts:           r.attempts,
	}
	result := verify.Evaluate(gateIn, time.Now().UTC())
	passedWithoutReview := result.Passed
	// An approved check can already satisfy RequireSemantic. In that case a requested
	// opinion is advisory, not evidence for a later proposal.
	reviewRequired := opts.Verification.RequireIndependent || (requireSemantic && !result.Passed)
	reviewRequest := func() verify.ReviewRequest {
		// Match the reviewer's evidence view. Cached checks retain their evidence
		// IDs but not the diagnostic tail; neither it nor the clock is evidence.
		verdicts := slices.Concat(execution, semantic)
		for i := range verdicts {
			verdicts[i].Detail, verdicts[i].At = "", time.Time{}
		}
		return verify.ReviewRequest{
			SessionID: sessionID, RunID: opts.RunID, Goal: goal, Final: final,
			Claims: r.ts.Claims, Verdicts: verdicts, Evidence: proof.EvidenceIDs,
			Facts: facts, Links: proof.Links,
		}
	}
	if r.review != nil && reviewRequired {
		// An unknown fingerprint never clears a refusal or reuses a pass. A changed
		// proposal needs fresh evidence, not a second reviewer call.
		known := fingerprint != "" && r.reviewFingerprint != ""
		same := fingerprint == r.reviewFingerprint
		if (!r.review.Passed && (!known || same)) || (r.review.Passed && known && same &&
			r.reviewInputDigest != "" && r.reviewInputDigest == reviewDigest(reviewRequest())) {
			proof.RecordReview(*r.review, facts.Constraints)
			gateIn.Semantic = append(gateIn.Semantic, r.review.Verdict())
			result = verify.Evaluate(gateIn, time.Now().UTC())
		}
	}

	// The single independent review runs at most once per run: when the rest of the gate passed, and
	// when an independent semantic pass is the only thing between the gate and completion (the case
	// RequireIndependent creates, since only an independent source can satisfy it). A review that
	// found a blocking issue fails the semantic level; the repair is verified by the host checks,
	// never by a second review.
	if opts.Verification.Review && l.Reviewer != nil && !r.reviewed && (result.Passed || reviewCanDecide(gateIn, time.Now().UTC())) {
		r.reviewed = true
		request := reviewRequest()
		// The review is a model request like any other: it is admitted against the run's budget
		// before it is sent, so a request limit or token budget cannot be overrun by it.
		admission := l.reviewAdmission(ctx, opts, request)
		reviewModel, reviewInput := admission.Model, admission.InputTokens
		if cause := r.spend.admitRequest(opts.Budget, reviewModel, reviewInput); cause != nil {
			if reviewRequired {
				return "", cause
			}
			l.emit("verification.review_skipped", sessionID, map[string]any{"step": step, "reason": "budget"})
		} else {
			var reviewed verify.ReviewResult
			var err error
			if admission.Send != nil {
				reviewed, err = admission.Send(ctx)
			} else {
				reviewed, err = l.Reviewer.Review(ctx, request)
			}
			reviewed = reviewed.WithRequestScope(request)
			if err != nil {
				// A review that could not run is UNKNOWN, never a pass: the gate keeps the semantic level
				// undecided and says so.
				l.emit("verification.review_failed", sessionID, map[string]any{"step": step, "error": err.Error()})
				reviewed.Scope = verify.UnreviewedScope(final)
				reviewed.Passed = false
				reviewed.Source = verify.SourceIndependent
				reviewed.Findings = []verify.ReviewFinding{{Severity: verify.SeverityMajor, Issue: "the independent review could not complete: " + err.Error()}}
			}
			normalized, normErr := verify.NormalizeReview(reviewed, time.Now().UTC())
			if normErr != nil {
				l.emit("verification.review_invalid", sessionID, map[string]any{"step": step, "error": normErr.Error()})
				reviewed.Passed = false
				reviewed.Source = verify.SourceIndependent
				reviewed.Findings = []verify.ReviewFinding{{Severity: verify.SeverityMajor, Issue: "the independent review was invalid: " + normErr.Error()}}
				normalized, _ = verify.NormalizeReview(reviewed, time.Now().UTC())
			}
			r.review = &normalized
			r.reviewFingerprint = fingerprint
			if normalized.Passed && reviewRequired && fingerprint != "" {
				r.reviewInputDigest = reviewDigest(request)
			}
			r.ts.SetReview(normalized, time.Now().UTC())
			// Settle the reviewer attempt through the common Spend policy. Only a proven local
			// pre-send refusal skips request accounting; an empty RequestID alone never proves
			// non-transmission.
			recorded, total := r.spend.recordReview(reviewModel, normalized, err, reviewInput)
			if recorded {
				if usage != nil {
					usage.Requests++
					addUsage(usage, normalized.Usage)
				}
				// The review is settled here; a cost warning it makes due is reported now, because the run
				// may end without settling another request.
				l.budgetWarning(sessionID, step, opts.Budget, r.spend)
			}
			proof.RecordReview(normalized, facts.Constraints)
			if reviewRequired {
				gateIn.Semantic = append(gateIn.Semantic, normalized.Verdict())
			}
			result = verify.Evaluate(gateIn, time.Now().UTC())
			l.emit("verification.review", sessionID, map[string]any{"step": step, "passed": normalized.Passed, "advisory": !reviewRequired,
				"findings": len(normalized.Findings), "model": normalized.Model,
				"tokens": total, "costUsd": normalized.CostUSD, "costKnown": normalized.CostKnown})
		}
	}

	// Recompute even on a cached review: a host denial can change the evidence.
	r.reviewDecisive = result.Passed && !passedWithoutReview
	r.report = result.Report
	r.attempts = result.Attempts
	r.ts.SetVerification(result, fingerprint, time.Now().UTC())
	// The correction carries this verdict itself. Only refresh a conflicting older view;
	// a future window cut will recover the verdict independently.
	if r.view.validityTokens() != 0 {
		r.view.changed = true
	}
	if err := l.flush(ctx, sessionID, r, taskstate.ReasonStep); err != nil {
		return "", &ExitCause{Status: StatusFailed, Kind: KindStorage, Err: err}
	}
	l.emit("verification.gate", sessionID, map[string]any{"step": step, "status": string(result.Status),
		"passed": result.Passed, "attempt": attempt, "exhausted": result.Exhausted,
		"claimsRequired": result.Claims.Required, "claimsConfirmed": result.Claims.Confirmed})

	post := l.runHook(ctx, sessionID, opts.RunID, verifyEventAfterVerification, HookRequest{
		Step: step, Detail: map[string]any{"status": string(result.Status), "passed": result.Passed, "attempt": attempt},
	})
	// An exhausted repair budget ends the run whatever a hook says: a PostVerify denial can correct a
	// completion, not extend the budget the host set.
	if ctx.Err() != nil || (post.Denied() && !result.Exhausted) {
		return completionDenial(ctx, verifyEventAfterVerification, post)
	}
	if post.Denied() {
		l.emit("verification.post_verify_overridden", sessionID, map[string]any{"step": step, "reason": "repair_exhausted"})
	}

	if !result.Passed {
		if result.Exhausted {
			return "", &ExitCause{Status: StatusInterrupted, Kind: KindSemanticUnverified,
				Err: fmt.Errorf("%w: %s", ErrSemanticUnverified, result.Feedback)}
		}
		return result.Feedback, nil
	}

	return "", nil
}

func invalidatePasses(verdicts []verify.Verdict) {
	for i := range verdicts {
		if verdicts[i].Status == verify.StatusPassed {
			verdicts[i].Status = verify.StatusError
			verdicts[i].Detail = "workspace changed during semantic verification; recheck the current deliverable"
		}
	}
}

// Keep a run-local comparison key, never another copy of the answer or claims.
func reviewDigest(req verify.ReviewRequest) string {
	raw, err := json.Marshal(req)
	if err != nil {
		return ""
	}
	return digestOf(raw)
}

// requiredCheckRepair records a failing required check as a verification attempt against the run's repair
// budget. A stable failure ends as unverified at the host's limit rather than at the step budget.
func (l *Loop) requiredCheckRepair(ctx context.Context, sessionID string, r *run, opts Options, failed []evaluator.Verdict) (string, *ExitCause) {
	execution, semantic := CheckVerdicts(failed)
	res := verify.Evaluate(verify.GateInput{
		Execution: execution, Semantic: semantic, RequireSemantic: len(semantic) > 0,
		MaxRepairs: opts.Verification.MaxRepairs, Attempts: r.attempts,
	}, time.Now().UTC())
	r.attempts = res.Attempts
	r.report = res.Report
	r.ts.SetVerification(res, l.currentFingerprint(ctx), time.Now().UTC())
	if err := l.flush(ctx, sessionID, r, taskstate.ReasonStep); err != nil {
		return "", storeExit(err)
	}
	if res.Exhausted {
		return "", &ExitCause{Status: StatusInterrupted, Kind: KindSemanticUnverified,
			Err: fmt.Errorf("%w: %s", ErrSemanticUnverified, res.Feedback)}
	}
	return res.Report.RepairFeedback() + checksCorrection(failed), nil
}

// verificationOffered reports that the host opted this run into the verification levels: it asked
// for one of them, or it supplied a verifier or a reviewer. Only such a run is offered claim_write:
// a model's own claim cannot decide or block a gate the host did not ask for.
func (l *Loop) verificationOffered(opts Options) bool {
	v := opts.Verification
	return v.RequireSemantic || v.RequireIndependent || v.Review || l.Verifier != nil || l.Reviewer != nil
}

// verificationRequested reports whether this completion uses the verification levels. A run with no
// host request and no required host claim keeps the pre-existing gate: no check is decided here, no
// verifier runs, and no verification record is written. A model's own claim never turns it on: only
// a host or user claim can be required (verify.Claim.CountsAsRequired).
func (l *Loop) verificationRequested(opts Options, r *run) bool {
	return l.verificationOffered(opts) || len(r.ts.RequiredClaims()) > 0
}

// A discretionary probe needs a tool turn and a reply. Admission checks tool room
// even before a text-only reply. The last input is a preflight, not a reservation:
// every actual request still goes through normal admission.
func (s *Spend) probeBudget(opts *Options, steps int, last *attempt, clock *runClock) bool {
	if clock.set() {
		left := clock.remaining(time.Now())
		if left <= clock.reserve || clock.longStepRisk(left) {
			return false
		}
	}
	b := opts.Budget
	if (opts.MaxSteps > 0 && opts.MaxSteps-steps < 2) ||
		(b.MaxModelRequests > 0 && b.MaxModelRequests-s.ModelRequests < 2) ||
		(b.MaxToolCalls > 0 && s.toolRoom(b) < 2) {
		return false
	}
	if b.TokenBudget <= 0 && b.CostLimitUSD <= 0 {
		return true
	}
	m, input := &last.Model, last.Window.Tokens
	if s.admitRequest(b, *m, input) != nil {
		return false
	}
	// The last route already fit the static limits. A smaller run budget can
	// now rule out its mandatory output, or still fit a lower auto effort.
	if _, ok := m.Client.(protocol.EffortOutputPlanner); !ok {
		return true
	}
	cand := Candidate{Ref: m.Ref, Output: m.Output}
	_, _, _, cause := planEffortOutput(s.effortInput(opts, cand, m, input, 0))
	return cause == nil
}

// Stop and Completion see only proposals accepted by every required gate. A budget
// hint is for discretionary work; it cannot override a denial.
func (l *Loop) completionHooks(ctx context.Context, sessionID, runID string, step int64, canProbe bool) (string, *ExitCause) {
	stop := l.runHook(ctx, sessionID, runID, verifyEventStop, HookRequest{Step: step,
		Detail: map[string]any{"status": string(verify.StatusPassed), "probeBudgetAvailable": canProbe}})
	if stop.Denied() || ctx.Err() != nil {
		return completionDenial(ctx, verifyEventStop, stop)
	}
	completion := l.runHook(ctx, sessionID, runID, verifyEventCompletion, HookRequest{Step: step,
		Detail: map[string]any{"status": string(verify.StatusPassed)}})
	if completion.Denied() || ctx.Err() != nil {
		return completionDenial(ctx, verifyEventCompletion, completion)
	}
	return "", nil
}

func completionDenial(ctx context.Context, event verify.Event, out HookOutcome) (string, *ExitCause) {
	if err := ctx.Err(); err != nil {
		return "", &ExitCause{Status: StatusInterrupted, Kind: KindCancelled, Err: err}
	}
	if out.CorrectionAllowed {
		return hookFeedback(out), nil
	}
	return "", &ExitCause{Status: StatusInterrupted, Kind: "hook_denied",
		Err: fmt.Errorf("%s hook blocked completion: guard failed or correction limit reached", event)}
}

// decideRequired returns this proposal's required checks. A changed or revoked
// approval fails the set as a whole, even if the new list is empty (ADR-0017).
func (l *Loop) decideRequired(ctx context.Context) ([]evaluator.Verdict, *ExitCause) {
	if l.Checks == nil {
		return nil, nil
	}
	approved, err := l.Checks.SetApproved(ctx)
	if err != nil {
		cause := checkFailureExit(ctx, err)
		return nil, &cause
	}
	if !approved {
		return []evaluator.Verdict{{
			Result: evaluator.Result{Check: checkSetID, Status: evaluator.StatusSpecUnapproved, Provenance: evaluator.ProvenanceRuntime, Artifacts: []string{}},
			Tail:   "the check set changed since the host approved it (a check removed, made optional, or the set emptied)",
		}}, nil
	}
	_, required := l.Checks.Configured()
	if len(required) == 0 {
		return nil, nil
	}
	verdicts, err := l.Checks.Decide(ctx, required, "")
	if err != nil {
		cause := checkFailureExit(ctx, err)
		return nil, &cause
	}
	return verdicts, nil
}

// checkVerdicts maps evaluator verdicts to verification levels. A check of kind semantic decides the
// semantic level; every other kind decides execution. Both are host-approved definitions, never the
// model's own claim.
func CheckVerdicts(verdicts []evaluator.Verdict) (execution, semantic []verify.Verdict) {
	for _, v := range verdicts {
		level := verify.LevelExecution
		if v.Result.Kind == evaluator.KindSemantic {
			level = verify.LevelSemantic
		}
		mapped := verify.Verdict{
			Level: level, Source: verify.SourceApprovedSpec, Check: v.Result.Check, CheckKind: v.Result.Kind,
			Status: verifyStatus(v), Detail: v.Tail, At: v.Result.At, ExitCode: v.Result.ExitCode,
		}
		if v.Result.Seq > 0 {
			mapped.Evidence = []string{fmt.Sprintf("check:%s@eval:%d", v.Result.Check, v.Result.Seq)}
		}
		if level == verify.LevelSemantic {
			semantic = append(semantic, mapped)
		} else {
			execution = append(execution, mapped)
		}
	}
	return execution, semantic
}

// verifyStatus maps an evaluator verdict to the verification status, keeping an episode that did
// not close from reporting a pass.
func verifyStatus(v evaluator.Verdict) verify.Status {
	switch verdictStatus(v) {
	case evaluator.StatusPassed:
		return verify.StatusPassed
	case evaluator.StatusFailed:
		return verify.StatusFailed
	case evaluator.StatusSpecUnapproved:
		return verify.StatusSpecUnapproved
	default:
		return verify.StatusError
	}
}

// reviewCanDecide reports whether an independent semantic pass is the only thing between the gate
// and completion. The review then runs even though the gate has not passed: with RequireIndependent
// the review is the only source that can satisfy independence, so waiting for a pass it alone can
// produce would deadlock the run.
func reviewCanDecide(in verify.GateInput, now time.Time) bool {
	probe := in
	probe.Semantic = append(append([]verify.Verdict(nil), in.Semantic...), verify.Verdict{
		Level: verify.LevelSemantic, Source: verify.SourceIndependent, Check: "independent_review",
		Status: verify.StatusPassed, At: now,
	})
	return verify.Evaluate(probe, now).Passed
}

// ReviewAdmission is what a reviewer reports about the request it is about to send: the catalog
// model that will answer it and the input tokens it costs. The loop admits the review against the
// run's budget with it, so a review cannot overrun a limit the host set.
type ReviewAdmission struct {
	Model       Model
	InputTokens int
	// Send pins the prepared model, payload and price across admission.
	Send func(context.Context) (verify.ReviewResult, error)
}

// ReviewBudgeter is a Reviewer that can price its own request. A reviewer that does not implement it
// is admitted against the run's session model and an estimate of the request it was handed.
type ReviewBudgeter interface {
	ReviewBudget(ctx context.Context, req verify.ReviewRequest) ReviewAdmission
}

// reviewAdmission is the model and input estimate a review is admitted with.
func (l *Loop) reviewAdmission(ctx context.Context, opts Options, req verify.ReviewRequest) ReviewAdmission {
	if budgeted, ok := l.Reviewer.(ReviewBudgeter); ok {
		adm := budgeted.ReviewBudget(ctx, req)
		if adm.Send != nil || adm.InputTokens > 0 || adm.Model.Ref != "" {
			return adm
		}
	}
	model, ok := l.Models[opts.Session]
	if !ok {
		model = Model{Ref: opts.Session}
	}
	return ReviewAdmission{Model: model, InputTokens: max(1, window.Estimate(req))}
}

// currentFingerprint is the workspace state the gate decides at, from the run's evidence callback.
// Without one there is no fingerprint and no confirmation can be reused.
func (l *Loop) currentFingerprint(ctx context.Context) string {
	if l.Evidence == nil {
		return ""
	}
	ev, err := l.Evidence(ctx)
	if err != nil {
		return ""
	}
	return ev.Fingerprint
}
