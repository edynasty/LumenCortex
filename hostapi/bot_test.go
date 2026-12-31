package hostapi_test

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

var v115DTOs = map[string]bool{}

func init() {
	for _, dto := range []any{
		hostapi.BotListRequest{}, hostapi.BotListView{}, hostapi.BotGetRequest{}, hostapi.BotCreateRequest{}, hostapi.BotSetEnabledRequest{}, hostapi.BotView{},
		hostapi.BotTurnStartRequest{}, hostapi.BotTurnGetRequest{}, hostapi.BotTurnCancelRequest{}, hostapi.BotTurnResult{}, hostapi.BotTurnView{},
		hostapi.BotMemoryGetRequest{}, hostapi.BotMemoryUpdateRequest{}, hostapi.BotMemoryView{}, hostapi.BotMemoryUpdateResult{},
		hostapi.BotBindingListRequest{}, hostapi.BotBindingPutRequest{}, hostapi.BotBindingRevokeRequest{}, hostapi.BotBindingListView{}, hostapi.BotBindingView{},
	} {
		register(dto)
		v115DTOs[reflect.TypeOf(dto).Name()] = true
	}
}

var v115WireSamples = map[string]string{
	"BotListRequest":          `{}`,
	"BotListView":             `{"bots":[{"botId":"muse","displayName":"Muse","agent":"agent","enabled":true,"revision":2,"state":"ready"}]}`,
	"BotGetRequest":           `{"botId":"muse"}`,
	"BotCreateRequest":        `{"botId":"muse","displayName":"Muse"}`,
	"BotSetEnabledRequest":    `{"botId":"muse","enabled":false}`,
	"BotView":                 `{"botId":"muse","displayName":"Muse","agent":"agent","enabled":false,"revision":3,"state":"blocked","reason":"revoked"}`,
	"BotTurnStartRequest":     `{"botId":"muse","input":"Hello","bindingId":"binding-1"}`,
	"BotTurnGetRequest":       `{"botId":"muse","turnId":"turn-1"}`,
	"BotTurnCancelRequest":    `{"botId":"muse","turnId":"turn-1"}`,
	"BotTurnResult":           `{"turnId":"turn-1","state":"running"}`,
	"BotTurnView":             `{"botId":"muse","turnId":"turn-1","bindingId":"binding-1","state":"completed","reason":"done","sessionId":"s","runId":"r","epoch":1,"text":"Hello"}`,
	"BotMemoryGetRequest":     `{"botId":"muse"}`,
	"BotMemoryUpdateRequest":  `{"botId":"muse","expectedDigest":"digest-1","content":""}`,
	"BotMemoryView":           `{"content":"Preference: concise replies","digest":"digest-1","revision":1}`,
	"BotMemoryUpdateResult":   `{"digest":"digest-2","revision":2}`,
	"BotBindingListRequest":   `{"botId":"muse"}`,
	"BotBindingPutRequest":    `{"botId":"muse","workspaceId":"ws"}`,
	"BotBindingRevokeRequest": `{"botId":"muse","bindingId":"binding-1"}`,
	"BotBindingListView":      `{"bindings":[{"botId":"muse","bindingId":"binding-1","workspaceId":"ws","state":"active"}]}`,
	"BotBindingView":          `{"botId":"muse","bindingId":"binding-1","workspaceId":"ws","state":"blocked","reason":"revoked"}`,
}

var v120DTOs = map[string]bool{}

func init() {
	// Soul and skill list reuse their 1.15 DTOs. Never remove those from
	// older schemas by registering them a second time here.
	for _, dto := range []any{
		hostapi.BotSkillListView{}, hostapi.BotSkillInfo{}, hostapi.BotSkillGetRequest{}, hostapi.BotSkillView{},
		hostapi.BotSkillPutRequest{}, hostapi.BotSkillDeleteRequest{}, hostapi.BotSkillResult{},
		hostapi.BotChatListRequest{}, hostapi.BotChatListView{}, hostapi.BotChatView{}, hostapi.BotChatCreateRequest{},
		hostapi.BotChatArchiveRequest{}, hostapi.BotChatDeleteRequest{}, hostapi.BotChatResult{}, hostapi.BotChatSendRequest{},
		hostapi.BotChatHistoryRequest{}, hostapi.BotChatHistoryView{}, hostapi.BotChatMessage{},
	} {
		register(dto)
		v120DTOs[reflect.TypeOf(dto).Name()] = true
	}
}

const (
	botDigestWire      = `"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"`
	botSkillWire       = `{"name":"review.notes","digest":` + botDigestWire + `}`
	botChatWire        = `{"chatId":"side-1","title":"Review","bindingId":"b1","bindingState":"active","archived":false,"revision":3,"turnId":"turn-1","state":"running"}`
	botChatMessageWire = `{"seq":8,"role":"tool","text":"Review","tool":"show_card","cardId":"c1","routineId":"r1","truncated":true}`
)

var v120WireSamples = map[string]string{
	"BotSkillListView":      `{"skills":[` + botSkillWire + `]}`,
	"BotSkillInfo":          botSkillWire,
	"BotSkillGetRequest":    `{"botId":"muse","name":"review.notes"}`,
	"BotSkillView":          `{"name":"review.notes","content":"# Review","digest":` + botDigestWire + `}`,
	"BotSkillPutRequest":    `{"botId":"muse","name":"review.notes","expectedDigest":"","content":"# Review"}`,
	"BotSkillDeleteRequest": `{"botId":"muse","name":"review.notes","expectedDigest":` + botDigestWire + `}`,
	"BotSkillResult":        `{"digest":` + botDigestWire + `}`,
	"BotChatListRequest":    `{"botId":"muse","after":"main","limit":20}`,
	"BotChatListView":       `{"chats":[` + botChatWire + `],"next":"side-1","busy":true,"runningChat":` + botChatWire + `}`,
	"BotChatView":           botChatWire,
	"BotChatCreateRequest":  `{"botId":"muse","title":"Review","bindingId":"b1"}`,
	"BotChatArchiveRequest": `{"botId":"muse","chatId":"side-1","expectedRevision":2,"archived":false}`,
	"BotChatDeleteRequest":  `{"botId":"muse","chatId":"side-1","expectedRevision":3}`,
	"BotChatResult":         `{"chatId":"side-1","revision":4}`,
	"BotChatSendRequest":    `{"botId":"muse","chatId":"main","input":"Review this"}`,
	"BotChatHistoryRequest": `{"botId":"muse","chatId":"side-1","before":9,"limit":1}`,
	"BotChatHistoryView":    `{"chat":` + botChatWire + `,"messages":[` + botChatMessageWire + `],"next":8,"step":2,"tool":"show_card"}`,
	"BotChatMessage":        botChatMessageWire,
}

func v120Constraints(dto, field string, p map[string]any) {
	switch field {
	case "botId":
		p["pattern"] = `^[a-z][a-z0-9_-]{0,63}$`
	case "name":
		p["pattern"] = `^[A-Za-z0-9_-][A-Za-z0-9._-]{0,63}$`
		p["not"] = map[string]string{"pattern": `\.$`}
		p["description"] = "A single portable skill directory name, excluding reserved devices and sensitive identifiers."
	case "expectedDigest":
		p["pattern"] = `^[0-9a-f]{64}$`
		if dto == "BotSkillPutRequest" {
			p["pattern"] = `^([0-9a-f]{64})?$`
			p["description"] = "An explicit empty string requests creation only."
		}
	case "content":
		p["x-max-utf8-bytes"] = hostapi.MaxBotSkillBytes
	case "chatId":
		p["pattern"] = `^[A-Za-z0-9._:-]{1,128}$`
		if dto == "BotChatArchiveRequest" || dto == "BotChatDeleteRequest" {
			p["not"] = map[string]string{"const": hostapi.BotChatMain}
		}
	case "after", "bindingId":
		p["pattern"] = `^[A-Za-z0-9._:-]{0,128}$`
	case "title":
		p["pattern"], p["x-max-utf8-bytes"] = `\S`, 160
		p["not"] = map[string]string{"pattern": `[\u0000-\u001f\u007f-\u009f]`}
	case "input":
		p["pattern"], p["x-max-utf8-bytes"] = `\S`, 8192
	case "expectedRevision":
		p["minimum"] = 1
	case "before":
		p["minimum"] = 0
	case "limit":
		p["minimum"], p["maximum"], p["default"] = 1, 100, 50
	}
}

func TestBotPersonalPreservesFrozenCatalogAndGrants(t *testing.T) {
	raw, err := os.ReadFile("schema/host-api-v1.19.json")
	if err != nil {
		t.Fatal(err)
	}
	var frozen struct {
		Methods []hostapi.Method `json:"methods"`
	}
	if err := json.Unmarshal(raw, &frozen); err != nil {
		t.Fatal(err)
	}
	methods := hostapi.Catalog()
	n := len(frozen.Methods)
	if n == 0 || len(methods) <= n || !slices.Equal(methods[:n], frozen.Methods) || hostapi.WireProtocolVersion != "1.0" {
		t.Fatal("private documents and chats must append to the frozen 1.19 catalog without changing IPC framing")
	}
	for _, m := range methods {
		var extras []string
		if m.Since == "1.20" {
			var cap string
			switch m.Name {
			case "bot.soul.get", "bot.skill.list", "bot.skill.get":
				cap = hostapi.CapBotMemoryRead
			case "bot.soul.update", "bot.skill.put", "bot.skill.delete":
				cap = hostapi.CapBotMemoryWrite
			case "bot.chat.list", "bot.chat.history", "bot.chat.create", "bot.chat.archive", "bot.chat.send", "bot.chat.delete":
				cap = hostapi.CapBotInteract
				extras = []string{hostapi.CapBotMemoryRead}
				if m.Name == "bot.chat.delete" {
					extras = append(extras, hostapi.CapBotManage)
				}
			default:
				t.Fatalf("unexpected 1.20 method %s", m.Name)
			}
			if m.Capability != cap {
				t.Errorf("%s requires %s, got %s", m.Name, cap, m.Capability)
			}
		}
		if got := hostapi.BotChatRequired(m.Name); !slices.Equal(got, extras) {
			t.Errorf("%s additional grants: %v, want %v", m.Name, got, extras)
		}
	}
}

func TestBotSkillNameIsOnePortableComponent(t *testing.T) {
	for _, name := range []string{"a", "_-", "Review.notes_1", strings.Repeat("a", 64)} {
		if !hostapi.ValidBotSkillName(name) {
			t.Errorf("valid skill name rejected: %q", name)
		}
	}
	for _, name := range []string{"", "..", ".hidden", "name.", "../x", `x\y`, "a:b", "x y", "a\x00", "a\xff", "NUL", "Con.md", "lpT1.txt", "com9", "secret", "lcx_tok_example", strings.Repeat("b", 65)} {
		if hostapi.ValidBotSkillName(name) {
			t.Errorf("invalid skill name accepted: %q", name)
		}
	}
}
