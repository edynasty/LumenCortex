package host

import (
	"encoding/json"
	"strings"

	"github.com/edynasty/LumenCortex/hostapi"
)

// validateP4WP3 performs only bounded, in-memory checks. decode rejects unknown,
// duplicate, missing and null fields recursively, including nested inputs/cells.
func validateP4WP3(method string, raw json.RawMessage) (hostapi.Scope, string, error) {
	var empty hostapi.Scope
	var req any
	switch method {
	case hostapi.MethodNotebooksRuntimes:
		req = &hostapi.NotebooksRuntimesRequest{}
	case hostapi.MethodNotebooksList:
		req = &hostapi.NotebooksListRequest{}
	case hostapi.MethodNotebooksGet:
		req = &hostapi.NotebooksGetRequest{}
	case hostapi.MethodNotebooksCreate:
		req = &hostapi.NotebooksCreateRequest{}
	case hostapi.MethodNotebooksDelete:
		req = &hostapi.NotebooksDeleteRequest{}
	case hostapi.MethodNotebooksImport:
		req = &hostapi.NotebooksImportRequest{}
	case hostapi.MethodNotebooksExport:
		req = &hostapi.NotebooksExportRequest{}
	case hostapi.MethodNotebooksCellAdd:
		req = &hostapi.NotebooksCellAddRequest{}
	case hostapi.MethodNotebooksCellUpdate:
		req = &hostapi.NotebooksCellUpdateRequest{}
	case hostapi.MethodNotebooksCellDelete:
		req = &hostapi.NotebooksCellDeleteRequest{}
	case hostapi.MethodNotebooksCellMove:
		req = &hostapi.NotebooksCellMoveRequest{}
	case hostapi.MethodNotebooksCellRun:
		req = &hostapi.NotebooksCellRunRequest{}
	case hostapi.MethodNotebooksRun:
		req = &hostapi.NotebooksRunRequest{}
	case hostapi.MethodNotebooksInterrupt:
		req = &hostapi.NotebooksInterruptRequest{}
	case hostapi.MethodNotebooksKernels:
		req = &hostapi.NotebooksKernelsRequest{}
	case hostapi.MethodNotebooksRuns:
		req = &hostapi.NotebooksRunsRequest{}
	case hostapi.MethodNotebooksResources:
		req = &hostapi.NotebooksResourcesRequest{}
	case hostapi.MethodNotebooksKernelControl:
		req = &hostapi.NotebooksKernelControlRequest{}
	case hostapi.MethodNotebooksArtifactLive:
		req = &hostapi.NotebooksArtifactLiveRequest{}
	case hostapi.MethodNotebooksArtifactStored:
		req = &hostapi.NotebooksArtifactStoredRequest{}
	case hostapi.MethodEvalConfig:
		req = &hostapi.EvalConfigRequest{}
	case hostapi.MethodEvalKernelsList:
		req = &hostapi.EvalKernelsListRequest{}
	case hostapi.MethodEvalKernelCreate:
		req = &hostapi.EvalKernelCreateRequest{}
	case hostapi.MethodEvalKernelExecute:
		req = &hostapi.EvalKernelExecuteRequest{}
	case hostapi.MethodEvalKernelInspect:
		req = &hostapi.EvalKernelInspectRequest{}
	case hostapi.MethodEvalKernelInterrupt:
		req = &hostapi.EvalKernelInterruptRequest{}
	case hostapi.MethodEvalKernelRestart:
		req = &hostapi.EvalKernelRestartRequest{}
	case hostapi.MethodEvalKernelLifecycle:
		req = &hostapi.EvalKernelLifecycleRequest{}
	case hostapi.MethodProcessesCensus:
		req = &hostapi.ProcessesCensusRequest{}
	default:
		return empty, "", hostapi.NewError(hostapi.CodeNotSupported, "")
	}
	if err := decode(raw, req); err != nil {
		return empty, "", err
	}
	bad := func() (hostapi.Scope, string, error) { return empty, "", p3Invalid() }
	// Distinguish omitted options from empty identities without accepting any
	// fields outside the concrete request selected above.
	var base struct {
		Scope              *hostapi.Scope `json:"scope"`
		Attachment         *string        `json:"attachmentId"`
		ExpectedGeneration *string        `json:"expectedGeneration"`
		CellID             *string        `json:"cellId"`
		Cell               *struct {
			ID *string `json:"cellId"`
		} `json:"cell"`
	}
	if json.Unmarshal(raw, &base) != nil ||
		base.ExpectedGeneration != nil && *base.ExpectedGeneration == "" ||
		base.CellID != nil && *base.CellID == "" ||
		base.Cell != nil && base.Cell.ID != nil && *base.Cell.ID == "" {
		return bad()
	}
	switch {
	case strings.HasPrefix(method, "notebooks."):
		if !validP4NotebookRequest(req) {
			return bad()
		}
	case strings.HasPrefix(method, "eval."):
		if !validP4EvalRequest(req) {
			return bad()
		}
	}
	if method == hostapi.MethodEvalConfig && base.Scope == nil && base.Attachment == nil {
		return empty, "", nil
	}
	if base.Scope == nil || base.Attachment == nil || !hostapi.ValidP4ID(*base.Attachment) || !hostapi.ValidP4ID(base.Scope.WorkspaceID) {
		return bad()
	}
	if method == hostapi.MethodNotebooksRuntimes || method == hostapi.MethodEvalConfig {
		if base.Scope.SessionID != "" {
			return bad()
		}
	} else if !p3ID.MatchString(base.Scope.SessionID) {
		return bad()
	}
	return *base.Scope, *base.Attachment, nil
}
