// Package host is the Host Facade of LumenCortex Core (ADR-0026, HP-P1): it serves the Stable Host
// Contract v1 (package hostapi) over the existing Engine and RunSupervisor.
//
// Embedded is the in-process adapter a trusted Go host such as Desktop uses today. It owns no state of
// its own beyond process-scoped command receipts: sessions, runs, jobs, Task State, events, approvals,
// capabilities and plugins are read from and written through the same Core calls a host makes directly,
// so there is exactly one runtime, one store and one recovery system. Every authority check stays in
// Core; this package only refuses earlier (grants, scope, strict decoding) and never widens anything.
//
// Embedded is not a daemon. A run it starts lives in the host process and ends when the host closes its
// supervisor or Engine, exactly as a direct RunSupervisor.Start does; daemon.detach.v1 is unsupported.
package host

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

// Principal is the authenticated identity of the host using this server. It is configured by the
// trusted embedding code, never read from a request: approvals record it as their actor.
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
	engine          *runtime.Engine
	supervisor      *runtime.RunSupervisor
	principal       Principal
	product         string
	intentAuthority IntentAuthority

	instanceID    string
	workspaceID   string
	workspacePath string

	// Authorization state. grantsMu guards only short, non-blocking critical sections: no SQL, file,
	// provider or stream wait ever runs while it is held (HP1C-ACC-F02). grantsDrained is signalled when
	// an admitted effect leaves; SetGrants and Close wait on it with grantsMu released.
	grantsMu        sync.Mutex
	grantsDrained   sync.Cond
	grants          map[string]bool // nil: all supported
	grantGeneration uint64
	// grantsSignal is closed and replaced whenever the generation changes, waking a scoped stream that
	// waits for an event it may never receive: a grant replacement ends even a quiet stream promptly.
	grantsSignal chan struct{}
	// inflight counts the admitted, still running effects of each grant generation. Only the current
	// generation admits, so after SetGrants publishes a new one every counted effect is older.
	inflight map[uint64]int

	receipts receiptTable
	diag     diagRing

	ctx    context.Context
	cancel context.CancelFunc
	closed atomic.Bool
	// negotiated is the lowest Host API minor any handshake on this server agreed to, -1 before the first one. A
	// request that needs a newer minor is refused and a response never carries a newer minor's fields, whatever a
	// client sends: version binding is the server's, not the client library's (SOL-CR19-03).
	negotiated atomic.Int32
}

var _ hostapi.Transport = (*Embedded)(nil)

// NewEmbedded builds an Embedded server over an open Engine and its supervisor. Closing the server does
// not close either: their owner does.
func NewEmbedded(cfg Config) (*Embedded, error) {
	if cfg.Engine == nil || !cfg.Supervisor.OwnsEngine(cfg.Engine) {
		return nil, errors.New("host: supervisor must belong to the supplied Engine")
	}
	if n := len(cfg.Principal.Name); n == 0 || n > 40 {
		return nil, errors.New("host: Principal.Name must be 1-40 bytes")
	}
	authority := IntentAuthority{Policy: hostapi.PolicyReadOnly, Delegation: "none"}
	if cfg.IntentAuthority != nil {
		authority = *cfg.IntentAuthority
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
		return nil, errors.New("host: invalid intent policy ceiling")
	}
	switch authority.Delegation {
	case "none", "propose", "isolated":
	default:
		return nil, errors.New("host: invalid intent delegation ceiling")
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, fmt.Errorf("host: instance id: %w", err)
	}
	info := cfg.Engine.StateInfo()
	sum := sha256.Sum256([]byte(info.Workspace))
	product := cfg.ProductVersion
	if product == "" {
		product = cfg.Engine.Health().Version
	}
	ctx, cancel := context.WithCancel(context.Background())
	h := &Embedded{
		engine: cfg.Engine, supervisor: cfg.Supervisor, principal: cfg.Principal, product: product,
		intentAuthority: authority,
		instanceID:      hex.EncodeToString(id[:]),
		workspaceID:     "ws_" + hex.EncodeToString(sum[:16]), workspacePath: info.Workspace,
		ctx: ctx, cancel: cancel,
		inflight:     map[uint64]int{},
		grantsSignal: make(chan struct{}),
	}
	h.grantsDrained.L = &h.grantsMu
	h.negotiated.Store(-1)
	h.receipts.init(h.instanceID)
	h.SetGrants(cfg.Grants)
	return h, nil
}

// SetGrants replaces the principal's grants. It publishes the new grants and generation atomically, so
// no effect of an older generation is admitted from then on, and returns once every effect admitted
// under an older generation has left: after it returns no side effect runs under the replaced grants.
// Open 1.1 scoped streams end promptly (even when no event arrives); the 1.0 stream ends at its next
// item. It must not be called from inside a guarded effect.
func (h *Embedded) SetGrants(grants []string) {
	var m map[string]bool
	if grants != nil {
		m = make(map[string]bool, len(grants))
		for _, g := range grants {
			m[g] = true
		}
	}
	h.grantsMu.Lock()
	defer h.grantsMu.Unlock()
	h.grants = m
	h.advanceGenerationLocked()
	h.drainLocked(h.grantGeneration)
}

// advanceGenerationLocked starts a new grant generation and wakes every scoped stream blocked on the
// old one. The caller holds grantsMu; closing a channel never blocks, so no delivery wait starts here.
func (h *Embedded) advanceGenerationLocked() {
	h.grantGeneration++
	close(h.grantsSignal)
	h.grantsSignal = make(chan struct{})
}

// drainLocked waits, with grantsMu released while waiting, until no effect admitted under a generation
// older than generation is still running.
func (h *Embedded) drainLocked(generation uint64) {
	for {
		busy := false
		for g := range h.inflight {
			if g < generation {
				busy = true
				break
			}
		}
		if !busy {
			return
		}
		h.grantsDrained.Wait()
	}
}

func (h *Embedded) permitted(capability string) bool {
	if capability == hostapi.CapHandshake {
		return true
	}
	h.grantsMu.Lock()
	defer h.grantsMu.Unlock()
	return h.grants == nil || h.grants[capability]
}

// Close ends the server's streams and refuses further calls with SERVER_DRAINING, then waits for the
// effects already admitted to leave. A later SetGrants does not reopen it. Runs it started keep running
// under their supervisor.
func (h *Embedded) Close() error {
	h.grantsMu.Lock()
	defer h.grantsMu.Unlock()
	if h.closed.CompareAndSwap(false, true) {
		h.advanceGenerationLocked()
		h.cancel()
	}
	h.drainLocked(h.grantGeneration)
	return nil
}

// WorkspaceID is the opaque id of the server's workspace.
func (h *Embedded) WorkspaceID() string { return h.workspaceID }

// Diagnostic returns the internal error a DiagnosticID names, for the host's own logs. It is never sent
// to a client.
func (h *Embedded) Diagnostic(id string) (string, bool) { return h.diag.get(id) }

type handler func(ctx context.Context, h *Embedded, raw json.RawMessage) (any, error)

var handlers = map[string]handler{
	hostapi.MethodHandshake:            handleHandshake,
	hostapi.MethodDescribeWorkspace:    handleDescribeWorkspace,
	hostapi.MethodCreateSession:        handleCreateSession,
	hostapi.MethodListSessions:         handleListSessions,
	hostapi.MethodGetSession:           handleGetSession,
	hostapi.MethodSessionMessages:      handleMessages,
	hostapi.MethodUpdateSessionUI:      handleUpdateSessionUI,
	hostapi.MethodDeleteSession:        handleDeleteSession,
	hostapi.MethodListSessionRows:      handleListSessionRows,
	hostapi.MethodGetSessionRow:        handleGetSessionRow,
	hostapi.MethodPatchPresentation:    handlePatchPresentation,
	hostapi.MethodStartExecution:       handleStartExecution,
	hostapi.MethodCancelExecution:      handleCancelExecution,
	hostapi.MethodGetExecution:         handleGetExecution,
	hostapi.MethodCommandReceipt:       handleCommandReceipt,
	hostapi.MethodStopRun:              handleStopRun,
	hostapi.MethodPreviewStopSubtree:   handlePreviewStopSubtree,
	hostapi.MethodStopSubtree:          handleStopSubtree,
	hostapi.MethodStartIntent:          handleStartIntent,
	hostapi.MethodActiveRuns:           handleActiveRuns,
	hostapi.MethodEventsHistory:        handleEventsHistory,
	hostapi.MethodEventsDetail:         handleEventsDetail,
	hostapi.MethodMessageViews:         handleMessageViews,
	hostapi.MethodTaskView:             handleTaskView,
	hostapi.MethodTaskResult:           handleTaskResult,
	hostapi.MethodToolPolicyGet:        handleToolPolicyGet,
	hostapi.MethodToolPolicyUpdate:     handleToolPolicyUpdate,
	hostapi.MethodApproveCurrentChecks: handleApproveCurrentChecks,
	hostapi.MethodSessionChecks:        handleChecksSessionView,
	hostapi.MethodAcceptCheckResult:    handleAcceptCheckResult,
	hostapi.MethodWorkflowSummary:      handleWorkflowSummary,
	hostapi.MethodApproveWorkflowGate:  handleApproveWorkflowGate,
	hostapi.MethodListJobs:             handleListJobs,
	hostapi.MethodGetJob:               handleGetJob,
	hostapi.MethodJobOutput:            handleJobOutput,
	hostapi.MethodCancelJob:            handleCancelJob,
	hostapi.MethodTaskState:            handleTaskState,
	hostapi.MethodQueryEvents:          handleQueryEvents,
	hostapi.MethodToolCapabilities:     handleToolCapabilities,
	hostapi.MethodReadFile:             handleReadFile,
	hostapi.MethodCheckApproval:        handleCheckApproval,
	hostapi.MethodApproveChecks:        handleApproveChecks,
	hostapi.MethodPlugins:              handlePlugins,
	hostapi.MethodSubagentTree:         handleSubagentTree,
	hostapi.MethodQuarantineList:       handleQuarantineList,
	hostapi.MethodQuarantineInspect:    handleQuarantineInspect,
	hostapi.MethodQuarantineRestore:    handleQuarantineRestore,
}

// Call implements hostapi.Transport.
func (h *Embedded) Call(ctx context.Context, method string, request json.RawMessage) (json.RawMessage, error) {
	m, err := h.admit(ctx, method, hostapi.KindQuery, hostapi.KindCommand)
	if err != nil {
		return nil, err
	}
	grant, err := h.captureGrant(m.Capability)
	if err != nil {
		return nil, err
	}
	ctx = context.WithValue(ctx, callGrantKey{}, grant)
	resp, err := handlers[m.Name](ctx, h, request)
	if err != nil {
		return nil, h.mapError(err)
	}
	out, err := h.encodeResponse(resp)
	if err != nil || m.Kind == hostapi.KindCommand {
		return out, err
	}
	unlock, err := h.holdGrantGeneration(ctx, m.Capability, grant)
	if err != nil {
		return nil, h.mapError(err)
	}
	defer unlock()
	return out, nil
}

func (h *Embedded) encodeResponse(resp any) (json.RawMessage, error) {
	out, err := json.Marshal(resp)
	if err != nil {
		return nil, h.mapError(err)
	}
	if len(out) > hostapi.MaxPageBytes {
		return nil, hostapi.NewError(hostapi.CodePayloadTooLarge, "the encoded response exceeds the Host API limit")
	}
	return out, nil
}

// admit checks everything that does not depend on the request body: the server is open, the method is
// in the catalog with the expected kind, and the principal holds its capability.
func (h *Embedded) admit(ctx context.Context, method string, kinds ...hostapi.MethodKind) (hostapi.Method, error) {
	if h.closed.Load() {
		return hostapi.Method{}, hostapi.NewError(hostapi.CodeServerDraining, "")
	}
	if err := ctx.Err(); err != nil {
		return hostapi.Method{}, h.mapError(err)
	}
	m, ok := hostapi.LookupMethod(method)
	if !ok {
		return hostapi.Method{}, hostapi.NewError(hostapi.CodeNotSupported, fmt.Sprintf("method %q is not in Host API %s", method, hostapi.APIVersion))
	}
	kindOK := false
	for _, k := range kinds {
		kindOK = kindOK || m.Kind == k
	}
	if !kindOK {
		return hostapi.Method{}, hostapi.NewError(hostapi.CodeInvalidArgument, fmt.Sprintf("method %q is a %s method", method, m.Kind))
	}
	if m.Since == "1.3" && !h.negotiatedAtLeast(3) {
		return hostapi.Method{}, hostapi.NewError(hostapi.CodeNotSupported, fmt.Sprintf("method %q requires a negotiated Host API 1.3", method))
	}
	if !h.permitted(m.Capability) {
		return hostapi.Method{}, hostapi.NewError(hostapi.CodePermissionDenied, fmt.Sprintf("capability %s is not granted", m.Capability))
	}
	return m, nil
}

// decode reads a request strictly: one JSON object within MaxRequestBytes, no unknown fields, nothing
// after it. A field this server does not know may be a constraint a newer client relies on, so it is
// refused rather than ignored (HP-G02, HP-G05).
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

// checkJSON checks names as decoded Unicode strings, not Go's case-folded struct aliases.
// Recursion follows the bounded DTO shape, not arbitrary nesting supplied by the body.
func checkJSON(d *json.Decoder, typ reflect.Type) bool {
	token, err := d.Token()
	return err == nil && checkJSONValue(d, token, typ)
}

func checkJSONValue(d *json.Decoder, token json.Token, typ reflect.Type) bool {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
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
			if _, duplicate := seen[name]; duplicate || !checkJSON(d, field.typ) {
				return false
			}
			seen[name] = struct{}{}
			if field.required {
				required--
			}
		}
		end, err := d.Token()
		return err == nil && end == json.Delim('}') && required == 0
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

// captureGrant and holdGrantGeneration bracket preparation and delivery without holding
// an authorization lock while reading from the store or waiting for the next stream item.
func (h *Embedded) captureGrant(capability string) (uint64, error) {
	generation, _, err := h.captureGrantWatch(capability)
	return generation, err
}

// captureGrantWatch captures the generation and the signal of its replacement in one critical section,
// so a stream that opens beside SetGrants either holds the old generation with the signal that wakes it
// or the new one. The signal is never nil for a live server.
func (h *Embedded) captureGrantWatch(capability string) (uint64, <-chan struct{}, error) {
	h.grantsMu.Lock()
	defer h.grantsMu.Unlock()
	if h.closed.Load() {
		return 0, nil, hostapi.NewError(hostapi.CodeServerDraining, "")
	}
	if !h.grantedLocked(capability) {
		return 0, nil, hostapi.NewError(hostapi.CodePermissionDenied, "")
	}
	return h.grantGeneration, h.grantsSignal, nil
}

func (h *Embedded) grantedLocked(capability string) bool {
	return capability == hostapi.CapHandshake || h.grants == nil || h.grants[capability]
}

// holdGrantGeneration admits one bounded step (a commit, a side effect, the delivery of one response or
// stream item) under the grant generation captured before preparation. In one short critical section it
// checks that the server is open, the capability and every required capability are still granted, the
// generation is current and ctx is live, and registers the step as in flight. It never blocks: a
// replaced generation is refused at once instead of waiting behind a pending SetGrants, and grantsMu is
// not held while the step runs. The step stays registered until release is called; SetGrants and Close
// wait for it. release is idempotent and must be deferred so a panicking step still leaves.
func (h *Embedded) holdGrantGeneration(ctx context.Context, capability string, generation uint64, required ...string) (func(), error) {
	h.grantsMu.Lock()
	defer h.grantsMu.Unlock()
	if h.closed.Load() {
		return nil, hostapi.NewError(hostapi.CodeServerDraining, "")
	}
	if !h.grantedLocked(capability) || (generation != 0 && generation != h.grantGeneration) {
		return nil, hostapi.NewError(hostapi.CodePermissionDenied, "authorization changed")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for _, name := range required {
		if !h.grantedLocked(name) {
			return nil, hostapi.NewError(hostapi.CodePermissionDenied, "a required capability was revoked")
		}
	}
	admitted := h.grantGeneration
	h.inflight[admitted]++
	var once sync.Once
	return func() {
		once.Do(func() {
			h.grantsMu.Lock()
			if h.inflight[admitted]--; h.inflight[admitted] == 0 {
				delete(h.inflight, admitted)
				h.grantsDrained.Broadcast()
			}
			h.grantsMu.Unlock()
		})
	}, nil
}

type callGrantKey struct{}

// A mutation guard captures the authorization observed before preparation. Its bounded callback
// is the side-effect or commit, not provider construction, command execution, or SQL preparation.
// The callback may run while its caller holds the SQLite write lock (the Start commit): admission never
// waits, so the guard adds no lock-order edge to the store (HP1C-ACC-F02).
func (h *Embedded) mutationGuard(ctx context.Context, capability string, scope hostapi.Scope, session bool, required ...string) (func(context.Context, func() error) error, error) {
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

// scope checks that s names this server's workspace and, when session is true, a session. Another
// workspace is NOT_FOUND: the server neither redirects nor reveals what it holds elsewhere.
func (h *Embedded) scope(s hostapi.Scope, session bool) error {
	if s.WorkspaceID != h.workspaceID {
		return hostapi.NewError(hostapi.CodeNotFound, "the workspace is not served here")
	}
	if session && s.SessionID == "" {
		return hostapi.NewError(hostapi.CodeInvalidArgument, "scope.sessionId is required")
	}
	return nil
}

// recordNegotiated lowers the server's negotiated minor to minor. It never raises it: one Embedded serves one
// consumer, and a server shared by clients of different minors serves the oldest one's contract to all of them.
func (h *Embedded) recordNegotiated(minor int) {
	for {
		cur := h.negotiated.Load()
		if cur >= 0 && cur <= int32(minor) {
			return
		}
		if h.negotiated.CompareAndSwap(cur, int32(minor)) {
			return
		}
	}
}

// negotiatedAtLeast reports whether a handshake agreed to at least Host API 1.<minor> and none to an older one.
func (h *Embedded) negotiatedAtLeast(minor int) bool {
	return h.negotiated.Load() >= int32(minor)
}
