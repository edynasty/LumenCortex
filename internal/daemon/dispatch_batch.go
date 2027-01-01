package daemon

import (
	"context"
	"errors"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/dispatch"
	"github.com/edynasty/LumenCortex/internal/session"
)

func batchResult(botID string, r dispatch.BatchResult) hostapi.DispatchBatchResult {
	out := hostapi.DispatchBatchResult{BotID: botID, BatchID: r.ID, State: r.State, Slots: make([]hostapi.DispatchBatchMember, len(r.Members))}
	for i, v := range r.Members {
		out.Slots[i] = hostapi.DispatchBatchMember{SlotNo: v.Slot, DispatchID: v.ID}
	}
	return out
}

// Check the client and target before entering the Home writer. The writer
// repeats the order CAS and admits the complete reservation set atomically.
func (m *botManager) startDispatchBatch(ctx context.Context, b *managedBot, c *AuthenticatedClient, cmd dispatch.Command, p hostapi.DispatchStartBatchRequest) (any, error) {
	s := b.engine.BotStore()
	if r, err := s.BatchOperation(ctx, cmd.OperationID, cmd.Actor, cmd.IntentDigest); !errors.Is(err, session.ErrNotFound) {
		return batchResult(b.id, r), err
	}
	binding, err := b.binding(ctx, c, p.BindingID)
	if err != nil {
		return nil, err
	}
	issuer, ok := b.currentIssuer()
	if !ok || binding.State != "active" || b.bindingReason(binding, issuer) != "" {
		return nil, session.ErrBotAuthority
	}
	cmd.BindingID = p.BindingID
	cmd.Slots = make([]dispatch.BatchSlot, len(p.Slots))
	var ref *engineReference
	external := false
	for i, v := range p.Slots {
		o, err := s.DispatchOrder(ctx, v.OrderID)
		if err != nil {
			return nil, err
		}
		if err = b.visibleDispatch(ctx, c, o); err != nil {
			return nil, err
		}
		if o.SpecVersion != 2 || o.BindingID != binding.ID || o.Digest != v.ExpectedDigest || o.Revision != v.ExpectedRevision {
			return nil, session.ErrBotConflict
		}
		if !dispatchPolicy(c, o.Spec) || o.Harness == dispatch.OMP && !p.External {
			return nil, session.ErrBotAuthority
		}
		external = external || o.Harness == dispatch.OMP
		if o.Activation != "managed" {
			if ref == nil {
				ref, err = m.daemon.workspaces.acquireReference(c, binding.WorkspaceID, binding.DBIncarnation, cmd.OperationID)
				if err != nil {
					return nil, err
				}
				defer ref.release()
			}
			if _, err = ref.entry.engine.ResolveCandidate(ctx, o.Spec); err != nil {
				return nil, hostapi.NewError(hostapi.CodePreconditionFailed, "candidate definition changed")
			}
			a, err := ref.entry.engine.DispatchAssessment(ctx, o.Spec)
			if err != nil || !a.Registered || a.ConfigDigest == "" || a.ConfigDigest != o.ConfigDigest || o.Harness == dispatch.Native && !a.Admissible {
				return nil, hostapi.NewError(hostapi.CodePreconditionFailed, "batch harness configuration changed")
			}
		}
		cmd.Slots[i] = dispatch.BatchSlot{Number: v.SlotNo, OrderID: v.OrderID, Revision: v.ExpectedRevision, Digest: v.ExpectedDigest}
	}
	if external != p.External {
		return nil, session.ErrInvalid
	}
	result, err := s.StartDispatchBatch(ctx, cmd)
	if err != nil {
		return nil, err
	}
	b.engine.WakeGoals()
	return batchResult(b.id, result), nil
}
