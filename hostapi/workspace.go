package hostapi

import (
	"encoding/json"
	"time"
)

// ---- tool capabilities (Core's registry view) ----

// ToolCapabilitiesRequest reads the tools a run of Scope.SessionID (or of the workspace) could be
// offered.
type ToolCapabilitiesRequest struct {
	Scope      Scope  `json:"scope"`
	Capability string `json:"capability,omitempty"`
}

// ToolCapabilityView is one tool with the same three facts as CapabilityStatus. Supported: registered.
// Available: its source works now (AvailabilityState "available"). Permitted: not switched off by the
// user, a denylist or trust. A run re-checks all three and its own policy when it calls the tool.
type ToolCapabilityView struct {
	ToolID            string `json:"toolId"`
	DisplayName       string `json:"displayName"`
	Source            string `json:"source"`
	Provider          string `json:"provider,omitempty"`
	Capability        string `json:"capability"`
	Permission        string `json:"permission"`
	Supported         bool   `json:"supported"`
	Available         bool   `json:"available"`
	Permitted         bool   `json:"permitted"`
	AvailabilityState string `json:"availabilityState"`
	DisabledReason    string `json:"disabledReason,omitempty"`
}

// ToolCapabilityList is the registry view.
type ToolCapabilityList struct {
	Tools []ToolCapabilityView `json:"tools"`
}

// ---- files ----

// ReadFileRequest reads one whole file of the session's checkout (Scope.SessionID) or of the workspace.
// Path is checkout-relative. A path outside the checkout, through a symlink included, or into
// LumenCortex state is PERMISSION_DENIED; a file over the 4 MiB file limit is PAYLOAD_TOO_LARGE.
type ReadFileRequest struct {
	Scope Scope  `json:"scope"`
	Path  string `json:"path"`
}

// FileView is one file as Core read it. Revision names the exact bytes (an equality token).
type FileView struct {
	Path     string `json:"path"`
	Revision string `json:"revision"`
	Size     int64  `json:"size"`
	Binary   bool   `json:"binary"`
	Content  string `json:"content"`
	BOM      bool   `json:"bom"`
	EOL      string `json:"eol"`
}

// ---- check approvals ----

// CheckApprovalRequest reads the project's check set and its approval.
type CheckApprovalRequest struct {
	Scope Scope `json:"scope"`
}

// CheckItem is one configured check.
type CheckItem struct {
	ID         string   `json:"id"`
	Kind       string   `json:"kind"`
	Command    string   `json:"command,omitempty"`
	Required   bool     `json:"required"`
	Source     string   `json:"source"`
	Files      []string `json:"files,omitempty"`
	SpecDigest string   `json:"specDigest"`
	Approved   bool     `json:"approved"`
	Change     string   `json:"change"`
}

// ApprovalView is one stored approval record.
type ApprovalView struct {
	Kind        string    `json:"kind"`
	CheckID     string    `json:"checkId,omitempty"`
	SetDigest   string    `json:"setDigest,omitempty"`
	Epoch       int64     `json:"epoch"`
	ApprovedBy  string    `json:"approvedBy"`
	Actor       string    `json:"actor"`
	DecisionRef string    `json:"decisionRef,omitempty"`
	State       string    `json:"state"`
	CreatedAt   time.Time `json:"createdAt"`
}

// CheckApprovalView is the check set a user approves. SetDigest is what an approval names.
// ApprovalRevision is the epoch of the newest check set approval, active or revoked (0 when the project
// never approved one): it is the generation checks.approveCurrent names, and Previous is that record.
type CheckApprovalView struct {
	SetDigest        string         `json:"setDigest"`
	Approved         bool           `json:"approved"`
	Epoch            int64          `json:"epoch,omitempty"`
	ApprovalRevision int64          `json:"approvalRevision,omitempty"`
	Checks           []CheckItem    `json:"checks"`
	Removed          []ApprovalView `json:"removed,omitempty"`
	Previous         *ApprovalView  `json:"previous,omitempty"`
}

// ApproveChecksRequest approves the set the user was shown. The approver and actor are the server's
// authenticated principal; the request cannot name them. A set that changed since it was shown is
// PRECONDITION_FAILED and nothing is approved.
type ApproveChecksRequest struct {
	Scope       Scope  `json:"scope"`
	SetDigest   string `json:"setDigest"`
	DecisionRef string `json:"decisionRef,omitempty"`
}

// ---- plugins ----

// PluginsRequest reads the plugin catalog.
type PluginsRequest struct {
	Scope Scope `json:"scope"`
}

// PluginView is one registered plugin. State is the lifecycle state Core reports; a client shows an
// unknown state as unknown.
type PluginView struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Version      string   `json:"version"`
	Description  string   `json:"description,omitempty"`
	Icon         string   `json:"icon,omitempty"`
	APIVersion   int      `json:"apiVersion"`
	Capabilities []string `json:"capabilities"`
	Builtin      bool     `json:"builtin"`
	Enabled      bool     `json:"enabled"`
	State        string   `json:"state"`
	Failures     int      `json:"failures,omitempty"`
}

// PluginCatalogView is every registered plugin. StateReadable is false when the enablement file could
// not be read: every plugin then counts as enabled and enablement changes are refused by Core.
type PluginCatalogView struct {
	PluginAPIVersion int          `json:"pluginApiVersion"`
	Plugins          []PluginView `json:"plugins"`
	StateReadable    bool         `json:"stateReadable"`
}

// ---- subagents ----

// SubagentTreeRequest reads the child tree of Scope.SessionID.
type SubagentTreeRequest struct {
	Scope Scope `json:"scope"`
}

// SubagentNodeView is one child session. Withdrawn hides goal and final (revocation or privacy).
// Active never grants control over a run of another process.
type SubagentNodeView struct {
	SessionID       string             `json:"sessionId"`
	ParentSessionID string             `json:"parentSessionId,omitempty"`
	Kind            string             `json:"kind"`
	AgentID         string             `json:"agentId,omitempty"`
	Goal            string             `json:"goal"`
	Status          SessionStatus      `json:"status"`
	Final           string             `json:"final,omitempty"`
	Withdrawn       bool               `json:"withdrawn,omitempty"`
	Verification    string             `json:"verification,omitempty"`
	Completion      string             `json:"completion,omitempty"`
	Active          bool               `json:"active"`
	ModelRef        string             `json:"modelRef,omitempty"`
	RunID           string             `json:"runId,omitempty"`
	CreatedAt       time.Time          `json:"createdAt"`
	UpdatedAt       time.Time          `json:"updatedAt"`
	Children        []SubagentNodeView `json:"children,omitempty"`
}

// SubagentTree is the children of one session.
type SubagentTree struct {
	Nodes []SubagentNodeView `json:"nodes"`
}

// ---- task state ----

// TaskStateRequest reads Scope.SessionID's Task State.
type TaskStateRequest struct {
	Scope Scope `json:"scope"`
}

// TaskStateView is the newest stored Task State with queued edits applied. State and Notifications are
// Core's documented Task State and TaskMark documents, carried as data: a client renders the fields it
// knows and keeps the rest. Revision is an opaque equality token of the stored version; it is never
// compared by size.
type TaskStateView struct {
	SessionID              string          `json:"sessionId"`
	Revision               string          `json:"revision"`
	PendingEdits           int             `json:"pendingEdits"`
	State                  json.RawMessage `json:"state"`
	Notifications          json.RawMessage `json:"notifications,omitempty"`
	Obligations            []string        `json:"obligations"`
	ReadyForReview         bool            `json:"readyForReview"`
	EvidenceError          bool            `json:"evidenceError,omitempty"`
	NotificationsTruncated bool            `json:"notificationsTruncated,omitempty"`
	// ResourceRevision (Host API 1.4) is an opaque equality token for this task state view; never ordered.
	ResourceRevision string `json:"resourceRevision,omitempty"`
}
