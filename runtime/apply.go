package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/runlock"
	"github.com/edynasty/LumenCortex/internal/session"
)

// ErrApplyUnsettled means the reservation may have crossed the durable issuing
// boundary. Neither generic rejection nor another Git attempt is safe.
var ErrApplyUnsettled = errors.New("checkout application requires reconciliation")

// VerifyAndApply authorizes this exact published object, even if the originating
// Goal is already complete. The second check runs after durable issue, under both
// checkout leases, so a change in the source or its approval stops the spawn.
func (e *Engine) VerifyAndApply(ctx context.Context, rec session.HostCommandReceipt, q ApplyTarget, barrier func(context.Context) (func(), error)) (session.ApplyResult, error) {
	return e.applyCheckout(ctx, rec, q, func(ctx context.Context) (func(), error) {
		if err := e.CheckPublishedDelivery(ctx, q.GoalID, q.DeliveryOID, q.TargetBranch); err != nil {
			return nil, errApplyPrecondition
		}
		return barrier(ctx)
	})
}

func (e *Engine) applyCheckout(ctx context.Context, rec session.HostCommandReceipt, q ApplyTarget, guard func(context.Context) (func(), error)) (session.ApplyResult, error) {
	var empty session.ApplyResult
	// Share the cross-process exclusive lease with session worktree apply,
	// and the whole-tree prefix with collaborative edits in this engine.
	target, err := runlock.TryAcquire(e.runDir(), targetCheckoutLeaseID)
	if errors.Is(err, runlock.ErrHeld) {
		return empty, ErrWorktreeBusy
	}
	if err != nil {
		return empty, err
	}
	defer target.Release()
	lease, err := e.AcquireWriteLease(ctx, WriteLeaseRequest{Path: ".", Prefix: true, Holder: "apply:" + rec.IntentDigest, TTLSeconds: 120})
	if err != nil {
		return empty, ErrWorktreeBusy
	}
	defer e.editing.Leases().ReleaseByID(lease.ID, lease.Holder)
	ctx, cancel := context.WithTimeout(ctx, 75*time.Second)
	defer cancel()
	proof, err := prepareApply(ctx, e.workspace, q)
	if err != nil {
		return empty, err
	}
	raw, err := json.Marshal(proof)
	if err != nil || len(raw) > 4096 {
		return empty, errApplyPrecondition
	}
	a := session.ApplyReceipt{Receipt: rec, Checkout: proof.Checkout, State: "issuing", Proof: string(raw)}
	unlock, err := guard(ctx)
	if err != nil {
		return empty, err
	}
	if e.editing.Leases().CheckRequired(lease.Holder, lease.ID, lease.Target) != nil {
		unlock()
		return empty, ErrWorktreeBusy
	}
	err = e.store.IssueApply(ctx, a)
	unlock()
	if errors.Is(err, session.ErrHostReceiptConflict) {
		return empty, errApplyPrecondition
	}
	if err != nil {
		return empty, errors.Join(ErrApplyUnsettled, err)
	}

	// Only an exact, still-clean preimage permits starting the sole Git child.
	// No checkout manipulation is used for compensation, even on cancellation.
	cmd := repository.DispatchGit(ctx, e.workspace, "-c", "merge.autoStash=false", "merge", "--ff-only", "--no-overwrite-ignore", q.DeliveryOID)
	started := false
	if release, guardErr := guard(ctx); guardErr == nil {
		if proof.observe(ctx, e.workspace, true) == "unchanged" && e.editing.Leases().CheckRequired(lease.Holder, lease.ID, lease.Target) == nil {
			started = cmd.Start() == nil
		}
		release()
	}
	if started {
		_ = cmd.Wait() // exit status is not evidence of which layers changed
	}
	settle, stop := context.WithTimeout(context.WithoutCancel(ctx), 25*time.Second)
	defer stop()
	state := proof.observe(settle, e.workspace, !started)
	v, err := e.store.FinishApply(settle, a, state)
	if err != nil {
		return empty, errors.Join(ErrApplyUnsettled, err)
	}
	e.publishApply(v)
	return v, nil
}

func (e *Engine) publishApply(v session.ApplyResult) {
	switch v.State {
	case "partial", "outcome_unknown":
		// This live invalidation is not authority. Never broadcast a principal's
		// command identity or evidence on the workspace-wide event bus.
		e.events.publish("worktree.reconciliation_required", "", nil)
	case "applied":
		e.events.publish("worktree.applied", "", map[string]any{"targetHead": v.DeliveryOID})
	}
}

func (e *Engine) PendingApply(ctx context.Context, principal, workspace string) (session.HostCommandReceipt, error) {
	return e.store.PendingApply(ctx, repository.CheckoutRootIdentity(e.workspace), principal, workspace)
}

func (e *Engine) ResolveApply(ctx context.Context, cmd session.HostCommandReceipt, q session.ApplyResolution) (session.ApplyResult, error) {
	checkout := repository.CheckoutRootIdentity(e.workspace)
	if checkout == "" {
		return session.ApplyResult{}, session.ErrHostReceiptNotAcknowledgeable
	}
	return e.store.ResolveApply(ctx, cmd, q, checkout)
}

// Re-read every obligation before generic orphan processing. An active peer
// owns its own settlement. Reboot never turns an ambiguous preimage into proof
// of non-execution, and never clears an already reported partial/unknown duty.
func (e *Engine) reconcileApplies(ctx context.Context) error {
	pending, err := e.store.UnresolvedApplies(ctx)
	if err != nil || len(pending) == 0 {
		return err
	}
	lock, err := runlock.TryAcquire(e.runDir(), targetCheckoutLeaseID)
	if errors.Is(err, runlock.ErrHeld) {
		return nil
	}
	if err != nil {
		return err
	}
	defer lock.Release()
	for _, a := range pending {
		var p applyProof
		state := "outcome_unknown"
		if json.Unmarshal([]byte(a.Proof), &p) == nil && p.Checkout == a.Checkout {
			probe, cancel := context.WithTimeout(ctx, 20*time.Second)
			state = p.observe(probe, e.workspace, false)
			cancel()
		}
		if a.State == "issuing" {
			v, err := e.store.FinishApply(ctx, a, state)
			if errors.Is(err, session.ErrHostReceiptConflict) {
				continue // another recovery already settled this exact fence
			}
			if err != nil {
				return err
			}
			e.publishApply(v)
		} else {
			e.publishApply(a.Result())
		}
	}
	return nil
}
