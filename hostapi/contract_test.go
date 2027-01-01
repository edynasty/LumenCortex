package hostapi_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"go/build"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
)

// updateSchema regenerates only the current additive schema; every earlier one is frozen.
var updateSchema = flag.Bool("update-schema", false, "regenerate the current Host API schema only")

const schemaPath = "schema/host-api-v1.json"
const schemaV11Path = "schema/host-api-v1.1.json"
const schemaV12Path = "schema/host-api-v1.2.json"
const schemaV13Path = "schema/host-api-v1.3.json"
const schemaV14Path = "schema/host-api-v1.4.json"

// dtos are the named types of the contract, by the names the catalog uses. Every type the catalog
// names must be here, and every type reachable from them must belong to this package or be one of the
// standard encodings allowed below.
var dtos = map[string]reflect.Type{}

func register(vs ...any) {
	for _, v := range vs {
		t := reflect.TypeOf(v)
		dtos[t.Name()] = t
	}
}

var v11DTOs = map[string]bool{}

var v12DTOs = map[string]bool{}

var v13DTOs = map[string]bool{}

var v14DTOs = map[string]bool{}
var v15DTOs = map[string]bool{}
var v16DTOs = map[string]bool{}

const schemaV15Path = "schema/host-api-v1.5.json"
const schemaV16Path = "schema/host-api-v1.6.json"

func registerV16(vs ...any) {
	register(vs...)
	for _, v := range vs {
		v16DTOs[reflect.TypeOf(v).Name()] = true
	}
}

func registerV15(vs ...any) {
	register(vs...)
	for _, v := range vs {
		v15DTOs[reflect.TypeOf(v).Name()] = true
	}
}

func registerV14(vs ...any) {
	register(vs...)
	for _, v := range vs {
		v14DTOs[reflect.TypeOf(v).Name()] = true
	}
}

func registerV13(vs ...any) {
	register(vs...)
	for _, v := range vs {
		v13DTOs[reflect.TypeOf(v).Name()] = true
	}
}

func registerV12(vs ...any) {
	register(vs...)
	for _, v := range vs {
		v12DTOs[reflect.TypeOf(v).Name()] = true
	}
}

func registerV11(vs ...any) {
	register(vs...)
	for _, v := range vs {
		v11DTOs[reflect.TypeOf(v).Name()] = true
	}
}

func init() {
	registerV16(
		hostapi.DebugDAPHostRequest{},
		hostapi.DebugDAPDiscoverySetRequest{},
		hostapi.DebugDAPGrantSetRequest{},
		hostapi.DebugDAPStateRequest{},
		hostapi.DebugDAPStartRequest{},
		hostapi.DebugDAPControlAndWaitRequest{},
		hostapi.DebugDAPStopRequest{},
		hostapi.DebugDAPTakeoverRequest{},
		hostapi.DebugDAPSetBreakpointsRequest{},
		hostapi.DebugDAPSetExceptionBreakpointsRequest{},
		hostapi.DebugDAPInspectRequest{},
		hostapi.DebugDAPEvaluateRequest{},
		hostapi.DebugDAPOutputRequest{},
		hostapi.DebugDAPRef{},
		hostapi.DebugDAPAdapterView{},
		hostapi.DebugDAPHostView{},
		hostapi.DebugDAPDiscoveryResult{},
		hostapi.DebugDAPGrantView{},
		hostapi.DebugDAPStateView{},
		hostapi.DebugDAPSessionView{},
		hostapi.DebugDAPControlWaitResult{},
		hostapi.DebugDAPStopResult{},
		hostapi.DebugDAPBreakpointSpec{},
		hostapi.DebugDAPBreakpointView{},
		hostapi.DebugDAPBreakpointsResult{},
		hostapi.DebugDAPExceptionBreakpointsResult{},
		hostapi.DebugDAPThread{},
		hostapi.DebugDAPFrame{},
		hostapi.DebugDAPScope{},
		hostapi.DebugDAPVariable{},
		hostapi.DebugDAPInspectView{},
		hostapi.DebugDAPEvaluateResult{},
		hostapi.DebugDAPOutputItem{},
		hostapi.DebugAgentStartRequest{},
		hostapi.DebugAgentSnapshotRequest{},
		hostapi.DebugAgentControlRequest{},
		hostapi.DebugAgentWatchRequest{},
		hostapi.AgentDebugStartIntent{},
		hostapi.AgentDebugStartOptions{},
		hostapi.AgentDebugBreakpointSpec{},
		hostapi.AgentDebugBoundary{},
		hostapi.AgentDebugSnapshotView{},
		hostapi.AgentDebugWatchItem{},
		hostapi.PluginsRuntimeStatusRequest{},
		hostapi.PluginsDeclarativeCatalogRequest{},
		hostapi.PluginsDeclarativeDataRequest{},
		hostapi.PluginsDeclarativeActionRequest{},
		hostapi.PluginRuntimeView{},
		hostapi.PluginsRuntimeStatusView{},
		hostapi.PluginActionView{},
		hostapi.PluginContributionView{},
		hostapi.PluginsDeclarativeCatalogView{},
		hostapi.PluginsDeclarativeDataView{},
		hostapi.PluginsDeclarativeActionResult{},
		hostapi.MCPConfigScopeGetRequest{},
		hostapi.MCPConfigRecordUpsertRequest{},
		hostapi.MCPConfigRecordDeleteRequest{},
		hostapi.MCPLiveStatusesRequest{},
		hostapi.MCPLiveToolsRequest{},
		hostapi.MCPLiveRefreshToolsRequest{},
		hostapi.MCPLiveStartRequest{},
		hostapi.MCPLiveStopRequest{},
		hostapi.MCPConfigSecretPatch{},
		hostapi.MCPConfigMaskedValue{},
		hostapi.MCPConfigTool{},
		hostapi.MCPConfigSession{},
		hostapi.MCPConfigRecordPatch{},
		hostapi.MCPConfigRecordView{},
		hostapi.MCPConfigScopeView{},
		hostapi.MCPConfigPersisted{},
		hostapi.MCPConfigReconciledWorkspace{},
		hostapi.MCPConfigReload{},
		hostapi.MCPConfigRecordMutationResult{},
		hostapi.MCPLiveStatusView{},
		hostapi.MCPLiveStatusesView{},
		hostapi.MCPLiveToolView{},
		hostapi.MCPLiveToolsView{},
		hostapi.MCPLiveRefreshResult{},
		hostapi.MCPLiveStopResult{},
		hostapi.SessionImportSourcesRequest{},
		hostapi.SessionImportListRequest{},
		hostapi.SessionImportPreviewRequest{},
		hostapi.SessionImportCommitRequest{},
		hostapi.SessionImportSourceView{},
		hostapi.SessionImportSourcesView{},
		hostapi.SessionImportEntryView{},
		hostapi.SessionImportListView{},
		hostapi.SessionImportChildView{},
		hostapi.SessionImportStats{},
		hostapi.SessionImportPreviewView{},
		hostapi.SessionImportCommitResult{},
		hostapi.TerminalRef{}, hostapi.LSPRef{},
		hostapi.TerminalListRequest{}, hostapi.TerminalStartRequest{}, hostapi.TerminalControlRequest{},
		hostapi.TerminalWriteRequest{}, hostapi.TerminalResizeRequest{}, hostapi.TerminalCloseRequest{},
		hostapi.TerminalOutputRequest{}, hostapi.TerminalView{}, hostapi.TerminalListView{},
		hostapi.TerminalControlResult{}, hostapi.TerminalWriteResult{}, hostapi.TerminalSizeResult{},
		hostapi.TerminalCloseResult{}, hostapi.TerminalOutputItem{},
		hostapi.LSPStatusRequest{}, hostapi.LSPStartRequest{}, hostapi.LSPStopRequest{},
		hostapi.LSPSyncDiskRequest{}, hostapi.LSPDiagnosticsRequest{}, hostapi.LSPWatchRequest{},
		hostapi.LSPServerView{}, hostapi.LSPStatusView{}, hostapi.LSPStopResult{}, hostapi.LSPSyncDiskResult{},
		hostapi.LSPDiagnosticView{}, hostapi.LSPDiagnosticsView{}, hostapi.LSPWatchItem{},
	)
	registerV15(
		hostapi.ContextWindowRequest{}, hostapi.ContextWindowView{},
		hostapi.ContextGraphRequest{}, hostapi.ContextGraphView{},
		hostapi.VerificationGetRequest{}, hostapi.VerificationView{},
		hostapi.RecoveryChildPlanRequest{}, hostapi.RecoveryChildPlanResult{},
		hostapi.RecoveryChildEffectsRequest{}, hostapi.RecoveryChildEffectsResult{},
		hostapi.RecoveryChildInspectionsRequest{}, hostapi.RecoveryChildInspectionsResult{},
		hostapi.RecoveryChildInspectionRequest{}, hostapi.RecoveryChildInspectionResult{},
		hostapi.RecoveryChildReadObservationRequest{}, hostapi.RecoveryChildReadObservationResult{},
		hostapi.RecoveryChildDecisionRequest{}, hostapi.RecoveryChildDecisionResult{},
		hostapi.RecoveryChildInspectRequest{}, hostapi.RecoveryChildInspectResult{},
		hostapi.RecoveryChildReviewRequest{}, hostapi.RecoveryChildReviewResult{},
		hostapi.RecoveryChildReconcileRequest{}, hostapi.RecoveryChildReconcileResult{},
		hostapi.RecoveryChildAuthorizeRequest{}, hostapi.RecoveryChildAuthorizeResult{},
		hostapi.RecoveryChildRecoverRequest{}, hostapi.RecoveryChildRecoverResult{},
		hostapi.SessionMembershipConfirmRequest{}, hostapi.SessionMembershipConfirmResponse{},
		hostapi.WP8SubagentsTreeDetailRequest{}, hostapi.WP8SubagentsTreeDetailResponse{},
		hostapi.WP8PluginsCatalogInspectRequest{}, hostapi.WP8PluginsCatalogInspectResponse{},
		hostapi.WP8ReadScopedRequest{}, hostapi.WP8ReadScopedResponse{},
		hostapi.WP8ChecksSessionDetailRequest{}, hostapi.WP8ChecksSessionDetailResponse{},
		hostapi.WP8TaskContextViewRequest{}, hostapi.WP8TaskContextViewResponse{},
		hostapi.WP8EventsHistorySearchRequest{}, hostapi.WP8EventsHistorySearchResponse{},
		hostapi.WP8WorkspaceStorageHealthRequest{}, hostapi.WP8WorkspaceStorageHealthResponse{},
		hostapi.WP8HubViewRequest{}, hostapi.WP8HubViewResponse{},
		hostapi.WP8HubMessagesRequest{}, hostapi.WP8HubMessagesResponse{},
		hostapi.WP8FilesInventoryRequest{}, hostapi.WP8FilesInventoryResponse{},
		hostapi.WP8FilesRevisionRequest{}, hostapi.WP8FilesRevisionResponse{},
		hostapi.WP8FilesEditDiffRequest{}, hostapi.WP8FilesEditDiffResponse{},
		hostapi.WP8GitStatusRequest{}, hostapi.WP8GitStatusResponse{},
		hostapi.WP8GitPatchRequest{}, hostapi.WP8GitPatchResponse{},
		hostapi.WP8WorktreesInspectRequest{}, hostapi.WP8WorktreesInspectResponse{},
		hostapi.WP8SkillsListRequest{}, hostapi.WP8SkillsListResponse{},
		hostapi.WP8SkillsContentRequest{}, hostapi.WP8SkillsContentResponse{},
	)
	register(
		hostapi.HandshakeRequest{}, hostapi.HandshakeResponse{}, hostapi.DescribeWorkspaceRequest{}, hostapi.WorkspaceView{},
		hostapi.CreateSessionRequest{}, hostapi.SessionView{}, hostapi.ListSessionsRequest{}, hostapi.SessionPage{},
		hostapi.GetSessionRequest{}, hostapi.MessagesRequest{}, hostapi.MessagePage{}, hostapi.UpdateSessionUIRequest{},
		hostapi.DeleteSessionRequest{}, hostapi.DeleteSessionResult{}, hostapi.StartExecutionRequest{}, hostapi.CommandReceipt{},
		hostapi.CancelExecutionRequest{}, hostapi.CancelExecutionResult{}, hostapi.GetExecutionRequest{}, hostapi.RunView{},
		hostapi.ReceiptRequest{}, hostapi.ListJobsRequest{}, hostapi.JobPage{}, hostapi.JobRequest{}, hostapi.JobView{},
		hostapi.JobOutputView{}, hostapi.TaskStateRequest{}, hostapi.TaskStateView{}, hostapi.QueryEventsRequest{},
		hostapi.EventPage{}, hostapi.SubscribeEventsRequest{}, hostapi.StreamItem{}, hostapi.ToolCapabilitiesRequest{},
		hostapi.ToolCapabilityList{}, hostapi.ReadFileRequest{}, hostapi.FileView{}, hostapi.CheckApprovalRequest{},
		hostapi.CheckApprovalView{}, hostapi.ApproveChecksRequest{}, hostapi.PluginsRequest{}, hostapi.PluginCatalogView{},
		hostapi.SubagentTreeRequest{}, hostapi.SubagentTree{},
		// Shapes that are not a method's top-level type.
		hostapi.Error{}, hostapi.CursorExpiredDetails{}, hostapi.EventEnvelope{},
	)
	registerV11(
		hostapi.StopRunRequest{}, hostapi.PreviewStopSubtreeRequest{}, hostapi.StopSubtreeRequest{}, hostapi.StopSubtreeResult{},
		hostapi.StartIntentRequest{}, hostapi.ActiveRunsRequest{}, hostapi.ActiveRunsView{},
		hostapi.EventsHistoryRequest{}, hostapi.EventsHistoryPage{}, hostapi.SubscribeEventsScopedRequest{}, hostapi.ScopedStreamItem{},
		hostapi.ScopedStreamOpen{}, hostapi.EventDetailRequest{}, hostapi.EventDetailView{}, hostapi.CursorResetDetails{},
		hostapi.ApproveCurrentChecksRequest{}, hostapi.SessionChecksRequest{}, hostapi.SessionChecksView{},
		hostapi.AcceptCheckResultRequest{}, hostapi.CheckAcceptanceView{}, hostapi.WorkflowSummaryRequest{}, hostapi.WorkflowView{}, hostapi.ApproveWorkflowGateRequest{},
		hostapi.MessageViewsRequest{}, hostapi.MessageViewsPage{}, hostapi.TaskViewRequest{}, hostapi.TaskView{}, hostapi.TaskResultRequest{}, hostapi.TaskResultView{},
		hostapi.ToolPolicyRequest{}, hostapi.ToolPolicyView{}, hostapi.UpdateToolPolicyRequest{},
	)
	registerV12(hostapi.SessionRow{}, hostapi.SessionRowPage{}, hostapi.SessionPresentationPatched{}, hostapi.StartRefusalDetails{})
	registerV13(hostapi.WorktreeExpectation{}, hostapi.WorktreeRefusalDetails{},
		hostapi.QuarantineListRequest{}, hostapi.QuarantineItemRequest{}, hostapi.QuarantineItemView{},
		hostapi.QuarantineUsageView{}, hostapi.QuarantineVaultView{}, hostapi.QuarantineRestoreResult{})
	registerV13(
		hostapi.IPCCommandMeta{}, hostapi.IPCRequest{}, hostapi.IPCResponse{},
		hostapi.WorkspaceOpenRequest{}, hostapi.WorkspaceOpenView{},
		hostapi.WorkspaceReleaseRequest{}, hostapi.WorkspaceReleaseResult{},
		hostapi.WorkspaceCloseRequest{}, hostapi.WorkspaceCloseResult{},
		hostapi.WorkspaceListRequest{}, hostapi.WorkspaceListView{},
		hostapi.DaemonHealthRequest{}, hostapi.DaemonHealthView{},
		hostapi.DaemonDrainRequest{}, hostapi.DaemonDrainResult{},
		hostapi.ConfigSchemaRequest{}, hostapi.ConfigSchemaView{},
		hostapi.ConfigGetRequest{}, hostapi.ConfigView{},
		hostapi.ConfigPatchRequest{}, hostapi.ConfigPatchResult{},
		hostapi.ConfigTrustSetRequest{}, hostapi.ConfigTrustSetResult{},
		hostapi.CredentialsStatusRequest{}, hostapi.CredentialsStatusView{},
		hostapi.CredentialsSetRequest{}, hostapi.CredentialsDeleteRequest{}, hostapi.CredentialsMutationResult{},
		hostapi.MCPConfigGetRequest{}, hostapi.MCPConfigUpdateRequest{}, hostapi.MCPConfigView{},
		hostapi.PluginsDesiredUpdateRequest{}, hostapi.PluginsDesiredUpdateResult{},
		hostapi.AcknowledgeReceiptRequest{}, hostapi.AcknowledgeReceiptResult{},
	)
	registerV14(
		hostapi.WriteFileLeaseAcquireRequest{}, hostapi.WriteFileLeaseRenewRequest{}, hostapi.WriteFileLeaseReleaseRequest{},
		hostapi.WriteFileLeaseView{}, hostapi.WriteFileLeaseReleaseResult{},
		hostapi.WriteFileCASRequest{}, hostapi.WriteFileCASResult{}, hostapi.FileWriteConflictDetails{},
		hostapi.GitDiffPairRequest{}, hostapi.GitDiffPairSideView{}, hostapi.GitDiffPairView{},
	)
	codes := hostapi.Codes()
	names := make([]string, len(codes))
	for i, c := range codes {
		names[i] = string(c)
	}
	openEnums[reflect.TypeOf(hostapi.Code(""))] = names
}

// openEnums are the string enums of v1 with their defined values. They are open: a client must accept
// a value it does not know and treat it conservatively (unknown status is not terminal, unknown job
// state may be active, unknown code follows its retry class or INTERNAL's).
var openEnums = map[reflect.Type][]string{
	reflect.TypeOf(hostapi.SessionStatus("")): {"created", "running", "waiting_gate", "interrupted", "failed", "completed"},
	reflect.TypeOf(hostapi.JobState("")):      {"queued", "running", "completed", "failed", "timed_out", "cancelled", "outcome_unknown"},
	reflect.TypeOf(hostapi.ReceiptPhase("")):  {"rejected", "admitted", "settled"},
	reflect.TypeOf(hostapi.Outcome("")):       {"succeeded", "failed", "cancelled", "outcome_unknown"},
	reflect.TypeOf(hostapi.Policy("")):        {"read-only", "workspace", "full"},
	reflect.TypeOf(hostapi.Retry("")):         {"never", "same_command", "after_refresh", "after_reconcile"},
	reflect.TypeOf(hostapi.StartRefusalReason("")): {
		string(hostapi.StartUnknownModel), string(hostapi.StartModelWithoutTools), string(hostapi.StartUnknownAgent),
		string(hostapi.StartAgentIneligible), string(hostapi.StartInvalidEffort), string(hostapi.StartIntentUnsupported),
		string(hostapi.StartPolicyChanged), string(hostapi.StartInvalidConfig), string(hostapi.StartCredentialMissing), string(hostapi.StartRetiredConfig),
	},
	reflect.TypeOf(hostapi.WorktreeRefusalReason("")): {
		string(hostapi.WorktreeRefusalDirty), string(hostapi.WorktreeRefusalUnapplied), string(hostapi.WorktreeRefusalIgnored),
		string(hostapi.WorktreeRefusalOwnership), string(hostapi.WorktreeRefusalBorrowed), string(hostapi.WorktreeRefusalChanged),
		string(hostapi.WorktreeRefusalDiscardStale), string(hostapi.WorktreeRefusalUnbindable), string(hostapi.WorktreeRefusalDependents),
		string(hostapi.WorktreeRefusalVaultFull), string(hostapi.WorktreeRefusalVaultUnaccountable), string(hostapi.WorktreeRefusalAutoMoveUnsupported),
		string(hostapi.WorktreeRefusalRegistrationPending),
	},
	reflect.TypeOf(hostapi.FileWriteConflictReason("")): {
		string(hostapi.FileWriteConflictStaleRevision), string(hostapi.FileWriteConflictAlreadyExists),
		string(hostapi.FileWriteConflictExternalModification), string(hostapi.FileWriteConflictLeaseConflict),
		string(hostapi.FileWriteConflictLeaseExpired), string(hostapi.FileWriteConflictLeaseScopeMismatch),
		string(hostapi.FileWriteConflictBinaryFile), string(hostapi.FileWriteConflictNotUTF8),
		string(hostapi.FileWriteConflictUnsupportedFilesystem), string(hostapi.FileWriteConflictOutcomeUnknown),
	},
	reflect.TypeOf(hostapi.GitDiffPairMode("")): {
		string(hostapi.GitDiffPairStaged), string(hostapi.GitDiffPairUnstaged), string(hostapi.GitDiffPairHeadToWorktree),
	},
	reflect.TypeOf(hostapi.GitDiffPairSideKind("")): {
		string(hostapi.GitDiffSideHead), string(hostapi.GitDiffSideIndex), string(hostapi.GitDiffSideWorktree),
	},
	reflect.TypeOf(hostapi.GitDiffPairSideState("")): {
		string(hostapi.GitDiffSideComplete), string(hostapi.GitDiffSideMissing), string(hostapi.GitDiffSideBinary),
		string(hostapi.GitDiffSideTooLarge), string(hostapi.GitDiffSideOmitted), string(hostapi.GitDiffSideUnmerged),
	},
	reflect.TypeOf(hostapi.Code("")): nil, // filled from Codes()
}

var (
	timeType = reflect.TypeOf(time.Time{})
	rawType  = reflect.TypeOf(json.RawMessage{})
)

// HP-G01: the contract never exposes a Core type. Every reachable field type is this package's own, a
// basic kind, time.Time or json.RawMessage; no pointer to an Engine, store, database, provider or an
// internal state structure can be named by a client.
func TestDTOsExposeNoCoreTypes(t *testing.T) {
	seen := map[reflect.Type]bool{}
	var walk func(path string, typ reflect.Type)
	walk = func(path string, typ reflect.Type) {
		switch typ.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array:
			if typ == rawType {
				return
			}
			walk(path, typ.Elem())
			return
		case reflect.Map:
			walk(path+"[key]", typ.Key())
			walk(path+"[]", typ.Elem())
			return
		case reflect.Interface, reflect.Func, reflect.Chan, reflect.UnsafePointer, reflect.Uintptr, reflect.Complex64, reflect.Complex128:
			t.Fatalf("%s: kind %s cannot be part of a wire contract", path, typ.Kind())
		}
		if typ == timeType {
			return
		}
		if pkg := typ.PkgPath(); pkg != "" && pkg != "github.com/edynasty/LumenCortex/hostapi" {
			t.Fatalf("%s: type %s comes from %s", path, typ, pkg)
		}
		if typ.Kind() != reflect.Struct || seen[typ] {
			return
		}
		seen[typ] = true
		for i := 0; i < typ.NumField(); i++ {
			f := typ.Field(i)
			if !f.IsExported() {
				t.Fatalf("%s.%s: unexported field in a DTO", path, f.Name)
			}
			if f.Tag.Get("json") == "" || f.Tag.Get("json") == "-" {
				t.Fatalf("%s.%s: DTO field without a JSON name", path, f.Name)
			}
			walk(path+"."+f.Name, f.Type)
		}
	}
	for _, m := range hostapi.Catalog() {
		for _, name := range []string{m.Request, m.Response} {
			typ, ok := dtos[name]
			if !ok {
				t.Fatalf("catalog method %s names unregistered type %s", m.Name, name)
			}
			walk(name, typ)
		}
	}
	for name, typ := range dtos {
		walk(name, typ)
	}
}

// hostapi and hostclient compile against the standard library and hostapi only, so a host built on
// them cannot reach Core internals and keeps compiling when Core moves behind a daemon.
func TestContractPackagesImportOnlyTheStandardLibrary(t *testing.T) {
	for dir, allowed := range map[string][]string{".": nil, "../hostclient": {"github.com/edynasty/LumenCortex/hostapi"}} {
		pkg, err := build.ImportDir(dir, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range pkg.Imports {
			first, _, _ := strings.Cut(imp, "/")
			if !strings.Contains(first, ".") {
				continue // standard library
			}
			ok := false
			for _, a := range allowed {
				ok = ok || imp == a
			}
			if !ok {
				t.Fatalf("%s imports %s", pkg.ImportPath, imp)
			}
		}
	}
}

// The catalog is closed and consistent: unique names, known kinds, every method's capability supported,
// no capability both supported and unsupported, and every code with a fixed retry class and message.
func TestCatalogIsConsistent(t *testing.T) {
	names := map[string]bool{}
	supported := map[string]bool{}
	for _, c := range hostapi.SupportedCapabilities() {
		supported[c] = true
	}
	for _, m := range hostapi.Catalog() {
		if names[m.Name] {
			t.Fatalf("duplicate method %s", m.Name)
		}
		names[m.Name] = true
		if m.Kind != hostapi.KindQuery && m.Kind != hostapi.KindCommand && m.Kind != hostapi.KindStream {
			t.Fatalf("%s: kind %q", m.Name, m.Kind)
		}
		if !supported[m.Capability] || (m.Since != "1.0" && m.Since != "1.1" && m.Since != "1.2" && m.Since != "1.3" && m.Since != "1.4" && m.Since != "1.5" && m.Since != "1.6" && m.Since != "1.7" && m.Since != "1.8" && m.Since != "1.10" && m.Since != "1.11" && m.Since != "1.12" && m.Since != "1.14" && m.Since != "1.15" && m.Since != "1.16" && m.Since != "1.17" && m.Since != "1.18" && m.Since != "1.19" && m.Since != "1.20" && m.Since != "1.21" && m.Since != "1.22" && m.Since != "1.23" && m.Since != "1.24" && m.Since != "1.25") {
			t.Fatalf("%s: capability %s since %s", m.Name, m.Capability, m.Since)
		}
		if got, ok := hostapi.LookupMethod(m.Name); !ok || got != m {
			t.Fatalf("lookup %s", m.Name)
		}
	}
	for c, reason := range hostapi.UnsupportedCapabilities() {
		if supported[c] || reason == "" {
			t.Fatalf("capability %s is both supported and unsupported, or has no reason", c)
		}
	}
	for _, c := range hostapi.Codes() {
		e := hostapi.NewError(c, "")
		if e.Message == "" || e.Retry != c.DefaultRetry() || e.Retry == "" {
			t.Fatalf("code %s: %+v", c, e)
		}
	}
	if hostapi.Code("FUTURE_CODE").Known() {
		t.Fatal("an unknown code is known")
	}
	if c := hostapi.CodeOf(os.ErrNotExist); c != hostapi.CodeInternal {
		t.Fatalf("a foreign error maps to %s", c)
	}
}

// Unknown enum values are tolerated and handled conservatively.
func TestUnknownEnumValuesAreConservative(t *testing.T) {
	if s := hostapi.SessionStatus("paused"); s.Known() || s.Terminal() {
		t.Fatal("an unknown session status is known or terminal")
	}
	if s := hostapi.JobState("suspended"); s.Known() || !s.Active() {
		t.Fatal("an unknown job state is known or inactive")
	}
	var v hostapi.SessionView
	if err := json.Unmarshal([]byte(`{"sessionId":"s","status":"paused","goal":"g","kind":"fork","futureField":{"x":1}}`), &v); err != nil {
		t.Fatalf("a response with unknown fields and values does not decode: %v", err)
	}
	if v.Status != "paused" || v.Kind != "fork" {
		t.Fatalf("decoded %+v", v)
	}
}

// Keep the original 1.1 and 1.6 wire fixtures frozen. An explicit off survives
// decoding exactly like priority; it must not collapse into inheritance.
func TestStartServiceTierWire(t *testing.T) {
	for name, fixture := range map[string]string{
		"StartIntentRequest":     `{"scope":{"workspaceId":"w","sessionId":"s"},"commandNamespace":"ns","commandId":"c","serviceTier":"priority","mode":"interactive"}`,
		"DebugAgentStartRequest": `{"scope":{"workspaceId":"w","sessionId":"s"},"attachmentId":"a","intent":{"mode":"interactive","serviceTier":"none"},"debug":{}}`,
	} {
		dto := reflect.New(dtos[name]).Interface()
		if err := json.Unmarshal([]byte(fixture), dto); err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(dto)
		var got, want any
		if err != nil || json.Unmarshal(raw, &got) != nil || json.Unmarshal([]byte(fixture), &want) != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %s, want %s: %v", name, raw, fixture, err)
		}
	}
}

// HP-G02/HP-G05: the machine-readable schema is generated from the Go DTOs and must equal the committed
// file. A change to any DTO, enum, code, method or limit fails here until the schema is regenerated
// with -update-schema and the diff reviewed.
func TestSchemaMatchesTheDTOs(t *testing.T) {
	for _, spec := range []struct {
		path  string
		minor int
	}{{schemaPath, 0}, {schemaV11Path, 1}, {schemaV12Path, 2}, {schemaV13Path, 3}, {schemaV14Path, 4}, {schemaV15Path, 5}, {schemaV16Path, 6}, {"schema/host-api-v1.7.json", 7}, {"schema/host-api-v1.8.json", 8}, {"schema/host-api-v1.9.json", 9}, {"schema/host-api-v1.10.json", 10}, {"schema/host-api-v1.11.json", 11}, {"schema/host-api-v1.12.json", 12}, {"schema/host-api-v1.13.json", 13}, {"schema/host-api-v1.14.json", 14}, {"schema/host-api-v1.15.json", 15}, {"schema/host-api-v1.16.json", 16}, {"schema/host-api-v1.17.json", 17}, {"schema/host-api-v1.18.json", 18}, {"schema/host-api-v1.19.json", 19}, {"schema/host-api-v1.20.json", 20}, {"schema/host-api-v1.21.json", 21}, {"schema/host-api-v1.22.json", 22}, {"schema/host-api-v1.23.json", 23}, {"schema/host-api-v1.24.json", 24}, {"schema/host-api-v1.25.json", 25}} {
		t.Run(spec.path, func(t *testing.T) {
			got, err := json.MarshalIndent(generateSchema(spec.minor), "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, '\n')
			if *updateSchema && spec.minor == hostapi.APIMinor {
				if err := os.WriteFile(spec.path, got, 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(spec.path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("%s is out of date with the DTOs", spec.path)
			}
		})
	}
}

func generateSchema(minor int) map[string]any {
	legacy := minor == 0
	requests := map[string]bool{"Scope": true, "Preconditions": true, "WorktreeDiscard": true}
	if minor >= 6 {
		for _, name := range []string{
			"DebugDAPRef", "DebugDAPBreakpointSpec", "AgentDebugStartIntent", "AgentDebugStartOptions",
			"AgentDebugBreakpointSpec", "MCPConfigRecordPatch", "MCPConfigSecretPatch", "MCPConfigTool", "MCPConfigSession",
		} {
			requests[name] = true
		}
	}
	methods := make([]hostapi.Method, 0)
	supported := map[string]bool{hostapi.CapReceiptsProcess: true}
	if minor >= 2 {
		supported[hostapi.CapStartRefusals] = true
	}
	if minor >= 3 {
		supported[hostapi.CapSessionDeleteConfirm] = true
		requests["WorktreeExpectation"] = true
		supported[hostapi.CapReceiptsDurable] = true
	}
	for _, m := range hostapi.Catalog() {
		if !hostapi.MethodAvailableAt(m, minor) {
			continue
		}
		methods = append(methods, m)
		requests[m.Request] = true
		supported[m.Capability] = true
	}
	if !legacy {
		requests["ExecutionLimits"], requests["StopTarget"] = true, true
	}
	if minor >= 3 {
		requests["IPCCommandMeta"], requests["IPCRequest"] = true, true
	}
	if minor >= 5 {
		supported[hostapi.CapRecoveryChild] = true
		supported[hostapi.CapSessionContextExperience] = true
		requests["RecoveryCommandRef"] = true
	}
	if minor >= 6 {
		requests["EvalInput"], requests["NotebookCellInput"] = true, true
	}
	if minor >= 7 {
		for _, name := range v17NestedRequests {
			requests[name] = true
		}
	}
	if minor >= 8 {
		requests["ProviderProbeDraft"] = true
	}
	if minor >= 10 {
		requests["HarnessSetting"] = true
	}
	if minor >= 16 {
		requests["GoalAcceptance"], requests["CampaignLimits"] = true, true
	}
	if minor >= 21 {
		for _, name := range []string{"Candidate", "PinnedCheck", "PathPin", "IgnoreDecision", "ReadOnlyDep", "WorkOrderSpecV2", "DispatchLimitsV2"} {
			requests[name] = true
		}
	}
	if minor >= 18 {
		requests["WorkOrderSpec"], requests["DispatchLimits"] = true, true
	}
	supportedNames := make([]string, 0, len(supported))
	for s := range supported {
		supportedNames = append(supportedNames, s)
	}
	sort.Strings(supportedNames)
	codes := hostapi.Codes()
	codeSpecs := make([]map[string]string, 0, len(codes))
	for _, c := range codes {
		codeSpecs = append(codeSpecs, map[string]string{"code": string(c), "retry": string(c.DefaultRetry()), "message": hostapi.NewError(c, "").Message})
	}
	defs := map[string]any{}
	var define func(typ reflect.Type) map[string]any
	define = func(typ reflect.Type) map[string]any {
		if typ == timeType {
			return map[string]any{"type": "string", "format": "date-time"}
		}
		if typ == rawType {
			return map[string]any{"description": "any JSON value"}
		}
		if values, ok := openEnums[typ]; ok {
			return map[string]any{"type": "string", "x-open-enum": values}
		}
		switch typ.Kind() {
		case reflect.Pointer:
			return define(typ.Elem())
		case reflect.Slice, reflect.Array:
			return map[string]any{"type": "array", "items": define(typ.Elem())}
		case reflect.Map:
			return map[string]any{"type": "object", "additionalProperties": define(typ.Elem())}
		case reflect.String:
			return map[string]any{"type": "string"}
		case reflect.Bool:
			return map[string]any{"type": "boolean"}
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			return map[string]any{"type": "integer"}
		case reflect.Float32, reflect.Float64:
			return map[string]any{"type": "number"}
		case reflect.Struct:
			name := typ.Name()
			if _, ok := defs[name]; !ok {
				defs[name] = nil // reserve against recursion
				props := map[string]any{}
				var required []string
				for i := 0; i < typ.NumField(); i++ {
					f := typ.Field(i)
					jname, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
					if legacy && isV11Field(name, jname) {
						continue
					}
					if minor < 3 && isV13Field(name, jname) {
						continue
					}
					if minor < 4 && isV14Field(name, jname) {
						continue
					}
					if minor < 20 && name == "WorkspaceView" && jname == "stateRevision" {
						continue
					}
					if (name == "StartIntentRequest" || name == "AgentDebugStartIntent") && jname == "serviceTier" {
						if minor >= hostapi.StartServiceTierMinor {
							props[jname] = map[string]any{"type": "string", "enum": []string{"", "none", "priority"}}
						}
						continue
					}
					if minor < 12 && name == "HarnessView" && jname == "settings" {
						continue
					}
					if minor < 11 && isV111Field(name, jname) {
						continue
					}
					if minor < 9 && name == "MessageViewEntry" && jname == "displayThought" {
						continue
					}
					if minor < 10 && isV110Field(name, jname) {
						continue
					}
					if minor < 8 && name == "RecoveryPlanEntry" && jname == "worktreeDigest" {
						continue
					}
					if minor < 25 && name == "EnvelopeSpec" && jname == "allowSeatManagement" {
						continue
					}
					props[jname] = define(f.Type)
					if v125DTOs[name] {
						v125Constraints(name, jname, props[jname].(map[string]any))
					}
					if v124DTOs[name] {
						v124Constraints(jname, props[jname].(map[string]any))
					}
					if v123DTOs[name] {
						v123Constraints(name, jname, props[jname].(map[string]any))
						if minor >= 25 && jname == "maxCognitionMode" {
							props[jname] = map[string]any{"type": "string", "enum": []string{"disabled", "read_only", "read_propose"}}
						}
					}
					if v122DTOs[name] && requests[name] {
						v122Constraints(name, jname, props[jname].(map[string]any))
					}
					if v121DTOs[name] && requests[name] {
						v121Constraints(name, jname, props[jname].(map[string]any))
					}
					if v120DTOs[name] && requests[name] {
						v120Constraints(name, jname, props[jname].(map[string]any))
					}
					if v118DTOs[name] && requests[name] {
						v118Constraints(jname, props[jname].(map[string]any))
					}
					if v117DTOs[name] && requests[name] {
						v117Constraints(name, jname, props[jname].(map[string]any))
					}
					if v116DTOs[name] && requests[name] {
						v116Constraints(name, jname, props[jname].(map[string]any))
					}
					if v115DTOs[name] && requests[name] && f.Type.Kind() == reflect.String {
						p := props[jname].(map[string]any)
						if jname == "content" {
							p["x-max-utf8-bytes"] = hostapi.MaxBotMemoryBytes
						} else if !strings.Contains(opts, "omitempty") {
							p["minLength"] = 1
						}
					}
					if minor >= 14 {
						switch name + "." + jname {
						case "GitHistoryRequest.limit":
							props[jname] = map[string]any{"type": "integer", "minimum": 1, "maximum": hostapi.MaxPageItems}
						case "GitHistoryRequest.ref":
							props[jname] = map[string]any{"type": "string", "pattern": `^(refs/(heads|remotes)/.+)?$`, "x-max-utf8-bytes": 1024}
						case "GitCommitDetailRequest.hash":
							props[jname] = map[string]any{"type": "string", "pattern": `^([0-9a-f]{40}|[0-9a-f]{64})$`}
						}
					}
					if minor >= 10 && requests[name] {
						v110Constraints(minor, name, jname, props[jname].(map[string]any))
					}
					if minor >= 7 && requests[name] && v17DTOs[name] {
						v17Constraints(name, jname, props[jname].(map[string]any))
					}
					if minor >= 6 && requests[name] && v16DTOs[name] {
						if schema := wp2Constraint(name, jname); schema != nil {
							props[jname] = schema
						}
						if schema := wp3Constraint(name, jname); schema != nil {
							props[jname] = schema
						}
					}
					if minor >= 5 {
						if f.Type.Kind() == reflect.Pointer && !strings.Contains(opts, "omitempty") && (v15DTOs[name] || name == "RecoveryCurrentEffect" || name == "ContextTokens" || name == "ContextSegment") {
							props[jname] = map[string]any{"anyOf": []any{props[jname], map[string]any{"type": "null"}}}
						}
						if strings.HasPrefix(name, "Recovery") {
							switch jname {
							case "runEpoch", "resultEpoch":
								props[jname] = map[string]any{"type": "string", "pattern": "^[1-9][0-9]{0,18}$"}
							case "subjectRevision", "expectedEvidenceDigest", "confirmWorktreeDigest", "evidenceDigest", "worktreeDigest":
								props[jname] = map[string]any{"type": "string", "pattern": "^sha256:[0-9a-f]{64}$"}
							case "parentId", "runId", "executionId", "recordId", "inspectionId", "requestId":
								props[jname] = map[string]any{"type": "string", "pattern": "^[A-Za-z0-9._:-]{1,128}$"}
							case "limit":
								props[jname] = map[string]any{"type": "integer", "minimum": 0, "maximum": 100}
							case "action":
								if name == "RecoveryChildAuthorizeRequest" {
									props[jname] = map[string]any{"const": "resume"}
								} else {
									props[jname] = map[string]any{"enum": []string{"resume", "abandon", "restart", "re-explore"}}
								}
							case "disposition":
								props[jname] = map[string]any{"enum": []string{"acknowledge", "request_repair", "request_authorization"}}
							}
						}
						if name == "SessionMembershipConfirmRequest" && jname == "sessionIds" {
							props[jname] = map[string]any{"type": "array", "minItems": 1, "maxItems": 50, "uniqueItems": true, "items": map[string]any{"type": "string", "minLength": 1, "maxLength": 128, "x-max-utf8-bytes": 128}}
						}
					}
					if !legacy && name == "ExecutionLimits" {
						maximum := int64(hostapi.MaxIntentCount)
						if jname == "tokenBudget" {
							maximum = hostapi.MaxIntentTokenBudget
						}
						if jname == "costLimit" {
							maximum = hostapi.MaxIntentCostMicrosUSD
						}
						props[jname] = map[string]any{"type": "integer", "minimum": 1, "maximum": maximum}
					}
					if !legacy && name == "StartIntentRequest" && jname == "mode" {
						props[jname] = map[string]any{"type": "string", "enum": []string{hostapi.ModeInteractive, hostapi.ModeNonInteractive}}
					}
					if !strings.Contains(opts, "omitempty") {
						required = append(required, jname)
					}
				}
				sort.Strings(required)
				d := map[string]any{"type": "object", "properties": props, "required": required}
				if requests[name] {
					// Requests are decoded strictly: an unknown field is INVALID_ARGUMENT.
					d["additionalProperties"] = false
				}
				if v116DTOs[name] && requests[name] {
					v116ObjectConstraints(name, d)
				}
				if v117DTOs[name] && requests[name] {
					v117ObjectConstraints(name, d)
				}
				defs[name] = d
			}
			return map[string]any{"$ref": "#/$defs/" + name}
		}
		panic("unsupported kind " + typ.Kind().String())
	}
	names := make([]string, 0, len(dtos))
	for name := range dtos {
		if (legacy && v11DTOs[name]) || (minor < 2 && v12DTOs[name]) || (minor < 3 && v13DTOs[name]) || (minor < 4 && v14DTOs[name]) || (minor < 5 && v15DTOs[name]) || (minor < 6 && v16DTOs[name]) || (minor < 7 && v17DTOs[name]) || (minor < 8 && v18DTOs[name]) || (minor < 10 && v110DTOs[name]) || (minor < 11 && v111DTOs[name]) || (minor < 12 && v112DTOs[name]) || (minor < 14 && v114DTOs[name]) || (minor < 15 && v115DTOs[name]) || (minor < 16 && v116DTOs[name]) || (minor < 17 && v117DTOs[name]) || (minor < 18 && v118DTOs[name]) || (minor < 19 && v119DTOs[name]) || (minor < 20 && v120DTOs[name]) || (minor < 21 && v121DTOs[name]) || (minor < 22 && v122DTOs[name]) || (minor < 23 && v123DTOs[name]) || (minor < 24 && v124DTOs[name]) || (minor < 25 && v125DTOs[name]) {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		define(dtos[name])
	}
	unsupported := hostapi.UnsupportedCapabilities()
	if minor < 7 {
		unsupported[hostapi.CapTaskStateEdit] = hostapi.LegacyV17Reason(hostapi.CapTaskStateEdit)
	}
	if minor < 5 {
		unsupported[hostapi.CapRecoveryChild] = hostapi.LegacyRecoveryChildReason
	}
	if minor < 6 {
		for _, c := range hostapi.SupportedCapabilities() {
			if reason := hostapi.LegacyV16Reason(c); reason != "" {
				unsupported[c] = reason
			}
		}
	}
	if minor < 3 {
		// Frozen v1.0, v1.1 and v1.2 schemas listed HP-P2 capabilities as unsupported.
		unsupported[hostapi.CapReceiptsDurable] = "HP-P2: durable admission receipts"
		unsupported[hostapi.CapDaemonDetach] = "HP-P2: local daemon host"
		unsupported[hostapi.CapConfiguration] = "not in Host API v1"
	}
	if minor < 4 {
		// Frozen v1.0, v1.1, v1.2 and v1.3 schemas listed CapFilesWriteCAS as unsupported.
		unsupported[hostapi.CapFilesWriteCAS] = "not in Host API v1 (CORE-REQ-02 writes are not implemented in Core)"
	}
	unsupportedNames := make([]string, 0, len(unsupported))
	for name := range unsupported {
		if minor < 3 && name == hostapi.CapQuarantineRestore {
			continue
		}
		unsupportedNames = append(unsupportedNames, name)
	}
	sort.Strings(unsupportedNames)
	unsupportedList := make([]map[string]string, 0, len(unsupported))
	for _, name := range unsupportedNames {
		unsupportedList = append(unsupportedList, map[string]string{"name": name, "reason": unsupported[name]})
	}
	id := [...]string{hostapi.SchemaID, hostapi.SchemaV11ID, hostapi.SchemaV12ID, hostapi.SchemaV13ID, hostapi.SchemaV14ID, hostapi.SchemaV15ID, hostapi.SchemaV16ID, hostapi.SchemaV17ID, hostapi.SchemaV18ID, hostapi.SchemaV19ID, hostapi.SchemaV110ID, hostapi.SchemaV111ID, hostapi.SchemaV112ID, hostapi.SchemaV113ID, hostapi.SchemaV114ID, hostapi.SchemaV115ID, hostapi.SchemaV116ID, hostapi.SchemaV117ID, hostapi.SchemaV118ID, hostapi.SchemaV119ID, hostapi.SchemaV120ID, hostapi.SchemaV121ID, hostapi.SchemaV122ID, hostapi.SchemaV123ID, hostapi.SchemaV124ID, hostapi.SchemaV125ID}[minor]
	version := [...]string{"1.0", "1.1", "1.2", "1.3", "1.4", "1.5", "1.6", "1.7", "1.8", "1.9", "1.10", "1.11", "1.12", "1.13", "1.14", "1.15", "1.16", "1.17", "1.18", "1.19", "1.20", "1.21", "1.22", "1.23", "1.24", "1.25"}[minor]
	transports := []string{hostapi.TransportEmbedded}
	durability := []string{hostapi.ReceiptDurabilityProcess}
	if minor >= 3 {
		transports = []string{hostapi.TransportEmbedded, hostapi.TransportDaemon}
		durability = []string{hostapi.ReceiptDurabilityProcess, hostapi.ReceiptDurabilityDurable}
	}
	return map[string]any{
		"$schema":    "https://json-schema.org/draft/2020-12/schema",
		"$id":        id,
		"hostApi":    version,
		"methods":    methods,
		"errors":     codeSpecs,
		"limits":     map[string]int{"maxRequestBytes": hostapi.MaxRequestBytes, "maxMessageContentBytes": hostapi.MaxMessageContentBytes, "maxPageBytes": hostapi.MaxPageBytes, "maxPageItems": hostapi.MaxPageItems, "maxEventDataBytes": hostapi.MaxEventDataBytes},
		"events":     map[string]any{"supportedSchema": hostapi.SupportedEventSchema, "reliability": []string{hostapi.ReliabilityDurable, hostapi.ReliabilityLive}, "streamItemKinds": []string{hostapi.StreamEvent, hostapi.StreamGap}},
		"transports": transports,
		"capabilities": map[string]any{
			"supported":   supportedNames,
			"unsupported": unsupportedList,
		},
		"receiptDurability": durability,
		"$defs":             defs,
	}
}

func isV11Field(dto, name string) bool {
	switch dto {
	case "CommandReceipt":
		return name == "sessionEpoch" || name == "settlementKind" || name == "effectiveIntent"
	case "CheckApprovalView":
		return name == "approvalRevision"
	case "TaskStateView":
		return name == "notificationsTruncated"
	}
	return false
}

func isV13Field(dto, name string) bool {
	switch dto {
	case "DeleteSessionRequest":
		return name == "expect" || name == "requiredCapabilities"
	case "DeleteSessionResult":
		return name == "ignoredFiles" || name == "quarantined" || name == "quarantineId"
	}
	return false
}

func isV14Field(dto, name string) bool {
	if name == "resourceRevision" {
		switch dto {
		case "WorkspaceView", "SessionView", "RunView", "TaskView", "TaskStateView", "EventEnvelope":
			return true
		}
	}
	switch dto {
	case "SessionView":
		return name == "contentOmitted" || name == "omittedFields" || name == "originalBytes"
	case "RunView":
		return name == "owner"
	case "ObservedRun":
		return name == "activeHere" || name == "owner"
	}
	return false
}
