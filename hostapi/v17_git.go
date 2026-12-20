package hostapi

type GitStageRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	Path         string `json:"path"`
}

type GitUnstageRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	Path         string `json:"path"`
}

type GitRevertRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	Path         string `json:"path"`
}

type GitCommitRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	Message      string `json:"message"`
}

type GitPushRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
}

// GitActionView acknowledges completion without returning subprocess output.
type GitActionView struct {
	Completed bool `json:"completed"`
}
