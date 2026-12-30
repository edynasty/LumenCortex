package host

import (
	"encoding/json"

	"github.com/edynasty/LumenCortex/hostapi"
)

// DecodeGoalRequest validates the global request before command reservation.
// Only timeless checks belong here: a retry must be able to recover a receipt
// even if the deadline has passed or the Goal has advanced since the command.
func DecodeGoalRequest(method string, params json.RawMessage) (any, error) {
	var req any
	switch method {
	case hostapi.MethodGoalCreate:
		req = &hostapi.GoalCreateRequest{}
	case hostapi.MethodGoalAuthorize, hostapi.MethodGoalPause, hostapi.MethodGoalResume, hostapi.MethodGoalCancel, hostapi.MethodGoalEffectInspect:
		req = &hostapi.GoalControlRequest{}
	case hostapi.MethodGoalGet, hostapi.MethodGoalBudgetGet, hostapi.MethodGoalEffects, hostapi.MethodSessionContinuousGet:
		req = &hostapi.GoalGetRequest{}
	case hostapi.MethodGoalList:
		req = &hostapi.GoalListRequest{Limit: 50}
	case hostapi.MethodGoalAttempts, hostapi.MethodGoalEvidence, hostapi.MethodGoalDecisions:
		req = &hostapi.GoalHistoryRequest{Limit: 50}
	case hostapi.MethodGoalBudgetUpdate:
		req = &hostapi.GoalBudgetUpdateRequest{}
	case hostapi.MethodGoalEffectResolve:
		req = &hostapi.GoalEffectResolveRequest{}
	case hostapi.MethodSessionContinuousSet:
		req = &hostapi.GoalPolicyRequest{}
	default:
		return nil, hostapi.NewError(hostapi.CodeNotSupported, "")
	}
	if err := decode(params, req); err != nil {
		return nil, err
	}
	if !validGoalRequest(req) {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "invalid goal request")
	}
	return req, nil
}

func validGoalRequest(req any) bool {
	id := hostapi.ValidGoalID
	switch p := req.(type) {
	case *hostapi.GoalCreateRequest:
		return p.Valid()
	case *hostapi.GoalControlRequest:
		return id(p.BotID) && id(p.GoalID) && p.Revision > 0
	case *hostapi.GoalGetRequest:
		return id(p.BotID) && id(p.GoalID)
	case *hostapi.GoalListRequest:
		return id(p.BotID) && (p.After == "" || id(p.After)) && p.Limit > 0 && p.Limit <= 100
	case *hostapi.GoalHistoryRequest:
		return id(p.BotID) && id(p.GoalID) && p.After >= 0 && p.Limit > 0 && p.Limit <= 100
	case *hostapi.GoalBudgetUpdateRequest:
		return id(p.BotID) && id(p.GoalID) && p.Revision > 0 && p.Limits.Valid()
	case *hostapi.GoalEffectResolveRequest:
		return id(p.BotID) && id(p.GoalID) && id(p.AttemptID) && id(p.ExecutionID) && p.Revision > 0 &&
			(p.Resolution == "applied" || p.Resolution == "not_applied" || p.Resolution == "abandon")
	case *hostapi.GoalPolicyRequest:
		return id(p.BotID) && id(p.GoalID) && p.Revision > 0
	}
	return false
}
