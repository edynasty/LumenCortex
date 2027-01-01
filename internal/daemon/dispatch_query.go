package daemon

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/dispatch"
	"github.com/edynasty/LumenCortex/internal/session"
)

// Availability is a snapshot of existing handles. Discovery must never open
// a target, run an executable, or turn a binding into a grant.
func (b *managedBot) workspacePage(ctx context.Context, c *AuthenticatedClient, p hostapi.DispatchPageRequest) (hostapi.BoundWorkspaces, error) {
	page := hostapi.BoundWorkspaces{Items: []hostapi.BoundWorkspace{}}
	bindings, err := b.bindings(ctx, c)
	if err != nil {
		return page, err
	}
	slices.SortFunc(bindings, func(a, b session.BotBinding) int { return strings.Compare(a.ID, b.ID) })
	pool := b.manager.daemon.workspaces
	allowed, err := b.engine.BotStore().AvailableDispatchHarnesses(ctx, b.id, c.ClientID, dispatchPolicy(c, dispatch.Spec{Harness: dispatch.OMP}))
	if err != nil {
		return page, err
	}
	for _, v := range bindings {
		if v.ID <= p.Cursor || v.State != "active" && !p.IncludeBlocked {
			continue
		}
		if len(page.Items) == p.Limit {
			page.NextCursor = page.Items[len(page.Items)-1].BindingID
			break
		}
		item := hostapi.BoundWorkspace{BindingID: v.ID, WorkspaceID: v.WorkspaceID, Availability: "blocked", BlockedReason: v.Reason, AllowedHarnesses: []string{}}
		if v.State == "active" {
			item.Availability = "closed"
			pool.mu.Lock()
			if e := pool.byID[v.WorkspaceID]; e != nil && e.state == hostapi.WorkspaceStateReady && e.engine != nil && e.dbIncarnation == v.DBIncarnation && e.canonicalPath == v.CanonicalPath {
				item.Availability = "ready"
			}
			pool.mu.Unlock()
			for _, h := range allowed[v.ID] {
				if dispatchCapsAllowed(c, h == dispatch.OMP) {
					item.AllowedHarnesses = append(item.AllowedHarnesses, h)
				}
			}
		}
		page.Items = append(page.Items, item)
	}
	return page, nil
}

func (b *managedBot) orderPage(ctx context.Context, c *AuthenticatedClient, p hostapi.WorkOrderRequest) (hostapi.WorkOrderPage, error) {
	page := hostapi.WorkOrderPage{Orders: []hostapi.WorkOrderView{}}
	orders, err := b.engine.BotStore().DispatchOrderPage(ctx, p.OrderID, p.GoalID, p.Cursor, p.Limit+1)
	if err != nil {
		return page, err
	}
	if len(orders) > p.Limit {
		orders = orders[:p.Limit]
		page.NextCursor = orders[len(orders)-1].ID
	}
	for _, o := range orders {
		if o.SpecVersion == 2 {
			if p.OrderID != "" {
				return page, session.ErrInvalid
			}
			continue
		}
		if err := b.visibleDispatch(ctx, c, o); errors.Is(err, session.ErrNotFound) || errors.Is(err, session.ErrFenced) {
			continue
		} else if err != nil {
			return page, err
		}
		page.Orders = append(page.Orders, hostapi.WorkOrderView{OrderID: o.ID, Revision: o.Revision, State: o.State, Digest: o.Digest, GrantID: o.GrantID, ConfigDigest: o.ConfigDigest, RoutineID: o.RoutineID, EpisodeID: o.EpisodeID,
			Spec: hostapi.WorkOrderSpec{GoalID: o.GoalID, BindingID: o.BindingID, Harness: o.Harness, Objective: o.Objective, Paths: o.Paths, FinalSHA256: o.FinalSHA256, Model: o.Model, Mode: o.Mode, Activation: o.Activation, Limits: hostapi.DispatchLimits{Requests: o.Limits.Requests, Tools: o.Limits.Tools, WallMS: o.Limits.WallMS, DeadlineMS: o.Limits.DeadlineMS, Files: o.Limits.Files, Bytes: o.Limits.Bytes, PatchBytes: o.Limits.PatchBytes, ExternalFallback: o.Limits.ExternalFallback}}})
	}
	if p.OrderID != "" && len(page.Orders) == 0 {
		return page, session.ErrNotFound
	}
	return page, nil
}

func (b *managedBot) dispatchView(c *AuthenticatedClient, j dispatch.Job) hostapi.DispatchView {
	v := hostapi.DispatchView{DispatchID: j.ID, GoalID: j.Order.GoalID, BindingID: j.Order.BindingID, OrderID: j.Order.ID, Harness: j.Order.Harness, State: j.State, Reason: j.Reason, ControlRevision: j.ControlRevision, StartedMS: j.StartedMS, DeadlineMS: j.DeadlineMS, InstructionID: j.InstructionID}
	if j.Target.SessionID != "" {
		ref := hostapi.DispatchRunRef(j.Target)
		v.Target = &ref
	}
	if j.Evidence != nil {
		v.ResultID = j.Evidence.ResultID
	}
	if w := b.dispatches[j.ID]; w != nil && j.State == "running" && j.Fence == w.job.Fence && j.Order.Harness == dispatch.OMP && c.Gate.Permitted(hostapi.CapDispatchExternal) {
		for _, cap := range hostapi.DispatchRequired(hostapi.MethodDispatchAnswerPermission) {
			if !c.Gate.Permitted(cap) {
				return v
			}
		}
		v.Permission = w.currentPermission()
	}
	return v
}

func candidateEvidence(e dispatch.Evidence) hostapi.EvidenceV2 {
	v := evidenceView(e)
	return hostapi.EvidenceV2{Certificate: (*hostapi.VerificationCertificate)(e.Certificate), AcceptanceCertificate: (*hostapi.VerificationCertificate)(e.AcceptanceCertificate), MatchedKeyBitmap: e.MatchedKeyBitmap, VerifyMSUsed: e.VerifyMSUsed, DispatchID: v.DispatchID, ResultID: v.ResultID, OrderDigest: v.OrderDigest, Harness: v.Harness, State: v.State, Reason: v.Reason, StopReason: v.StopReason, FinalSHA256: v.FinalSHA256, Digest: v.Digest, Target: v.Target, Requests: v.Requests, Tools: v.Tools, WallMS: v.WallMS, SettingsConfirmed: v.SettingsConfirmed, CleanupConfirmed: v.CleanupConfirmed, Forced: v.Forced, Verified: v.Verified, ExitCode: v.ExitCode, Changes: v.Changes, Accounting: v.Accounting}
}
func evidenceView(e dispatch.Evidence) hostapi.DispatchEvidenceView {
	v := hostapi.DispatchEvidenceView{DispatchID: e.DispatchID, ResultID: e.ResultID, OrderDigest: e.OrderDigest, Harness: e.Harness, State: e.State, Reason: e.Reason, StopReason: e.StopReason, FinalSHA256: e.FinalSHA256, Digest: e.Digest, Target: hostapi.DispatchRunRef(e.Target), WallMS: e.WallMS, SettingsConfirmed: e.SettingsConfirmed, CleanupConfirmed: e.CleanupConfirmed, Forced: e.Forced, Verified: e.Verified, ExitCode: e.ExitCode, Changes: hostapi.DispatchChanges(e.Changes), Accounting: "unknown"}
	if !e.UsageKnown || !e.CleanupConfirmed {
		v.Accounting = "frozen"
	} else if e.Harness == dispatch.Native {
		v.Accounting = "measured"
		v.Requests, v.Tools = &e.Requests, &e.Tools
	}
	return v
}
