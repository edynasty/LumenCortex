package hostapi

import (
	"encoding/json"
	"time"
)

// Host API 1.3 (HP-P2): local daemon lifecycle, workspace attachments, durable IPC envelope,
// and health/drain controls. Additive over frozen v1.0, v1.1 and v1.2.
const (
	MethodWorkspaceOpen    = "workspace.open"
	MethodWorkspaceRelease = "workspace.release"
	MethodWorkspaceClose   = "workspace.close"
	MethodWorkspaceList    = "workspace.list"
	MethodDaemonHealth     = "daemon.health"
	MethodDaemonDrain      = "daemon.drain"

	// CapDaemonAdmin authorizes workspace close and daemon drain/stop control.
	CapDaemonAdmin = "daemon.admin.v1"
)

// Daemon lifecycle and managed workspace states (open string enums).
const (
	DaemonStateReady     = "ready"
	DaemonStateDegraded  = "degraded"
	DaemonStateQuiescing = "quiescing"
	DaemonStateStopping  = "stopping"

	WorkspaceStateClosed        = "closed"
	WorkspaceStateOpening       = "opening"
	WorkspaceStateReady         = "ready"
	WorkspaceStateQuiescing     = "quiescing"
	WorkspaceStateStopping      = "stopping"
	WorkspaceStateOpenFailed    = "open_failed"
	WorkspaceStateBlockedSchema = "blocked_schema"
	WorkspaceStateNeedsRepair   = "needs_repair"

	DrainActionQuiesce       = "quiesce"
	DrainActionCancelQuiesce = "cancel_quiesce"
	DrainActionStop          = "stop"
)

var v13DaemonCatalog = []Method{
	{MethodWorkspaceOpen, KindCommand, CapDaemonDetach, "WorkspaceOpenRequest", "WorkspaceOpenView", false, "1.3"},
	{MethodWorkspaceRelease, KindCommand, CapDaemonDetach, "WorkspaceReleaseRequest", "WorkspaceReleaseResult", true, "1.3"},
	{MethodWorkspaceClose, KindCommand, CapDaemonAdmin, "WorkspaceCloseRequest", "WorkspaceCloseResult", false, "1.3"},
	{MethodWorkspaceList, KindQuery, CapDaemonDetach, "WorkspaceListRequest", "WorkspaceListView", true, "1.3"},
	{MethodDaemonHealth, KindQuery, CapDaemonDetach, "DaemonHealthRequest", "DaemonHealthView", true, "1.3"},
	{MethodDaemonDrain, KindCommand, CapDaemonAdmin, "DaemonDrainRequest", "DaemonDrainResult", false, "1.3"},
}

// IPCCommandMeta carries business command identity and negotiated capability constraints on the
// Host API 1.3 daemon IPC wire envelope without mutating frozen v1.0/v1.1/v1.2 DTOs (P2-ENG-01).
type IPCCommandMeta struct {
	CommandNamespace     string   `json:"commandNamespace,omitempty"`
	CommandID            string   `json:"commandId,omitempty"`
	RequiredCapabilities []string `json:"requiredCapabilities,omitempty"`
}

// IPCRequest is the strict HTTP/UDS request envelope for Host API 1.3 RPC calls.
// Params holds the exact method request DTO; Command is required for durable IPC mutations.
type IPCRequest struct {
	Params  json.RawMessage `json:"params"`
	Command *IPCCommandMeta `json:"command,omitempty"`
}

// IPCResponse is the Host API 1.3 HTTP/UDS success envelope for RPC calls.
// Result holds the exact method response DTO; Receipt is populated for durable IPC mutations.
type IPCResponse struct {
	Result  json.RawMessage `json:"result"`
	Receipt *CommandReceipt `json:"receipt,omitempty"`
}

// WorkspaceOpenRequest opens or attaches to a canonical workspace path in the local daemon.
// Clients cannot supply RepoDir or override Core state-directory resolution.
type WorkspaceOpenRequest struct {
	Path     string `json:"path"`
	KeepOpen bool   `json:"keepOpen,omitempty"`
}

// WorkspaceOpenView describes an opened workspace attachment.
type WorkspaceOpenView struct {
	Workspace     WorkspaceView `json:"workspace"`
	AttachmentID  string        `json:"attachmentId"`
	State         string        `json:"state"`
	DBIncarnation string        `json:"dbIncarnation,omitempty"`
}

// WorkspaceReleaseRequest detaches one client attachment without closing the workspace or stopping runs.
type WorkspaceReleaseRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
}

// WorkspaceReleaseResult confirms attachment release.
type WorkspaceReleaseResult struct {
	WorkspaceID          string `json:"workspaceId"`
	AttachmentID         string `json:"attachmentId"`
	RemainingAttachments int    `json:"remainingAttachments"`
}

// WorkspaceCloseRequest requests quiesce or irreversible close of one managed workspace.
type WorkspaceCloseRequest struct {
	Scope            Scope  `json:"scope"`
	Confirm          bool   `json:"confirm,omitempty"`
	ExpectedRevision string `json:"expectedRevision,omitempty"`
}

// HostResourceInventoryView reports active resources owned by a workspace Engine (HP-19).
type HostResourceInventoryView struct {
	ActiveRunSessions   []string `json:"activeRunSessions"`
	ActiveJobs          int      `json:"activeJobs"`
	AdmittingJobs       int      `json:"admittingJobs"`
	LSPServers          int      `json:"lspServers"`
	MCPServers          int      `json:"mcpServers"`
	RunningPlugins      int      `json:"runningPlugins"`
	ActiveDebugSessions int      `json:"activeDebugSessions"`
}

// WorkspaceCloseResult reports the workspace state after a close attempt.
type WorkspaceCloseResult struct {
	WorkspaceID string                    `json:"workspaceId"`
	State       string                    `json:"state"`
	Closed      bool                      `json:"closed"`
	Unconfirmed bool                      `json:"unconfirmed,omitempty"`
	Inventory   HostResourceInventoryView `json:"inventory"`
}

// WorkspaceListRequest lists workspaces visible to the authenticated client principal.
type WorkspaceListRequest struct{}

// ManagedWorkspaceView summarizes one daemon-managed workspace.
type ManagedWorkspaceView struct {
	Workspace     WorkspaceView             `json:"workspace"`
	State         string                    `json:"state"`
	Attachments   int                       `json:"attachments"`
	KeepOpen      bool                      `json:"keepOpen,omitempty"`
	DBIncarnation string                    `json:"dbIncarnation,omitempty"`
	FaultCode     Code                      `json:"faultCode,omitempty"`
	Inventory     HostResourceInventoryView `json:"inventory"`
}

// WorkspaceListView lists managed workspaces.
type WorkspaceListView struct {
	Workspaces []ManagedWorkspaceView `json:"workspaces"`
}

// DaemonHealthRequest reads bounded local daemon health and lifecycle state.
type DaemonHealthRequest struct{}

// DaemonHealthView summarizes daemon instance identity, health, and resource counts.
type DaemonHealthView struct {
	ServerInstanceID string    `json:"serverInstanceId"`
	HostAPI          string    `json:"hostApi"`
	WireProtocol     string    `json:"wireProtocol"`
	ProductVersion   string    `json:"productVersion"`
	State            string    `json:"state"`
	StartedAt        time.Time `json:"startedAt"`
	WorkspaceCount   int       `json:"workspaceCount"`
	DegradedCount    int       `json:"degradedCount"`
	ActiveStreams    int       `json:"activeStreams"`
	ConfigGeneration uint64    `json:"configGeneration"`
}

// DaemonDrainRequest transitions the daemon between ready, quiescing (reversible) and stopping (irreversible).
type DaemonDrainRequest struct {
	Action  string `json:"action"`
	Confirm bool   `json:"confirm,omitempty"`
	WaitMS  int    `json:"waitMs,omitempty"`
}

// DaemonDrainResult reports the resulting daemon state and remaining resource inventory.
type DaemonDrainResult struct {
	State       string                 `json:"state"`
	Unconfirmed bool                   `json:"unconfirmed,omitempty"`
	Workspaces  []ManagedWorkspaceView `json:"workspaces"`
}
