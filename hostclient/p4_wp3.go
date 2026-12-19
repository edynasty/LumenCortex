package hostclient

import (
	"context"

	"github.com/edynasty/LumenCortex/hostapi"
)

// Host API 1.6 WP3 typed wrappers. Queries and commands follow the exact WP2 admission rules:
// the SDK never mints command identities, and workspace scoping follows the locked-spec row.

func (c *Client) NotebooksRuntimes(ctx context.Context, req hostapi.NotebooksRuntimesRequest) (hostapi.NotebookRuntimesView, error) {
	return queryV16[hostapi.NotebookRuntimesView](ctx, c, hostapi.MethodNotebooksRuntimes, req, false, true)
}

func (c *Client) NotebooksList(ctx context.Context, req hostapi.NotebooksListRequest) (hostapi.NotebooksListView, error) {
	return queryV16[hostapi.NotebooksListView](ctx, c, hostapi.MethodNotebooksList, req, true, true)
}

func (c *Client) NotebooksGet(ctx context.Context, req hostapi.NotebooksGetRequest) (hostapi.NotebookView, error) {
	return queryV16[hostapi.NotebookView](ctx, c, hostapi.MethodNotebooksGet, req, true, true)
}

func (c *Client) NotebooksCreate(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.NotebooksCreateRequest) (hostapi.NotebookView, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.NotebookView](ctx, c, hostapi.MethodNotebooksCreate, ref, req, true, true)
}

func (c *Client) NotebooksDelete(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.NotebooksDeleteRequest) (hostapi.NotebookDeleteResult, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.NotebookDeleteResult](ctx, c, hostapi.MethodNotebooksDelete, ref, req, true, true)
}

func (c *Client) NotebooksImport(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.NotebooksImportRequest) (hostapi.NotebookView, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.NotebookView](ctx, c, hostapi.MethodNotebooksImport, ref, req, true, true)
}

func (c *Client) NotebooksExport(ctx context.Context, req hostapi.NotebooksExportRequest) (hostapi.NotebookExportView, error) {
	return queryV16[hostapi.NotebookExportView](ctx, c, hostapi.MethodNotebooksExport, req, true, true)
}

func (c *Client) NotebooksCellAdd(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.NotebooksCellAddRequest) (hostapi.NotebookView, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.NotebookView](ctx, c, hostapi.MethodNotebooksCellAdd, ref, req, true, true)
}

func (c *Client) NotebooksCellUpdate(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.NotebooksCellUpdateRequest) (hostapi.NotebookView, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.NotebookView](ctx, c, hostapi.MethodNotebooksCellUpdate, ref, req, true, true)
}

func (c *Client) NotebooksCellDelete(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.NotebooksCellDeleteRequest) (hostapi.NotebookView, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.NotebookView](ctx, c, hostapi.MethodNotebooksCellDelete, ref, req, true, true)
}

func (c *Client) NotebooksCellMove(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.NotebooksCellMoveRequest) (hostapi.NotebookView, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.NotebookView](ctx, c, hostapi.MethodNotebooksCellMove, ref, req, true, true)
}

func (c *Client) NotebooksCellRun(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.NotebooksCellRunRequest) (hostapi.NotebookRunResult, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.NotebookRunResult](ctx, c, hostapi.MethodNotebooksCellRun, ref, req, true, true)
}

func (c *Client) NotebooksRun(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.NotebooksRunRequest) (hostapi.NotebookRunResult, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.NotebookRunResult](ctx, c, hostapi.MethodNotebooksRun, ref, req, true, true)
}

func (c *Client) NotebooksInterrupt(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.NotebooksInterruptRequest) (hostapi.NotebookInterruptResult, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.NotebookInterruptResult](ctx, c, hostapi.MethodNotebooksInterrupt, ref, req, true, true)
}

func (c *Client) NotebooksKernels(ctx context.Context, req hostapi.NotebooksKernelsRequest) (hostapi.NotebooksKernelsView, error) {
	return queryV16[hostapi.NotebooksKernelsView](ctx, c, hostapi.MethodNotebooksKernels, req, true, true)
}

func (c *Client) NotebooksRuns(ctx context.Context, req hostapi.NotebooksRunsRequest) (hostapi.NotebooksRunsView, error) {
	return queryV16[hostapi.NotebooksRunsView](ctx, c, hostapi.MethodNotebooksRuns, req, true, true)
}

func (c *Client) NotebooksResources(ctx context.Context, req hostapi.NotebooksResourcesRequest) (hostapi.NotebooksResourcesView, error) {
	return queryV16[hostapi.NotebooksResourcesView](ctx, c, hostapi.MethodNotebooksResources, req, true, true)
}

func (c *Client) NotebooksKernelControl(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.NotebooksKernelControlRequest) (hostapi.NotebookKernelControlResult, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.NotebookKernelControlResult](ctx, c, hostapi.MethodNotebooksKernelControl, ref, req, true, true)
}

func (c *Client) NotebooksArtifactLive(ctx context.Context, req hostapi.NotebooksArtifactLiveRequest) (hostapi.NotebookArtifactView, error) {
	return queryV16[hostapi.NotebookArtifactView](ctx, c, hostapi.MethodNotebooksArtifactLive, req, true, true)
}

func (c *Client) NotebooksArtifactStored(ctx context.Context, req hostapi.NotebooksArtifactStoredRequest) (hostapi.NotebookArtifactView, error) {
	return queryV16[hostapi.NotebookArtifactView](ctx, c, hostapi.MethodNotebooksArtifactStored, req, true, true)
}

func (c *Client) EvalConfig(ctx context.Context, req hostapi.EvalConfigRequest) (hostapi.EvalConfigView, error) {
	return queryV16[hostapi.EvalConfigView](ctx, c, hostapi.MethodEvalConfig, req, false, req.Scope != nil && req.Scope.WorkspaceID != "")
}

func (c *Client) EvalKernelsList(ctx context.Context, req hostapi.EvalKernelsListRequest) (hostapi.EvalKernelsListView, error) {
	return queryV16[hostapi.EvalKernelsListView](ctx, c, hostapi.MethodEvalKernelsList, req, true, true)
}

func (c *Client) EvalKernelCreate(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.EvalKernelCreateRequest) (hostapi.EvalKernelView, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.EvalKernelView](ctx, c, hostapi.MethodEvalKernelCreate, ref, req, true, true)
}

func (c *Client) EvalKernelExecute(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.EvalKernelExecuteRequest) (hostapi.EvalKernelExecuteResult, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.EvalKernelExecuteResult](ctx, c, hostapi.MethodEvalKernelExecute, ref, req, true, true)
}

func (c *Client) EvalKernelInspect(ctx context.Context, req hostapi.EvalKernelInspectRequest) (hostapi.EvalKernelInspectView, error) {
	return queryV16[hostapi.EvalKernelInspectView](ctx, c, hostapi.MethodEvalKernelInspect, req, true, true)
}

func (c *Client) EvalKernelInterrupt(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.EvalKernelInterruptRequest) (hostapi.EvalKernelInterruptOutcome, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.EvalKernelInterruptOutcome](ctx, c, hostapi.MethodEvalKernelInterrupt, ref, req, true, true)
}

func (c *Client) EvalKernelRestart(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.EvalKernelRestartRequest) (hostapi.EvalKernelRestartResult, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.EvalKernelRestartResult](ctx, c, hostapi.MethodEvalKernelRestart, ref, req, true, true)
}

func (c *Client) EvalKernelLifecycle(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.EvalKernelLifecycleRequest) (hostapi.EvalKernelLifecycleResult, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.EvalKernelLifecycleResult](ctx, c, hostapi.MethodEvalKernelLifecycle, ref, req, true, true)
}

func (c *Client) ProcessesCensus(ctx context.Context, req hostapi.ProcessesCensusRequest) (hostapi.ProcessesCensusView, error) {
	return queryV16[hostapi.ProcessesCensusView](ctx, c, hostapi.MethodProcessesCensus, req, true, true)
}
