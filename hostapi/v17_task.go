package hostapi

import "time"

// TaskStateEditRequest applies exactly one change. A present empty brief restores the goal.
type TaskStateEditRequest struct {
	Scope        Scope              `json:"scope"`
	AttachmentID string             `json:"attachmentId"`
	Brief        *string            `json:"brief,omitempty"`
	Reference    *TaskReferenceEdit `json:"reference,omitempty"`
	Note         *TaskNoteEdit      `json:"note,omitempty"`
}

type TaskReferenceEdit struct {
	Kind   string  `json:"kind"`
	Target string  `json:"target"`
	State  string  `json:"state"`
	Note   *string `json:"note,omitempty"`
}

type TaskNoteEdit struct {
	ID     string `json:"id,omitempty"`
	Text   string `json:"text,omitempty"`
	Remove bool   `json:"remove,omitempty"`
}

type TaskThreadResolveRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	State        string `json:"state"`
}

type TaskContextResetRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
}

// TaskStateEditView includes queued edits in the live projection. A durable replay carries
// only the session, stored version and pending count; read task.contextView for current state.
type TaskStateEditView struct {
	SessionID            string                 `json:"sessionId"`
	Version              int64                  `json:"version"`
	PendingEdits         int                    `json:"pendingEdits"`
	State                *TaskEditState         `json:"state,omitempty"`
	Notifications        []TaskNotificationView `json:"notifications,omitempty"`
	NotificationsHasMore bool                   `json:"notificationsHasMore,omitempty"`
	NotificationsOmitted int                    `json:"notificationsOmitted,omitempty"`
	Obligations          []string               `json:"obligations,omitempty"`
	ReadyForReview       *bool                  `json:"readyForReview,omitempty"`
	EvidenceUnavailable  bool                   `json:"evidenceUnavailable,omitempty"`
	StateUnavailable     bool                   `json:"stateUnavailable,omitempty"`
	BriefOmitted         bool                   `json:"briefOmitted,omitempty"`
	TasksTruncated       bool                   `json:"tasksTruncated,omitempty"`
	NotesTruncated       bool                   `json:"notesTruncated,omitempty"`
	ReferencesTruncated  bool                   `json:"referencesTruncated,omitempty"`
}

type TaskEditState struct {
	Brief          string             `json:"brief,omitempty"`
	References     []WP8TaskReference `json:"references,omitempty"`
	Tasks          []TaskViewItem     `json:"tasks,omitempty"`
	Notes          []TaskViewNote     `json:"notes,omitempty"`
	Resolution     TaskEditResolution `json:"resolution"`
	WindowStartSeq int64              `json:"windowStartSeq"`
}

type TaskEditResolution struct {
	State string `json:"state"`
	By    string `json:"by,omitempty"`
	Actor string `json:"actor,omitempty"`
}

type TaskThreadNotesRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
}

type TaskThreadNotesView struct {
	SessionID string           `json:"sessionId"`
	Notes     []TaskThreadNote `json:"notes"`
}

type TaskThreadNote struct {
	ID                string           `json:"id"`
	By                string           `json:"by"`
	Text              string           `json:"text,omitempty"`
	NeedsReview       bool             `json:"needsReview,omitempty"`
	Cites             []TaskThreadCite `json:"cites,omitempty"`
	Stale             bool             `json:"stale,omitempty"`
	Applicability     string           `json:"applicability,omitempty"`
	Origin            string           `json:"origin,omitempty"`
	LineageIncomplete bool             `json:"lineageIncomplete,omitempty"`
}

type TaskThreadCite struct {
	Path     string `json:"path,omitempty"`
	Stale    bool   `json:"stale"`
	Withheld bool   `json:"withheld,omitempty"`
}

type ChecksResultsListRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	BeforeSeq    int64  `json:"beforeSeq"`
	Limit        int    `json:"limit"`
}

type ChecksResultsListView struct {
	SessionID string           `json:"sessionId"`
	Results   []WP8CheckResult `json:"results"`
}

type ChecksArtifactGetRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	Hash         string `json:"hash"`
}

// Size is the original byte length, not the size of the sanitized UTF-8 preview.
type ChecksArtifactGetView struct {
	Hash      string `json:"hash"`
	Kind      string `json:"kind"`
	Size      int64  `json:"size"`
	Truncated bool   `json:"truncated"`
	Text      string `json:"text"`
}

type SessionCheckpointsListRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	Limit        int    `json:"limit"`
}

type SessionCheckpointsListView struct {
	Checkpoints []SessionCheckpointView `json:"checkpoints"`
}

// SessionCheckpointView exposes progress and identifiers, not raw journals or tool arguments.
type SessionCheckpointView struct {
	SessionID string                  `json:"sessionId"`
	Seq       int64                   `json:"seq"`
	At        time.Time               `json:"at"`
	Reason    string                  `json:"reason"`
	Detail    SessionCheckpointDetail `json:"detail"`
}

type SessionCheckpointDetail struct {
	RunID          string `json:"runId,omitempty"`
	Phase          string `json:"phase,omitempty"`
	Step           *int64 `json:"step,omitempty"`
	NextStep       *int64 `json:"nextStep,omitempty"`
	ToolCallID     string `json:"toolCallId,omitempty"`
	Tool           string `json:"tool,omitempty"`
	MessageSeq     *int64 `json:"messageSeq,omitempty"`
	OK             *bool  `json:"ok,omitempty"`
	Denied         *bool  `json:"denied,omitempty"`
	ChildSessionID string `json:"childSessionId,omitempty"`
	Status         string `json:"status,omitempty"`
	Agent          string `json:"agent,omitempty"`
	TaskID         string `json:"taskId,omitempty"`
	RetryOf        string `json:"retryOf,omitempty"`
	Mode           string `json:"mode,omitempty"`
	Target         string `json:"target,omitempty"`
	Leases         int    `json:"leases,omitempty"`
	WriteLeases    int    `json:"writeLeases,omitempty"`
}

type AgentEffectivePromptRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	Agent        string `json:"agent,omitempty"`
	Policy       Policy `json:"policy,omitempty"`
	Delegation   string `json:"delegation,omitempty"`
	Interactive  bool   `json:"interactive,omitempty"`
}

type AgentEffectivePromptView struct {
	WorkspaceID    string                 `json:"workspaceId"`
	Trusted        bool                   `json:"trusted"`
	Agent          string                 `json:"agent"`
	Policy         string                 `json:"policy"`
	Delegation     string                 `json:"delegation"`
	Layers         []AgentPromptLayer     `json:"layers"`
	Tools          []AgentPromptTool      `json:"tools"`
	LastProjection *AgentPromptProjection `json:"lastProjection,omitempty"`
	Warnings       []string               `json:"warnings,omitempty"`
}

type AgentPromptProjection struct {
	RequestID     string   `json:"requestId"`
	Mode          string   `json:"mode"`
	ReceiptNotes  bool     `json:"receiptNotes"`
	FloorRelaxed  bool     `json:"floorRelaxed"`
	PrefixDigests []string `json:"prefixDigests"`
	ToolsDigest   string   `json:"toolsDigest"`
}

type AgentPromptLayer struct {
	Kind      string `json:"kind"`
	Source    string `json:"source,omitempty"`
	Scope     string `json:"scope,omitempty"`
	Included  bool   `json:"included"`
	Reason    string `json:"reason,omitempty"`
	Bytes     int    `json:"bytes"`
	Text      string `json:"text,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
	Warning   string `json:"warning,omitempty"`
}

type AgentPromptTool struct {
	Name       string `json:"name"`
	Permission string `json:"permission"`
	Source     string `json:"source"`
	Included   bool   `json:"included"`
	Reason     string `json:"reason,omitempty"`
}
