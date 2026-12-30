package hostclient

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestBotSDKRequiresNegotiationGrantsAndExplicitIdentity(t *testing.T) {
	ctx := t.Context()
	tr := &p3cSDKTransport{}
	ref := hostapi.IPCCommandMeta{CommandNamespace: "issued-ns", CommandID: "chosen-id"}
	start := hostapi.BotTurnStartRequest{BotID: "muse", Input: "Hello"}
	for _, env := range []struct{ version, transport string }{
		{"1.14", hostapi.TransportDaemon}, {"1.15", hostapi.TransportEmbedded},
	} {
		c := p3cSDKClient(tr, env.version, env.transport, hostapi.SupportedCapabilities()...)
		if _, _, err := c.BotTurnStart(ctx, ref, start); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
			t.Fatalf("%+v: mutation: %v", env, err)
		}
		if _, err := c.BotList(ctx, hostapi.BotListRequest{}); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
			t.Fatalf("%+v: query: %v", env, err)
		}
	}
	c := p3cSDKClient(tr, "1.15", hostapi.TransportDaemon, hostapi.CapBotInteract, hostapi.CapBotInspect)
	c.handshake.Capabilities = append(c.handshake.Capabilities, hostapi.CapabilityStatus{Name: hostapi.CapBotMemoryRead, Supported: true, Available: true})
	if _, err := c.BotMemoryGet(ctx, hostapi.BotMemoryGetRequest{BotID: "muse"}); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Fatalf("inspect or interact must not authorize memory: %v", err)
	}
	if _, err := c.BotList(WithCommand(ctx, ref), hostapi.BotListRequest{}); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
		t.Fatalf("query accepted command metadata: %v", err)
	}
	if _, _, err := c.BotTurnStart(ctx, ref, start); hostapi.CodeOf(err) != hostapi.CodePermissionDenied || len(tr.calls) != 0 {
		t.Fatalf("a conversation could expose private memory: %v", err)
	}
	c = p3cSDKClient(tr, "1.15", hostapi.TransportDaemon, hostapi.CapBotInteract, hostapi.CapBotInspect, hostapi.CapBotMemoryRead)
	c.handshake.Capabilities = append(c.handshake.Capabilities, hostapi.CapabilityStatus{Name: hostapi.CapBotManage, Supported: true, Available: true})
	for _, invalid := range []hostapi.IPCCommandMeta{{}, {CommandID: ref.CommandID}, {CommandNamespace: ref.CommandNamespace}, {CommandNamespace: ref.CommandNamespace, CommandID: " id"}} {
		if _, _, err := c.BotTurnStart(ctx, invalid, start); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
			t.Fatalf("bad command metadata accepted: %v", err)
		}
	}
	constrained := ref
	constrained.RequiredCapabilities = []string{hostapi.CapBotManage}
	if _, _, err := c.BotTurnStart(ctx, constrained, start); hostapi.CodeOf(err) != hostapi.CodePermissionDenied || len(tr.calls) != 0 {
		t.Fatalf("unauthorized requests reached transport: %v %v", tr.calls, err)
	}
	tr.result = json.RawMessage(`{"turnId":"t","state":"running"}`)
	tr.receipt = &hostapi.CommandReceipt{CommandNamespace: ref.CommandNamespace, CommandID: "different-id", Durability: hostapi.ReceiptDurabilityDurable, Phase: hostapi.PhaseSettled, Outcome: hostapi.OutcomeSucceeded}
	if out, _, err := c.BotTurnStart(ctx, ref, start); hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown || out.TurnID != "" || len(tr.calls) != 1 {
		t.Fatalf("mismatched receipt became admission or retried: %+v %v %v", out, err, tr.calls)
	}
}

func TestGoalSDKNegotiationAndGrants(t *testing.T) {
	ctx := t.Context()
	tr := &p3cSDKTransport{}
	ref := hostapi.IPCCommandMeta{CommandNamespace: "issued", CommandID: "chosen"}
	control := hostapi.GoalControlRequest{BotID: "muse", GoalID: "g", Revision: 7}
	get := hostapi.GoalGetRequest{BotID: "muse", GoalID: "g"}
	grants := []string{hostapi.CapGoalManage, hostapi.CapGoalAuthorize, hostapi.CapBotInteract, hostapi.CapBotMemoryRead, hostapi.CapGoalInspect}
	for _, env := range []struct{ version, transport string }{
		{"1.15", hostapi.TransportDaemon}, {"1.16", hostapi.TransportEmbedded},
	} {
		c := p3cSDKClient(tr, env.version, env.transport, grants...)
		if _, _, err := c.GoalResume(ctx, ref, control); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
			t.Fatalf("%+v: resume: %v", env, err)
		}
		if _, err := c.GoalGet(ctx, get); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
			t.Fatalf("%+v: get: %v", env, err)
		}
	}
	for i, denied := range grants {
		c := p3cSDKClient(tr, "1.16", hostapi.TransportDaemon, grants...)
		c.handshake.Capabilities[i].Permitted = false
		if denied == hostapi.CapGoalInspect {
			if _, err := c.GoalBudgetGet(ctx, get); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
				t.Fatalf("manage and authorize exposed budget: %v", err)
			}
			continue
		}
		if _, _, err := c.GoalAuthorize(ctx, ref, control); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
			t.Fatalf("authorize without %s: %v", denied, err)
		}
		if _, _, err := c.GoalResume(ctx, ref, control); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
			t.Fatalf("resume without %s: %v", denied, err)
		}
		if denied != hostapi.CapGoalAuthorize {
			if _, _, err := c.GoalCreate(ctx, ref, hostapi.GoalCreateRequest{BotID: "muse"}); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
				t.Fatalf("draft without %s: %v", denied, err)
			}
		}
	}
	c := p3cSDKClient(tr, "1.16", hostapi.TransportDaemon, hostapi.CapGoalManage, hostapi.CapGoalInspect)
	if _, _, err := c.GoalBudgetUpdate(ctx, ref, hostapi.GoalBudgetUpdateRequest{BotID: "muse", GoalID: "g", Revision: 7}); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("budget increase without authorize: %v", err)
	}
	if _, _, err := c.GoalEffectResolve(ctx, ref, hostapi.GoalEffectResolveRequest{BotID: "muse", GoalID: "g", Revision: 7}); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("effect resolution without authorize: %v", err)
	}
	if _, err := c.GoalEffects(WithCommand(ctx, ref), get); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
		t.Fatalf("effect query accepted command metadata: %v", err)
	}
	if _, _, err := c.GoalEffectInspect(ctx, hostapi.IPCCommandMeta{CommandID: "chosen"}, control); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
		t.Fatalf("inspection accepted incomplete identity: %v", err)
	}
	ref.RequiredCapabilities = []string{hostapi.CapGoalAuthorize}
	if _, _, err := c.GoalCancel(ctx, ref, control); hostapi.CodeOf(err) != hostapi.CodeNotSupported || len(tr.calls) != 0 {
		t.Fatalf("unauthorized request reached transport: %v %v", tr.calls, err)
	}
}

func TestGoalSDKDraftNeedsMatchingReceipt(t *testing.T) {
	ref := hostapi.IPCCommandMeta{CommandNamespace: "issued", CommandID: "chosen"}
	tr := &p3cSDKTransport{
		result:  json.RawMessage(`{"botId":"muse","goalId":"g","state":"draft","revision":1}`),
		receipt: &hostapi.CommandReceipt{CommandNamespace: "other", CommandID: ref.CommandID, Durability: hostapi.ReceiptDurabilityDurable, Phase: hostapi.PhaseSettled, Outcome: hostapi.OutcomeSucceeded},
	}
	c := p3cSDKClient(tr, "1.16", hostapi.TransportDaemon, hostapi.CapGoalManage, hostapi.CapBotInteract, hostapi.CapBotMemoryRead)
	create := hostapi.GoalCreateRequest{
		BotID: "muse", Mode: "watch", Source: "turn-session", EventType: "run.completed", Objective: "check results",
		Acceptance: hostapi.GoalAcceptance{RequiredKeys: []string{"report"}, Verification: true},
		Limits:     hostapi.CampaignLimits{Attempts: 2, Requests: 4, Tools: 8, ActiveMS: 10000, DeadlineMS: 2000000000000},
	}
	bound := create
	bound.BindingID = "binding"
	c.handshake.Capabilities = append(c.handshake.Capabilities, hostapi.CapabilityStatus{Name: hostapi.CapEventsHistory, Supported: true, Available: true})
	if _, _, err := c.GoalCreate(t.Context(), ref, bound); hostapi.CodeOf(err) != hostapi.CodePermissionDenied || len(tr.calls) != 0 {
		t.Fatalf("workspace Watch without event history reached transport: %v", err)
	}
	invalid := create
	invalid.Objective = "private-objective\xff"
	if _, _, err := c.GoalCreate(t.Context(), ref, invalid); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument || len(tr.calls) != 0 {
		t.Fatalf("invalid UTF-8 was silently replaced in the draft: %v", err)
	}
	if out, receipt, err := c.GoalCreate(t.Context(), ref, create); hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown || receipt != nil || out.GoalID != "" || len(tr.calls) != 1 {
		t.Fatalf("mismatched namespace became admission or retried: %+v %v %v", out, err, tr.calls)
	}
	var sent hostapi.GoalCreateRequest
	if err := json.Unmarshal(tr.raw, &sent); err != nil || sent.Source != create.Source || sent.EventType != create.EventType || sent.Limits != create.Limits || !sent.Acceptance.Verification || len(sent.Acceptance.RequiredKeys) != 1 || sent.Acceptance.RequiredKeys[0] != "report" {
		t.Fatalf("watch draft lost source, acceptance or budget: %+v %v", sent, err)
	}
}

func TestGoalSDKEffectResolutionPreservesInspectionTarget(t *testing.T) {
	ctx := t.Context()
	tr := &p3cSDKTransport{result: json.RawMessage(`{"effects":[{"attemptId":"a1","executionId":"x2","outcome":"outcome_unknown","disposition":"external_unknown"}]}`)}
	c := p3cSDKClient(tr, "1.16", hostapi.TransportDaemon, hostapi.CapGoalInspect, hostapi.CapGoalAuthorize)
	get := hostapi.GoalGetRequest{BotID: "muse", GoalID: "g"}
	inventory, err := c.GoalEffects(ctx, get)
	if err != nil || len(inventory.Effects) != 1 || inventory.Effects[0].Disposition != "external_unknown" || inventory.Effects[0].Resolution != "" {
		t.Fatalf("unresolved effect lost: %+v %v", inventory, err)
	}
	effect := inventory.Effects[0]
	ref := hostapi.IPCCommandMeta{CommandNamespace: "issued", CommandID: "resolve-x2"}
	tr.receipt = &hostapi.CommandReceipt{CommandNamespace: ref.CommandNamespace, CommandID: ref.CommandID, Durability: hostapi.ReceiptDurabilityDurable, Phase: hostapi.PhaseSettled, Outcome: hostapi.OutcomeSucceeded}
	tr.result = json.RawMessage(`{"botId":"muse","goalId":"g","state":"blocked","revision":8}`)
	request := hostapi.GoalEffectResolveRequest{BotID: get.BotID, GoalID: get.GoalID, Revision: 7, AttemptID: effect.AttemptID, ExecutionID: effect.ExecutionID, Resolution: "not_applied"}
	result, receipt, err := c.GoalEffectResolve(ctx, ref, request)
	if err != nil || receipt == nil || result.State != "blocked" || result.Revision != 8 || len(tr.calls) != 2 || tr.calls[1] != hostapi.MethodGoalEffectResolve {
		t.Fatalf("effect acknowledgement became a retry or lost its receipt: %+v %v %v", result, tr.calls, err)
	}
	var sent hostapi.GoalEffectResolveRequest
	if json.Unmarshal(tr.raw, &sent) != nil || sent != request || sent.AttemptID != "a1" || sent.ExecutionID != "x2" {
		t.Fatalf("incorrect effect or revision acknowledged: %+v", sent)
	}
}

func TestGoalSDKHistoryKeepsCursorAndEvidence(t *testing.T) {
	tr := &p3cSDKTransport{result: json.RawMessage(`{"attempts":[{"attemptId":"a","ordinal":8,"decision":"blocked","evidence":3}],"next":8}`)}
	c := p3cSDKClient(tr, "1.16", hostapi.TransportDaemon, hostapi.CapGoalInspect)
	page := hostapi.GoalHistoryRequest{BotID: "muse", GoalID: "g", After: 7, Limit: 1}
	for i, tc := range []struct {
		method string
		query  func(context.Context, hostapi.GoalHistoryRequest) (hostapi.GoalHistoryView, error)
	}{
		{hostapi.MethodGoalAttempts, c.GoalAttempts},
		{hostapi.MethodGoalEvidence, c.GoalEvidence},
		{hostapi.MethodGoalDecisions, c.GoalDecisions},
	} {
		view, err := tc.query(t.Context(), page)
		if err != nil || view.Next != 8 || len(view.Attempts) != 1 || view.Attempts[0].Decision != "blocked" || view.Attempts[0].Evidence != 3 {
			t.Fatalf("%s lost history: %+v %v", tc.method, view, err)
		}
		var sent hostapi.GoalHistoryRequest
		if json.Unmarshal(tr.raw, &sent) != nil || sent != page || len(tr.calls) != i+1 || tr.calls[i] != tc.method {
			t.Fatalf("%s changed history projection or cursor: %+v %v", tc.method, sent, tr.calls)
		}
	}
}
