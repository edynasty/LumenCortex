package host

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"unicode"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/runtime"
)

// Each arm performs an exact typed decode before the first capability or
// resource probe. The common envelope below is not itself a wire request.
func validateP4WP2(method string, raw json.RawMessage) (hostapi.Scope, string, error) {
	var empty hostapi.Scope
	bad := func() (hostapi.Scope, string, error) { return empty, "", p3Invalid() }
	var err error
	read := func(v any) bool { err = decode(raw, v); return err == nil }
	id, pos := hostapi.ValidP4ID, hostapi.ValidP4Pos
	validRef := func(t hostapi.DebugDAPRef) bool {
		return id(t.ServerInstanceID) && id(t.DebugID) && pos(t.ControlEpoch)
	}
	optionalID := func(v string) bool { return v == "" || id(v) }
	validPage := func(cursor string, limit int) bool {
		return hostapi.ValidP4Cursor(cursor) && limit >= 0 && limit <= hostapi.MaxPageItems
	}
	validConfig := func(kind string, scope *hostapi.Scope) bool {
		return kind == hostapi.ConfigScopeGlobal || (kind == hostapi.ConfigScopeWorkspace && scope != nil)
	}
	validDigest := func(d string) bool { return d == "" || hostapi.ValidP4Digest(d) }
	valid := false
	switch method {
	case hostapi.MethodDebugDAPHost:
		valid = read(&hostapi.DebugDAPHostRequest{})
	case hostapi.MethodDebugDAPDiscoverySet:
		var r hostapi.DebugDAPDiscoverySetRequest
		valid = read(&r) && len(r.ExpectedRevision) <= 128
	case hostapi.MethodDebugDAPGrantSet:
		valid = read(&hostapi.DebugDAPGrantSetRequest{})
	case hostapi.MethodDebugDAPState:
		valid = read(&hostapi.DebugDAPStateRequest{})
	case hostapi.MethodDebugDAPStart:
		var r hostapi.DebugDAPStartRequest
		valid = read(&r) && id(r.AdapterID) && optionalID(r.RunID) && p4DebugPath(r.Program) && len(r.Args) <= 128
		for _, arg := range r.Args {
			valid = valid && len(arg) <= 8192 && !strings.ContainsRune(arg, 0)
		}
	case hostapi.MethodDebugDAPControlAndWait:
		var r hostapi.DebugDAPControlAndWaitRequest
		valid = read(&r) && validRef(r.Target) && r.ThreadID >= 0 && r.TimeoutMS >= 0 && r.TimeoutMS <= 30000 &&
			slices.Contains([]string{"configure", "continue", "pause", "step_over", "step_into", "step_out", "stop"}, r.Action) &&
			(r.Action == "stop" || r.TerminateDebuggee == nil)
	case hostapi.MethodDebugDAPStop:
		var r hostapi.DebugDAPStopRequest
		valid = read(&r) && validRef(r.Target)
	case hostapi.MethodDebugDAPTakeover:
		var r hostapi.DebugDAPTakeoverRequest
		valid = read(&r) && validRef(r.Target) && (r.Owner == "human" || r.Owner == "agent")
	case hostapi.MethodDebugDAPSetBreakpoints:
		var r hostapi.DebugDAPSetBreakpointsRequest
		valid = read(&r) && validRef(r.Target) && p4DebugPath(r.Path) && len(r.Breakpoints) <= 128
		for _, b := range r.Breakpoints {
			valid = valid && b.Line > 0 && len(b.Condition) <= 1024 && len(b.HitCondition) <= 64 &&
				!strings.ContainsRune(b.Condition, 0) && !strings.ContainsRune(b.HitCondition, 0)
		}
	case hostapi.MethodDebugDAPSetExceptionBreakpoints:
		var r hostapi.DebugDAPSetExceptionBreakpointsRequest
		valid = read(&r) && validRef(r.Target) && len(r.Filters) <= 16
		for _, f := range r.Filters {
			valid = valid && id(f)
		}
	case hostapi.MethodDebugDAPInspect:
		var r hostapi.DebugDAPInspectRequest
		valid = read(&r) && validRef(r.Target) && pos(r.StopEpoch) && r.Reference >= 0 && r.Start >= 0 && r.Count >= 0 && r.Count <= 100 &&
			slices.Contains([]string{"threads", "stackTrace", "scopes", "variables"}, r.Kind)
	case hostapi.MethodDebugDAPEvaluate:
		var r hostapi.DebugDAPEvaluateRequest
		valid = read(&r) && validRef(r.Target) && pos(r.StopEpoch) && r.FrameID >= 0 && strings.TrimSpace(r.Expression) != "" && len(r.Expression) <= 1024 && !strings.ContainsRune(r.Expression, 0)
	case hostapi.MethodDebugDAPOutput:
		var r hostapi.DebugDAPOutputRequest
		valid = read(&r) && validRef(r.Target) && hostapi.ValidP4Dec(r.Offset)
	case hostapi.MethodDebugAgentStart:
		var r hostapi.DebugAgentStartRequest
		if !read(&r) {
			return empty, "", err
		}
		if err := hostapi.CheckStartServiceTier("", r.Intent.ServiceTier); err != nil {
			return empty, "", err
		}
		valid = (r.Intent.Mode == hostapi.ModeInteractive || r.Intent.Mode == hostapi.ModeNonInteractive) &&
			validP4DebugBreakpoints(r.Debug.Breakpoints) && validateIntentBounds(r.Intent.DeniedToolIDs, r.Intent.Limits) == nil &&
			(r.Intent.Input == "" || !r.Intent.ContinueFlag && strings.TrimSpace(r.Intent.Input) != "")
	case hostapi.MethodDebugAgentSnapshot:
		valid = read(&hostapi.DebugAgentSnapshotRequest{})
	case hostapi.MethodDebugAgentControl:
		var r hostapi.DebugAgentControlRequest
		valid = read(&r) && id(r.RunID) && pos(r.Revision) && validP4DebugBreakpoints(r.Breakpoints) &&
			slices.Contains([]string{"pause", "continue", "step_agent", "step_model", "step_tool", "step_turn", "breakpoints", "cancel"}, r.Action) &&
			(r.Action == "breakpoints" || len(r.Breakpoints) == 0)
	case hostapi.MethodDebugAgentWatch:
		var r hostapi.DebugAgentWatchRequest
		valid = read(&r) && optionalID(r.RunID)
	case hostapi.MethodPluginsRuntimeStatus:
		valid = read(&hostapi.PluginsRuntimeStatusRequest{})
	case hostapi.MethodPluginsDeclarativeCatalog:
		valid = read(&hostapi.PluginsDeclarativeCatalogRequest{})
	case hostapi.MethodPluginsDeclarativeData:
		var r hostapi.PluginsDeclarativeDataRequest
		valid = read(&r) && id(r.PluginID) && pos(r.PluginInstanceGeneration) && id(r.ContributionID) && id(r.ActionID) && validPage(r.Cursor, r.Limit)
	case hostapi.MethodPluginsDeclarativeAction:
		var r hostapi.PluginsDeclarativeActionRequest
		valid = read(&r) && id(r.PluginID) && pos(r.PluginInstanceGeneration) && id(r.ContributionID) && id(r.ActionID) && len(r.Params) <= 64
		for k, v := range r.Params {
			valid = valid && id(k) && runtime.ValidPluginID(k) && validP4PluginParam(v)
		}
	case hostapi.MethodMCPConfigScopeGet:
		var r hostapi.MCPConfigScopeGetRequest
		valid = read(&r) && (validConfig(r.ScopeKind, r.Scope) || r.ScopeKind == "effective" && r.Scope != nil)
	case hostapi.MethodMCPConfigRecordUpsert:
		var r hostapi.MCPConfigRecordUpsertRequest
		valid = read(&r) && validConfig(r.ScopeKind, r.Scope) && validDigest(r.ExpectedDigest) && validP4MCPRecordPatch(&r.Record)
	case hostapi.MethodMCPConfigRecordDelete:
		var r hostapi.MCPConfigRecordDeleteRequest
		valid = read(&r) && validConfig(r.ScopeKind, r.Scope) && validDigest(r.ExpectedDigest) && p4MCPServerID.MatchString(r.ServerID)
	case hostapi.MethodMCPLiveStatuses:
		valid = read(&hostapi.MCPLiveStatusesRequest{})
	case hostapi.MethodMCPLiveTools:
		var r hostapi.MCPLiveToolsRequest
		valid = read(&r) && optionalID(r.ServerID)
	case hostapi.MethodMCPLiveRefreshTools:
		var r hostapi.MCPLiveRefreshToolsRequest
		valid = read(&r) && id(r.ServerID) && (r.ExpectedInstanceGeneration == "" || pos(r.ExpectedInstanceGeneration))
	case hostapi.MethodMCPLiveStart:
		var r hostapi.MCPLiveStartRequest
		valid = read(&r) && id(r.ServerID)
	case hostapi.MethodMCPLiveStop:
		var r hostapi.MCPLiveStopRequest
		valid = read(&r) && id(r.ServerID) && (r.ExpectedInstanceGeneration == "" || pos(r.ExpectedInstanceGeneration))
	case hostapi.MethodSessionImportSources:
		valid = read(&hostapi.SessionImportSourcesRequest{})
	case hostapi.MethodSessionImportList:
		var r hostapi.SessionImportListRequest
		valid = read(&r) && id(r.Source) && len(r.Query) <= 1024 && validPage(r.Cursor, r.Limit)
	case hostapi.MethodSessionImportPreview:
		var r hostapi.SessionImportPreviewRequest
		valid = read(&r) && id(r.Source) && id(r.EntryID)
	case hostapi.MethodSessionImportCommit:
		var r hostapi.SessionImportCommitRequest
		valid = read(&r) && id(r.Source) && id(r.EntryID) && validDigest(r.ExpectedSHA256)
	default:
		return empty, "", hostapi.NewError(hostapi.CodeNotSupported, "")
	}
	if err != nil {
		return empty, "", err
	}
	var base struct {
		Scope        *hostapi.Scope `json:"scope"`
		AttachmentID string         `json:"attachmentId"`
	}
	if !valid || json.Unmarshal(raw, &base) != nil {
		return bad()
	}
	if base.Scope == nil {
		if base.AttachmentID != "" || !p4CoordinatorMethod(method) {
			return bad()
		}
		return empty, "", nil
	}
	scope := *base.Scope
	if !id(scope.WorkspaceID) || !id(base.AttachmentID) || scope.SessionID != "" && !p3ID.MatchString(scope.SessionID) {
		return bad()
	}
	switch {
	case strings.HasPrefix(method, "debug.") && method != hostapi.MethodDebugDAPHost:
		if scope.SessionID == "" {
			return bad()
		}
	case !strings.HasPrefix(method, "mcp.live."):
		if scope.SessionID != "" {
			return bad()
		}
	}
	return scope, base.AttachmentID, nil
}

// validP4PluginParam mirrors the static inert-text rule of runtime/plugins_p4_declarative.go:
// no path, markup, control sequence or executable payload in a declarative action parameter.
func validP4PluginParam(v string) bool {
	if len(v) > 8192 || !runtime.ValidWP8PluginText(v) {
		return false
	}
	return strings.IndexFunc(v, func(ch rune) bool {
		return !unicode.IsLetter(ch) && !unicode.IsNumber(ch) && !unicode.IsMark(ch) && !strings.ContainsRune(" .,_-+!?%#@", ch)
	}) < 0
}

func validP4DebugBreakpoints(points []hostapi.AgentDebugBreakpointSpec) bool {
	if len(points) > 64 {
		return false
	}
	seen := make(map[string]bool, len(points))
	for _, b := range points {
		if !hostapi.ValidP4ID(b.ID) || seen[b.ID] || !agent.ValidDebugEvent(b.Event) || len(b.Tool) > 128 || len(b.Agent) > 128 {
			return false
		}
		seen[b.ID] = true
		for k, v := range b.Conditions {
			if !slices.Contains([]string{"step", "tool", "agent", "failed", "denied"}, k) || len(v) > 128 {
				return false
			}
		}
	}
	return true
}

func p4DebugPath(path string) bool {
	if !hostapi.ValidP4RelativePath(path) {
		return false
	}
	for _, p := range strings.Split(path, "/") {
		if strings.EqualFold(p, ".git") || strings.EqualFold(p, ".lumencortex") {
			return false
		}
	}
	return true
}

func (h *callEnv) checkP4WP2Owner(ctx context.Context, method string, raw json.RawMessage) error {
	if !strings.HasPrefix(method, "debug.dap.") {
		return nil
	}
	var req struct {
		Target *hostapi.DebugDAPRef `json:"target"`
	}
	if json.Unmarshal(raw, &req) != nil {
		return p3Invalid()
	}
	if req.Target != nil {
		return p4ValidateDAPOwner(ctx, h, *req.Target)
	}
	return nil
}
