package hostapi

type WorktreesPreflightRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	Base         string `json:"base,omitempty"`
}

type WorktreesPreflightView struct {
	Commit string `json:"commit"`
}

type SessionCreateWithContextRequest struct {
	Scope        Scope    `json:"scope"`
	AttachmentID string   `json:"attachmentId"`
	Goal         string   `json:"goal"`
	ContextPaths []string `json:"contextPaths,omitempty"`
	Harness      string   `json:"harness,omitempty"`
}

type WorktreesAttachRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	Base         string `json:"base,omitempty"`
}

type WorktreesApplyRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
}

type WorktreesApplyView struct {
	Applied       bool     `json:"applied"`
	TargetHead    string   `json:"targetHead,omitempty"`
	Conflicts     []string `json:"conflicts,omitempty"`
	BlockedReason string   `json:"blockedReason,omitempty"`
	Incomplete    bool     `json:"incomplete,omitempty"`
}

// Expect is mandatory even for a non-destructive unbind. An existing owner checkout
// requires its identity, head, status digest and ignored-files observation.
type WorktreesRemoveRequest struct {
	Scope        Scope               `json:"scope"`
	AttachmentID string              `json:"attachmentId"`
	Expect       WorktreeExpectation `json:"expect"`
	KeepBranch   bool                `json:"keepBranch,omitempty"`
	Discard      *WorktreeDiscard    `json:"discard,omitempty"`
}

// Exactly one of Result (cleanup completed) or Refusal (no effect) is present.
type WorktreesRemoveView struct {
	Result  *WorktreesCleanupView   `json:"result,omitempty"`
	Refusal *WorktreesRemoveRefusal `json:"refusal,omitempty"`
}

type WorktreesCleanupView struct {
	Action           string   `json:"action"`
	Branch           string   `json:"branch,omitempty"`
	DirectoryRemoved bool     `json:"directoryRemoved,omitempty"`
	BranchDeleted    bool     `json:"branchDeleted,omitempty"`
	BranchKept       bool     `json:"branchKept,omitempty"`
	Discarded        bool     `json:"discarded,omitempty"`
	Commits          []string `json:"commits,omitempty"`
}

type WorktreesRemoveRefusal struct {
	Reason     string                 `json:"reason"`
	Inspection *WP8WorktreeInspection `json:"inspection,omitempty"`
}

type FilesLocalTargetRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	Path         string `json:"path"`
}

// Path is the canonical local target; it is not a transferable checkout identifier.
type FilesLocalTargetView struct {
	Path string `json:"path"`
}
