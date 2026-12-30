package hostclient

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestSentinelSDKRejectsLegacyAndIncompleteAuthorityBeforeDispatch(t *testing.T) {
	ctx := t.Context()
	tr := &p3cSDKTransport{}
	ref := hostapi.IPCCommandMeta{CommandNamespace: "issued", CommandID: "op"}
	card := hostapi.CardGetRequest{BotID: "muse", CardID: "c"}
	channel := hostapi.NotificationChannelRequest{BotID: "muse", ChannelID: "ch", ExpectedRevision: 1}
	for _, env := range []struct{ version, transport string }{{"1.16", hostapi.TransportDaemon}, {"1.17", hostapi.TransportEmbedded}} {
		c := p3cSDKClient(tr, env.version, env.transport, hostapi.SupportedCapabilities()...)
		if _, err := c.CardGet(ctx, card); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
			t.Fatalf("legacy read: %v", err)
		}
		if _, _, err := c.NotificationChannelTest(ctx, ref, channel); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
			t.Fatalf("legacy side effect: %v", err)
		}
	}
	grants := []string{hostapi.CapRoutineManage, hostapi.CapRoutineRead, hostapi.CapRoutineApprove, hostapi.CapGoalManage, hostapi.CapGoalAuthorize, hostapi.CapBotInteract, hostapi.CapBotMemoryRead}
	for i, denied := range grants {
		c := p3cSDKClient(tr, "1.17", hostapi.TransportDaemon, grants...)
		c.handshake.Capabilities[i].Permitted = false
		_, _, err := c.RoutineEnable(ctx, ref, hostapi.RoutineControlRequest{BotID: "muse", RoutineID: "r", ExpectedRevision: 2, ExpectedDigest: "sha256:" + strings.Repeat("a", 64)})
		if hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
			t.Fatalf("enabled without %s: %v", denied, err)
		}
	}
	c := p3cSDKClient(tr, "1.17", hostapi.TransportDaemon, hostapi.CapNotificationTest, hostapi.CapNotificationManage, hostapi.CapCardRead, hostapi.CapBotInteract, hostapi.CapBotMemoryRead)
	c.handshake.Capabilities[1].Permitted = false
	if _, _, err := c.NotificationChannelTest(ctx, ref, channel); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Fatalf("test without manage: %v", err)
	}
	c.handshake.Capabilities[1].Permitted = true
	if _, _, err := c.NotificationChannelTest(ctx, hostapi.IPCCommandMeta{CommandID: "only"}, channel); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
		t.Fatalf("test accepted partial identity: %v", err)
	}
	if _, err := c.CardDecision(WithCommand(ctx, ref), card); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
		t.Fatalf("decision query accepted command metadata: %v", err)
	}
	c.handshake.Capabilities[4].Permitted = false
	if _, err := c.CardGet(ctx, card); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Fatalf("read without Memory access: %v", err)
	}
	if len(tr.calls) != 0 {
		t.Fatalf("unauthorized packet: %v", tr.calls)
	}
}

func TestSentinelSDKPreservesDecisionAndNeverRetriesUnknownEffects(t *testing.T) {
	ctx := t.Context()
	ref := hostapi.IPCCommandMeta{CommandNamespace: "issued", CommandID: "op"}
	tr := &p3cSDKTransport{result: json.RawMessage(`{"botId":"muse","id":"c","state":"answered","revision":4,"decisionId":"d","continuationId":"k"}`), receipt: &hostapi.CommandReceipt{CommandNamespace: ref.CommandNamespace, CommandID: ref.CommandID, Durability: hostapi.ReceiptDurabilityDurable, Phase: hostapi.PhaseSettled, Outcome: hostapi.OutcomeSucceeded}}
	c := p3cSDKClient(tr, "1.17", hostapi.TransportDaemon, hostapi.CapCardRead, hostapi.CapCardAnswer, hostapi.CapBotInteract, hostapi.CapBotMemoryRead, hostapi.CapNotificationManage, hostapi.CapNotificationTest)
	request := hostapi.CardAnswerRequest{BotID: "muse", CardID: "c", ChoiceID: "go", ExpectedRevision: 3, ExpectedDecisionDigest: "sha256:" + strings.Repeat("b", 64)}
	out, receipt, err := c.CardAnswer(ctx, ref, request)
	var sent hostapi.CardAnswerRequest
	if err != nil || receipt == nil || out.DecisionID != "d" || out.ContinuationID != "k" || out.Revision != 4 || json.Unmarshal(tr.raw, &sent) != nil || sent != request || tr.commandMeta.CommandID != ref.CommandID || tr.commandMeta.CommandNamespace != ref.CommandNamespace {
		t.Fatalf("decision lost identity or review constraints: %+v %v", out, err)
	}
	tr.result = json.RawMessage(`{"botId":"muse","id":"c","state":"answered","decisionId":"d","continuationId":"k","continuationState":"consumed","continuationTurnId":"next"}`)
	view, err := c.CardDecision(ctx, hostapi.CardGetRequest{BotID: "muse", CardID: "c"})
	if err != nil || view.ContinuationTurnID != "next" || view.ContinuationState != "consumed" || view.DecisionID != out.DecisionID {
		t.Fatalf("missing resumed turn: %+v %v", view, err)
	}
	tr.result = json.RawMessage(`{"id":"delivery","deliveryId":"delivery","state":"queued"}`)
	ref.CommandID = "test"
	out, receipt, err = c.NotificationChannelTest(ctx, ref, hostapi.NotificationChannelRequest{BotID: "muse", ChannelID: "web", ExpectedRevision: 4})
	if hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown || receipt != nil || out.DeliveryID != "" || len(tr.calls) != 3 || tr.calls[2] != hostapi.MethodNotificationChannelTest {
		t.Fatalf("mismatched delivery receipt reported success or was retried: %v %v", tr.calls, err)
	}
}
