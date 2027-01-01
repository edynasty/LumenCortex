package daemon

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/dispatch"
	"github.com/edynasty/LumenCortex/internal/session"
)

func goalTarget(p any) (botID, goalID string) {
	switch r := p.(type) {
	case *hostapi.GoalBudgetUpdateRequestV2:
		return r.BotID, r.GoalID
	case *hostapi.GoalCreateRequestV2:
		return r.BotID, ""
	case *hostapi.GoalQuery:
		return r.BotID, r.GoalID
	case *hostapi.GoalCreateRequest:
		return r.BotID, ""
	case *hostapi.GoalListRequest:
		return r.BotID, ""
	case *hostapi.GoalControlRequest:
		return r.BotID, r.GoalID
	case *hostapi.GoalGetRequest:
		return r.BotID, r.GoalID
	case *hostapi.GoalPolicyRequest:
		return r.BotID, r.GoalID
	case *hostapi.GoalBudgetUpdateRequest:
		return r.BotID, r.GoalID
	case *hostapi.GoalHistoryRequest:
		return r.BotID, r.GoalID
	case *hostapi.GoalEffectResolveRequest:
		return r.BotID, r.GoalID
	default:
		return "", ""
	}
}

// These are intrinsic to the operation, including receipt replay. They cannot
// be dropped by omitting optional requiredCapabilities on a request.
func goalRequired(method string) []string {
	switch method {
	case hostapi.MethodGoalBudgetUpdateV2, hostapi.MethodGoalCreateV2, hostapi.MethodGoalCreateDelivery:
		return []string{hostapi.CapGoalAuthorize}
	case hostapi.MethodGoalCreate:
		return []string{hostapi.CapBotInteract, hostapi.CapBotMemoryRead}
	case hostapi.MethodGoalAuthorize, hostapi.MethodGoalResume:
		return []string{hostapi.CapBotInteract, hostapi.CapBotMemoryRead, hostapi.CapGoalManage, hostapi.CapGoalAuthorize}
	}
	return nil
}

// Commands have a body-free global receipt. Only live authorized queries may
// read a spec, private session ID, final answer or per-attempt evidence.
func (m *botManager) executeGoal(ctx context.Context, c *AuthenticatedClient, method hostapi.Method, p any, effect *GlobalEffect, required []string) (any, error) {
	botID, id := goalTarget(p)
	b, err := m.lookup(botID)
	if err != nil {
		return nil, err
	}
	if method.Kind == hostapi.KindCommand && method.Name != hostapi.MethodGoalCancel && method.Name != hostapi.MethodGoalPause {
		if err := m.daemon.workspaces.beginBotWork(); err != nil {
			return nil, err
		}
		defer m.daemon.workspaces.endBotWork()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.engine == nil || b.authority.ClientID != c.ClientID {
		return nil, session.ErrBotAuthority
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	check, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	b.reconcile(check, "", !m.daemon.clients.snapshotCurrent())
	cancel()
	if b.state != "ready" {
		return nil, session.ErrBotAuthority
	}
	if method.Kind == hostapi.KindCommand {
		required = slices.Concat(required, goalRequired(method.Name))
		unlock, err := c.Gate.HoldGeneration(ctx, method.Capability, ctx.Value(botGenerationKey{}).(uint64), required...)
		if err != nil {
			return nil, err
		}
		defer unlock()
	}
	s := b.engine.BotStore()
	if r, ok := p.(*hostapi.GoalListRequest); ok {
		return b.listGoals(ctx, c, r)
	}
	var g session.Goal
	if r, ok := p.(*hostapi.GoalBudgetUpdateRequestV2); ok {
		if effect == nil {
			return nil, session.ErrInvalid
		}
		op := session.NativeCommandID(effect.base, s.DBIncarnation())
		intent := effect.base.IntentDigest
		if previous, err := s.GoalBudgetUpdate(ctx, op, c.ClientID, intent); !errors.Is(err, session.ErrNotFound) {
			return hostapi.GoalResult(previous), err
		}
		if _, err := b.visibleGoal(ctx, c, id); err != nil {
			return nil, err
		}
		limits := func(l hostapi.BudgetCeiling) session.BudgetLimits {
			return session.BudgetLimits{CampaignLimits: session.CampaignLimits(l.Limits), MaxExtDispatches: l.MaxExtDispatches, MaxExtWallMS: l.MaxExtWallMS}
		}
		u := session.BudgetUpdate{BotID: botID, GoalID: id, Revision: r.ExpectedRevision, Digest: r.ExpectedDigest, RoutineID: r.RoutineID, RoutineDigest: r.RoutineDigest, GrantID: r.GrantID, GrantRevision: r.GrantRevision, RoutineRevision: r.RoutineRevision, Before: limits(r.Before), After: limits(r.After)}
		receipt, err := s.UpdateGoalBudgetV2(ctx, u, op, c.ClientID, intent)
		if err == nil {
			b.engine.WakeGoals()
		}
		return hostapi.GoalResult(receipt), err
	}
	if r, ok := p.(*hostapi.GoalCreateRequestV2); ok {
		if effect == nil {
			return nil, session.ErrInvalid
		}
		op := session.NativeCommandID(effect.base, s.DBIncarnation())
		intent := effect.base.IntentDigest
		delivery := method.Name == hostapi.MethodGoalCreateDelivery
		creation := s.GoalCreation
		if delivery {
			if r.Acceptance.Mode != "checks" {
				return nil, session.ErrInvalid
			}
			creation = s.DeliveryGoalCreation
		}
		if old, err := creation(ctx, op, c.ClientID, intent); !errors.Is(err, session.ErrNotFound) {
			return hostapi.GoalResult(old), err
		}
		target, err := b.binding(ctx, c, r.BindingID)
		if err != nil || target.AuthorityRevision != b.authority.Revision || target.State != "active" {
			return nil, session.ErrBotAuthority
		}
		ref, err := m.daemon.workspaces.acquireReference(c, target.WorkspaceID, target.DBIncarnation, op)
		if err != nil {
			return nil, err
		}
		defer ref.release()
		resolved, err := ref.entry.engine.ResolveCandidate(ctx, dispatch.Spec{SpecVersion: 2, Candidate: host.CandidateSpec(r.Acceptance), FinalSHA256: r.FinalSHA256})
		if err != nil {
			return nil, session.ErrInvalid
		}
		spec := session.GoalSpec{BotID: b.id, BindingID: r.BindingID, Mode: r.Mode, Objective: r.Objective, AuthorityRevision: b.authority.Revision, Limits: session.CampaignLimits(r.Limits), Acceptance: session.GoalAcceptance{FinalSHA256: r.FinalSHA256, Candidate: resolved.Candidate, Delivery: delivery}}
		receipt, err := s.CreateCandidateGoal(ctx, spec, op, c.ClientID, intent)
		return hostapi.GoalResult(receipt), err
	}
	if r, ok := p.(*hostapi.GoalCreateRequest); ok {
		spec := session.GoalSpec{BotID: b.id, BindingID: r.BindingID, Mode: r.Mode, Objective: r.Objective, AuthorityRevision: b.authority.Revision, Source: r.Source, EventType: r.EventType, Acceptance: session.GoalAcceptance{FinalSHA256: r.Acceptance.FinalSHA256, RequiredKeys: r.Acceptance.RequiredKeys, Verification: r.Acceptance.Verification, Delivery: r.Acceptance.Delivery}, Limits: session.CampaignLimits(r.Limits)}
		if spec.Mode == "watch" {
			spec.Incarnation = s.DBIncarnation()
		}
		if r.BindingID != "" {
			target, err := b.binding(ctx, c, r.BindingID)
			if err != nil {
				return nil, err
			}
			if target.AuthorityRevision != b.authority.Revision || target.State != "active" {
				return nil, session.ErrBotAuthority
			}
			if spec.Mode == "watch" {
				if !c.Gate.Permitted(hostapi.CapEventsHistory) {
					return nil, session.ErrBotAuthority
				}
				spec.Incarnation = target.DBIncarnation
			}
		}
		g, err = s.CreateGoal(ctx, spec)
		if err != nil {
			return nil, err
		}
		return goalResult(g), nil
	}
	g, err = b.visibleGoal(ctx, c, id)
	if err != nil {
		return nil, err
	}
	if g.AcceptanceVersion == 2 {
		switch method.Name {
		case hostapi.MethodGoalAuthorize, hostapi.MethodGoalResume:
			if effectiveIPCMinor(ctx) < 23 || g.Mode != "continuous" {
				return nil, session.ErrInvalidTransition
			}
		case hostapi.MethodGoalGet, hostapi.MethodSessionContinuousSet:
			return nil, session.ErrInvalidTransition
		}
	}
	if method.Kind == hostapi.KindQuery {
		return b.queryGoal(ctx, c, g, method.Name, p)
	}
	switch r := p.(type) {
	case *hostapi.GoalControlRequest:
		switch method.Name {
		case hostapi.MethodGoalAuthorize:
			if g.AcceptanceVersion == 2 {
				g, err = s.GoalControl(ctx, id, r.Revision, "authorize_delegated")
			} else {
				g, err = b.authorizeGoal(ctx, c, g, r.Revision)
			}
		case hostapi.MethodGoalPause:
			g, err = s.GoalControl(ctx, id, r.Revision, "pause")
		case hostapi.MethodGoalResume:
			action := "resume"
			if g.AcceptanceVersion == 2 {
				action = "resume_delegated"
			}
			g, err = s.GoalControl(ctx, id, r.Revision, action)
		case hostapi.MethodGoalCancel:
			g, err = s.GoalControl(ctx, id, r.Revision, "cancel")
		case hostapi.MethodGoalEffectInspect:
			g, err = s.InspectGoal(ctx, id, r.Revision)
		default:
			return nil, session.ErrInvalid
		}
	case *hostapi.GoalPolicyRequest:
		action := "disable"
		if r.Enabled {
			action = "enable"
		}
		g, err = s.GoalControl(ctx, id, r.Revision, action)
	case *hostapi.GoalBudgetUpdateRequest:
		g, err = s.IncreaseGoalBudget(ctx, id, r.Revision, session.CampaignLimits(r.Limits))
	case *hostapi.GoalEffectResolveRequest:
		g, err = s.ResolveGoalEffect(ctx, id, r.Revision, session.GoalEffect{AttemptID: r.AttemptID, ExecutionID: r.ExecutionID, Resolution: r.Resolution})
	default:
		return nil, session.ErrInvalid
	}
	if err != nil {
		return nil, err
	}
	if g.Desired != "active" || !g.Enabled {
		b.stopGoalDispatches(g.ID)
	}
	if g.Desired != "active" && g.ActiveAttempt != "" && b.active != nil && b.active.id == g.ActiveAttempt && b.active.goalID == g.ID {
		b.cancel("")
	}
	b.engine.WakeGoals()
	return goalResult(g), nil
}

func goalAcceptanceV1(a session.GoalAcceptance) hostapi.GoalAcceptance {
	return hostapi.GoalAcceptance{FinalSHA256: a.FinalSHA256, RequiredKeys: a.RequiredKeys, Verification: a.Verification, Delivery: a.Delivery}
}

func goalResult(g session.Goal) hostapi.GoalResult {
	return hostapi.GoalResult{BotID: g.BotID, GoalID: g.ID, Revision: g.Revision, State: g.State}
}

func (b *managedBot) visibleGoal(ctx context.Context, c *AuthenticatedClient, id string) (session.Goal, error) {
	g, err := b.engine.BotStore().Goal(ctx, id)
	if err != nil {
		return session.Goal{}, err
	}
	if g.BotID != b.id || g.AuthorityRevision != b.authority.Revision || g.Reason == "session_fenced" {
		return session.Goal{}, session.ErrNotFound
	}
	if g.BindingID != "" {
		if _, err := b.binding(ctx, c, g.BindingID); err != nil {
			return session.Goal{}, err
		}
	}
	if err := b.engine.HostSessionAccess(ctx, g.ControlSessionID); err != nil {
		return session.Goal{}, err
	}
	return g, nil
}
func goalPageLimit(n int) int {
	if n == 0 {
		return 50
	}
	return n
}
func (b *managedBot) listGoals(ctx context.Context, c *AuthenticatedClient, r *hostapi.GoalListRequest) (hostapi.GoalListView, error) {
	out := hostapi.GoalListView{Goals: []hostapi.GoalResult{}}
	limit := goalPageLimit(r.Limit)
	ids, err := b.engine.BotStore().GoalIDs(ctx, r.After, limit)
	if err != nil {
		return out, err
	}
	for _, id := range ids {
		g, err := b.visibleGoal(ctx, c, id)
		if errors.Is(err, session.ErrNotFound) || errors.Is(err, session.ErrFenced) {
			continue
		}
		if err != nil {
			return out, err
		}
		out.Goals = append(out.Goals, goalResult(g))
	}
	if len(ids) == limit {
		out.Next = ids[len(ids)-1]
	}
	return out, nil
}
func (b *managedBot) queryGoal(ctx context.Context, c *AuthenticatedClient, g session.Goal, method string, p any) (any, error) {
	s := b.engine.BotStore()
	switch method {
	case hostapi.MethodGoalGet, hostapi.MethodGoalBudgetGet, hostapi.MethodGoalGetV2, hostapi.MethodGoalBudgetGetV2:
		budget := hostapi.GoalBudgetView{Limits: hostapi.CampaignLimits(g.Limits), Attempts: g.Budget.Attempts, Requests: g.Budget.Requests, Tools: g.Budget.Tools, ActiveMS: g.Budget.ActiveMS, UnknownRequests: g.Budget.UnknownRequests, UnknownMS: g.Budget.UnknownMS}
		if method == hostapi.MethodGoalGetV2 || method == hostapi.MethodGoalBudgetGetV2 {
			av, err := s.AvailableBudget(ctx, g)
			if err != nil {
				return nil, err
			}
			budget.ReservedRequests, budget.ReservedTools, budget.ReservedMS = av.Reserved.Requests, av.Reserved.Tools, av.Reserved.ActiveMS
		} else if g.ActiveAttempt != "" {
			a, err := s.GoalAttempt(ctx, g.ActiveAttempt)
			if err != nil {
				return nil, err
			}
			budget.ReservedRequests = a.RequestLimit
			budget.ReservedTools = a.ToolLimit
			budget.ReservedMS = a.DeadlineMS - a.StartedMS
		} else if g.State == "waiting_dispatch" || g.State == "paused" || g.State == "cancelled" {
			held, err := s.DispatchReservation(ctx, g)
			if err != nil {
				return nil, err
			}
			budget.ReservedRequests, budget.ReservedTools, budget.ReservedMS = held.Requests, held.Tools, held.ActiveMS
		}
		if method == hostapi.MethodGoalBudgetGetV2 {
			return hostapi.GoalBudgetViewV2(budget), nil
		}
		if method == hostapi.MethodGoalGetV2 {
			return hostapi.GoalViewV2{BotID: b.id, GoalID: g.ID, BindingID: g.BindingID, State: g.State, Reason: g.Reason, Revision: g.Revision, SpecDigest: g.Digest, AcceptanceVersion: g.AcceptanceVersion, Budget: hostapi.GoalBudgetViewV2(budget)}, nil
		}
		if method == hostapi.MethodGoalBudgetGet {
			return budget, nil
		}
		v := hostapi.GoalView{BotID: g.BotID, GoalID: g.ID, BindingID: g.BindingID, ControlSessionID: g.ControlSessionID, Mode: g.Mode, Objective: g.Objective, Source: g.Source, EventType: g.EventType, State: g.State, Desired: g.Desired, Reason: g.Reason, EpisodeID: g.EpisodeID, ActiveAttempt: g.ActiveAttempt, SpecDigest: g.Digest, Revision: g.Revision, Fence: g.Fence, PolicyRevision: g.PolicyRevision, Enabled: g.Enabled, Acceptance: goalAcceptanceV1(g.Acceptance), Budget: budget}
		if g.State == "completed" && c.Gate.Permitted(hostapi.CapBotMemoryRead) && c.Gate.Permitted(hostapi.CapBotInteract) {
			if g.BindingID != "" {
				binding, err := b.binding(ctx, c, g.BindingID)
				if err != nil || binding.State != "active" {
					return v, nil
				}
			}
			row, err := s.Get(ctx, g.ControlSessionID)
			if err != nil {
				return nil, err
			}
			last, err := s.GoalHistory(ctx, g.ID, g.Fence-1, 1)
			if err != nil {
				return nil, err
			}
			if len(last) == 1 && last[0].Reason == "accepted" && last[0].RunID == row.CurrentRunID && last[0].Epoch == row.RunEpoch && row.Final != nil {
				v.Final = *row.Final
			}
		}
		return v, nil
	case hostapi.MethodSessionContinuousGet:
		return hostapi.GoalPolicyView{SessionID: g.ControlSessionID, Enabled: g.Enabled, Revision: g.PolicyRevision}, nil
	case hostapi.MethodGoalAttempts, hostapi.MethodGoalEvidence, hostapi.MethodGoalDecisions:
		r := p.(*hostapi.GoalHistoryRequest)
		limit := goalPageLimit(r.Limit)
		rows, err := s.GoalHistory(ctx, g.ID, r.After, limit)
		if err != nil {
			return nil, err
		}
		out := hostapi.GoalHistoryView{Attempts: make([]hostapi.GoalAttemptView, 0, len(rows))}
		for _, h := range rows {
			out.Attempts = append(out.Attempts, hostapi.GoalAttemptView(h))
		}
		if len(rows) == limit {
			out.Next = rows[len(rows)-1].Fence
		}
		return out, nil
	case hostapi.MethodGoalEffects:
		rows, err := s.GoalEffects(ctx, g.ID)
		if err != nil {
			return nil, err
		}
		out := hostapi.GoalEffectsView{Effects: make([]hostapi.GoalEffectView, 0, len(rows))}
		for _, e := range rows {
			out.Effects = append(out.Effects, hostapi.GoalEffectView(e))
		}
		return out, nil
	default:
		return nil, session.ErrInvalid
	}
}
