package host

import (
	"encoding/json"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/notify"
)

// DecodeSentinelRequest runs before global receipt reservation. It checks
// only wire invariants, never live authority, expiry, DNS or credentials.
func DecodeSentinelRequest(method string, params json.RawMessage) (any, error) {
	var req any
	switch method {
	case hostapi.MethodCardList, hostapi.MethodRoutineProposals, hostapi.MethodRoutineList, hostapi.MethodNotificationList, hostapi.MethodNotificationChannels:
		req = &hostapi.SentinelListRequest{Limit: 50}
	case hostapi.MethodCardGet, hostapi.MethodCardDecision:
		req = &hostapi.CardGetRequest{}
	case hostapi.MethodCardAnswer, hostapi.MethodCardCancel:
		req = &hostapi.CardAnswerRequest{}
	case hostapi.MethodRoutineProposal, hostapi.MethodRoutineGet:
		req = &hostapi.RoutineGetRequest{}
	case hostapi.MethodRoutineHistory:
		req = &hostapi.RoutineGetRequest{Limit: 50}
	case hostapi.MethodRoutineApprove, hostapi.MethodRoutineReject, hostapi.MethodRoutineEnable, hostapi.MethodRoutinePause, hostapi.MethodRoutineDisable, hostapi.MethodRoutineRevoke:
		req = &hostapi.RoutineControlRequest{}
	case hostapi.MethodNotificationGet:
		req = &hostapi.NotificationGetRequest{}
	case hostapi.MethodNotificationRetry:
		req = &hostapi.NotificationRetryRequest{}
	case hostapi.MethodNotificationChannelDisable, hostapi.MethodNotificationChannelTest:
		req = &hostapi.NotificationChannelRequest{}
	case hostapi.MethodNotificationChannelPut:
		req = &hostapi.NotificationChannelPutRequest{}
	default:
		return nil, hostapi.NewError(hostapi.CodeNotSupported, "")
	}
	if err := decode(params, req); err != nil {
		return nil, err
	}
	if !validSentinelRequest(method, params, req) {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "invalid Sentinel request")
	}
	return req, nil
}

// Omission is significant on a shared DTO: explicit empty strings must not
// turn a malformed answer into a cancellation or a webhook into a local channel.
func omitsSentinelFields(raw json.RawMessage, names ...string) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return false
	}
	for _, name := range names {
		if _, present := fields[name]; present {
			return false
		}
	}
	return true
}

func validSentinelRequest(method string, raw json.RawMessage, req any) bool {
	id := hostapi.ValidGoalID
	switch p := req.(type) {
	case *hostapi.SentinelListRequest:
		return id(p.BotID) && (p.After == "" || id(p.After)) && p.Limit > 0 && p.Limit <= 100
	case *hostapi.CardGetRequest:
		return id(p.BotID) && id(p.CardID)
	case *hostapi.CardAnswerRequest:
		if !id(p.BotID) || !id(p.CardID) || p.ExpectedRevision <= 0 || !hostapi.ValidP4Digest(p.ExpectedDecisionDigest) {
			return false
		}
		if method == hostapi.MethodCardCancel {
			return omitsSentinelFields(raw, "choiceId")
		}
		return id(p.ChoiceID) && len(p.ChoiceID) <= 64 && p.ChoiceID != "cancel"
	case *hostapi.RoutineGetRequest:
		if !id(p.BotID) || !id(p.RoutineID) {
			return false
		}
		if method == hostapi.MethodRoutineHistory {
			return p.After >= 0 && p.Limit > 0 && p.Limit <= 100
		}
		return omitsSentinelFields(raw, "after", "limit")
	case *hostapi.RoutineControlRequest:
		return id(p.BotID) && id(p.RoutineID) && p.ExpectedRevision > 0 && hostapi.ValidP4Digest(p.ExpectedDigest)
	case *hostapi.NotificationGetRequest:
		return id(p.BotID) && id(p.DeliveryID)
	case *hostapi.NotificationRetryRequest:
		return id(p.BotID) && id(p.DeliveryID) && p.ExpectedRevision > 0
	case *hostapi.NotificationChannelRequest:
		return id(p.BotID) && id(p.ChannelID) && p.ExpectedRevision > 0
	case *hostapi.NotificationChannelPutRequest:
		return id(p.BotID) && id(p.ChannelID) && p.ExpectedRevision >= 0 && notify.ValidChannel(p.Kind, p.Endpoint, p.SecretEnv) && (p.Kind != "system" || omitsSentinelFields(raw, "endpoint", "secretEnv"))
	}
	return false
}
