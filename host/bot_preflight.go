package host

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/bot"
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
		return decodePersonalBotRequest(method, params)
	}
}

// Home digests are raw lowercase hex, not the prefixed dispatch witnesses.
var botDocumentDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

func decodePersonalBotRequest(method string, params json.RawMessage) (any, error) {
	var req any
	switch method {
	case hostapi.MethodBotSoulGet:
		req = &hostapi.BotMemoryGetRequest{}
	case hostapi.MethodBotSoulUpdate:
		req = &hostapi.BotMemoryUpdateRequest{}
	case hostapi.MethodBotSkillList:
		req = &hostapi.BotGetRequest{}
	case hostapi.MethodBotSkillGet:
		req = &hostapi.BotSkillGetRequest{}
	case hostapi.MethodBotSkillPut:
		req = &hostapi.BotSkillPutRequest{}
	case hostapi.MethodBotSkillDelete:
		req = &hostapi.BotSkillDeleteRequest{}
	case hostapi.MethodBotChatList:
		req = &hostapi.BotChatListRequest{Limit: 50}
	case hostapi.MethodBotChatCreate:
		req = &hostapi.BotChatCreateRequest{}
	case hostapi.MethodBotChatArchive:
		req = &hostapi.BotChatArchiveRequest{}
	case hostapi.MethodBotChatDelete:
		req = &hostapi.BotChatDeleteRequest{}
	case hostapi.MethodBotChatSend:
		req = &hostapi.BotChatSendRequest{}
	case hostapi.MethodBotChatHistory:
		req = &hostapi.BotChatHistoryRequest{Limit: 50}
	default:
		return nil, hostapi.NewError(hostapi.CodeNotSupported, "")
	}
	// Strict presence checks must precede unmarshalling: an omitted digest
	// cannot authorize creation, nor may an omitted false restore a chat.
	if err := decode(params, req); err != nil {
		return nil, err
	}
	if err := validatePersonalBotRequest(req); err != nil {
		return nil, err
	}
	return req, nil
}

// Only check static properties here. The current digest, revision, binding
// and archive state must not prevent replay of an existing command receipt.
func validatePersonalBotRequest(req any) error {
	id := hostapi.ValidGoalID
	skill := func(name string) bool { return hostapi.ValidBotSkillName(name) && bot.SafeText(name) }
	side := func(chat string, revision int64) bool { return id(chat) && chat != hostapi.BotChatMain && revision > 0 }
	var valid bool
	switch p := req.(type) {
	case *hostapi.BotMemoryGetRequest:
		valid = bot.ValidID(p.BotID)
	case *hostapi.BotMemoryUpdateRequest:
		if len(p.Content) > hostapi.MaxBotMemoryBytes {
			return hostapi.NewError(hostapi.CodePayloadTooLarge, "")
		}
		valid = bot.ValidID(p.BotID) && botDocumentDigest.MatchString(p.ExpectedDigest) && bot.SafeText(p.Content)
	case *hostapi.BotGetRequest:
		valid = bot.ValidID(p.BotID)
	case *hostapi.BotSkillGetRequest:
		valid = bot.ValidID(p.BotID) && skill(p.Name)
	case *hostapi.BotSkillPutRequest:
		if len(p.Content) > hostapi.MaxBotSkillBytes {
			return hostapi.NewError(hostapi.CodePayloadTooLarge, "")
		}
		valid = bot.ValidID(p.BotID) && skill(p.Name) && (p.ExpectedDigest == "" || botDocumentDigest.MatchString(p.ExpectedDigest)) && bot.SafeText(p.Content)
	case *hostapi.BotSkillDeleteRequest:
		valid = bot.ValidID(p.BotID) && skill(p.Name) && botDocumentDigest.MatchString(p.ExpectedDigest)
	case *hostapi.BotChatListRequest:
		valid = bot.ValidID(p.BotID) && (p.After == "" || id(p.After)) && p.Limit > 0 && p.Limit <= 100
	case *hostapi.BotChatCreateRequest:
		valid = bot.ValidID(p.BotID) && (p.BindingID == "" || id(p.BindingID)) && len(p.Title) <= 160 && strings.TrimSpace(p.Title) != "" && strings.IndexFunc(p.Title, unicode.IsControl) == -1
	case *hostapi.BotChatArchiveRequest:
		valid = bot.ValidID(p.BotID) && side(p.ChatID, p.ExpectedRevision)
	case *hostapi.BotChatDeleteRequest:
		valid = bot.ValidID(p.BotID) && side(p.ChatID, p.ExpectedRevision)
	case *hostapi.BotChatSendRequest:
		valid = bot.ValidID(p.BotID) && id(p.ChatID) && len(p.Input) <= 8192 && strings.TrimSpace(p.Input) != ""
	case *hostapi.BotChatHistoryRequest:
		valid = bot.ValidID(p.BotID) && id(p.ChatID) && p.Before >= 0 && p.Limit > 0 && p.Limit <= 100
	}
	if !valid {
		return hostapi.NewError(hostapi.CodeInvalidArgument, "invalid private bot request")
	}
	return nil
}
