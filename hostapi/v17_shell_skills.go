package hostapi

import "time"

type ExecutionRunShellRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	Command      string `json:"command"`
}

// ExecutionRunShellView omits both streams on durable replay. A nonzero exit
// is a completed shell command, not a failed IPC call.
type ExecutionRunShellView struct {
	ExitCode   int                       `json:"exitCode"`
	StartedAt  time.Time                 `json:"startedAt"`
	DurationMS int64                     `json:"durationMs"`
	Stdout     *ExecutionShellStreamView `json:"stdout,omitempty"`
	Stderr     *ExecutionShellStreamView `json:"stderr,omitempty"`
	Cancelled  bool                      `json:"cancelled"`
}

type ExecutionShellStreamView struct {
	Text      string `json:"text"`
	Total     int64  `json:"total"`
	Truncated bool   `json:"truncated"`
}

type FilesWriteLeasesListRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
}

type FilesWriteLeasesListView struct {
	Leases []FilesWriteLeaseView `json:"leases"`
}

type FilesWriteLeaseView struct {
	ID         string    `json:"id"`
	Target     string    `json:"target"`
	Holder     string    `json:"holder"`
	Prefix     bool      `json:"prefix"`
	AcquiredAt time.Time `json:"acquiredAt"`
	Expires    time.Time `json:"expires"`
}

type SessionToolOutputsRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	Limit        int    `json:"limit"`
}

// Outputs contains only visible tool rows in the last Limit transcript rows.
type SessionToolOutputsView struct {
	Outputs []SessionToolOutputView `json:"outputs"`
}

type SessionToolOutputView struct {
	Role string                   `json:"role"`
	JSON SessionToolOutputSummary `json:"json"`
}

type SessionToolOutputSummary struct {
	Name    string `json:"name"`
	Content string `json:"content"`
	Bytes   int    `json:"bytes"`
}

type SkillsSaveRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	SkillScope   string `json:"skillScope"`
	ID           string `json:"id"`
	Content      string `json:"content"`
}

type SkillsDeleteRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	SkillScope   string `json:"skillScope"`
	ID           string `json:"id"`
}

type SkillsSetEnabledRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	SkillScope   string `json:"skillScope"`
	ID           string `json:"id"`
	Enabled      bool   `json:"enabled"`
}

type SkillMutationView struct {
	Status string `json:"status"`
}
