package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"slices"
	"time"

	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/bot"
	"github.com/edynasty/LumenCortex/internal/session"
)

type botGenerationKey struct{}

func botError(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := hostapi.AsError(err); ok {
		return err
	}
	switch {
	case errors.Is(err, bot.ErrUnknown):
		return markEffectUncertain(hostapi.NewError(hostapi.CodeOutcomeUnknown, "inspect the bot before retrying"))
	case errors.Is(err, session.ErrNotFound):
		return hostapi.NewError(hostapi.CodeNotFound, "")
	case errors.Is(err, bot.ErrInvalid), errors.Is(err, session.ErrInvalid):
		return hostapi.NewError(hostapi.CodeInvalidArgument, "invalid bot identity, profile or document")
	case errors.Is(err, session.ErrInvalidTransition), errors.Is(err, session.ErrGoalBudget):
		return hostapi.NewError(hostapi.CodePreconditionFailed, "goal state, grant or budget does not allow this operation")
	case errors.Is(err, session.ErrFenced):
		return hostapi.NewError(hostapi.CodeNotFound, "")
	case errors.Is(err, bot.ErrConflict), errors.Is(err, session.ErrBotConflict):
		return hostapi.NewError(hostapi.CodePreconditionFailed, "bot identity or revision changed")
	case errors.Is(err, session.ErrBotAuthority):
		return hostapi.NewError(hostapi.CodePermissionDenied, "bot authority or binding is not valid")
	case errors.Is(err, session.ErrBotBusy):
		return hostapi.NewError(hostapi.CodeRunHeld, "another turn requires settlement")
	case errors.Is(err, context.Canceled):
		return hostapi.NewError(hostapi.CodeCancelled, "")
	default:
		// Filesystem/SQLite/provider errors can contain private paths or input.
		return hostapi.NewError(hostapi.CodeUnavailable, "bot operation unavailable")
	}
}

func (d *Daemon) botHandler(method hostapi.Method) DaemonMethodHandler {
	return func(ctx context.Context, c *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
		decode := host.DecodeBotRequest
		if hostapi.IsDispatchMethod(method.Name) {
			decode = host.DecodeDispatchRequest
		}
		if hostapi.IsSentinelMethod(method.Name) {
			decode = host.DecodeSentinelRequest
		}
		if hostapi.IsGoalMethod(method.Name) {
			decode = host.DecodeGoalRequest
		}
		p, err := decode(method.Name, req.Params)
		if err != nil {
			return nil, nil, err
		}
		for _, cap := range botRequired(method.Name) {
			if !c.Gate.Permitted(cap) {
				return nil, nil, botError(session.ErrBotAuthority)
			}
		}
		if (method.Name == hostapi.MethodBotTurnStart || method.Name == hostapi.MethodBotTurnGet) && !c.Gate.Permitted(hostapi.CapBotMemoryRead) {
			return nil, nil, botError(session.ErrBotAuthority)
		}
		if method.Name == hostapi.MethodDispatchAnswerPermission {
			if req.Command == nil || req.Command.CommandID != p.(*hostapi.DispatchPermissionRequest).PermissionID {
				return nil, nil, hostapi.NewError(hostapi.CodeInvalidArgument, "permission decisions require the live callback identity")
			}
			v, err := d.bots.executeDispatch(ctx, c, method, p, nil, nil)
			return v, nil, botError(err)
		}
		if method.Kind == hostapi.KindQuery {
			if req.Command != nil {
				return nil, nil, hostapi.NewError(hostapi.CodeInvalidArgument, "bot queries do not accept command metadata")
			}
			v, err := d.bots.execute(ctx, c, method, p, nil, nil)
			return v, nil, botError(err)
		}
		if req.Command == nil {
			return nil, nil, hostapi.NewError(hostapi.CodeInvalidArgument, "command identity required")
		}
		canonical, err := json.Marshal(p)
		if err != nil {
			return nil, nil, hostapi.NewError(hostapi.CodeInvalidArgument, "")
		}
		digest := d.globalReceipts.SensitiveIntentDigest(method.Name, c.ClientID, string(canonical))
		return d.RunGlobalDurable(ctx, c, method.Name, req, digest, func(effect *GlobalEffect) (any, error) {
			effect.MarkInProgress()
			v, err := d.bots.execute(ctx, c, method, p, effect, req.Command.RequiredCapabilities)
			if err != nil {
				return nil, botError(err)
			}
			effect.MarkCommitted()
			return v, d.checkPostEffectHook(method.Name)
		})
	}
}

func (m *botManager) execute(ctx context.Context, c *AuthenticatedClient, method hostapi.Method, p any, effect *GlobalEffect, required []string) (any, error) {
	if hostapi.IsDispatchMethod(method.Name) {
		return m.executeDispatch(ctx, c, method, p, effect, required)
	}
	if hostapi.IsSentinelMethod(method.Name) {
		return m.executeSentinel(ctx, c, method, p, effect, required)
	}
	if hostapi.IsGoalMethod(method.Name) {
		return m.executeGoal(ctx, c, method, p, effect, required)
	}
	var id string
	switch r := p.(type) {
	case *hostapi.BotListRequest:
		return m.list()
	case *hostapi.BotCreateRequest:
		id = r.BotID
	case *hostapi.BotGetRequest:
		id = r.BotID
	case *hostapi.BotSetEnabledRequest:
		id = r.BotID
	case *hostapi.BotMemoryGetRequest:
		id = r.BotID
	case *hostapi.BotMemoryUpdateRequest:
		id = r.BotID
	case *hostapi.BotSkillGetRequest:
		id = r.BotID
	case *hostapi.BotSkillPutRequest:
		id = r.BotID
	case *hostapi.BotSkillDeleteRequest:
		id = r.BotID
	case *hostapi.BotChatListRequest:
		id = r.BotID
	case *hostapi.BotChatHistoryRequest:
		id = r.BotID
	case *hostapi.BotChatCreateRequest:
		id = r.BotID
	case *hostapi.BotChatArchiveRequest:
		id = r.BotID
	case *hostapi.BotChatDeleteRequest:
		id = r.BotID
	case *hostapi.BotChatSendRequest:
		id = r.BotID
	case *hostapi.BotBindingListRequest:
		id = r.BotID
	case *hostapi.BotBindingPutRequest:
		id = r.BotID
	case *hostapi.BotBindingRevokeRequest:
		id = r.BotID
	case *hostapi.BotTurnStartRequest:
		id = r.BotID
	case *hostapi.BotTurnGetRequest:
		id = r.BotID
	case *hostapi.BotTurnCancelRequest:
		id = r.BotID
	default:
		return nil, hostapi.NewError(hostapi.CodeNotSupported, "")
	}
	if !bot.ValidID(id) {
		return nil, bot.ErrInvalid
	}
	if method.Kind == hostapi.KindCommand {
		// Cancellation, revocation and disable remain legal during reversible quiesce.
		toggle, _ := p.(*hostapi.BotSetEnabledRequest)
		if method.Name != hostapi.MethodBotTurnCancel && method.Name != hostapi.MethodBotBindingRevoke && (toggle == nil || toggle.Enabled) {
			if err := m.daemon.workspaces.beginBotWork(); err != nil {
				return nil, err
			}
			defer m.daemon.workspaces.endBotWork()
		}
	}
	b, err := m.lookup(id)
	if create, ok := p.(*hostapi.BotCreateRequest); ok {
		if b != nil {
			return nil, bot.ErrConflict
		}
		release, err := c.Gate.HoldGeneration(ctx, method.Capability, ctx.Value(botGenerationKey{}).(uint64), required...)
		if err != nil {
			return nil, err
		}
		defer release()
		return m.create(id, create.DisplayName)
	}
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if b.engine != nil {
		// A cancelled request must never invalidate a durable grant.
		check, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		b.reconcile(check, "", false)
		cancel()
	}
	if method.Kind == hostapi.KindCommand && method.Name != hostapi.MethodBotTurnStart && method.Name != hostapi.MethodBotChatSend {
		release, err := c.Gate.HoldGeneration(ctx, method.Capability, ctx.Value(botGenerationKey{}).(uint64), slices.Concat(required, botRequired(method.Name))...)
		if err != nil {
			return nil, err
		}
		defer release()
	}
	if b.home == nil && (method.Capability == hostapi.CapBotMemoryRead || method.Capability == hostapi.CapBotMemoryWrite) {
		return nil, bot.ErrInvalid
	}
	document := bot.Memory
	if method.Name == hostapi.MethodBotSoulGet || method.Name == hostapi.MethodBotSoulUpdate {
		document = bot.Soul
	}
	switch r := p.(type) {
	case *hostapi.BotGetRequest:
		if method.Name == hostapi.MethodBotSkillList {
			items, err := b.home.ListSkills()
			if err != nil {
				return nil, err
			}
			out := hostapi.BotSkillListView{Skills: make([]hostapi.BotSkillInfo, len(items))}
			for i, v := range items {
				out.Skills[i] = hostapi.BotSkillInfo{Name: v.Name, Digest: v.Digest}
			}
			return out, nil
		}
		return b.view(), nil
	case *hostapi.BotSetEnabledRequest:
		if r.Enabled {
			err = b.enable(ctx, c)
		} else {
			err = b.disable(ctx)
		}
		return b.view(), err
	case *hostapi.BotMemoryGetRequest:
		doc, err := b.home.ReadDocument(document)
		return hostapi.BotMemoryView{Content: doc.Content, Digest: doc.Digest, Revision: doc.Revision}, err
	case *hostapi.BotMemoryUpdateRequest:
		doc, err := b.home.WriteDocument(document, r.ExpectedDigest, r.Content)
		return hostapi.BotMemoryUpdateResult{Digest: doc.Digest, Revision: doc.Revision}, err
	case *hostapi.BotSkillGetRequest:
		doc, err := b.home.ReadSkill(r.Name)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, session.ErrNotFound
		}
		return hostapi.BotSkillView{Name: r.Name, Content: doc.Content, Digest: doc.Digest}, err
	case *hostapi.BotSkillPutRequest:
		doc, err := b.home.PutSkill(r.Name, r.ExpectedDigest, r.Content)
		if r.ExpectedDigest != "" && errors.Is(err, fs.ErrNotExist) {
			return nil, bot.ErrConflict
		}
		return hostapi.BotSkillResult{Digest: doc.Digest}, err
	case *hostapi.BotSkillDeleteRequest:
		err := b.home.DeleteSkill(r.Name, r.ExpectedDigest)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, bot.ErrConflict
		}
		return hostapi.BotSkillResult{Digest: r.ExpectedDigest}, err
	}
	if b.engine == nil {
		return nil, hostapi.NewError(hostapi.CodePreconditionFailed, "bot is not enabled")
	}
	if b.authority.ClientID != c.ClientID {
		return nil, session.ErrBotAuthority
	}
	switch r := p.(type) {
	case *hostapi.BotBindingListRequest:
		bindings, err := b.bindings(ctx, c)
		if err != nil {
			return nil, err
		}
		out := hostapi.BotBindingListView{Bindings: make([]hostapi.BotBindingView, 0, len(bindings))}
		for _, v := range bindings {
			out.Bindings = append(out.Bindings, botBindingView(v))
		}
		return out, nil
	case *hostapi.BotBindingRevokeRequest:
		v, err := b.binding(ctx, c, r.BindingID)
		if err != nil {
			return nil, err
		}
		if v.State == "active" {
			v.State, v.Reason = "blocked", "binding_revoked"
			err = b.blockBinding(ctx, v, v.Reason)
		}
		return botBindingView(v), err
	case *hostapi.BotTurnGetRequest:
		return b.getTurn(ctx, c, r.TurnID)
	case *hostapi.BotTurnCancelRequest:
		t, err := b.engine.BotStore().BotTurn(ctx, r.TurnID)
		if err != nil {
			return nil, err
		}
		if t.AuthorityRevision != b.authority.Revision {
			return nil, session.ErrNotFound
		}
		if b.active != nil && b.active.id == t.ID && b.cancel("") {
			t.State = "cancelling"
		}
		return hostapi.BotTurnResult{TurnID: t.ID, State: t.State}, nil
	}
	if b.state != "ready" {
		return nil, session.ErrBotAuthority
	}
	switch r := p.(type) {
	case *hostapi.BotBindingPutRequest:
		v, err := b.putBinding(ctx, c, r.WorkspaceID)
		return botBindingView(v), err
	case *hostapi.BotTurnStartRequest:
		return b.startTurn(ctx, c, r.Input, r.BindingID, nil, effect, required)
	}
	return b.chatOperation(ctx, c, p, effect, required)
}

func botBindingView(v session.BotBinding) hostapi.BotBindingView {
	return hostapi.BotBindingView{BotID: v.BotID, BindingID: v.ID, WorkspaceID: v.WorkspaceID, State: v.State, Reason: v.Reason}
}

// Global command replay skips execute. A binding result includes a target ID,
// so recheck its present scope, even for an exact retry of an old operation.
func (m *botManager) authorizeBindingReplay(ctx context.Context, c *AuthenticatedClient, result string) error {
	var v hostapi.BotBindingView
	if json.Unmarshal([]byte(result), &v) != nil {
		return bot.ErrUnknown
	}
	b, err := m.lookup(v.BotID)
	if err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	current, err := b.binding(ctx, c, v.BindingID)
	if err != nil {
		return err
	}
	if current.WorkspaceID != v.WorkspaceID || current.AuthorityRevision != b.authority.Revision {
		return session.ErrNotFound
	}
	return nil
}

func holdBotReceipt(ctx context.Context, c *AuthenticatedClient, rec session.HostCommandReceipt) error {
	method, ok := hostapi.LookupMethod(rec.Method)
	if !ok || !hostapi.MethodAvailableAt(method, effectiveIPCMinor(ctx)) {
		return hostapi.NewError(hostapi.CodeNotSupported, "")
	}
	delivery, ok := ctx.Value(p4ReceiptDeliveryKey{}).(*p4ReceiptDelivery)
	if !ok || delivery.client != c || delivery.release != nil {
		return botError(session.ErrBotAuthority)
	}
	delivery.required = append(delivery.required, method.Capability)
	delivery.required = append(delivery.required, botRequired(method.Name)...)
	if method.Name == hostapi.MethodBotTurnStart {
		delivery.required = append(delivery.required, hostapi.CapBotMemoryRead)
	}
	var err error
	delivery.release, err = delivery.hold(ctx)
	return err
}
