package hostapi_test

import (
	"reflect"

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
