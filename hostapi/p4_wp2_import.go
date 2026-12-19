package hostapi

type SessionImportSourcesRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
}

type SessionImportListRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	Source       string `json:"source"`
	All          bool   `json:"all,omitempty"`
	Query        string `json:"query,omitempty"`
	Cursor       string `json:"cursor,omitempty"`
	Limit        int    `json:"limit,omitempty"`
}

type SessionImportPreviewRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	Source       string `json:"source"`
	EntryID      string `json:"entryId"`
}

type SessionImportCommitRequest struct {
	Scope          Scope  `json:"scope"`
	AttachmentID   string `json:"attachmentId"`
	Source         string `json:"source"`
	EntryID        string `json:"entryId"`
	ExpectedSHA256 string `json:"expectedSha256,omitempty"`
}

type SessionImportSourceView struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Converter int    `json:"converter"`
	Available bool   `json:"available"`
}

type SessionImportSourcesView struct {
	Sources []SessionImportSourceView `json:"sources"`
}

type SessionImportEntryView struct {
	EntryID         string `json:"entryId"`
	Title           string `json:"title,omitempty"`
	Children        int    `json:"children"`
	WorkspaceMatch  bool   `json:"workspaceMatch"`
	AlreadyImported bool   `json:"alreadyImported"`
	SourceChanged   bool   `json:"sourceChanged"`
}

type SessionImportListView struct {
	Entries    []SessionImportEntryView `json:"entries"`
	Complete   bool                     `json:"complete"`
	Omitted    bool                     `json:"omitted"`
	NextCursor string                   `json:"nextCursor,omitempty"`
}

type SessionImportChildView struct {
	SessionID string `json:"sessionId"`
	Rows      int    `json:"rows"`
	Aborted   bool   `json:"aborted"`
}

type SessionImportStats struct {
	Rows              int `json:"rows"`
	UserMessages      int `json:"userMessages"`
	AssistantMessages int `json:"assistantMessages"`
	ToolCalls         int `json:"toolCalls"`
	ToolResults       int `json:"toolResults"`
	Notices           int `json:"notices"`
	Markers           int `json:"markers"`
}

type SessionImportPreviewView struct {
	SessionID       string                   `json:"sessionId"`
	SHA256          string                   `json:"sha256"`
	Stats           SessionImportStats       `json:"stats"`
	Children        []SessionImportChildView `json:"children"`
	ChildrenSkipped int                      `json:"childrenSkipped"`
	Warnings        []string                 `json:"warnings"`
	AlreadyImported bool                     `json:"alreadyImported"`
	SourceChanged   bool                     `json:"sourceChanged"`
}

type SessionImportCommitResult struct {
	SessionID       string `json:"sessionId"`
	AlreadyImported bool   `json:"alreadyImported"`
	SourceChanged   bool   `json:"sourceChanged"`
	Sessions        int    `json:"sessions"`
}
