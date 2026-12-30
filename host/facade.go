package host

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

// FacadeConfig configures a WorkspaceFacade shared by Embedded or by multiple authenticated daemon
// IPC principals targeting the same canonical workspace Engine and RunSupervisor.
type FacadeConfig struct {
	Engine     *runtime.Engine
	Supervisor *runtime.RunSupervisor
	// ProductVersion is reported by handshakes; empty reports Engine.Health().Version.
	ProductVersion string
	// CursorInstance binds opaque event cursors. Empty generates a fresh per-facade random ID
	// (Embedded default); daemon mode supplies the persistent db_incarnation so cursors survive
	// normal daemon restarts and reset on database rebuild.
	CursorInstance string
}

// WorkspaceContinuityInfo identifies one workspace SQLite store and its monotonic receipt
// reservation sequence for a given principal command namespace (P2-FINAL-01).
type WorkspaceContinuityInfo struct {
	Namespace     string
	PrincipalID   string
	WorkspaceID   string
	StoreID       string
	DBIncarnation string
	CurrentSeq    int64
}

// WorkspaceContinuityCoordinator binds workspace receipt namespaces to an external durable
// continuity authority (Global Control Receipt Domain) that does not roll back when a single
// workspace SQLite database is restored from backup or rebuilt (P2-FINAL-01).
type WorkspaceContinuityCoordinator interface {
	Verify(ctx context.Context, info WorkspaceContinuityInfo) (status string, activeNamespace string, err error)
	BeginReserve(ctx context.Context, info WorkspaceContinuityInfo) (expectedSeq int64, err error)
	ConfirmReserve(ctx context.Context, info WorkspaceContinuityInfo, newSeq int64) error
	AbortReserve(ctx context.Context, info WorkspaceContinuityInfo, expectedSeq int64)
	FilterRetiredNamespaces(ctx context.Context, workspaceID string, namespaces []string) ([]string, error)
}

// CallContext binds one authenticated caller's identity, grant gate, transport mode and optional
// Host API 1.3 IPC command metadata to a single RPC or stream invocation. Zero ambient state.
type CallContext struct {
	ClientID            string
	Principal           Principal
	IntentAuthority     IntentAuthority
	Gate                *GrantGate
	AllowEmbeddedLegacy bool
	TransportKind       string
	WireProtocol        string
	// HostAPIMinor is the effective version of this call. Zero is Host API 1.0.
	HostAPIMinor      int
	ServerInstanceID  string
	StrictGrantErrors bool
	// LocalPeerVerified is set only by the OS-verified local UDS transport, never by a wire field.
	LocalPeerVerified bool
	CommandMeta       *hostapi.IPCCommandMeta
	// HandshakeNamespace overrides the CommandNamespace reported by host.handshake (used by daemon
	// durable namespaces bound to the authenticated principal).
	HandshakeNamespace string
	// WorkspaceContinuity, when set by the daemon transport, enforces external pre-effect receipt
	// continuity across workspace DB restores, rebuilds, and crash windows (P2-FINAL-01).
	WorkspaceContinuity WorkspaceContinuityCoordinator
	// ResolveDaemonNamespace, when set by the daemon transport, validates a client-supplied
	// commandNamespace against the daemon's authoritative namespace registry, returning its status
	// ("active" or "retired") and the client's current active namespace for reconciliation.
	ResolveDaemonNamespace func(ctx context.Context, namespace string) (status string, activeNamespace string, err error)
	// RetireDaemonNamespace, when set by the daemon transport, atomically retires a saturated
	// daemon-issued command namespace in global_receipts.db and mints a fresh active namespace so
	// workspace-only traffic never grows one active namespace without bound (WP-B1).
	RetireDaemonNamespace func(ctx context.Context, namespace string) (newActiveNamespace string, rotated bool, err error)
	// ReclaimDaemonNamespace, when set by the daemon transport, lets the namespace authority rotate
	// one daemon-issued namespace of ANY principal that a workspace store selected as a store-wide
	// reclaim victim (P2INC-OPUS-F05). The authority retires it first; the workspace mirror follows.
	// It returns the owning principal and that principal's current active namespace.
	ReclaimDaemonNamespace func(ctx context.Context, namespace string) (principalID, activeNamespace string, rotated bool, err error)
	// ObservedGeneration, if non-nil, receives the grant generation captured at call admission so
	// the IPC transport can bind the live connection before outbound delivery (P2-ENG-03).
	ObservedGeneration func(gen uint64)
	// CheckAttachment, when set by the daemon transport, validates that workspaceID/attachmentID is
	// a live attachment of the authenticated client and returns its release signal channel: the
	// channel closes the moment the attachment is released or the workspace torn down, waking idle
	// streams. Never an authorization credential by itself.
	CheckAttachment func(workspaceID, attachmentID string) (<-chan struct{}, error)
	// SensitiveDigest, when set, computes the server-keyed HMAC intent digest for input-sensitive
	// durable commands so offline enumerable plaintext is never persisted.
	SensitiveDigest func(method string, canonical []byte) string
	// embeddedPinned distinguishes a negotiated Embedded version from its pre-handshake fallback.
	embeddedPinned bool
}

// WorkspaceFacade is the shared, workspace-scoped Host Facade over one open Engine and its
// RunSupervisor. It owns no second runtime, session store, or recovery system; Embedded wraps one
// WorkspaceFacade with one GrantGate, and the local daemon shares one WorkspaceFacade per workspace
// across concurrent authenticated clients.
type WorkspaceFacade struct {
	engine         *runtime.Engine
	supervisor     *runtime.RunSupervisor
	product        string
	instanceID     string
	cursorInstance string
	workspaceID    string
	workspacePath  string

	p3CursorKey        [32]byte
	receipts           receiptTable
	flight             durableFlight
	continuityMu       sync.Mutex
	diag               diagRing
	testEncodeHook     func(method string, resp any) error
	testPostEffectHook func(method string) error
	// testRejectCommitHook runs just before a pre-effect refusal is durably settled as rejected.
	testRejectCommitHook func(method string)

	ctx       context.Context
	cancel    context.CancelFunc
	quiescing atomic.Bool
	mutations atomic.Int64 // -1: idle close has sealed mutation admission
	closed    atomic.Bool

	// P4 stream registry: admission, delivery-hold accounting and Close draining share p4Mu so
	// no stream can register or begin a delivery after Close seals the facade, and Close waits
	// for every watcher cleanup and bounded in-flight write. WaitGroup Adds happen only under
	// p4Mu while unsealed, so no Add ever races the final Wait.
	p4Mu      sync.Mutex
	p4Streams map[hostapi.Stream]struct{}
	p4Drained sync.WaitGroup
}

// NewWorkspaceFacade constructs a WorkspaceFacade over an open Engine and its RunSupervisor.
func NewWorkspaceFacade(cfg FacadeConfig) (*WorkspaceFacade, error) {
	if cfg.Engine == nil || !cfg.Supervisor.OwnsEngine(cfg.Engine) {
		return nil, errors.New("host: supervisor must belong to the supplied Engine")
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, fmt.Errorf("host: instance id: %w", err)
	}
	instanceID := hex.EncodeToString(id[:])
	cursorInst := cfg.CursorInstance
	if cursorInst == "" {
		cursorInst = instanceID
	}
	info := cfg.Engine.StateInfo()
	sum := sha256.Sum256([]byte(info.Workspace))
	product := cfg.ProductVersion
	if product == "" {
		product = cfg.Engine.Health().Version
	}
	ctx, cancel := context.WithCancel(context.Background())
	f := &WorkspaceFacade{
		engine:         cfg.Engine,
		supervisor:     cfg.Supervisor,
		product:        product,
		instanceID:     instanceID,
		cursorInstance: cursorInst,
		workspaceID:    "ws_" + hex.EncodeToString(sum[:16]),
		workspacePath:  info.Workspace,
		ctx:            ctx,
		cancel:         cancel,
	}
	if _, err := rand.Read(f.p3CursorKey[:]); err != nil {
		cancel()
		return nil, err
	}
	f.receipts.init(f.instanceID)
	return f, nil
}

// WorkspaceID returns the opaque canonical workspace identifier.
func (f *WorkspaceFacade) WorkspaceID() string { return f.workspaceID }

// WorkspacePath returns the canonical workspace path anchored by Core.
func (f *WorkspaceFacade) WorkspacePath() string { return f.workspacePath }

// InstanceID returns this facade's process-instance identifier.
func (f *WorkspaceFacade) InstanceID() string { return f.instanceID }

// CursorInstance returns the instance binding embedded in issued event cursors.
func (f *WorkspaceFacade) CursorInstance() string { return f.cursorInstance }

// Engine returns the underlying Engine owned by the workspace manager.
func (f *WorkspaceFacade) Engine() *runtime.Engine { return f.engine }

// Supervisor returns the underlying RunSupervisor owned by the workspace manager.
func (f *WorkspaceFacade) Supervisor() *runtime.RunSupervisor { return f.supervisor }

// Diagnostic returns the internal error text for a DiagnosticID, for host-local logs only.
func (f *WorkspaceFacade) Diagnostic(id string) (string, bool) { return f.diag.get(id) }

// SetQuiescing toggles reversible quiesce mode (HP-02 / HP-19): while true, new top-level session
// creation and execution starts are refused with SERVER_DRAINING, while active-run stops, approvals,
// queries and receipts remain permitted.
func (f *WorkspaceFacade) SetQuiescing(q bool) { f.quiescing.Store(q) }

// Quiescing reports whether this facade is currently quiescing.
func (f *WorkspaceFacade) Quiescing() bool { return f.quiescing.Load() }

// TrySealIdle excludes late mutations across the final idle inventory check.
// A failed close must reopen admission; normal quiesce still allows controls.
func (f *WorkspaceFacade) TrySealIdle() bool { return f.mutations.CompareAndSwap(0, -1) }

// ResumeIdle releases a successful TrySealIdle when the owner declined shutdown.
func (f *WorkspaceFacade) ResumeIdle() { f.mutations.CompareAndSwap(-1, 0) }

// Mutating includes admissions not yet visible in the Engine's inventory.
func (f *WorkspaceFacade) Mutating() bool { return f.mutations.Load() != 0 }

// Closed reports whether Close has been called on this facade.
func (f *WorkspaceFacade) Closed() bool { return f.closed.Load() }

// Close stops new admissions, cancels open streams served by this facade and synchronously
// drains them: every registered P4 stream is closed, its watcher cleanup (observer detach,
// unwatch, reference release) completes, and every bounded in-flight delivery hold finishes
// before Close returns. Repeated and concurrent Close calls are safe and all observe the same
// drain. No frame is ever written after Close returns.
func (f *WorkspaceFacade) Close() error {
	if f.closed.CompareAndSwap(false, true) {
		f.cancel()
	}
	f.p4Mu.Lock()
	streams := make([]hostapi.Stream, 0, len(f.p4Streams))
	for s := range f.p4Streams {
		streams = append(streams, s)
	}
	f.p4Mu.Unlock()
	for _, s := range streams {
		_ = s.Close()
	}
	f.p4Drained.Wait()
	return nil
}

// registerP4Stream admits one stream into the facade drain registry. Admission is sealed the
// moment Close begins: a stream created concurrently with Close is refused instead of leaking
// past the drain. The stream unregisters exactly once from its own close path.
func (f *WorkspaceFacade) registerP4Stream(s hostapi.Stream) error {
	f.p4Mu.Lock()
	defer f.p4Mu.Unlock()
	if f.closed.Load() {
		return hostapi.NewError(hostapi.CodeServerDraining, "")
	}
	if f.p4Streams == nil {
		f.p4Streams = make(map[hostapi.Stream]struct{})
	}
	f.p4Streams[s] = struct{}{}
	// Two counts per stream: one for the stream registration itself (released by Close through
	// unregisterP4Stream) and one for its lifetime watcher goroutine (released only when that
	// goroutine actually terminates), so a synchronous facade Close waits for real cleanup.
	f.p4Drained.Add(2)
	return nil
}

// finishP4Watcher releases the watcher count of one stream drain exactly once per goroutine.
func (f *WorkspaceFacade) finishP4Watcher() {
	f.p4Drained.Done()
}

// unregisterP4Stream removes one stream exactly once and releases its drain count.
func (f *WorkspaceFacade) unregisterP4Stream(s hostapi.Stream) {
	f.p4Mu.Lock()
	if _, ok := f.p4Streams[s]; ok {
		delete(f.p4Streams, s)
		f.p4Drained.Done()
	}
	f.p4Mu.Unlock()
}

// beginP4Delivery accounts one bounded in-flight delivery hold so Close waits for the actual
// write to finish. Once the facade is sealed no new delivery begins.
func (f *WorkspaceFacade) beginP4Delivery() (func(), bool) {
	f.p4Mu.Lock()
	if f.closed.Load() {
		f.p4Mu.Unlock()
		return nil, false
	}
	f.p4Drained.Add(1)
	f.p4Mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			f.p4Drained.Done()
		})
	}, true
}

// DecodeStrict validates and decodes raw strictly against the concrete struct pointer v using the
// Host API strict JSON schema rules (no unknown fields, no duplicate keys, no trailing tokens,
// bounded by MaxRequestBytes). Exported for internal/daemon.
func DecodeStrict(raw json.RawMessage, v any) error { return decode(raw, v) }

// MapError maps any Core error to a sanitized *hostapi.Error and records unmapped errors under a
// DiagnosticID on this facade. Exported for internal/daemon.
func (f *WorkspaceFacade) MapError(err error) *hostapi.Error { return f.mapError(err) }

// callEnv binds one call's shared WorkspaceFacade and explicit per-caller CallContext without any
// ambient or global principal state.
type callEnv struct {
	*WorkspaceFacade
	cc                   *CallContext
	effect               *mutationEffect
	p3                   *p3Call
	p4                   *p4Call
	outboundReceiptCaps  []string
	outboundReceiptProof *p4ReceiptProof
}

func (f *WorkspaceFacade) beginMutation() error {
	for {
		n := f.mutations.Load()
		if n < 0 || f.closed.Load() {
			return hostapi.NewError(hostapi.CodeServerDraining, "workspace is closing")
		}
		if f.mutations.CompareAndSwap(n, n+1) {
			return nil
		}
	}
}

// Call executes one unary Host API method for the caller in cc and returns the encoded response.
func (f *WorkspaceFacade) Call(ctx context.Context, cc *CallContext, method string, request json.RawMessage) (json.RawMessage, error) {
	var encoded json.RawMessage
	err := f.CallWithWriter(ctx, cc, method, request, func(out json.RawMessage) error {
		encoded = out
		return nil
	})
	return encoded, err
}

// CallWithWriter executes one unary Host API method for cc and invokes write inside the caller's
// GrantGate generation guard so that outbound bytes are never written after revocation (P2-ENG-03).
// For commands, a post-commit revocation refuses disclosure of the response without rolling back or
// misreporting the already committed Core side effect.
func (f *WorkspaceFacade) CallWithWriter(ctx context.Context, cc *CallContext, method string, request json.RawMessage, write func(out json.RawMessage) error) error {
	if cc == nil {
		return hostapi.NewError(hostapi.CodeInternal, "missing caller authorization context")
	}
	err := f.CallWithReceiptWriter(ctx, cc, method, request, func(out json.RawMessage, _ *hostapi.CommandReceipt) error {
		if write == nil {
			return nil
		}
		projected, err := ProjectResponse(cc.HostAPIMinor, method, out)
		if err != nil {
			if m, ok := hostapi.LookupMethod(method); ok && m.Kind == hostapi.KindCommand && hostapi.CodeOf(err) == hostapi.CodePayloadTooLarge {
				return hostapi.NewError(hostapi.CodeOutcomeUnknown, "command took effect, but the result exceeds the negotiated API limit; refresh Session state")
			}
			return f.mapError(err)
		}
		return write(projected)
	})
	return ProjectError(cc.HostAPIMinor, err)
}

// CallWithReceiptWriter is CallWithWriter that also delivers the durable *hostapi.CommandReceipt
// for daemon IPC mutations so the transport envelope carries both result and receipt (P2-ENG-02).
// The daemon projects the full result and receipt to its caller's effective version at the wire boundary.
func (f *WorkspaceFacade) CallWithReceiptWriter(
	ctx context.Context,
	cc *CallContext,
	method string,
	request json.RawMessage,
	write func(out json.RawMessage, receipt *hostapi.CommandReceipt) error,
) error {
	if cc == nil || cc.Gate == nil {
		return hostapi.NewError(hostapi.CodeInternal, "missing caller authorization context")
	}
	if IsWP8Method(method) {
		var err error
		ctx, err = PreflightWP8Read(ctx, cc.HostAPIMinor, cc.Gate, method, request, cc.CommandMeta, cc.TransportKind)
		if err != nil {
			return err
		}
	}
	harness := method == hostapi.MethodListHarnesses || method == hostapi.MethodHarnessCatalog || method == hostapi.MethodProbeHarness || method == hostapi.MethodHarnessState || method == hostapi.MethodAnswerHarnessPermission
	if hostapi.IsP4Method(method) || harness {
		if cc.TransportKind != hostapi.TransportDaemon {
			return hostapi.NewError(hostapi.CodeNotSupported, "this method requires local daemon host")
		}
		var err error
		ctx, err = PreflightP4(ctx, cc.HostAPIMinor, cc.Gate, method, request, cc.CommandMeta)
		if err != nil {
			return err
		}
	}
	env := &callEnv{WorkspaceFacade: f, cc: cc}
	m, err := env.admit(ctx, method, hostapi.KindQuery, hostapi.KindCommand)
	if err != nil {
		return err
	}
	// Active discovery owns child processes across the RPC. A cache-only
	// catalog read, like a registry read, remains available during quiesce.
	catalogRefresh := method == hostapi.MethodHarnessCatalog && ctx.Value(p4PreflightKey{}).(*p4Preflight).harness.refresh != ""
	if m.Kind == hostapi.KindCommand || method == hostapi.MethodProbeHarness || catalogRefresh {
		if err := f.beginMutation(); err != nil {
			return err
		}
		defer f.mutations.Add(-1)
	}
	if f.quiescing.Load() && (catalogRefresh || isQuiesceBlockedMethod(m.Name)) {
		return hostapi.NewError(hostapi.CodeServerDraining, "workspace is quiescing; new top-level work is paused")
	}
	grant, err := cc.Gate.Capture(m.Capability)
	if err != nil {
		return err
	}
	if IsWP8Method(method) {
		if a, ok := ctx.Value(wp8PreflightKey{}).(*wp8Preflight); !ok || grant != a.generation {
			return hostapi.NewError(hostapi.CodePermissionDenied, "authorization changed")
		}
	}
	if hostapi.IsP4Method(method) || harness {
		if a, ok := ctx.Value(p4PreflightKey{}).(*p4Preflight); !ok || grant != a.generation {
			return hostapi.NewError(hostapi.CodePermissionDenied, "authorization changed")
		}
	}
	if cc.ObservedGeneration != nil {
		cc.ObservedGeneration(grant)
	}
	ctx = context.WithValue(ctx, callGrantKey{}, grant)
	// Opus O05: enforce IPCCommandMeta.RequiredCapabilities on ALL workspace IPC RPCs (including
	// replays and outbound grant-generation delivery).
	reqCaps, err := canonicalCommandRequiredCaps(cc.CommandMeta)
	if err != nil {
		return err
	}
	for _, name := range reqCaps {
		if err := env.requireCapabilityStatus(name); err != nil {
			return err
		}
	}
	if m.Since == "1.5" || IsWP8Method(m.Name) {
		if err := env.admitP3(ctx, m, request, grant, reqCaps); err != nil {
			return err
		}
		reqCaps = env.p3.required
	}
	if hostapi.IsP4Method(method) {
		if err := env.admitP4(ctx, m, request, grant, reqCaps); err != nil {
			return err
		}
		reqCaps = env.p4.required
	}
	if harness {
		if cc.ClientID == "" || cc.Principal.Name == "" {
			return hostapi.NewError(hostapi.CodeNotAuthenticated, "")
		}
		pf := ctx.Value(p4PreflightKey{}).(*p4Preflight)
		reqCaps = pf.required
		// Recheck source visibility at publication, not just before a possibly
		// slow probe. Never disclose a live projection of a retracted session.
		if sid := pf.harness.scope.SessionID; sid != "" {
			deliver := write
			write = func(out json.RawMessage, receipt *hostapi.CommandReceipt) error {
				if f.engine.WP8SessionAccess(ctx, sid) != nil {
					return p3Hidden()
				}
				if deliver == nil {
					return nil
				}
				return deliver(out, receipt)
			}
		}
	}
	hfn, ok := handlers[m.Name]
	if env.p4 != nil && env.p4.v17 != nil && env.p4.v17.globalSkill {
		return hostapi.NewError(hostapi.CodeNotSupported, "global skills require the daemon coordinator")
	}
	if !ok {
		return hostapi.NewError(hostapi.CodeNotSupported, fmt.Sprintf("method %q is not implemented on this facade", method))
	}

	// Daemon IPC mutations require durable receipts (P2-ENG-02) with V12-04 post-commit encode safety.
	// An acknowledgement targets an existing receipt (P2INC-OPUS-F03). A live harness
	// decision consumes a pending callback and must not persist its display payload.
	if cc.TransportKind == hostapi.TransportDaemon && m.Name != hostapi.MethodAcknowledgeReceipt && m.Name != hostapi.MethodAnswerHarnessPermission {
		if spec, ok := hostapi.LookupIPCMethod(m.Name); ok && spec.RequiresCommandID {
			switch m.Name {
			case hostapi.MethodDeleteSession:
				return f.callDurableDeleteSession(ctx, env, request, grant, reqCaps, write)
			case hostapi.MethodStartIntent, hostapi.MethodStartExecution, hostapi.MethodDebugAgentStart:
				resp, herr := hfn(ctx, env, request)
				if herr != nil {
					return f.mapError(herr)
				}
				rec, _ := resp.(hostapi.CommandReceipt)
				out, encErr := f.encodeChecked(m.Name, resp)
				if encErr != nil {
					// V12-04: execution already committed in SQLite; never mark rejected.
					if rec.CommandNamespace != "" && rec.CommandID != "" {
						_ = f.engine.AttachHostReceiptDisposition(context.WithoutCancel(ctx), rec.CommandNamespace, rec.CommandID, "outcome_unknown")
					}
					return hostapi.NewError(hostapi.CodeOutcomeUnknown, "execution started in Core, but response encoding failed; reconcile via command.receipt")
				}
				return f.deliverGuardedResponse(ctx, cc.Gate, m.Capability, grant, reqCaps, out, &rec, env.p3GuardedWrite(ctx, write))
			default:
				return f.callDurableWorkspaceMutation(ctx, env, m, request, hfn, grant, reqCaps, write)
			}
		}
	}

	resp, err := hfn(ctx, env, request)
	if err != nil {
		return f.mapError(err)
	}
	out, err := f.encodeChecked(m.Name, resp)
	if err != nil {
		return err
	}
	// Hold the captured grant generation across outbound delivery for queries and for daemon IPC
	// command responses (P2-ENG-03). Embedded command responses retain their v1.0/v1.1 post-commit
	// return behavior.
	if m.Kind == hostapi.KindCommand && cc.AllowEmbeddedLegacy {
		if write != nil {
			return write(out, nil)
		}
		return nil
	}
	if env.p3 != nil {
		reqCaps = env.p3.required
	}
	if env.p4 != nil {
		reqCaps = env.p4.required
	}
	reqCaps = append(reqCaps, env.outboundReceiptCaps...)
	return f.deliverGuardedResponse(ctx, cc.Gate, m.Capability, grant, reqCaps, out, nil, env.p3GuardedWrite(ctx, write))
}

func (h *callEnv) p3GuardedWrite(ctx context.Context, write func(json.RawMessage, *hostapi.CommandReceipt) error) func(json.RawMessage, *hostapi.CommandReceipt) error {
	// Receipt lookup/ack are older methods; the proof's session, not the
	// caller's optional filter, must still be visible at actual delivery.
	if p := h.outboundReceiptProof; p != nil {
		return func(out json.RawMessage, receipt *hostapi.CommandReceipt) error {
			if err := h.p4SessionAccess(ctx, p.Scope.SessionID, p.createdSession); err != nil {
				return err
			}
			if err := h.CheckP4ReceiptCheckout(ctx, p.Scope, p.CheckoutDigest); err != nil {
				return err
			}
			if write == nil {
				return nil
			}
			return write(out, receipt)
		}
	}
	if h.p3 == nil && h.p4 != nil {
		return h.p4GuardedWrite(ctx, write)
	}
	if h.p3 == nil {
		return write
	}
	return func(out json.RawMessage, receipt *hostapi.CommandReceipt) error {
		if err := h.recheckP3(ctx); err != nil {
			return err
		}
		if write != nil {
			return write(out, receipt)
		}
		return nil
	}

}

func (h *callEnv) p4GuardedWrite(ctx context.Context, write func(json.RawMessage, *hostapi.CommandReceipt) error) func(json.RawMessage, *hostapi.CommandReceipt) error {
	if h.p4 == nil {
		return write
	}
	return func(out json.RawMessage, receipt *hostapi.CommandReceipt) error {
		if err := h.recheckP4(ctx); err != nil {
			return err
		}
		if write != nil {
			return write(out, receipt)
		}
		return nil
	}
}

// OpenStream opens one Host API event stream bound to cc's GrantGate and workspace scope.
func (f *WorkspaceFacade) OpenStream(ctx context.Context, cc *CallContext, method string, request json.RawMessage) (hostapi.Stream, error) {
	if cc == nil || cc.Gate == nil {
		return nil, hostapi.NewError(hostapi.CodeInternal, "missing caller authorization context")
	}
	if hostapi.IsP4Method(method) {
		if cc.TransportKind != hostapi.TransportDaemon {
			return nil, hostapi.NewError(hostapi.CodeNotSupported, "this method requires local daemon host")
		}
		var err error
		ctx, err = PreflightP4(ctx, cc.HostAPIMinor, cc.Gate, method, request, cc.CommandMeta)
		if err != nil {
			return nil, err
		}
	}
	env := &callEnv{WorkspaceFacade: f, cc: cc}
	stream, err := env.openStream(ctx, method, request)
	return stream, ProjectError(cc.HostAPIMinor, err)
}

func isQuiesceBlockedMethod(method string) bool {
	if hostapi.IsV17Method(method) {
		m, _ := hostapi.LookupMethod(method)
		return m.Kind == hostapi.KindCommand
	}
	switch method {
	case hostapi.MethodCreateSession, hostapi.MethodStartExecution, hostapi.MethodStartIntent, hostapi.MethodRecoveryChildRecover, hostapi.MethodProbeHarness,
		hostapi.MethodTerminalStart, hostapi.MethodLSPStart, hostapi.MethodDebugDAPStart,
		hostapi.MethodDebugAgentStart, hostapi.MethodMCPLiveStart,
		hostapi.MethodEvalKernelCreate, hostapi.MethodEvalKernelExecute, hostapi.MethodEvalKernelRestart,
		hostapi.MethodNotebooksRun, hostapi.MethodNotebooksCellRun, hostapi.MethodSessionImportCommit,
		hostapi.MethodPluginsDeclarativeAction:
		return true
	default:
		return false
	}
}
