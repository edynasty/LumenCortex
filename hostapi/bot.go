package hostapi

// Host API 1.15. Bot homes are daemon-global, not attached workspaces. A
// workspace ID is only an operand of a binding, never the scope of a call.
const (
	MethodBotList          = "bot.list"
	MethodBotGet           = "bot.get"
	MethodBotCreate        = "bot.create"
	MethodBotSetEnabled    = "bot.setEnabled"
	MethodBotTurnStart     = "bot.turn.start"
	MethodBotTurnGet       = "bot.turn.get"
	MethodBotTurnCancel    = "bot.turn.cancel"
	MethodBotMemoryGet     = "bot.memory.get"
	MethodBotMemoryUpdate  = "bot.memory.update"
	MethodBotBindingList   = "bot.binding.list"
	MethodBotBindingPut    = "bot.binding.put"
	MethodBotBindingRevoke = "bot.binding.revoke"

	CapBotInspect       = "bot.inspect.v1"
	CapBotManage        = "bot.manage.v1"
	CapBotInteract      = "bot.interact.v1"
	CapBotMemoryRead    = "bot.memory.read.v1"
	CapBotMemoryWrite   = "bot.memory.write.v1"
	CapBotBindingManage = "bot.binding.manage.v1"
)

var v115Catalog = []Method{
	{MethodBotList, KindQuery, CapBotInspect, "BotListRequest", "BotListView", true, "1.15"},
	{MethodBotGet, KindQuery, CapBotInspect, "BotGetRequest", "BotView", true, "1.15"},
	{MethodBotCreate, KindCommand, CapBotManage, "BotCreateRequest", "BotView", false, "1.15"},
	{MethodBotSetEnabled, KindCommand, CapBotManage, "BotSetEnabledRequest", "BotView", false, "1.15"},
	{MethodBotTurnStart, KindCommand, CapBotInteract, "BotTurnStartRequest", "BotTurnResult", false, "1.15"},
	{MethodBotTurnGet, KindQuery, CapBotInteract, "BotTurnGetRequest", "BotTurnView", true, "1.15"},
	{MethodBotTurnCancel, KindCommand, CapBotInteract, "BotTurnCancelRequest", "BotTurnResult", false, "1.15"},
	{MethodBotMemoryGet, KindQuery, CapBotMemoryRead, "BotMemoryGetRequest", "BotMemoryView", true, "1.15"},
	{MethodBotMemoryUpdate, KindCommand, CapBotMemoryWrite, "BotMemoryUpdateRequest", "BotMemoryUpdateResult", false, "1.15"},
	{MethodBotBindingList, KindQuery, CapBotBindingManage, "BotBindingListRequest", "BotBindingListView", true, "1.15"},
	{MethodBotBindingPut, KindCommand, CapBotBindingManage, "BotBindingPutRequest", "BotBindingView", false, "1.15"},
	{MethodBotBindingRevoke, KindCommand, CapBotBindingManage, "BotBindingRevokeRequest", "BotBindingView", false, "1.15"},
}

// IsBotMethod includes all daemon-global Home operations.
func IsBotMethod(name string) bool {
	for _, methods := range [][]Method{v115Catalog, v120Catalog} {
		for _, m := range methods {
			if m.Name == name {
				return true
			}
		}
	}
	return IsGoalMethod(name) || IsSentinelMethod(name) || IsDispatchMethod(name)
}

func IsBotCapability(name string) bool {
	switch name {
	case CapBotInspect, CapBotManage, CapBotInteract, CapBotMemoryRead, CapBotMemoryWrite, CapBotBindingManage:
		return true
	}
	return IsGoalCapability(name) || IsSentinelCapability(name) || IsDispatchCapability(name)
}

type BotListRequest struct{}

type BotListView struct {
	Bots []BotView `json:"bots"`
}

type BotGetRequest struct {
	BotID string `json:"botId"`
}

type BotCreateRequest struct {
	BotID       string `json:"botId"`
	DisplayName string `json:"displayName"`
}

type BotSetEnabledRequest struct {
	BotID   string `json:"botId"`
	Enabled bool   `json:"enabled"`
}

type BotView struct {
	BotID       string `json:"botId"`
	DisplayName string `json:"displayName"`
	Agent       string `json:"agent"`
	Enabled     bool   `json:"enabled"`
	Revision    int64  `json:"revision"`
	State       string `json:"state"`
	Reason      string `json:"reason,omitempty"`
}

type BotTurnStartRequest struct {
	BotID     string `json:"botId"`
	Input     string `json:"input"`
	BindingID string `json:"bindingId,omitempty"`
}

type BotTurnGetRequest struct {
	BotID  string `json:"botId"`
	TurnID string `json:"turnId"`
}

type BotTurnCancelRequest struct {
	BotID  string `json:"botId"`
	TurnID string `json:"turnId"`
}

// BotTurnResult records admission or cancellation, not the model's answer.
// Only a fresh authorized query may read user-visible output.
type BotTurnResult struct {
	TurnID string `json:"turnId"`
	State  string `json:"state"`
}

type BotTurnView struct {
	BotID     string `json:"botId"`
	TurnID    string `json:"turnId"`
	BindingID string `json:"bindingId,omitempty"`
	State     string `json:"state"`
	Reason    string `json:"reason,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
	RunID     string `json:"runId,omitempty"`
	Epoch     int64  `json:"epoch,omitempty"`
	Text      string `json:"text,omitempty"`
}

type BotMemoryGetRequest struct {
	BotID string `json:"botId"`
}

type BotMemoryView struct {
	Content  string `json:"content"`
	Digest   string `json:"digest"`
	Revision int64  `json:"revision"`
}

// MaxBotMemoryBytes limits the UTF-8 document before JSON encoding.
const MaxBotMemoryBytes = 8 << 10

// BotMemoryUpdateRequest replaces the document at ExpectedDigest. An explicit
// empty string clears it; omission is not a clear operation.
type BotMemoryUpdateRequest struct {
	BotID          string `json:"botId"`
	ExpectedDigest string `json:"expectedDigest"`
	Content        string `json:"content"`
}

type BotMemoryUpdateResult struct {
	Digest   string `json:"digest"`
	Revision int64  `json:"revision"`
}

type BotBindingListRequest struct {
	BotID string `json:"botId"`
}

type BotBindingListView struct {
	Bindings []BotBindingView `json:"bindings"`
}

type BotBindingPutRequest struct {
	BotID       string `json:"botId"`
	WorkspaceID string `json:"workspaceId"`
}

type BotBindingRevokeRequest struct {
	BotID     string `json:"botId"`
	BindingID string `json:"bindingId"`
}

type BotBindingView struct {
	BotID       string `json:"botId"`
	BindingID   string `json:"bindingId"`
	WorkspaceID string `json:"workspaceId"`
	State       string `json:"state"`
	Reason      string `json:"reason,omitempty"`
}
