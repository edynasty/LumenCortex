package hostapi

// Host API 1.21: a manually approved, single native candidate.
const (
	MethodGoalCreateV2           = "goal.createV2"
	MethodGoalGetV2              = "goal.getV2"
	MethodGoalBudgetGetV2        = "goal.budget.getV2"
	MethodDispatchPrepareOrderV2 = "bot.dispatch.prepareOrderV2"
	MethodDispatchWorkOrderV2    = "bot.dispatch.workOrderV2"
	MethodDispatchAuthorizeV2    = "bot.dispatch.authorizeV2"
	MethodDispatchStartV2        = "bot.dispatch.startV2"
	MethodDispatchRevokeV2       = "bot.dispatch.revokeV2"
	MethodDispatchEvidenceV2     = "bot.dispatch.evidenceV2"
)

var v121Catalog = []Method{
	{MethodGoalCreateV2, KindCommand, CapGoalManage, "GoalCreateRequestV2", "GoalResult", false, "1.21"},
	{MethodGoalGetV2, KindQuery, CapGoalInspect, "GoalQuery", "GoalViewV2", true, "1.21"},
	{MethodGoalBudgetGetV2, KindQuery, CapGoalInspect, "GoalQuery", "GoalBudgetViewV2", true, "1.21"},
	{MethodDispatchPrepareOrderV2, KindCommand, CapDispatchExecute, "PrepareOrderRequestV2", "OrderReceiptV2", false, "1.21"},
	{MethodDispatchWorkOrderV2, KindQuery, CapDispatchInspect, "OrderQueryV2", "WorkOrderV2", true, "1.21"},
	{MethodDispatchAuthorizeV2, KindCommand, CapDispatchExecute, "OrderCASV2", "OrderReceiptV2", false, "1.21"},
	{MethodDispatchStartV2, KindCommand, CapDispatchExecute, "OrderCASV2", "DispatchReceiptV2", false, "1.21"},
	{MethodDispatchRevokeV2, KindCommand, CapDispatchControl, "OrderCASV2", "OrderReceiptV2", false, "1.21"},
	{MethodDispatchEvidenceV2, KindQuery, CapDispatchInspect, "DispatchQueryV2", "EvidenceV2", true, "1.21"},
}

type Candidate struct {
	Mode                      string           `json:"mode"`
	BaseOID                   string           `json:"baseOid"`
	TargetBranch              string           `json:"targetBranch"`
	GuardChecks               []PinnedCheck    `json:"guardChecks,omitempty"`
	AcceptanceChecks          []PinnedCheck    `json:"acceptanceChecks,omitempty"`
	AllowedChecks             []PinnedCheck    `json:"allowedChecks,omitempty"`
	RequiredKeys              []string         `json:"requiredKeys,omitempty"`
	ReadDeps                  []string         `json:"readDeps,omitempty"`
	Tools                     []string         `json:"tools,omitempty"`
	ProtectedPaths            []string         `json:"protectedPaths,omitempty"`
	AllowProtectedEditPaths   []string         `json:"allowProtectedEditPaths,omitempty"`
	PinnedContracts           []PathPin        `json:"pinnedContracts,omitempty"`
	IgnoredDecisions          []IgnoreDecision `json:"ignoredDecisions,omitempty"`
	AllowPrePassingAcceptance bool             `json:"allowPrePassingAcceptance,omitempty"`
}
type PinnedCheck struct {
	ID            string        `json:"id"`
	SpecDigest    string        `json:"specDigest"`
	ApprovalEpoch int64         `json:"approvalEpoch"`
	ReadOnlyDeps  []ReadOnlyDep `json:"readOnlyDeps,omitempty"`
}
type PathPin struct {
	Path    string `json:"path"`
	BlobOID string `json:"blobOid"`
}
type IgnoreDecision struct {
	Path    string `json:"path"`
	Include bool   `json:"include"`
}

type VerificationCertificate struct {
	SubjectOID     string `json:"subjectOid"`
	TreeOID        string `json:"treeOid"`
	BaseOID        string `json:"baseOid"`
	CheckSetDigest string `json:"checkSetDigest"`
	ApprovalEpoch  int64  `json:"approvalEpoch"`
	PassedBitmap   uint32 `json:"passedBitmap"`
	VerificationID string `json:"verificationId"`
	EvidenceDigest string `json:"evidenceDigest"`
}
type ReadOnlyDep struct {
	Mount           string `json:"mount"`
	ArtifactDigest  string `json:"artifactDigest"`
	ToolchainDigest string `json:"toolchainDigest"`
}
type DispatchLimitsV2 struct {
	VerifyMS   int64 `json:"verifyMs"`
	Requests   int64 `json:"maxRequests"`
	Tools      int64 `json:"maxTools"`
	WallMS     int64 `json:"maxWallMs"`
	DeadlineMS int64 `json:"deadlineMs"`
	Files      int64 `json:"maxChangedFiles"`
	Bytes      int64 `json:"maxChangeBytes"`
	PatchBytes int64 `json:"maxPatchBytes"`
}

type WorkOrderSpecV2 struct {
	SpecVersion int              `json:"specVersion"`
	GoalID      string           `json:"goalId"`
	BindingID   string           `json:"bindingId"`
	Harness     string           `json:"harness"`
	Activation  string           `json:"activation"`
	Objective   string           `json:"objective"`
	Paths       []string         `json:"paths"`
	FinalSHA256 string           `json:"finalSha256,omitempty"`
	Candidate   Candidate        `json:"candidate"`
	Limits      DispatchLimitsV2 `json:"limits"`
}
type PrepareOrderRequestV2 struct {
	BotID string          `json:"botId"`
	Spec  WorkOrderSpecV2 `json:"spec"`
}
type OrderCASV2 struct {
	BotID            string `json:"botId"`
	OrderID          string `json:"orderId"`
	ExpectedRevision int64  `json:"expectedRevision"`
	ExpectedDigest   string `json:"expectedDigest"`
}
type OrderQueryV2 struct {
	BotID   string `json:"botId"`
	OrderID string `json:"orderId"`
}
type DispatchQueryV2 DispatchGetRequest

// BaselineAcceptance is server-observed approval material, never a request field.
type BaselineAcceptance struct {
	Status         string `json:"status"`
	BaseOID        string `json:"baseOid"`
	CheckSetDigest string `json:"checkSetDigest"`
	ApprovalEpoch  int64  `json:"approvalEpoch"`
}

type WorkOrderV2 struct {
	BotID                         string              `json:"botId"`
	OrderID                       string              `json:"orderId"`
	State                         string              `json:"state"`
	Revision                      int64               `json:"revision"`
	Digest                        string              `json:"digest"`
	ConfigDigest                  string              `json:"configDigest"`
	WorkspaceID                   string              `json:"workspaceId"`
	Incarnation                   string              `json:"incarnation"`
	GrantRevision                 int64               `json:"grantRevision"`
	Spec                          WorkOrderSpecV2     `json:"spec"`
	BaselineAcceptance            *BaselineAcceptance `json:"baselineAcceptance,omitempty"`
	NoBusinessAcceptanceCriterion bool                `json:"noBusinessAcceptanceCriterion,omitempty"`
}
type OrderReceiptV2 struct {
	BotID                         string `json:"botId"`
	OrderID                       string `json:"orderId"`
	Revision                      int64  `json:"revision"`
	Digest                        string `json:"digest"`
	State                         string `json:"state"`
	BaselineStatus                string `json:"baselineStatus,omitempty"`
	NoBusinessAcceptanceCriterion bool   `json:"noBusinessAcceptanceCriterion,omitempty"`
}
type DispatchReceiptV2 DispatchResult
type GoalCreateRequestV2 struct {
	BotID       string         `json:"botId"`
	BindingID   string         `json:"bindingId"`
	Mode        string         `json:"mode"`
	Objective   string         `json:"objective"`
	Acceptance  Candidate      `json:"acceptance"`
	FinalSHA256 string         `json:"finalSha256,omitempty"`
	Limits      CampaignLimits `json:"limits"`
}
type GoalQuery GoalGetRequest
type GoalViewV2 struct {
	BotID             string           `json:"botId"`
	GoalID            string           `json:"goalId"`
	BindingID         string           `json:"bindingId"`
	Revision          int64            `json:"revision"`
	State             string           `json:"state"`
	Reason            string           `json:"reason,omitempty"`
	SpecDigest        string           `json:"specDigest"`
	AcceptanceVersion int              `json:"acceptanceVersion"`
	Budget            GoalBudgetViewV2 `json:"budget"`
}
type GoalBudgetViewV2 GoalBudgetView
type EvidenceV2 struct {
	VerifyMSUsed          int64                    `json:"verifyMsUsed"`
	Certificate           *VerificationCertificate `json:"certificate,omitempty"`
	AcceptanceCertificate *VerificationCertificate `json:"acceptanceCertificate,omitempty"`
	MatchedKeyBitmap      uint32                   `json:"matchedKeyBitmap,omitempty"`
	DispatchID            string                   `json:"dispatchId"`
	ResultID              string                   `json:"resultId"`
	OrderDigest           string                   `json:"orderDigest"`
	Harness               string                   `json:"harness"`
	State                 string                   `json:"state"`
	Reason                string                   `json:"reason,omitempty"`
	StopReason            string                   `json:"stopReason,omitempty"`
	FinalSHA256           string                   `json:"finalSha256,omitempty"`
	Digest                string                   `json:"digest"`
	Target                DispatchRunRef           `json:"target"`
	Requests              *int64                   `json:"requests,omitempty"`
	Tools                 *int64                   `json:"tools,omitempty"`
	WallMS                int64                    `json:"wallMs"`
	SettingsConfirmed     bool                     `json:"settingsConfirmed"`
	CleanupConfirmed      bool                     `json:"cleanupConfirmed"`
	Forced                bool                     `json:"forced"`
	Verified              bool                     `json:"verified"`
	ExitCode              *int                     `json:"exitCode,omitempty"`
	Changes               DispatchChanges          `json:"changes"`
	Accounting            string                   `json:"accounting"`
}
