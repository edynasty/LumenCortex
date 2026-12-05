package hostapi

const (
	MethodStopRun            = "execution.stopRun"
	MethodPreviewStopSubtree = "execution.previewStopSubtree"
	MethodStopSubtree        = "execution.stopSubtree"
	CapStopRun               = "execution.stop-run.v1"
	CapStopSubtree           = "execution.stop-subtree.v1"
	MaxStopTargets           = 200
)

type StopRunRequest struct {
	Scope        Scope  `json:"scope"`
	RunID        string `json:"runId"`
	SessionEpoch string `json:"sessionEpoch,omitempty"`
}

type PreviewStopSubtreeRequest struct {
	Scope Scope `json:"scope"`
}

type StopTarget struct {
	SessionID    string `json:"sessionId"`
	RunID        string `json:"runId"`
	SessionEpoch string `json:"sessionEpoch"`
}

type StopSubtreeRequest struct {
	Scope   Scope        `json:"scope"`
	Targets []StopTarget `json:"targets"`
}

type StopTargetView struct {
	SessionID    string `json:"sessionId"`
	RunID        string `json:"runId"`
	SessionEpoch string `json:"sessionEpoch"`
	State        string `json:"state"`
}

type StopSubtreeResult struct {
	Targets   []StopTargetView `json:"targets"`
	Truncated bool             `json:"truncated"`
}
