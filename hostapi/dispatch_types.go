package hostapi

type DispatchPageRequest struct {
	BotID          string `json:"botId"`
	Cursor         string `json:"cursor,omitempty"`
	Limit          int    `json:"limit,omitempty"`
	IncludeBlocked bool   `json:"includeBlocked,omitempty"`
}

type DispatchHarnessRequest struct {
	BotID     string `json:"botId"`
	BindingID string `json:"bindingId"`
	Model     string `json:"model,omitempty"`
	Mode      string `json:"mode,omitempty"`
}

type DispatchGetRequest struct {
	BotID      string `json:"botId"`
	DispatchID string `json:"dispatchId"`
}

type WorkOrderRequest struct {
	BotID   string `json:"botId"`
	OrderID string `json:"orderId,omitempty"`
	GoalID  string `json:"goalId,omitempty"`
	Cursor  string `json:"cursor,omitempty"`
	Limit   int    `json:"limit,omitempty"`
}

type PrepareOrderRequest struct {
	BotID string        `json:"botId"`
	Spec  WorkOrderSpec `json:"spec"`
}

type OrderDecisionRequest struct {
	BotID                 string `json:"botId"`
	OrderID               string `json:"orderId"`
	ExpectedOrderRevision int64  `json:"expectedOrderRevision"`
	ExpectedDigest        string `json:"expectedDigest"`
}

type DispatchInstructionRequest struct {
	BotID                   string `json:"botId"`
	DispatchID              string `json:"dispatchId"`
	ExpectedControlRevision int64  `json:"expectedControlRevision"`
	Instruction             string `json:"instruction"`
}

type DispatchStartRequest struct {
	BotID                 string `json:"botId"`
	BindingID             string `json:"bindingId"`
	WorkOrderRef          string `json:"workOrderRef"`
	ExpectedOrderRevision int64  `json:"expectedOrderRevision"`
	Harness               string `json:"harness,omitempty"`
}

type DispatchSteerRequest struct {
	BotID                   string `json:"botId"`
	DispatchID              string `json:"dispatchId"`
	ExpectedControlRevision int64  `json:"expectedControlRevision"`
	InstructionRef          string `json:"instructionRef"`
}

type DispatchStopRequest struct {
	BotID                   string `json:"botId"`
	DispatchID              string `json:"dispatchId"`
	ExpectedControlRevision int64  `json:"expectedControlRevision"`
	Reason                  string `json:"reason"`
}

type DispatchPermissionRequest struct {
	BotID        string `json:"botId"`
	DispatchID   string `json:"dispatchId"`
	SessionID    string `json:"sessionId"`
	RunID        string `json:"runId"`
	Epoch        int64  `json:"epoch"`
	Fence        int64  `json:"fence"`
	PermissionID string `json:"permissionId"`
	Decision     string `json:"decision"`
}

type DispatchLimits struct {
	Requests         int64 `json:"maxRequests"`
	Tools            int64 `json:"maxTools"`
	WallMS           int64 `json:"maxWallMs"`
	DeadlineMS       int64 `json:"deadlineMs"`
	Files            int64 `json:"maxChangedFiles"`
	Bytes            int64 `json:"maxChangeBytes"`
	PatchBytes       int64 `json:"maxPatchBytes"`
	ExternalFallback bool  `json:"externalFallback"`
}

type WorkOrderSpec struct {
	GoalID      string         `json:"goalId"`
	BindingID   string         `json:"bindingId"`
	Harness     string         `json:"harness"`
	Objective   string         `json:"objective"`
	Paths       []string       `json:"paths"`
	FinalSHA256 string         `json:"finalSha256"`
	Model       string         `json:"model,omitempty"`
	Mode        string         `json:"mode,omitempty"`
	Activation  string         `json:"activation"`
	Limits      DispatchLimits `json:"limits"`
}

type WorkOrderView struct {
	OrderID      string        `json:"orderId"`
	Revision     int64         `json:"revision"`
	State        string        `json:"state"`
	Digest       string        `json:"digest"`
	GrantID      string        `json:"grantId,omitempty"`
	ConfigDigest string        `json:"configDigest"`
	RoutineID    string        `json:"routineId,omitempty"`
	EpisodeID    string        `json:"episodeId,omitempty"`
	Spec         WorkOrderSpec `json:"spec"`
}

type WorkOrderPage struct {
	Orders     []WorkOrderView `json:"orders"`
	NextCursor string          `json:"nextCursor,omitempty"`
}

type BoundWorkspace struct {
	BindingID        string   `json:"bindingId"`
	WorkspaceID      string   `json:"workspaceId"`
	Availability     string   `json:"availability"`
	AllowedHarnesses []string `json:"allowedHarnesses"`
	BlockedReason    string   `json:"blockedReason,omitempty"`
}

type BoundWorkspaces struct {
	Items      []BoundWorkspace `json:"items"`
	NextCursor string           `json:"nextCursor,omitempty"`
}

type DispatchHarnessView struct {
	Harness      string `json:"harness"`
	ConfigDigest string `json:"configDigest,omitempty"`
	Reason       string `json:"reason,omitempty"`
	Model        string `json:"model,omitempty"`
	Mode         string `json:"mode,omitempty"`
	Registered   bool   `json:"registered"`
	Probed       bool   `json:"probed"`
	Confirmed    bool   `json:"confirmed"`
	Admissible   bool   `json:"admissible"`
	Steer        bool   `json:"steer"`
	ProbedMS     int64  `json:"probedMs,omitempty"`
}

type DispatchHarnessesView struct {
	Harnesses []DispatchHarnessView `json:"harnesses"`
}

type DispatchResult struct {
	BotID           string `json:"botId"`
	OrderID         string `json:"orderId,omitempty"`
	DispatchID      string `json:"dispatchId,omitempty"`
	InstructionID   string `json:"instructionId,omitempty"`
	State           string `json:"state"`
	Harness         string `json:"harness,omitempty"`
	Digest          string `json:"digest,omitempty"`
	Revision        int64  `json:"revision,omitempty"`
	ControlRevision int64  `json:"controlRevision,omitempty"`
}

type DispatchRunRef struct {
	WorkspaceID string `json:"workspaceId"`
	Incarnation string `json:"incarnation"`
	SessionID   string `json:"sessionId"`
	RunID       string `json:"runId"`
	CheckoutID  string `json:"checkoutId"`
	Epoch       int64  `json:"epoch"`
}

type DispatchPermission struct {
	PermissionID string         `json:"permissionId"`
	Title        string         `json:"title"`
	Options      []string       `json:"options"`
	Fence        int64          `json:"fence"`
	Target       DispatchRunRef `json:"target"`
}

type DispatchView struct {
	DispatchID      string              `json:"dispatchId"`
	GoalID          string              `json:"goalId"`
	BindingID       string              `json:"bindingId"`
	OrderID         string              `json:"orderId"`
	Harness         string              `json:"harness"`
	State           string              `json:"state"`
	Reason          string              `json:"reason,omitempty"`
	ControlRevision int64               `json:"controlRevision"`
	StartedMS       int64               `json:"startedMs"`
	DeadlineMS      int64               `json:"deadlineMs"`
	Target          *DispatchRunRef     `json:"target,omitempty"`
	Permission      *DispatchPermission `json:"permission,omitempty"`
	ResultID        string              `json:"resultId,omitempty"`
	InstructionID   string              `json:"instructionId,omitempty"`
}

type DispatchListView struct {
	Items      []DispatchView `json:"items"`
	NextCursor string         `json:"nextCursor,omitempty"`
}

type DispatchChanges struct {
	Files        int64  `json:"files"`
	Bytes        int64  `json:"bytes"`
	PatchBytes   int64  `json:"patchBytes"`
	Complete     bool   `json:"complete"`
	WithinScope  bool   `json:"withinScope"`
	WithinLimits bool   `json:"withinLimits"`
	Baseline     string `json:"baseline,omitempty"`
	Digest       string `json:"digest,omitempty"`
}

type DispatchEvidenceView struct {
	DispatchID        string          `json:"dispatchId"`
	ResultID          string          `json:"resultId"`
	OrderDigest       string          `json:"orderDigest"`
	Harness           string          `json:"harness"`
	State             string          `json:"state"`
	Reason            string          `json:"reason,omitempty"`
	StopReason        string          `json:"stopReason,omitempty"`
	FinalSHA256       string          `json:"finalSha256,omitempty"`
	Digest            string          `json:"digest"`
	Target            DispatchRunRef  `json:"target"`
	Requests          *int64          `json:"requests,omitempty"`
	Tools             *int64          `json:"tools,omitempty"`
	WallMS            int64           `json:"wallMs"`
	SettingsConfirmed bool            `json:"settingsConfirmed"`
	CleanupConfirmed  bool            `json:"cleanupConfirmed"`
	Forced            bool            `json:"forced"`
	Verified          bool            `json:"verified"`
	ExitCode          *int            `json:"exitCode,omitempty"`
	Changes           DispatchChanges `json:"changes"`
	Accounting        string          `json:"accounting"`
}

type DispatchEffectsView struct {
	DispatchID     string `json:"dispatchId"`
	State          string `json:"state"`
	Reason         string `json:"reason,omitempty"`
	RequiresReview bool   `json:"requiresReview"`
	Resolution     string `json:"resolution,omitempty"`
}

type DispatchEvent struct {
	State    string `json:"state"`
	Reason   string `json:"reason,omitempty"`
	AtMS     int64  `json:"atMs"`
	Revision int64  `json:"revision"`
}

type DispatchHistoryView struct {
	Events []DispatchEvent `json:"events"`
}
