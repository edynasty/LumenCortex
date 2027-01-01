package hostapi

// Host 1.23 keeps all earlier request and reply shapes immutable.
const (
	MethodGoalBudgetUpdateV2           = "goal.budget.updateV2"
	MethodDelegationPrepare            = "bot.delegation.prepare"
	MethodDelegationAuthorize          = "bot.delegation.authorize"
	MethodDelegationRevoke             = "bot.delegation.revoke"
	MethodDelegationList               = "bot.delegation.list"
	MethodWorktreesDispatchHolds       = "worktrees.dispatchHolds"
	MethodWorktreesResolveDispatchHold = "worktrees.resolveDispatchHold"
	MethodHubRespawnDriftedTask        = "hub.respawnDriftedTask"
)

var v123Catalog = []Method{
	{MethodGoalBudgetUpdateV2, KindCommand, CapGoalManage, "GoalBudgetUpdateRequestV2", "GoalResult", false, "1.23"},
	{MethodDelegationPrepare, KindCommand, CapDispatchExecute, "PrepareEnvelopeRequest", "EnvelopeResult", false, "1.23"},
	{MethodDelegationAuthorize, KindCommand, CapDispatchExecute, "EnvelopeCAS", "EnvelopeResult", false, "1.23"},
	{MethodDelegationRevoke, KindCommand, CapDispatchControl, "EnvelopeCAS", "EnvelopeResult", false, "1.23"},
	{MethodDelegationList, KindQuery, CapDispatchInspect, "EnvelopeQuery", "EnvelopePage", true, "1.23"},
}

var v123AttachedCatalog = []Method{
	{MethodWorktreesDispatchHolds, KindQuery, CapWorktreesManage, "DispatchHoldQuery", "DispatchHoldPage", true, "1.23"},
	{MethodWorktreesResolveDispatchHold, KindCommand, CapDispatchResolve, "DispatchHoldResolution", "DispatchHoldReceipt", false, "1.23"},
	{MethodHubRespawnDriftedTask, KindCommand, CapHubControl, "HubRespawnDriftedRequest", "HubCommandOutcomeView", false, "1.23"},
}

type BudgetCeiling struct {
	Limits           CampaignLimits `json:"limits"`
	MaxExtDispatches int64          `json:"maxExtDispatches"`
	MaxExtWallMS     int64          `json:"maxExtWallMs"`
}

type GoalBudgetUpdateRequestV2 struct {
	BotID            string        `json:"botId"`
	GoalID           string        `json:"goalId"`
	ExpectedRevision int64         `json:"expectedRevision"`
	ExpectedDigest   string        `json:"expectedDigest"`
	RoutineID        string        `json:"routineId,omitempty"`
	RoutineDigest    string        `json:"routineDigest,omitempty"`
	RoutineRevision  int64         `json:"routineRevision,omitempty"`
	GrantID          string        `json:"grantId,omitempty"`
	GrantRevision    int64         `json:"grantRevision,omitempty"`
	Before           BudgetCeiling `json:"before"`
	After            BudgetCeiling `json:"after"`
}

type EnvelopeSpec struct {
	GoalID              string           `json:"goalId"`
	BindingID           string           `json:"bindingId"`
	TargetRef           string           `json:"targetRef"`
	AllowedPaths        []string         `json:"allowedPaths"`
	ReadOnlyPaths       []string         `json:"readOnlyPaths,omitempty"`
	ProtectedPaths      []string         `json:"protectedPaths,omitempty"`
	AllowedHarnesses    []string         `json:"allowedHarnesses"`
	AllowedProfiles     []string         `json:"allowedProfiles"`
	Candidate           Candidate        `json:"candidate"`
	MaxPerOrderLimits   DispatchLimitsV2 `json:"maxPerOrderLimits"`
	ExternalFallback    bool             `json:"externalFallback"`
	MaxPublishVerifyMS  int64            `json:"maxPublishVerifyMs"`
	AllowSeatManagement bool             `json:"allowSeatManagement,omitempty"`
	AllowAutoMerge      bool             `json:"allowAutoMerge"`
	Activation          string           `json:"activation"`
	Model               string           `json:"model,omitempty"`
	Mode                string           `json:"mode,omitempty"`
	MaxCognitionMode    string           `json:"maxCognitionMode"`
	NetworkPolicy       string           `json:"networkPolicy"`
	ExpiresMS           int64            `json:"expiresMs"`
}

type PrepareEnvelopeRequest struct {
	BotID            string       `json:"botId"`
	ExpectedRevision int64        `json:"expectedRevision"`
	Spec             EnvelopeSpec `json:"spec"`
}

type EnvelopeCAS struct {
	BotID            string `json:"botId"`
	EnvelopeID       string `json:"envelopeId"`
	ExpectedRevision int64  `json:"expectedRevision"`
	ExpectedDigest   string `json:"expectedDigest"`
	External         bool   `json:"external"`
}

type EnvelopeQuery struct {
	BotID  string `json:"botId"`
	GoalID string `json:"goalId"`
	Cursor string `json:"cursor,omitempty"`
	Limit  int    `json:"limit"`
}

type EnvelopeResult struct {
	BotID      string `json:"botId"`
	GoalID     string `json:"goalId"`
	EnvelopeID string `json:"envelopeId"`
	Revision   int64  `json:"revision"`
	Digest     string `json:"digest"`
	State      string `json:"state"`
	ExpiresMS  int64  `json:"expiresMs"`
}

type EnvelopeView struct {
	Receipt                       EnvelopeResult      `json:"receipt"`
	WorkspaceID                   string              `json:"workspaceId"`
	Incarnation                   string              `json:"incarnation"`
	ScopeGeneration               int64               `json:"scopeGeneration"`
	AuthorityRevision             int64               `json:"authorityRevision"`
	ClientID                      string              `json:"clientId"`
	Generation                    string              `json:"generation"`
	Spec                          EnvelopeSpec        `json:"spec"`
	ConfigDigest                  string              `json:"configDigest,omitempty"`
	ExternalDigest                string              `json:"externalDigest,omitempty"`
	DeliveryPolicy                string              `json:"deliveryPolicy,omitempty"`
	BaselineAcceptance            *BaselineAcceptance `json:"baselineAcceptance,omitempty"`
	NoBusinessAcceptanceCriterion bool                `json:"noBusinessAcceptanceCriterion"`
}

type EnvelopePage struct {
	Items      []EnvelopeView `json:"items"`
	NextCursor string         `json:"nextCursor,omitempty"`
}

type DispatchHoldQuery struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	After        int64  `json:"after"`
	Limit        int    `json:"limit"`
}

type DispatchHoldView struct {
	Home                string `json:"home"`
	DispatchID          string `json:"dispatchId"`
	Incarnation         string `json:"incarnation"`
	CheckoutID          string `json:"checkoutId"`
	Harness             string `json:"harness"`
	State               string `json:"state"`
	Fence               int64  `json:"fence"`
	UntilMS             int64  `json:"untilMs"`
	Digest              string `json:"digest"`
	ExecutorUnconfirmed bool   `json:"executorUnconfirmed"`
	EffectUnconfirmed   bool   `json:"effectUnconfirmed"`
}

type DispatchHoldPage struct {
	Items      []DispatchHoldView `json:"items"`
	NextCursor int64              `json:"nextCursor,omitempty"`
}

type DispatchHoldResolution struct {
	Scope                 Scope  `json:"scope"`
	AttachmentID          string `json:"attachmentId"`
	Home                  string `json:"home"`
	DispatchID            string `json:"dispatchId"`
	Incarnation           string `json:"incarnation"`
	CheckoutID            string `json:"checkoutId"`
	ExpectedFence         int64  `json:"expectedFence"`
	Digest                string `json:"digest"`
	ProcessTreeStopped    bool   `json:"processTreeStopped"`
	CheckoutClean         bool   `json:"checkoutClean"`
	ExternalSessionClosed bool   `json:"externalSessionClosed"`
}

type DispatchHoldReceipt struct {
	Home        string `json:"home"`
	DispatchID  string `json:"dispatchId"`
	Fence       int64  `json:"fence"`
	State       string `json:"state"`
	ProofDigest string `json:"proofDigest"`
}

type HubRespawnDriftedRequest struct {
	Scope               Scope  `json:"scope"`
	AttachmentID        string `json:"attachmentId"`
	TaskID              string `json:"taskId"`
	ChildSessionID      string `json:"childSessionId"`
	WorkUnitID          string `json:"workUnitId"`
	ExpectedContractRev int64  `json:"expectedContractRev"`
	ExpectedRevision    int64  `json:"expectedRevision"`
}
