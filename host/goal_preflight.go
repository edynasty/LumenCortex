package host

import (
	"encoding/json"
	"strings"

	"github.com/edynasty/LumenCortex/hostapi"
)

// DecodeGoalRequest validates the global request before command reservation.
// Only timeless checks belong here: a retry must be able to recover a receipt
// even if the deadline has passed or the Goal has advanced since the command.
func DecodeGoalRequest(method string, params json.RawMessage) (any, error) {
	var req any
	switch method {
	case hostapi.MethodGoalBudgetUpdateV2:
		req = &hostapi.GoalBudgetUpdateRequestV2{}
	case hostapi.MethodGoalCreateV2, hostapi.MethodGoalCreateDelivery:
		req = &hostapi.GoalCreateRequestV2{}
	case hostapi.MethodGoalGetV2, hostapi.MethodGoalBudgetGetV2:
		req = &hostapi.GoalQuery{}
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
	if !validGoalRequest(method, req) {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "invalid goal request")
	}
	return req, nil
}

func validGoalRequest(method string, req any) bool {
	id := hostapi.ValidGoalID
	switch p := req.(type) {
	case *hostapi.GoalBudgetUpdateRequestV2:
		return id(p.BotID) && id(p.GoalID) && hostapi.ValidP4Digest(p.ExpectedDigest) && p.ExpectedRevision > 0 && p.After.Limits.Valid() && p.Before.Limits.Valid() && ((p.RoutineID == "" && p.RoutineDigest == "" && p.GrantID == "" && p.GrantRevision == 0 && p.RoutineRevision == 0) || (id(p.RoutineID) && id(p.GrantID) && p.GrantRevision > 0 && p.RoutineRevision > 0 && hostapi.ValidP4Digest(p.RoutineDigest)))
	case *hostapi.GoalQuery:
		return id(p.BotID) && id(p.GoalID)
	case *hostapi.GoalCreateRequestV2:
		if method == hostapi.MethodGoalCreateDelivery && p.Acceptance.Mode != "checks" {
			return false
		}
		return id(p.BotID) && id(p.BindingID) && p.Mode == "continuous" && len(p.Objective) <= 8192 && strings.TrimSpace(p.Objective) != "" && !strings.ContainsRune(p.Objective, 0) && p.Limits.Valid() && CandidateSpec(p.Acceptance).Valid(p.FinalSHA256)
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
