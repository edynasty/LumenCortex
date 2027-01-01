package host

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

func validDelegation(body any) bool {
	switch q := body.(type) {
	case *hostapi.DispatchHoldQuery:
		return q.After >= 0 && q.Limit >= 1 && q.Limit <= 50
	case *hostapi.DispatchHoldResolution:
		return hostapi.ValidP4ID(q.Home) && hostapi.ValidP4ID(q.DispatchID) && hostapi.ValidP4ID(q.Incarnation) && hostapi.ValidP4ID(q.CheckoutID) && q.ExpectedFence > 0 && hostapi.ValidP4Digest(q.Digest) && q.ProcessTreeStopped && q.CheckoutClean && q.ExternalSessionClosed
	case *hostapi.HubRespawnDriftedRequest:
		return p3ID.MatchString(q.TaskID) && p3ID.MatchString(q.ChildSessionID) && p3ID.MatchString(q.WorkUnitID) && q.ExpectedRevision > 0 && q.ExpectedContractRev > 0
	}
	return false
}

func handleDelegation(ctx context.Context, h *callEnv, body any) (any, error) {
	switch q := body.(type) {
	case *hostapi.DispatchHoldQuery:
		list, err := h.engine.DispatchHolds(ctx, q.After, q.Limit+1)
		if err != nil {
			return nil, h.p4Error(err)
		}
		out := hostapi.DispatchHoldPage{Items: make([]hostapi.DispatchHoldView, 0, min(q.Limit, len(list)))}
		if len(list) > q.Limit {
			list = list[:q.Limit]
			out.NextCursor = list[q.Limit-1].Cursor
		}
		for _, r := range list {
			out.Items = append(out.Items, hostapi.DispatchHoldView{Home: r.Home, DispatchID: r.DispatchID, Incarnation: r.Incarnation, CheckoutID: r.CheckoutID, Harness: r.Harness, State: r.State, Fence: r.Fence, UntilMS: r.UntilMS, Digest: r.Digest, ExecutorUnconfirmed: r.Executor, EffectUnconfirmed: r.Effect})
		}
		return out, nil
	case *hostapi.HubRespawnDriftedRequest:
		if !hubWorkspaceAllowed(h) {
			return nil, hostapi.NewError(hostapi.CodePermissionDenied, "")
		}
		if err := h.engine.WP8RootAccess(ctx, q.Scope.SessionID); err != nil {
			return nil, hubHostError(h, err)
		}
		unlock, err := h.p4EffectBarrier(ctx)
		if err != nil {
			return nil, err
		}
		defer unlock()
		h.markEffectInProgress()
		started, err := h.supervisor.RespawnDriftedTask(ctx, q.Scope.SessionID, q.TaskID, q.ChildSessionID, q.WorkUnitID, q.ExpectedContractRev, q.ExpectedRevision)
		if err != nil {
			return nil, hubHostError(h, err)
		}
		return hostapi.HubCommandOutcomeView{CommandID: h.cc.CommandMeta.CommandID, Verb: "respawnDriftedTask", Status: runtime.HubAccepted, Target: started.SessionID, ExpectedRevision: uint64(q.ExpectedRevision), Revision: uint64(q.ExpectedRevision + 1)}, nil
	}
	return nil, p3Invalid()
}

// A Target owner may have no access to the original Home. The exact command
// and cleanup CAS settle in the Target database, never in two transactions.
func (h *callEnv) resolveTargetHold(ctx context.Context, base session.HostCommandReceipt, write func(json.RawMessage, *hostapi.CommandReceipt) error) error {
	p := h.p4
	q := p.v17.body.(*hostapi.DispatchHoldResolution)
	want := session.DispatchHold{WorkspaceID: h.workspaceID, Incarnation: q.Incarnation, Home: q.Home, DispatchID: q.DispatchID, CheckoutID: q.CheckoutID, Fence: q.ExpectedFence, Digest: q.Digest}
	out, err := h.encodeChecked(base.Method, hostapi.DispatchHoldReceipt{Home: q.Home, DispatchID: q.DispatchID, Fence: q.ExpectedFence + 1, State: "resolved", ProofDigest: q.Digest})
	if err != nil {
		return err
	}
	cmd := base
	cmd.ResultJSON, err = p.p4Seal(out)
	if err != nil {
		return err
	}
	cmd.Phase, cmd.Outcome = session.HostReceiptSettled, "succeeded"
	unlock, err := h.p4EffectBarrier(ctx)
	if err == nil {
		err = h.engine.ResolveDispatchHold(ctx, want, cmd)
		unlock()
		if err != nil {
			if !errors.Is(err, session.ErrNotFound) && !errors.Is(err, session.ErrFenced) && !errors.Is(err, session.ErrBotConflict) && !errors.Is(err, runtime.ErrWorktreeBusy) {
				return hostapi.NewError(hostapi.CodeOutcomeUnknown, "check command receipt before retrying")
			}
			err = hostapi.NewError(hostapi.CodePreconditionFailed, "hold is active or its proof changed")
		}
	}
	if err != nil {
		he := h.mapError(err)
		if failure := h.commitRejectedReceipt(ctx, base, he); failure != nil {
			return failure
		}
		if auth := h.checkMutationErrorAccess(ctx, p.method.Capability, p.generation, p.required...); auth != nil {
			return auth
		}
		return he
	}
	pub := durableToPublicReceipt(cmd)
	return h.deliverGuardedResponse(ctx, h.cc.Gate, p.method.Capability, p.generation, p.required, out, &pub, h.p4GuardedWrite(ctx, write))
}
