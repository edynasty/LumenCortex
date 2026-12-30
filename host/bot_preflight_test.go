package host

import (
	"encoding/json"
	"reflect"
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

func TestBotPersonalPreflightPreservesExplicitZeroesAndTargets(t *testing.T) {
	digest := strings.Repeat("a", 64)
	for _, tc := range []struct {
		method string
		want   any
	}{
		{hostapi.MethodBotSoulGet, &hostapi.BotMemoryGetRequest{BotID: "muse"}},
		{hostapi.MethodBotSoulUpdate, &hostapi.BotMemoryUpdateRequest{BotID: "muse", ExpectedDigest: digest, Content: ""}},
		{hostapi.MethodBotSkillList, &hostapi.BotGetRequest{BotID: "muse"}},
		{hostapi.MethodBotSkillGet, &hostapi.BotSkillGetRequest{BotID: "muse", Name: "review"}},
		{hostapi.MethodBotSkillPut, &hostapi.BotSkillPutRequest{BotID: "muse", Name: "review", ExpectedDigest: "", Content: ""}},
		{hostapi.MethodBotSkillPut, &hostapi.BotSkillPutRequest{BotID: "muse", Name: "review", ExpectedDigest: digest, Content: "# Review\nCheck the diff."}},
		{hostapi.MethodBotSkillDelete, &hostapi.BotSkillDeleteRequest{BotID: "muse", Name: "review", ExpectedDigest: digest}},
		{hostapi.MethodBotChatList, &hostapi.BotChatListRequest{BotID: "muse", After: "main", Limit: 100}},
		{hostapi.MethodBotChatCreate, &hostapi.BotChatCreateRequest{BotID: "muse", Title: strings.Repeat("界", 53) + "!", BindingID: "b1"}},
		{hostapi.MethodBotChatArchive, &hostapi.BotChatArchiveRequest{BotID: "muse", ChatID: "side", ExpectedRevision: 2, Archived: false}},
		{hostapi.MethodBotChatDelete, &hostapi.BotChatDeleteRequest{BotID: "muse", ChatID: "side", ExpectedRevision: 3}},
		{hostapi.MethodBotChatSend, &hostapi.BotChatSendRequest{BotID: "muse", ChatID: "main", Input: strings.Repeat("x", 8192)}},
		{hostapi.MethodBotChatHistory, &hostapi.BotChatHistoryRequest{BotID: "muse", ChatID: "side", Before: 42, Limit: 1}},
	} {
		body, err := json.Marshal(tc.want)
		if err != nil {
			t.Fatal(err)
		}
		got, err := DecodeBotRequest(tc.method, body)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: failed to preserve typed request: %T %v", tc.method, got, err)
		}
	}
	got, err := DecodeBotRequest(hostapi.MethodBotChatHistory, json.RawMessage(`{"botId":"muse","chatId":"main"}`))
	if err != nil || got.(*hostapi.BotChatHistoryRequest).Limit != 50 || got.(*hostapi.BotChatHistoryRequest).Before != 0 {
		t.Fatalf("latest page: %+v %v", got, err)
	}
}

func TestBotPersonalPreflightRejectsMalformedCASAndChatScope(t *testing.T) {
	digest := strings.Repeat("b", 64)
	for _, tc := range []struct{ method, body string }{
		{hostapi.MethodBotSoulGet, `{"botId":"muse","scope":{}}`},
		{hostapi.MethodBotSoulUpdate, `{"botId":"muse","expectedDigest":"` + digest + `"}`},
		{hostapi.MethodBotSoulUpdate, `{"botId":"muse","expectedDigest":"","content":""}`},
		{hostapi.MethodBotSoulUpdate, `{"botId":"muse","expectedDigest":"sha256:` + digest + `","content":""}`},
		{hostapi.MethodBotSoulUpdate, `{"botId":"muse","expectedDigest":"` + digest + `","content":"lcx_tok_private"}`},
		{hostapi.MethodBotSkillList, `{"botId":"../muse"}`},
		{hostapi.MethodBotSkillGet, `{"botId":"muse","name":"../private"}`},
		{hostapi.MethodBotSkillPut, `{"botId":"muse","name":"review","content":"private"}`},
		{hostapi.MethodBotSkillPut, `{"botId":"muse","name":"review","expectedDigest":null,"content":"private"}`},
		{hostapi.MethodBotSkillPut, `{"botId":"muse","name":"review","expectedDigest":""}`},
		{hostapi.MethodBotSkillPut, `{"botId":"muse","name":"review","expectedDigest":"","content":null}`},
		{hostapi.MethodBotSkillPut, `{"botId":"muse","name":"review","expectedDigest":"","expectedDigest":"` + digest + `","content":"private"}`},
		{hostapi.MethodBotSkillPut, `{"botId":"muse","name":"review","expectedDigest":"","content":"password: private"}`},
		{hostapi.MethodBotSkillDelete, `{"botId":"muse","name":"review","expectedDigest":""}`},
		{hostapi.MethodBotSkillDelete, `{"botId":"muse","name":"review","expectedDigest":"` + strings.ToUpper(digest) + `"}`},
		{hostapi.MethodBotChatList, `{"botId":"muse","limit":0}`},
		{hostapi.MethodBotChatList, `{"botId":"muse","after":"../private"}`},
		{hostapi.MethodBotChatCreate, `{"botId":"muse","title":" \t "}`},
		{hostapi.MethodBotChatCreate, `{"botId":"muse","title":"private\ntext"}`},
		{hostapi.MethodBotChatCreate, `{"botId":"muse","title":"` + strings.Repeat("界", 54) + `"}`},
		{hostapi.MethodBotChatCreate, `{"botId":"muse","title":"private","bindingId":" "}`},
		{hostapi.MethodBotChatArchive, `{"botId":"muse","chatId":"side","expectedRevision":1}`},
		{hostapi.MethodBotChatArchive, `{"botId":"muse","chatId":"main","expectedRevision":1,"archived":true}`},
		{hostapi.MethodBotChatArchive, `{"botId":"muse","chatId":"side","expectedRevision":0,"archived":false}`},
		{hostapi.MethodBotChatDelete, `{"botId":"muse","chatId":"main","expectedRevision":1}`},
		{hostapi.MethodBotChatDelete, `{"botId":"muse","chatId":"side","expectedRevision":-1}`},
		{hostapi.MethodBotChatSend, `{"botId":"muse","chatId":"side","bindingId":"b2","input":"private"}`},
		{hostapi.MethodBotChatSend, `{"botId":"muse","chatId":"main","input":"\t"}`},
		{hostapi.MethodBotChatSend, `{"botId":"muse","chatId":"main","input":"` + strings.Repeat("x", 8193) + `"}`},
		{hostapi.MethodBotChatHistory, `{"botId":"muse","chatId":"side","before":-1}`},
		{hostapi.MethodBotChatHistory, `{"botId":"muse","chatId":"side","limit":101}`},
		{hostapi.MethodBotChatHistory, `{"botId":"muse","chatId":"side","limit":0}`},
	} {
		got, err := DecodeBotRequest(tc.method, json.RawMessage(tc.body))
		if got != nil || hostapi.CodeOf(err) != hostapi.CodeInvalidArgument || strings.Contains(err.Error(), "lcx_tok_") || strings.Contains(err.Error(), "password") {
			t.Errorf("%s: malformed request accepted or leaked: %v", tc.method, err)
		}
	}
	for method, req := range map[string]any{
		hostapi.MethodBotSoulUpdate: hostapi.BotMemoryUpdateRequest{BotID: "muse", ExpectedDigest: digest, Content: strings.Repeat("x", hostapi.MaxBotMemoryBytes+1)},
		hostapi.MethodBotSkillPut:   hostapi.BotSkillPutRequest{BotID: "muse", Name: "review", Content: strings.Repeat("x", hostapi.MaxBotSkillBytes+1)},
	} {
		body, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := DecodeBotRequest(method, body); got != nil || hostapi.CodeOf(err) != hostapi.CodePayloadTooLarge {
			t.Errorf("%s: oversize document was not refused: %v", method, err)
		}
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
