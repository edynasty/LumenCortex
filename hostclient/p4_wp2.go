package hostclient

import (
	"context"
	"encoding/json"

	"github.com/edynasty/LumenCortex/hostapi"
)

// DebugDAPHost executes the typed 1.6 DebugDAPHost query after preflighting the exact server conjunction.
func (c *Client) DebugDAPHost(ctx context.Context, req hostapi.DebugDAPHostRequest) (hostapi.DebugDAPHostView, error) {
	return queryV16[hostapi.DebugDAPHostView](ctx, c, hostapi.MethodDebugDAPHost, req, false, req.Scope != nil && req.Scope.WorkspaceID != "")
}

// DebugDAPDiscoverySet executes the durable 1.6 DebugDAPDiscoverySet command under the explicit caller-chosen identity.
func (c *Client) DebugDAPDiscoverySet(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.DebugDAPDiscoverySetRequest) (hostapi.DebugDAPDiscoveryResult, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.DebugDAPDiscoveryResult](ctx, c, hostapi.MethodDebugDAPDiscoverySet, ref, req, false, false)
}

// DebugDAPGrantSet executes the durable 1.6 DebugDAPGrantSet command under the explicit caller-chosen identity.
func (c *Client) DebugDAPGrantSet(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.DebugDAPGrantSetRequest) (hostapi.DebugDAPGrantView, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.DebugDAPGrantView](ctx, c, hostapi.MethodDebugDAPGrantSet, ref, req, true, true)
}

// DebugDAPState executes the typed 1.6 DebugDAPState query after preflighting the exact server conjunction.
func (c *Client) DebugDAPState(ctx context.Context, req hostapi.DebugDAPStateRequest) (hostapi.DebugDAPStateView, error) {
	return queryV16[hostapi.DebugDAPStateView](ctx, c, hostapi.MethodDebugDAPState, req, true, true)
}

// DebugDAPStart executes the durable 1.6 DebugDAPStart command under the explicit caller-chosen identity.
func (c *Client) DebugDAPStart(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.DebugDAPStartRequest) (hostapi.DebugDAPSessionView, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.DebugDAPSessionView](ctx, c, hostapi.MethodDebugDAPStart, ref, req, true, true)
}

// DebugDAPControlAndWait executes the durable 1.6 DebugDAPControlAndWait command under the explicit caller-chosen identity.
func (c *Client) DebugDAPControlAndWait(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.DebugDAPControlAndWaitRequest) (hostapi.DebugDAPControlWaitResult, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.DebugDAPControlWaitResult](ctx, c, hostapi.MethodDebugDAPControlAndWait, ref, req, true, true)
}

// DebugDAPStop executes the durable 1.6 DebugDAPStop command under the explicit caller-chosen identity.
func (c *Client) DebugDAPStop(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.DebugDAPStopRequest) (hostapi.DebugDAPStopResult, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.DebugDAPStopResult](ctx, c, hostapi.MethodDebugDAPStop, ref, req, true, true)
}

// DebugDAPTakeover executes the durable 1.6 DebugDAPTakeover command under the explicit caller-chosen identity.
func (c *Client) DebugDAPTakeover(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.DebugDAPTakeoverRequest) (hostapi.DebugDAPSessionView, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.DebugDAPSessionView](ctx, c, hostapi.MethodDebugDAPTakeover, ref, req, true, true)
}

// DebugDAPSetBreakpoints executes the durable 1.6 DebugDAPSetBreakpoints command under the explicit caller-chosen identity.
func (c *Client) DebugDAPSetBreakpoints(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.DebugDAPSetBreakpointsRequest) (hostapi.DebugDAPBreakpointsResult, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.DebugDAPBreakpointsResult](ctx, c, hostapi.MethodDebugDAPSetBreakpoints, ref, req, true, true)
}

// DebugDAPSetExceptionBreakpoints executes the durable 1.6 DebugDAPSetExceptionBreakpoints command under the explicit caller-chosen identity.
func (c *Client) DebugDAPSetExceptionBreakpoints(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.DebugDAPSetExceptionBreakpointsRequest) (hostapi.DebugDAPExceptionBreakpointsResult, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.DebugDAPExceptionBreakpointsResult](ctx, c, hostapi.MethodDebugDAPSetExceptionBreakpoints, ref, req, true, true)
}

// DebugDAPInspect executes the typed 1.6 DebugDAPInspect query after preflighting the exact server conjunction.
func (c *Client) DebugDAPInspect(ctx context.Context, req hostapi.DebugDAPInspectRequest) (hostapi.DebugDAPInspectView, error) {
	return queryV16[hostapi.DebugDAPInspectView](ctx, c, hostapi.MethodDebugDAPInspect, req, true, true)
}

// DebugDAPEvaluate executes the durable 1.6 DebugDAPEvaluate command under the explicit caller-chosen identity.
func (c *Client) DebugDAPEvaluate(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.DebugDAPEvaluateRequest) (hostapi.DebugDAPEvaluateResult, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.DebugDAPEvaluateResult](ctx, c, hostapi.MethodDebugDAPEvaluate, ref, req, true, true)
}

// DebugDAPOutputStream is the typed offset-bound debug output stream of one exact DAP session.
type DebugDAPOutputStream struct{ s hostapi.Stream }

func (s *DebugDAPOutputStream) Next(ctx context.Context) (hostapi.DebugDAPOutputItem, error) {
	raw, err := s.s.Recv(ctx)
	if err != nil {
		return hostapi.DebugDAPOutputItem{}, asHostError(err)
	}
	var item hostapi.DebugDAPOutputItem
	if err := json.Unmarshal(raw, &item); err != nil {
		return hostapi.DebugDAPOutputItem{}, hostapi.NewError(hostapi.CodeInternal, "the stream item cannot be decoded")
	}
	return item, nil
}

func (s *DebugDAPOutputStream) Close() error { return s.s.Close() }

// DebugAgentWatchStream is the typed agent debug watch.
type DebugAgentWatchStream struct{ s hostapi.Stream }

func (s *DebugAgentWatchStream) Next(ctx context.Context) (hostapi.AgentDebugWatchItem, error) {
	raw, err := s.s.Recv(ctx)
	if err != nil {
		return hostapi.AgentDebugWatchItem{}, asHostError(err)
	}
	var item hostapi.AgentDebugWatchItem
	if err := json.Unmarshal(raw, &item); err != nil {
		return hostapi.AgentDebugWatchItem{}, hostapi.NewError(hostapi.CodeInternal, "the stream item cannot be decoded")
	}
	return item, nil
}

func (s *DebugAgentWatchStream) Close() error { return s.s.Close() }

// DebugDAPOutput opens the offset-bound output stream of one exact DAP session reference.
func (c *Client) DebugDAPOutput(ctx context.Context, req hostapi.DebugDAPOutputRequest) (*DebugDAPOutputStream, error) {
	s, err := c.openP4Stream(ctx, hostapi.MethodDebugDAPOutput, req, true)
	if err != nil {
		return nil, err
	}
	return &DebugDAPOutputStream{s: s}, nil
}

// DebugAgentStart admits one agent debug run as a durable command. Admission is not settlement:
// the receipt is authoritative and the caller reconciles it through the ordinary command surface.
func (c *Client) DebugAgentStart(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.DebugAgentStartRequest) (hostapi.CommandReceipt, error) {
	var zero hostapi.CommandReceipt
	if err := c.requireV16(append(p4Caps(hostapi.MethodDebugAgentStart, true, true), ref.RequiredCapabilities...)...); err != nil {
		return zero, err
	}
	if err := c.checkStartServiceTier("", req.Intent.ServiceTier); err != nil {
		return zero, err
	}
	if !hostapi.ValidP4ID(ref.CommandNamespace) || !hostapi.ValidP4ID(ref.CommandID) {
		return zero, hostapi.NewError(hostapi.CodeInvalidArgument, "")
	}
	t, ok := c.t.(durableRecoveryTransport)
	if !ok {
		return zero, hostapi.NewError(hostapi.CodeNotSupported, "")
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return zero, hostapi.NewError(hostapi.CodeInvalidArgument, "")
	}
	_, rec, err := t.CallWithReceipt(WithCommand(ctx, ref), hostapi.MethodDebugAgentStart, raw)
	if err != nil {
		return zero, asHostError(err)
	}
	if rec == nil || rec.Durability != hostapi.ReceiptDurabilityDurable || rec.CommandNamespace != ref.CommandNamespace || rec.CommandID != ref.CommandID {
		return zero, hostapi.NewError(hostapi.CodeOutcomeUnknown, "")
	}
	if rec.Phase == hostapi.PhaseRejected && rec.Error != nil {
		return *rec, rec.Error
	}
	admitted := rec.Phase == hostapi.PhaseAdmitted && rec.Outcome == ""
	settled := rec.Phase == hostapi.PhaseSettled && (rec.Outcome == hostapi.OutcomeSucceeded || rec.Outcome == hostapi.OutcomeCancelled || rec.Outcome == hostapi.OutcomeFailed)
	if (!admitted && !settled) || rec.RunID == "" || rec.DispositionRef != "" || rec.Error != nil {
		return *rec, hostapi.NewError(hostapi.CodeOutcomeUnknown, "")
	}
	return *rec, nil
}

// DebugAgentSnapshot executes the typed 1.6 DebugAgentSnapshot query after preflighting the exact server conjunction.
func (c *Client) DebugAgentSnapshot(ctx context.Context, req hostapi.DebugAgentSnapshotRequest) (hostapi.AgentDebugSnapshotView, error) {
	return queryV16[hostapi.AgentDebugSnapshotView](ctx, c, hostapi.MethodDebugAgentSnapshot, req, true, true)
}

// DebugAgentControl executes the durable 1.6 DebugAgentControl command under the explicit caller-chosen identity.
func (c *Client) DebugAgentControl(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.DebugAgentControlRequest) (hostapi.AgentDebugSnapshotView, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.AgentDebugSnapshotView](ctx, c, hostapi.MethodDebugAgentControl, ref, req, true, true)
}

// DebugAgentWatch opens the agent debug watch of one session scope.
func (c *Client) DebugAgentWatch(ctx context.Context, req hostapi.DebugAgentWatchRequest) (*DebugAgentWatchStream, error) {
	s, err := c.openP4Stream(ctx, hostapi.MethodDebugAgentWatch, req, true)
	if err != nil {
		return nil, err
	}
	return &DebugAgentWatchStream{s: s}, nil
}

// PluginsRuntimeStatus executes the typed 1.6 PluginsRuntimeStatus query after preflighting the exact server conjunction.
func (c *Client) PluginsRuntimeStatus(ctx context.Context, req hostapi.PluginsRuntimeStatusRequest) (hostapi.PluginsRuntimeStatusView, error) {
	return queryV16[hostapi.PluginsRuntimeStatusView](ctx, c, hostapi.MethodPluginsRuntimeStatus, req, false, true)
}

// PluginsDeclarativeCatalog executes the typed 1.6 PluginsDeclarativeCatalog query after preflighting the exact server conjunction.
func (c *Client) PluginsDeclarativeCatalog(ctx context.Context, req hostapi.PluginsDeclarativeCatalogRequest) (hostapi.PluginsDeclarativeCatalogView, error) {
	return queryV16[hostapi.PluginsDeclarativeCatalogView](ctx, c, hostapi.MethodPluginsDeclarativeCatalog, req, false, true)
}

// PluginsDeclarativeData executes the typed 1.6 PluginsDeclarativeData query after preflighting the exact server conjunction.
func (c *Client) PluginsDeclarativeData(ctx context.Context, req hostapi.PluginsDeclarativeDataRequest) (hostapi.PluginsDeclarativeDataView, error) {
	return queryV16[hostapi.PluginsDeclarativeDataView](ctx, c, hostapi.MethodPluginsDeclarativeData, req, false, true)
}

// PluginsDeclarativeAction executes the durable 1.6 PluginsDeclarativeAction command under the explicit caller-chosen identity.
func (c *Client) PluginsDeclarativeAction(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.PluginsDeclarativeActionRequest) (hostapi.PluginsDeclarativeActionResult, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.PluginsDeclarativeActionResult](ctx, c, hostapi.MethodPluginsDeclarativeAction, ref, req, false, true)
}

// MCPConfigScopeGet executes the typed 1.6 MCPConfigScopeGet query after preflighting the exact server conjunction.
func (c *Client) MCPConfigScopeGet(ctx context.Context, req hostapi.MCPConfigScopeGetRequest) (hostapi.MCPConfigScopeView, error) {
	return queryV16[hostapi.MCPConfigScopeView](ctx, c, hostapi.MethodMCPConfigScopeGet, req, false, req.Scope != nil && req.Scope.WorkspaceID != "")
}

// MCPConfigRecordUpsert executes the durable 1.6 MCPConfigRecordUpsert command under the explicit caller-chosen identity.
func (c *Client) MCPConfigRecordUpsert(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.MCPConfigRecordUpsertRequest) (hostapi.MCPConfigRecordMutationResult, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.MCPConfigRecordMutationResult](ctx, c, hostapi.MethodMCPConfigRecordUpsert, ref, req, false, req.Scope != nil && req.Scope.WorkspaceID != "")
}

// MCPConfigRecordDelete executes the durable 1.6 MCPConfigRecordDelete command under the explicit caller-chosen identity.
func (c *Client) MCPConfigRecordDelete(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.MCPConfigRecordDeleteRequest) (hostapi.MCPConfigRecordMutationResult, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.MCPConfigRecordMutationResult](ctx, c, hostapi.MethodMCPConfigRecordDelete, ref, req, false, req.Scope != nil && req.Scope.WorkspaceID != "")
}

// MCPLiveStatuses executes the typed 1.6 MCPLiveStatuses query after preflighting the exact server conjunction.
func (c *Client) MCPLiveStatuses(ctx context.Context, req hostapi.MCPLiveStatusesRequest) (hostapi.MCPLiveStatusesView, error) {
	return queryV16[hostapi.MCPLiveStatusesView](ctx, c, hostapi.MethodMCPLiveStatuses, req, req.Scope.SessionID != "", true)
}

// MCPLiveTools executes the typed 1.6 MCPLiveTools query after preflighting the exact server conjunction.
func (c *Client) MCPLiveTools(ctx context.Context, req hostapi.MCPLiveToolsRequest) (hostapi.MCPLiveToolsView, error) {
	return queryV16[hostapi.MCPLiveToolsView](ctx, c, hostapi.MethodMCPLiveTools, req, req.Scope.SessionID != "", true)
}

// MCPLiveRefreshTools executes the durable 1.6 MCPLiveRefreshTools command under the explicit caller-chosen identity.
func (c *Client) MCPLiveRefreshTools(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.MCPLiveRefreshToolsRequest) (hostapi.MCPLiveRefreshResult, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.MCPLiveRefreshResult](ctx, c, hostapi.MethodMCPLiveRefreshTools, ref, req, req.Scope.SessionID != "", true)
}

// MCPLiveStart executes the durable 1.6 MCPLiveStart command under the explicit caller-chosen identity.
func (c *Client) MCPLiveStart(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.MCPLiveStartRequest) (hostapi.MCPLiveStatusView, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.MCPLiveStatusView](ctx, c, hostapi.MethodMCPLiveStart, ref, req, req.Scope.SessionID != "", true)
}

// MCPLiveStop executes the durable 1.6 MCPLiveStop command under the explicit caller-chosen identity.
func (c *Client) MCPLiveStop(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.MCPLiveStopRequest) (hostapi.MCPLiveStopResult, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.MCPLiveStopResult](ctx, c, hostapi.MethodMCPLiveStop, ref, req, req.Scope.SessionID != "", true)
}

// SessionImportSources executes the typed 1.6 SessionImportSources query after preflighting the exact server conjunction.
func (c *Client) SessionImportSources(ctx context.Context, req hostapi.SessionImportSourcesRequest) (hostapi.SessionImportSourcesView, error) {
	return queryV16[hostapi.SessionImportSourcesView](ctx, c, hostapi.MethodSessionImportSources, req, false, true)
}

// SessionImportList executes the typed 1.6 SessionImportList query after preflighting the exact server conjunction.
func (c *Client) SessionImportList(ctx context.Context, req hostapi.SessionImportListRequest) (hostapi.SessionImportListView, error) {
	return queryV16[hostapi.SessionImportListView](ctx, c, hostapi.MethodSessionImportList, req, false, true)
}

// SessionImportPreview executes the typed 1.6 SessionImportPreview query after preflighting the exact server conjunction.
func (c *Client) SessionImportPreview(ctx context.Context, req hostapi.SessionImportPreviewRequest) (hostapi.SessionImportPreviewView, error) {
	return queryV16[hostapi.SessionImportPreviewView](ctx, c, hostapi.MethodSessionImportPreview, req, false, true)
}

// SessionImportCommit executes the durable 1.6 SessionImportCommit command under the explicit caller-chosen identity.
func (c *Client) SessionImportCommit(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.SessionImportCommitRequest) (hostapi.SessionImportCommitResult, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.SessionImportCommitResult](ctx, c, hostapi.MethodSessionImportCommit, ref, req, false, true)
}
