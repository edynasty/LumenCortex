package daemon

import (
	"context"
	"errors"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/dispatch"
	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/session"
)

func publicationMethod(name string) bool {
	switch name {
	case hostapi.MethodDispatchMerge, hostapi.MethodDispatchMerges, hostapi.MethodDispatchCancelMerge, hostapi.MethodDispatchResolveMerge:
		return true
	}
	return false
}

func publicationView(bot string, m dispatch.Merge) hostapi.DispatchMergeView {
	return hostapi.DispatchMergeView{BotID: bot, GoalID: m.GoalID, DispatchID: m.DispatchID, MergeID: m.ID, SourceCommit: m.SourceCommit, TargetRef: m.TargetRef, ExpectedOldOID: m.ExpectedOldOID, CandidateOID: m.CandidateOID, CandidateTree: m.CandidateTree, State: m.State, Reason: m.Reason, EvidenceDigest: m.EvidenceDigest, Fence: m.Fence, Revision: m.Revision, VerifyMS: m.VerifyMS, ExpiryMS: m.DeadlineMS}
}

// A publication approval is a distinct durable operation. It is not derived
// from the current validity window of the Worker grant or the global receipt.
func (b *managedBot) executePublication(ctx context.Context, c *AuthenticatedClient, action string, request any, effect *GlobalEffect) (any, error) {
	s := b.engine.BotStore()
	if q, ok := request.(*hostapi.MergeQuery); ok {
		return b.publications(ctx, c, *q)
	}
	if effect == nil {
		return nil, session.ErrInvalid
	}
	cmd := dispatch.MergeCommand{BotID: b.id, AuthorityRevision: b.authority.Revision, Actor: c.ClientID, Action: action, OperationID: session.NativeCommandID(effect.base, s.DBIncarnation()), IntentDigest: effect.base.IntentDigest}
	if m, err := s.MergeOperation(ctx, cmd.OperationID, cmd.Actor, cmd.IntentDigest, action); !errors.Is(err, session.ErrNotFound) {
		return publicationView(b.id, m), err
	}
	var result dispatch.Merge
	save := func(decision dispatch.MergeCommand) error {
		var err error
		result, err = s.MergeCommand(ctx, decision)
		if err == nil {
			b.engine.WakeGoals()
		}
		return err
	}
	var err error
	switch r := request.(type) {
	case *hostapi.DispatchMergeRequest:
		cmd.GoalID, cmd.DispatchID, cmd.SourceCommit, cmd.TargetRef, cmd.ExpectedOldOID = r.GoalID, r.DispatchID, r.SourceCommit, r.TargetRef, r.ExpectedOldOID
		cmd.ExpectedRevision, cmd.VerifyMS, cmd.ExpiryMS = r.ExpectedRevision, r.VerifyMS, r.ExpiryMS
		j, err := s.Dispatch(ctx, r.DispatchID)
		if err != nil {
			return nil, err
		}
		if err = b.visibleDispatch(ctx, c, j.Order); err != nil {
			return nil, err
		}
		if !dispatchPolicy(c, j.Order.Spec) {
			return nil, session.ErrBotAuthority
		}
		ref, err := b.publicationTarget(ctx, c, j.Order, cmd.OperationID, false)
		if err != nil {
			return nil, err
		}
		defer ref.release()
		err = ref.entry.engine.WithDeliveryApproval(ctx, j, cmd, func() error {
			select {
			case <-ref.revoked:
				return session.ErrBotAuthority
			default:
			}
			return save(cmd)
		})
		if errors.Is(err, session.ErrFenced) {
			if lost := s.WithdrawPublicationSource(ctx, cmd); lost != nil {
				return nil, lost
			}
			return nil, session.ErrBotConflict
		}
		return publicationView(b.id, result), publicationError(err)
	case *hostapi.MergeDecision:
		// Control is allowed to stop work even if the project is no longer open.
		cmd.GoalID, cmd.DispatchID, cmd.MergeID, cmd.SourceCommit = r.GoalID, r.DispatchID, r.MergeID, r.SourceCommit
		cmd.ExpectedRevision, cmd.ExpectedFence = r.ExpectedRevision, r.ExpectedFence
		err = save(cmd)
	case *hostapi.MergeResolution:
		cmd.GoalID, cmd.MergeID, cmd.ActualOID, cmd.ExpectedFence, cmd.EvidenceDigest = r.GoalID, r.MergeID, r.ActualOID, r.ExpectedFence, r.EvidenceDigest
		m, err := s.Merge(ctx, r.MergeID)
		if err != nil {
			return nil, err
		}
		if m.GoalID != cmd.GoalID {
			return nil, session.ErrNotFound
		}
		ref, err := b.publicationTarget(ctx, c, m.Job.Order, cmd.OperationID, true)
		if err != nil {
			return nil, err
		}
		defer ref.release()
		err = ref.entry.engine.WithMergeResolution(ctx, m, cmd, save)
		return publicationView(b.id, result), publicationError(err)
	default:
		return nil, session.ErrInvalid
	}
	return publicationView(b.id, result), err
}

func publicationError(err error) error {
	if errors.Is(err, repository.ErrDeliveryBusy) {
		return session.ErrBotBusy
	}
	return err
}

func (b *managedBot) publicationTarget(ctx context.Context, c *AuthenticatedClient, o dispatch.Order, op string, reconcile bool) (*engineReference, error) {
	binding, err := b.binding(ctx, c, o.BindingID)
	if err != nil {
		return nil, err
	}
	issuer, ok := b.currentIssuer()
	if !ok || o.BotID != b.id || issuer.ClientID != c.ClientID || !reconcile && (o.Issuer != c.ClientID || binding.ScopeGeneration != o.ScopeGeneration) || binding.State != "active" || binding.WorkspaceID != o.WorkspaceID || binding.DBIncarnation != o.Incarnation || b.bindingReason(binding, issuer) != "" {
		return nil, session.ErrBotAuthority
	}
	return b.manager.daemon.workspaces.acquireReference(c, o.WorkspaceID, o.Incarnation, op)
}

func (b *managedBot) publications(ctx context.Context, c *AuthenticatedClient, q hostapi.MergeQuery) (hostapi.MergePage, error) {
	page := hostapi.MergePage{Items: []hostapi.DispatchMergeView{}}
	g, err := b.visibleGoal(ctx, c, q.GoalID)
	if err != nil {
		return page, err
	}
	if g.AcceptanceVersion != 2 || !g.Acceptance.Delivery {
		return page, session.ErrNotFound
	}
	limit := goalPageLimit(q.Limit)
	s := b.engine.BotStore()
	rows, err := s.Merges(ctx, q.GoalID, q.Cursor, limit+1)
	if err != nil {
		return page, err
	}
	if len(rows) > limit {
		rows = rows[:limit]
		page.NextCursor = rows[limit-1].ID
		if page.NextCursor == "" {
			page.NextCursor = "pending"
		}
	}
	for _, m := range rows {
		// A superseded decision never silently authorizes a replacement base.
		// Present the actual managed head for the next explicit approval.
		if m.State == "pending" {
			j, err := s.Dispatch(ctx, m.DispatchID)
			if err != nil {
				return page, err
			}
			ref, err := b.publicationTarget(ctx, c, j.Order, m.DispatchID, false)
			if err != nil {
				return page, err
			}
			head, err := ref.entry.engine.DeliveryHead(ctx, m.GoalID, nil)
			ref.release()
			if err != nil {
				return page, publicationError(err)
			}
			m.ExpectedOldOID = head
		}
		page.Items = append(page.Items, publicationView(b.id, m))
	}
	return page, nil
}
