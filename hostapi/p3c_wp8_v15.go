package hostapi

import (
	slashpath "path"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// WP8 adds an independent capability for each of its read-only queries.
const (
	MethodWP8SubagentsTreeDetail    = "subagents.tree.detail"
	CapWP8SubagentsTreeDetail       = "agents.subagents.detail.v1"
	MethodWP8PluginsCatalogInspect  = "plugins.catalog.inspect"
	CapWP8PluginsCatalogInspect     = "plugins.catalog.detail.v1"
	MethodWP8ReadScoped             = "files.readScoped"
	CapWP8ReadScoped                = "files.read.scoped.v1"
	MethodWP8ChecksSessionDetail    = "checks.sessionDetail"
	CapWP8ChecksSessionDetail       = "checks.session.detail.v1"
	MethodWP8TaskContextView        = "task.contextView"
	CapWP8TaskContextView           = "tasks.context.read.v1"
	MethodWP8EventsHistorySearch    = "events.history.search"
	CapWP8EventsHistorySearch       = "events.session.search.v1"
	MethodWP8WorkspaceStorageHealth = "workspace.storageHealth"
	CapWP8WorkspaceStorageHealth    = "workspace.storage.health.v1"
	MethodWP8HubView                = "hub.view"
	CapWP8HubView                   = "hub.view.read.v1"
	MethodWP8HubMessages            = "hub.messages"
	CapWP8HubMessages               = "hub.messages.read.v1"
	MethodWP8FilesInventory         = "files.inventory"
	CapWP8FilesInventory            = "files.inventory.read.v1"
	MethodWP8FilesRevision          = "files.revision"
	CapWP8FilesRevision             = "files.revision.read.v1"
	MethodWP8FilesEditDiff          = "files.editDiff"
	CapWP8FilesEditDiff             = "files.edit-diff.read.v1"
	MethodWP8GitStatus              = "git.status"
	CapWP8GitStatus                 = "git.status.read.v1"
	MethodWP8GitPatch               = "git.patch"
	CapWP8GitPatch                  = "git.patch.read.v1"
	MethodWP8WorktreesInspect       = "worktrees.inspect"
	CapWP8WorktreesInspect          = "worktrees.inspect.v1"
	MethodWP8SkillsList             = "skills.list"
	CapWP8SkillsList                = "skills.catalog.read.v1"
	MethodWP8SkillsContent          = "skills.content"
	CapWP8SkillsContent             = "skills.content.read.v1"
)

func wp8AppendScopeRead(caps []string, s Scope) []string {
	if s.SessionID != "" {
		return append(caps, CapSessionsRead)
	}
	return caps
}

// WP8BaseCapabilities returns additional required grants, not the method's own
// primary grant. The operation selector matters for files.inventory only.
func WP8BaseCapabilities(method string, scope Scope, operation string) []string {
	switch method {
	case MethodWP8SubagentsTreeDetail:
		return []string{CapSessionsRead, CapSubagentsRead}
	case MethodWP8PluginsCatalogInspect:
		return []string{CapPluginsCatalog}
	case MethodWP8ReadScoped:
		return []string{CapSessionsRead, CapFilesRead}
	case MethodWP8ChecksSessionDetail:
		return []string{CapSessionsRead, CapChecksSessionRead}
	case MethodWP8TaskContextView:
		return []string{CapSessionsRead, CapTaskView}
	case MethodWP8EventsHistorySearch:
		return []string{CapSessionsRead, CapEventsHistory}
	case MethodWP8WorkspaceStorageHealth:
		return []string{CapWorkspace}
	case MethodWP8HubView:
		return []string{CapSessionsRead, CapSubagentsRead, CapTaskView}
	case MethodWP8HubMessages:
		return []string{CapSessionsRead}
	case MethodWP8FilesRevision:
		return []string{CapFilesRead}
	case MethodWP8FilesEditDiff:
		return []string{CapFilesRead}
	case MethodGitHistory, MethodGitCommitDetail:
		return wp8AppendScopeRead([]string{CapWP8GitStatus, CapFilesRead}, scope)
	case MethodWP8GitPatch:
		return wp8AppendScopeRead([]string{CapFilesRead}, scope)
	case MethodWP8WorktreesInspect:
		return []string{CapSessionsRead, CapFilesRead}
	case MethodWP8SkillsContent:
		return []string{CapWP8SkillsList}
	case MethodWP8FilesInventory:
		var caps []string
		if operation == "find" || operation == "searchText" {
			caps = append(caps, CapFilesRead)
		}
		return wp8AppendScopeRead(caps, scope)
	case MethodWP8GitStatus:
		return wp8AppendScopeRead(nil, scope)
	default:
		return nil
	}
}

// wp8Relative validates a transport path without touching the filesystem.
func wp8Relative(s string, root bool) bool {
	if s == "" {
		return root
	}
	if strings.TrimSpace(s) == "" || len(s) > 4096 || s[0] == '/' || strings.ContainsAny(s, "\\:\x00") {
		return false
	}
	if s == "." {
		return root
	}
	for _, part := range strings.Split(s, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}
func wp8FilesInvalid() error { return NewError(CodeInvalidArgument, "invalid file or checkout query") }
func wp8PageValid(cursor string, limit int) bool {
	return len(cursor) <= 1024 && limit >= 0 && limit <= 200
}

type WP8ReadScopedRequest struct {
	Scope Scope  `json:"scope"`
	Path  string `json:"path"`
}

func (r WP8ReadScopedRequest) Validate() error {
	if !wp8Relative(r.Path, false) {
		return wp8FilesInvalid()
	}
	return nil
}

type WP8ReadScopedResponse struct {
	CheckoutRef string   `json:"checkoutRef"`
	File        FileView `json:"file"`
}
type WP8FilesInventoryRequest struct {
	Scope     Scope  `json:"scope"`
	Operation string `json:"operation"`
	Path      string `json:"path,omitempty"`
	Query     string `json:"query,omitempty"`
	Cursor    string `json:"cursor,omitempty"`
	Limit     int    `json:"limit,omitempty"`
}

func (r WP8FilesInventoryRequest) Validate() error {
	if !wp8Relative(r.Path, true) || !wp8PageValid(r.Cursor, r.Limit) {
		return wp8FilesInvalid()
	}
	switch r.Operation {
	case "list":
		if r.Query == "" {
			return nil
		}
	case "find":
		if r.Query != "" && len(r.Query) <= 256 && !strings.ContainsRune(r.Query, 0) {
			if _, err := slashpath.Match(r.Query, ""); err == nil {
				return nil
			}
		}
	case "searchText":
		if r.Query != "" && len(r.Query) <= 256 && !strings.ContainsAny(r.Query, "\x00\r\n") {
			return nil
		}
	}
	return wp8FilesInvalid()
}

type WP8InventoryItem struct {
	Path   string `json:"path"`
	Name   string `json:"name,omitempty"`
	Kind   string `json:"kind,omitempty"`
	Size   *int64 `json:"size,omitempty"`
	Line   int    `json:"line,omitempty"`
	Column int    `json:"column,omitempty"`
	Text   string `json:"text,omitempty"`
}
type WP8FilesInventoryResponse struct {
	CheckoutRef      string             `json:"checkoutRef"`
	Items            []WP8InventoryItem `json:"items"`
	HasMore          bool               `json:"hasMore"`
	Next             string             `json:"next,omitempty"`
	IncompleteReason string             `json:"incompleteReason,omitempty"`
	Engine           string             `json:"engine,omitempty"`
}
type WP8FilesRevisionRequest struct {
	Scope Scope  `json:"scope"`
	Path  string `json:"path"`
}

func (r WP8FilesRevisionRequest) Validate() error {
	if !wp8Relative(r.Path, false) {
		return wp8FilesInvalid()
	}
	return nil
}

type WP8FilesRevisionResponse struct {
	Path     string `json:"path"`
	Exists   bool   `json:"exists"`
	Revision string `json:"revision"`
}
type WP8FilesEditDiffRequest struct {
	Scope     Scope  `json:"scope"`
	Path      string `json:"path"`
	BeforeRev string `json:"beforeRev,omitempty"`
	AfterRev  string `json:"afterRev,omitempty"`
}

func (r WP8FilesEditDiffRequest) Validate() error {
	if !wp8Relative(r.Path, false) || len(r.BeforeRev) > 128 || len(r.AfterRev) > 128 {
		return wp8FilesInvalid()
	}
	return nil
}

type WP8FilesEditDiffResponse struct {
	Path      string `json:"path"`
	BeforeRev string `json:"beforeRev"`
	AfterRev  string `json:"afterRev"`
	Patch     string `json:"patch"`
	Bytes     int    `json:"bytes"`
}
type WP8GitStatusRequest struct {
	Scope  Scope  `json:"scope"`
	Cursor string `json:"cursor,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

func (r WP8GitStatusRequest) Validate() error {
	if !wp8PageValid(r.Cursor, r.Limit) {
		return wp8FilesInvalid()
	}
	return nil
}

type WP8StatusItem struct {
	Path     string `json:"path"`
	Index    string `json:"index"`
	Worktree string `json:"worktree"`
}
type WP8GitStatusResponse struct {
	CheckoutRef string          `json:"checkoutRef"`
	Files       []WP8StatusItem `json:"files"`
	HasMore     bool            `json:"hasMore"`
	Next        string          `json:"next,omitempty"`
	Complete    bool            `json:"complete"`
}
type WP8GitPatchRequest struct {
	Scope  Scope  `json:"scope"`
	Path   string `json:"path,omitempty"`
	Staged bool   `json:"staged"`
}

func (r WP8GitPatchRequest) Validate() error {
	if !wp8Relative(r.Path, true) || r.Path == "." {
		return wp8FilesInvalid()
	}
	return nil
}

type WP8GitPatchResponse struct {
	CheckoutRef string `json:"checkoutRef"`
	Path        string `json:"path,omitempty"`
	Staged      bool   `json:"staged"`
	Content     string `json:"content"`
	Bytes       int    `json:"bytes"`
	Truncated   bool   `json:"truncated"`
}
type WP8WorktreesInspectRequest struct {
	Scope  Scope  `json:"scope"`
	Kind   string `json:"kind"`
	Cursor string `json:"cursor,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

func (r WP8WorktreesInspectRequest) Validate() error {
	switch r.Kind {
	case "runtime", "inspection", "plan":
		if r.Cursor == "" && r.Limit == 0 {
			return nil
		}
	case "conflicts":
		if wp8PageValid(r.Cursor, r.Limit) {
			return nil
		}
	}
	return wp8FilesInvalid()
}

type WP8WorktreeRuntime struct {
	Kind         string `json:"kind"`
	Branch       string `json:"branch,omitempty"`
	Base         string `json:"base,omitempty"`
	Head         string `json:"head,omitempty"`
	Owner        string `json:"owner,omitempty"`
	Provisioning bool   `json:"provisioning"`
}
type WP8WorktreeInspection struct {
	RuntimeKind      string   `json:"runtimeKind"`
	Role             string   `json:"role,omitempty"`
	Owner            string   `json:"owner,omitempty"`
	Branch           string   `json:"branch,omitempty"`
	CheckoutIdentity string   `json:"checkoutIdentity,omitempty"`
	Exists           *bool    `json:"exists,omitempty"`
	Registered       *bool    `json:"registered,omitempty"`
	BranchExists     *bool    `json:"branchExists,omitempty"`
	Head             string   `json:"head,omitempty"`
	TargetHead       string   `json:"targetHead,omitempty"`
	DirtyFiles       []string `json:"dirtyFiles,omitempty"`
	IgnoredFiles     []string `json:"ignoredFiles,omitempty"`
	StatusDigest     string   `json:"statusDigest,omitempty"`
	TreeWitness      string   `json:"treeWitness,omitempty"`
	UnappliedCommits []string `json:"unappliedCommits,omitempty"`
	Uncertain        bool     `json:"uncertain"`
}
type WP8WorktreePlan struct {
	Runtime          WP8WorktreeRuntime `json:"runtime"`
	TargetBranch     string             `json:"targetBranch,omitempty"`
	TargetHead       string             `json:"targetHead,omitempty"`
	SourceHead       string             `json:"sourceHead,omitempty"`
	Commits          []string           `json:"commits"`
	SourceFiles      []string           `json:"sourceFiles"`
	TargetFiles      []string           `json:"targetFiles"`
	OverlappingFiles []string           `json:"overlappingFiles"`
	SourceDirty      *bool              `json:"sourceDirty,omitempty"`
	TargetDirty      *bool              `json:"targetDirty,omitempty"`
	CanApply         bool               `json:"canApply"`
	BlockedReason    string             `json:"blockedReason,omitempty"`
}
type WP8WorktreeOwner struct {
	SessionID string `json:"sessionId,omitempty"`
	Kind      string `json:"kind"`
	Branch    string `json:"branch,omitempty"`
}
type WP8WorktreeConflict struct {
	Path   string             `json:"path"`
	Owners []WP8WorktreeOwner `json:"owners"`
}
type WP8WorktreesInspectResponse struct {
	Kind       string                 `json:"kind"`
	Runtime    *WP8WorktreeRuntime    `json:"runtime,omitempty"`
	Inspection *WP8WorktreeInspection `json:"inspection,omitempty"`
	Plan       *WP8WorktreePlan       `json:"plan,omitempty"`
	Conflicts  *[]WP8WorktreeConflict `json:"conflicts,omitempty"`
	Incomplete bool                   `json:"incomplete"`
	HasMore    bool                   `json:"hasMore"`
	Next       string                 `json:"next,omitempty"`
}

// Header for consolidation: package hostapi; import "time".

type WP8SubagentsTreeDetailRequest struct {
	Scope Scope `json:"scope"`
}
type WP8ChecksSessionDetailRequest struct {
	Scope Scope `json:"scope"`
}
type WP8HubViewRequest struct {
	Scope Scope `json:"scope"`
}
type WP8HubMessagesRequest struct {
	Scope Scope  `json:"scope"`
	After string `json:"after,omitempty"`
	Limit int    `json:"limit,omitempty"`
}

func (a WP8SubagentsTreeDetailRequest) Validate() error { return nil }
func (a WP8ChecksSessionDetailRequest) Validate() error { return nil }
func (a WP8HubViewRequest) Validate() error             { return nil }
func (a WP8HubMessagesRequest) Validate() error {
	if len(a.After) > 1024 || a.Limit < 0 || a.Limit > 100 {
		return NewError(CodeInvalidArgument, "invalid message page parameters")
	}
	return nil
}

type WP8Usage struct {
	Requests         int64 `json:"requests"`
	PromptTokens     int64 `json:"promptTokens"`
	CompletionTokens int64 `json:"completionTokens"`
	TotalTokens      int64 `json:"totalTokens"`
}
type WP8ChildRuntime struct {
	Kind         string `json:"kind"`
	Branch       string `json:"branch,omitempty"`
	Base         string `json:"base,omitempty"`
	Head         string `json:"head,omitempty"`
	Role         string `json:"role,omitempty"`
	Provisioning bool   `json:"provisioning"`
}
type WP8DeliveryFile struct {
	Path   string `json:"path"`
	Change string `json:"change"`
}
type WP8Delivery struct {
	Status       string            `json:"status"`
	RunID        string            `json:"runId,omitempty"`
	Files        []WP8DeliveryFile `json:"files,omitempty"`
	Missing      []string          `json:"missing,omitempty"`
	IssueClasses []string          `json:"issueClasses,omitempty"`
	Omitted      bool              `json:"omitted,omitempty"`
}
type WP8ChildReview struct {
	Passed          bool      `json:"passed"`
	Source          string    `json:"source,omitempty"`
	At              time.Time `json:"at"`
	Findings        []string  `json:"findings,omitempty"`
	FindingsOmitted bool      `json:"findingsOmitted,omitempty"`
}
type WP8ChildNode struct {
	SessionID       string           `json:"sessionId"`
	ParentSessionID string           `json:"parentSessionId"`
	Kind            string           `json:"kind"`
	Mode            string           `json:"mode,omitempty"`
	AgentID         string           `json:"agentId,omitempty"`
	Goal            string           `json:"goal,omitempty"`
	Status          *SessionStatus   `json:"status,omitempty"`
	RunID           string           `json:"runId,omitempty"`
	ModelRef        string           `json:"modelRef,omitempty"`
	Active          *bool            `json:"active,omitempty"`
	Withdrawn       bool             `json:"withdrawn,omitempty"`
	Verification    string           `json:"verification,omitempty"`
	Completion      string           `json:"completion,omitempty"`
	CreatedAt       *time.Time       `json:"createdAt,omitempty"`
	UpdatedAt       *time.Time       `json:"updatedAt,omitempty"`
	Runtime         *WP8ChildRuntime `json:"runtime,omitempty"`
	Delivery        *WP8Delivery     `json:"delivery,omitempty"`
	Review          *WP8ChildReview  `json:"review,omitempty"`
	Usage           *WP8Usage        `json:"usage,omitempty"`
	Children        []WP8ChildNode   `json:"children,omitempty"`
}
type WP8SubagentsTreeDetailResponse struct {
	Nodes      []WP8ChildNode `json:"nodes"`
	Incomplete bool           `json:"incomplete"`
}

type WP8CheckEnvironment struct {
	Head        string `json:"head"`
	DirtyHash   string `json:"dirtyHash"`
	IgnoredHash string `json:"ignoredHash,omitempty"`
	Truncated   bool   `json:"truncated,omitempty"`
}
type WP8CheckResult struct {
	Seq            int64     `json:"seq"`
	CheckID        string    `json:"checkId"`
	Kind           string    `json:"kind"`
	Status         string    `json:"status"`
	Provenance     string    `json:"provenance"`
	Fingerprint    string    `json:"fingerprint,omitempty"`
	SpecDigest     string    `json:"specDigest,omitempty"`
	ApprovalEpoch  int64     `json:"approvalEpoch,omitempty"`
	EpisodeID      string    `json:"episodeId,omitempty"`
	EpisodeStatus  string    `json:"episodeStatus,omitempty"`
	At             time.Time `json:"at"`
	WorkUnitID     string    `json:"workUnitId,omitempty"`
	ArtifactHashes []string  `json:"artifactHashes"`
}
type WP8CheckView struct {
	ID             string                `json:"id"`
	Kind           string                `json:"kind"`
	Required       bool                  `json:"required"`
	Source         string                `json:"source"`
	Files          []string              `json:"files,omitempty"`
	SpecDigest     string                `json:"specDigest"`
	Approved       bool                  `json:"approved"`
	Satisfied      bool                  `json:"satisfied"`
	CommandSummary string                `json:"commandSummary,omitempty"`
	Deciding       *WP8CheckResult       `json:"deciding,omitempty"`
	Newest         *WP8CheckResult       `json:"newest,omitempty"`
	Acceptance     *AcceptanceTargetView `json:"acceptance,omitempty"`
	Refused        string                `json:"refused,omitempty"`
}
type WP8ChecksSessionDetailResponse struct {
	SessionID          string              `json:"sessionId"`
	SetDigest          string              `json:"setDigest"`
	Approved           bool                `json:"approved"`
	Epoch              int64               `json:"epoch,omitempty"`
	ApprovalRevision   int64               `json:"approvalRevision,omitempty"`
	Env                WP8CheckEnvironment `json:"env"`
	Checks             []WP8CheckView      `json:"checks"`
	WarningCodes       []string            `json:"warningCodes"`
	TrustActionAllowed bool                `json:"trustActionAllowed"`
}
type WP8HubAgent struct {
	SessionID       string      `json:"sessionId"`
	ParentSessionID string      `json:"parentSessionId,omitempty"`
	Role            string      `json:"role"`
	RunID           string      `json:"runId,omitempty"`
	Agent           string      `json:"agent,omitempty"`
	Model           string      `json:"model,omitempty"`
	State           string      `json:"state"`
	Active          bool        `json:"active"`
	Boundary        string      `json:"boundary,omitempty"`
	Revision        string      `json:"revision,omitempty"`
	PausedAt        *time.Time  `json:"pausedAt,omitempty"`
	Usage           *WP8Usage   `json:"usage,omitempty"`
	JobsState       string      `json:"jobsState"`
	Jobs            []WP8HubJob `json:"jobs,omitempty"`
	DebugState      string      `json:"debugState"`
	EvalState       string      `json:"evalState"`
}
type WP8HubJob struct {
	ID    string `json:"jobId"`
	RunID string `json:"runId,omitempty"`
	State string `json:"state"`
}
type WP8Lease struct {
	UnitID    string    `json:"unitId"`
	Holder    string    `json:"holder"`
	LeaseID   string    `json:"leaseId"`
	ExpiresAt time.Time `json:"expiresAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}
type WP8HubTask struct {
	ID           string    `json:"id"`
	TaskID       string    `json:"taskId,omitempty"`
	Goal         string    `json:"goal,omitempty"`
	DependsOn    []string  `json:"dependsOn,omitempty"`
	State        string    `json:"state"`
	WorkerID     string    `json:"workerId,omitempty"`
	Agent        string    `json:"agent,omitempty"`
	Verification string    `json:"verification,omitempty"`
	Lease        *WP8Lease `json:"lease,omitempty"`
	Withheld     bool      `json:"withheld,omitempty"`
}
type WP8HubCursor struct {
	State  string `json:"state"`
	Cursor string `json:"cursor,omitempty"`
}
type WP8HubViewResponse struct {
	Root        string        `json:"root"`
	GeneratedAt time.Time     `json:"generatedAt"`
	Agents      []WP8HubAgent `json:"agents"`
	Tasks       []WP8HubTask  `json:"tasks"`
	Leases      *[]WP8Lease   `json:"leases,omitempty"`
	LeasesState string        `json:"leasesState"`
	EventCursor WP8HubCursor  `json:"eventCursor"`
	Incomplete  bool          `json:"incomplete"`
}
type WP8HubMessage struct {
	Seq          int64      `json:"seq"`
	SenderID     string     `json:"senderId"`
	RecipientID  string     `json:"recipientId"`
	ID           string     `json:"id"`
	Body         string     `json:"body,omitempty"`
	CreatedAt    time.Time  `json:"createdAt"`
	ReceivedAt   *time.Time `json:"receivedAt,omitempty"`
	Withdrawn    bool       `json:"withdrawn,omitempty"`
	Delivery     string     `json:"delivery"`
	DeliveredSeq int64      `json:"deliveredSeq,omitempty"`
	DeliveredRun string     `json:"deliveredRun,omitempty"`
	DeliveredAt  *time.Time `json:"deliveredAt,omitempty"`
	AckedAt      *time.Time `json:"ackedAt,omitempty"`
	Attempts     int        `json:"attempts"`
}
type WP8HubMessagesResponse struct {
	Root     string          `json:"root"`
	Messages []WP8HubMessage `json:"messages"`
	HasMore  bool            `json:"hasMore"`
	Next     string          `json:"next,omitempty"`
}

// Draft imports: unicode/utf8.
type WP8EventsHistorySearchRequest struct {
	Scope  Scope  `json:"scope"`
	Search string `json:"search"`
	Type   string `json:"type,omitempty"`
	After  string `json:"after,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

func (a *WP8EventsHistorySearchRequest) Validate() error {
	if len(a.Search) == 0 || len(a.Search) > 256 || !utf8.ValidString(a.Search) || len(a.Type) > 128 || !utf8.ValidString(a.Type) || len(a.After) > 1024 || a.Limit < 0 || a.Limit > 200 {
		return NewError(CodeInvalidArgument, "invalid event search parameters")
	}
	return nil
}

type WP8EventsHistorySearchResponse EventsHistoryPage

// Draft imports: time.
type WP8TaskContextViewRequest struct {
	Scope             Scope  `json:"scope"`
	ReferenceAfter    string `json:"referenceAfter,omitempty"`
	ReferenceLimit    int    `json:"referenceLimit,omitempty"`
	NotificationAfter int64  `json:"notificationAfter,omitempty"`
	NotificationLimit int    `json:"notificationLimit,omitempty"`
}

func (a *WP8TaskContextViewRequest) Validate() error {
	if a.ReferenceLimit < 0 || a.ReferenceLimit > 200 || len(a.ReferenceAfter) > 1024 || a.NotificationLimit < 0 || a.NotificationLimit > 200 || a.NotificationAfter < 0 {
		return NewError(CodeInvalidArgument, "invalid task context parameters")
	}
	return nil
}

type WP8TaskReference struct {
	ID             string     `json:"id,omitempty"`
	Kind           string     `json:"kind,omitempty"`
	Target         string     `json:"target,omitempty"`
	State          string     `json:"state,omitempty"`
	By             string     `json:"by,omitempty"`
	From           string     `json:"from,omitempty"`
	Note           string     `json:"note,omitempty"`
	At             *time.Time `json:"at,omitempty"`
	TargetWithheld bool       `json:"targetWithheld,omitempty"`
	NoteOmitted    bool       `json:"noteOmitted,omitempty"`
}
type WP8TaskContextViewResponse struct {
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
	Resolution       string         `json:"resolution,omitempty"`
	ResolutionBy     string         `json:"resolutionBy,omitempty"`
	Brief            string         `json:"brief,omitempty"`
	BriefBytes       int            `json:"briefBytes,omitempty"`
	BriefOmitted     bool           `json:"briefOmitted,omitempty"`
	Tasks            []TaskViewItem `json:"tasks,omitempty"`
	TasksTruncated   bool           `json:"tasksTruncated,omitempty"`
	Notes            []TaskViewNote `json:"notes,omitempty"`
	NotesTruncated   bool           `json:"notesTruncated,omitempty"`
	Obligations      []string       `json:"obligations,omitempty"`
	ReadyForReview   *bool          `json:"readyForReview,omitempty"`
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
	ResourceRevision string              `json:"resourceRevision,omitempty"`
	WindowStartSeq   *int64              `json:"windowStartSeq,omitempty"`
	References       *[]WP8TaskReference `json:"references,omitempty"`
	ReferenceHasMore bool                `json:"referenceHasMore,omitempty"`
	ReferenceNext    string              `json:"referenceNext,omitempty"`
	EvidenceWarning  string              `json:"evidenceWarning,omitempty"`
}

type WP8PluginsCatalogInspectRequest struct {
	Scope Scope `json:"scope"`
}

func (r *WP8PluginsCatalogInspectRequest) Validate() error { return nil }

type WP8SymbolicLocation struct {
	Kind string `json:"kind"`
}
type WP8PluginManifest struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Version      string   `json:"version"`
	Description  string   `json:"description,omitempty"`
	Icon         string   `json:"icon,omitempty"`
	APIVersion   int      `json:"apiVersion"`
	Capabilities []string `json:"capabilities"`
}
type WP8PluginImportSource struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Converter int    `json:"converter"`
}
type WP8PluginCatalogRow struct {
	Manifest      WP8PluginManifest      `json:"manifest"`
	Builtin       bool                   `json:"builtin"`
	Enabled       bool                   `json:"enabled"`
	State         string                 `json:"state"`
	Failures      int                    `json:"failures"`
	Error         string                 `json:"error,omitempty"`
	LastFailureAt string                 `json:"lastFailureAt,omitempty"`
	ImportSource  *WP8PluginImportSource `json:"importSource,omitempty"`
}
type WP8PluginsCatalogInspectResponse struct {
	PluginAPIVersion int                   `json:"pluginApiVersion"`
	Plugins          []WP8PluginCatalogRow `json:"plugins"`
	StateReadable    bool                  `json:"stateReadable"`
	StatePath        *WP8SymbolicLocation  `json:"statePath,omitempty"`
	StateError       string                `json:"stateError,omitempty"`
}

type WP8WorkspaceStorageHealthRequest struct {
	Scope Scope `json:"scope"`
}

func (r *WP8WorkspaceStorageHealthRequest) Validate() error { return nil }

type WP8StorageBudget struct {
	SoftBytes int64 `json:"softBytes"`
	HardBytes int64 `json:"hardBytes"`
	MaxAgents int   `json:"maxAgents"`
}
type WP8WorkspaceStorageHealthResponse struct {
	Database     WP8SymbolicLocation `json:"database"`
	Budget       WP8StorageBudget    `json:"budget"`
	UsedBytes    int64               `json:"usedBytes"`
	ActiveAgents int                 `json:"activeAgents"`
	Pressure     bool                `json:"pressure"`
}

func wp8SkillCatalogScopeOK(s string) bool {
	return s == "project" || s == "global" || s == "effective"
}

type WP8SkillsListRequest struct {
	Scope        Scope  `json:"scope"`
	CatalogScope string `json:"catalogScope,omitempty"`
	Cursor       string `json:"cursor,omitempty"`
	Limit        int    `json:"limit,omitempty"`
}

func (r *WP8SkillsListRequest) Validate() error {
	if (r.CatalogScope != "" && !wp8SkillCatalogScopeOK(r.CatalogScope)) || len(r.Cursor) > 1024 || r.Limit < 0 || r.Limit > 200 {
		return NewError(CodeInvalidArgument, "")
	}
	return nil
}

type WP8SkillIdentity struct {
	ID     string `json:"id"`
	Scope  string `json:"scope"`
	Source string `json:"source"`
}
type WP8SkillCatalogItem struct {
	ID          string `json:"id"`
	Scope       string `json:"scope"`
	Source      string `json:"source"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Enabled     bool   `json:"enabled"`
	ReadOnly    bool   `json:"readOnly"`
	Linked      bool   `json:"linked"`
	Overridden  bool   `json:"overridden"`
	ShadowedBy  string `json:"shadowedBy,omitempty"`
	Bytes       int64  `json:"bytes,omitempty"`
	Error       string `json:"error,omitempty"`
}
type WP8SkillsListResponse struct {
	Items            []WP8SkillCatalogItem `json:"items"`
	Basis            string                `json:"basis"`
	HasMore          bool                  `json:"hasMore"`
	Next             string                `json:"next,omitempty"`
	IncompleteReason string                `json:"incompleteReason,omitempty"`
}

var wp8SkillIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
var wp8SkillBasisPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

type WP8SkillsContentRequest struct {
	Scope        Scope  `json:"scope"`
	CatalogScope string `json:"catalogScope"`
	SkillScope   string `json:"skillScope"`
	Source       string `json:"source"`
	ID           string `json:"id"`
	Basis        string `json:"basis"`
}

func (r *WP8SkillsContentRequest) Validate() error {
	validSource := r.Source == "lumencortex" || r.Source == "agents" || r.Source == "claude" ||
		(r.Source == "omp" && r.SkillScope == "global")
	if !validSource || !wp8SkillCatalogScopeOK(r.CatalogScope) || (r.SkillScope != "global" && r.SkillScope != "project") ||
		(r.CatalogScope != "effective" && r.CatalogScope != r.SkillScope) ||
		!wp8SkillIDPattern.MatchString(r.ID) || !wp8SkillBasisPattern.MatchString(r.Basis) {
		return NewError(CodeInvalidArgument, "")
	}
	return nil
}

type WP8SkillsContentResponse struct {
	Identity WP8SkillIdentity `json:"identity"`
	Revision string           `json:"revision"`
	Bytes    int              `json:"bytes"`
	Content  string           `json:"content"`
}
