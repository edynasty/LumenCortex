package hostapi

// Host API 1.6 WP3 (CORE-P4-SubWP3): execution notebooks, session eval kernels and process census.
// All 29 methods are daemon-only and additive; the seven capabilities are explicit.

const (
	CapNotebooksRead       = "notebooks.read.v1"
	CapNotebooksWrite      = "notebooks.write.v1"
	CapNotebooksExecute    = "notebooks.execute.v1"
	CapEvalRead            = "eval.read.v1"
	CapEvalManage          = "eval.manage.v1"
	CapEvalExecute         = "eval.execute.v1"
	CapProcessesCensusRead = "processes.census.read.v1"
)

const (
	MethodNotebooksRuntimes       = "notebooks.runtimes"
	MethodNotebooksList           = "notebooks.list"
	MethodNotebooksGet            = "notebooks.get"
	MethodNotebooksCreate         = "notebooks.create"
	MethodNotebooksDelete         = "notebooks.delete"
	MethodNotebooksImport         = "notebooks.import"
	MethodNotebooksExport         = "notebooks.export"
	MethodNotebooksCellAdd        = "notebooks.cell.add"
	MethodNotebooksCellUpdate     = "notebooks.cell.update"
	MethodNotebooksCellDelete     = "notebooks.cell.delete"
	MethodNotebooksCellMove       = "notebooks.cell.move"
	MethodNotebooksCellRun        = "notebooks.cell.run"
	MethodNotebooksRun            = "notebooks.run"
	MethodNotebooksInterrupt      = "notebooks.interrupt"
	MethodNotebooksKernels        = "notebooks.kernels"
	MethodNotebooksRuns           = "notebooks.runs"
	MethodNotebooksResources      = "notebooks.resources"
	MethodNotebooksKernelControl  = "notebooks.kernel.control"
	MethodNotebooksArtifactLive   = "notebooks.artifact.live"
	MethodNotebooksArtifactStored = "notebooks.artifact.stored"
	MethodEvalConfig              = "eval.config"
	MethodEvalKernelsList         = "eval.kernels.list"
	MethodEvalKernelCreate        = "eval.kernel.create"
	MethodEvalKernelExecute       = "eval.kernel.execute"
	MethodEvalKernelInspect       = "eval.kernel.inspect"
	MethodEvalKernelInterrupt     = "eval.kernel.interrupt"
	MethodEvalKernelRestart       = "eval.kernel.restart"
	MethodEvalKernelLifecycle     = "eval.kernel.lifecycle"
	MethodProcessesCensus         = "processes.census"
)

var v16WP3Catalog = []Method{
	{MethodNotebooksRuntimes, KindQuery, CapNotebooksRead, "NotebooksRuntimesRequest", "NotebookRuntimesView", true, "1.6"},
	{MethodNotebooksList, KindQuery, CapNotebooksRead, "NotebooksListRequest", "NotebooksListView", true, "1.6"},
	{MethodNotebooksGet, KindQuery, CapNotebooksRead, "NotebooksGetRequest", "NotebookView", true, "1.6"},
	{MethodNotebooksCreate, KindCommand, CapNotebooksWrite, "NotebooksCreateRequest", "NotebookView", true, "1.6"},
	{MethodNotebooksDelete, KindCommand, CapNotebooksWrite, "NotebooksDeleteRequest", "NotebookDeleteResult", true, "1.6"},
	{MethodNotebooksImport, KindCommand, CapNotebooksWrite, "NotebooksImportRequest", "NotebookView", true, "1.6"},
	{MethodNotebooksExport, KindQuery, CapNotebooksRead, "NotebooksExportRequest", "NotebookExportView", true, "1.6"},
	{MethodNotebooksCellAdd, KindCommand, CapNotebooksWrite, "NotebooksCellAddRequest", "NotebookView", true, "1.6"},
	{MethodNotebooksCellUpdate, KindCommand, CapNotebooksWrite, "NotebooksCellUpdateRequest", "NotebookView", true, "1.6"},
	{MethodNotebooksCellDelete, KindCommand, CapNotebooksWrite, "NotebooksCellDeleteRequest", "NotebookView", true, "1.6"},
	{MethodNotebooksCellMove, KindCommand, CapNotebooksWrite, "NotebooksCellMoveRequest", "NotebookView", true, "1.6"},
	{MethodNotebooksCellRun, KindCommand, CapNotebooksExecute, "NotebooksCellRunRequest", "NotebookRunResult", true, "1.6"},
	{MethodNotebooksRun, KindCommand, CapNotebooksExecute, "NotebooksRunRequest", "NotebookRunResult", true, "1.6"},
	{MethodNotebooksInterrupt, KindCommand, CapNotebooksExecute, "NotebooksInterruptRequest", "NotebookInterruptResult", true, "1.6"},
	{MethodNotebooksKernels, KindQuery, CapNotebooksRead, "NotebooksKernelsRequest", "NotebooksKernelsView", true, "1.6"},
	{MethodNotebooksRuns, KindQuery, CapNotebooksRead, "NotebooksRunsRequest", "NotebooksRunsView", true, "1.6"},
	{MethodNotebooksResources, KindQuery, CapNotebooksRead, "NotebooksResourcesRequest", "NotebooksResourcesView", true, "1.6"},
	{MethodNotebooksKernelControl, KindCommand, CapNotebooksExecute, "NotebooksKernelControlRequest", "NotebookKernelControlResult", true, "1.6"},
	{MethodNotebooksArtifactLive, KindQuery, CapNotebooksRead, "NotebooksArtifactLiveRequest", "NotebookArtifactView", true, "1.6"},
	{MethodNotebooksArtifactStored, KindQuery, CapNotebooksRead, "NotebooksArtifactStoredRequest", "NotebookArtifactView", true, "1.6"},
	{MethodEvalConfig, KindQuery, CapEvalRead, "EvalConfigRequest", "EvalConfigView", true, "1.6"},
	{MethodEvalKernelsList, KindQuery, CapEvalRead, "EvalKernelsListRequest", "EvalKernelsListView", true, "1.6"},
	{MethodEvalKernelCreate, KindCommand, CapEvalManage, "EvalKernelCreateRequest", "EvalKernelView", true, "1.6"},
	{MethodEvalKernelExecute, KindCommand, CapEvalExecute, "EvalKernelExecuteRequest", "EvalKernelExecuteResult", true, "1.6"},
	{MethodEvalKernelInspect, KindQuery, CapEvalRead, "EvalKernelInspectRequest", "EvalKernelInspectView", true, "1.6"},
	{MethodEvalKernelInterrupt, KindCommand, CapEvalManage, "EvalKernelInterruptRequest", "EvalKernelInterruptOutcome", true, "1.6"},
	{MethodEvalKernelRestart, KindCommand, CapEvalManage, "EvalKernelRestartRequest", "EvalKernelRestartResult", true, "1.6"},
	{MethodEvalKernelLifecycle, KindCommand, CapEvalManage, "EvalKernelLifecycleRequest", "EvalKernelLifecycleResult", true, "1.6"},
	{MethodProcessesCensus, KindQuery, CapProcessesCensusRead, "ProcessesCensusRequest", "ProcessesCensusView", true, "1.6"},
}

func IsV16WP3Method(method string) bool {
	for _, m := range v16WP3Catalog {
		if m.Name == method {
			return true
		}
	}
	return false
}

type NotebooksRuntimesRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
}

type NotebooksListRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
}

type NotebooksGetRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	NotebookID   string `json:"notebookId"`
}

type NotebooksCreateRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	Title        string `json:"title"`
	Language     string `json:"language,omitempty"`
}

type NotebooksDeleteRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	NotebookID   string `json:"notebookId"`
}

type NotebooksImportRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	Title        string `json:"title"`
	Data         string `json:"data"`
}

type NotebooksExportRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	NotebookID   string `json:"notebookId"`
}

type NotebooksCellAddRequest struct {
	Scope           Scope             `json:"scope"`
	AttachmentID    string            `json:"attachmentId"`
	NotebookID      string            `json:"notebookId"`
	ExpectedVersion int64             `json:"expectedVersion"`
	Cell            NotebookCellInput `json:"cell"`
	Index           int               `json:"index"`
}

type NotebooksCellUpdateRequest struct {
	Scope           Scope             `json:"scope"`
	AttachmentID    string            `json:"attachmentId"`
	NotebookID      string            `json:"notebookId"`
	ExpectedVersion int64             `json:"expectedVersion"`
	Cell            NotebookCellInput `json:"cell"`
}

type NotebooksCellDeleteRequest struct {
	Scope           Scope  `json:"scope"`
	AttachmentID    string `json:"attachmentId"`
	NotebookID      string `json:"notebookId"`
	ExpectedVersion int64  `json:"expectedVersion"`
	CellID          string `json:"cellId"`
}

type NotebooksCellMoveRequest struct {
	Scope           Scope  `json:"scope"`
	AttachmentID    string `json:"attachmentId"`
	NotebookID      string `json:"notebookId"`
	ExpectedVersion int64  `json:"expectedVersion"`
	CellID          string `json:"cellId"`
	Index           int    `json:"index"`
}

type NotebooksCellRunRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	NotebookID   string `json:"notebookId"`
	CellID       string `json:"cellId"`
}

type NotebooksRunRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	NotebookID   string `json:"notebookId"`
	Replay       bool   `json:"replay"`
}

type NotebooksInterruptRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	NotebookID   string `json:"notebookId"`
}

type NotebooksKernelsRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
}

type NotebooksRunsRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
}

type NotebooksResourcesRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
}

type NotebooksKernelControlRequest struct {
	Scope        Scope        `json:"scope"`
	AttachmentID string       `json:"attachmentId"`
	Language     string       `json:"language"`
	Action       KernelAction `json:"action"`
}

type NotebooksArtifactLiveRequest struct {
	Scope         Scope  `json:"scope"`
	AttachmentID  string `json:"attachmentId"`
	EvalSessionID string `json:"evalSessionId"`
	ArtifactID    string `json:"artifactId"`
}

type NotebooksArtifactStoredRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	ArtifactID   string `json:"artifactId"`
}

type EvalConfigRequest struct {
	Scope        *Scope `json:"scope,omitempty"`
	AttachmentID string `json:"attachmentId,omitempty"`
}

type EvalKernelsListRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
}

type EvalKernelCreateRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	RuntimeID    string `json:"runtimeId"`
}

type EvalKernelExecuteRequest struct {
	Scope              Scope       `json:"scope"`
	AttachmentID       string      `json:"attachmentId"`
	KernelID           string      `json:"kernelId"`
	Code               string      `json:"code"`
	CellID             string      `json:"cellId,omitempty"`
	Inputs             []EvalInput `json:"inputs,omitempty"`
	ExpectedGeneration string      `json:"expectedGeneration,omitempty"`
}

type EvalKernelInspectRequest struct {
	Scope        Scope    `json:"scope"`
	AttachmentID string   `json:"attachmentId"`
	KernelID     string   `json:"kernelId"`
	Names        []string `json:"names,omitempty"`
	Limit        int      `json:"limit,omitempty"`
}

type EvalKernelInterruptRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	KernelID     string `json:"kernelId"`
	RequestID    string `json:"requestId"`
	Generation   string `json:"generation"`
}

type EvalKernelRestartRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	KernelID     string `json:"kernelId"`
}

type EvalKernelLifecycleRequest struct {
	Scope        Scope        `json:"scope"`
	AttachmentID string       `json:"attachmentId"`
	KernelID     string       `json:"kernelId"`
	Action       KernelAction `json:"action"`
}

type ProcessesCensusRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
}
