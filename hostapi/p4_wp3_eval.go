package hostapi

// EvalConfigView reports the daemon eval configuration: eval is strictly opt-in.
type EvalConfigView struct {
	Enabled            bool                   `json:"enabled"`
	PythonExplicit     bool                   `json:"pythonExplicit"`
	JavaScriptExplicit bool                   `json:"javaScriptExplicit"`
	Runtimes           []ExecutionRuntimeView `json:"runtimes"`
}

type EvalEnforcement struct {
	Memory                string `json:"memory"`
	CPU                   string `json:"cpu"`
	Disk                  string `json:"disk"`
	MemoryLimitBytes      int64  `json:"memoryLimitBytes,omitempty"`
	MemoryRuntimeCapBytes int64  `json:"memoryRuntimeCapBytes,omitempty"`
	MemoryPollMS          int64  `json:"memoryPollMs,omitempty"`
}

type EvalKernelView struct {
	KernelID        string          `json:"kernelId"`
	RuntimeID       string          `json:"runtimeId"`
	Language        string          `json:"language"`
	State           string          `json:"state"`
	Alive           bool            `json:"alive"`
	Generation      string          `json:"generation"`
	ActiveRequestID string          `json:"activeRequestId,omitempty"`
	CreatedAt       string          `json:"createdAt"`
	UpdatedAt       string          `json:"updatedAt"`
	Enforcement     EvalEnforcement `json:"enforcement"`
}

type EvalKernelsListView struct {
	Kernels []EvalKernelView `json:"kernels"`
}

// EvalInput.Name is one relative file of at most 120 bytes as the runtime requires.
type EvalInput struct {
	EvalSessionID string `json:"evalSessionId"`
	ArtifactID    string `json:"artifactId"`
	Name          string `json:"name"`
}

type EvalDisplay struct {
	MIME       string `json:"mime"`
	Encoding   string `json:"encoding,omitempty"`
	Text       string `json:"text,omitempty"`
	ArtifactID string `json:"artifactId,omitempty"`
	Size       int64  `json:"size,omitempty"`
	Omitted    bool   `json:"omitted,omitempty"`
}

type EvalArtifactView struct {
	ArtifactID    string `json:"artifactId"`
	EvalSessionID string `json:"evalSessionId"`
	CellID        string `json:"cellId,omitempty"`
	RuntimeID     string `json:"runtimeId"`
	Name          string `json:"name,omitempty"`
	MIME          string `json:"mime"`
	SHA256        string `json:"sha256"`
	Size          int64  `json:"size"`
	CreatedAt     string `json:"createdAt"`
}

type EvalUsage struct {
	WallMS          int64 `json:"wallMs"`
	CPUMS           int64 `json:"cpuMs"`
	MemoryPeakBytes int64 `json:"memoryPeakBytes"`
	OutputBytes     int64 `json:"outputBytes"`
	ArtifactBytes   int64 `json:"artifactBytes"`
	Callbacks       int   `json:"callbacks"`
	ToolCalls       int   `json:"toolCalls"`
	Depth           int   `json:"depth"`
	OutputTruncated bool  `json:"outputTruncated"`
}

type EvalKernelExecuteResult struct {
	RequestID       string             `json:"requestId"`
	KernelID        string             `json:"kernelId"`
	CellID          string             `json:"cellId,omitempty"`
	RuntimeID       string             `json:"runtimeId"`
	Language        string             `json:"language"`
	Status          string             `json:"status"`
	StateStatus     string             `json:"stateStatus"`
	Lost            bool               `json:"lost"`
	Generation      string             `json:"generation"`
	ExitCode        int                `json:"exitCode"`
	PartialEffects  bool               `json:"partialEffects"`
	Limit           string             `json:"limit,omitempty"`
	Enforcement     string             `json:"enforcement,omitempty"`
	OutputTruncated bool               `json:"outputTruncated"`
	Stdout          string             `json:"stdout,omitempty"`
	Stderr          string             `json:"stderr,omitempty"`
	Error           string             `json:"error,omitempty"`
	Traceback       string             `json:"traceback,omitempty"`
	Displays        []EvalDisplay      `json:"displays"`
	Artifacts       []EvalArtifactView `json:"artifacts"`
	Usage           EvalUsage          `json:"usage"`
	Omitted         bool               `json:"omitted,omitempty"`
}

type EvalInspectEntry struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

type EvalKernelInspectView struct {
	KernelID    string             `json:"kernelId"`
	RuntimeID   string             `json:"runtimeId"`
	Language    string             `json:"language"`
	Alive       bool               `json:"alive"`
	Generation  string             `json:"generation"`
	Enforcement EvalEnforcement    `json:"enforcement"`
	Entries     []EvalInspectEntry `json:"entries"`
	Total       int                `json:"total"`
	Truncated   bool               `json:"truncated"`
}

type EvalKernelInterruptOutcome struct {
	Status          string `json:"status"`
	RequestID       string `json:"requestId"`
	Generation      string `json:"generation,omitempty"`
	ResultStatus    string `json:"resultStatus,omitempty"`
	StateStatus     string `json:"stateStatus,omitempty"`
	ActiveRequestID string `json:"activeRequestId,omitempty"`
}

type EvalKernelRestartResult struct {
	Kernel             EvalKernelView `json:"kernel"`
	WorkspacePreserved bool           `json:"workspacePreserved"`
}

type EvalKernelLifecycleResult struct {
	KernelID         string          `json:"kernelId"`
	Action           KernelAction    `json:"action"`
	Kernel           *EvalKernelView `json:"kernel,omitempty"`
	WorkspaceCleared bool            `json:"workspaceCleared"`
	Closed           bool            `json:"closed"`
}
