// Package host is the Host Facade of LumenCortex Core (ADR-0026, HP-P1/HP-P2): it serves the
// Stable Host Contract v1 (package hostapi) over the existing Engine and RunSupervisor.
//
// Embedded is the in-process adapter a trusted Go host such as Desktop uses today. It wraps a single
// WorkspaceFacade and a single GrantGate, owning no runtime state beyond process-scoped command
// receipts: sessions, runs, jobs, Task State, events, approvals, capabilities and plugins are read
// from and written through the same Core calls a host makes directly, so there is exactly one
// runtime, one store and one recovery system.
//
// Embedded is not a daemon. A run it starts lives in the host process and ends when the host closes
// its supervisor or Engine, exactly as a direct RunSupervisor.Start does; daemon.detach.v1 is
// reported Supported=false on Embedded.
package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

// Principal is the authenticated identity of the host using this server. It is configured by the
// trusted embedding code or local daemon auth store, never read from a request: approvals record it
// as their actor.
type Principal struct {
	// Name is recorded as the actor of approvals (1-40 bytes).
	Name string
}

// IntentAuthority is the maximum authority this principal may request with startIntent.
// Nil configuration means read-only and no delegation for the additive surface.
type IntentAuthority struct {
	Policy     hostapi.Policy
	Delegation string
}

// Config configures an Embedded server.
type Config struct {
	Engine     *runtime.Engine
	Supervisor *runtime.RunSupervisor
	Principal  Principal
	// Grants are the capabilities the principal may use. nil grants every supported capability (the
	// trusted in-process host); an empty, non-nil slice grants none but the handshake.
	Grants []string
	// ProductVersion is reported by the handshake; empty reports the Engine's version.
	ProductVersion  string
	IntentAuthority *IntentAuthority
}

// maxReceipts bounds the receipt table of one command namespace; reaching it rotates the namespace.
const maxReceipts = 4096

// Embedded serves Host API v1 in process. It implements hostapi.Transport.
type Embedded struct {
	facade *WorkspaceFacade
	gate   *GrantGate
	cc     CallContext
	// pin is the negotiated minor plus one; zero means no handshake has succeeded.
	pin atomic.Int32
}

var _ hostapi.Transport = (*Embedded)(nil)

// NormalizeIntentAuthority validates and applies defaults to an IntentAuthority ceiling.
func NormalizeIntentAuthority(cfg *IntentAuthority) (IntentAuthority, error) {
	authority := IntentAuthority{Policy: hostapi.PolicyReadOnly, Delegation: "none"}
	if cfg != nil {
		authority = *cfg
		if authority.Policy == "" {
			authority.Policy = hostapi.PolicyReadOnly
		}
		if authority.Delegation == "" {
			authority.Delegation = "none"
		}
	}
	switch authority.Policy {
	case hostapi.PolicyReadOnly, hostapi.PolicyWorkspace, hostapi.PolicyFull:
	default:
		return IntentAuthority{}, errors.New("host: invalid intent policy ceiling")
	}
	switch authority.Delegation {
	case "none", "propose", "isolated":
	default:
		return IntentAuthority{}, errors.New("host: invalid intent delegation ceiling")
	}
	return authority, nil
}

// NewEmbedded builds an Embedded server over an open Engine and its supervisor. Closing the server
// does not close either: their owner does.
func NewEmbedded(cfg Config) (*Embedded, error) {
	if n := len(cfg.Principal.Name); n == 0 || n > 40 {
		return nil, errors.New("host: Principal.Name must be 1-40 bytes")
	}
	authority, err := NormalizeIntentAuthority(cfg.IntentAuthority)
	if err != nil {
		return nil, err
	}
	facade, err := NewWorkspaceFacade(FacadeConfig{
		Engine:         cfg.Engine,
		Supervisor:     cfg.Supervisor,
		ProductVersion: cfg.ProductVersion,
	})
	if err != nil {
		return nil, err
	}
	gate := NewGrantGate(embeddedGrants(cfg.Grants), nil)
	return &Embedded{
		facade: facade,
		gate:   gate,
		cc: CallContext{
			ClientID:            "embedded",
			Principal:           cfg.Principal,
			IntentAuthority:     authority,
			Gate:                gate,
			AllowEmbeddedLegacy: true,
			TransportKind:       hostapi.TransportEmbedded,
			WireProtocol:        "",
			ServerInstanceID:    facade.instanceID,
		},
	}, nil
}

// SetGrants replaces the principal's grants atomically and drains every in-flight effect admitted
// under an older generation. It must not be called from inside a guarded effect.
func (h *Embedded) SetGrants(grants []string) { h.gate.SetGrants(embeddedGrants(grants)) }

// Preserve the trusted legacy surface, but never opt a caller into 1.5 by omission.
func embeddedGrants(grants []string) []string {
	if grants != nil {
		return grants
	}
	var legacy []string
	for _, c := range hostapi.SupportedCapabilities() {
		if !hostapi.IsBotCapability(c) && c != hostapi.CapGitHistory && c != hostapi.CapExternalHarness && c != hostapi.CapRecoveryChild && !hostapi.IsV15AddedCapability(c) && !hostapi.IsV16ExplicitCapability(c) && !hostapi.IsV17ExplicitCapability(c) {
			legacy = append(legacy, c)
		}
	}
	return legacy
}

// Close ends the server's streams and refuses further calls with SERVER_DRAINING, then waits for
// already admitted effects to leave. Runs it started keep running under their supervisor.
func (h *Embedded) Close() error {
	_ = h.facade.Close()
	h.gate.Close()
	return nil
}

// WorkspaceID is the opaque id of the server's workspace.
func (h *Embedded) WorkspaceID() string { return h.facade.WorkspaceID() }

// Diagnostic returns the internal error a DiagnosticID names, for the host's own logs.
func (h *Embedded) Diagnostic(id string) (string, bool) { return h.facade.Diagnostic(id) }

// Call implements hostapi.Transport.
func (h *Embedded) Call(ctx context.Context, method string, request json.RawMessage) (json.RawMessage, error) {
	cc := h.callContext()
	if method != hostapi.MethodHandshake {
		return h.facade.Call(ctx, &cc, method, request)
	}
	var result json.RawMessage
	err := h.facade.CallWithWriter(ctx, &cc, method, request, func(out json.RawMessage) error {
		var response hostapi.HandshakeResponse
		if err := json.Unmarshal(out, &response); err != nil {
			return h.facade.mapError(err)
		}
		_, minor, _ := hostapi.ParseVersion(response.HostAPI)
		pin := int32(minor + 1)
		if !h.pin.CompareAndSwap(0, pin) && h.pin.Load() != pin {
			return hostapi.NewError(hostapi.CodeVersionIncompatible, "this embedded transport already negotiated a different Host API version")
		}
		result = out
		return nil
	})
	return result, err
}

// Stream implements hostapi.Transport.
func (h *Embedded) Stream(ctx context.Context, method string, request json.RawMessage) (hostapi.Stream, error) {
	cc := h.callContext()
	return h.facade.OpenStream(ctx, &cc, method, request)
}

func (h *Embedded) callContext() CallContext {
	cc := h.cc
	if pin := h.pin.Load(); pin != 0 {
		cc.HostAPIMinor = int(pin) - 1
		cc.embeddedPinned = true
	} else {
		cc.HostAPIMinor = 2 // Legacy callers can reach the pre-1.3 surface without handshaking.
	}
	return cc
}

type handler func(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error)

var handlers = map[string]handler{
	hostapi.MethodListHarnesses:                   handleExternalHarness,
	hostapi.MethodHarnessCatalog:                  handleExternalHarness,
	hostapi.MethodProbeHarness:                    handleExternalHarness,
	hostapi.MethodHarnessState:                    handleExternalHarness,
	hostapi.MethodAnswerHarnessPermission:         handleExternalHarness,
	hostapi.MethodSessionContextWindow:            handleSessionContextWindow,
	hostapi.MethodSessionContextGraph:             handleSessionContextGraph,
	hostapi.MethodVerificationGet:                 handleVerificationGet,
	hostapi.MethodRecoveryChildPlan:               handleRecoveryChildPlan,
	hostapi.MethodRecoveryChildEffects:            handleRecoveryChildEffects,
	hostapi.MethodRecoveryChildInspections:        handleRecoveryChildInspections,
	hostapi.MethodRecoveryChildInspection:         handleRecoveryChildInspection,
	hostapi.MethodRecoveryChildReadObservation:    handleRecoveryChildReadObservation,
	hostapi.MethodRecoveryChildDecision:           handleRecoveryChildDecision,
	hostapi.MethodRecoveryChildInspect:            handleRecoveryChildInspect,
	hostapi.MethodRecoveryChildReview:             handleRecoveryChildReview,
	hostapi.MethodRecoveryChildReconcile:          handleRecoveryChildReconcile,
	hostapi.MethodRecoveryChildAuthorize:          handleRecoveryChildAuthorize,
	hostapi.MethodRecoveryChildRecover:            handleRecoveryChildRecover,
	hostapi.MethodSessionConfirmMembership:        handleConfirmSessionMembership,
	hostapi.MethodTerminalList:                    handleP4TerminalList,
	hostapi.MethodDebugDAPGrantSet:                handleP4DebugDAPGrantSet,
	hostapi.MethodDebugDAPState:                   handleP4DebugDAPState,
	hostapi.MethodDebugDAPStart:                   handleP4DebugDAPStart,
	hostapi.MethodDebugDAPControlAndWait:          handleP4DebugDAPControlAndWait,
	hostapi.MethodDebugDAPStop:                    handleP4DebugDAPStop,
	hostapi.MethodDebugDAPTakeover:                handleP4DebugDAPTakeover,
	hostapi.MethodDebugDAPSetBreakpoints:          handleP4DebugDAPSetBreakpoints,
	hostapi.MethodDebugDAPSetExceptionBreakpoints: handleP4DebugDAPSetExceptionBreakpoints,
	hostapi.MethodDebugDAPInspect:                 handleP4DebugDAPInspect,
	hostapi.MethodDebugDAPEvaluate:                handleP4DebugDAPEvaluate,
	hostapi.MethodDebugAgentStart:                 handleP4DebugAgentStart,
	hostapi.MethodDebugAgentSnapshot:              handleP4DebugAgentSnapshot,
	hostapi.MethodDebugAgentControl:               handleP4DebugAgentControl,
	hostapi.MethodPluginsRuntimeStatus:            handleP4PluginsRuntimeStatus,
	hostapi.MethodPluginsDeclarativeCatalog:       handleP4PluginsDeclarativeCatalog,
	hostapi.MethodPluginsDeclarativeData:          handleP4PluginsDeclarativeData,
	hostapi.MethodPluginsDeclarativeAction:        handleP4PluginsDeclarativeAction,
	hostapi.MethodMCPLiveStatuses:                 handleP4MCPLiveStatuses,
	hostapi.MethodMCPLiveTools:                    handleP4MCPLiveTools,
	hostapi.MethodMCPLiveRefreshTools:             handleP4MCPLiveRefreshTools,
	hostapi.MethodMCPLiveStart:                    handleP4MCPLiveStart,
	hostapi.MethodMCPLiveStop:                     handleP4MCPLiveStop,
	hostapi.MethodSessionImportSources:            handleP4SessionImportSources,
	hostapi.MethodSessionImportList:               handleP4SessionImportList,
	hostapi.MethodSessionImportPreview:            handleP4SessionImportPreview,
	hostapi.MethodSessionImportCommit:             handleP4SessionImportCommit,
	hostapi.MethodNotebooksRuntimes:               handleP4NotebooksRuntimes,
	hostapi.MethodNotebooksList:                   handleP4NotebooksList,
	hostapi.MethodNotebooksGet:                    handleP4NotebooksGet,
	hostapi.MethodNotebooksCreate:                 handleP4NotebooksCreate,
	hostapi.MethodNotebooksDelete:                 handleP4NotebooksDelete,
	hostapi.MethodNotebooksImport:                 handleP4NotebooksImport,
	hostapi.MethodNotebooksExport:                 handleP4NotebooksExport,
	hostapi.MethodNotebooksCellAdd:                handleP4NotebooksCellAdd,
	hostapi.MethodNotebooksCellUpdate:             handleP4NotebooksCellUpdate,
	hostapi.MethodNotebooksCellDelete:             handleP4NotebooksCellDelete,
	hostapi.MethodNotebooksCellMove:               handleP4NotebooksCellMove,
	hostapi.MethodNotebooksCellRun:                handleP4NotebooksCellRun,
	hostapi.MethodNotebooksRun:                    handleP4NotebooksRun,
	hostapi.MethodNotebooksInterrupt:              handleP4NotebooksInterrupt,
	hostapi.MethodNotebooksKernels:                handleP4NotebooksKernels,
	hostapi.MethodNotebooksRuns:                   handleP4NotebooksRuns,
	hostapi.MethodNotebooksResources:              handleP4NotebooksResources,
	hostapi.MethodNotebooksKernelControl:          handleP4NotebooksKernelControl,
	hostapi.MethodNotebooksArtifactLive:           handleP4NotebooksArtifactLive,
	hostapi.MethodNotebooksArtifactStored:         handleP4NotebooksArtifactStored,
	hostapi.MethodEvalConfig:                      handleP4EvalConfig,
	hostapi.MethodEvalKernelsList:                 handleP4EvalKernelsList,
	hostapi.MethodEvalKernelCreate:                handleP4EvalKernelCreate,
	hostapi.MethodEvalKernelExecute:               handleP4EvalKernelExecute,
	hostapi.MethodEvalKernelInspect:               handleP4EvalKernelInspect,
	hostapi.MethodEvalKernelInterrupt:             handleP4EvalKernelInterrupt,
	hostapi.MethodEvalKernelRestart:               handleP4EvalKernelRestart,
	hostapi.MethodEvalKernelLifecycle:             handleP4EvalKernelLifecycle,
	hostapi.MethodProcessesCensus:                 handleP4ProcessesCensus,
	hostapi.MethodTerminalStart:                   handleP4TerminalStart,
	hostapi.MethodTerminalControl:                 handleP4TerminalControl,
	hostapi.MethodTerminalWrite:                   handleP4TerminalWrite,
	hostapi.MethodTerminalResize:                  handleP4TerminalResize,
	hostapi.MethodTerminalClose:                   handleP4TerminalClose,
	hostapi.MethodLSPStatus:                       handleP4LSPStatus,
	hostapi.MethodLSPStart:                        handleP4LSPStart,
	hostapi.MethodLSPStop:                         handleP4LSPStop,
	hostapi.MethodLSPSyncDisk:                     handleP4LSPSyncDisk,
	hostapi.MethodLSPDiagnostics:                  handleP4LSPDiagnostics,
	hostapi.MethodHandshake:                       handleHandshake,
	hostapi.MethodDescribeWorkspace:               handleDescribeWorkspace,
	hostapi.MethodCreateSession:                   handleCreateSession,
	hostapi.MethodListSessions:                    handleListSessions,
	hostapi.MethodGetSession:                      handleGetSession,
	hostapi.MethodSessionMessages:                 handleMessages,
	hostapi.MethodUpdateSessionUI:                 handleUpdateSessionUI,
	hostapi.MethodDeleteSession:                   handleDeleteSession,
	hostapi.MethodListSessionRows:                 handleListSessionRows,
	hostapi.MethodGetSessionRow:                   handleGetSessionRow,
	hostapi.MethodPatchPresentation:               handlePatchPresentation,
	hostapi.MethodStartExecution:                  handleStartExecution,
	hostapi.MethodCancelExecution:                 handleCancelExecution,
	hostapi.MethodGetExecution:                    handleGetExecution,
	hostapi.MethodCommandReceipt:                  handleCommandReceipt,
	hostapi.MethodAcknowledgeReceipt:              handleAcknowledgeReceipt,
	hostapi.MethodStopRun:                         handleStopRun,
	hostapi.MethodPreviewStopSubtree:              handlePreviewStopSubtree,
	hostapi.MethodStopSubtree:                     handleStopSubtree,
	hostapi.MethodStartIntent:                     handleStartIntent,
	hostapi.MethodActiveRuns:                      handleActiveRuns,
	hostapi.MethodEventsHistory:                   handleEventsHistory,
	hostapi.MethodEventsDetail:                    handleEventsDetail,
	hostapi.MethodMessageViews:                    handleMessageViews,
	hostapi.MethodTaskView:                        handleTaskView,
	hostapi.MethodTaskResult:                      handleTaskResult,
	hostapi.MethodToolPolicyGet:                   handleToolPolicyGet,
	hostapi.MethodToolPolicyUpdate:                handleToolPolicyUpdate,
	hostapi.MethodApproveCurrentChecks:            handleApproveCurrentChecks,
	hostapi.MethodSessionChecks:                   handleChecksSessionView,
	hostapi.MethodAcceptCheckResult:               handleAcceptCheckResult,
	hostapi.MethodWorkflowSummary:                 handleWorkflowSummary,
	hostapi.MethodApproveWorkflowGate:             handleApproveWorkflowGate,
	hostapi.MethodListJobs:                        handleListJobs,
	hostapi.MethodGetJob:                          handleGetJob,
	hostapi.MethodJobOutput:                       handleJobOutput,
	hostapi.MethodCancelJob:                       handleCancelJob,
	hostapi.MethodTaskState:                       handleTaskState,
	hostapi.MethodQueryEvents:                     handleQueryEvents,
	hostapi.MethodToolCapabilities:                handleToolCapabilities,
	hostapi.MethodReadFile:                        handleReadFile,
	hostapi.MethodCheckApproval:                   handleCheckApproval,
	hostapi.MethodApproveChecks:                   handleApproveChecks,
	hostapi.MethodPlugins:                         handlePlugins,
	hostapi.MethodSubagentTree:                    handleSubagentTree,
	hostapi.MethodQuarantineList:                  handleQuarantineList,
	hostapi.MethodQuarantineInspect:               handleQuarantineInspect,
	hostapi.MethodWriteFileLeaseAcquire:           handleWriteFileLeaseAcquire,
	hostapi.MethodWriteFileLeaseRenew:             handleWriteFileLeaseRenew,
	hostapi.MethodWriteFileLeaseRelease:           handleWriteFileLeaseRelease,
	hostapi.MethodWriteFileCAS:                    handleWriteFileCAS,
	hostapi.MethodGitDiffPair:                     handleGitDiffPair,
}

func (f *WorkspaceFacade) encodeResponse(resp any) (json.RawMessage, error) {
	out, err := json.Marshal(resp)
	if err != nil {
		return nil, f.mapError(err)
	}
	if len(out) > hostapi.MaxPageBytes {
		return nil, hostapi.NewError(hostapi.CodePayloadTooLarge, "the encoded response exceeds the Host API limit")
	}
	return out, nil
}

// admit checks everything that does not depend on the request body: the facade and gate are open,
// the method is in the catalog with the expected kind, the transport exposure allows it (A3), and
// the principal holds its capability.
func (h *callEnv) admit(ctx context.Context, method string, kinds ...hostapi.MethodKind) (hostapi.Method, error) {
	if h.closed.Load() || h.cc.Gate.Closed() {
		return hostapi.Method{}, hostapi.NewError(hostapi.CodeServerDraining, "")
	}
	if err := ctx.Err(); err != nil {
		return hostapi.Method{}, h.mapError(err)
	}
	m, ok := hostapi.LookupMethod(method)
	if !ok {
		return hostapi.Method{}, hostapi.NewError(hostapi.CodeNotSupported, fmt.Sprintf("method %q is not in Host API %s", method, hostapi.APIVersion))
	}
	if !h.cc.AllowEmbeddedLegacy && !hostapi.IPCMethodAllowed(m.Name) {
		return hostapi.Method{}, hostapi.NewError(hostapi.CodeNotSupported, fmt.Sprintf("method %q is embedded-only and not exposed over daemon IPC", method))
	}
	if h.cc.TransportKind == hostapi.TransportEmbedded && (hostapi.IsDaemonOnlyCapability(m.Capability) || hostapi.IsV17Method(m.Name)) {
		return hostapi.Method{}, hostapi.NewError(hostapi.CodeNotSupported, fmt.Sprintf("method %q requires local daemon host", method))
	}
	kindOK := false
	for _, k := range kinds {
		kindOK = kindOK || m.Kind == k
	}
	if !kindOK {
		return hostapi.Method{}, hostapi.NewError(hostapi.CodeInvalidArgument, fmt.Sprintf("method %q is a %s method", method, m.Kind))
	}
	if !hostapi.MethodAvailableAt(m, h.cc.HostAPIMinor) {
		return hostapi.Method{}, hostapi.NewError(hostapi.CodeNotSupported, fmt.Sprintf("method %q requires a negotiated Host API %s", method, m.Since))
	}
	if !h.cc.Gate.Permitted(m.Capability) {
		return hostapi.Method{}, hostapi.NewError(hostapi.CodePermissionDenied, fmt.Sprintf("capability %s is not granted", m.Capability))
	}
	return m, nil
}

// decode reads a request strictly: one JSON object within MaxRequestBytes, no unknown fields,
// nothing after it. A field this server does not know may be a constraint a newer client relies on,
// so it is refused rather than ignored (HP-G02, HP-G05).
func decode(raw json.RawMessage, v any) error {
	if len(raw) > hostapi.MaxRequestBytes {
		return hostapi.NewError(hostapi.CodePayloadTooLarge, fmt.Sprintf("the request is %d bytes; the limit is %d", len(raw), hostapi.MaxRequestBytes))
	}
	bad := func() error {
		return hostapi.NewError(hostapi.CodeInvalidArgument, "the request does not match its JSON schema")
	}
	if !utf8.Valid(raw) {
		return bad()
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if !checkJSON(dec, reflect.TypeOf(v).Elem()) {
		return bad()
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return bad()
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return bad()
	}
	return nil
}

var rawMessageType = reflect.TypeOf(json.RawMessage(nil))

// checkJSON checks names as decoded Unicode strings, not Go's case-folded struct aliases.
// Recursion follows the bounded DTO shape, not arbitrary nesting supplied by the body.
func checkJSON(d *json.Decoder, typ reflect.Type) bool {
	if typ == rawMessageType {
		var anyVal json.RawMessage
		return d.Decode(&anyVal) == nil
	}
	token, err := d.Token()
	return err == nil && checkJSONValue(d, token, typ)
}

func checkJSONValue(d *json.Decoder, token json.Token, typ reflect.Type) bool {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if typ == reflect.TypeOf(time.Time{}) {
		_, ok := token.(string)
		return ok // json.Unmarshal enforces RFC3339 on timestamp witnesses.
	}
	if typ == rawMessageType {
		return true
	}
	switch typ.Kind() {
	case reflect.Struct:
		if token != json.Delim('{') {
			return false
		}
		fields, required := requestFields(typ)
		seen := make(map[string]struct{}, len(fields))
		for d.More() {
			key, err := d.Token()
			name, ok := key.(string)
			field, exists := fields[name]
			if err != nil || !ok || !exists {
				return false
			}
			if _, duplicate := seen[name]; duplicate {
				return false
			}
			// A null review head explicitly means no previous review. Absence is
			// rejected by required-field accounting, as for every other CAS operand.
			if typ == reflect.TypeOf(hostapi.RecoveryChildReviewRequest{}) && name == "expectedReviewId" {
				v, err := d.Token()
				if err != nil {
					return false
				}
				if v != nil {
					if _, ok := v.(string); !ok {
						return false
					}
				}
			} else if !checkJSON(d, field.typ) {
				return false
			}
			seen[name] = struct{}{}
			if field.required {
				required--
			}
		}
		end, err := d.Token()
		return err == nil && end == json.Delim('}') && required == 0
	case reflect.Map:
		if token != json.Delim('{') || typ.Key().Kind() != reflect.String {
			return false
		}
		seen := make(map[string]bool)
		for d.More() {
			key, err := d.Token()
			name, ok := key.(string)
			if err != nil || !ok || seen[name] || !checkJSON(d, typ.Elem()) {
				return false
			}
			seen[name] = true
		}
		end, err := d.Token()
		return err == nil && end == json.Delim('}')
	case reflect.Slice:
		if token != json.Delim('[') {
			return false
		}
		for d.More() {
			if !checkJSON(d, typ.Elem()) {
				return false
			}
		}
		end, err := d.Token()
		return err == nil && end == json.Delim(']')
	case reflect.String:
		_, ok := token.(string)
		return ok
	case reflect.Bool:
		_, ok := token.(bool)
		return ok
	case reflect.Int, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint32, reflect.Uint64, reflect.Float32, reflect.Float64:
		_, ok := token.(json.Number)
		return ok // json.Unmarshal applies the concrete integer/float range and form.
	default:
		return false
	}
}

type requestField struct {
	typ      reflect.Type
	required bool
}

func requestFields(typ reflect.Type) (map[string]requestField, int) {
	fields := make(map[string]requestField, typ.NumField())
	var required int
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		name, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "-" || name == "" {
			continue
		}
		need := !strings.Contains(opts, "omitempty")
		if need {
			required++
		}
		fields[name] = requestField{typ: f.Type, required: need}
	}
	return fields, required
}

type callGrantKey struct{}

// holdGrantGeneration delegates to this caller's GrantGate while also honoring facade shutdown.
func (h *callEnv) holdGrantGeneration(ctx context.Context, capability string, generation uint64, required ...string) (func(), error) {
	if h.closed.Load() {
		return nil, hostapi.NewError(hostapi.CodeServerDraining, "")
	}
	return h.cc.Gate.HoldGeneration(ctx, capability, generation, required...)
}

// mutationGuard captures the authorization observed before preparation. Its bounded callback is the
// side-effect or commit, not provider construction, command execution, or SQL preparation.
func (h *callEnv) mutationGuard(ctx context.Context, capability string, scope hostapi.Scope, session bool, required ...string) (func(context.Context, func() error) error, error) {
	if err := h.scope(scope, session); err != nil {
		return nil, err
	}
	generation, _ := ctx.Value(callGrantKey{}).(uint64)
	release, err := h.holdGrantGeneration(ctx, capability, generation)
	if err != nil {
		return nil, err
	}
	release()
	return func(ctx context.Context, effect func() error) error {
		release, err := h.holdGrantGeneration(ctx, capability, generation, required...)
		if err != nil {
			return err
		}
		defer release()
		return effect()
	}, ctx.Err()
}

// scope checks that s names this facade's workspace and, when session is true, a session. Another
// workspace is NOT_FOUND: the server neither redirects nor reveals what it holds elsewhere.
func (f *WorkspaceFacade) scope(s hostapi.Scope, session bool) error {
	if s.WorkspaceID != f.workspaceID {
		return hostapi.NewError(hostapi.CodeNotFound, "the workspace is not served here")
	}
	if session && s.SessionID == "" {
		return hostapi.NewError(hostapi.CodeInvalidArgument, "scope.sessionId is required")
	}
	return nil
}
