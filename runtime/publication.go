package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/dispatch"
	"github.com/edynasty/LumenCortex/internal/evaluator"
	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/runlock"
	"github.com/edynasty/LumenCortex/internal/session"
)

// The digest names the exact unresolved operation, not a client-supplied
// conclusion. Resolution also requires a fresh, fenced observation of the ref.
func observationDigest(m dispatch.Merge, state string) string {
	b, _ := json.Marshal([]string{m.OperationID, m.ID, m.TargetRef, m.SourceCommit, m.ExpectedOldOID, m.CandidateOID, m.CandidateTree, m.VerificationPolicy, state})
	return config.Digest(b)
}

// WithDeliveryApproval binds the physical head and the still-live Target
// receipt to a new manual decision. No SQLite transaction spans Git I/O.
func (e *Engine) WithDeliveryApproval(ctx context.Context, j dispatch.Job, cmd dispatch.MergeCommand, approve func() error) error {
	if !e.dispatchIdentity(j) || !j.Order.Delivery || j.Order.Digest != dispatch.OrderDigest(j.Order) || j.Order.GoalID != cmd.GoalID || j.ID != cmd.DispatchID || j.Evidence == nil || j.Evidence.Certificate == nil || cmd.SourceCommit != j.Evidence.Certificate.SubjectOID || cmd.TargetRef != "refs/lcx/delivery/"+cmd.GoalID {
		return session.ErrBotConflict
	}
	l, err := repository.AcquireDelivery(ctx, e.workspace, cmd.GoalID, j.Order.Incarnation)
	if err != nil {
		return err
	}
	defer l.Close()
	head, err := l.Current(ctx)
	if err != nil || head != cmd.ExpectedOldOID {
		return session.ErrBotConflict
	}
	if pinned, err := repository.CandidatePinned(ctx, e.workspace, j.ID, cmd.SourceCommit); err != nil || !pinned {
		return session.ErrBotConflict
	}
	if _, err := e.deliveryDefinition(ctx, j.Order); err != nil {
		return session.ErrBotConflict
	}
	if err := e.store.CheckDeliverySource(ctx, j); err != nil {
		return err
	}
	return approve()
}

type publication struct {
	target *Engine
	home   *session.Store
	claim  dispatch.Merge
	guard  func(context.Context, func() error) error
	ref    *repository.DeliveryLease
}

// Loss of a workspace is not proof that a previously issued CAS failed.
func SettleUnavailableMerge(ctx context.Context, home *session.Store, m dispatch.Merge) error {
	if m.State == "issuing" {
		m.EvidenceDigest = observationDigest(m, "outcome_unknown")
		return home.FinishMerge(ctx, m, "outcome_unknown", "target_unavailable")
	}
	return home.FinishMerge(ctx, m, "blocked", "target_unavailable")
}

// VerifyAndPublishDeliveryRef never takes a main-checkout writer. The Home
// fence protects business decisions; the Target lock fences even a surviving
// update-ref child. Neither is sufficient on its own.
func (e *Engine) VerifyAndPublishDeliveryRef(ctx context.Context, home *session.Store, m dispatch.Merge, guard func(context.Context, func() error) error) error {
	p := publication{target: e, home: home, claim: m, guard: guard}
	if !e.dispatchIdentity(m.Job) || m.Job.Home != home.DBIncarnation() || m.TargetRef != "refs/lcx/delivery/"+m.GoalID {
		return SettleUnavailableMerge(ctx, home, m)
	}
	l, err := repository.AcquireDelivery(ctx, e.workspace, m.GoalID, m.Job.Order.Incarnation)
	if errors.Is(err, repository.ErrDeliveryBusy) || err != nil && ctx.Err() != nil {
		return err
	} // durable lease expiry retries without a busy loop
	if err != nil {
		return SettleUnavailableMerge(ctx, home, m)
	}
	defer l.Close()
	p.ref = l
	if err := ctx.Err(); err != nil {
		return err
	}
	if m.State == "issuing" {
		return p.observe(ctx, true)
	}
	if err := p.permission(ctx); err != nil {
		if !errors.Is(err, session.ErrBotAuthority) {
			return err
		}
		return p.finish(ctx, "cancelled", "publication_revoked")
	}
	head, err := l.Current(ctx)
	if err != nil {
		return p.finish(ctx, "blocked", "delivery_unavailable")
	}
	if head != m.ExpectedOldOID {
		p.claim.ObservedOID = head
		return p.finish(ctx, "superseded_base", "base_changed")
	}
	if err = e.store.CheckDeliverySource(ctx, m.Job); err != nil {
		if !errors.Is(err, session.ErrFenced) && !errors.Is(err, session.ErrNotFound) {
			return err
		}
		return p.finish(ctx, "blocked", "source_fenced")
	}
	candidate, err := l.Synthesize(ctx, head, m.SourceCommit, m.Job.Order.Spec, m.CreatedMS)
	switch {
	case errors.Is(err, repository.ErrNoChange):
		return p.finish(ctx, "no_change", "no_change")
	case errors.Is(err, repository.ErrMergeConflict):
		return p.finish(ctx, "conflict", "merge_conflict")
	case err != nil:
		return p.finish(ctx, "blocked", "integration_refused")
	}
	p.claim.CandidateOID, p.claim.CandidateTree = candidate.CommitOID, candidate.TreeOID
	if err = e.checkDelivery(ctx, &p.claim, func(step func(context.Context) error) error { return p.verify(ctx, step) }); err != nil {
		reason := "verification_failed"
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, session.ErrVerificationTimeout) {
			reason = "verify_timeout"
		}
		return p.finish(ctx, "check_failed", reason)
	}
	if _, err = e.deliveryProof(ctx, &p.claim); err != nil {
		return p.finish(ctx, "blocked", proofLoss(err))
	}
	// This conditional commit is the only entrance into issuing. If commit
	// acknowledgement is lost, do not manufacture a terminal result. Reclaim.
	if err = home.IssueMerge(ctx, p.claim, p.guardCurrent); err != nil {
		if errors.Is(err, session.ErrFenced) || errors.Is(err, evaluator.ErrSpecUnapproved) {
			return p.finish(ctx, "blocked", proofLoss(err))
		}
		return err
	}
	p.claim.State = "issuing"
	return p.send(ctx)
}

func (p *publication) verify(ctx context.Context, step func(context.Context) error) error {
	if err := p.permission(ctx); err != nil {
		return err
	}
	deadline, err := p.home.ReserveMergeVerification(ctx, p.claim)
	if err != nil {
		return err
	}
	check, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	err = step(check)
	if stop := check.Err(); stop != nil {
		return stop
	}
	if closeErr := p.home.CloseMergeVerification(ctx, p.claim, deadline); closeErr != nil {
		return closeErr
	}
	return err
}

func (p *publication) permission(ctx context.Context) error {
	if p.guard == nil || time.Now().UnixMilli() >= p.claim.DeadlineMS {
		return session.ErrBotAuthority
	}
	// Home writers can call guardTurn. Never acquire a Home writer while holding the daemon coordination lock.
	if err := p.home.CheckMerge(ctx, p.claim); err != nil {
		return err
	}
	return p.guard(ctx, ctx.Err)
}
func (p *publication) finish(ctx context.Context, state, reason string) error {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	m := p.claim
	m.EvidenceDigest = observationDigest(m, state)
	return p.home.FinishMerge(cleanup, m, state, reason)
}

func proofLoss(err error) string {
	if errors.Is(err, session.ErrFenced) || errors.Is(err, session.ErrNotFound) {
		return "source_fenced"
	}
	return "proof_changed"
}

// Re-read Target facts *inside* the already acquired authority barrier, not
// before waiting on the Home writer. No Git or Target write transaction here.
func (p *publication) guardCurrent(ctx context.Context, commit func() error) error {
	if p.guard == nil {
		return session.ErrBotAuthority
	}
	return p.guard(ctx, func() error {
		if err := p.target.store.CheckDeliverySource(ctx, p.claim.Job); err != nil {
			return err
		}
		_, a, _, err := p.target.approvedChecks(ctx)
		if err != nil {
			return err
		}
		if a.epoch != p.claim.Certificate.ApprovalEpoch {
			return evaluator.ErrSpecUnapproved
		}
		if time.Now().UnixMilli() >= p.claim.DeadlineMS {
			return session.ErrBotAuthority
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return commit()
	})
}

func (p *publication) send(ctx context.Context) error {
	m := p.claim
	// The grace window for recovery is observation-only. It cannot extend D.
	write, cancel := context.WithDeadline(ctx, time.UnixMilli(m.DeadlineMS))
	defer cancel()
	// Run the last gate *after* Git ancestry, pin and lock checks. No Home
	// writer spans update-ref. Its result is never a substitute for observation.
	_ = p.ref.Publish(write, m.ExpectedOldOID, m.CandidateOID, func(start func() error) error {
		if _, err := p.target.deliveryProof(write, &m); err != nil {
			return err
		}
		if err := p.home.CheckMerge(write, m); err != nil {
			return err
		}
		return p.guardCurrent(write, start)
	})
	return p.observe(ctx, false)
}

func (p *publication) observe(ctx context.Context, reclaimed bool) error {
	m := p.claim
	inspect, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	outcome, err := p.ref.Observe(inspect, m.ExpectedOldOID, m.CandidateOID)
	if err != nil {
		return p.finish(inspect, "outcome_unknown", "unproven_history")
	}
	switch outcome {
	case "applied":
		reason, err := p.target.recordPublication(inspect, &m)
		if err != nil {
			return err
		}
		return p.finish(inspect, "applied", reason)
	case "superseded_base":
		if m.EnvelopeID != "" {
			p.claim.ObservedOID, err = p.ref.Current(inspect)
			if err != nil {
				return p.finish(inspect, "outcome_unknown", "unproven_history")
			}
		}
		return p.finish(inspect, outcome, "base_changed")
	case "unchanged":
		// Observe returns unchanged only after fencing any old child AND proving
		// an unbroken managed chain ending at the expected old OID. Equality alone
		// is never a cancellation witness. A lost Home lease also cannot settle.
		if err := p.permission(ctx); err != nil {
			if !errors.Is(err, session.ErrBotAuthority) && time.Now().UnixMilli() < m.DeadlineMS {
				return err
			}
			return p.finish(inspect, "cancelled", "publication_revoked")
		}
		if _, err = p.target.deliveryProof(ctx, &m); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return p.finish(inspect, "cancelled", proofLoss(err))
		}
		if !reclaimed {
			return nil
		} // Retry only after durable backoff.
		candidate, err := p.ref.Synthesize(ctx, m.ExpectedOldOID, m.SourceCommit, m.Job.Order.Spec, m.CreatedMS)
		if err != nil || candidate.CommitOID != m.CandidateOID || candidate.TreeOID != m.CandidateTree {
			return p.finish(inspect, "cancelled", "proof_changed")
		}
		return p.send(ctx)
	default:
		return p.finish(inspect, "outcome_unknown", "unproven_history")
	}
}

func (e *Engine) recordPublication(ctx context.Context, m *dispatch.Merge) (string, error) {
	proof, err := e.deliveryProof(ctx, m)
	if errors.Is(err, session.ErrFenced) || errors.Is(err, session.ErrNotFound) {
		return "source_fenced", nil
	}
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "proof_changed", nil
	}
	if err = e.store.RecordPublishedDelivery(ctx, m.Job, proof); errors.Is(err, session.ErrFenced) {
		return "source_fenced", nil
	}
	return "", err
}

// WithMergeResolution is observation only. A fresh actor can acknowledge an
// old obligation, never inherit the execution grant or write a ref.
func (e *Engine) WithMergeResolution(ctx context.Context, m dispatch.Merge, cmd dispatch.MergeCommand, settle func(dispatch.MergeCommand) error) error {
	if m.State != "outcome_unknown" || m.ID != cmd.MergeID || m.GoalID != cmd.GoalID || m.Fence != cmd.ExpectedFence || m.EvidenceDigest == "" || m.EvidenceDigest != cmd.EvidenceDigest || m.EvidenceDigest != observationDigest(m, "outcome_unknown") || !e.dispatchIdentity(m.Job) {
		return session.ErrBotConflict
	}
	l, err := repository.AcquireDelivery(ctx, e.workspace, m.GoalID, m.Job.Order.Incarnation)
	if err != nil {
		return err
	}
	defer l.Close()
	actual, err := l.Current(ctx)
	if err != nil || actual != cmd.ActualOID {
		return session.ErrBotConflict
	}
	outcome, err := l.Observe(ctx, m.ExpectedOldOID, m.CandidateOID)
	if err != nil {
		return session.ErrBotConflict
	}
	switch outcome {
	case "unchanged":
		cmd.Resolution = "cancelled"
	case "applied":
		cmd.Resolution = outcome
		cmd.ResolutionReason, err = e.recordPublication(ctx, &m)
		if err != nil {
			return err
		}
	case "superseded_base":
		cmd.Resolution = outcome
	default:
		return session.ErrBotConflict
	}
	if oid, err := l.Current(ctx); err != nil || oid != actual {
		return session.ErrBotConflict
	}
	return settle(cmd)
}

// CollectDeliveryRefs is opt-in Owner maintenance, not an automatic expiry
// or a client-provided eligibility flag. Never assume an absent receipt is a
// successful application. Keep the checkout -> ref lock order used by apply.
func (e *Engine) CollectDeliveryRefs(ctx context.Context, home *session.Store, mergeID string, retention time.Duration) error {
	if retention < time.Millisecond {
		return session.ErrInvalid
	}
	m, err := home.Merge(ctx, mergeID)
	if err != nil {
		return err
	}
	if m.State != "applied" || m.Job.Home != home.DBIncarnation() || !e.dispatchIdentity(m.Job) || !m.Job.Order.Delivery || m.TargetRef != "refs/lcx/delivery/"+m.GoalID {
		return session.ErrFenced
	}
	target, err := runlock.TryAcquire(e.runDir(), targetCheckoutLeaseID)
	if err != nil {
		return err
	}
	defer target.Release()
	l, err := repository.AcquireDelivery(ctx, e.workspace, m.GoalID, m.Job.Order.Incarnation)
	if err != nil {
		return err
	}
	defer l.Close()
	cutoff := time.Now().Add(-retention).UnixMilli()
	if err = home.CheckDeliveryRetention(ctx, m, cutoff); err != nil {
		return err
	}
	if err = e.store.CheckApplyRetention(ctx, m, repository.CheckoutRootIdentity(e.workspace), cutoff); err != nil {
		return err
	}
	tip, err := l.Current(ctx)
	if err != nil || tip != m.CandidateOID {
		return errors.Join(session.ErrFenced, err)
	}
	// If interrupted between the two conditional deletes, a missing source pin
	// is harmless: the exact candidate remains reachable through the applied tip.
	pinned, err := repository.CandidatePinned(ctx, e.workspace, m.DispatchID, m.SourceCommit)
	if err != nil {
		return err
	}
	if pinned {
		if err = l.Collect(ctx, "refs/lcx/dispatch/"+m.DispatchID, m.SourceCommit, true); err != nil {
			return err
		}
	}
	return l.Collect(ctx, m.TargetRef, m.CandidateOID, true)
}
