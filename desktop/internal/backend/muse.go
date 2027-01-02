package backend

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"slices"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

// Muse never uses a workspace attachment. The bridge accepts only the closed
// operation table below; it cannot forward arbitrary IPC names or credentials.
type MuseAccess struct {
	External   bool                `json:"external,omitempty"`
	Generation string              `json:"generation"`
	Namespace  string              `json:"namespace"`
	ClientID   string              `json:"clientId,omitempty"`
	Version    string              `json:"version"`
	Missing    map[string][]string `json:"missing"`
}
type MuseRequest struct {
	Generation string          `json:"generation"`
	Operation  string          `json:"operation"`
	CommandID  string          `json:"commandId,omitempty"`
	Body       json.RawMessage `json:"body"`
}
type MuseResponse struct {
	Data        json.RawMessage `json:"data,omitempty"`
	Code        string          `json:"code,omitempty"`
	Unconfirmed bool            `json:"unconfirmed,omitempty"`
}

type museOperation struct {
	method  string
	durable bool
	invoke  func(context.Context, *hostclient.Client, MuseRequest) (any, error)
}

func museDecode[T any](raw json.RawMessage) (T, error) {
	var v T
	if len(raw) == 0 || len(raw) > hostapi.MaxRequestBytes || raw[0] != '{' {
		return v, hostapi.NewError(hostapi.CodeInvalidArgument, "")
	}
	// Do not turn omitted/null values into an owner's explicit clear,
	// create or restore when the SDK re-encodes the typed request.
	var fields []string
	switch any(v).(type) {
	case hostapi.BotMemoryUpdateRequest:
		fields = []string{"content"}
	case hostapi.BotSkillPutRequest:
		fields = []string{"content", "expectedDigest"}
	case hostapi.BotChatArchiveRequest:
		fields = []string{"archived"}
	case hostapi.NotificationChannelPutRequest:
		fields = []string{"expectedRevision"}
	case hostapi.MergeDecision:
		fields = []string{"expectedRevision", "expectedFence"}
	case hostapi.PrepareEnvelopeRequest:
		fields = []string{"expectedRevision", "spec"}
	case hostapi.OrderCASV2:
		fields = []string{"expectedRevision", "expectedDigest"}
	case hostapi.EnvelopeCAS:
		fields = []string{"expectedRevision", "expectedDigest", "external"}
	case hostapi.GoalBudgetUpdateRequestV2:
		fields = []string{"expectedRevision", "expectedDigest", "before", "after"}
	case hostapi.MergeResolution:
		fields = []string{"expectedFence"}
	}
	if fields != nil {
		var p map[string]json.RawMessage
		if json.Unmarshal(raw, &p) != nil {
			return v, hostapi.NewError(hostapi.CodeInvalidArgument, "")
		}
		for _, field := range fields {
			if len(p[field]) == 0 || bytes.Equal(p[field], []byte("null")) {
				return v, hostapi.NewError(hostapi.CodeInvalidArgument, "")
			}
		}
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&v) != nil || dec.Decode(new(any)) != io.EOF {
		return v, hostapi.NewError(hostapi.CodeInvalidArgument, "")
	}
	return v, nil
}

func museRead[P, R any](method string, call func(*hostclient.Client, context.Context, P) (R, error)) museOperation {
	return museOperation{method: method, invoke: func(ctx context.Context, c *hostclient.Client, r MuseRequest) (any, error) {
		p, err := museDecode[P](r.Body)
		if err != nil {
			return nil, err
		}
		return call(c, ctx, p)
	}}
}
func museWrite[P, R any](method string, call func(*hostclient.Client, context.Context, hostapi.IPCCommandMeta, P) (R, *hostapi.CommandReceipt, error)) museOperation {
	return museOperation{method: method, durable: true, invoke: func(ctx context.Context, c *hostclient.Client, r MuseRequest) (any, error) {
		p, err := museDecode[P](r.Body)
		if err != nil {
			return nil, err
		}
		v, _, err := call(c, ctx, hostapi.IPCCommandMeta{CommandNamespace: c.Handshake().CommandNamespace, CommandID: r.CommandID}, p)
		return v, err
	}}
}

var museOperations = map[string]museOperation{
	"GoalCreateV2":           museWrite(hostapi.MethodGoalCreateV2, (*hostclient.Client).GoalCreateV2),
	"DispatchPrepareOrderV2": museWrite(hostapi.MethodDispatchPrepareOrderV2, (*hostclient.Client).DispatchPrepareOrderV2),
	"DispatchWorkOrderV2":    museRead(hostapi.MethodDispatchWorkOrderV2, (*hostclient.Client).DispatchWorkOrderV2),
	"DispatchAuthorizeV2":    museWrite(hostapi.MethodDispatchAuthorizeV2, (*hostclient.Client).DispatchAuthorizeV2),
	"DispatchRevokeV2":       museWrite(hostapi.MethodDispatchRevokeV2, (*hostclient.Client).DispatchRevokeV2),
	"DispatchStartV2":        museWrite(hostapi.MethodDispatchStartV2, (*hostclient.Client).DispatchStartV2),
	"DispatchEvidenceV2":     museRead(hostapi.MethodDispatchEvidenceV2, (*hostclient.Client).DispatchEvidenceV2),
	"GoalBudgetUpdateV2":     museWrite(hostapi.MethodGoalBudgetUpdateV2, (*hostclient.Client).GoalBudgetUpdateV2),
	"DelegationPrepare":      museWrite(hostapi.MethodDelegationPrepare, (*hostclient.Client).DelegationPrepare),
	"DelegationAuthorize":    museWrite(hostapi.MethodDelegationAuthorize, (*hostclient.Client).DelegationAuthorize),
	"DelegationRevoke":       museWrite(hostapi.MethodDelegationRevoke, (*hostclient.Client).DelegationRevoke),
	"DelegationList":         museRead(hostapi.MethodDelegationList, (*hostclient.Client).DelegationList),
	"GoalGetV2":              museRead(hostapi.MethodGoalGetV2, (*hostclient.Client).GoalGetV2),
	"GoalBudgetGetV2":        museRead(hostapi.MethodGoalBudgetGetV2, (*hostclient.Client).GoalBudgetGetV2),

	"BotSoulGet":                 museRead(hostapi.MethodBotSoulGet, (*hostclient.Client).BotSoulGet),
	"BotSoulUpdate":              museWrite(hostapi.MethodBotSoulUpdate, (*hostclient.Client).BotSoulUpdate),
	"BotSkillList":               museRead(hostapi.MethodBotSkillList, (*hostclient.Client).BotSkillList),
	"BotSkillGet":                museRead(hostapi.MethodBotSkillGet, (*hostclient.Client).BotSkillGet),
	"BotSkillPut":                museWrite(hostapi.MethodBotSkillPut, (*hostclient.Client).BotSkillPut),
	"BotSkillDelete":             museWrite(hostapi.MethodBotSkillDelete, (*hostclient.Client).BotSkillDelete),
	"BotChatList":                museRead(hostapi.MethodBotChatList, (*hostclient.Client).BotChatList),
	"BotChatCreate":              museWrite(hostapi.MethodBotChatCreate, (*hostclient.Client).BotChatCreate),
	"BotChatArchive":             museWrite(hostapi.MethodBotChatArchive, (*hostclient.Client).BotChatArchive),
	"BotChatDelete":              museWrite(hostapi.MethodBotChatDelete, (*hostclient.Client).BotChatDelete),
	"BotChatSend":                museWrite(hostapi.MethodBotChatSend, (*hostclient.Client).BotChatSend),
	"BotChatHistory":             museRead(hostapi.MethodBotChatHistory, (*hostclient.Client).BotChatHistory),
	"NotificationList":           museRead(hostapi.MethodNotificationList, (*hostclient.Client).NotificationList),
	"NotificationGet":            museRead(hostapi.MethodNotificationGet, (*hostclient.Client).NotificationGet),
	"NotificationRetry":          museWrite(hostapi.MethodNotificationRetry, (*hostclient.Client).NotificationRetry),
	"NotificationChannels":       museRead(hostapi.MethodNotificationChannels, (*hostclient.Client).NotificationChannels),
	"NotificationChannelPut":     museWrite(hostapi.MethodNotificationChannelPut, (*hostclient.Client).NotificationChannelPut),
	"NotificationChannelDisable": museWrite(hostapi.MethodNotificationChannelDisable, (*hostclient.Client).NotificationChannelDisable),
	"NotificationChannelTest":    museWrite(hostapi.MethodNotificationChannelTest, (*hostclient.Client).NotificationChannelTest),
	"BotList":                    museRead(hostapi.MethodBotList, (*hostclient.Client).BotList),
	"BotGet":                     museRead(hostapi.MethodBotGet, (*hostclient.Client).BotGet),
	"BotCreate":                  museWrite(hostapi.MethodBotCreate, (*hostclient.Client).BotCreate),
	"BotSetEnabled":              museWrite(hostapi.MethodBotSetEnabled, (*hostclient.Client).BotSetEnabled),
	"BotTurnStart":               museWrite(hostapi.MethodBotTurnStart, (*hostclient.Client).BotTurnStart),
	"BotTurnGet":                 museRead(hostapi.MethodBotTurnGet, (*hostclient.Client).BotTurnGet),
	"BotTurnCancel":              museWrite(hostapi.MethodBotTurnCancel, (*hostclient.Client).BotTurnCancel),
	"BotMemoryGet":               museRead(hostapi.MethodBotMemoryGet, (*hostclient.Client).BotMemoryGet),
	"BotMemoryUpdate":            museWrite(hostapi.MethodBotMemoryUpdate, (*hostclient.Client).BotMemoryUpdate),
	"BotBindingList":             museRead(hostapi.MethodBotBindingList, (*hostclient.Client).BotBindingList),
	"BotBindingPut":              museWrite(hostapi.MethodBotBindingPut, (*hostclient.Client).BotBindingPut),
	"BotBindingRevoke":           museWrite(hostapi.MethodBotBindingRevoke, (*hostclient.Client).BotBindingRevoke),
	"GoalCreate":                 museWrite(hostapi.MethodGoalCreate, (*hostclient.Client).GoalCreate),
	"GoalCreateDelivery":         museWrite(hostapi.MethodGoalCreateDelivery, (*hostclient.Client).GoalCreateDelivery),
	"GoalAuthorize":              museWrite(hostapi.MethodGoalAuthorize, (*hostclient.Client).GoalAuthorize),
	"GoalPause":                  museWrite(hostapi.MethodGoalPause, (*hostclient.Client).GoalPause),
	"GoalResume":                 museWrite(hostapi.MethodGoalResume, (*hostclient.Client).GoalResume),
	"GoalCancel":                 museWrite(hostapi.MethodGoalCancel, (*hostclient.Client).GoalCancel),
	"GoalGet":                    museRead(hostapi.MethodGoalGet, (*hostclient.Client).GoalGet),
	"GoalList":                   museRead(hostapi.MethodGoalList, (*hostclient.Client).GoalList),
	"GoalAttempts":               museRead(hostapi.MethodGoalAttempts, (*hostclient.Client).GoalAttempts),
	"GoalEvidence":               museRead(hostapi.MethodGoalEvidence, (*hostclient.Client).GoalEvidence),
	"GoalDecisions":              museRead(hostapi.MethodGoalDecisions, (*hostclient.Client).GoalDecisions),
	"GoalBudgetGet":              museRead(hostapi.MethodGoalBudgetGet, (*hostclient.Client).GoalBudgetGet),
	"GoalBudgetUpdate":           museWrite(hostapi.MethodGoalBudgetUpdate, (*hostclient.Client).GoalBudgetUpdate),
	"GoalEffects":                museRead(hostapi.MethodGoalEffects, (*hostclient.Client).GoalEffects),
	"GoalEffectInspect":          museWrite(hostapi.MethodGoalEffectInspect, (*hostclient.Client).GoalEffectInspect),
	"GoalEffectResolve":          museWrite(hostapi.MethodGoalEffectResolve, (*hostclient.Client).GoalEffectResolve),
	"SessionContinuousGet":       museRead(hostapi.MethodSessionContinuousGet, (*hostclient.Client).SessionContinuousGet),
	"SessionContinuousSet":       museWrite(hostapi.MethodSessionContinuousSet, (*hostclient.Client).SessionContinuousSet),
	"CardList":                   museRead(hostapi.MethodCardList, (*hostclient.Client).CardList),
	"CardGet":                    museRead(hostapi.MethodCardGet, (*hostclient.Client).CardGet),
	"CardAnswer":                 museWrite(hostapi.MethodCardAnswer, (*hostclient.Client).CardAnswer),
	"CardCancel":                 museWrite(hostapi.MethodCardCancel, (*hostclient.Client).CardCancel),
	"CardDecision":               museRead(hostapi.MethodCardDecision, (*hostclient.Client).CardDecision),
	"RoutineProposals":           museRead(hostapi.MethodRoutineProposals, (*hostclient.Client).RoutineProposals),
	"RoutineProposal":            museRead(hostapi.MethodRoutineProposal, (*hostclient.Client).RoutineProposal),
	"RoutineApprove":             museWrite(hostapi.MethodRoutineApprove, (*hostclient.Client).RoutineApprove),
	"RoutineReject":              museWrite(hostapi.MethodRoutineReject, (*hostclient.Client).RoutineReject),
	"RoutineList":                museRead(hostapi.MethodRoutineList, (*hostclient.Client).RoutineList),
	"RoutineGet":                 museRead(hostapi.MethodRoutineGet, (*hostclient.Client).RoutineGet),
	"RoutineEnable":              museWrite(hostapi.MethodRoutineEnable, (*hostclient.Client).RoutineEnable),
	"RoutinePause":               museWrite(hostapi.MethodRoutinePause, (*hostclient.Client).RoutinePause),
	"RoutineDisable":             museWrite(hostapi.MethodRoutineDisable, (*hostclient.Client).RoutineDisable),
	"RoutineRevoke":              museWrite(hostapi.MethodRoutineRevoke, (*hostclient.Client).RoutineRevoke),
	"RoutineHistory":             museRead(hostapi.MethodRoutineHistory, (*hostclient.Client).RoutineHistory),
	"BotWorkspaceList":           museRead(hostapi.MethodBotWorkspaceList, (*hostclient.Client).BotWorkspaceList),
	"DispatchHarnesses":          museRead(hostapi.MethodDispatchHarnesses, (*hostclient.Client).DispatchHarnesses),
	"DispatchGet":                museRead(hostapi.MethodDispatchGet, (*hostclient.Client).DispatchGet),
	"DispatchList":               museRead(hostapi.MethodDispatchList, (*hostclient.Client).DispatchList),
	"DispatchWorkOrder":          museRead(hostapi.MethodDispatchWorkOrder, (*hostclient.Client).DispatchWorkOrder),
	"DispatchEvidence":           museRead(hostapi.MethodDispatchEvidence, (*hostclient.Client).DispatchEvidence),
	"DispatchEffects":            museRead(hostapi.MethodDispatchEffects, (*hostclient.Client).DispatchEffects),
	"DispatchHistory":            museRead(hostapi.MethodDispatchHistory, (*hostclient.Client).DispatchHistory),
	"DispatchPrepareOrder":       museWrite(hostapi.MethodDispatchPrepareOrder, (*hostclient.Client).DispatchPrepareOrder),
	"DispatchAuthorize":          museWrite(hostapi.MethodDispatchAuthorize, (*hostclient.Client).DispatchAuthorize),
	"DispatchRevoke":             museWrite(hostapi.MethodDispatchRevoke, (*hostclient.Client).DispatchRevoke),
	"DispatchInstruction":        museWrite(hostapi.MethodDispatchInstruction, (*hostclient.Client).DispatchInstruction),
	"DispatchProbe":              museWrite(hostapi.MethodDispatchProbe, (*hostclient.Client).DispatchProbe),
	"RosterAppoint":              museWrite(hostapi.MethodRosterAppoint, (*hostclient.Client).RosterAppoint),
	"RosterClone":                museWrite(hostapi.MethodRosterClone, (*hostclient.Client).RosterClone),
	"RosterUpdate":               museWrite(hostapi.MethodRosterUpdate, (*hostclient.Client).RosterUpdate),
	"RosterArchive":              museWrite(hostapi.MethodRosterArchive, (*hostclient.Client).RosterArchive),
	"RosterList":                 museRead(hostapi.MethodRosterList, (*hostclient.Client).RosterList),
	"DispatchStartBatch":         museWrite(hostapi.MethodDispatchStartBatch, (*hostclient.Client).DispatchStartBatch),
	"DispatchStart":              museWrite(hostapi.MethodDispatchStart, (*hostclient.Client).DispatchStart),
	"DispatchSteer":              museWrite(hostapi.MethodDispatchSteer, (*hostclient.Client).DispatchSteer),
	"DispatchCancel":             museWrite(hostapi.MethodDispatchCancel, (*hostclient.Client).DispatchCancel),
	"DispatchEffectResolve":      museWrite(hostapi.MethodDispatchEffectResolve, (*hostclient.Client).DispatchEffectResolve),
	"DispatchMerge":              museWrite(hostapi.MethodDispatchMerge, (*hostclient.Client).DispatchMerge),
	"DispatchMerges":             museRead(hostapi.MethodDispatchMerges, (*hostclient.Client).DispatchMerges),
	"DispatchCancelMerge":        museWrite(hostapi.MethodDispatchCancelMerge, (*hostclient.Client).DispatchCancelMerge),
	"DispatchResolveMerge":       museWrite(hostapi.MethodDispatchResolveMerge, (*hostclient.Client).DispatchResolveMerge),
	"DispatchAnswerPermission":   museRead(hostapi.MethodDispatchAnswerPermission, (*hostclient.Client).DispatchAnswerPermission),
	"Workspaces":                 museRead(hostapi.MethodWorkspaceList, museWorkspaces),
	"Receipt":                    museRead(hostapi.MethodCommandReceipt, museReceipt),
}

type museWorkspace struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	State   string `json:"state"`
	Trusted bool   `json:"trusted"`
}

func museWorkspaces(c *hostclient.Client, ctx context.Context, _ struct{}) ([]museWorkspace, error) {
	page, err := c.WorkspaceList(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]museWorkspace, 0, len(page.Workspaces))
	for _, v := range page.Workspaces {
		out = append(out, museWorkspace{v.Workspace.WorkspaceID, v.Workspace.DisplayName, v.State, v.Workspace.Trusted})
	}
	return out, nil
}

type museIdentity struct {
	Namespace string `json:"namespace"`
	ID        string `json:"id"`
}
type museSettlement struct {
	Phase   string `json:"phase"`
	Outcome string `json:"outcome"`
}

func museReceipt(c *hostclient.Client, ctx context.Context, p museIdentity) (museSettlement, error) {
	if !hostapi.ValidP4ID(p.Namespace) || !hostapi.ValidP4ID(p.ID) {
		return museSettlement{}, hostapi.NewError(hostapi.CodeInvalidArgument, "")
	}
	rec, err := c.CommandReceipt(ctx, hostapi.ReceiptRequest{CommandNamespace: p.Namespace, CommandID: p.ID})
	if err != nil {
		return museSettlement{}, err
	}
	if rec.CommandID != p.ID || rec.CommandNamespace != p.Namespace {
		return museSettlement{}, hostapi.NewError(hostapi.CodeReconciliationRequired, "")
	}
	return museSettlement{string(rec.Phase), string(rec.Outcome)}, nil
}

func museMissing(c *hostclient.Client, op museOperation) []string {
	m, ok := hostapi.LookupMethod(op.method)
	_, minor, err := hostapi.ParseVersion(c.Handshake().HostAPI)
	if !ok || err != nil || !hostapi.MethodAvailableAt(m, minor) {
		return []string{"Host " + m.Since}
	}
	caps := []string{m.Capability}
	caps = append(caps, hostapi.DispatchRequired(m.Name)...)
	caps = append(caps, hostapi.SentinelRequired(m.Name)...)
	caps = append(caps, hostapi.BotChatRequired(m.Name)...)
	switch m.Name {
	case hostapi.MethodBotTurnStart, hostapi.MethodBotTurnGet:
		caps = append(caps, hostapi.CapBotMemoryRead)
	case hostapi.MethodGoalCreate:
		caps = append(caps, hostapi.CapBotInteract, hostapi.CapBotMemoryRead)
	case hostapi.MethodGoalCreateV2, hostapi.MethodGoalCreateDelivery, hostapi.MethodGoalBudgetUpdateV2:
		caps = append(caps, hostapi.CapGoalAuthorize)
	case hostapi.MethodGoalAuthorize, hostapi.MethodGoalResume:
		caps = append(caps, hostapi.CapBotInteract, hostapi.CapBotMemoryRead, hostapi.CapGoalManage, hostapi.CapGoalAuthorize)
	}
	var missing []string
	for _, cap := range caps {
		v := c.Capability(cap)
		if (!v.Supported || !v.Permitted || !v.Available) && !slices.Contains(missing, cap) {
			missing = append(missing, cap)
		}
	}
	return missing
}

var errMuseChanged = errors.New("Muse connection changed")

// Use the authenticated global control transport. A fresh handshake catches
// grant changes even if no workspace is attached. Never repair an old request
// by switching identities. The epoch contains no token or filesystem path.
func (d *daemonConn) museConnection(ctx context.Context) (*hostclient.Client, MuseAccess, error) {
	d.mu.Lock()
	t, epoch, id, instance := d.transport, d.controlEpoch, d.record.ClientID, d.endpoint.ServerInstanceID
	d.mu.Unlock()
	if t == nil {
		return nil, MuseAccess{}, errMuseChanged
	}
	c, err := hostclient.Dial(ctx, t, hostClientName, HostClientVersion)
	if err != nil {
		return nil, MuseAccess{}, err
	}
	hs := c.Handshake()
	if instance == "" || hs.ServerInstanceID != instance || hs.Transport != hostapi.TransportDaemon {
		return nil, MuseAccess{}, errMuseChanged
	}
	payload, err := json.Marshal([]any{epoch, hs.HostAPI, instance, hs.CommandNamespace, hs.Capabilities})
	if err != nil {
		return nil, MuseAccess{}, err
	}
	digest := sha256.Sum256(payload)
	return c, MuseAccess{Generation: hex.EncodeToString(digest[:]), Namespace: hs.CommandNamespace, ClientID: id, Version: hs.HostAPI}, nil
}

func (r *Runtime) MuseAccess(ctx context.Context) (MuseAccess, error) {
	if _, _, err := r.daemon.client(ctx); err != nil {
		return MuseAccess{}, errors.New(string(hostapi.CodeOf(err)))
	}
	c, a, err := r.daemon.museConnection(ctx)
	if err != nil {
		return MuseAccess{}, errors.New(string(hostapi.CodeOf(err)))
	}
	a.External = true
	for _, cap := range []string{hostapi.CapDispatchExternal, hostapi.CapExternalHarness, hostapi.CapDaemonDetach} {
		grant := c.Capability(cap)
		if !grant.Available || !grant.Permitted || !grant.Supported {
			a.External = false
			break
		}
	}
	a.Missing = make(map[string][]string)
	for name, op := range museOperations {
		if missed := museMissing(c, op); len(missed) > 0 {
			a.Missing[name] = missed
		}
	}
	return a, nil
}

func (r *Runtime) MuseCall(ctx context.Context, req MuseRequest) (MuseResponse, error) {
	op, ok := museOperations[req.Operation]
	if !ok || op.durable && !hostapi.ValidP4ID(req.CommandID) || !op.durable && req.CommandID != "" {
		return MuseResponse{Code: "INVALID_ARGUMENT"}, nil
	}
	c, a, err := r.daemon.museConnection(ctx)
	if err != nil || a.Generation != req.Generation {
		return MuseResponse{Code: "CONNECTION_CHANGED"}, nil
	}
	if len(museMissing(c, op)) > 0 {
		return MuseResponse{Code: "PERMISSION_DENIED"}, nil
	}
	value, err := op.invoke(ctx, c, req)
	if err != nil {
		he, typed := hostapi.AsError(err)
		uncertain := op.durable && (!typed || he.Retry == hostapi.RetryAfterReconcile || he.Code == hostapi.CodeUnavailable || he.Code == hostapi.CodeOutcomeUnknown || ctx.Err() != nil)
		return MuseResponse{Code: string(hostapi.CodeOf(err)), Unconfirmed: uncertain}, nil
	}
	_, after, err := r.daemon.museConnection(ctx)
	if err != nil || after.Generation != a.Generation {
		return MuseResponse{Code: "CONNECTION_CHANGED", Unconfirmed: op.durable}, nil
	}
	data, err := json.Marshal(value)
	if err != nil {
		return MuseResponse{Code: "INVALID_RESPONSE", Unconfirmed: op.durable}, nil
	}
	return MuseResponse{Data: data}, nil
}
