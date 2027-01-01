package hostapi

import "sort"

// Method names of the v1 catalog.
const (
	MethodHandshake         = "host.handshake"
	MethodDescribeWorkspace = "workspace.describe"
	MethodCreateSession     = "session.create"
	MethodListSessions      = "session.list"
	MethodGetSession        = "session.get"
	MethodSessionMessages   = "session.messages"
	MethodUpdateSessionUI   = "session.updateUi"
	MethodDeleteSession     = "session.delete"
	MethodStartExecution    = "execution.start"
	MethodCancelExecution   = "execution.cancel"
	MethodGetExecution      = "execution.get"
	MethodCommandReceipt    = "execution.receipt"
	MethodListJobs          = "jobs.list"
	MethodGetJob            = "jobs.get"
	MethodJobOutput         = "jobs.output"
	MethodCancelJob         = "jobs.cancel"
	MethodTaskState         = "task.state.get"
	MethodQueryEvents       = "events.query"
	MethodSubscribeEvents   = "events.subscribe"
	MethodToolCapabilities  = "tools.capabilities"
	MethodReadFile          = "files.read"
	MethodCheckApproval     = "checks.get"
	MethodApproveChecks     = "checks.approve"
	MethodPlugins           = "plugins.list"
	MethodSubagentTree      = "subagents.tree"
)

// Capability names. A capability groups methods for discovery and grants.
const (
	CapHandshake        = "host.handshake.v1"
	CapWorkspace        = "workspace.describe.v1"
	CapSessionsRead     = "sessions.read.v1"
	CapSessionsWrite    = "sessions.write.v1"
	CapSessionsDelete   = "sessions.delete.v1"
	CapExecutionStart   = "execution.start.v1"
	CapExecutionCancel  = "execution.cancel.v1"
	CapExecutionRead    = "execution.read.v1"
	CapReceiptsProcess  = "commands.receipts.process.v1"
	CapJobsRead         = "jobs.read.v1"
	CapJobsCancel       = "jobs.cancel.v1"
	CapTaskStateRead    = "tasks.state.read.v1"
	CapEventsQuery      = "events.session.query.v1"
	CapEventsSubscribe  = "events.session.subscribe.v1"
	CapToolCapabilities = "tools.capabilities.v1"
	CapFilesRead        = "files.read.v1"
	CapChecksRead       = "checks.approval.read.v1"
	CapChecksApprove    = "checks.approval.write.v1"
	CapPluginsCatalog   = "plugins.catalog.v1"
	CapSubagentsRead    = "agents.subagents.read.v1"

	// Capabilities introduced as unsupported placeholders in 1.0. Older handshakes retain their reasons.
	CapReceiptsDurable    = "commands.receipts.durable.v1"
	CapDaemonDetach       = "daemon.detach.v1"
	CapTaskStateEdit      = "tasks.state.edit.v1"
	CapFilesWriteCAS      = "files.write.cas.v1"
	CapRecoveryChild      = "recovery.native-child.v1"
	CapTerminalAttach     = "terminal.attach.v1"
	CapDebugDAP           = "debug.dap.v1"
	CapLSP                = "lsp.v1"
	CapPluginsManage      = "plugins.manage.v1"
	CapPluginsDeclarative = "plugins.declarative.v1"
	CapConfiguration      = "configuration.v1"
	CapCognitive          = "cognitive.v1"
)

// MethodKind classifies a method.
type MethodKind string

const (
	KindQuery   MethodKind = "query"
	KindCommand MethodKind = "command"
	KindStream  MethodKind = "stream"
)

// Method describes one catalog entry. Request and Response name the DTO types of this package.
// Idempotent commands carry a CommandID; the others must not be resent automatically after an
// unknown failure.
type Method struct {
	Name       string     `json:"name"`
	Kind       MethodKind `json:"kind"`
	Capability string     `json:"capability"`
	Request    string     `json:"request"`
	Response   string     `json:"response"`
	Idempotent bool       `json:"idempotent"`
	Since      string     `json:"since"`
}

// Host 1.5: projection grants are independent of lifecycle and recovery authority.
const (
	MethodSessionContextWindow         = "session.contextWindow"
	MethodSessionContextGraph          = "session.contextGraph"
	MethodVerificationGet              = "verification.get"
	MethodRecoveryChildPlan            = "recovery.child.plan"
	MethodRecoveryChildEffects         = "recovery.child.effects"
	MethodRecoveryChildInspections     = "recovery.child.inspections"
	MethodRecoveryChildInspection      = "recovery.child.inspection"
	MethodRecoveryChildReadObservation = "recovery.child.readObservation"
	MethodRecoveryChildDecision        = "recovery.child.decision"
	MethodRecoveryChildInspect         = "recovery.child.inspect"
	MethodRecoveryChildReview          = "recovery.child.review"
	MethodRecoveryChildReconcile       = "recovery.child.reconcile"
	MethodRecoveryChildAuthorize       = "recovery.child.authorize"
	MethodRecoveryChildRecover         = "recovery.child.recover"
	MethodSessionConfirmMembership     = "session.confirmMembership"

	CapSessionContextWindow      = "sessions.context.window.v1"
	CapSessionContextGraph       = "sessions.context.graph.v1"
	CapVerificationRead          = "verification.read.v1"
	CapRecoveryChildRead         = "recovery.native-child.read.v1"
	CapRecoveryChildInspect      = "recovery.native-child.inspect.v1"
	CapRecoveryChildReview       = "recovery.native-child.review.v1"
	CapRecoveryChildReconcile    = "recovery.native-child.reconcile.v1"
	CapRecoveryChildAuthorize    = "recovery.native-child.authorize.v1"
	CapRecoveryChildRecover      = "recovery.native-child.recover.v1"
	CapSessionsConfirmMembership = "sessions.membership.confirm.v1"
	CapSessionContextExperience  = "sessions.context.experience.v1"

	LegacyRecoveryChildReason = "HP-P3: recovery and reconciliation through the host"
)

var v15Catalog = []Method{
	{MethodSessionContextWindow, KindQuery, CapSessionContextWindow, "ContextWindowRequest", "ContextWindowView", true, "1.5"},
	{MethodSessionContextGraph, KindQuery, CapSessionContextGraph, "ContextGraphRequest", "ContextGraphView", true, "1.5"},
	{MethodVerificationGet, KindQuery, CapVerificationRead, "VerificationGetRequest", "VerificationView", true, "1.5"},
	{MethodRecoveryChildPlan, KindQuery, CapRecoveryChildRead, "RecoveryChildPlanRequest", "RecoveryChildPlanResult", true, "1.5"},
	{MethodRecoveryChildEffects, KindQuery, CapRecoveryChildRead, "RecoveryChildEffectsRequest", "RecoveryChildEffectsResult", true, "1.5"},
	{MethodRecoveryChildInspections, KindQuery, CapRecoveryChildRead, "RecoveryChildInspectionsRequest", "RecoveryChildInspectionsResult", true, "1.5"},
	{MethodRecoveryChildInspection, KindQuery, CapRecoveryChildRead, "RecoveryChildInspectionRequest", "RecoveryChildInspectionResult", true, "1.5"},
	{MethodRecoveryChildReadObservation, KindQuery, CapRecoveryChildRead, "RecoveryChildReadObservationRequest", "RecoveryChildReadObservationResult", true, "1.5"},
	{MethodRecoveryChildDecision, KindQuery, CapRecoveryChildRead, "RecoveryChildDecisionRequest", "RecoveryChildDecisionResult", true, "1.5"},
	{MethodRecoveryChildInspect, KindCommand, CapRecoveryChildInspect, "RecoveryChildInspectRequest", "RecoveryChildInspectResult", true, "1.5"},
	{MethodRecoveryChildReview, KindCommand, CapRecoveryChildReview, "RecoveryChildReviewRequest", "RecoveryChildReviewResult", true, "1.5"},
	{MethodRecoveryChildReconcile, KindCommand, CapRecoveryChildReconcile, "RecoveryChildReconcileRequest", "RecoveryChildReconcileResult", true, "1.5"},
	{MethodRecoveryChildAuthorize, KindCommand, CapRecoveryChildAuthorize, "RecoveryChildAuthorizeRequest", "RecoveryChildAuthorizeResult", true, "1.5"},
	{MethodRecoveryChildRecover, KindCommand, CapRecoveryChildRecover, "RecoveryChildRecoverRequest", "RecoveryChildRecoverResult", true, "1.5"},
	{MethodSessionConfirmMembership, KindQuery, CapSessionsConfirmMembership, "SessionMembershipConfirmRequest", "SessionMembershipConfirmResponse", true, "1.5"},
	{MethodWP8SubagentsTreeDetail, KindQuery, CapWP8SubagentsTreeDetail, "WP8SubagentsTreeDetailRequest", "WP8SubagentsTreeDetailResponse", true, "1.5"},
	{MethodWP8PluginsCatalogInspect, KindQuery, CapWP8PluginsCatalogInspect, "WP8PluginsCatalogInspectRequest", "WP8PluginsCatalogInspectResponse", true, "1.5"},
	{MethodWP8ReadScoped, KindQuery, CapWP8ReadScoped, "WP8ReadScopedRequest", "WP8ReadScopedResponse", true, "1.5"},
	{MethodWP8ChecksSessionDetail, KindQuery, CapWP8ChecksSessionDetail, "WP8ChecksSessionDetailRequest", "WP8ChecksSessionDetailResponse", true, "1.5"},
	{MethodWP8TaskContextView, KindQuery, CapWP8TaskContextView, "WP8TaskContextViewRequest", "WP8TaskContextViewResponse", true, "1.5"},
	{MethodWP8EventsHistorySearch, KindQuery, CapWP8EventsHistorySearch, "WP8EventsHistorySearchRequest", "WP8EventsHistorySearchResponse", true, "1.5"},
	{MethodWP8WorkspaceStorageHealth, KindQuery, CapWP8WorkspaceStorageHealth, "WP8WorkspaceStorageHealthRequest", "WP8WorkspaceStorageHealthResponse", true, "1.5"},
	{MethodWP8HubView, KindQuery, CapWP8HubView, "WP8HubViewRequest", "WP8HubViewResponse", true, "1.5"},
	{MethodWP8HubMessages, KindQuery, CapWP8HubMessages, "WP8HubMessagesRequest", "WP8HubMessagesResponse", true, "1.5"},
	{MethodWP8FilesInventory, KindQuery, CapWP8FilesInventory, "WP8FilesInventoryRequest", "WP8FilesInventoryResponse", true, "1.5"},
	{MethodWP8FilesRevision, KindQuery, CapWP8FilesRevision, "WP8FilesRevisionRequest", "WP8FilesRevisionResponse", true, "1.5"},
	{MethodWP8FilesEditDiff, KindQuery, CapWP8FilesEditDiff, "WP8FilesEditDiffRequest", "WP8FilesEditDiffResponse", true, "1.5"},
	{MethodWP8GitStatus, KindQuery, CapWP8GitStatus, "WP8GitStatusRequest", "WP8GitStatusResponse", true, "1.5"},
	{MethodWP8GitPatch, KindQuery, CapWP8GitPatch, "WP8GitPatchRequest", "WP8GitPatchResponse", true, "1.5"},
	{MethodWP8WorktreesInspect, KindQuery, CapWP8WorktreesInspect, "WP8WorktreesInspectRequest", "WP8WorktreesInspectResponse", true, "1.5"},
	{MethodWP8SkillsList, KindQuery, CapWP8SkillsList, "WP8SkillsListRequest", "WP8SkillsListResponse", true, "1.5"},
	{MethodWP8SkillsContent, KindQuery, CapWP8SkillsContent, "WP8SkillsContentRequest", "WP8SkillsContentResponse", true, "1.5"},
}

var catalog = buildCatalog()

func buildCatalog() []Method {
	methods := []Method{
		{MethodHandshake, KindQuery, CapHandshake, "HandshakeRequest", "HandshakeResponse", true, "1.0"},
		{MethodDescribeWorkspace, KindQuery, CapWorkspace, "DescribeWorkspaceRequest", "WorkspaceView", true, "1.0"},
		{MethodCreateSession, KindCommand, CapSessionsWrite, "CreateSessionRequest", "SessionView", false, "1.0"},
		{MethodListSessions, KindQuery, CapSessionsRead, "ListSessionsRequest", "SessionPage", true, "1.0"},
		{MethodGetSession, KindQuery, CapSessionsRead, "GetSessionRequest", "SessionView", true, "1.0"},
		{MethodSessionMessages, KindQuery, CapSessionsRead, "MessagesRequest", "MessagePage", true, "1.0"},
		{MethodUpdateSessionUI, KindCommand, CapSessionsWrite, "UpdateSessionUIRequest", "SessionView", true, "1.0"},
		{MethodDeleteSession, KindCommand, CapSessionsDelete, "DeleteSessionRequest", "DeleteSessionResult", false, "1.0"},
		{MethodStartExecution, KindCommand, CapExecutionStart, "StartExecutionRequest", "CommandReceipt", true, "1.0"},
		{MethodCancelExecution, KindCommand, CapExecutionCancel, "CancelExecutionRequest", "CancelExecutionResult", true, "1.0"},
		{MethodGetExecution, KindQuery, CapExecutionRead, "GetExecutionRequest", "RunView", true, "1.0"},
		{MethodCommandReceipt, KindQuery, CapExecutionRead, "ReceiptRequest", "CommandReceipt", true, "1.0"},
		{MethodListJobs, KindQuery, CapJobsRead, "ListJobsRequest", "JobPage", true, "1.0"},
		{MethodGetJob, KindQuery, CapJobsRead, "JobRequest", "JobView", true, "1.0"},
		{MethodJobOutput, KindQuery, CapJobsRead, "JobRequest", "JobOutputView", true, "1.0"},
		{MethodCancelJob, KindCommand, CapJobsCancel, "JobRequest", "JobView", true, "1.0"},
		{MethodTaskState, KindQuery, CapTaskStateRead, "TaskStateRequest", "TaskStateView", true, "1.0"},
		{MethodQueryEvents, KindQuery, CapEventsQuery, "QueryEventsRequest", "EventPage", true, "1.0"},
		{MethodSubscribeEvents, KindStream, CapEventsSubscribe, "SubscribeEventsRequest", "StreamItem", true, "1.0"},
		{MethodToolCapabilities, KindQuery, CapToolCapabilities, "ToolCapabilitiesRequest", "ToolCapabilityList", true, "1.0"},
		{MethodReadFile, KindQuery, CapFilesRead, "ReadFileRequest", "FileView", true, "1.0"},
		{MethodCheckApproval, KindQuery, CapChecksRead, "CheckApprovalRequest", "CheckApprovalView", true, "1.0"},
		{MethodApproveChecks, KindCommand, CapChecksApprove, "ApproveChecksRequest", "CheckApprovalView", false, "1.0"},
		{MethodPlugins, KindQuery, CapPluginsCatalog, "PluginsRequest", "PluginCatalogView", true, "1.0"},
		{MethodSubagentTree, KindQuery, CapSubagentsRead, "SubagentTreeRequest", "SubagentTree", true, "1.0"},
		{MethodStopRun, KindCommand, CapStopRun, "StopRunRequest", "CancelExecutionResult", false, "1.1"},
		{MethodPreviewStopSubtree, KindQuery, CapStopSubtree, "PreviewStopSubtreeRequest", "StopSubtreeResult", true, "1.1"},
		{MethodStopSubtree, KindCommand, CapStopSubtree, "StopSubtreeRequest", "StopSubtreeResult", false, "1.1"},
		{MethodStartIntent, KindCommand, CapExecutionIntent, "StartIntentRequest", "CommandReceipt", true, "1.1"},
		{MethodActiveRuns, KindQuery, CapActiveRuns, "ActiveRunsRequest", "ActiveRunsView", true, "1.1"},
	}
	methods = append(methods, v11EventCatalog...)
	methods = append(methods, V11ApprovalCatalog()...)
	methods = append(methods, V11ProjectionCatalog()...)
	methods = append(methods, V11ToolPolicyCatalog()...)
	methods = append(methods, consumerCatalog...)
	methods = append(methods, v13DaemonCatalog...)
	methods = append(methods, v13ConfigCatalog...)
	methods = append(methods, v13ReceiptCatalog...)
	methods = append(methods, V13QuarantineCatalog()...)
	methods = append(methods, v14P3BCatalog...)
	methods = append(methods, v15Catalog...)
	methods = append(methods, v16Catalog...)
	methods = append(methods, v17Catalog...)
	methods = append(methods, v18Catalog...)
	methods = append(methods, v110Catalog...)
	methods = append(methods, v111Catalog...)
	methods = append(methods, v112Catalog...)
	methods = append(methods, v114Catalog...)
	methods = append(methods, v115Catalog...)
	methods = append(methods, v116Catalog...)
	methods = append(methods, v117Catalog...)
	methods = append(methods, v118Catalog...)
	methods = append(methods, v119Catalog...)
	methods = append(methods, v120Catalog...)
	methods = append(methods, v121Catalog...)
	methods = append(methods, v122Catalog...)
	methods = append(methods, v122AttachedCatalog...)
	methods = append(methods, v123Catalog...)
	methods = append(methods, v123AttachedCatalog...)
	methods = append(methods, v124Catalog...)
	return append(methods, v125Catalog...)
}

// Catalog returns a copy of the v1 method catalog, in a stable order.
func Catalog() []Method {
	out := make([]Method, len(catalog))
	copy(out, catalog)
	return out
}

// LookupMethod finds a catalog entry.
func LookupMethod(name string) (Method, bool) {
	for _, m := range catalog {
		if m.Name == name {
			return m, true
		}
	}
	return Method{}, false
}

// MethodAvailableAt reports whether a v1 catalog entry is defined at the negotiated minor.
// Transport exposure and capability grants must be checked separately.
func MethodAvailableAt(m Method, minor int) bool {
	major, since, err := ParseVersion(m.Since)
	return err == nil && major == APIMajor && since <= minor
}

// Unsupported capabilities of v1 and the phase that delivers each (ADR-0026 frontier).
var unsupported = map[string]string{
	CapCognitive:         "not in Host API v1",
	CapQuarantineRestore: "DT04-CR-19 Sol Option A: automated POSIX directory restore is not supported because POSIX rename cannot prove atomic source-identity authorization; perform trusted local filesystem recovery",
}

// UnsupportedCapabilities returns the defined but unimplemented capability names and their reasons.
func UnsupportedCapabilities() map[string]string {
	out := make(map[string]string, len(unsupported))
	for k, v := range unsupported {
		out[k] = v
	}
	return out
}

// SupportedCapabilities lists the capabilities the v1 catalog implements, sorted, including the
// process-scoped and durable receipts that no method is named after.
func SupportedCapabilities() []string {
	seen := map[string]bool{CapReceiptsProcess: true, CapReceiptsDurable: true, CapStartRefusals: true, CapSessionDeleteConfirm: true, CapRecoveryChild: true, CapSessionContextExperience: true}
	for _, m := range catalog {
		seen[m.Capability] = true
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
