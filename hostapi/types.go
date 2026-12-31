package hostapi

import (
	"encoding/json"
	"time"
)

// Scope names what a request addresses. WorkspaceID is the opaque id the handshake and
// workspace.describe report; a request for another workspace is refused, never redirected. SessionID is
// required by session-scoped methods.
type Scope struct {
	WorkspaceID string `json:"workspaceId"`
	SessionID   string `json:"sessionId,omitempty"`
}

// Preconditions bind a mutation to the state the client saw. An empty field is not checked. RunID is
// compared with the session's current run when the command applies; a mismatch is STALE_EPOCH and
// nothing happens.
type Preconditions struct {
	RunID string `json:"runId,omitempty"`
}

// ---- handshake and capabilities ----

// HandshakeRequest opens a client's use of a server. RequiredCapabilities must all be supported,
// available and permitted, else the handshake fails with NOT_SUPPORTED or PERMISSION_DENIED and the
// client must not fall back to a weaker operation.
type HandshakeRequest struct {
	ClientName           string   `json:"clientName"`
	ClientVersion        string   `json:"clientVersion,omitempty"`
	HostAPI              string   `json:"hostApi"`
	RequiredCapabilities []string `json:"requiredCapabilities,omitempty"`
}

// HandshakeResponse reports the server's versions, its instance and every capability it knows.
// CommandNamespace is the server-issued namespace commands carry (see CommandReceipt).
type HandshakeResponse struct {
	HostAPI          string             `json:"hostApi"`
	WireProtocol     string             `json:"wireProtocol"`
	ProductVersion   string             `json:"productVersion"`
	Transport        string             `json:"transport"`
	ServerInstanceID string             `json:"serverInstanceId"`
	CommandNamespace string             `json:"commandNamespace"`
	Workspace        WorkspaceView      `json:"workspace"`
	Capabilities     []CapabilityStatus `json:"capabilities"`
}

// CapabilityStatus separates three facts: Supported (this server implements it), Available (its
// dependencies work now) and Permitted (the authenticated principal may use it now). Showing a
// capability is never authority: every call re-checks Permitted and Core re-checks its own rules.
type CapabilityStatus struct {
	Name      string `json:"name"`
	Supported bool   `json:"supported"`
	Available bool   `json:"available"`
	Permitted bool   `json:"permitted"`
	// Reason explains a false field: the planned phase for an unsupported capability, the missing
	// dependency or the withheld grant.
	Reason string `json:"reason,omitempty"`
}

// Usable reports a capability a client may call now.
func (c CapabilityStatus) Usable() bool { return c.Supported && c.Available && c.Permitted }

// ---- workspace ----

// WorkspaceView is the workspace a server is bound to. Trusted is the project trust Core reads from the
// user's configuration now; it is a view, not a grant, and Core re-reads it when it matters.
type WorkspaceView struct {
	WorkspaceID string `json:"workspaceId"`
	Path        string `json:"path"`
	DisplayName string `json:"displayName"`
	Trusted     bool   `json:"trusted"`
	StateMode   string `json:"stateMode,omitempty"`
	// ResourceRevision (Host API 1.4) is an opaque equality/CAS token; never compare by ordering.
	ResourceRevision string `json:"resourceRevision,omitempty"`
	// StateRevision (1.20) is a describe-only polling hint, never a CAS token.
	// Missing means re-read. Compare only against a complete read on this attachment.
	StateRevision string `json:"stateRevision,omitempty"`
}

// DescribeWorkspaceRequest reads the workspace view.
type DescribeWorkspaceRequest struct {
	Scope Scope `json:"scope"`
}

// ---- sessions ----

// SessionStatus is a session's durable phase. A client that receives a value it does not know shows
// it as unknown and must not treat it as completed or idle.
type SessionStatus string

const (
	SessionCreated     SessionStatus = "created"
	SessionRunning     SessionStatus = "running"
	SessionWaitingGate SessionStatus = "waiting_gate"
	SessionInterrupted SessionStatus = "interrupted"
	SessionFailed      SessionStatus = "failed"
	SessionCompleted   SessionStatus = "completed"
)

// Known reports a status this package defines.
func (s SessionStatus) Known() bool {
	switch s {
	case SessionCreated, SessionRunning, SessionWaitingGate, SessionInterrupted, SessionFailed, SessionCompleted:
		return true
	}
	return false
}

// Terminal reports a known status no run is executing. An unknown status is not terminal.
func (s SessionStatus) Terminal() bool {
	switch s {
	case SessionInterrupted, SessionFailed, SessionCompleted:
		return true
	}
	return false
}

// SessionView is a session as a host shows it: the same session row Core's own session read returns.
// ErrorKind is the classified kind of the last run's error, never the raw error text.
type SessionView struct {
	// Harness pins the session executor. Absent on legacy rows means lcx.
	Harness   string        `json:"harness,omitempty"`
	SessionID string        `json:"sessionId"`
	Status    SessionStatus `json:"status"`
	CreatedAt time.Time     `json:"createdAt"`
	UpdatedAt time.Time     `json:"updatedAt"`
	Goal      string        `json:"goal"`
	ModelRef  string        `json:"modelRef,omitempty"`
	AgentID   string        `json:"agentId,omitempty"`
	Title     string        `json:"title,omitempty"`
	Pinned    bool          `json:"pinned,omitempty"`
	Archived  bool          `json:"archived,omitempty"`
	// Kind is "thread" for a top-level session and "child" for a subagent or execution child.
	Kind      string  `json:"kind"`
	Final     *string `json:"final,omitempty"`
	ErrorKind string  `json:"errorKind,omitempty"`
	// ResourceRevision (Host API 1.4) is an opaque equality token for this session view; never ordered.
	ResourceRevision string `json:"resourceRevision,omitempty"`
	// ContentOmitted, OmittedFields, and OriginalBytes (Host API 1.4, V12-04) mark
	// bounded text omissions, including in Get, List and mutation results. Get is
	// not an unbounded full-content endpoint. The revision describes the full
	// projection; omission never modifies stored content.
	ContentOmitted bool     `json:"contentOmitted,omitempty"`
	OmittedFields  []string `json:"omittedFields,omitempty"`
	OriginalBytes  int      `json:"originalBytes,omitempty"`
}

// CreateSessionRequest creates a session. Input is the first transcript row; empty uses Goal. The
// request has no metadata field: authority markers (child, delegation, imports) are never client data.
type CreateSessionRequest struct {
	Scope Scope  `json:"scope"`
	Goal  string `json:"goal"`
	Input string `json:"input,omitempty"`
}

// ListSessionsRequest pages sessions newest first. PageToken is the previous page's NextPageToken.
type ListSessionsRequest struct {
	Scope     Scope  `json:"scope"`
	Limit     int    `json:"limit,omitempty"`
	PageToken string `json:"pageToken,omitempty"`
}

// SessionPage is one page of sessions.
type SessionPage struct {
	Sessions      []SessionView `json:"sessions"`
	NextPageToken string        `json:"nextPageToken,omitempty"`
}

// GetSessionRequest reads one session (Scope.SessionID).
type GetSessionRequest struct {
	Scope Scope `json:"scope"`
}

// MessagesRequest pages a session's transcript backwards: Before is the previous page's NextBefore, 0
// (or absent) for the newest page. A page with HasMore always has NextBefore >= 1, so 0 never means
// "before the first row".
type MessagesRequest struct {
	Scope  Scope `json:"scope"`
	Before int64 `json:"before,omitempty"`
	Limit  int   `json:"limit,omitempty"`
}

// MessageView is one transcript row. Content is the row's JSON as Core stores it for hosts. A row larger
// than MaxMessageContentBytes has no Content and ContentOmitted set; ContentBytes is its size either
// way. Withheld marks a row no run sends again (revocation or privacy); the host may still show it.
type MessageView struct {
	Seq            int64           `json:"seq"`
	Role           string          `json:"role"`
	Content        json.RawMessage `json:"content,omitempty"`
	ContentBytes   int             `json:"contentBytes"`
	ContentOmitted bool            `json:"contentOmitted,omitempty"`
	Withheld       bool            `json:"withheld,omitempty"`
}

// MessagePage is one page of a transcript, oldest first within the page. When HasMore is false there
// is nothing older and NextBefore is 0.
type MessagePage struct {
	Messages   []MessageView `json:"messages"`
	HasMore    bool          `json:"hasMore"`
	NextBefore int64         `json:"nextBefore"`
}

// UpdateSessionUIRequest patches presentation state only. Delegation and every other grant are not
// presentation state and are not part of this request.
type UpdateSessionUIRequest struct {
	Scope    Scope   `json:"scope"`
	Title    *string `json:"title,omitempty"`
	Pinned   *bool   `json:"pinned,omitempty"`
	Archived *bool   `json:"archived,omitempty"`
}

// DeleteSessionRequest deletes a session and its temporary descendants. Without Discard the worktree is
// removed only when it holds nothing to lose. Discard authorizes destroying uncommitted work only while
// the worktree still has the inspected head and status digest; Core re-checks both.
// In Host API 1.3 (CapSessionDeleteConfirm), Expect binds Default, KeepBranch, or Discard to
// user-confirmed target preconditions and opts into structured WorktreeRefusalDetails.
type DeleteSessionRequest struct {
	Scope                Scope                `json:"scope"`
	KeepBranch           bool                 `json:"keepBranch,omitempty"`
	Expect               *WorktreeExpectation `json:"expect,omitempty"`
	Discard              *WorktreeDiscard     `json:"discard,omitempty"`
	RequiredCapabilities []string             `json:"requiredCapabilities,omitempty"`
}

// WorktreeDiscard is the inspected state a destructive cleanup is bound to.
type WorktreeDiscard struct {
	ExpectHead         string `json:"expectHead"`
	ExpectStatusDigest string `json:"expectStatusDigest"`
}

// DeleteSessionResult reports a deletion. WorktreeAction is "none" (no worktree), "unbound" (the
// session only borrowed one), "retained" (the binding was uncertain and the disk was left untouched)
// or "removed"; a client treats any other value as retained.
// In Host API 1.3, IgnoredFiles reports the relative ignored entries removed with the checkout,
// and Quarantined reports whether the removed checkout was retained in Core's recoverable quarantine vault.
type DeleteSessionResult struct {
	SessionID        string   `json:"sessionId"`
	DeletedChildren  []string `json:"deletedChildren,omitempty"`
	WorktreeAction   string   `json:"worktreeAction"`
	DirectoryRemoved bool     `json:"directoryRemoved,omitempty"`
	BranchKept       bool     `json:"branchKept,omitempty"`
	BranchDeleted    bool     `json:"branchDeleted,omitempty"`
	Discarded        bool     `json:"discarded,omitempty"`
	IgnoredFiles     []string `json:"ignoredFiles,omitempty"`
	Quarantined      bool     `json:"quarantined,omitempty"`
	// QuarantineID (1.3) names the vault item holding the removed checkout; worktree.quarantine.* addresses it.
	QuarantineID string `json:"quarantineId,omitempty"`
}

// ---- pages shared by several domains ----

// Page bounds. A Limit of 0 uses the method's default; a Limit above MaxPageItems is clamped.
func ClampLimit(limit, def int) int {
	if limit <= 0 {
		return def
	}
	if limit > MaxPageItems {
		return MaxPageItems
	}
	return limit
}
