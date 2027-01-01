package runtime

import (
	"context"
	"github.com/edynasty/LumenCortex/internal/dispatch"
	"github.com/edynasty/LumenCortex/internal/runlock"
	"github.com/edynasty/LumenCortex/internal/session"
)

func (e *Engine) FrozenDispatchEvidence(ctx context.Context, j dispatch.Job) (dispatch.Evidence, error) {
	if !e.dispatchIdentity(j) {
		return dispatch.Evidence{}, session.ErrFenced
	}
	return e.store.DispatchResult(ctx, j)
}
func (e *Engine) FrozenDispatchClean(ctx context.Context, j dispatch.Job) (bool, error) {
	if !e.dispatchIdentity(j) {
		return false, session.ErrFenced
	}
	return e.store.FrozenDispatchClean(ctx, j)
}
func (e *Engine) DispatchHolds(ctx context.Context, after int64, limit int) ([]session.DispatchHold, error) {
	return e.store.DispatchHolds(ctx, WorkspaceIDForCanonical(e.state.Workspace), after, limit)
}
func (e *Engine) ResolveDispatchHold(ctx context.Context, want session.DispatchHold, rec session.HostCommandReceipt) error {
	if want.WorkspaceID != WorkspaceIDForCanonical(e.state.Workspace) || want.Incarnation != e.state.DBIncarnation {
		return session.ErrFenced
	}
	h, err := e.store.DispatchHold(ctx, want)
	if err != nil {
		return err
	}
	if h.Digest != want.Digest || h.Fence != want.Fence || h.CheckoutID != want.CheckoutID {
		return session.ErrFenced
	}
	run, err := runlock.TryAcquire(e.runDir(), h.SessionID)
	if err != nil {
		return err
	}
	defer run.Release()
	checkout, err := runlock.TryAcquire(e.runDir(), h.CheckoutID)
	if err != nil {
		return err
	}
	defer checkout.Release()
	return e.store.ResolveDispatchHold(ctx, h, rec)
}
