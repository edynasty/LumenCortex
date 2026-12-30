package host

import (
	"encoding/json"
	"strings"

	"github.com/edynasty/LumenCortex/hostapi"
)

// DecodeBotRequest validates a global bot request before the daemon reserves
// a command identity. The strict decoder checks required field presence even
// for false (disable) and "" (clear memory); neither may be inferred.
func DecodeBotRequest(method string, params json.RawMessage) (any, error) {
	parse := func(req any, nonblank ...*string) (any, error) {
		if err := decode(params, req); err != nil {
			return nil, err
		}
		for _, value := range nonblank {
			if strings.TrimSpace(*value) == "" {
				return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "a required bot field is blank")
			}
		}
		return req, nil
	}
	switch method {
	case hostapi.MethodBotList:
		return parse(&hostapi.BotListRequest{})
	case hostapi.MethodBotGet:
		var req hostapi.BotGetRequest
		return parse(&req, &req.BotID)
	case hostapi.MethodBotCreate:
		var req hostapi.BotCreateRequest
		return parse(&req, &req.BotID, &req.DisplayName)
	case hostapi.MethodBotSetEnabled:
		var req hostapi.BotSetEnabledRequest
		return parse(&req, &req.BotID)
	case hostapi.MethodBotTurnStart:
		var req hostapi.BotTurnStartRequest
		return parse(&req, &req.BotID, &req.Input)
	case hostapi.MethodBotTurnGet:
		var req hostapi.BotTurnGetRequest
		return parse(&req, &req.BotID, &req.TurnID)
	case hostapi.MethodBotTurnCancel:
		var req hostapi.BotTurnCancelRequest
		return parse(&req, &req.BotID, &req.TurnID)
	case hostapi.MethodBotMemoryGet:
		var req hostapi.BotMemoryGetRequest
		return parse(&req, &req.BotID)
	case hostapi.MethodBotMemoryUpdate:
		var req hostapi.BotMemoryUpdateRequest
		if _, err := parse(&req, &req.BotID, &req.ExpectedDigest); err != nil {
			return nil, err
		}
		if len(req.Content) > hostapi.MaxBotMemoryBytes {
			return nil, hostapi.NewError(hostapi.CodePayloadTooLarge, "")
		}
		return &req, nil
	case hostapi.MethodBotBindingList:
		var req hostapi.BotBindingListRequest
		return parse(&req, &req.BotID)
	case hostapi.MethodBotBindingPut:
		var req hostapi.BotBindingPutRequest
		return parse(&req, &req.BotID, &req.WorkspaceID)
	case hostapi.MethodBotBindingRevoke:
		var req hostapi.BotBindingRevokeRequest
		return parse(&req, &req.BotID, &req.BindingID)
	default:
		return nil, hostapi.NewError(hostapi.CodeNotSupported, "")
	}
}
