package hostapi

type DebugAgentStartRequest struct {
	Scope        Scope                  `json:"scope"`
	AttachmentID string                 `json:"attachmentId"`
	Intent       AgentDebugStartIntent  `json:"intent"`
	Debug        AgentDebugStartOptions `json:"debug"`
}

type DebugAgentSnapshotRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
}

type DebugAgentControlRequest struct {
	Scope        Scope                      `json:"scope"`
	AttachmentID string                     `json:"attachmentId"`
	RunID        string                     `json:"runId"`
	Revision     string                     `json:"revision"`
	Action       string                     `json:"action"`
	Breakpoints  []AgentDebugBreakpointSpec `json:"breakpoints,omitempty"`
}

type DebugAgentWatchRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	RunID        string `json:"runId,omitempty"`
}

type AgentDebugStartIntent struct {
	Mode          string           `json:"mode"`
	Input         string           `json:"input,omitempty"`
	Model         string           `json:"model,omitempty"`
	Effort        string           `json:"effort,omitempty"`
	ServiceTier   string           `json:"serviceTier,omitempty"`
	Limits        *ExecutionLimits `json:"limits,omitempty"`
	DeniedToolIDs []string         `json:"deniedToolIds,omitempty"`
	ContinueFlag  bool             `json:"continueFlag,omitempty"`
}

type AgentDebugStartOptions struct {
	PauseOnStart bool                       `json:"pauseOnStart,omitempty"`
	Breakpoints  []AgentDebugBreakpointSpec `json:"breakpoints,omitempty"`
}

type AgentDebugBreakpointSpec struct {
	ID         string            `json:"id"`
	Event      string            `json:"event"`
	Enabled    bool              `json:"enabled"`
	Once       bool              `json:"once,omitempty"`
	Tool       string            `json:"tool,omitempty"`
	Agent      string            `json:"agent,omitempty"`
	Conditions map[string]string `json:"conditions,omitempty"`
}

type AgentDebugBoundary struct {
	Event      string `json:"event"`
	Step       int64  `json:"step"`
	Tool       string `json:"tool,omitempty"`
	ToolCallID string `json:"toolCallId,omitempty"`
	Agent      string `json:"agent,omitempty"`
	Failed     bool   `json:"failed"`
	Denied     bool   `json:"denied"`
}

type AgentDebugSnapshotView struct {
	RunID    string             `json:"runId,omitempty"`
	Revision string             `json:"revision"`
	State    string             `json:"state"`
	Boundary AgentDebugBoundary `json:"boundary"`
	Reason   string             `json:"reason,omitempty"`
	Events   []string           `json:"events"`
}

type AgentDebugWatchItem struct {
	Kind     string                 `json:"kind"`
	Sequence string                 `json:"sequence"`
	Snapshot AgentDebugSnapshotView `json:"snapshot"`
}
