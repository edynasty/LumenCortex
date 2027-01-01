package runtime

import (
	"context"
	"errors"
	"slices"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/dispatch"
	"github.com/edynasty/LumenCortex/internal/evaluator"
	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/session"
)

// DeliveryHead initializes from the immutable Goal exactly once. All subsequent
// batches, including retries after a user branch switch, use the owned ref.
func (e *Engine) DeliveryHead(ctx context.Context, goalID string, initial *dispatch.Candidate) (string, error) {
	l, err := repository.AcquireDelivery(ctx, e.workspace, goalID, e.state.DBIncarnation)
	if err != nil {
		return "", err
	}
	defer l.Close()
	if initial != nil {
		if err := l.Initialize(ctx, initial.TargetBranch, initial.BaseOID); err != nil {
			return "", err
		}
	}
	return l.Current(ctx)
}

// Reapproval may renew an unchanged definition, never substitute new commands,
// dependencies or permissions for what the Owner signed on the source order.
type deliveryDefinition struct {
	approval      checkApproval
	policy        string
	guard, accept []dispatch.PinnedCheck
}

func approvedEpoch(pins []dispatch.PinnedCheck, epoch int64) []dispatch.PinnedCheck {
	if len(pins) == 0 || pins[0].ApprovalEpoch == epoch {
		return pins
	}
	out := slices.Clone(pins)
	for i := range out {
		out[i].ApprovalEpoch = epoch
	}
	return out
}

func (e *Engine) deliveryDefinition(ctx context.Context, o dispatch.Order) (deliveryDefinition, error) {
	var d deliveryDefinition
	c := o.Candidate
	if c == nil || c.Mode != "checks" || !c.Valid("") {
		return d, dispatch.ErrContract
	}
	all, approval, _, err := e.approvedChecks(ctx)
	if err != nil {
		return d, err
	}
	if approval.epoch < c.AllowedChecks[0].ApprovalEpoch {
		return d, evaluator.ErrSpecUnapproved
	}
	for _, p := range c.AllowedChecks {
		s, ok := findSpec(all, p.ID)
		p.ApprovalEpoch = approval.epoch
		if !ok || !matchesPin(p, s) {
			return d, evaluator.ErrSpecUnapproved
		}
	}
	policy, err := evaluator.DeliveryPolicy(ctx, e.workspace, c.AllowedChecks)
	if err != nil {
		return d, err
	}
	if o.Delivery && policy != o.DeliveryPolicy && approval.epoch == c.AllowedChecks[0].ApprovalEpoch {
		return d, evaluator.ErrSpecUnapproved
	}
	d = deliveryDefinition{approval: approval, policy: policy, guard: approvedEpoch(c.GuardChecks, approval.epoch), accept: approvedEpoch(c.AcceptanceChecks, approval.epoch)}
	return d, nil
}

func certifies(m *dispatch.Merge, cert *dispatch.VerificationCertificate, pins []dispatch.PinnedCheck) bool {
	return cert.Matches(m.ExpectedOldOID, pins) && cert.SubjectOID == m.CandidateOID && cert.TreeOID == m.CandidateTree
}

// checkDelivery buys a single verification interval only if fresh work is
// necessary. A matching tree, unlike an identical commit, never carries proof.
func (e *Engine) checkDelivery(ctx context.Context, m *dispatch.Merge, run func(func(context.Context) error) error) error {
	j := m.Job
	d, err := e.deliveryDefinition(ctx, j.Order)
	if err != nil {
		return err
	}
	m.VerificationPolicy = d.policy
	m.Certificate, m.AcceptanceCertificate = nil, nil
	if m.SourceCommit == m.CandidateOID && m.SourceTree == m.CandidateTree && m.ExpectedOldOID == j.Order.Candidate.BaseOID {
		if certifies(m, j.Evidence.Certificate, d.guard) {
			m.Certificate = j.Evidence.Certificate
		}
		if certifies(m, j.Evidence.AcceptanceCertificate, d.accept) {
			m.AcceptanceCertificate = j.Evidence.AcceptanceCertificate
		}
	}
	if m.Certificate != nil && !m.Certificate.AllPassed(len(d.guard)) {
		return evaluator.ErrGuardFailed
	}
	if m.Certificate != nil && (len(d.accept) == 0 || m.AcceptanceCertificate != nil) {
		return nil
	}
	return run(func(step context.Context) error {
		t := dispatch.Ticket{Target: j.Target}
		if m.Certificate == nil {
			guard, err := e.verifyGroup(step, t, m.ExpectedOldOID, m.CandidateOID, d.guard)
			if err != nil {
				return err
			}
			if !certifies(m, guard, d.guard) || !guard.AllPassed(len(d.guard)) {
				return evaluator.ErrGuardFailed
			}
			m.Certificate = guard
		}
		if len(d.accept) > 0 && m.AcceptanceCertificate == nil {
			a, err := e.verifyGroup(step, t, m.ExpectedOldOID, m.CandidateOID, d.accept)
			if err != nil {
				return err
			}
			if !certifies(m, a, d.accept) {
				return evaluator.ErrSpecUnapproved
			}
			m.AcceptanceCertificate = a
		}
		return nil
	})
}

// Revalidate the exact issuing pair; never re-run a check to fill in missing
// evidence for an irreversible operation.
func (e *Engine) deliveryProof(ctx context.Context, m *dispatch.Merge) (session.PublicationProof, error) {
	var p session.PublicationProof
	j := m.Job
	if !e.dispatchIdentity(j) || j.Order.Digest != dispatch.OrderDigest(j.Order) || j.Order.GoalID != m.GoalID || !j.Order.Delivery || j.ID != m.DispatchID || m.TargetRef != "refs/lcx/delivery/"+m.GoalID {
		return p, session.ErrFenced
	}
	if err := e.store.CheckDeliverySource(ctx, j); err != nil {
		return p, err
	}
	d, err := e.deliveryDefinition(ctx, j.Order)
	if err != nil {
		return p, err
	}
	if m.VerificationPolicy != d.policy || !certifies(m, m.Certificate, d.guard) || !m.Certificate.AllPassed(len(d.guard)) || (len(d.accept) == 0) != (m.AcceptanceCertificate == nil) || len(d.accept) > 0 && (!certifies(m, m.AcceptanceCertificate, d.accept) || m.Certificate.VerificationID == m.AcceptanceCertificate.VerificationID) {
		return p, evaluator.ErrSpecUnapproved
	}
	if err := repository.CheckPins(ctx, e.workspace, m.CandidateTree, j.Order.Candidate.PinnedContracts); err != nil {
		return p, err
	}
	p = session.PublicationProof{GoalID: m.GoalID, SubjectOID: m.CandidateOID, TreeOID: m.CandidateTree, BranchDigest: config.Digest([]byte(j.Order.Candidate.TargetBranch)), Policy: d.policy, SetDigest: d.approval.setDigest, ApprovalEpoch: d.approval.epoch, SourceDigest: j.Evidence.Digest, GuardDigest: m.Certificate.EvidenceDigest}
	for _, pin := range j.Order.Candidate.AllowedChecks {
		p.Checks = append(p.Checks, pin.SpecDigest)
	}
	return p, nil
}

// CheckPublishedDelivery is the attached apply boundary. Neither a ref created
// by hand nor a Home-only approval can authorize changes to a user's checkout.
func (e *Engine) CheckPublishedDelivery(ctx context.Context, goalID, deliveryOID, branch string) error {
	p, err := e.store.PublishedDelivery(ctx, goalID, deliveryOID)
	if err != nil {
		return err
	}
	if p.BranchDigest != config.Digest([]byte(branch)) {
		return session.ErrFenced
	}
	head, err := e.DeliveryHead(ctx, goalID, nil)
	if err != nil {
		return err
	}
	if head != deliveryOID {
		return session.ErrFenced
	}
	specs, current, _, err := e.approvedChecks(ctx)
	if err != nil {
		return err
	}
	if p.ApprovalEpoch <= 0 || p.ApprovalEpoch != current.epoch || p.SetDigest != current.setDigest {
		return evaluator.ErrSpecUnapproved
	}
	var pins []dispatch.PinnedCheck
	for _, s := range specs {
		if slices.Contains(p.Checks, evaluator.SpecDigest(s)) {
			pins = append(pins, evaluator.PinCheck(s))
		}
	}
	if len(pins) != len(p.Checks) {
		return evaluator.ErrSpecUnapproved
	}
	policy, err := evaluator.DeliveryPolicy(ctx, e.workspace, pins)
	if err != nil || policy != p.Policy {
		return errors.Join(evaluator.ErrSpecUnapproved, err)
	}
	return nil
}
