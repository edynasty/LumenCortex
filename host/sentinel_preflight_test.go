package host

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

const reviewedDigest = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func TestSentinelPreflight(t *testing.T) {
	legacy := embeddedGrants(nil)
	for _, m := range hostapi.Catalog() {
		if !hostapi.IsSentinelMethod(m.Name) {
			continue
		}
		if slices.Contains(legacy, m.Capability) || capabilityAvailableAt(m.Capability, 16) || !capabilityAvailableAt(m.Capability, 17) {
			t.Errorf("%s is not an explicit 1.17 grant", m.Capability)
		}
	}
	for _, tc := range []struct {
		methods []string
		body    string
		want    any
	}{
		{[]string{"card.list", "routine.proposals", "routine.list", "notification.list", "notification.channels"}, `{"botId":"muse"}`, &hostapi.SentinelListRequest{BotID: "muse", Limit: 50}},
		{[]string{"notification.list"}, `{"botId":"muse","after":"x","limit":100}`, &hostapi.SentinelListRequest{BotID: "muse", After: "x", Limit: 100}},
		{[]string{"card.get", "card.decision"}, `{"botId":"muse","cardId":"c"}`, &hostapi.CardGetRequest{BotID: "muse", CardID: "c"}},
		{[]string{"card.answer"}, `{"botId":"muse","cardId":"c","expectedRevision":7,"expectedDecisionDigest":"` + reviewedDigest + `","choiceId":"reject"}`, &hostapi.CardAnswerRequest{BotID: "muse", CardID: "c", ExpectedRevision: 7, ExpectedDecisionDigest: reviewedDigest, ChoiceID: "reject"}},
		{[]string{"card.cancel"}, `{"botId":"muse","cardId":"c","expectedRevision":7,"expectedDecisionDigest":"` + reviewedDigest + `"}`, &hostapi.CardAnswerRequest{BotID: "muse", CardID: "c", ExpectedRevision: 7, ExpectedDecisionDigest: reviewedDigest}},
		{[]string{"routine.proposal", "routine.get"}, `{"botId":"muse","routineId":"r"}`, &hostapi.RoutineGetRequest{BotID: "muse", RoutineID: "r"}},
		{[]string{"routine.history"}, `{"botId":"muse","routineId":"r"}`, &hostapi.RoutineGetRequest{BotID: "muse", RoutineID: "r", Limit: 50}},
		{[]string{"routine.history"}, `{"botId":"muse","routineId":"r","after":123,"limit":100}`, &hostapi.RoutineGetRequest{BotID: "muse", RoutineID: "r", After: 123, Limit: 100}},
		{[]string{"routine.approve", "routine.reject", "routine.enable", "routine.pause", "routine.disable", "routine.revoke"}, `{"botId":"muse","routineId":"r","expectedRevision":2,"expectedDigest":"` + reviewedDigest + `"}`, &hostapi.RoutineControlRequest{BotID: "muse", RoutineID: "r", ExpectedRevision: 2, ExpectedDigest: reviewedDigest}},
		{[]string{"notification.get"}, `{"botId":"muse","deliveryId":"d"}`, &hostapi.NotificationGetRequest{BotID: "muse", DeliveryID: "d"}},
		{[]string{"notification.retry"}, `{"botId":"muse","deliveryId":"d","expectedRevision":1}`, &hostapi.NotificationRetryRequest{BotID: "muse", DeliveryID: "d", ExpectedRevision: 1}},
		{[]string{"notification.channel.test", "notification.channel.disable"}, `{"botId":"muse","channelId":"ch","expectedRevision":2}`, &hostapi.NotificationChannelRequest{BotID: "muse", ChannelID: "ch", ExpectedRevision: 2}},
		{[]string{"notification.channel.put"}, `{"botId":"muse","channelId":"ch","expectedRevision":0,"kind":"system"}`, &hostapi.NotificationChannelPutRequest{BotID: "muse", ChannelID: "ch", Kind: "system"}},
		{[]string{"notification.channel.put"}, `{"botId":"muse","channelId":"ch","expectedRevision":3,"kind":"webhook","endpoint":"https://alerts.example/notify","secretEnv":"LCX_NOTIFY_ALERTS"}`, &hostapi.NotificationChannelPutRequest{BotID: "muse", ChannelID: "ch", Kind: "webhook", ExpectedRevision: 3, Endpoint: "https://alerts.example/notify", SecretEnv: "LCX_NOTIFY_ALERTS"}},
	} {
		for _, method := range tc.methods {
			got, err := DecodeSentinelRequest(method, json.RawMessage(tc.body))
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Errorf("%s: lost request constraints: %v", method, err)
			}
		}
	}
}

func TestSentinelPreflightRejectsAmbiguousAuthorityAndSecrets(t *testing.T) {
	const card = `{"botId":"muse","cardId":"c","expectedRevision":1,"expectedDecisionDigest":"` + reviewedDigest + `"`
	const hook = `{"botId":"muse","channelId":"ch","kind":"webhook","expectedRevision":0,`
	for _, tc := range []struct{ method, body string }{
		{"card.list", `{"botId":"muse","limit":0}`},
		{"routine.proposals", `{"botId":"muse","limit":101}`},
		{"notification.list", `{"botId":"muse","after":"../secret"}`},
		{"card.get", `{"botId":"muse","cardId":"c","scope":{"workspaceId":"secret"}}`},
		{"card.answer", card + `}`},
		{"card.answer", card + `,"choiceId":"cancel"}`},
		{"card.answer", card + `,"choiceId":"reject","choice\u0049d":"confirm"}`},
		{"card.cancel", card + `,"choiceId":"confirm"}`},
		{"card.cancel", card + `,"choice\u0049d":""}`},
		{"card.cancel", card + `,"choiceId":null}`},
		{"routine.get", `{"botId":"muse","routineId":"r","after":0}`},
		{"routine.proposal", `{"botId":"muse","routineId":"r","limit":10}`},
		{"routine.history", `{"botId":"muse","routineId":"r","after":-1}`},
		{"routine.history", `{"botId":"muse","routineId":"r","limit":101}`},
		{"routine.approve", `{"botId":"muse","routineId":"r","expectedRevision":1,"expectedDigest":"secret"}`},
		{"routine.enable", `{"botId":"muse","routineId":"r","expectedRevision":0,"expectedDigest":"` + reviewedDigest + `"}`},
		{"routine.approve", `{"botId":"muse","routineId":"r","expectedRevision":1,"expectedDigest":"` + reviewedDigest + `","enabled":true}`},
		{"notification.retry", `{"botId":"muse","deliveryId":"d"}`},
		{"notification.channel.test", `{"botId":"muse","channelId":"ch","expectedRevision":0}`},
		{"notification.channel.test", `{"botId":"muse","channelId":"ch","expectedRevision":1,"message":"secret"}`},
		{"notification.channel.put", `{"botId":"muse","channelId":"ch","kind":"system"}`},
		{"notification.channel.put", `{"botId":"muse","channelId":"ch","kind":"system","expectedRevision":0,"endpoint":""}`},
		{"notification.channel.put", hook + `"endpoint":"https://alerts.example/notify","secretEnv":"secret"}`},
		{"notification.channel.put", hook + `"endpoint":"https://alerts.example/notify?token=secret","secretEnv":"LCX_NOTIFY_ALERTS"}`},
		{"notification.channel.put", hook + `"endpoint":"https://user:secret@alerts.example","secretEnv":"LCX_NOTIFY_ALERTS"}`},
		{"notification.channel.put", hook + `"endpoint":"https://127.0.0.1/secret","secretEnv":"LCX_NOTIFY_ALERTS"}`},
	} {
		got, err := DecodeSentinelRequest(tc.method, json.RawMessage(tc.body))
		if got != nil || hostapi.CodeOf(err) != hostapi.CodeInvalidArgument || strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "alerts.example") {
			t.Errorf("%s malformed, unsafe or ambiguous request accepted or echoed", tc.method)
		}
	}
	if _, err := DecodeSentinelRequest(hostapi.MethodGoalGet, json.RawMessage(`{}`)); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("accepted non-Sentinel method: %v", err)
	}
}
