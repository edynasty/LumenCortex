package daemon

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/dispatch"
	"github.com/edynasty/LumenCortex/internal/session"
)

func dispatchBotID(req any) string {
	switch p := req.(type) {
	case *hostapi.RosterSeatAppointRequest:
		return p.BotID
	case *hostapi.SeatCAS:
		return p.BotID
	case *hostapi.SeatQuery:
		return p.BotID
	case *hostapi.DispatchStartBatchRequest:
		return p.BotID
	case *hostapi.PrepareEnvelopeRequest:
		return p.BotID
	case *hostapi.EnvelopeCAS:
		return p.BotID
	case *hostapi.EnvelopeQuery:
		return p.BotID
	case *hostapi.DispatchMergeRequest:
		return p.BotID
	case *hostapi.MergeQuery:
		return p.BotID
	case *hostapi.MergeDecision:
		return p.BotID
	case *hostapi.MergeResolution:
		return p.BotID
	case *hostapi.DispatchPageRequest:
		return p.BotID
	case *hostapi.DispatchGetRequest:
		return p.BotID
	case *hostapi.DispatchHarnessRequest:
		return p.BotID
	case *hostapi.PrepareOrderRequestV2:
		return p.BotID
	case *hostapi.OrderQueryV2:
		return p.BotID
	case *hostapi.OrderCASV2:
		return p.BotID
	case *hostapi.DispatchQueryV2:
		return p.BotID
	case *hostapi.WorkOrderRequest:
		return p.BotID
	case *hostapi.PrepareOrderRequest:
		return p.BotID
	case *hostapi.OrderDecisionRequest:
		return p.BotID
	case *hostapi.DispatchInstructionRequest:
		return p.BotID
	case *hostapi.DispatchStartRequest:
		return p.BotID
	case *hostapi.DispatchSteerRequest:
		return p.BotID
	case *hostapi.DispatchStopRequest:
		return p.BotID
	case *hostapi.DispatchPermissionRequest:
		return p.BotID
	}
	return ""
}

func (m *botManager) executeDispatch(ctx context.Context, c *AuthenticatedClient, method hostapi.Method, p any, effect *GlobalEffect, required []string) (any, error) {
	b, err := m.lookup(dispatchBotID(p))
	if err != nil {
		return nil, err
	}
	name := method.Name
	if method.Kind == hostapi.KindCommand && name != hostapi.MethodDelegationRevoke && name != hostapi.MethodDispatchCancel && name != hostapi.MethodDispatchRevoke && name != hostapi.MethodDispatchRevokeV2 && name != hostapi.MethodDispatchCancelMerge && name != hostapi.MethodDispatchResolveMerge {
		if err := m.daemon.workspaces.beginBotWork(); err != nil {
			return nil, err
		}
		defer m.daemon.workspaces.endBotWork()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.engine == nil || b.authority.ClientID != c.ClientID || b.state != "ready" {
		return nil, session.ErrBotAuthority
	}
	issuer, ok := b.currentIssuer()
	if !ok || !m.daemon.clients.snapshotCurrent() || !b.sameProfile() {
		return nil, session.ErrBotAuthority
	}
	caps := slices.Concat(required, hostapi.DispatchRequired(name))
	external := false
	switch q := p.(type) {
	case *hostapi.DispatchStartBatchRequest:
		external = q.External
	case *hostapi.PrepareEnvelopeRequest:
		external = q.Spec.ExternalFallback
	case *hostapi.EnvelopeCAS:
		external = q.External && name == hostapi.MethodDelegationAuthorize
	}
	if external {
		caps = append(caps, hostapi.CapDispatchExternal, hostapi.CapExternalHarness, hostapi.CapDaemonDetach)
	}
	for _, cap := range append(caps, method.Capability) {
		if !slices.Contains(issuer.Grants, cap) {
			return nil, session.ErrBotAuthority
		}
	}
	release, err := c.Gate.HoldGeneration(ctx, method.Capability, ctx.Value(botGenerationKey{}).(uint64), caps...)
	if err != nil {
		return nil, err
	}
	defer release()
	s := b.engine.BotStore()
	if hostapi.IsRosterMethod(name) {
		return b.handleRoster(ctx, c, name, p, effect)
	}
	if strings.HasPrefix(name, "bot.delegation.") {
		return b.handleEnvelope(ctx, c, method, p, effect, caps, release)
	}
	if publicationMethod(name) {
		return b.executePublication(ctx, c, name, p, effect)
	}
	switch r := p.(type) {
	case *hostapi.DispatchPageRequest:
		if name == hostapi.MethodBotWorkspaceList {
			return b.workspacePage(ctx, c, *r)
		}
		jobs, err := s.DispatchList(ctx, r.Cursor, r.Limit+1)
		if err != nil {
			return nil, err
		}
		page := hostapi.DispatchListView{Items: []hostapi.DispatchView{}}
		if len(jobs) > r.Limit {
			jobs = jobs[:r.Limit]
			page.NextCursor = jobs[len(jobs)-1].ID
		}
		for _, j := range jobs {
			if err := b.visibleDispatch(ctx, c, j.Order); errors.Is(err, session.ErrNotFound) || errors.Is(err, session.ErrFenced) {
				continue
			} else if err != nil {
				return nil, err
			}
			page.Items = append(page.Items, b.dispatchView(c, j))
		}
		return page, nil
	case *hostapi.OrderQueryV2:
		o, err := s.DispatchOrder(ctx, r.OrderID)
		if err != nil {
			return nil, err
		}
		if err = b.visibleDispatch(ctx, c, o); err != nil {
			return nil, err
		}
		if o.SpecVersion != 2 || o.Candidate == nil || o.State == "revoked" || o.Objective == "" || o.Digest != dispatch.OrderDigest(o) {
			return nil, session.ErrFenced
		}
		binding, err := b.binding(ctx, c, o.BindingID)
		if err != nil || binding.State != "active" || binding.WorkspaceID != o.WorkspaceID || binding.DBIncarnation != o.Incarnation || binding.ScopeGeneration != o.ScopeGeneration {
			return nil, session.ErrBotAuthority
		}
		return hostapi.WorkOrderV2{BotID: b.id, OrderID: o.ID, State: o.State, Digest: o.Digest, Revision: o.Revision, ConfigDigest: o.ConfigDigest, WorkspaceID: o.WorkspaceID, Incarnation: o.Incarnation, GrantRevision: o.GrantRevision, Spec: host.WorkOrderViewV2(o.Spec),
			BaselineAcceptance: (*hostapi.BaselineAcceptance)(o.BaselineReview()), NoBusinessAcceptanceCriterion: o.NoBusinessAcceptanceCriterion()}, nil
	case *hostapi.DispatchQueryV2:
		j, err := s.Dispatch(ctx, r.DispatchID)
		if err != nil {
			return nil, err
		}
		if err = b.visibleDispatch(ctx, c, j.Order); err != nil {
			return nil, err
		}
		if j.Order.SpecVersion != 2 || j.Evidence == nil {
			return nil, session.ErrNotFound
		}
		return candidateEvidence(*j.Evidence), nil
	case *hostapi.WorkOrderRequest:
		return b.orderPage(ctx, c, *r)
	case *hostapi.DispatchHarnessRequest:
		return b.harnessView(ctx, c, *r, name == hostapi.MethodDispatchProbe)
	case *hostapi.DispatchGetRequest:
		j, err := s.Dispatch(ctx, r.DispatchID)
		if err != nil {
			return nil, err
		}
		if err := b.visibleDispatch(ctx, c, j.Order); err != nil {
			return nil, err
		}
		switch name {
		case hostapi.MethodDispatchGet:
			return b.dispatchView(c, j), nil
		case hostapi.MethodDispatchEvidence:
			if j.Evidence == nil {
				return nil, session.ErrNotFound
			}
			return evidenceView(*j.Evidence), nil
		case hostapi.MethodDispatchEffects:
			v := hostapi.DispatchEffectsView{DispatchID: j.ID, State: j.State, Reason: j.Reason}
			if j.Reason == "owner_abandoned" {
				v.Resolution = "abandon"
			} else {
				v.RequiresReview = j.State == "reconciling" || j.State == "blocked" && (j.Evidence == nil || !j.Evidence.CleanupConfirmed || !j.Evidence.UsageKnown)
			}
			return v, nil
		case hostapi.MethodDispatchHistory:
			history, err := s.DispatchHistory(ctx, j.ID)
			if err != nil {
				return nil, err
			}
			out := hostapi.DispatchHistoryView{Events: make([]hostapi.DispatchEvent, len(history))}
			for i, e := range history {
				out.Events[i] = hostapi.DispatchEvent(e)
			}
			return out, nil
		}
	case *hostapi.DispatchPermissionRequest:
		w := b.dispatches[r.DispatchID]
		if w == nil || w.job.Order.Harness != dispatch.OMP || w.client == nil || w.client.ClientID != c.ClientID {
			return nil, session.ErrNotFound
		}
		if err := w.answer(ctx, *r); err != nil {
			return nil, err
		}
		return hostapi.DispatchResult{BotID: b.id, DispatchID: r.DispatchID, State: "answered", Harness: dispatch.OMP}, nil
	}
	if effect == nil {
		return nil, session.ErrInvalid
	}
	cmd := dispatch.Command{Action: strings.TrimPrefix(name, "bot.dispatch."), BotID: b.id, Actor: c.ClientID, AuthorityRevision: b.authority.Revision, OperationID: session.NativeCommandID(effect.base, s.DBIncarnation()), IntentDigest: effect.base.IntentDigest}
	if req, ok := p.(*hostapi.DispatchStartBatchRequest); ok {
		return m.startDispatchBatch(ctx, b, c, cmd, *req)
	}
	if strings.HasSuffix(name, "V2") {
		cmd.ContractMinor = 21
		cmd.Action = strings.TrimSuffix(cmd.Action, "V2")
		if old, err := s.CandidateOperation(ctx, cmd.OperationID, cmd.Actor, cmd.IntentDigest, cmd.Action); !errors.Is(err, session.ErrNotFound) {
			return candidateResult(b.id, cmd.Action, old), err
		}
	}
	var spec dispatch.Spec
	var prepareGoal session.Goal
	switch r := p.(type) {
	case *hostapi.PrepareOrderRequestV2:
		cmd.Spec = dispatch.CanonicalSpec(host.DispatchSpecV2(r.Spec))
		prepareGoal, err = b.visibleGoal(ctx, c, cmd.Spec.GoalID)
		if err != nil {
			return nil, err
		}
		cmd.Spec.Delivery = prepareGoal.Acceptance.Delivery
		spec = cmd.Spec
	case *hostapi.OrderCASV2:
		cmd.OrderID, cmd.Digest, cmd.Revision = r.OrderID, r.ExpectedDigest, r.ExpectedRevision
	case *hostapi.PrepareOrderRequest:
		cmd.Spec = host.DispatchSpec(r.Spec)
		spec = cmd.Spec
		if _, err := b.visibleGoal(ctx, c, spec.GoalID); err != nil {
			return nil, err
		}
	case *hostapi.OrderDecisionRequest:
		cmd.OrderID, cmd.Digest, cmd.Revision = r.OrderID, r.ExpectedDigest, r.ExpectedOrderRevision
	case *hostapi.DispatchStartRequest:
		cmd.OrderID, cmd.BindingID, cmd.Harness, cmd.Revision = r.WorkOrderRef, r.BindingID, r.Harness, r.ExpectedOrderRevision
	case *hostapi.DispatchInstructionRequest:
		cmd.DispatchID, cmd.Revision, cmd.Instruction = r.DispatchID, r.ExpectedControlRevision, r.Instruction
	case *hostapi.DispatchSteerRequest:
		cmd.DispatchID, cmd.Revision, cmd.InstructionID = r.DispatchID, r.ExpectedControlRevision, r.InstructionRef
	case *hostapi.DispatchStopRequest:
		cmd.DispatchID, cmd.Revision, cmd.Reason = r.DispatchID, r.ExpectedControlRevision, r.Reason
		if name == hostapi.MethodDispatchEffectResolve {
			cmd.Action = "resolve"
		}
	default:
		return nil, session.ErrInvalid
	}
	var grantID string
	if cmd.OrderID != "" {
		o, err := s.DispatchOrder(ctx, cmd.OrderID)
		if err != nil {
			return nil, err
		}
		if err := b.visibleDispatch(ctx, c, o); err != nil {
			return nil, err
		}
		if (cmd.ContractMinor == 21) != (o.SpecVersion == 2) {
			return nil, session.ErrBotConflict
		}
		spec, grantID = o.Spec, o.GrantID
		if o.State != "consumed" && cmd.Action != "revoke" {
			cmd.ConfigDigest = o.ConfigDigest
		}
	} else if cmd.DispatchID != "" {
		j, err := s.Dispatch(ctx, cmd.DispatchID)
		if err != nil {
			return nil, err
		}
		if err := b.visibleDispatch(ctx, c, j.Order); err != nil {
			return nil, err
		}
		if j.Order.Harness != dispatch.Native && (cmd.Action == "steer" || cmd.Action == "instruction") {
			return nil, hostapi.NewError(hostapi.CodeNotSupported, "this harness does not support steering")
		}
	}
	if spec.Harness != "" && cmd.Action != "revoke" {
		if !dispatchPolicy(c, spec) {
			return nil, session.ErrBotAuthority
		}
		if spec.Harness == dispatch.OMP {
			for _, cap := range executionCaps(true) {
				if !c.Gate.Permitted(cap) || !slices.Contains(issuer.Grants, cap) {
					return nil, session.ErrBotAuthority
				}
			}
		}
		if cmd.Action == "prepareOrder" || cmd.ConfigDigest != "" {
			binding, err := b.binding(ctx, c, spec.BindingID)
			if err != nil {
				return nil, err
			}
			if binding.State != "active" || b.bindingReason(binding, issuer) != "" {
				return nil, session.ErrBotAuthority
			}
			// Freezing and reviewing a contract never cold-opens a project.
			// Managed activation applies only after an explicit grant.
			if cmd.Action != "start" || spec.Activation != "managed" {
				ref, err := m.daemon.workspaces.acquireReference(c, binding.WorkspaceID, binding.DBIncarnation, cmd.OperationID)
				if err != nil {
					return nil, err
				}
				defer ref.release()
				if cmd.ContractMinor == 21 {
					if spec.Delivery && cmd.Action == "prepareOrder" {
						initial := prepareGoal.Acceptance.Candidate
						if initial == nil || prepareGoal.BindingID != binding.ID || spec.Candidate == nil || spec.Candidate.TargetBranch != initial.TargetBranch {
							return nil, session.ErrBotConflict
						}
						head, err := ref.entry.engine.DeliveryHead(ctx, spec.GoalID, initial)
						if err != nil || head != spec.Candidate.BaseOID {
							return nil, session.ErrBotConflict
						}
					}
					resolved, err := ref.entry.engine.ResolveCandidate(ctx, spec)
					if err != nil {
						return nil, hostapi.NewError(hostapi.CodePreconditionFailed, "candidate definition changed")
					}
					if cmd.Action == "prepareOrder" {
						cmd.Spec = resolved
						spec = resolved
					}
				}
				a, err := ref.entry.engine.DispatchAssessment(ctx, spec)
				if err != nil || !a.Registered || a.ConfigDigest == "" || spec.Harness == dispatch.Native && !a.Admissible {
					return nil, hostapi.NewError(hostapi.CodePreconditionFailed, "harness is not configured for this contract")
				}
				if cmd.ConfigDigest != "" && cmd.ConfigDigest != a.ConfigDigest {
					return nil, session.ErrBotConflict
				}
				cmd.ConfigDigest = a.ConfigDigest
				if cmd.Action == "prepareOrder" && spec.Candidate != nil && len(spec.Candidate.AcceptanceChecks) != 0 {
					goal := prepareGoal
					predicate := goal.Acceptance.Candidate
					if spec.Delivery {
						// Only the managed base advances. No client may substitute a
						// branch, criterion or pre-passing opt-in on the next order.
						current := *predicate
						current.BaseOID = spec.Candidate.BaseOID
						predicate = &current
					}
					if !spec.Candidate.MatchesGoal(predicate) || goal.BindingID != "" && goal.BindingID != binding.ID {
						return nil, session.ErrBotConflict
					}
					baseline, err := s.CachedBaselineAcceptance(ctx, cmd, binding)
					if err != nil {
						return nil, err
					}
					if baseline == nil {
						generation, changed, err := c.Gate.CaptureWatch(method.Capability)
						if err != nil || generation != ctx.Value(botGenerationKey{}).(uint64) {
							return nil, session.ErrBotAuthority
						}
						// Hold only the workspace lifetime across untrusted commands. Re-admit
						// the Home write under the original authority and binding afterward.
						release()
						baseline = b.observeBaseline(ctx, ref, changed, spec)
						commit, err := c.Gate.HoldGeneration(ctx, method.Capability, generation, caps...)
						if err != nil {
							return nil, err
						}
						defer commit()
						if b.engine == nil || b.engine.BotStore() != s || b.state != "ready" || b.authority.ClientID != c.ClientID || b.authority.Revision != cmd.AuthorityRevision {
							return nil, session.ErrBotAuthority
						}
						current, ok := b.currentIssuer()
						if !ok || !m.daemon.clients.snapshotCurrent() || !b.sameProfile() || !slices.Equal(current.Grants, issuer.Grants) {
							return nil, session.ErrBotAuthority
						}
						now, err := b.binding(ctx, c, binding.ID)
						if err != nil || now.State != "active" || b.bindingReason(now, current) != "" || now.WorkspaceID != binding.WorkspaceID || now.DBIncarnation != binding.DBIncarnation || now.ScopeGeneration != binding.ScopeGeneration {
							return nil, session.ErrBotAuthority
						}
						select {
						case <-ref.revoked:
							return nil, session.ErrBotAuthority
						default:
						}
						if _, err := b.visibleGoal(ctx, c, spec.GoalID); err != nil {
							return nil, err
						}
					}
					cmd.Spec.BaselineAcceptance = baseline
				}
			}
		}
	}
	result, err := s.DispatchCommand(ctx, cmd)
	if err != nil {
		return nil, err
	}
	if cmd.Action == "revoke" {
		for _, w := range b.dispatches {
			if w.job.Order.GrantID == grantID {
				w.cancel()
			}
		}
	}
	if w := b.dispatches[cmd.DispatchID]; w != nil {
		if cmd.Action == "cancel" {
			w.cancel()
		} else if cmd.Action == "steer" {
			select {
			case w.control <- struct{}{}:
			default:
			}
		}
	}
	b.engine.WakeGoals()
	if cmd.ContractMinor == 21 {
		return candidateResult(b.id, cmd.Action, result), nil
	}
	return dispatchResult(b.id, result), nil
}

// observeBaseline is advisory and cannot spend the order's verification budget.
// Bound it like the harness probe, leaving time for the durable Prepare receipt.
// Called and returned with b.mu held; no Home state is used while unlocked.
func (b *managedBot) observeBaseline(ctx context.Context, ref *engineReference, changed <-chan struct{}, spec dispatch.Spec) *dispatch.BaselineAcceptance {
	b.mu.Unlock()
	defer b.mu.Lock()
	until := time.UnixMilli(spec.Limits.DeadlineMS)
	if d, ok := ctx.Deadline(); ok && d.Before(until) {
		until = d
	}
	probe, cancel := context.WithTimeout(ctx, min(15*time.Second, time.Until(until)/2))
	defer cancel()
	go func() {
		select {
		case <-ref.revoked:
		case <-changed:
		case <-probe.Done():
			return
		}
		cancel()
	}()
	return ref.entry.engine.DetermineBaselineAcceptance(probe, spec.Candidate)
}

func candidateResult(id, action string, r dispatch.Receipt) any {
	if action == "start" {
		return hostapi.DispatchReceiptV2(dispatchResult(id, r))
	}
	return hostapi.OrderReceiptV2{BotID: id, OrderID: r.OrderID, Revision: r.Revision, Digest: r.Digest, State: r.State,
		BaselineStatus: r.BaselineStatus, NoBusinessAcceptanceCriterion: r.NoBusinessAcceptanceCriterion}
}
func dispatchResult(botID string, r dispatch.Receipt) hostapi.DispatchResult {
	return hostapi.DispatchResult{BotID: botID, OrderID: r.OrderID, DispatchID: r.DispatchID, InstructionID: r.InstructionID, State: r.State, Harness: r.Harness, Digest: r.Digest, Revision: r.Revision, ControlRevision: r.ControlRevision}
}

func (b *managedBot) visibleDispatch(ctx context.Context, c *AuthenticatedClient, o dispatch.Order) error {
	if o.BotID != b.id || o.AuthorityRevision != b.authority.Revision || o.Issuer != c.ClientID {
		return session.ErrNotFound
	}
	if _, err := b.binding(ctx, c, o.BindingID); err != nil {
		return err
	}
	_, err := b.visibleGoal(ctx, c, o.GoalID)
	return err
}

func (b *managedBot) harnessView(ctx context.Context, c *AuthenticatedClient, p hostapi.DispatchHarnessRequest, probe bool) (any, error) {
	binding, err := b.binding(ctx, c, p.BindingID)
	if err != nil {
		return nil, err
	}
	issuer, ok := b.currentIssuer()
	if !ok || binding.State != "active" || b.bindingReason(binding, issuer) != "" {
		return nil, session.ErrBotAuthority
	}
	ref, err := b.manager.daemon.workspaces.acquireReference(c, binding.WorkspaceID, binding.DBIncarnation, "dispatch_harness")
	if err != nil {
		return nil, err
	}
	defer ref.release()
	e := ref.entry.engine
	if probe {
		spec := dispatch.Spec{Harness: dispatch.OMP, Model: p.Model, Mode: p.Mode}
		if !dispatchPolicy(c, spec) {
			return nil, session.ErrBotAuthority
		}
		bounded, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		a, err := e.ProbeDispatch(bounded, spec)
		if err != nil {
			return nil, err
		}
		return hostapi.DispatchHarnessView(a), nil
	}
	out := hostapi.DispatchHarnessesView{Harnesses: []hostapi.DispatchHarnessView{}}
	for _, name := range []string{dispatch.Native, dispatch.OMP} {
		if name == dispatch.OMP && (!c.Gate.Permitted(hostapi.CapDispatchExternal) || !c.Gate.Permitted(hostapi.CapExternalHarness)) {
			continue
		}
		a, err := e.DispatchAssessment(ctx, dispatch.Spec{Harness: name})
		if err != nil {
			a = dispatch.Assessment{Harness: name, Reason: "unavailable"}
		}
		if a.Admissible {
			a.Admissible = false
			a.Reason = "order_required"
		}
		out.Harnesses = append(out.Harnesses, hostapi.DispatchHarnessView(a))
	}
	return out, nil
}
