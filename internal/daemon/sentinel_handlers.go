package daemon

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
)

// Never disclose Home-sourced model text through a read-only capability that
// does not also entitle the holder to the private conversation and Memory.
func botRequired(method string) []string {
	if caps := hostapi.BotChatRequired(method); caps != nil {
		return caps
	}
	if hostapi.IsDispatchMethod(method) {
		return hostapi.DispatchRequired(method)
	}
	if hostapi.IsSentinelMethod(method) {
		return hostapi.SentinelRequired(method)
	}
	return goalRequired(method)
}

func sentinelBotID(p any) string {
	switch r := p.(type) {
	case *hostapi.SentinelListRequest:
		return r.BotID
	case *hostapi.CardGetRequest:
		return r.BotID
	case *hostapi.CardAnswerRequest:
		return r.BotID
	case *hostapi.RoutineGetRequest:
		return r.BotID
	case *hostapi.RoutineControlRequest:
		return r.BotID
	case *hostapi.NotificationGetRequest:
		return r.BotID
	case *hostapi.NotificationRetryRequest:
		return r.BotID
	case *hostapi.NotificationChannelRequest:
		return r.BotID
	case *hostapi.NotificationChannelPutRequest:
		return r.BotID
	}
	return ""
}

func (m *botManager) executeSentinel(ctx context.Context, c *AuthenticatedClient, method hostapi.Method, p any, effect *GlobalEffect, required []string) (any, error) {
	b, err := m.lookup(sentinelBotID(p))
	if err != nil {
		return nil, err
	}
	if method.Kind == hostapi.KindCommand {
		switch method.Name {
		case hostapi.MethodCardCancel, hostapi.MethodRoutineRevoke, hostapi.MethodRoutineDisable, hostapi.MethodRoutinePause, hostapi.MethodNotificationChannelDisable:
		default:
			if err := m.daemon.workspaces.beginBotWork(); err != nil {
				return nil, err
			}
			defer m.daemon.workspaces.endBotWork()
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if b.engine == nil || b.authority.ClientID != c.ClientID {
		return nil, session.ErrBotAuthority
	}
	check, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	b.reconcile(check, "", !m.daemon.clients.snapshotCurrent())
	cancel()
	if b.state != "ready" {
		return nil, session.ErrBotAuthority
	}
	s := b.engine.BotStore()
	var op, intent string
	if method.Kind == hostapi.KindCommand {
		release, err := c.Gate.HoldGeneration(ctx, method.Capability, ctx.Value(botGenerationKey{}).(uint64), slices.Concat(required, botRequired(method.Name))...)
		if err != nil {
			return nil, err
		}
		defer release()
		op = session.NativeCommandID(effect.base, s.DBIncarnation())
		intent = effect.base.IntentDigest
		defer b.engine.WakeGoals()
	}
	switch r := p.(type) {
	case *hostapi.SentinelListRequest:
		return b.sentinelList(ctx, c, method.Name, r)
	case *hostapi.CardGetRequest:
		card, err := b.visibleCard(ctx, c, r.CardID)
		if err != nil {
			return nil, err
		}
		return projectCard(card), nil
	case *hostapi.CardAnswerRequest:
		card, err := b.visibleCard(ctx, c, r.CardID)
		if err != nil {
			return nil, err
		}
		choice := r.ChoiceID
		if method.Name == hostapi.MethodCardCancel {
			choice = "cancel"
		} else if card.GoalID != "" {
			if !c.Gate.Permitted(hostapi.CapGoalManage) || !c.Gate.Permitted(hostapi.CapGoalAuthorize) {
				return nil, session.ErrBotAuthority
			}
			g, err := b.visibleGoal(ctx, c, card.GoalID)
			if err != nil {
				return nil, err
			}
			if g.Mode == "watch" && g.BindingID != "" {
				if _, err := b.watchWatermark(ctx, c, g); err != nil {
					return nil, err
				}
			}
		}
		card, err = s.AnswerCard(ctx, r.CardID, r.ExpectedRevision, r.ExpectedDecisionDigest, choice, c.ClientID, op, intent)
		if err != nil {
			return nil, err
		}
		return cardResult(card), nil
	case *hostapi.RoutineGetRequest:
		routine, err := b.visibleRoutine(ctx, c, r.RoutineID)
		if err != nil {
			return nil, err
		}
		if method.Name == hostapi.MethodRoutineHistory {
			if routine.GoalID == "" {
				return hostapi.GoalHistoryView{Attempts: []hostapi.GoalAttemptView{}}, nil
			}
			g, err := b.visibleGoal(ctx, c, routine.GoalID)
			if err != nil {
				return nil, err
			}
			return b.queryGoal(ctx, c, g, hostapi.MethodGoalAttempts, &hostapi.GoalHistoryRequest{BotID: b.id, GoalID: g.ID, After: r.After, Limit: r.Limit})
		}
		return projectRoutine(routine), nil
	case *hostapi.RoutineControlRequest:
		return b.commandRoutine(ctx, c, method.Name, r, op, intent)
	case *hostapi.NotificationGetRequest:
		v, err := s.Notification(ctx, r.DeliveryID)
		if err != nil {
			return nil, err
		}
		return projectDelivery(v), nil
	case *hostapi.NotificationRetryRequest:
		v, err := s.RetryNotification(ctx, r.DeliveryID, r.ExpectedRevision)
		if err != nil {
			return nil, err
		}
		return deliveryResult(b.id, v), nil
	case *hostapi.NotificationChannelRequest:
		if method.Name == hostapi.MethodNotificationChannelTest {
			v, err := s.TestNotificationChannel(ctx, r.ChannelID, r.ExpectedRevision, op)
			if err != nil {
				return nil, err
			}
			return deliveryResult(b.id, v), nil
		}
		v, err := s.DisableNotificationChannel(ctx, r.ChannelID, r.ExpectedRevision)
		if err != nil {
			return nil, err
		}
		return channelResult(b.id, v), nil
	case *hostapi.NotificationChannelPutRequest:
		v, err := s.PutNotificationChannel(ctx, r.ChannelID, r.ExpectedRevision, r.Kind, r.Endpoint, r.SecretEnv)
		if err != nil {
			return nil, err
		}
		return channelResult(b.id, v), nil
	}
	return nil, session.ErrInvalid
}

func (b *managedBot) visibleSource(ctx context.Context, c *AuthenticatedClient, botID, sid, bindingID string, rev int64) error {
	if botID != b.id || b.authority.Revision != rev {
		return session.ErrNotFound
	}
	if bindingID != "" {
		v, err := b.binding(ctx, c, bindingID)
		if err != nil {
			return err
		}
		if v.State != "active" || v.AuthorityRevision != rev {
			return session.ErrNotFound
		}
	}
	return b.engine.HostSessionAccess(ctx, sid)
}
func (b *managedBot) visibleCard(ctx context.Context, c *AuthenticatedClient, id string) (session.Card, error) {
	card, err := b.engine.BotStore().Card(ctx, id)
	if err != nil {
		return card, err
	}
	return card, b.visibleSource(ctx, c, card.BotID, card.SessionID, card.BindingID, card.AuthorityRevision)
}
func (b *managedBot) visibleRoutine(ctx context.Context, c *AuthenticatedClient, id string) (session.Routine, error) {
	r, err := b.engine.BotStore().Routine(ctx, id)
	if err != nil {
		return r, err
	}
	return r, b.visibleSource(ctx, c, r.BotID, r.SessionID, r.BindingID, r.AuthorityRevision)
}

func (b *managedBot) commandRoutine(ctx context.Context, c *AuthenticatedClient, method string, p *hostapi.RoutineControlRequest, op, intent string) (hostapi.SentinelResult, error) {
	var out hostapi.SentinelResult
	r, err := b.visibleRoutine(ctx, c, p.RoutineID)
	if err != nil {
		return out, err
	}
	var action, inc string
	var cursor uint64
	switch method {
	case hostapi.MethodRoutineApprove:
		action = "approve"
	case hostapi.MethodRoutineReject:
		action = "reject"
	case hostapi.MethodRoutineEnable:
		action = "enable"
	case hostapi.MethodRoutinePause:
		action = "pause"
	case hostapi.MethodRoutineDisable:
		action = "disable"
	case hostapi.MethodRoutineRevoke:
		action = "revoke"
	default:
		return out, session.ErrInvalid
	}
	if action == "approve" || action == "enable" {
		if slices.Contains(r.Spec.RequestedTools, "show_card") && !canOfferCard(c) {
			return out, session.ErrBotAuthority
		}
		if r.Spec.Trigger.Kind == "runtime_event" && r.BindingID != "" {
			binding, err := b.binding(ctx, c, r.BindingID)
			if err != nil {
				return out, err
			}
			inc = binding.DBIncarnation
			cursor, err = b.watchWatermark(ctx, c, session.Goal{GoalSpec: session.GoalSpec{BindingID: r.BindingID, Incarnation: inc, Source: r.Spec.Trigger.Source, EventType: r.Spec.Trigger.EventType}, ID: r.ID})
			if err != nil {
				return out, err
			}
		}
	}
	r, err = b.engine.BotStore().ControlRoutine(ctx, p.RoutineID, p.ExpectedRevision, p.ExpectedDigest, action, c.ClientID, op, intent, inc, cursor)
	if err != nil {
		return out, err
	}
	if r.GoalID != "" && (action == "pause" || action == "disable" || action == "revoke") {
		b.stopGoalDispatches(r.GoalID)
		if b.active != nil && b.active.goalID == r.GoalID {
			b.cancel("")
		}
	}
	return routineResult(r), nil
}

func routineResult(r session.Routine) hostapi.SentinelResult {
	return hostapi.SentinelResult{BotID: r.BotID, ID: r.ID, State: r.State, Revision: r.Revision, GoalID: r.GoalID}
}

func (b *managedBot) sentinelList(ctx context.Context, c *AuthenticatedClient, method string, p *hostapi.SentinelListRequest) (any, error) {
	s := b.engine.BotStore()
	limit := goalPageLimit(p.Limit)
	switch method {
	case hostapi.MethodCardList:
		ids, err := s.CardIDs(ctx, p.After, limit)
		if err != nil {
			return nil, err
		}
		out := hostapi.CardListView{Cards: make([]hostapi.CardView, 0, len(ids))}
		for _, id := range ids {
			v, err := b.visibleCard(ctx, c, id)
			if errors.Is(err, session.ErrNotFound) || errors.Is(err, session.ErrFenced) {
				continue
			}
			if err != nil {
				return nil, err
			}
			out.Cards = append(out.Cards, projectCard(v))
		}
		if len(ids) == limit {
			out.Next = ids[len(ids)-1]
		}
		return out, nil
	case hostapi.MethodRoutineList, hostapi.MethodRoutineProposals:
		ids, err := s.RoutineIDs(ctx, method == hostapi.MethodRoutineProposals, p.After, limit)
		if err != nil {
			return nil, err
		}
		out := hostapi.RoutineListView{Routines: make([]hostapi.RoutineView, 0, len(ids))}
		for _, id := range ids {
			v, err := b.visibleRoutine(ctx, c, id)
			if errors.Is(err, session.ErrNotFound) || errors.Is(err, session.ErrFenced) {
				continue
			}
			if err != nil {
				return nil, err
			}
			out.Routines = append(out.Routines, projectRoutine(v))
		}
		if len(ids) == limit {
			out.Next = ids[len(ids)-1]
		}
		return out, nil
	case hostapi.MethodNotificationChannels:
		rows, err := s.NotificationChannels(ctx, p.After, limit)
		if err != nil {
			return nil, err
		}
		out := hostapi.NotificationChannelsView{Channels: make([]hostapi.NotificationChannelView, 0, len(rows))}
		for _, v := range rows {
			out.Channels = append(out.Channels, hostapi.NotificationChannelView{ID: v.ID, Kind: v.Kind, Revision: v.Revision, Reason: v.Reason, State: v.State})
		}
		if len(rows) == limit {
			out.Next = rows[len(rows)-1].ID
		}
		return out, nil
	case hostapi.MethodNotificationList:
		rows, err := s.Notifications(ctx, p.After, limit)
		if err != nil {
			return nil, err
		}
		out := hostapi.NotificationListView{Deliveries: make([]hostapi.NotificationView, 0, len(rows))}
		for _, v := range rows {
			out.Deliveries = append(out.Deliveries, projectDelivery(v))
		}
		if len(rows) == limit {
			out.Next = rows[len(rows)-1].ID
		}
		return out, nil
	}
	return nil, session.ErrInvalid
}

func cardResult(v session.Card) hostapi.SentinelResult {
	return hostapi.SentinelResult{BotID: v.BotID, ID: v.ID, State: v.State, Revision: v.Revision, DecisionID: v.DecisionID, ContinuationID: v.ContinuationID, GoalID: v.GoalID}
}
func deliveryResult(id string, v session.Notification) hostapi.SentinelResult {
	return hostapi.SentinelResult{BotID: id, ID: v.ID, State: v.State, Revision: v.Revision, DeliveryID: v.ID}
}
func channelResult(id string, v session.NotificationChannel) hostapi.SentinelResult {
	return hostapi.SentinelResult{BotID: id, ID: v.ID, State: v.State, Revision: v.Revision}
}
func projectDelivery(v session.Notification) hostapi.NotificationView {
	return hostapi.NotificationView{ID: v.ID, ChannelID: v.ChannelID, EventID: v.EventID, Kind: v.Kind, State: v.State, Reason: v.Reason, Revision: v.Revision, Attempts: v.Attempts, DueMS: v.DueMS}
}
func projectCard(v session.Card) hostapi.CardView {
	s := v.Spec
	p := hostapi.CardSpec{Kind: s.Kind, Title: s.Title, Message: s.Message, ActionRef: s.ActionRef, ConfirmLabel: s.ConfirmLabel, CancelLabel: s.CancelLabel, ExpiresInSeconds: s.ExpiresInSeconds, Options: make([]hostapi.CardOption, 0, len(s.Options))}
	for _, o := range s.Options {
		p.Options = append(p.Options, hostapi.CardOption{ID: o.ID, Label: o.Label, ActionRef: o.ActionRef})
	}
	return hostapi.CardView{ID: v.ID, BotID: v.BotID, BindingID: v.BindingID, GoalID: v.GoalID, TurnID: v.TurnID, SessionID: v.SessionID, State: v.State, Digest: v.Digest, ChoiceID: v.ChoiceID, DecisionID: v.DecisionID, ContinuationID: v.ContinuationID, ContinuationState: v.ContinuationState, ContinuationTurnID: v.ContinuationTurnID, Revision: v.Revision, ExpiresMS: v.ExpiresMS, Spec: p}
}
func projectRoutine(v session.Routine) hostapi.RoutineView {
	s, t := v.Spec, v.Spec.Trigger
	p := hostapi.RoutineSpec{Title: s.Title, Objective: s.Objective, Mode: s.Mode, BindingID: s.BindingID, Acceptance: hostapi.GoalAcceptance(s.Acceptance), Limits: hostapi.CampaignLimits(s.Limits), RequestedTools: s.RequestedTools, Discovery: s.Discovery, Trigger: hostapi.RoutineTrigger{Kind: t.Kind, Source: t.Source, EventType: t.EventType, At: t.At, Timezone: t.Timezone, IntervalSeconds: t.IntervalSeconds}}
	p.MaxItemsPerScan = s.MaxItemsPerScan
	if w := s.Window; w != nil {
		p.Window = &hostapi.RoutineWindow{Period: w.Period, MaxEpisodes: w.MaxEpisodes, Limits: hostapi.RoutineQuota(w.Limits)}
	}
	if e := s.EpisodeLimits; e != nil {
		q := hostapi.RoutineQuota(*e)
		p.EpisodeLimits = &q
	}
	if p.RequestedTools == nil {
		p.RequestedTools = []string{}
	}
	return hostapi.RoutineView{ID: v.ID, BotID: v.BotID, BindingID: v.BindingID, GoalID: v.GoalID, SessionID: v.SessionID, State: v.State, Digest: v.Digest, GrantID: v.GrantID, Reason: v.Reason, Revision: v.Revision, GrantRevision: v.GrantRevision, Spec: p}
}
