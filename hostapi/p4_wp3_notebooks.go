package hostapi

// Host API 1.6 WP3 (CORE-P4-SubWP3): execution notebooks, eval kernels and process census DTOs.
// Lifecycle contract: generation strings are exact decimal generations; Eval interrupts pin
// both request and generation. Replayed commands return their durable, content-free disposition.

type KernelAction string

const (
	KernelActionReset KernelAction = "reset"
	KernelActionClose KernelAction = "close"
)

type ExecutionRuntimeView struct {
	RuntimeID      string `json:"runtimeId"`
	Language       string `json:"language"`
	Version        string `json:"version"`
	RuntimeVersion string `json:"runtimeVersion,omitempty"`
}

type NotebookRuntimesView struct {
	Runtimes []ExecutionRuntimeView `json:"runtimes"`
}

type NotebookInfo struct {
	NotebookID string `json:"notebookId"`
	SessionID  string `json:"sessionId"`
	Title      string `json:"title"`
	Version    int64  `json:"version"`
	Bytes      int    `json:"bytes"`
	UpdatedAt  string `json:"updatedAt"`
	UpdatedBy  string `json:"updatedBy"`
}

type NotebooksListView struct {
	Notebooks []NotebookInfo `json:"notebooks"`
}

type NotebookCellInput struct {
	CellID   string `json:"cellId,omitempty"`
	CellType string `json:"cellType"`
	Source   string `json:"source"`
	Language string `json:"language,omitempty"`
}

type NotebookOutputRef struct {
	ArtifactID    string `json:"artifactId"`
	EvalSessionID string `json:"evalSessionId,omitempty"`
	MIME          string `json:"mime"`
	Size          int64  `json:"size"`
	SHA256        string `json:"sha256"`
	NotDurable    bool   `json:"notDurable"`
}

type NotebookCellView struct {
	CellID         string              `json:"cellId"`
	CellType       string              `json:"cellType"`
	Source         string              `json:"source"`
	Language       string              `json:"language,omitempty"`
	ExecutionCount *int                `json:"executionCount,omitempty"`
	Status         string              `json:"status,omitempty"`
	KernelID       string              `json:"kernelId,omitempty"`
	Generation     string              `json:"generation,omitempty"`
	RequestID      string              `json:"requestId,omitempty"`
	StateStatus    string              `json:"stateStatus,omitempty"`
	PartialEffects bool                `json:"partialEffects,omitempty"`
	Truncated      bool                `json:"truncated,omitempty"`
	Outputs        []NotebookOutputRef `json:"outputs"`
}

// NotebookView.Document is the canonical ipynb text (only notebooks.get); Omitted means the
// content was not persisted and must be refetched by ID on receipt replay. Generation values are
// canonical decimal strings identifying the exact kernel/notebook generation.
type NotebookView struct {
	NotebookID      string             `json:"notebookId"`
	SessionID       string             `json:"sessionId"`
	Title           string             `json:"title,omitempty"`
	Version         int64              `json:"version"`
	UpdatedAt       string             `json:"updatedAt"`
	UpdatedBy       string             `json:"updatedBy"`
	DefaultLanguage string             `json:"defaultLanguage,omitempty"`
	Cells           []NotebookCellView `json:"cells,omitempty"`
	Document        string             `json:"document,omitempty"`
	Omitted         bool               `json:"omitted,omitempty"`
}

type NotebookDeleteResult struct {
	NotebookID string `json:"notebookId"`
	Deleted    bool   `json:"deleted"`
}

type NotebookExportView struct {
	Filename string `json:"filename"`
	Data     string `json:"data"`
}

type NotebookCellOutcome struct {
	CellID         string `json:"cellId"`
	Language       string `json:"language,omitempty"`
	RuntimeID      string `json:"runtimeId,omitempty"`
	KernelID       string `json:"kernelId,omitempty"`
	RequestID      string `json:"requestId,omitempty"`
	Generation     string `json:"generation,omitempty"`
	Status         string `json:"status"`
	PartialEffects bool   `json:"partialEffects"`
}

type NotebookRunResult struct {
	Notebook NotebookView          `json:"notebook"`
	Cells    []NotebookCellOutcome `json:"cells"`
	Partial  bool                  `json:"partial"`
	Replay   bool                  `json:"replay"`
}

type NotebookInterruptResult struct {
	NotebookID   string `json:"notebookId"`
	Status       string `json:"status"`
	RequestID    string `json:"requestId,omitempty"`
	Generation   string `json:"generation,omitempty"`
	ResultStatus string `json:"resultStatus,omitempty"`
}

type NotebookKernelView struct {
	KernelID   string `json:"kernelId"`
	RuntimeID  string `json:"runtimeId"`
	Language   string `json:"language"`
	State      string `json:"state"`
	Generation string `json:"generation"`
	Alive      bool   `json:"alive"`
	CreatedAt  string `json:"createdAt"`
}

type NotebooksKernelsView struct {
	Kernels []NotebookKernelView `json:"kernels"`
}

type NotebookRunView struct {
	NotebookID string `json:"notebookId"`
	CellID     string `json:"cellId,omitempty"`
	Replay     bool   `json:"replay"`
	StartedAt  string `json:"startedAt"`
}

type NotebooksRunsView struct {
	Runs []NotebookRunView `json:"runs"`
}

type NotebookResourceView struct {
	KernelID        string               `json:"kernelId"`
	RuntimeID       string               `json:"runtimeId"`
	Language        string               `json:"language"`
	State           string               `json:"state"`
	Alive           bool                 `json:"alive"`
	Generation      string               `json:"generation"`
	ActiveRequestID string               `json:"activeRequestId,omitempty"`
	Enforcement     EvalEnforcement      `json:"enforcement"`
	Results         []EvalResourceResult `json:"results"`
}

type EvalResourceResult struct {
	RequestID   string             `json:"requestId"`
	CellID      string             `json:"cellId,omitempty"`
	Status      string             `json:"status"`
	StateStatus string             `json:"stateStatus"`
	Generation  string             `json:"generation"`
	Usage       EvalUsage          `json:"usage"`
	Artifacts   []EvalArtifactView `json:"artifacts"`
}

type NotebooksResourcesView struct {
	Runtimes []ExecutionRuntimeView `json:"runtimes"`
	Kernels  []NotebookResourceView `json:"kernels"`
}

type NotebookKernelControlResult struct {
	Language string       `json:"language"`
	Action   KernelAction `json:"action"`
	Applied  bool         `json:"applied"`
}

type NotebookArtifactView struct {
	ArtifactID    string `json:"artifactId"`
	SessionID     string `json:"sessionId"`
	EvalSessionID string `json:"evalSessionId,omitempty"`
	CellID        string `json:"cellId"`
	MIME          string `json:"mime"`
	Size          int64  `json:"size"`
	SHA256        string `json:"sha256"`
	CreatedAt     string `json:"createdAt"`
	DataBase64    string `json:"dataBase64"`
}

type ProcessOwner struct {
	SessionID string `json:"sessionId"`
	RunID     string `json:"runId,omitempty"`
	Component string `json:"component,omitempty"`
	ObjectID  string `json:"objectId,omitempty"`
}

type ProcessView struct {
	Owner                 ProcessOwner `json:"owner"`
	PID                   int          `json:"pid"`
	TreePIDs              []int        `json:"treePids"`
	State                 string       `json:"state"`
	StartedAt             string       `json:"startedAt,omitempty"`
	CPUMS                 int64        `json:"cpuMs"`
	RSSBytes              int64        `json:"rssBytes"`
	MemoryPeakBytes       int64        `json:"memoryPeakBytes"`
	MemoryEnforcement     string       `json:"memoryEnforcement"`
	CPUEnforcement        string       `json:"cpuEnforcement"`
	DiskEnforcement       string       `json:"diskEnforcement"`
	MemoryLimitBytes      int64        `json:"memoryLimitBytes"`
	MemoryRuntimeCapBytes int64        `json:"memoryRuntimeCapBytes"`
	MemoryPollMS          int64        `json:"memoryPollMs"`
}

// ProcessesCensusView is the census of supervised child processes for this authorized
// session only; it is never proof of daemon drain.
type ProcessesCensusView struct {
	Processes []ProcessView `json:"processes"`
}
