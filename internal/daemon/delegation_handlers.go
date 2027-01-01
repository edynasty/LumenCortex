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

func envelopeResult(bot string, r dispatch.EnvelopeReceipt) hostapi.EnvelopeResult {
	return hostapi.EnvelopeResult{BotID: bot, GoalID: r.GoalID, EnvelopeID: r.ID, Revision: r.Revision, Digest: r.Digest, State: r.State, ExpiresMS: r.ExpiresMS}
}

func envelopeView(e dispatch.Envelope) hostapi.EnvelopeView {
	source := host.WorkOrderViewV2(dispatch.Spec{Candidate: e.Candidate, Limits: e.MaxPerOrderLimits})
	return hostapi.EnvelopeView{Receipt: hostapi.EnvelopeResult{BotID: e.BotID, GoalID: e.GoalID, EnvelopeID: e.ID, Revision: e.Revision, Digest: e.Digest, State: e.State, ExpiresMS: e.ExpiresMS},
		WorkspaceID: e.WorkspaceID, Incarnation: e.Incarnation, ScopeGeneration: e.ScopeGeneration, AuthorityRevision: e.AuthorityRevision, ClientID: e.ClientID, Generation: e.Generation,
		Spec:         hostapi.EnvelopeSpec{GoalID: e.GoalID, BindingID: e.BindingID, TargetRef: e.TargetRef, AllowedPaths: e.AllowedPaths, ReadOnlyPaths: e.ReadOnlyPaths, ProtectedPaths: e.ProtectedPaths, AllowedHarnesses: e.AllowedHarnesses, AllowedProfiles: e.AllowedProfiles, Candidate: source.Candidate, MaxPerOrderLimits: source.Limits, ExternalFallback: e.MaxPerOrderLimits.ExternalFallback, MaxPublishVerifyMS: e.MaxPublishVerifyMS, AllowSeatManagement: e.AllowSeatManagement, AllowAutoMerge: e.AllowAutoMerge, Activation: e.Activation, Model: e.Model, Mode: e.Mode, MaxCognitionMode: e.MaxCognitionMode, NetworkPolicy: e.NetworkPolicy, ExpiresMS: e.ExpiresMS},
		ConfigDigest: e.ConfigDigest, ExternalDigest: e.ExternalDigest, DeliveryPolicy: e.DeliveryPolicy, BaselineAcceptance: (*hostapi.BaselineAcceptance)(e.BaselineAcceptance), NoBusinessAcceptanceCriterion: e.Candidate.Mode == "checks" && len(e.Candidate.AcceptanceChecks) == 0}
}

func (b *managedBot) handleEnvelope(ctx context.Context, c *AuthenticatedClient, m hostapi.Method, body any, effect *GlobalEffect, caps []string, release func()) (any, error) {
	s := b.engine.BotStore()
	if q, ok := body.(*hostapi.EnvelopeQuery); ok {
		if _, err := b.visibleGoal(ctx, c, q.GoalID); err != nil {
			return nil, err
		}
		rows, err := s.EnvelopePage(ctx, b.id, q.GoalID, q.Cursor, q.Limit+1)
		if err != nil {
			return nil, err
		}
		page := hostapi.EnvelopePage{Items: []hostapi.EnvelopeView{}}
		if len(rows) > q.Limit {
			rows = rows[:q.Limit]
			page.NextCursor = rows[len(rows)-1].ID
		}
		for _, row := range rows {
			if row.ClientID != c.ClientID || row.AuthorityRevision != b.authority.Revision {
				continue
			}
			binding, err := b.binding(ctx, c, row.BindingID)
			if err != nil || binding.WorkspaceID != row.WorkspaceID || binding.DBIncarnation != row.Incarnation || binding.ScopeGeneration != row.ScopeGeneration {
				continue
			}
			if effectiveIPCMinor(ctx) < 25 && (row.AllowSeatManagement || row.MaxCognitionMode != "disabled") {
				continue
			}
			page.Items = append(page.Items, envelopeView(row))
		}
		return page, nil
	}
	if effect == nil {
		return nil, session.ErrInvalid
	}
	cmd := dispatch.EnvelopeCommand{Action: strings.TrimPrefix(m.Name, "bot.delegation."), Actor: c.ClientID, BotID: b.id, AuthorityRevision: b.authority.Revision, OperationID: session.NativeCommandID(effect.base, s.DBIncarnation()), IntentDigest: effect.base.IntentDigest}
	if r, err := s.EnvelopeOperation(ctx, cmd.OperationID, c.ClientID, cmd.IntentDigest, cmd.Action); !errors.Is(err, session.ErrNotFound) {
		return envelopeResult(b.id, r), err
	}
	switch q := body.(type) {
	case *hostapi.PrepareEnvelopeRequest:
		p := q.Spec
		g, err := b.visibleGoal(ctx, c, p.GoalID)
		if err != nil {
			return nil, err
		}
		if g.Revision != q.ExpectedRevision || g.AcceptanceVersion != 2 || g.Acceptance.Candidate == nil || g.BindingID != "" && g.BindingID != p.BindingID {
			return nil, session.ErrBotConflict
		}
		l := host.DispatchSpecV2(hostapi.WorkOrderSpecV2{Limits: p.MaxPerOrderLimits}).Limits
		l.ExternalFallback = p.ExternalFallback
		if l.ExternalFallback != slices.Contains(p.AllowedHarnesses, dispatch.OMP) {
			return nil, session.ErrInvalid
		}
		cmd.GoalRevision = g.Revision
		cmd.Spec = dispatch.EnvelopeSpec{GoalID: g.ID, BindingID: p.BindingID, TargetRef: p.TargetRef, AllowedPaths: p.AllowedPaths, ReadOnlyPaths: p.ReadOnlyPaths, ProtectedPaths: p.ProtectedPaths, AllowedHarnesses: p.AllowedHarnesses, AllowedProfiles: p.AllowedProfiles, Candidate: host.CandidateSpec(p.Candidate), MaxPerOrderLimits: l, MaxPublishVerifyMS: p.MaxPublishVerifyMS, AllowSeatManagement: p.AllowSeatManagement, AllowAutoMerge: p.AllowAutoMerge, Activation: p.Activation, Model: p.Model, Mode: p.Mode, MaxCognitionMode: p.MaxCognitionMode, NetworkPolicy: p.NetworkPolicy, ExpiresMS: p.ExpiresMS, Delivery: g.Acceptance.Delivery, FinalSHA256: g.Acceptance.FinalSHA256}.Canonical()
	case *hostapi.EnvelopeCAS:
		cmd.ID, cmd.Revision, cmd.Digest = q.EnvelopeID, q.ExpectedRevision, q.ExpectedDigest
		if cmd.Action == "authorize" {
			existing, err := s.Envelope(ctx, q.EnvelopeID)
			if err != nil {
				return nil, err
			}
			if existing.State != "draft" || existing.ClientID != c.ClientID || existing.AuthorityRevision != cmd.AuthorityRevision || existing.BotID != b.id || existing.Digest != cmd.Digest || existing.Revision != cmd.Revision || q.External != existing.MaxPerOrderLimits.ExternalFallback {
				return nil, session.ErrBotConflict
			}
			cmd.Spec = existing.EnvelopeSpec
		}
	default:
		return nil, session.ErrInvalid
	}
	// Revoke deliberately does not open the workspace or require execution rights.
	if cmd.Action != "revoke" {
		p := &cmd.Spec
		if effectiveIPCMinor(ctx) < 25 && (p.AllowSeatManagement || p.MaxCognitionMode != "disabled") {
			return nil, hostapi.NewError(hostapi.CodeNotSupported, "delegation requires Host 1.25")
		}
		g, err := b.visibleGoal(ctx, c, p.GoalID)
		if err != nil {
			return nil, err
		}
		issuer, ok := b.currentIssuer()
		binding, err := b.binding(ctx, c, p.BindingID)
		if !ok || err != nil || binding.State != "active" || b.bindingReason(binding, issuer) != "" {
			return nil, session.ErrBotAuthority
		}
		cmd.WorkspaceID, cmd.Incarnation, cmd.ScopeGeneration = binding.WorkspaceID, binding.DBIncarnation, binding.ScopeGeneration
		ref, err := b.manager.daemon.workspaces.acquireReference(c, binding.WorkspaceID, binding.DBIncarnation, cmd.OperationID)
		if err != nil {
			return nil, err
		}
		defer ref.release()
		initial := g.Acceptance.Candidate
		if initial == nil || initial.TargetBranch != p.Candidate.TargetBranch {
			return nil, session.ErrBotConflict
		}
		expected := *initial
		if p.Delivery {
			head, err := ref.entry.engine.DeliveryHead(ctx, p.GoalID, initial)
			if err != nil || head != p.Candidate.BaseOID {
				return nil, session.ErrBotConflict
			}
			expected.BaseOID = head
		}
		resolved, err := ref.entry.engine.ResolveCandidate(ctx, dispatch.Spec{SpecVersion: 2, Candidate: p.Candidate, GoalID: g.ID, FinalSHA256: p.FinalSHA256, Delivery: p.Delivery, Paths: p.AllowedPaths})
		if err != nil || !resolved.Candidate.MatchesGoal(&expected) {
			return nil, session.ErrBotConflict
		}
		if cmd.Action == "authorize" && resolved.DeliveryPolicy != p.DeliveryPolicy {
			return nil, session.ErrBotConflict
		}
		p.Candidate, p.DeliveryPolicy = resolved.Candidate, resolved.DeliveryPolicy
		for _, id := range p.AllowedProfiles {
			if id == "default" {
				continue
			}
			profile, err := ref.entry.engine.DispatchProfile(id)
			if err != nil || cmd.Action == "authorize" && profile.Digest != p.ProfileDigests[id] {
				return nil, session.ErrBotConflict
			}
			if p.ProfileDigests == nil {
				p.ProfileDigests = make(map[string]string)
			}
			p.ProfileDigests[id] = profile.Digest
		}
		for _, h := range p.AllowedHarnesses {
			spec := p.Template(h, p.Candidate.BaseOID)
			if !dispatchPolicy(c, spec) {
				return nil, session.ErrBotAuthority
			}
			a, err := ref.entry.engine.DispatchAssessment(ctx, spec)
			if err != nil || !a.Registered || a.ConfigDigest == "" || h == dispatch.Native && !a.Admissible {
				return nil, hostapi.NewError(hostapi.CodePreconditionFailed, "route unavailable")
			}
			if cmd.Action == "authorize" && a.ConfigDigest != p.Fingerprint(h) {
				return nil, session.ErrBotConflict
			}
			if h == dispatch.OMP {
				p.ExternalDigest = a.ConfigDigest
			} else {
				p.ConfigDigest = a.ConfigDigest
			}
		}
		if !p.Valid(time.Now().UnixMilli()) {
			return nil, session.ErrInvalid
		}
		if cmd.Action == "prepare" && len(p.Candidate.AcceptanceChecks) > 0 && !p.Candidate.AllowPrePassingAcceptance {
			generation, changed, err := c.Gate.CaptureWatch(m.Capability)
			if err != nil || generation != ctx.Value(botGenerationKey{}).(uint64) {
				return nil, session.ErrBotAuthority
			}
			release()
			p.BaselineAcceptance = b.observeBaseline(ctx, ref, changed, p.Template(dispatch.Native, p.Candidate.BaseOID))
			commit, err := c.Gate.HoldGeneration(ctx, m.Capability, generation, caps...)
			if err != nil {
				return nil, err
			}
			defer commit()
			if b.engine == nil || b.engine.BotStore() != s || b.state != "ready" || b.authority.ClientID != c.ClientID || b.authority.Revision != cmd.AuthorityRevision || !b.manager.daemon.clients.snapshotCurrent() || !b.sameProfile() {
				return nil, session.ErrBotAuthority
			}
		}
		select {
		case <-ref.revoked:
			return nil, session.ErrBotAuthority
		default:
		}
	}
	r, err := s.EnvelopeCommand(ctx, cmd)
	if err != nil {
		return nil, err
	}
	b.engine.WakeGoals()
	return envelopeResult(b.id, r), nil
}
