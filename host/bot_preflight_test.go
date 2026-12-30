package host

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestBotPreflightDistinguishesOmissionFromClear(t *testing.T) {
	for _, tc := range []struct{ method, body string }{
		{hostapi.MethodBotList, `{"scope":{"workspaceId":"secret"}}`},
		{hostapi.MethodBotCreate, `{"botId":"muse","displayName":" "}`},
		{hostapi.MethodBotSetEnabled, `{"botId":"muse"}`},
		{hostapi.MethodBotSetEnabled, `{"botId":"muse","enabled":null}`},
		{hostapi.MethodBotSetEnabled, `{"botId":"muse","enabled":false,"enabled":true}`},
		{hostapi.MethodBotTurnStart, `{"botId":"muse","input":"secret","workspaceId":"ws"}`},
		{hostapi.MethodBotTurnStart, `{"botId":"muse","input":"\t\n"}`},
		{hostapi.MethodBotTurnCancel, `{"botId":"muse","turnId":""}`},
		{hostapi.MethodBotMemoryUpdate, `{"botId":"muse","expectedDigest":"digest"}`},
		{hostapi.MethodBotMemoryUpdate, `{"botId":"muse","expectedDigest":" ","content":"secret"}`},
		{hostapi.MethodBotMemoryUpdate, `{"botId":"muse","expectedDigest":"digest","content":null}`},
		{hostapi.MethodBotBindingPut, `{"botId":"muse","workspaceId":"ws","path":"secret"}`},
		{hostapi.MethodBotBindingRevoke, `{"botId":"muse","bindingId":" "}`},
	} {
		got, err := DecodeBotRequest(tc.method, json.RawMessage(tc.body))
		if got != nil || hostapi.CodeOf(err) != hostapi.CodeInvalidArgument || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: malformed request accepted or leaked: %v", tc.method, err)
		}
	}
	got, err := DecodeBotRequest(hostapi.MethodBotSetEnabled, json.RawMessage(`{"botId":"muse","enabled":false}`))
	if err != nil || *got.(*hostapi.BotSetEnabledRequest) != (hostapi.BotSetEnabledRequest{BotID: "muse"}) {
		t.Fatalf("explicit disable: %v %v", got, err)
	}
	got, err = DecodeBotRequest(hostapi.MethodBotMemoryUpdate, json.RawMessage(`{"botId":"muse","expectedDigest":"digest","content":""}`))
	if err != nil || *got.(*hostapi.BotMemoryUpdateRequest) != (hostapi.BotMemoryUpdateRequest{BotID: "muse", ExpectedDigest: "digest"}) {
		t.Fatalf("explicit clear: %v %v", got, err)
	}
}

func TestBotCapabilitiesAreNeitherLegacyNorImplicit(t *testing.T) {
	legacy := embeddedGrants(nil)
	for _, name := range []string{hostapi.CapBotInspect, hostapi.CapBotManage, hostapi.CapBotInteract, hostapi.CapBotBindingManage, hostapi.CapBotMemoryRead, hostapi.CapBotMemoryWrite} {
		if slices.Contains(legacy, name) || capabilityAvailableAt(name, 14) || !capabilityAvailableAt(name, 15) {
			t.Errorf("%s must be explicit and version gated", name)
		}
	}
	for _, name := range []string{hostapi.CapGoalInspect, hostapi.CapGoalManage, hostapi.CapGoalAuthorize} {
		if slices.Contains(legacy, name) || capabilityAvailableAt(name, 15) || !capabilityAvailableAt(name, 16) {
			t.Errorf("%s must be explicit and absent before 1.16", name)
		}
	}
}
