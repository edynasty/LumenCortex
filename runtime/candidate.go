package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/dispatch"
	"github.com/edynasty/LumenCortex/internal/evaluator"
	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/session"
)

// ResolveCandidate binds a branch and every approved definition to the exact
// workspace. Never consult a potentially modified worker config for authority.
func (e *Engine) ResolveCandidate(ctx context.Context, p dispatch.Spec) (dispatch.Spec, error) {
	p = dispatch.CanonicalSpec(p)
	c := p.Candidate
	if p.SpecVersion != 2 || !c.Valid(p.FinalSHA256) || repository.CheckDispatchGit(ctx, e.workspace) != nil {
		return p, dispatch.ErrContract
	}
	if err := repository.DispatchGit(ctx, e.workspace, "check-ref-format", c.TargetBranch).Run(); err != nil {
		return p, dispatch.ErrContract
	}
	var err error
	if p.Delivery {
		if head, err := e.DeliveryHead(ctx, p.GoalID, nil); err != nil || head != c.BaseOID {
			return p, dispatch.ErrContract
		}
		policy, err := evaluator.DeliveryPolicy(ctx, e.workspace, c.AllowedChecks)
		if err != nil || p.DeliveryPolicy != "" && p.DeliveryPolicy != policy {
			return p, dispatch.ErrContract
		}
		p.DeliveryPolicy = policy
	} else {
		oid, err := repository.DispatchGit(ctx, e.workspace, "rev-parse", "--verify", c.TargetBranch+"^{commit}").Output()
		if err != nil || strings.TrimSpace(string(oid)) != c.BaseOID {
			return p, dispatch.ErrContract
		}
	}
	if err = repository.CheckPins(ctx, e.workspace, c.BaseOID, c.PinnedContracts); err != nil {
		return p, err
	}
	if c.Mode != "checks" {
		return p, nil
	}
	specs, _, _, err := e.approvedChecks(ctx)
	if err != nil {
		return p, err
	}
	for _, pin := range c.AllowedChecks {
		s, ok := findSpec(specs, pin.ID)
		if !ok || !matchesPin(pin, s) {
			return p, evaluator.ErrSpecUnapproved
		}
		for _, in := range s.Inputs {
			c.ProtectedPaths = append(c.ProtectedPaths, in.Path)
		}
		c.ProtectedPaths = append(c.ProtectedPaths, s.Files...)
		for _, d := range s.ReadOnlyDeps {
			c.ProtectedPaths = append(c.ProtectedPaths, d.Mount)
		}
	}
	p = dispatch.CanonicalSpec(p)
	if !p.Candidate.Valid(p.FinalSHA256) {
		return p, dispatch.ErrContract
	}
	return p, nil
}
func matchesPin(pin dispatch.PinnedCheck, s evaluator.Spec) bool {
	return evaluator.Approved(s) && pin.SpecDigest == evaluator.SpecDigest(s) && pin.ApprovalEpoch == s.ApprovalEpoch && slices.Equal(pin.ReadOnlyDeps, s.ReadOnlyDeps)
}
func (e *Engine) checkGroup(ctx context.Context, sessionID, base, subject string, pins []dispatch.PinnedCheck) (evaluator.CandidateVerification, []evaluator.Spec, error) {
	all, before, _, err := e.approvedChecks(ctx)
	if err != nil {
		return evaluator.CandidateVerification{}, nil, err
	}
	checks := make([]evaluator.Spec, len(pins))
	for i, p := range pins {
		s, ok := findSpec(all, p.ID)
		if !ok || !matchesPin(p, s) {
			return evaluator.CandidateVerification{}, nil, evaluator.ErrSpecUnapproved
		}
		checks[i] = s
	}
	verify := evaluator.CandidateVerification{Root: e.workspace, SessionID: sessionID, SubjectOID: subject, BaseOID: base, Store: e.store,
		Unchanged: func(ctx context.Context) (bool, error) {
			_, after, _, err := e.approvedChecks(ctx)
			return err == nil && after.epoch == before.epoch && after.setDigest == before.setDigest, err
		}}
	return verify, checks, nil
}

// DetermineBaselineAcceptance is Prepare-only. It has no Target ticket, no
// Worker session and no access to the dispatch verification clock.
func (e *Engine) DetermineBaselineAcceptance(ctx context.Context, c *dispatch.Candidate) *dispatch.BaselineAcceptance {
	b := c.BaselineKey()
	if b == nil {
		return nil
	}
	verify, checks, err := e.checkGroup(ctx, "", c.BaseOID, c.BaseOID, c.AcceptanceChecks)
	if err == nil {
		b.Status = verify.DetermineBaseline(ctx, checks)
	}
	return b
}

func (e *Engine) verifyGroup(ctx context.Context, t dispatch.Ticket, base, subject string, pins []dispatch.PinnedCheck) (*dispatch.VerificationCertificate, error) {
	verify, checks, err := e.checkGroup(ctx, t.Target.SessionID, base, subject, pins)
	if err != nil {
		return nil, err
	}
	return verify.VerifyCandidate(ctx, checks)
}

// Guard and acceptance are separate proofs even when they name the same
// definitions. Only the former must be green to retain a candidate.
func (e *Engine) verifyDispatch(ctx context.Context, t dispatch.Ticket, o dispatch.Order, subject string, ev *dispatch.Evidence) string {
	c := o.Candidate
	pre := t.State == "preparing"
	step := "terminal"
	if pre {
		step = "baseline"
	}
	reservation, err := e.store.ReserveVerification(ctx, t, step)
	if err != nil {
		return verificationStop(ctx, t, err, "verification_fenced")
	}
	verify, cancel := context.WithDeadline(ctx, reservation.Deadline())
	defer cancel()
	guard, err := e.verifyGroup(verify, t, c.BaseOID, subject, c.GuardChecks)
	var acceptance *dispatch.VerificationCertificate
	if !pre && len(c.AcceptanceChecks) > 0 && err == nil && guard.AllPassed(len(c.GuardChecks)) {
		acceptance, err = e.verifyGroup(verify, t, c.BaseOID, subject, c.AcceptanceChecks)
	}
	if stop := verificationStop(verify, t, err, ""); stop != "" {
		return stop
	}
	if closeErr := e.store.CloseVerification(ctx, reservation); closeErr != nil {
		return verificationStop(verify, t, closeErr, "verification_fenced")
	}
	if err != nil {
		if errors.Is(err, evaluator.ErrSandboxUnavailable) {
			return "sandbox_unavailable"
		}
		if pre {
			return "guard_preflight_failed"
		}
		return "verification_failed"
	}
	if !guard.AllPassed(len(c.GuardChecks)) {
		if pre {
			return "baseline_guard_failed"
		}
		return "guard_failed"
	}
	if pre {
		return ""
	}
	ev.Certificate, ev.AcceptanceCertificate, ev.Verified = guard, acceptance, true
	return ""
}

// Preserve the phase that actually hit its limit even if the surrounding
// dispatch deadline fires while the process tree is being joined.
func verificationStop(ctx context.Context, t dispatch.Ticket, err error, otherwise string) string {
	if errors.Is(err, session.ErrVerificationTimeout) || errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) || time.Now().UnixMilli() >= t.DeadlineMS {
		return "verify_timeout"
	}
	return otherwise
}

func (e *Engine) sealDispatch(ctx context.Context, t dispatch.Ticket, o dispatch.Order, w repository.DispatchWitness, ev *dispatch.Evidence) string {
	created, _, _, err := e.store.VerificationClock(ctx, t)
	if err != nil {
		return verificationStop(ctx, t, err, "verification_fenced")
	}
	sealed, err := repository.SealCandidateTree(ctx, w, t.ID, created)
	if err != nil {
		return verificationStop(ctx, t, err, "candidate_rejected")
	}
	if err = e.store.PrepareCandidate(ctx, t, w.BaseOID, sealed.TreeOID, sealed.CommitOID); err != nil {
		return verificationStop(ctx, t, err, "verification_fenced")
	}
	return e.verifyDispatch(ctx, t, o, sealed.CommitOID, ev)
}
func (e *Engine) recordCandidate(ctx context.Context, t dispatch.Ticket, o dispatch.Order, ev dispatch.Evidence) error {
	if err := e.store.IssueCandidate(ctx, t, o, ev); err != nil {
		return err
	}
	if err := repository.PinCandidate(ctx, e.workspace, t.ID, ev.Certificate.SubjectOID); err != nil {
		return errors.Join(repository.ErrCandidateRef, err)
	}
	return e.store.RecordDispatchResult(ctx, t, ev)
}

// ErrCandidateSettlementPending means issuance is already durable but a
// Target write failed. Leave the Home claim retryable rather than manufacture
// an effect_unknown receipt for an operation whose spend is known.
var ErrCandidateSettlementPending = errors.New("candidate settlement pending")

func (e *Engine) recoverCandidate(ctx context.Context, t dispatch.Ticket, j dispatch.Job, guard dispatchGuard) (dispatch.Evidence, error) {
	ev, err := e.store.PendingCandidate(ctx, t)
	if errors.Is(err, session.ErrNotFound) {
		// A concurrent delivery may already have consumed the pending row.
		if result, readErr := e.store.DispatchResult(ctx, j); readErr == nil {
			return result, nil
		}
		return dispatch.Evidence{}, errDispatchUnconfirmed
	}
	if err != nil && !errors.Is(err, session.ErrRunAdmission) {
		return dispatch.Evidence{}, errors.Join(ErrCandidateSettlementPending, err)
	}
	failed := func(reason string) (dispatch.Evidence, error) {
		if ev.ResultID == "" {
			ev = dispatch.Evidence{ResultID: "result_" + t.Target.RunID, DispatchID: t.ID, Harness: t.Harness, OrderDigest: t.Digest, Target: t.Target}
		}
		ev.State, ev.Reason, ev.Verified = "blocked", reason, false
		ev.Certificate, ev.AcceptanceCertificate = nil, nil
		ev.Requests, ev.Tools, ev.UsageKnown, err = e.store.DispatchUsage(ctx, t)
		if err == nil {
			ev.Digest = dispatch.EvidenceDigest(ev)
			err = e.store.RecordDispatchResult(ctx, t, ev)
		}
		if err == nil {
			return ev, nil
		}
		if stored, readErr := e.store.DispatchResult(ctx, j); readErr == nil {
			return stored, nil
		}
		return dispatch.Evidence{}, errors.Join(ErrCandidateSettlementPending, err)
	}
	if err != nil || j.Order.Digest != dispatch.OrderDigest(j.Order) || !j.Order.Accepts(ev) {
		return failed("candidate_proof_invalid")
	}
	oid := ev.Certificate.SubjectOID
	pinned, err := repository.CandidatePinned(ctx, e.workspace, t.ID, oid)
	if err != nil {
		return failed("outcome_unknown")
	}
	if !pinned {
		if guard == nil || t.State != "running" || j.State == "cancelling" || time.Now().UnixMilli() >= min(t.DeadlineMS, j.DeadlineMS) || verifyTargetContract(ctx, e, j.Order) != nil {
			return failed("settlement_fenced")
		}
		err = guard(ctx, func() error {
			return e.store.ResumeCandidatePin(ctx, j, t, ev, func(bounded context.Context) error {
				return repository.PinCandidate(bounded, e.workspace, t.ID, oid)
			})
		})
		// The CAS may have crossed the process or transaction boundary before
		// returning an error. Only the observed direct ref can prove publication.
		pinned, probe := repository.CandidatePinned(ctx, e.workspace, t.ID, oid)
		if probe != nil {
			return failed("outcome_unknown")
		}
		if !pinned {
			if errors.Is(err, session.ErrRunAdmission) {
				return failed("candidate_proof_invalid")
			}
			return failed("settlement_fenced")
		}
	}
	if err = e.store.RecordDispatchResult(ctx, t, ev); err != nil {
		if errors.Is(err, session.ErrRunAdmission) || errors.Is(err, session.ErrFenced) || errors.Is(err, session.ErrRunSuperseded) || errors.Is(err, session.ErrBotConflict) {
			return failed("candidate_proof_invalid")
		}
		return dispatch.Evidence{}, errors.Join(ErrCandidateSettlementPending, err)
	}
	return ev, nil
}

func compactCandidateReceipt(ev *dispatch.Evidence) {
	raw, err := json.Marshal(ev)
	if err != nil || len(raw) >= 4096 {
		ev.State, ev.Reason, ev.Verified = "blocked", "evidence_too_large", false
		ev.Certificate, ev.AcceptanceCertificate = nil, nil
		ev.Digest = dispatch.EvidenceDigest(*ev)
	}
}
func verifyTargetContract(ctx context.Context, e *Engine, o dispatch.Order) error {
	resolved, err := e.ResolveCandidate(ctx, o.Spec)
	if err != nil {
		return err
	}
	o.Spec = resolved
	if dispatch.OrderDigest(o) != o.Digest {
		return session.ErrRunAdmission
	}
	return nil
}
