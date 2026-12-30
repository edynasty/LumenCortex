package host

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

// A past deadline is intentional: receipt lookup must still work after expiry.
const goalLimitsJSON = `{"maxAttempts":3,"maxRequests":6,"maxTools":0,"maxActiveMs":12000,"deadlineMs":1500000000000}`

func TestGoalPreflight(t *testing.T) {
	const get = `{"botId":"muse","goalId":"g"}`
	const control = `{"botId":"muse","goalId":"g","revision":4}`
	const watch = `{"botId":"muse","mode":"watch","source":"s","eventType":"run.completed","objective":"Summarize","acceptance":{"requiredKeys":["result"]},"limits":` + goalLimitsJSON + `}`
	const continuous = `{"botId":"muse","mode":"continuous","objective":"Review","acceptance":{"verification":true},"limits":` + goalLimitsJSON + `}`
	limits := hostapi.CampaignLimits{Attempts: 3, Requests: 6, ActiveMS: 12000, DeadlineMS: 1500000000000}
	for _, tc := range []struct {
		methods []string
		body    string
		want    any
	}{
		{[]string{hostapi.MethodGoalCreate}, watch, &hostapi.GoalCreateRequest{BotID: "muse", Mode: "watch", Source: "s", EventType: "run.completed", Objective: "Summarize", Acceptance: hostapi.GoalAcceptance{RequiredKeys: []string{"result"}}, Limits: limits}},
		{[]string{hostapi.MethodGoalCreate}, continuous, &hostapi.GoalCreateRequest{BotID: "muse", Mode: "continuous", Objective: "Review", Acceptance: hostapi.GoalAcceptance{Verification: true}, Limits: limits}},
		{[]string{hostapi.MethodGoalAuthorize, hostapi.MethodGoalPause, hostapi.MethodGoalResume, hostapi.MethodGoalCancel, hostapi.MethodGoalEffectInspect}, control, &hostapi.GoalControlRequest{BotID: "muse", GoalID: "g", Revision: 4}},
		{[]string{hostapi.MethodGoalGet, hostapi.MethodGoalBudgetGet, hostapi.MethodGoalEffects, hostapi.MethodSessionContinuousGet}, get, &hostapi.GoalGetRequest{BotID: "muse", GoalID: "g"}},
		{[]string{hostapi.MethodGoalAttempts, hostapi.MethodGoalDecisions, hostapi.MethodGoalEvidence}, get, &hostapi.GoalHistoryRequest{BotID: "muse", GoalID: "g", Limit: 50}},
		{[]string{hostapi.MethodGoalList}, `{"botId":"muse"}`, &hostapi.GoalListRequest{BotID: "muse", Limit: 50}},
		{[]string{hostapi.MethodGoalList}, `{"botId":"muse","after":"g","limit":100}`, &hostapi.GoalListRequest{BotID: "muse", After: "g", Limit: 100}},
		{[]string{hostapi.MethodGoalBudgetUpdate}, `{"botId":"muse","goalId":"g","revision":4,"limits":` + goalLimitsJSON + `}`, &hostapi.GoalBudgetUpdateRequest{BotID: "muse", GoalID: "g", Revision: 4, Limits: limits}},
		{[]string{hostapi.MethodGoalEffectResolve}, `{"botId":"muse","goalId":"g","revision":4,"attemptId":"a","executionId":"x","resolution":"not_applied"}`, &hostapi.GoalEffectResolveRequest{BotID: "muse", GoalID: "g", Revision: 4, AttemptID: "a", ExecutionID: "x", Resolution: "not_applied"}},
		{[]string{hostapi.MethodSessionContinuousSet}, `{"botId":"muse","goalId":"g","revision":4,"enabled":false}`, &hostapi.GoalPolicyRequest{BotID: "muse", GoalID: "g", Revision: 4, Enabled: false}},
	} {
		for _, method := range tc.methods {
			got, err := DecodeGoalRequest(method, json.RawMessage(tc.body))
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Errorf("%s: got %+v, %v; want %+v", method, got, err, tc.want)
			}
		}
	}
}

func TestGoalPreflightRejectsAmbiguousOrUnboundedInput(t *testing.T) {
	const create = `{"botId":"muse","mode":"watch","objective":"secret","source":"s","eventType":"run.completed","acceptance":{"requiredKeys":["result"]},"limits":` + goalLimitsJSON + `}`
	invalid := func(method, body string) {
		t.Helper()
		got, err := DecodeGoalRequest(method, json.RawMessage(body))
		if got != nil || hostapi.CodeOf(err) != hostapi.CodeInvalidArgument || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s accepted malformed request or echoed private input: %v", method, err)
		}
	}
	for _, change := range [][2]string{
		{`"mode":"watch"`, `"mode":"continuous"`},
		{`"source":"s",`, ``},
		{`"eventType":"run.completed",`, ``},
		{`"secret"`, `"  "`},
		{`"requiredKeys":["result"]`, `"delivery":false`},
		{`"requiredKeys":["result"]`, `"finalSha256":"secret"`},
		{`["result"]`, `["result","result"]`},
		{`["result"]`, `["result"],"extra":"secret"`},
		{`"maxTools":0,`, ``},
		{`"maxTools":0`, `"maxTools":null`},
		{`"maxTools":0`, `"maxTools":-1`},
		{`"maxTools":0`, `"maxTools":0,"maxTools":1`},
		{`"maxAttempts":3`, `"maxAttempts":0`},
		{`"maxRequests":6`, `"maxRequests":0`},
		{`"maxActiveMs":12000`, `"maxActiveMs":0`},
		{`"deadlineMs":1500000000000`, `"deadlineMs":0`},
		{`"maxTools":0`, `"maxTools":0,"maxTokens":1`},
		{`"maxTools":0`, `"maxTools":0,"costLimit":1`},
	} {
		invalid(hostapi.MethodGoalCreate, strings.Replace(create, change[0], change[1], 1))
	}
	for _, replacement := range []string{``, `"maxTools":null,`, `"maxTools":0,"max\u0054ools":1,`} {
		limits := strings.Replace(goalLimitsJSON, `"maxTools":0,`, replacement, 1)
		invalid(hostapi.MethodGoalBudgetUpdate, `{"botId":"muse","goalId":"g","revision":1,"limits":`+limits+`}`)
	}
	invalid(hostapi.MethodGoalGet, `{"botId":"muse","goalId":"g","workspaceId":"secret"}`)
	invalid(hostapi.MethodGoalList, `{"botId":"muse","limit":0}`)
	invalid(hostapi.MethodGoalAttempts, `{"botId":"muse","goalId":"g","after":-1}`)
	invalid(hostapi.MethodGoalEvidence, `{"botId":"muse","goalId":"g","limit":101}`)
	invalid(hostapi.MethodGoalAuthorize, `{"botId":"muse","goalId":"g"}`)
	invalid(hostapi.MethodGoalPause, `{"botId":"muse","goalId":"g","revision":0}`)
	invalid(hostapi.MethodGoalEffectResolve, `{"botId":"muse","goalId":"g","revision":1,"attemptId":"a","executionId":"x","resolution":"replay"}`)
	invalid(hostapi.MethodSessionContinuousGet, `{"botId":"muse","sessionId":"secret"}`)
	invalid(hostapi.MethodSessionContinuousSet, `{"botId":"muse","goalId":"g","revision":1}`)
	invalid(hostapi.MethodSessionContinuousSet, `{"botId":"muse","goalId":"g","revision":1,"enabled":null}`)
	invalid(hostapi.MethodSessionContinuousSet, `{"botId":"muse","goalId":"g","revision":1,"Enabled":false}`)
	invalid(hostapi.MethodSessionContinuousSet, `{"botId":"muse","goalId":"g","revision":1,"enabled":false,"en\u0061bled":true}`)
	invalid(hostapi.MethodSessionContinuousSet, `{"botId":"muse","goalId":"g","revision":1,"enabled":false,"enabled":true}`)
	if got, err := DecodeGoalRequest(hostapi.MethodBotGet, json.RawMessage(`{"botId":"muse"}`)); got != nil || hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Errorf("non-goal method accepted: %v", err)
	}
}
