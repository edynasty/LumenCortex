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
	oid, err := repository.DispatchGit(ctx, e.workspace, "rev-parse", "--verify", c.TargetBranch+"^{commit}").Output()
	if err != nil || strings.TrimSpace(string(oid)) != c.BaseOID {
		return p, dispatch.ErrContract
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
func (e *Engine) verifyGroup(ctx context.Context, t dispatch.Ticket, base, subject string, pins []dispatch.PinnedCheck) (*dispatch.VerificationCertificate, error) {
	all, before, _, err := e.approvedChecks(ctx)
	if err != nil {
		return nil, err
	}
	checks := make([]evaluator.Spec, len(pins))
	for i, p := range pins {
		s, ok := findSpec(all, p.ID)
		if !ok || !matchesPin(p, s) {
			return nil, evaluator.ErrSpecUnapproved
		}
		checks[i] = s
	}
	verify := evaluator.CandidateVerification{Root: e.workspace, SessionID: t.Target.SessionID, SubjectOID: subject, BaseOID: base, Store: e.store,
		Unchanged: func(ctx context.Context) (bool, error) {
			_, after, _, err := e.approvedChecks(ctx)
			return err == nil && after.epoch == before.epoch && after.setDigest == before.setDigest, err
		}}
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
	_, remaining, _, err := e.store.VerificationClock(ctx, t)
	if err != nil {
		return "verification_fenced"
	}
	ms := min(remaining, t.DeadlineMS-time.Now().UnixMilli()-1)
	if ms <= 0 {
		return "verify_timeout"
	}
	if err = e.store.ReserveVerification(ctx, t, step, ms); err != nil {
		return "verification_fenced"
	}
	begin := time.Now()
	verify, cancel := context.WithTimeout(ctx, time.Duration(ms)*time.Millisecond)
	defer cancel()
	guard, err := e.verifyGroup(verify, t, c.BaseOID, subject, c.GuardChecks)
	var acceptance *dispatch.VerificationCertificate
	if err == nil && guard.AllPassed(len(c.GuardChecks)) {
		acceptance, err = e.verifyGroup(verify, t, c.BaseOID, subject, c.AcceptanceChecks)
	}
	elapsed := time.Since(begin).Milliseconds()
	if errors.Is(verify.Err(), context.DeadlineExceeded) || elapsed >= ms {
		ev.VerifyMSUsed = o.Limits.VerifyMS - remaining + ms
		return "verify_timeout"
	}
	if errClose := e.store.CloseVerification(ctx, t, step, elapsed); errClose != nil {
		return "verification_fenced"
	}
	ev.VerifyMSUsed = o.Limits.VerifyMS - remaining + elapsed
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
		if acceptance.AllPassed(len(c.AcceptanceChecks)) && !c.AllowPrePassingAcceptance {
			return "acceptance_prepassed"
		}
		return ""
	}
	ev.Certificate, ev.AcceptanceCertificate, ev.Verified = guard, acceptance, true
	return ""
}
func (e *Engine) sealDispatch(ctx context.Context, t dispatch.Ticket, o dispatch.Order, w repository.DispatchWitness, ev *dispatch.Evidence) string {
	created, _, _, err := e.store.VerificationClock(ctx, t)
	if err != nil {
		return "verification_fenced"
	}
	sealed, err := repository.SealCandidateTree(ctx, w, t.ID, created)
	if err != nil {
		return "candidate_rejected"
	}
	if err = e.store.PrepareCandidate(ctx, t, w.BaseOID, sealed.TreeOID, sealed.CommitOID); err != nil {
		return "verification_fenced"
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
func (e *Engine) recoverCandidate(ctx context.Context, t dispatch.Ticket, o dispatch.Order) (dispatch.Evidence, error) {
	ev, err := e.store.PendingCandidate(ctx, t)
	if err != nil || o.Digest != dispatch.OrderDigest(o) || !o.Accepts(ev) {
		return dispatch.Evidence{}, errDispatchUnconfirmed
	}
	ok, err := repository.CandidatePinned(ctx, e.workspace, t.ID, ev.Certificate.SubjectOID)
	if err != nil || !ok {
		return dispatch.Evidence{}, errDispatchUnconfirmed
	}
	if err = e.store.RecordDispatchResult(ctx, t, ev); err != nil {
		return dispatch.Evidence{}, err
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
