package hostapi

// Additive, daemon-only Host API 1.6 surface. New capabilities are explicit,
// including those promoted from previously unsupported placeholders.
const (
	CapDebugDAPControl                    = "debug.dap.control.v1"
	CapDebugDAPEvaluate                   = "debug.dap.evaluate.v1"
	CapDebugDAPAdmin                      = "debug.dap.admin.v1"
	CapAgentDebugRead                     = "debug.agent.read.v1"
	CapAgentDebugControl                  = "debug.agent.control.v1"
	CapAgentDebugStart                    = "debug.agent.start.v1"
	CapMCPLiveRead                        = "mcp.live.read.v1"
	CapMCPLiveManage                      = "mcp.live.manage.v1"
	CapSessionImportRead                  = "sessions.import.read.v1"
	CapSessionImportWrite                 = "sessions.import.write.v1"
	MethodDebugDAPHost                    = "debug.dap.host"
	MethodDebugDAPDiscoverySet            = "debug.dap.discovery.set"
	MethodDebugDAPGrantSet                = "debug.dap.grant.set"
	MethodDebugDAPState                   = "debug.dap.state"
	MethodDebugDAPStart                   = "debug.dap.start"
	MethodDebugDAPControlAndWait          = "debug.dap.controlAndWait"
	MethodDebugDAPStop                    = "debug.dap.stop"
	MethodDebugDAPTakeover                = "debug.dap.takeover"
	MethodDebugDAPSetBreakpoints          = "debug.dap.breakpoints.set"
	MethodDebugDAPSetExceptionBreakpoints = "debug.dap.exceptionBreakpoints.set"
	MethodDebugDAPInspect                 = "debug.dap.inspect"
	MethodDebugDAPEvaluate                = "debug.dap.evaluate"
	MethodDebugDAPOutput                  = "debug.dap.output"
	MethodDebugAgentStart                 = "debug.agent.start"
	MethodDebugAgentSnapshot              = "debug.agent.snapshot"
	MethodDebugAgentControl               = "debug.agent.control"
	MethodDebugAgentWatch                 = "debug.agent.watch"
	MethodPluginsRuntimeStatus            = "plugins.runtime.status"
	MethodPluginsDeclarativeCatalog       = "plugins.declarative.catalog"
	MethodPluginsDeclarativeData          = "plugins.declarative.data"
	MethodPluginsDeclarativeAction        = "plugins.declarative.action"
	MethodMCPConfigScopeGet               = "mcp.config.scope.get"
	MethodMCPConfigRecordUpsert           = "mcp.config.record.upsert"
	MethodMCPConfigRecordDelete           = "mcp.config.record.delete"
	MethodMCPLiveStatuses                 = "mcp.live.statuses"
	MethodMCPLiveTools                    = "mcp.live.tools"
	MethodMCPLiveRefreshTools             = "mcp.live.refreshTools"
	MethodMCPLiveStart                    = "mcp.live.start"
	MethodMCPLiveStop                     = "mcp.live.stop"
	MethodSessionImportSources            = "sessions.import.sources"
	MethodSessionImportList               = "sessions.import.list"
	MethodSessionImportPreview            = "sessions.import.preview"
	MethodSessionImportCommit             = "sessions.import.commit"
)

var v16WP2Catalog = []Method{
	{MethodDebugDAPHost, KindQuery, CapDebugDAP, "DebugDAPHostRequest", "DebugDAPHostView", true, "1.6"},
	{MethodDebugDAPDiscoverySet, KindCommand, CapDebugDAPAdmin, "DebugDAPDiscoverySetRequest", "DebugDAPDiscoveryResult", true, "1.6"},
	{MethodDebugDAPGrantSet, KindCommand, CapDebugDAPAdmin, "DebugDAPGrantSetRequest", "DebugDAPGrantView", true, "1.6"},
	{MethodDebugDAPState, KindQuery, CapDebugDAP, "DebugDAPStateRequest", "DebugDAPStateView", true, "1.6"},
	{MethodDebugDAPStart, KindCommand, CapDebugDAPControl, "DebugDAPStartRequest", "DebugDAPSessionView", true, "1.6"},
	{MethodDebugDAPControlAndWait, KindCommand, CapDebugDAPControl, "DebugDAPControlAndWaitRequest", "DebugDAPControlWaitResult", true, "1.6"},
	{MethodDebugDAPStop, KindCommand, CapDebugDAPControl, "DebugDAPStopRequest", "DebugDAPStopResult", true, "1.6"},
	{MethodDebugDAPTakeover, KindCommand, CapDebugDAPControl, "DebugDAPTakeoverRequest", "DebugDAPSessionView", true, "1.6"},
	{MethodDebugDAPSetBreakpoints, KindCommand, CapDebugDAPControl, "DebugDAPSetBreakpointsRequest", "DebugDAPBreakpointsResult", true, "1.6"},
	{MethodDebugDAPSetExceptionBreakpoints, KindCommand, CapDebugDAPControl, "DebugDAPSetExceptionBreakpointsRequest", "DebugDAPExceptionBreakpointsResult", true, "1.6"},
	{MethodDebugDAPInspect, KindQuery, CapDebugDAP, "DebugDAPInspectRequest", "DebugDAPInspectView", true, "1.6"},
	{MethodDebugDAPEvaluate, KindCommand, CapDebugDAPEvaluate, "DebugDAPEvaluateRequest", "DebugDAPEvaluateResult", true, "1.6"},
	{MethodDebugDAPOutput, KindStream, CapDebugDAP, "DebugDAPOutputRequest", "DebugDAPOutputItem", true, "1.6"},
	{MethodDebugAgentStart, KindCommand, CapAgentDebugStart, "DebugAgentStartRequest", "CommandReceipt", true, "1.6"},
	{MethodDebugAgentSnapshot, KindQuery, CapAgentDebugRead, "DebugAgentSnapshotRequest", "AgentDebugSnapshotView", true, "1.6"},
	{MethodDebugAgentControl, KindCommand, CapAgentDebugControl, "DebugAgentControlRequest", "AgentDebugSnapshotView", true, "1.6"},
	{MethodDebugAgentWatch, KindStream, CapAgentDebugRead, "DebugAgentWatchRequest", "AgentDebugWatchItem", true, "1.6"},
	{MethodPluginsRuntimeStatus, KindQuery, CapPluginsManage, "PluginsRuntimeStatusRequest", "PluginsRuntimeStatusView", true, "1.6"},
	{MethodPluginsDeclarativeCatalog, KindQuery, CapPluginsDeclarative, "PluginsDeclarativeCatalogRequest", "PluginsDeclarativeCatalogView", true, "1.6"},
	{MethodPluginsDeclarativeData, KindQuery, CapPluginsDeclarative, "PluginsDeclarativeDataRequest", "PluginsDeclarativeDataView", true, "1.6"},
	{MethodPluginsDeclarativeAction, KindCommand, CapPluginsDeclarative, "PluginsDeclarativeActionRequest", "PluginsDeclarativeActionResult", true, "1.6"},
	{MethodMCPConfigScopeGet, KindQuery, CapConfiguration, "MCPConfigScopeGetRequest", "MCPConfigScopeView", true, "1.6"},
	{MethodMCPConfigRecordUpsert, KindCommand, CapConfigMCPWrite, "MCPConfigRecordUpsertRequest", "MCPConfigRecordMutationResult", true, "1.6"},
	{MethodMCPConfigRecordDelete, KindCommand, CapConfigMCPWrite, "MCPConfigRecordDeleteRequest", "MCPConfigRecordMutationResult", true, "1.6"},
	{MethodMCPLiveStatuses, KindQuery, CapMCPLiveRead, "MCPLiveStatusesRequest", "MCPLiveStatusesView", true, "1.6"},
	{MethodMCPLiveTools, KindQuery, CapMCPLiveRead, "MCPLiveToolsRequest", "MCPLiveToolsView", true, "1.6"},
	{MethodMCPLiveRefreshTools, KindCommand, CapMCPLiveManage, "MCPLiveRefreshToolsRequest", "MCPLiveRefreshResult", true, "1.6"},
	{MethodMCPLiveStart, KindCommand, CapMCPLiveManage, "MCPLiveStartRequest", "MCPLiveStatusView", true, "1.6"},
	{MethodMCPLiveStop, KindCommand, CapMCPLiveManage, "MCPLiveStopRequest", "MCPLiveStopResult", true, "1.6"},
	{MethodSessionImportSources, KindQuery, CapSessionImportRead, "SessionImportSourcesRequest", "SessionImportSourcesView", true, "1.6"},
	{MethodSessionImportList, KindQuery, CapSessionImportRead, "SessionImportListRequest", "SessionImportListView", true, "1.6"},
	{MethodSessionImportPreview, KindQuery, CapSessionImportRead, "SessionImportPreviewRequest", "SessionImportPreviewView", true, "1.6"},
	{MethodSessionImportCommit, KindCommand, CapSessionImportWrite, "SessionImportCommitRequest", "SessionImportCommitResult", true, "1.6"},
}

func IsV16WP2Method(method string) bool {
	for _, m := range v16WP2Catalog {
		if m.Name == method {
			return true
		}
	}
	return false
}

// LegacyV16Reason restores every pre-1.6 placeholder in older handshakes.
func LegacyV16Reason(capability string) string {
	switch capability {
	case CapTerminalAttach:
		return "HP-P4: PTY hosting"
	case CapLSP:
		return "HP-P4: LSP lifecycle"
	case CapDebugDAP:
		return "HP-P4: DAP lifecycle"
	case CapPluginsManage:
		return "HP-P4: plugin lifecycle"
	case CapPluginsDeclarative:
		return "HP-P4: declarative plugin contributions"
	}
	return ""
}

func wp2Capabilities(m Method) []string {
	caps := []string{m.Capability}
	switch m.Name {
	case MethodDebugDAPDiscoverySet:
		caps = append(caps, CapDebugDAP)
	case MethodDebugDAPGrantSet:
		caps = append(caps, CapDebugDAP)
	case MethodDebugDAPStart:
		caps = append(caps, CapDebugDAP, CapFilesRead)
	case MethodDebugDAPControlAndWait:
		caps = append(caps, CapDebugDAP)
	case MethodDebugDAPStop:
		caps = append(caps, CapDebugDAP)
	case MethodDebugDAPTakeover:
		caps = append(caps, CapDebugDAP)
	case MethodDebugDAPSetBreakpoints:
		caps = append(caps, CapDebugDAP, CapFilesRead)
	case MethodDebugDAPSetExceptionBreakpoints:
		caps = append(caps, CapDebugDAP)
	case MethodDebugDAPEvaluate:
		caps = append(caps, CapDebugDAPControl, CapDebugDAP)
	case MethodDebugAgentStart:
		caps = append(caps, CapAgentDebugRead, CapExecutionIntent)
	case MethodDebugAgentControl:
		caps = append(caps, CapAgentDebugRead)
	case MethodPluginsRuntimeStatus:
		caps = append(caps, CapPluginsCatalog)
	case MethodPluginsDeclarativeCatalog:
		caps = append(caps, CapPluginsCatalog)
	case MethodPluginsDeclarativeAction:
		caps = append(caps, CapPluginsManage)
	case MethodMCPConfigRecordUpsert:
		caps = append(caps, CapConfiguration)
	case MethodMCPConfigRecordDelete:
		caps = append(caps, CapConfiguration)
	case MethodMCPLiveRefreshTools:
		caps = append(caps, CapMCPLiveRead)
	case MethodMCPLiveStart:
		caps = append(caps, CapMCPLiveRead)
	case MethodMCPLiveStop:
		caps = append(caps, CapMCPLiveRead)
	case MethodSessionImportCommit:
		caps = append(caps, CapSessionImportRead, CapSessionsWrite)
	}
	return caps
}
