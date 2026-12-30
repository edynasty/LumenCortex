package hostapi_test

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

var v117DTOs = map[string]bool{}

func init() {
	for _, dto := range []any{
		hostapi.SentinelListRequest{}, hostapi.CardGetRequest{}, hostapi.CardAnswerRequest{}, hostapi.RoutineGetRequest{}, hostapi.RoutineControlRequest{},
		hostapi.NotificationGetRequest{}, hostapi.NotificationRetryRequest{}, hostapi.NotificationChannelRequest{}, hostapi.NotificationChannelPutRequest{},
		hostapi.SentinelResult{}, hostapi.CardOption{}, hostapi.CardSpec{}, hostapi.CardView{}, hostapi.CardListView{},
		hostapi.RoutineTrigger{}, hostapi.RoutineQuota{}, hostapi.RoutineWindow{}, hostapi.RoutineSpec{}, hostapi.RoutineView{}, hostapi.RoutineListView{},
		hostapi.NotificationView{}, hostapi.NotificationListView{}, hostapi.NotificationChannelView{}, hostapi.NotificationChannelsView{},
	} {
		register(dto)
		v117DTOs[reflect.TypeOf(dto).Name()] = true
	}
}

const (
	sentinelDigest          = `"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"`
	cardOptionWire          = `{"id":"later","label":"Later","actionRef":"action:pause"}`
	cardSpecWire            = `{"kind":"choice","title":"Continue?","message":"Review this step","options":[` + cardOptionWire + `,{"id":"go","label":"Go","actionRef":"action:continue"}],"expiresInSeconds":3600}`
	cardViewWire            = `{"id":"c","botId":"muse","bindingId":"b","turnId":"t","sessionId":"s","state":"answered","digest":` + sentinelDigest + `,"choiceId":"go","decisionId":"d","continuationId":"k","continuationState":"consumed","continuationTurnId":"t2","revision":2,"expiresMs":1800000000000,"spec":` + cardSpecWire + `}`
	routineTriggerWire      = `{"kind":"runtime_event","source":"s1","eventType":"run.completed"}`
	routineQuotaWire        = `{"maxAttempts":1,"maxRequests":1,"maxTools":0,"maxActiveMs":30000}`
	routineWindowWire       = `{"period":"daily","maxEpisodes":1,"limits":` + routineQuotaWire + `}`
	routineSpecWire         = `{"title":"Daily review","objective":"Report status","mode":"watch","bindingId":"b","trigger":` + routineTriggerWire + `,"acceptance":` + goalAcceptanceWire + `,"limits":` + goalLimitsWire + `,"requestedTools":[],"discovery":true,"maxItemsPerScan":10,"window":` + routineWindowWire + `,"episodeLimits":` + routineQuotaWire + `}`
	routineViewWire         = `{"id":"r","botId":"muse","bindingId":"b","goalId":"g","sessionId":"s","state":"paused","digest":` + sentinelDigest + `,"grantId":"grant","reason":"paused","revision":4,"grantRevision":1,"spec":` + routineSpecWire + `}`
	deliveryWire            = `{"id":"d","channelId":"ch","eventId":"e","kind":"card.pending","state":"retry_wait","reason":"rate_limited","revision":2,"attempts":1,"dueMs":1800000000000}`
	notificationChannelWire = `{"id":"ch","kind":"system","state":"disabled","reason":"disabled","revision":2}`
)

var v117WireSamples = map[string]string{
	"SentinelListRequest":           `{"botId":"muse","after":"c","limit":20}`,
	"CardGetRequest":                `{"botId":"muse","cardId":"c"}`,
	"CardAnswerRequest":             `{"botId":"muse","cardId":"c","expectedDecisionDigest":` + sentinelDigest + `,"choiceId":"go","expectedRevision":1}`,
	"RoutineGetRequest":             `{"botId":"muse","routineId":"r","after":12,"limit":10}`,
	"RoutineControlRequest":         `{"botId":"muse","routineId":"r","expectedDigest":` + sentinelDigest + `,"expectedRevision":2}`,
	"NotificationGetRequest":        `{"botId":"muse","deliveryId":"d"}`,
	"NotificationRetryRequest":      `{"botId":"muse","deliveryId":"d","expectedRevision":2}`,
	"NotificationChannelRequest":    `{"botId":"muse","channelId":"ch","expectedRevision":1}`,
	"NotificationChannelPutRequest": `{"botId":"muse","channelId":"ch","kind":"webhook","endpoint":"https://alerts.example/notify","secretEnv":"LCX_NOTIFY_ALERTS","expectedRevision":0}`,
	"SentinelResult":                `{"botId":"muse","id":"c","state":"answered","revision":2,"decisionId":"d","continuationId":"k","goalId":"g","deliveryId":"n"}`,
	"CardOption":                    cardOptionWire,
	"CardSpec":                      `{"kind":"confirm","title":"Proceed?","message":"One step","actionRef":"action:continue","confirmLabel":"Yes","cancelLabel":"Stop","options":[],"expiresInSeconds":60}`,
	"CardView":                      cardViewWire,
	"CardListView":                  `{"cards":[` + cardViewWire + `],"next":"c"}`,
	"RoutineTrigger":                `{"kind":"interval","at":"2027-01-01T00:00:00Z","timezone":"UTC","intervalSeconds":3600}`,
	"RoutineQuota":                  routineQuotaWire,
	"RoutineWindow":                 routineWindowWire,
	"RoutineSpec":                   routineSpecWire,
	"RoutineView":                   routineViewWire,
	"RoutineListView":               `{"routines":[` + routineViewWire + `],"next":"r"}`,
	"NotificationView":              deliveryWire,
	"NotificationListView":          `{"deliveries":[` + deliveryWire + `],"next":"d"}`,
	"NotificationChannelView":       notificationChannelWire,
	"NotificationChannelsView":      `{"channels":[` + notificationChannelWire + `],"next":"ch"}`,
}

func v117Constraints(dto, field string, p map[string]any) {
	switch field {
	case "botId", "cardId", "routineId", "deliveryId", "channelId":
		p["pattern"] = `^[A-Za-z0-9._:-]{1,128}$`
	case "after", "limit":
		if dto == "RoutineGetRequest" {
			v116Constraints("GoalHistoryRequest", field, p)
		} else {
			v116Constraints(dto, field, p)
		}
	case "expectedRevision":
		p["minimum"] = 1
		if dto == "NotificationChannelPutRequest" {
			p["minimum"] = 0
		}
	case "expectedDigest", "expectedDecisionDigest":
		p["pattern"] = `^sha256:[0-9a-f]{64}$`
	case "choiceId":
		p["pattern"] = `^[A-Za-z0-9._:-]{1,64}$`
		p["not"] = map[string]string{"const": "cancel"}
	case "kind":
		p["enum"] = []string{"system", "webhook"}
	case "endpoint":
		p["format"], p["maxLength"] = "uri", 2048
		p["pattern"] = `^[Hh][Tt][Tt][Pp][Ss]://[^@/?#%\\]+(/[a-z][a-z0-9-]{0,23}){0,8}/?$`
	case "secretEnv":
		p["pattern"] = `^LCX_NOTIFY_[A-Z][A-Z0-9_]{0,63}$`
	}
}

func v117ObjectConstraints(dto string, d map[string]any) {
	switch dto {
	case "RoutineGetRequest":
		d["description"] = "Only routine.history accepts after (attempt fence) and limit."
	case "CardAnswerRequest":
		d["description"] = "choiceId is required for card.answer and prohibited for card.cancel."
	case "NotificationChannelPutRequest":
		d["if"] = map[string]any{"properties": map[string]any{"kind": map[string]string{"const": "webhook"}}}
		d["then"] = map[string]any{"required": []string{"endpoint", "secretEnv"}}
		d["else"] = map[string]any{"properties": map[string]bool{"endpoint": false, "secretEnv": false}}
	}
}

func TestSentinelPreservesGoalCatalogAndSeparatesAuthority(t *testing.T) {
	raw, err := os.ReadFile("schema/host-api-v1.16.json")
	if err != nil {
		t.Fatal(err)
	}
	var old struct {
		Methods []hostapi.Method `json:"methods"`
	}
	if err := json.Unmarshal(raw, &old); err != nil {
		t.Fatal(err)
	}
	methods := hostapi.Catalog()
	if len(old.Methods) == 0 || len(methods) <= len(old.Methods) || !slices.Equal(methods[:len(old.Methods)], old.Methods) {
		t.Fatal("Sentinel changed a pre-1.17 method")
	}
	for _, m := range old.Methods {
		if hostapi.IsSentinelMethod(m.Name) || hostapi.IsSentinelCapability(m.Capability) {
			t.Fatalf("legacy authority widened: %v", m)
		}
	}
	for method, capability := range map[string]string{
		"card.answer": "sentinel.cards.answer.v1", "card.cancel": "sentinel.cards.manage.v1", "card.get": "sentinel.cards.read.v1",
		"routine.approve": "routines.approve.v1", "routine.reject": "routines.approve.v1", "routine.enable": "routines.manage.v1", "routine.pause": "routines.manage.v1", "routine.disable": "routines.manage.v1", "routine.revoke": "routines.revoke.v1", "routine.proposal": "routines.read.v1",
		"notification.retry": "notifications.retry.v1", "notification.channel.test": "notifications.channels.test.v1", "notification.channel.put": "notifications.channels.manage.v1", "notification.channel.disable": "notifications.channels.manage.v1", "notification.channels": "notifications.read.v1",
	} {
		if m, ok := hostapi.LookupMethod(method); !ok || m.Capability != capability {
			t.Errorf("%s must require %s", method, capability)
		}
	}
}
