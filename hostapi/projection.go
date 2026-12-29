package hostapi

import "time"

// C4 public projections (Host API 1.1). These methods are negotiated additions: each carries its own
// capability, and a server that does not offer it (or a client that did not require it) must not use
// it. Unlike the legacy raw reads of the trusted in-process Embedded adapter, these projections never
// carry a stored Core row, protocol message, Task State document or provider payload. They carry typed
// parts with explicit content states and bounded sizes.
const (
	MethodMessageViews = "session.messageViews"
	MethodTaskView     = "task.view"
	MethodTaskResult   = "task.result.get"

	CapMessageViews = "sessions.message-views.read.v1"
	CapTaskView     = "tasks.view.read.v1"
	CapTaskResult   = "tasks.result.read.v1"

	// ProjectionSince is the Host API minor these methods were added in.
	ProjectionSince = "1.1"

	// MaxProjectionTextBytes bounds the visible text of one typed message entry. A larger text is
	// returned with its ContentState omitted and its size, never truncated in place.
	MaxProjectionTextBytes = 16 << 10
	// MaxProjectionTextBytesV111 is that bound for a client that negotiated Host API 1.11: a long answer
	// is shown, not named.
	MaxProjectionTextBytesV111 = 64 << 10
	// MaxToolTargetBytes bounds MessageToolCallView.Target.
	MaxToolTargetBytes = 240
	// MaxTaskSummaryBytes bounds one task objective, note text or brief in task.view, and one runtime
	// notice summary in a message entry.
	MaxTaskSummaryBytes = 2 << 10
	// MaxProjectionPageBytes bounds the encoded entries of one typed page. A page that would exceed it
	// ends early with HasMore and the next position, so no entry is skipped.
	MaxProjectionPageBytes = 512 << 10
	// MaxTaskViewNotifications bounds the notifications one task.view page carries.
	MaxTaskViewNotifications = 100
)

// MessageKind is the stable kind of a projected transcript row.
const (
	MessageKindUserInput     = "user_input"
	MessageKindAssistant     = "assistant"
	MessageKindToolCall      = "tool_call"
	MessageKindToolResult    = "tool_result"
	MessageKindRuntimeNotice = "runtime_notice"
	MessageKindTaskResult    = "task_result"
	MessageKindUnknown       = "unknown"
)

// ContentState says whether one entry's public content is carried. A client must treat any other value
// as unavailable.
const (
	ContentVisible     = "visible"
	ContentWithheld    = "withheld"
	ContentOmitted     = "omitted"
	ContentUnavailable = "unavailable"
)

// ToolOutcome is how a tool result ended, as its own result says. A client treats any other value as unknown.
const (
	ToolOutcomeOK     = "ok"
	ToolOutcomeFailed = "failed"
	// ToolOutcomeBackground is a command that went on as a job: its exit is a later row's.
	ToolOutcomeBackground = "background"
)

// Recovery and runtime-authored rows are never user input: their kind is runtime_notice whatever their
// stored role says, and their raw text is not part of this projection.

// MessageViewsRequest pages Scope.SessionID's typed transcript backwards. Before is the largest seq the
// page must be older than (0: the newest page); NextBefore continues from there. This is a comparison
// position, not a snapshot.
type MessageViewsRequest struct {
	Scope  Scope `json:"scope"`
	Before int64 `json:"before,omitempty"`
	Limit  int   `json:"limit,omitempty"`
}

// MessageViewsPage is one page of the typed transcript. Messages are oldest first within the page.
// ContentState is the page's overall content state when every row is withheld or unavailable.
type MessageViewsPage struct {
	Messages     []MessageViewEntry `json:"messages"`
	HasMore      bool               `json:"hasMore"`
	NextBefore   int64              `json:"nextBefore"`
	ContentState string             `json:"contentState,omitempty"`
}

// MessageViewEntry is one transcript row projected to typed parts. No stored row JSON crosses the wire.
// ContentState is visible when the entry's public content is carried (Text, ToolCalls, Notice or TaskResult),
// withheld when a fence withholds it, omitted when it exceeds the size bounds, and unavailable when the
// stored row has no public shape. A withheld entry carries no Text, ToolCalls, Notice or TaskResult.
type MessageViewEntry struct {
	Seq int64 `json:"seq"`
	// Kind is one of the MessageKind values. An unknown kind is conservative: it is never a user
	// instruction.
	Kind string `json:"kind"`
	// Origin is the stored runtime origin when the row was written by the runtime, else empty. It
	// describes server-side authorship and is never taken from a request.
	Origin       string `json:"origin,omitempty"`
	ContentState string `json:"contentState"`
	ContentType  string `json:"contentType,omitempty"`
	Text         string `json:"text,omitempty"`
	// DisplayThought (1.9) is optional presentation text, never part of Text,
	// a transcript export, an instruction, a memory or a provider input.
	DisplayThought string                `json:"displayThought,omitempty"`
	TextBytes      int                   `json:"textBytes,omitempty"`
	RowBytes       int                   `json:"rowBytes"`
	ToolCalls      []MessageToolCallView `json:"toolCalls,omitempty"`
	ToolCallID     string                `json:"toolCallId,omitempty"`
	ToolName       string                `json:"toolName,omitempty"`
	// ToolOutputBytes reports a tool result's stored output size; its text is not part of this
	// projection (a detail read is a separate grant).
	ToolOutputBytes int `json:"toolOutputBytes,omitempty"`
	// ToolOutcome, ToolExitCode and ToolDurationMS (1.11) say how a tool result ended without its text.
	// They are present only for a client that also holds CapEventsDetail, which reads the result itself.
	ToolOutcome    string `json:"toolOutcome,omitempty"`
	ToolExitCode   *int   `json:"toolExitCode,omitempty"`
	ToolDurationMS int64  `json:"toolDurationMs,omitempty"`

	Notice     *MessageNoticeView     `json:"notice,omitempty"`
	TaskResult *MessageTaskResultView `json:"taskResult,omitempty"`
	Omitted    string                 `json:"omitted,omitempty"`
}

// MessageToolCallView is the public identity of one tool call: id and name, never its arguments.
type MessageToolCallView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// ArgsBytes is the stored argument size, omitted from this projection.
	ArgsBytes int `json:"argsBytes,omitempty"`
	// Target (1.11) is what the call acts on: the path, command, query or goal its arguments name, on one
	// line, masked and at most MaxToolTargetBytes. MoreTargets counts the other files of a batch. Both are
	// present only for a client that also holds CapEventsDetail, which reads the arguments themselves.
	Target      string `json:"target,omitempty"`
	MoreTargets int    `json:"moreTargets,omitempty"`
}

// MessageNoticeView is the typed marker of a runtime notice row.
type MessageNoticeView struct {
	NotificationID string `json:"notificationId,omitempty"`
	Source         string `json:"source,omitempty"`
	SourceID       string `json:"sourceId,omitempty"`
	Status         string `json:"status,omitempty"`
	Generation     int64  `json:"generation,omitempty"`
	Pull           string `json:"pull,omitempty"`
}

// MessageTaskResultView is the typed reference of a task_result row: the child it names, how it ended
// and its delivery reference. The child's answer is read with task.result.get, not here.
type MessageTaskResultView struct {
	TaskID    string `json:"taskId,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
	Status    string `json:"status,omitempty"`
	Withdrawn bool   `json:"withdrawn,omitempty"`
	ErrorKind string `json:"errorKind,omitempty"`
	// NotificationID names the delivery mark when the row is the first-delivery notice shape.
	NotificationID string `json:"notificationId,omitempty"`
}

// TaskViewRequest reads Scope.SessionID's typed Task view. NotificationAfter continues the marks page
// from the previous view's NextNotificationSeq (0: from the first mark); NotificationLimit bounds it.
type TaskViewRequest struct {
	Scope             Scope `json:"scope"`
	NotificationAfter int64 `json:"notificationAfter,omitempty"`
	NotificationLimit int   `json:"notificationLimit,omitempty"`
}

// TaskView is the read-only typed Task State summary. It carries no stored Task State document. Revision
// names the stored version as a comparison baseline only: it includes neither queued edits nor the
// dynamic evidence behind Obligations/ReadyForReview, so it is never a CAS token.
type TaskView struct {
	SessionID string `json:"sessionId"`
	// Revision is "tv<storedVersion>", a comparison baseline, not a complete-view token and not CAS.
	Revision string `json:"revision"`
	// RevisionBasis names what Revision covers ("stored_version"); a client compares revisions only
	// when they share this basis.
	RevisionBasis string `json:"revisionBasis"`
	StoredVersion int64  `json:"storedVersion"`
	PendingEdits  int    `json:"pendingEdits"`
	// PendingEditState is "none", "queued" or "applied_in_view": PendingEdits counts edits this view
	// applied in memory, which the stored version does not contain.
	PendingEditState string         `json:"pendingEditState"`
	Resolution       string         `json:"resolution"`
	ResolutionBy     string         `json:"resolutionBy,omitempty"`
	Brief            string         `json:"brief,omitempty"`
	BriefBytes       int            `json:"briefBytes,omitempty"`
	BriefOmitted     bool           `json:"briefOmitted,omitempty"`
	Tasks            []TaskViewItem `json:"tasks"`
	TasksTruncated   bool           `json:"tasksTruncated,omitempty"`
	Notes            []TaskViewNote `json:"notes"`
	NotesTruncated   bool           `json:"notesTruncated,omitempty"`
	Obligations      []string       `json:"obligations"`
	ReadyForReview   bool           `json:"readyForReview"`
	// EvidenceUnavailable reports that the workspace evidence could not be inspected; the raw error is
	// never part of a public projection.
	EvidenceUnavailable bool `json:"evidenceUnavailable,omitempty"`
	// Withdrawn reports that a fence names the session: the Task content is withheld.
	Withdrawn bool `json:"withdrawn,omitempty"`
	// StateUnavailable reports that the stored Task State document exceeded the read bound and was not
	// decoded; Revision still names its version.
	StateUnavailable     bool                   `json:"stateUnavailable,omitempty"`
	Notifications        []TaskNotificationView `json:"notifications"`
	NotificationsHasMore bool                   `json:"notificationsHasMore,omitempty"`
	NotificationsNextSeq int64                  `json:"notificationsNextSeq,omitempty"`
	NotificationsOmitted int                    `json:"notificationsOmitted,omitempty"`
	// ResourceRevision (Host API 1.4) is an opaque equality token for this task view; never ordered.
	ResourceRevision string `json:"resourceRevision,omitempty"`
}

// TaskViewItem is one execution task of the thread. Objective is bounded; a larger one is omitted.
type TaskViewItem struct {
	TaskID           string     `json:"taskId"`
	State            string     `json:"state"`
	SessionID        string     `json:"sessionId,omitempty"`
	AgentID          string     `json:"agentId,omitempty"`
	WorkUnitID       string     `json:"workUnitId,omitempty"`
	Objective        string     `json:"objective,omitempty"`
	ObjectiveBytes   int        `json:"objectiveBytes,omitempty"`
	ObjectiveOmitted bool       `json:"objectiveOmitted,omitempty"`
	ProposedAt       *time.Time `json:"proposedAt,omitempty"`
	StartedAt        *time.Time `json:"startedAt,omitempty"`
}

// TaskViewNote is one thread note summary. The text is bounded by Core's note limit.
type TaskViewNote struct {
	ID          string    `json:"id"`
	Text        string    `json:"text"`
	By          string    `json:"by"`
	At          time.Time `json:"at"`
	Cites       []string  `json:"cites,omitempty"`
	NeedsReview bool      `json:"needsReview,omitempty"`
}

// TaskNotificationView is one typed runtime mark. Delivery (whether a run received the notice) is
// reported separately from Acknowledged (whether a request carried it) and Disposition (what a reader
// recorded); none of them is derived from the others.
type TaskNotificationView struct {
	Seq            int64  `json:"seq"`
	NotificationID string `json:"notificationId"`
	Source         string `json:"source,omitempty"`
	SourceID       string `json:"sourceId,omitempty"`
	Status         string `json:"status"`
	// TerminalClass classifies Status for the source: "completed", "failed", "interrupted",
	// "waiting_for_approval", "cancelled" or "unknown".
	TerminalClass string `json:"terminalClass"`
	Generation    int64  `json:"generation,omitempty"`
	SourceRunID   string `json:"sourceRunId,omitempty"`
	NoticeSeq     int64  `json:"noticeSeq,omitempty"`
	// Delivered reports a run received this mark; Acknowledged reports a request carried it; Disposition
	// is the reader's own record. They are independent facts.
	Delivered    bool   `json:"delivered"`
	Acknowledged bool   `json:"acknowledged"`
	Disposition  string `json:"disposition,omitempty"`
	Withdrawn    bool   `json:"withdrawn,omitempty"`
}

// TaskResultRequest reads one delivery mark's result reference (Scope.SessionID is the parent). Reading
// it never records an acknowledgement or a disposition.
type TaskResultRequest struct {
	Scope          Scope  `json:"scope"`
	NotificationID string `json:"notificationId"`
}

// TaskResultView is a bounded read-only projection of a delivered result. Final is the child's recorded
// answer, bounded; a larger one, or one withheld by a fence, is omitted with its size. Acknowledged and
// Disposition are observations of separate records: this read changes neither.
type TaskResultView struct {
	NotificationID string `json:"notificationId"`
	Source         string `json:"source,omitempty"`
	SourceID       string `json:"sourceId,omitempty"`
	TaskID         string `json:"taskId,omitempty"`
	SessionID      string `json:"sessionId,omitempty"`
	Status         string `json:"status,omitempty"`
	TerminalClass  string `json:"terminalClass"`
	Generation     int64  `json:"generation,omitempty"`
	Seq            int64  `json:"seq,omitempty"`
	Final          string `json:"final,omitempty"`
	FinalBytes     int    `json:"finalBytes,omitempty"`
	FinalOmitted   bool   `json:"finalOmitted,omitempty"`
	Withdrawn      bool   `json:"withdrawn,omitempty"`
	Acknowledged   bool   `json:"acknowledged"`
	Disposition    string `json:"disposition,omitempty"`
}

// V11ProjectionCatalog returns the methods C4 adds in Host API 1.1. Append it to the package catalog: a
// client must still negotiate each capability in the handshake, and a server that does not offer the
// capability refuses the call.
func V11ProjectionCatalog() []Method {
	return []Method{
		{MethodMessageViews, KindQuery, CapMessageViews, "MessageViewsRequest", "MessageViewsPage", true, ProjectionSince},
		{MethodTaskView, KindQuery, CapTaskView, "TaskViewRequest", "TaskView", true, ProjectionSince},
		{MethodTaskResult, KindQuery, CapTaskResult, "TaskResultRequest", "TaskResultView", true, ProjectionSince},
	}
}
