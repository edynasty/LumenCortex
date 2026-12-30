package hostapi_test

import (
	"reflect"

	"github.com/edynasty/LumenCortex/hostapi"
)

var v116DTOs = map[string]bool{}

func init() {
	for _, dto := range []any{
		hostapi.GoalAcceptance{}, hostapi.CampaignLimits{}, hostapi.GoalCreateRequest{}, hostapi.GoalControlRequest{},
		hostapi.GoalGetRequest{}, hostapi.GoalListRequest{}, hostapi.GoalHistoryRequest{}, hostapi.GoalBudgetUpdateRequest{},
		hostapi.GoalEffectResolveRequest{}, hostapi.GoalPolicyRequest{}, hostapi.GoalResult{}, hostapi.GoalBudgetView{},
		hostapi.GoalView{}, hostapi.GoalListView{}, hostapi.GoalAttemptView{}, hostapi.GoalHistoryView{},
		hostapi.GoalEffectView{}, hostapi.GoalEffectsView{}, hostapi.GoalPolicyView{},
	} {
		register(dto)
		v116DTOs[reflect.TypeOf(dto).Name()] = true
	}
}

const (
	goalLimitsWire     = `{"maxAttempts":4,"maxRequests":16,"maxTools":0,"maxActiveMs":90000,"deadlineMs":1800000000000}`
	goalAcceptanceWire = `{"finalSha256":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","requiredKeys":["status"],"verification":true,"delivery":true}`
	goalBudgetWire     = `{"limits":` + goalLimitsWire + `,"attempts":1,"requests":2,"tools":0,"activeMs":150,"unknownRequests":0,"unknownMs":0,"reservedRequests":8,"reservedTools":0,"reservedMs":30000}`
	goalResultWire     = `{"botId":"muse","goalId":"goal-1","state":"running","revision":4}`
	goalAttemptWire    = `{"attemptId":"a1","sessionId":"s1","runId":"r1","episodeId":"e1","state":"settled","decision":"ready","reason":"incomplete","fence":1,"epoch":1,"ordinal":1,"startedMs":1700000000000,"settledMs":1700000000150,"evidence":1,"stalls":0}`
	goalEffectWire     = `{"attemptId":"a1","executionId":"x1","outcome":"outcome_unknown","disposition":"external_unknown","resolution":"not_applied"}`
)

var v116WireSamples = map[string]string{
	"GoalAcceptance":           goalAcceptanceWire,
	"CampaignLimits":           goalLimitsWire,
	"GoalCreateRequest":        `{"botId":"muse","bindingId":"b1","mode":"watch","objective":"Report a status","source":"s1","eventType":"run.completed","acceptance":` + goalAcceptanceWire + `,"limits":` + goalLimitsWire + `}`,
	"GoalControlRequest":       `{"botId":"muse","goalId":"goal-1","revision":2}`,
	"GoalGetRequest":           `{"botId":"muse","goalId":"goal-1"}`,
	"GoalListRequest":          `{"botId":"muse","after":"goal-1","limit":10}`,
	"GoalHistoryRequest":       `{"botId":"muse","goalId":"goal-1","after":1,"limit":10}`,
	"GoalBudgetUpdateRequest":  `{"botId":"muse","goalId":"goal-1","revision":5,"limits":` + goalLimitsWire + `}`,
	"GoalEffectResolveRequest": `{"botId":"muse","goalId":"goal-1","attemptId":"a1","executionId":"x1","resolution":"not_applied","revision":6}`,
	"GoalPolicyRequest":        `{"botId":"muse","goalId":"goal-1","revision":7,"enabled":false}`,
	"GoalResult":               goalResultWire,
	"GoalBudgetView":           goalBudgetWire,
	"GoalView":                 `{"botId":"muse","goalId":"goal-1","controlSessionId":"s0","bindingId":"b1","mode":"watch","objective":"Report a status","source":"s1","eventType":"run.completed","state":"running","desired":"active","reason":"triggered","episodeId":"e1","activeAttempt":"a2","specDigest":"sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","revision":4,"fence":2,"policyRevision":1,"enabled":true,"acceptance":` + goalAcceptanceWire + `,"budget":` + goalBudgetWire + `,"final":"Accepted result"}`,
	"GoalListView":             `{"goals":[` + goalResultWire + `],"next":"goal-1"}`,
	"GoalAttemptView":          goalAttemptWire,
	"GoalHistoryView":          `{"attempts":[` + goalAttemptWire + `],"next":1}`,
	"GoalEffectView":           goalEffectWire,
	"GoalEffectsView":          `{"effects":[` + goalEffectWire + `]}`,
	"GoalPolicyView":           `{"sessionId":"s0","enabled":false,"revision":2}`,
}

func v116Constraints(dto, field string, p map[string]any) {
	const id = `^[A-Za-z0-9._:-]{1,128}$`
	switch field {
	case "botId", "goalId", "attemptId", "executionId":
		p["pattern"] = id
	case "bindingId", "source", "eventType":
		p["pattern"] = `^[A-Za-z0-9._:-]{0,128}$`
	case "mode":
		p["enum"] = []string{"continuous", "watch"}
	case "objective":
		p["minLength"], p["x-max-utf8-bytes"] = 1, 8192
		p["pattern"] = `\S`
		p["not"] = map[string]string{"pattern": `\u0000`}
	case "resolution":
		p["enum"] = []string{"applied", "not_applied", "abandon"}
	case "revision", "deadlineMs":
		p["minimum"] = 1
	case "after":
		if dto == "GoalHistoryRequest" {
			p["minimum"] = 0
		} else {
			p["pattern"] = `^[A-Za-z0-9._:-]{0,128}$`
		}
	case "limit":
		p["minimum"], p["maximum"], p["default"] = 1, 100, 50
	case "maxAttempts":
		p["minimum"], p["maximum"] = 1, 10_000
	case "maxRequests":
		p["minimum"], p["maximum"] = 1, 1_000_000
	case "maxTools":
		p["minimum"], p["maximum"] = 0, 1_000_000
	case "maxActiveMs":
		p["minimum"], p["maximum"] = 1, int64(365*86_400_000)
	case "finalSha256":
		p["pattern"] = `^(sha256:[0-9a-f]{64})?$`
	case "requiredKeys":
		p["maxItems"], p["uniqueItems"] = 32, true
		p["items"] = map[string]string{"type": "string", "pattern": id}
	}
}

func v116ObjectConstraints(dto string, schema map[string]any) {
	switch dto {
	case "GoalAcceptance":
		delete(schema, "required") // No single check is mandatory, but at least one must be effective.
		var choices []any
		for _, field := range []string{"finalSha256", "requiredKeys", "verification", "delivery"} {
			condition := map[string]any{"const": true}
			switch field {
			case "finalSha256":
				condition = map[string]any{"minLength": 1}
			case "requiredKeys":
				condition = map[string]any{"minItems": 1}
			}
			choices = append(choices, map[string]any{"required": []string{field}, "properties": map[string]any{field: condition}})
		}
		schema["anyOf"] = choices
	case "GoalCreateRequest":
		schema["if"] = map[string]any{"properties": map[string]any{"mode": map[string]string{"const": "watch"}}}
		watch := map[string]int{"minLength": 1}
		continuous := map[string]int{"maxLength": 0}
		schema["then"] = map[string]any{"required": []string{"source", "eventType"}, "properties": map[string]any{"source": watch, "eventType": watch}}
		schema["else"] = map[string]any{"properties": map[string]any{"source": continuous, "eventType": continuous}}
	}
}
