package hostapi

// Host API 1.17. These are daemon-global Bot Home methods, never live
// permission callbacks or attached-workspace operations.
const (
	MethodCardList                   = "card.list"
	MethodCardGet                    = "card.get"
	MethodCardAnswer                 = "card.answer"
	MethodCardCancel                 = "card.cancel"
	MethodCardDecision               = "card.decision"
	MethodRoutineProposals           = "routine.proposals"
	MethodRoutineProposal            = "routine.proposal"
	MethodRoutineApprove             = "routine.approve"
	MethodRoutineReject              = "routine.reject"
	MethodRoutineList                = "routine.list"
	MethodRoutineGet                 = "routine.get"
	MethodRoutineEnable              = "routine.enable"
	MethodRoutinePause               = "routine.pause"
	MethodRoutineDisable             = "routine.disable"
	MethodRoutineRevoke              = "routine.revoke"
	MethodRoutineHistory             = "routine.history"
	MethodNotificationList           = "notification.list"
	MethodNotificationGet            = "notification.get"
	MethodNotificationRetry          = "notification.retry"
	MethodNotificationChannels       = "notification.channels"
	MethodNotificationChannelPut     = "notification.channel.put"
	MethodNotificationChannelDisable = "notification.channel.disable"
	MethodNotificationChannelTest    = "notification.channel.test"

	CapCardRead           = "sentinel.cards.read.v1"
	CapCardAnswer         = "sentinel.cards.answer.v1"
	CapCardManage         = "sentinel.cards.manage.v1"
	CapRoutineRead        = "routines.read.v1"
	CapRoutineApprove     = "routines.approve.v1"
	CapRoutineManage      = "routines.manage.v1"
	CapRoutineRevoke      = "routines.revoke.v1"
	CapNotificationRead   = "notifications.read.v1"
	CapNotificationRetry  = "notifications.retry.v1"
	CapNotificationManage = "notifications.channels.manage.v1"
	CapNotificationTest   = "notifications.channels.test.v1"
)

var v117Catalog = []Method{
	{MethodCardList, KindQuery, CapCardRead, "SentinelListRequest", "CardListView", true, "1.17"},
	{MethodCardGet, KindQuery, CapCardRead, "CardGetRequest", "CardView", true, "1.17"},
	{MethodCardAnswer, KindCommand, CapCardAnswer, "CardAnswerRequest", "SentinelResult", false, "1.17"},
	{MethodCardCancel, KindCommand, CapCardManage, "CardAnswerRequest", "SentinelResult", false, "1.17"},
	{MethodCardDecision, KindQuery, CapCardRead, "CardGetRequest", "CardView", true, "1.17"},
	{MethodRoutineProposals, KindQuery, CapRoutineRead, "SentinelListRequest", "RoutineListView", true, "1.17"},
	{MethodRoutineProposal, KindQuery, CapRoutineRead, "RoutineGetRequest", "RoutineView", true, "1.17"},
	{MethodRoutineApprove, KindCommand, CapRoutineApprove, "RoutineControlRequest", "SentinelResult", false, "1.17"},
	{MethodRoutineReject, KindCommand, CapRoutineApprove, "RoutineControlRequest", "SentinelResult", false, "1.17"},
	{MethodRoutineList, KindQuery, CapRoutineRead, "SentinelListRequest", "RoutineListView", true, "1.17"},
	{MethodRoutineGet, KindQuery, CapRoutineRead, "RoutineGetRequest", "RoutineView", true, "1.17"},
	{MethodRoutineEnable, KindCommand, CapRoutineManage, "RoutineControlRequest", "SentinelResult", false, "1.17"},
	{MethodRoutinePause, KindCommand, CapRoutineManage, "RoutineControlRequest", "SentinelResult", false, "1.17"},
	{MethodRoutineDisable, KindCommand, CapRoutineManage, "RoutineControlRequest", "SentinelResult", false, "1.17"},
	{MethodRoutineRevoke, KindCommand, CapRoutineRevoke, "RoutineControlRequest", "SentinelResult", false, "1.17"},
	{MethodRoutineHistory, KindQuery, CapRoutineRead, "RoutineGetRequest", "GoalHistoryView", true, "1.17"},
	{MethodNotificationList, KindQuery, CapNotificationRead, "SentinelListRequest", "NotificationListView", true, "1.17"},
	{MethodNotificationGet, KindQuery, CapNotificationRead, "NotificationGetRequest", "NotificationView", true, "1.17"},
	{MethodNotificationRetry, KindCommand, CapNotificationRetry, "NotificationRetryRequest", "SentinelResult", false, "1.17"},
	{MethodNotificationChannels, KindQuery, CapNotificationRead, "SentinelListRequest", "NotificationChannelsView", true, "1.17"},
	{MethodNotificationChannelPut, KindCommand, CapNotificationManage, "NotificationChannelPutRequest", "SentinelResult", false, "1.17"},
	{MethodNotificationChannelDisable, KindCommand, CapNotificationManage, "NotificationChannelRequest", "SentinelResult", false, "1.17"},
	{MethodNotificationChannelTest, KindCommand, CapNotificationTest, "NotificationChannelRequest", "SentinelResult", false, "1.17"},
}

func IsSentinelMethod(name string) bool {
	for _, m := range v117Catalog {
		if m.Name == name {
			return true
		}
	}
	return false
}

func IsSentinelCapability(name string) bool {
	switch name {
	case CapCardRead, CapCardAnswer, CapCardManage, CapRoutineRead, CapRoutineApprove, CapRoutineManage, CapRoutineRevoke,
		CapNotificationRead, CapNotificationRetry, CapNotificationManage, CapNotificationTest:
		return true
	}
	return false
}

// SentinelRequired lists additional static grants beyond the method's own.
// The daemon separately checks the actual source, action, budget and binding.
func SentinelRequired(method string) []string {
	switch method {
	case MethodCardGet, MethodCardList, MethodCardDecision, MethodRoutineProposals, MethodRoutineProposal, MethodRoutineList, MethodRoutineGet, MethodRoutineHistory:
		return []string{CapBotMemoryRead, CapBotInteract}
	case MethodCardAnswer:
		return []string{CapCardRead, CapBotMemoryRead, CapBotInteract}
	case MethodRoutineApprove:
		return []string{CapRoutineRead, CapBotMemoryRead, CapBotInteract, CapGoalManage, CapGoalAuthorize}
	case MethodRoutineEnable:
		return []string{CapRoutineRead, CapRoutineApprove, CapBotMemoryRead, CapBotInteract, CapGoalManage, CapGoalAuthorize}
	case MethodNotificationChannelTest, MethodNotificationRetry:
		return []string{CapNotificationManage}
	}
	return nil
}

type SentinelListRequest struct {
	BotID string `json:"botId"`
	After string `json:"after,omitempty"`
	Limit int    `json:"limit,omitempty"`
}

type CardGetRequest struct {
	BotID  string `json:"botId"`
	CardID string `json:"cardId"`
}

// ChoiceID is required on card.answer and forbidden on card.cancel.
type CardAnswerRequest struct {
	BotID                  string `json:"botId"`
	CardID                 string `json:"cardId"`
	ExpectedDecisionDigest string `json:"expectedDecisionDigest"`
	ChoiceID               string `json:"choiceId,omitempty"`
	ExpectedRevision       int64  `json:"expectedRevision"`
}

// After (an attempt fence) and Limit are only accepted by routine.history.
type RoutineGetRequest struct {
	BotID     string `json:"botId"`
	RoutineID string `json:"routineId"`
	After     int64  `json:"after,omitempty"`
	Limit     int    `json:"limit,omitempty"`
}

type RoutineControlRequest struct {
	BotID            string `json:"botId"`
	RoutineID        string `json:"routineId"`
	ExpectedDigest   string `json:"expectedDigest"`
	ExpectedRevision int64  `json:"expectedRevision"`
}

type NotificationGetRequest struct {
	BotID      string `json:"botId"`
	DeliveryID string `json:"deliveryId"`
}

type NotificationRetryRequest struct {
	BotID            string `json:"botId"`
	DeliveryID       string `json:"deliveryId"`
	ExpectedRevision int64  `json:"expectedRevision"`
}

type NotificationChannelRequest struct {
	BotID            string `json:"botId"`
	ChannelID        string `json:"channelId"`
	ExpectedRevision int64  `json:"expectedRevision"`
}

// Creation requires an explicit zero revision. Webhooks refer to a daemon
// environment variable; neither its value nor a tokenized URL belongs here.
type NotificationChannelPutRequest struct {
	BotID            string `json:"botId"`
	ChannelID        string `json:"channelId"`
	Kind             string `json:"kind"`
	Endpoint         string `json:"endpoint,omitempty"`
	SecretEnv        string `json:"secretEnv,omitempty"`
	ExpectedRevision int64  `json:"expectedRevision"`
}

// SentinelResult is safe for a durable receipt. A recorded decision or an
// enqueued delivery is not evidence of execution or delivery success.
type SentinelResult struct {
	BotID          string `json:"botId"`
	ID             string `json:"id"`
	State          string `json:"state"`
	Revision       int64  `json:"revision"`
	DecisionID     string `json:"decisionId,omitempty"`
	ContinuationID string `json:"continuationId,omitempty"`
	GoalID         string `json:"goalId,omitempty"`
	DeliveryID     string `json:"deliveryId,omitempty"`
}

type CardOption struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	ActionRef string `json:"actionRef,omitempty"`
}

type CardSpec struct {
	Kind             string       `json:"kind"`
	Title            string       `json:"title"`
	Message          string       `json:"message,omitempty"`
	ActionRef        string       `json:"actionRef,omitempty"`
	ConfirmLabel     string       `json:"confirmLabel,omitempty"`
	CancelLabel      string       `json:"cancelLabel,omitempty"`
	Options          []CardOption `json:"options"`
	ExpiresInSeconds int64        `json:"expiresInSeconds"`
}

type CardView struct {
	ID                 string   `json:"id"`
	BotID              string   `json:"botId"`
	BindingID          string   `json:"bindingId,omitempty"`
	GoalID             string   `json:"goalId,omitempty"`
	TurnID             string   `json:"turnId,omitempty"`
	SessionID          string   `json:"sessionId"`
	State              string   `json:"state"`
	Digest             string   `json:"digest"`
	ChoiceID           string   `json:"choiceId,omitempty"`
	DecisionID         string   `json:"decisionId,omitempty"`
	ContinuationID     string   `json:"continuationId,omitempty"`
	ContinuationState  string   `json:"continuationState,omitempty"`
	ContinuationTurnID string   `json:"continuationTurnId,omitempty"`
	Revision           int64    `json:"revision"`
	ExpiresMS          int64    `json:"expiresMs"`
	Spec               CardSpec `json:"spec"`
}

type CardListView struct {
	Cards []CardView `json:"cards"`
	Next  string     `json:"next,omitempty"`
}

type RoutineTrigger struct {
	Kind            string `json:"kind"`
	Source          string `json:"source,omitempty"`
	EventType       string `json:"eventType,omitempty"`
	At              string `json:"at,omitempty"`
	Timezone        string `json:"timezone,omitempty"`
	IntervalSeconds int64  `json:"intervalSeconds,omitempty"`
}

type RoutineQuota struct {
	Attempts int64 `json:"maxAttempts"`
	Requests int64 `json:"maxRequests"`
	Tools    int64 `json:"maxTools"`
	ActiveMS int64 `json:"maxActiveMs"`
}

type RoutineWindow struct {
	Period      string       `json:"period"`
	MaxEpisodes int64        `json:"maxEpisodes"`
	Limits      RoutineQuota `json:"limits"`
}

type RoutineSpec struct {
	Title           string         `json:"title"`
	Objective       string         `json:"objective"`
	Mode            string         `json:"mode"`
	BindingID       string         `json:"bindingId,omitempty"`
	Trigger         RoutineTrigger `json:"trigger"`
	Acceptance      GoalAcceptance `json:"acceptance"`
	Limits          CampaignLimits `json:"limits"`
	RequestedTools  []string       `json:"requestedTools"`
	Discovery       bool           `json:"discovery"`
	MaxItemsPerScan int            `json:"maxItemsPerScan,omitempty"`
	Window          *RoutineWindow `json:"window,omitempty"`
	EpisodeLimits   *RoutineQuota  `json:"episodeLimits,omitempty"`
}

type RoutineView struct {
	ID            string      `json:"id"`
	BotID         string      `json:"botId"`
	BindingID     string      `json:"bindingId,omitempty"`
	GoalID        string      `json:"goalId,omitempty"`
	SessionID     string      `json:"sessionId"`
	State         string      `json:"state"`
	Digest        string      `json:"digest"`
	GrantID       string      `json:"grantId,omitempty"`
	Reason        string      `json:"reason,omitempty"`
	Revision      int64       `json:"revision"`
	GrantRevision int64       `json:"grantRevision,omitempty"`
	Spec          RoutineSpec `json:"spec"`
}

type RoutineListView struct {
	Routines []RoutineView `json:"routines"`
	Next     string        `json:"next,omitempty"`
}

type NotificationView struct {
	ID        string `json:"id"`
	ChannelID string `json:"channelId"`
	EventID   string `json:"eventId"`
	Kind      string `json:"kind"`
	State     string `json:"state"`
	Reason    string `json:"reason,omitempty"`
	Revision  int64  `json:"revision"`
	Attempts  int64  `json:"attempts"`
	DueMS     int64  `json:"dueMs"`
}

type NotificationChannelView struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	State    string `json:"state"`
	Reason   string `json:"reason,omitempty"`
	Revision int64  `json:"revision"`
}

type NotificationListView struct {
	Deliveries []NotificationView `json:"deliveries"`
	Next       string             `json:"next,omitempty"`
}

type NotificationChannelsView struct {
	Channels []NotificationChannelView `json:"channels"`
	Next     string                    `json:"next,omitempty"`
}
