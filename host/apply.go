package host

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/dispatch"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

func validApply(body any) bool {
	switch q := body.(type) {
	case *hostapi.WorktreesPendingApplyRequest:
		return true
	case *hostapi.WorktreesVerifyApplyRequest:
		return hostapi.ValidP4ID(q.GoalID) && dispatch.ValidOID(q.ExpectedHead) && dispatch.ValidOID(q.DeliveryOID) &&
			len(q.ExpectedHead) == len(q.DeliveryOID) && len(q.TargetBranch) <= 512 && strings.HasPrefix(q.TargetBranch, "refs/heads/") &&
			validV17GitPath(q.TargetBranch) && !strings.ContainsAny(q.TargetBranch, " ~^") && !strings.Contains(q.TargetBranch, "..") && !strings.Contains(q.TargetBranch, "@{")
	case *hostapi.ApplyResolution:
		return hostapi.ValidP4ID(q.Namespace) && hostapi.ValidP4ID(q.CommandID) && hostapi.ValidP4Digest(q.ProofDigest) &&
			(q.ExpectedState == "partial" || q.ExpectedState == "outcome_unknown")
	}
	return false
}

func handleApply(ctx context.Context, h *callEnv, body any) (any, error) {
	if _, ok := body.(*hostapi.WorktreesPendingApplyRequest); ok {
		return h.pendingCheckout(ctx)
	}
	cmd := *h.effect.apply
	var result session.ApplyResult
	var err error
	switch q := body.(type) {
	case *hostapi.WorktreesVerifyApplyRequest:
		result, err = h.engine.VerifyAndApply(ctx, cmd, runtime.ApplyTarget{
			GoalID: q.GoalID, DeliveryOID: q.DeliveryOID, TargetBranch: q.TargetBranch, ExpectedHead: q.ExpectedHead,
		}, h.p4EffectBarrier)
		if errors.Is(err, runtime.ErrApplyUnsettled) {
			return nil, hostapi.NewError(hostapi.CodeOutcomeUnknown, "checkout application requires reconciliation")
		}
		if errors.Is(err, runtime.ErrWorktreeBusy) {
			return nil, hostapi.NewError(hostapi.CodeLeaseConflict, "checkout is in use")
		}
		if err != nil {
			if he, ok := hostapi.AsError(err); ok {
				return nil, he
			}
			return nil, hostapi.NewError(hostapi.CodePreconditionFailed, "a verified delivery and a clean fast-forward of the expected branch are required")
		}
	case *hostapi.ApplyResolution:
		// A verified pruned control mirror does not extinguish a local duty.
		if pruned, err := h.verifyDaemonNamespace(ctx, h.cc, q.Namespace); err != nil && !pruned {
			return nil, err
		}
		original, err := h.engine.GetHostReceipt(ctx, q.Namespace, q.CommandID, cmd.PrincipalID, cmd.WorkspaceID)
		if err != nil {
			return nil, h.mapDurableReceiptError(ctx, h.cc, err)
		}
		proof, bound := p4ProofBinding(original)
		if !bound || original.Method != hostapi.MethodWorktreesVerifyAndApply || proof.Scope != h.p4.scope || proof.CheckoutDigest != h.p4.checkoutDigest {
			return nil, hostapi.NewError(hostapi.CodePreconditionFailed, "original checkout proof does not match")
		}
		for _, capability := range proof.Required {
			if !h.cc.Gate.Permitted(capability) {
				return nil, hostapi.NewError(hostapi.CodePermissionDenied, "")
			}
		}
		result, err = h.resolveCheckout(ctx, cmd, session.ApplyResolution{Namespace: q.Namespace, CommandID: q.CommandID, ExpectedState: q.ExpectedState, ProofDigest: q.ProofDigest})
		if _, ok := hostapi.AsError(err); ok {
			return nil, err
		}
		if errors.Is(err, session.ErrHostReceiptNotAcknowledgeable) {
			return nil, hostapi.NewError(hostapi.CodePreconditionFailed, "checkout obligation, state or evidence changed")
		}
		if err != nil {
			return nil, h.mapDurableReceiptError(ctx, h.cc, err)
		}
	default:
		return nil, p3Invalid()
	}
	return hostapi.WorktreesVerifyApplyView{State: result.State, Reason: result.Reason, DeliveryOID: result.DeliveryOID, ProofDigest: result.ProofDigest}, nil
}

// pendingCheckout is shared by the read-only recovery endpoint and refusal
// hints. A restored or unverified workspace cannot attest historical data.
func (h *callEnv) pendingCheckout(ctx context.Context) (hostapi.WorktreesVerifyApplyView, error) {
	var empty hostapi.WorktreesVerifyApplyView
	r, err := h.engine.PendingApply(ctx, h.cc.ClientID, h.workspaceID)
	if err != nil {
		if errors.Is(err, session.ErrHostReceiptNotFound) {
			return empty, hostapi.NewError(hostapi.CodeNotFound, "")
		}
		return empty, h.mapDurableReceiptError(ctx, h.cc, err)
	}
	if pruned, err := h.verifyDaemonNamespace(ctx, h.cc, r.Namespace); err != nil && !pruned {
		return empty, err
	}
	proof, bound := p4ProofBinding(r)
	v, pending := pendingApplyView(proof)
	checkout, err := h.p4Checkout(ctx, h.p4.scope)
	if err != nil || !bound || !pending || proof.Scope != h.p4.scope || proof.CheckoutDigest != checkout {
		return empty, hostapi.NewError(hostapi.CodeNotFound, "")
	}
	if auth := h.checkMutationErrorAccess(ctx, h.p4.method.Capability, h.p4.generation, proof.Required...); auth != nil {
		return empty, auth
	}
	v.Namespace, v.CommandID = r.Namespace, r.CommandID
	return v, nil
}

// An inline resolution consumes no row, but it is still a fresh command.
// Couple its identity to the same external restore floor as a reservation.
func (h *callEnv) resolveCheckout(ctx context.Context, cmd session.HostCommandReceipt, q session.ApplyResolution) (session.ApplyResult, error) {
	var empty session.ApplyResult
	authority := h.cc.WorkspaceContinuity
	if authority != nil {
		h.continuityMu.Lock()
		defer h.continuityMu.Unlock()
	}
	unlock, err := h.p4EffectBarrier(ctx)
	if err != nil {
		return empty, err
	}
	defer unlock()
	if authority == nil {
		return h.engine.ResolveApply(ctx, cmd, q)
	}
	info, err := h.continuityInfo(ctx, cmd.Namespace, cmd.PrincipalID)
	if err != nil {
		return empty, err
	}
	floor, err := authority.BeginReserve(ctx, info)
	if err != nil {
		return empty, err
	}
	q.ContinuityFloor = floor
	result, err := h.engine.ResolveApply(ctx, cmd, q)
	cleanup := context.WithoutCancel(ctx)
	if err != nil {
		if errors.Is(err, session.ErrHostReceiptConflict) || errors.Is(err, session.ErrHostReceiptNotAcknowledgeable) || errors.Is(err, session.ErrHostReceiptForbidden) || errors.Is(err, session.ErrHostNamespaceUnknown) || errors.Is(err, session.ErrHostReceiptNotFound) {
			authority.AbortReserve(cleanup, info, floor)
		}
		return empty, err
	}
	seq, err := h.engine.HostReceiptContinuitySeq(cleanup, cmd.Namespace)
	if err != nil || seq < floor || authority.ConfirmReserve(cleanup, info, seq) != nil {
		return empty, hostapi.NewError(hostapi.CodeOutcomeUnknown, "resolution continuity requires reconciliation")
	}
	return result, nil
}

func pendingApplyView(proof p4ReceiptProof) (hostapi.WorktreesVerifyApplyView, bool) {
	var v hostapi.WorktreesVerifyApplyView
	ok := json.Unmarshal(proof.Reply, &v) == nil && (v.State == "partial" || v.State == "outcome_unknown") && hostapi.ValidP4Digest(v.ProofDigest)
	return v, ok
}

// A client that lost the original response can discover its own outstanding
// obligation on refusal. Never grant a fresh command admission for this lookup,
// and never persist the hint in a second command's rejected receipt.
func (h *callEnv) applyRefusal(ctx context.Context, err error) error {
	he, ok := hostapi.AsError(err)
	if !ok || (he.Code != hostapi.CodeCapacityExceeded && he.Code != hostapi.CodePreconditionFailed) {
		return err
	}
	v, lookupErr := h.pendingCheckout(ctx)
	if lookupErr != nil {
		return err
	}
	details := make(map[string]string)
	if len(he.Details) != 0 && json.Unmarshal(he.Details, &details) != nil {
		return err
	}
	details["reason"], details["namespace"], details["commandId"] = "reconciliation_required", v.Namespace, v.CommandID
	details["expectedState"], details["proofDigest"], details["deliveryOid"] = v.State, v.ProofDigest, v.DeliveryOID
	copy := *he
	return copy.WithDetails(details)
}

// callApply owns settlement: generic workspace mutation settlement cannot
// express admitted-without-run, partial writes, or an in-row resolution.
func (h *callEnv) callApply(ctx context.Context, cmd session.HostCommandReceipt, write func(json.RawMessage, *hostapi.CommandReceipt) error) error {
	p := h.p4
	if policy := h.cc.IntentAuthority.Policy; policy != hostapi.PolicyWorkspace && policy != hostapi.PolicyFull {
		return hostapi.NewError(hostapi.CodePermissionDenied, "workspace write authority required")
	}
	resolve := cmd.Method == hostapi.MethodWorktreesResolveApply
	if resolve {
		if err := h.syncNamespaceFromDaemon(ctx, h.cc, cmd.Namespace); err != nil {
			return err
		}
		// The in-row audit is itself the resolution command's durable receipt.
		// Check idempotency before looking up a possibly different target.
		prior, err := h.engine.GetHostReceipt(ctx, cmd.Namespace, cmd.CommandID, cmd.PrincipalID, cmd.WorkspaceID)
		if err == nil {
			if prior.Method != cmd.Method || prior.IntentDigest != cmd.IntentDigest {
				return h.mapDurableReceiptError(ctx, h.cc, session.ErrHostReceiptConflict)
			}
			return h.deliverReplayedMutation(ctx, h, p.method.Capability, p.generation, p.required, prior, write)
		}
		if !errors.Is(err, session.ErrHostReceiptNotFound) {
			return h.mapDurableReceiptError(ctx, h.cc, err)
		}
	} else {
		prior, created, err := h.reserveWithContinuity(ctx, h.cc, cmd)
		if err != nil {
			return h.applyRefusal(ctx, err)
		}
		if !created {
			if prior.Phase == session.HostReceiptSettled {
				proof, ok := p4ProofBinding(*prior)
				if !ok || proof.Scope != p.scope || proof.CheckoutDigest != p.checkoutDigest || !slices.Equal(proof.Required, p.required) {
					return h.mapDurableReceiptError(ctx, h.cc, session.ErrHostReceiptConflict)
				}
				// Return the original typed evidence even when the durable outcome
				// is unknown. Losing this reply must never force another Git write.
				if len(proof.Reply) != 0 {
					pub := durableToPublicReceipt(*prior)
					return h.deliverGuardedResponse(ctx, h.cc.Gate, p.method.Capability, p.generation, p.required, proof.Reply, &pub, h.p4GuardedWrite(ctx, write))
				}
			}
			return h.deliverReplayedMutation(ctx, h, p.method.Capability, p.generation, p.required, *prior, write)
		}
	}
	h.effect = &mutationEffect{apply: &cmd}
	response, err := handleV17(ctx, h, nil)
	if err != nil {
		he := h.mapError(err)
		if !resolve && he.Code != hostapi.CodeOutcomeUnknown {
			if failure := h.commitRejectedReceipt(ctx, cmd, he); failure != nil {
				he = h.mapError(failure)
			}
			h.maybeRotateSaturatedDaemonNamespace(ctx, h.cc, cmd.Namespace)
		}
		if auth := h.checkMutationErrorAccess(ctx, p.method.Capability, p.generation, p.required...); auth != nil {
			return auth
		}
		if !resolve {
			return h.applyRefusal(ctx, he)
		}
		return he
	}
	rec, err := h.engine.GetHostReceipt(context.WithoutCancel(ctx), cmd.Namespace, cmd.CommandID, cmd.PrincipalID, cmd.WorkspaceID)
	if err != nil {
		return hostapi.NewError(hostapi.CodeOutcomeUnknown, "checkout receipt could not be read")
	}
	if !resolve {
		h.maybeRotateSaturatedDaemonNamespace(ctx, h.cc, cmd.Namespace)
	}
	out, err := h.encodeChecked(cmd.Method, response)
	if err != nil {
		return hostapi.NewError(hostapi.CodeOutcomeUnknown, "checkout receipt settled but response unavailable")
	}
	pub := durableToPublicReceipt(rec)
	return h.deliverGuardedResponse(ctx, h.cc.Gate, p.method.Capability, p.generation, p.required, out, &pub, h.p4GuardedWrite(ctx, write))
}
