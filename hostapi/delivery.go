package hostapi

// Delivery is selected by the creation method, never by changing the meaning
// of goal.createV2. Only checks-mode GoalCreateRequestV2 is valid here.
const (
	MethodGoalCreateDelivery      = "goal.createDelivery"
	MethodDispatchMerge           = "bot.dispatch.merge"
	MethodDispatchMerges          = "bot.dispatch.merges"
	MethodDispatchCancelMerge     = "bot.dispatch.cancelMerge"
	MethodDispatchResolveMerge    = "bot.dispatch.resolveMerge"
	MethodWorktreesPendingApply   = "worktrees.pendingApply"
	MethodWorktreesVerifyAndApply = "worktrees.verifyAndApply"
	MethodWorktreesResolveApply   = "worktrees.resolveApply"
)

var v122Catalog = []Method{
	{MethodGoalCreateDelivery, KindCommand, CapGoalManage, "GoalCreateRequestV2", "GoalResult", false, "1.22"},
	{MethodDispatchMerge, KindCommand, CapDispatchExecute, "DispatchMergeRequest", "DispatchMergeView", false, "1.22"},
	{MethodDispatchMerges, KindQuery, CapDispatchInspect, "MergeQuery", "MergePage", true, "1.22"},
	{MethodDispatchCancelMerge, KindCommand, CapDispatchControl, "MergeDecision", "DispatchMergeView", false, "1.22"},
	{MethodDispatchResolveMerge, KindCommand, CapDispatchResolve, "MergeResolution", "DispatchMergeView", false, "1.22"},
}

var v122AttachedCatalog = []Method{
	{MethodWorktreesPendingApply, KindQuery, CapWorktreesManage, "WorktreesPendingApplyRequest", "WorktreesVerifyApplyView", true, "1.22"},
	{MethodWorktreesVerifyAndApply, KindCommand, CapWorktreesManage, "WorktreesVerifyApplyRequest", "WorktreesVerifyApplyView", false, "1.22"},
	{MethodWorktreesResolveApply, KindCommand, CapWorktreesManage, "ApplyResolution", "WorktreesVerifyApplyView", false, "1.22"},
}

type DispatchMergeRequest struct {
	BotID            string `json:"botId"`
	GoalID           string `json:"goalId"`
	DispatchID       string `json:"dispatchId"`
	SourceCommit     string `json:"sourceCommit"`
	TargetRef        string `json:"targetRef"`
	ExpectedOldOID   string `json:"expectedOldOid"`
	ExpectedRevision int64  `json:"expectedRevision"`
	VerifyMS         int64  `json:"verifyMs"`
	ExpiryMS         int64  `json:"expiryMs"`
}

type MergeQuery struct {
	BotID  string `json:"botId"`
	GoalID string `json:"goalId"`
	Cursor string `json:"cursor,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

// Rejecting a pending candidate omits MergeID and explicitly supplies fence 0.
// A queued merge also starts at fence 0, but must be addressed by its ID.
type MergeDecision struct {
	BotID            string `json:"botId"`
	GoalID           string `json:"goalId"`
	DispatchID       string `json:"dispatchId"`
	MergeID          string `json:"mergeId,omitempty"`
	SourceCommit     string `json:"sourceCommit"`
	ExpectedRevision int64  `json:"expectedRevision"`
	ExpectedFence    int64  `json:"expectedFence"`
}

// The caller supplies observations, not a verdict. The daemon verifies them.
type MergeResolution struct {
	BotID          string `json:"botId"`
	GoalID         string `json:"goalId"`
	MergeID        string `json:"mergeId"`
	ActualOID      string `json:"actualOid"`
	EvidenceDigest string `json:"evidenceDigest"`
	ExpectedFence  int64  `json:"expectedFence"`
}

type DispatchMergeView struct {
	BotID          string `json:"botId"`
	GoalID         string `json:"goalId"`
	DispatchID     string `json:"dispatchId"`
	MergeID        string `json:"mergeId,omitempty"`
	SourceCommit   string `json:"sourceCommit"`
	TargetRef      string `json:"targetRef"`
	ExpectedOldOID string `json:"expectedOldOid"`
	CandidateOID   string `json:"candidateOid,omitempty"`
	CandidateTree  string `json:"candidateTree,omitempty"`
	State          string `json:"state"`
	Reason         string `json:"reason,omitempty"`
	EvidenceDigest string `json:"evidenceDigest,omitempty"`
	Fence          int64  `json:"fence"`
	Revision       int64  `json:"revision"`
	VerifyMS       int64  `json:"verifyMs"`
	ExpiryMS       int64  `json:"expiryMs"`
}

type MergePage struct {
	Items      []DispatchMergeView `json:"items"`
	NextCursor string              `json:"nextCursor,omitempty"`
}

type WorktreesPendingApplyRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
}

type WorktreesVerifyApplyRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	GoalID       string `json:"goalId"`
	DeliveryOID  string `json:"deliveryOid"`
	TargetBranch string `json:"targetBranch"`
	ExpectedHead string `json:"expectedHead"`
}

// Namespace and CommandID identify the original execution. The resolution's
// own distinct command identity travels in the IPC envelope.
type ApplyResolution struct {
	Scope         Scope  `json:"scope"`
	AttachmentID  string `json:"attachmentId"`
	Namespace     string `json:"namespace"`
	CommandID     string `json:"commandId"`
	ExpectedState string `json:"expectedState"`
	ProofDigest   string `json:"proofDigest"`
}

type WorktreesVerifyApplyView struct {
	Namespace   string `json:"namespace,omitempty"`
	CommandID   string `json:"commandId,omitempty"`
	State       string `json:"state"`
	Reason      string `json:"reason,omitempty"`
	DeliveryOID string `json:"deliveryOid"`
	ProofDigest string `json:"proofDigest"`
}
