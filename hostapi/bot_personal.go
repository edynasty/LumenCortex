package hostapi

import (
	"regexp"
	"strings"
)

// Host API 1.20. These operations address a daemon-owned Home, never a
// workspace attachment. Identity and skill writes do not confer authority.
const (
	MethodBotSoulGet     = "bot.soul.get"
	MethodBotSoulUpdate  = "bot.soul.update"
	MethodBotSkillList   = "bot.skill.list"
	MethodBotSkillGet    = "bot.skill.get"
	MethodBotSkillPut    = "bot.skill.put"
	MethodBotSkillDelete = "bot.skill.delete"
	MethodBotChatList    = "bot.chat.list"
	MethodBotChatCreate  = "bot.chat.create"
	MethodBotChatArchive = "bot.chat.archive"
	MethodBotChatDelete  = "bot.chat.delete"
	MethodBotChatSend    = "bot.chat.send"
	MethodBotChatHistory = "bot.chat.history"

	MaxBotSkillBytes = 128 << 10
	BotChatMain      = "main"
)

var v120Catalog = []Method{
	{MethodBotSoulGet, KindQuery, CapBotMemoryRead, "BotMemoryGetRequest", "BotMemoryView", true, "1.20"},
	{MethodBotSoulUpdate, KindCommand, CapBotMemoryWrite, "BotMemoryUpdateRequest", "BotMemoryUpdateResult", false, "1.20"},
	{MethodBotSkillList, KindQuery, CapBotMemoryRead, "BotGetRequest", "BotSkillListView", true, "1.20"},
	{MethodBotSkillGet, KindQuery, CapBotMemoryRead, "BotSkillGetRequest", "BotSkillView", true, "1.20"},
	{MethodBotSkillPut, KindCommand, CapBotMemoryWrite, "BotSkillPutRequest", "BotSkillResult", false, "1.20"},
	{MethodBotSkillDelete, KindCommand, CapBotMemoryWrite, "BotSkillDeleteRequest", "BotSkillResult", false, "1.20"},
	{MethodBotChatList, KindQuery, CapBotInteract, "BotChatListRequest", "BotChatListView", true, "1.20"},
	{MethodBotChatCreate, KindCommand, CapBotInteract, "BotChatCreateRequest", "BotChatResult", false, "1.20"},
	{MethodBotChatArchive, KindCommand, CapBotInteract, "BotChatArchiveRequest", "BotChatResult", false, "1.20"},
	{MethodBotChatDelete, KindCommand, CapBotInteract, "BotChatDeleteRequest", "BotChatResult", false, "1.20"},
	{MethodBotChatSend, KindCommand, CapBotInteract, "BotChatSendRequest", "BotTurnResult", false, "1.20"},
	{MethodBotChatHistory, KindQuery, CapBotInteract, "BotChatHistoryRequest", "BotChatHistoryView", true, "1.20"},
}

// BotChatRequired returns the grants needed in addition to bot.interact.v1.
func BotChatRequired(method string) []string {
	switch method {
	case MethodBotChatDelete:
		return []string{CapBotMemoryRead, CapBotManage}
	case MethodBotChatList, MethodBotChatCreate, MethodBotChatArchive, MethodBotChatSend, MethodBotChatHistory:
		return []string{CapBotMemoryRead}
	}
	return nil
}

var (
	botSkillName      = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]{0,63}$`)
	botSkillDevice    = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[1-9]|lpt[1-9])(\.|$)`)
	botSkillSensitive = regexp.MustCompile(`(?i)lcx_tok_|sk-[a-z0-9_-]{8,}|(?:^|[._-])(?:bearer|password|passwd|passphrase|credentials?|secret|authorization|api[_-]?key|private[_-]?key|token|cookie)(?:[._-]|$)`)
)

// ValidBotSkillName checks a single portable directory component. The Home
// must independently check sensitivity, directory identity and file safety.
func ValidBotSkillName(name string) bool {
	return botSkillName.MatchString(name) && !strings.HasSuffix(name, ".") && !botSkillDevice.MatchString(name) && !botSkillSensitive.MatchString(name)
}

type BotSkillListView struct {
	Skills []BotSkillInfo `json:"skills"`
}

type BotSkillInfo struct {
	Name   string `json:"name"`
	Digest string `json:"digest"`
}

type BotSkillGetRequest struct {
	BotID string `json:"botId"`
	Name  string `json:"name"`
}

type BotSkillView struct {
	Name    string `json:"name"`
	Content string `json:"content"`
	Digest  string `json:"digest"`
}

// BotSkillPutRequest requires an explicit empty ExpectedDigest for creation,
// or the current lowercase SHA-256 hex digest for replacement.
type BotSkillPutRequest struct {
	BotID          string `json:"botId"`
	Name           string `json:"name"`
	ExpectedDigest string `json:"expectedDigest"`
	Content        string `json:"content"`
}

type BotSkillDeleteRequest struct {
	BotID          string `json:"botId"`
	Name           string `json:"name"`
	ExpectedDigest string `json:"expectedDigest"`
}

// BotSkillResult identifies the published or deleted bytes, without retaining
// the private document in the command receipt.
type BotSkillResult struct {
	Digest string `json:"digest"`
}

type BotChatListRequest struct {
	BotID string `json:"botId"`
	After string `json:"after,omitempty"`
	Limit int    `json:"limit,omitempty"`
}

// Busy covers the entire Home, including reservations before Run admission.
// A missing field from an earlier 1.20 daemon means unknown, not idle.
// RunningChat is independent of pagination and only identifies a visible,
// admitted conversation. Other work holds the slot without disclosing its owner.
type BotChatListView struct {
	Chats       []BotChatView `json:"chats"`
	Next        string        `json:"next,omitempty"`
	Busy        *bool         `json:"busy,omitempty"`
	RunningChat *BotChatView  `json:"runningChat,omitempty"`
}

type BotChatView struct {
	ChatID       string `json:"chatId"`
	Title        string `json:"title"`
	BindingID    string `json:"bindingId,omitempty"`
	BindingState string `json:"bindingState,omitempty"`
	Archived     bool   `json:"archived"`
	Revision     int64  `json:"revision"`
	TurnID       string `json:"turnId,omitempty"`
	State        string `json:"state,omitempty"`
}

// BotChatCreateRequest creates a side chat. Only creation can pin a binding;
// the permanent main chat is always unbound.
type BotChatCreateRequest struct {
	BotID     string `json:"botId"`
	Title     string `json:"title"`
	BindingID string `json:"bindingId,omitempty"`
}

type BotChatArchiveRequest struct {
	BotID            string `json:"botId"`
	ChatID           string `json:"chatId"`
	ExpectedRevision int64  `json:"expectedRevision"`
	Archived         bool   `json:"archived"`
}

type BotChatDeleteRequest struct {
	BotID            string `json:"botId"`
	ChatID           string `json:"chatId"`
	ExpectedRevision int64  `json:"expectedRevision"`
}

type BotChatResult struct {
	ChatID   string `json:"chatId"`
	Revision int64  `json:"revision"`
}

type BotChatSendRequest struct {
	BotID  string `json:"botId"`
	ChatID string `json:"chatId"`
	Input  string `json:"input"`
}

// BotChatHistoryRequest pages backwards from an exclusive sequence number.
// Omitting Before selects the latest page, still in ascending sequence order.
type BotChatHistoryRequest struct {
	BotID  string `json:"botId"`
	ChatID string `json:"chatId"`
	Before int64  `json:"before,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

type BotChatHistoryView struct {
	Chat     BotChatView      `json:"chat"`
	Messages []BotChatMessage `json:"messages"`
	Next     int64            `json:"next,omitempty"`
	Step     int64            `json:"step,omitempty"`
	Tool     string           `json:"tool,omitempty"`
}

// BotChatMessage projects visible text and tool names only, never arguments,
// raw tool results or model reasoning.
type BotChatMessage struct {
	Seq       int64  `json:"seq"`
	Role      string `json:"role"`
	Text      string `json:"text,omitempty"`
	Tool      string `json:"tool,omitempty"`
	CardID    string `json:"cardId,omitempty"`
	RoutineID string `json:"routineId,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}
