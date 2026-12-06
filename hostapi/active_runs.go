package hostapi

const (
	MethodActiveRuns = "workspace.activeRuns"
	CapActiveRuns    = "workspace.active-runs.read.v1"
)

type ActiveRunsRequest struct {
	Scope Scope `json:"scope"`
}

// ActiveRunsView is a bounded observation of the bound supervisor, not a workspace-wide
// transaction or a remote owner inventory. Read execution.get for authoritative Run status.
type ActiveRunsView struct {
	Runs      []ObservedRun `json:"runs"`
	Truncated bool          `json:"truncated"`
}

type ObservedRun struct {
	SessionID       string `json:"sessionId"`
	RunID           string `json:"runId"`
	SessionEpoch    string `json:"sessionEpoch"`
	CancelRequested bool   `json:"cancelRequested"`
	// ActiveHere and Owner (Host API 1.4) distinguish runs executed by this server from live
	// foreign-owner runs observed in SQLite + OS run locks.
	ActiveHere *bool  `json:"activeHere,omitempty"`
	Owner      string `json:"owner,omitempty"`
}
