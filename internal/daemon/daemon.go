package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/mcp"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
)

// Config configures a complete HP-P2 Local Go Daemon host.
type Config struct {
	Profile            string
	RuntimeDir         string
	StateDir           string
	ProductVersion     string
	BuildRevision      BuildRevision
	ProviderFactory    func(config.ResolvedModel) (protocol.Provider, error)
	CredentialResolver config.CredentialResolver
	// Eval is a host-only startup opt-in. Nil disables eval for every workspace.
	Eval *runtime.EvalOptions
	// OpenEngine overrides runtime.Open in tests when needed.
	OpenEngine func(ctx context.Context, canonicalPath string) (*runtime.Engine, error)
	// PeerVerifier overrides OS peer-credential verification in tests.
	PeerVerifier func(net.Conn) (PeerCredentials, error)
	// CleanupRetry is the first delay before Core re-verifies an unverified cleanup obligation of a
	// cleanup_pending global receipt (doubling on each failed attempt). Zero uses the default.
	CleanupRetry time.Duration

	// HP-14 daemon-wide workspace, memory, stream budgets, and idle auto-close policy.
	MaxWorkspaces           int
	MaxMemoryBytes          int64
	PerWorkspaceMemoryBytes int64
	MemoryUsage             func() uint64
	MaxActiveStreams        int
	MaxGlobalStreamBytes    int64
	IdleTimeout             time.Duration
	IdleSweepInterval       time.Duration
	Clock                   func() time.Time
}

// Daemon is the single-instance local Go daemon hosting shared canonical workspace Engines and
// serving Host API 1.3 over a local Unix domain socket.
type Daemon struct {
	paths          ProfilePaths
	instance       *Instance
	tracker        *ConnTracker
	clients        *ClientStore
	globalReceipts *GlobalReceiptStore
	workspaces     *WorkspaceManager
	bots           *botManager
	cleanup        *cleanupTracker
	ipc            *IPCServer

	flightMu     sync.Mutex
	globalFlight map[string]chan struct{}

	// coordMu serializes all single-writer global/workspace configuration, trust, credential, MCP,
	// and plugins.json mutations inside the daemon (HP-P2 C7).
	coordMu sync.Mutex

	mu                 sync.Mutex
	quiescing          bool
	stopping           bool
	configGeneration   atomic.Uint64
	testEncodeHook     func(method string, resp any) error
	testPostEffectHook func(method string) error
	testMCPSave        func(string, map[string]mcp.Config, string) (string, error)

	serveDone  chan struct{}
	stopErr    error  // published by closing stopCh
	drainEpoch uint64 // cancels stale waiters without holding mu across inventory I/O
	stopCh     chan struct{}
}

// Start acquires the single-instance profile lock, opens ClientStore, wires WorkspaceManager and
// IPCServer, and starts serving on the Unix domain socket.
func Start(cfg Config) (*Daemon, error) {
	paths, err := ResolveProfilePaths(cfg.Profile, cfg.RuntimeDir, cfg.StateDir)
	if err != nil {
		return nil, err
	}
	inst, err := acquireInstance(paths, cfg.BuildRevision)
	if err != nil {
		return nil, err
	}

	tracker := NewConnTrackerWithConfig(ConnTrackerConfig{
		MaxGlobalStreams:     cfg.MaxActiveStreams,
		MaxGlobalStreamBytes: cfg.MaxGlobalStreamBytes,
	})
	clients, err := OpenClientStore(paths.StateDir, tracker)
	if err != nil {
		_ = inst.Close()
		return nil, err
	}
	// Hold orphan reconciliation until we can join a reserved Turn to its
	// authoritative admission. Startup still owns both exclusive locks.
	globalReceipts, err := openGlobalReceiptStore(context.Background(), paths.StateDir, false)
	if err != nil {
		_ = inst.Close()
		return nil, err
	}

	version := cfg.ProductVersion
	if version == "" {
		version = "dev"
	}
	stateRoot, err := filepath.EvalSymlinks(paths.StateDir)
	if err != nil {
		_ = globalReceipts.Close()
		_ = inst.Close()
		return nil, err
	}
	wsMgr := NewWorkspaceManager(WorkspaceManagerConfig{
		debugStateDir:           paths.StateDir,
		botRoot:                 filepath.Join(stateRoot, "bots"),
		ProductVersion:          version,
		ProviderFactory:         cfg.ProviderFactory,
		CredentialResolver:      cfg.CredentialResolver,
		Eval:                    cfg.Eval,
		OpenEngine:              cfg.OpenEngine,
		MaxWorkspaces:           cfg.MaxWorkspaces,
		MaxMemoryBytes:          cfg.MaxMemoryBytes,
		PerWorkspaceMemoryBytes: cfg.PerWorkspaceMemoryBytes,
		MemoryUsage:             cfg.MemoryUsage,
		IdleTimeout:             cfg.IdleTimeout,
		IdleSweepInterval:       cfg.IdleSweepInterval,
		Clock:                   cfg.Clock,
		OnWorkspaceOpened: func(ctx context.Context, workspaceID string, eng *runtime.Engine) error {
			return globalReceipts.ReconcileWorkspaceOnOpen(
				ctx,
				workspaceID,
				eng.HostReceiptStoreID(),
				eng.StateInfo().DBIncarnation,
				eng.HostReceiptContinuitySeq,
				eng.RetireHostNamespaceIfPresent,
			)
		},
	})

	d := &Daemon{
		paths:          paths,
		instance:       inst,
		tracker:        tracker,
		clients:        clients,
		globalReceipts: globalReceipts,
		workspaces:     wsMgr,
		globalFlight:   map[string]chan struct{}{},
		serveDone:      make(chan struct{}),
		stopCh:         make(chan struct{}),
	}

	d.bots = newBotManager(d)
	d.clients.onAuthorityChange = d.bots.refresh
	d.bots.restore()
	if err := d.recoverGlobalReceipts(context.Background()); err != nil {
		d.bots.close()
		wsMgr.StopAll(context.Background())
		_ = globalReceipts.Close()
		_ = inst.Close()
		return nil, fmt.Errorf("daemon: recover global command receipts: %w", err)
	}
	clients.SetOnRevoke(func(clientID string) {
		d.workspaces.releaseRevokedClient(clientID)
		_ = d.globalReceipts.RetireActiveForPrincipal(context.Background(), clientID)
	})
	// Opus O05: reconcile offline/cross-process revocations on startup so no revoked or removed
	// client retains an active namespace in global_receipts.db.
	if _, err := d.globalReceipts.RetireActiveForRevokedOrUnknownPrincipals(context.Background(), clients.ActiveClientIDs()); err != nil {
		d.bots.close()
		wsMgr.StopAll(context.Background())
		_ = globalReceipts.Close()
		_ = inst.Close()
		return nil, fmt.Errorf("daemon: reconcile revoked client namespaces: %w", err)
	}
	d.cleanup = newCleanupTracker(globalReceipts, wsMgr.holdsEngine, cfg.CleanupRetry)
	d.cleanup.start()

	d.ipc = NewIPCServer(IPCServerConfig{
		ServerInstanceID: inst.Endpoint.ServerInstanceID,
		ProductVersion:   version,
		Clients:          clients,
		Tracker:          tracker,
		Workspaces:       wsMgr,
		PeerVerifier:     cfg.PeerVerifier,
		NamespaceForClient: func(clientID, _ string) string {
			if !d.clients.IsActive(clientID) {
				return ""
			}
			ns, err := d.globalReceipts.EnsureActiveNamespace(context.Background(), clientID)
			if err != nil {
				return ""
			}
			return ns.Namespace
		},
		HandshakeNamespaceForClient: func(clientID string) string {
			if !d.clients.IsActive(clientID) {
				return ""
			}
			ns, err := d.globalReceipts.EnsureActiveNamespaceForHandshake(context.Background(), clientID)
			if err != nil {
				return ""
			}
			return ns.Namespace
		},
		WorkspaceContinuity: d.globalReceipts,
		SensitiveIntentDigest: func(method, clientID string, canonical []byte) string {
			return d.globalReceipts.SensitiveIntentDigest(method, clientID, string(canonical))
		},
		ResolveNamespace: func(ctx context.Context, clientID, namespace string) (string, string, error) {
			return d.globalReceipts.LookupNamespace(ctx, namespace, clientID)
		},
		RetireNamespace: func(ctx context.Context, clientID, namespace string) (string, bool, error) {
			return d.globalReceipts.RetireAndRotateIfActive(ctx, clientID, namespace)
		},
		ReclaimNamespace: func(ctx context.Context, namespace string) (string, string, bool, error) {
			return d.globalReceipts.ReclaimNamespace(ctx, namespace)
		},
		GlobalEvalConfig:         d.handleGlobalEvalConfig,
		GlobalReceiptLookup:      d.handleGlobalCommandReceipt,
		GlobalReceiptAcknowledge: d.handleGlobalReceiptAcknowledge,
		DaemonHandlers: map[string]DaemonMethodHandler{
			hostapi.MethodWorkspaceOpen:           d.handleWorkspaceOpen,
			hostapi.MethodWorkspaceRelease:        d.handleWorkspaceRelease,
			hostapi.MethodWorkspaceClose:          d.handleWorkspaceClose,
			hostapi.MethodWorkspaceList:           d.handleWorkspaceList,
			hostapi.MethodDaemonHealth:            d.handleDaemonHealth,
			hostapi.MethodDaemonDrain:             d.handleDaemonDrain,
			hostapi.MethodConfigSchema:            d.handleConfigSchema,
			hostapi.MethodConfigGet:               d.handleConfigGet,
			hostapi.MethodConfigPatch:             d.handleConfigPatch,
			hostapi.MethodConfigTrustSet:          d.handleConfigTrustSet,
			hostapi.MethodCredentialsStatus:       d.handleCredentialsStatus,
			hostapi.MethodCredentialsSet:          d.handleCredentialsSet,
			hostapi.MethodCredentialsDelete:       d.handleCredentialsDelete,
			hostapi.MethodMCPConfigGet:            d.handleMCPConfigGet,
			hostapi.MethodMCPConfigUpdate:         d.handleMCPConfigUpdate,
			hostapi.MethodPluginsDesiredUpdate:    d.handlePluginsDesiredUpdate,
			hostapi.MethodDebugDAPHost:            d.handleDebugDAPHost,
			hostapi.MethodDebugDAPDiscoverySet:    d.handleDebugDAPDiscoverySet,
			hostapi.MethodMCPConfigScopeGet:       d.handleMCPConfigScopeGet,
			hostapi.MethodMCPConfigRecordUpsert:   d.handleMCPConfigRecordUpsert,
			hostapi.MethodMCPConfigRecordDelete:   d.handleMCPConfigRecordDelete,
			hostapi.MethodProvidersTestConnection: d.handleProvidersTestConnection,
			hostapi.MethodProvidersDiscoverModels: d.handleProvidersDiscoverModels,
			hostapi.MethodSkillsSave:              d.handleGlobalSkill,
			hostapi.MethodSkillsDelete:            d.handleGlobalSkill,
			hostapi.MethodSkillsSetEnabled:        d.handleGlobalSkill,
		},
	})

	for _, method := range hostapi.Catalog() {
		if hostapi.IsBotMethod(method.Name) {
			d.ipc.SetDaemonHandler(method.Name, d.botHandler(method))
		}
	}

	ln := inst.Listener
	go func() {
		defer close(d.serveDone)
		if err := d.ipc.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
			// Shutdown joins this goroutine, so it cannot run inline here.
			go d.Shutdown(context.Background())
		}
	}()

	return d, nil
}

// Endpoint returns the published rendezvous endpoint info for this running daemon.
func (d *Daemon) Endpoint() EndpointInfo { return d.instance.Endpoint }

// Paths returns the resolved profile paths.
func (d *Daemon) Paths() ProfilePaths { return d.paths }

// Clients returns the daemon's live ClientStore.
func (d *Daemon) Clients() *ClientStore { return d.clients }

// GlobalReceipts returns the daemon's durable Global Control Receipt Store.
func (d *Daemon) GlobalReceipts() *GlobalReceiptStore { return d.globalReceipts }

// Workspaces returns the daemon's WorkspaceManager.
func (d *Daemon) Workspaces() *WorkspaceManager { return d.workspaces }

// IPC returns the underlying IPCServer (used by C7 to register config/credentials/MCP/plugin handlers).
func (d *Daemon) IPC() *IPCServer { return d.ipc }

// ConfigGeneration returns the daemon's monotonic config coordinator generation.
func (d *Daemon) ConfigGeneration() uint64 { return d.configGeneration.Load() }

// BumpConfigGeneration increments and returns the daemon's monotonic config generation.
func (d *Daemon) BumpConfigGeneration() uint64 { return d.configGeneration.Add(1) }

// Done is closed once the daemon has finished shutting down.
func (d *Daemon) Done() <-chan struct{} { return d.stopCh }

// State reports the daemon's current lifecycle state: ready, degraded, quiescing, or stopping.
func (d *Daemon) State() string {
	d.mu.Lock()
	quiescing := d.quiescing
	stopping := d.stopping
	d.mu.Unlock()
	if stopping {
		return hostapi.DaemonStateStopping
	}
	if quiescing {
		return hostapi.DaemonStateQuiescing
	}
	_, degraded := d.workspaces.Counts()
	if degraded > 0 {
		return hostapi.DaemonStateDegraded
	}
	return hostapi.DaemonStateReady
}

// Shutdown joins the one irreversible shutdown. A caller's cancellation can
// shorten the HTTP grace period, never abandon a writer or its locks.
func (d *Daemon) Shutdown(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	d.mu.Lock()
	if !d.stopping {
		d.startStoppingLocked(ctx, nil)
	}
	d.mu.Unlock()
	<-d.stopCh
	return d.stopErr
}

func (d *Daemon) acquireGlobalFlight(ctx context.Context, key string) (func(), error) {
	for {
		d.flightMu.Lock()
		if ch, ok := d.globalFlight[key]; ok {
			d.flightMu.Unlock()
			select {
			case <-ch:
				continue
			case <-ctx.Done():
				return nil, hostapi.NewError(hostapi.CodeOutcomeUnknown, "global command is still being admitted; read its receipt again")
			}
		}
		ch := make(chan struct{})
		d.globalFlight[key] = ch
		d.flightMu.Unlock()
		return func() {
			d.flightMu.Lock()
			delete(d.globalFlight, key)
			close(ch)
			d.flightMu.Unlock()
		}, nil
	}
}

func (d *Daemon) mapGlobalReceiptError(ctx context.Context, principalID string, err error) error {
	switch {
	case errors.Is(err, session.ErrHostNamespaceUnknown):
		active := ""
		if d.clients != nil && d.clients.IsActive(principalID) {
			if ns, aerr := d.globalReceipts.EnsureActiveNamespace(ctx, principalID); aerr == nil {
				active = ns.Namespace
			}
		}
		return hostapi.NewError(hostapi.CodeReconciliationRequired,
			"the command namespace is not active on this daemon; reconcile and use the namespace of a new handshake").
			WithDetails(map[string]string{"commandNamespace": active})
	case errors.Is(err, session.ErrHostReceiptForbidden):
		return hostapi.NewError(hostapi.CodePermissionDenied, "command receipt belongs to another client")
	case errors.Is(err, session.ErrHostReceiptConflict):
		return hostapi.NewError(hostapi.CodeIdempotencyConflict, "commandId reused with different intent or scope")
	case errors.Is(err, session.ErrHostReceiptNotFound):
		return hostapi.NewError(hostapi.CodeNotFound, "no command with this id was received in this namespace")
	case errors.Is(err, session.ErrHostReceiptCapacityExceeded):
		return host.DurableCapacityError(err)
	default:
		return hostapi.NewError(hostapi.CodeInternal, "durable receipt store error")
	}
}

func globalReceiptToPublic(rec session.HostCommandReceipt) hostapi.CommandReceipt {
	out := hostapi.CommandReceipt{
		CommandNamespace: rec.Namespace,
		CommandID:        rec.CommandID,
		Durability:       hostapi.ReceiptDurabilityDurable,
		DispositionRef:   rec.Disposition,
	}
	outcome := rec.Outcome
	switch rec.Phase {
	case session.HostReceiptReserved:
		out.Phase = hostapi.PhaseAdmitted
		if out.DispositionRef == "" {
			out.DispositionRef = "reserved"
		}
	case session.HostReceiptAdmitted:
		out.Phase = hostapi.PhaseAdmitted
	case session.HostReceiptSettled:
		out.Phase = hostapi.PhaseSettled
	case session.HostReceiptRejected:
		out.Phase = hostapi.PhaseRejected
		if strings.TrimSpace(rec.ErrorJSON) != "" {
			var he hostapi.Error
			if json.Unmarshal([]byte(rec.ErrorJSON), &he) == nil && he.Code != "" {
				out.Error = &he
			}
		}
	case session.HostReceiptTombstone:
		out.Phase = hostapi.PhaseSettled
		if original, ok := session.AcknowledgedOutcome(rec); ok {
			outcome = original
			out.DispositionRef = hostapi.ReceiptDispositionOutcomeUnknownAcknowledged
		} else if outcome == "" {
			out.Outcome = hostapi.OutcomeSucceeded
		}
		if out.DispositionRef == "" {
			out.DispositionRef = "tombstone"
		}
	}
	switch outcome {
	case "succeeded":
		out.Outcome = hostapi.OutcomeSucceeded
	case "failed":
		out.Outcome = hostapi.OutcomeFailed
	case "cancelled":
		out.Outcome = hostapi.OutcomeCancelled
	case "outcome_unknown", "interrupted":
		out.Outcome = hostapi.OutcomeUnknown
	}
	if rec.Disposition == session.HostDispositionOutcomeUnknown && out.Phase == hostapi.PhaseSettled && out.Outcome == "" {
		out.Outcome = hostapi.OutcomeUnknown
	}
	return out
}

// GlobalEffect tracks the pre-effect -> in-progress -> committed side-effect barrier for one
// durable global daemon mutation so errors occurring after an irreversible disk or lifecycle side
// effect NEVER settle the receipt as 'rejected' (WP-B2).
type GlobalEffect struct {
	inProgress  bool
	committed   bool
	disposition string
	base        session.HostCommandReceipt
	store       *GlobalReceiptStore
	tracker     *cleanupTracker
	cleanup     []*runtime.Engine
	verified    []*runtime.Engine
	armErr      error
}

// MarkInProgress records that the handler has entered an irreversible disk/lifecycle write.
func (e *GlobalEffect) MarkInProgress() {
	if e != nil {
		e.inProgress = true
	}
}

// MarkCommitted records that the irreversible side effect has landed on disk or in daemon state.
func (e *GlobalEffect) MarkCommitted() {
	if e != nil {
		e.inProgress = true
		e.committed = true
	}
}

// armCleanup must commit before touching live resources or publishing their new
// configuration. The receipt reservation by itself is not resource authority.
func (e *GlobalEffect) armCleanup(ctx context.Context, engines ...*runtime.Engine) error {
	if len(engines) == 0 {
		return nil
	}
	// SQLite identifies a target by its state directory. Never collapse two
	// different live Engine registrations into the same persisted target.
	seen := make(map[string]*runtime.Engine, len(engines))
	unique := make([]*runtime.Engine, 0, len(engines))
	for _, eng := range engines {
		if eng == nil {
			return markPreEffect(hostapi.NewError(hostapi.CodePreconditionFailed, "missing cleanup target"))
		}
		path := eng.StateInfo().Path
		if path == "" {
			return markPreEffect(hostapi.NewError(hostapi.CodePreconditionFailed, "missing cleanup target identity"))
		}
		if other, ok := seen[path]; ok {
			if other != eng {
				return markPreEffect(hostapi.NewError(hostapi.CodePreconditionFailed, "ambiguous cleanup target identity"))
			}
			continue
		}
		seen[path] = eng
		unique = append(unique, eng)
	}
	engines = unique
	e.armErr = e.store.armCleanup(ctx, e.base, engineStateDirs(engines))
	if e.armErr != nil {
		return e.armErr
	}
	for _, eng := range engines {
		e.tracker.hold(eng)
	}
	e.cleanup = engines
	e.disposition = session.HostDispositionCleanupPending
	return nil
}

func (e *GlobalEffect) verifyCleanup(eng *runtime.Engine) {
	if e == nil || eng == nil || !slices.Contains(e.cleanup, eng) || slices.Contains(e.verified, eng) {
		return
	}
	e.verified = append(e.verified, eng)
	if len(e.verified) == len(e.cleanup) {
		e.disposition = ""
	}
}

func isProvablyPreEffectGlobalError(ctx context.Context, err error) bool {
	if err == nil {
		return false
	}
	// Explicit effect-boundary markers from the handler win over code-based classification
	// (P2INC-OPUS-F04): a marked pre-effect refusal is rejected even when the request was cancelled,
	// and a marked effect-uncertain failure is never rejected, whatever its code.
	var pre *preEffectError
	if errors.As(err, &pre) {
		return true
	}
	var uncertain *effectUncertainError
	if errors.As(err, &uncertain) {
		return false
	}
	if ctx != nil && ctx.Err() != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if he, ok := hostapi.AsError(err); ok {
		switch he.Code {
		case hostapi.CodeInvalidArgument, hostapi.CodeNotFound, hostapi.CodePermissionDenied,
			hostapi.CodeNotAuthenticated, hostapi.CodeWorkspaceUntrusted, hostapi.CodeLeaseConflict,
			hostapi.CodePreconditionFailed, hostapi.CodeStaleEpoch,
			hostapi.CodeRunHeld, hostapi.CodeSchemaTooNew, hostapi.CodeNotSupported,
			hostapi.CodeServerDraining, hostapi.CodeIdempotencyConflict, hostapi.CodePayloadTooLarge:
			return true
		default:
			return false
		}
	}
	return false
}

func (d *Daemon) checkPostEffectHook(method string) error {
	if d != nil && d.testPostEffectHook != nil {
		return d.testPostEffectHook(method)
	}
	return nil
}

// RunGlobalDurable executes one daemon/global mutation under the Global Control Receipt Domain
// (<stateDir>/global_receipts.db) with single-flight dedup, replay fencing, WP-B2 post-effect
// error truth, and V12-04 post-commit encode protection.
func (d *Daemon) RunGlobalDurable(
	ctx context.Context,
	client *AuthenticatedClient,
	method string,
	req hostapi.IPCRequest,
	intentDigest string,
	execFn func(effect *GlobalEffect) (any, error),
) (any, *hostapi.CommandReceipt, error) {
	if req.Command == nil || strings.TrimSpace(req.Command.CommandNamespace) == "" || strings.TrimSpace(req.Command.CommandID) == "" {
		return nil, nil, hostapi.NewError(hostapi.CodeInvalidArgument, "command metadata (commandNamespace and commandId) is required")
	}
	if len(req.Command.RequiredCapabilities) > 0 {
		reqCaps, err := canonicalRequiredCapabilities(req.Command.RequiredCapabilities)
		if err != nil {
			return nil, nil, err
		}
		if err := verifyDaemonRequiredCapabilities(client, effectiveIPCMinor(ctx), reqCaps); err != nil {
			return nil, nil, err
		}
		// Opus O05: bind canonical requiredCapabilities into intentDigest so reusing the same
		// commandId with a different requiredCapabilities set returns IDEMPOTENCY_CONFLICT.
		if !boundGlobalMethod(method) {
			bound := intentDigest + "\x00" + strings.Join(reqCaps, ",")
			if hostapi.IsBotMethod(method) {
				intentDigest = d.globalReceipts.SensitiveIntentDigest(method+"#reqcaps", client.ClientID, bound)
			} else {
				intentDigest = PlainIntentDigest(method+"#reqcaps", client.ClientID, []byte(bound))
			}
		}
	}
	ns := strings.TrimSpace(req.Command.CommandNamespace)
	cid := strings.TrimSpace(req.Command.CommandID)
	release, err := d.acquireGlobalFlight(ctx, ns+"\x00"+cid)
	if err != nil {
		return nil, nil, err
	}
	defer release()

	baseRec := session.HostCommandReceipt{
		Namespace:    ns,
		CommandID:    cid,
		PrincipalID:  client.ClientID,
		WorkspaceID:  GlobalControlWorkspace,
		Method:       method,
		IntentDigest: intentDigest,
	}
	var binding p4GlobalBinding
	if boundGlobalMethod(method) {
		a, ok := ctx.Value(p4GlobalKey{}).(*host.P4Coordinator)
		if !ok || a.Method() != method || !strings.HasPrefix(intentDigest, "hmac-sha256:") {
			return nil, nil, hostapi.NewError(hostapi.CodeNotSupported, "")
		}
		binding.Scope, binding.Checkout, binding.Required = a.ReceiptBinding()
		baseRec.ResultJSON = binding.seal(nil)
	}
	existing, created, err := d.globalReceipts.Reserve(ctx, baseRec)
	if err != nil {
		if errors.Is(err, session.ErrHostNamespaceSaturated) {
			// P2INC-OPUS-F02: the global namespace authority rotates the saturated namespace; the
			// command was not admitted and must be resent in the fresh namespace.
			active, _, rerr := d.globalReceipts.RetireAndRotateIfActive(context.WithoutCancel(ctx), client.ClientID, ns)
			if rerr != nil {
				return nil, nil, host.DurableCapacityError(err)
			}
			return nil, nil, hostapi.NewError(hostapi.CodeReconciliationRequired,
				"the command namespace is full and was rotated; resend new commands in the namespace named in details").
				WithDetails(map[string]string{"commandNamespace": active})
		}
		return nil, nil, d.mapGlobalReceiptError(ctx, client.ClientID, err)
	}
	if !created && existing != nil {
		pub := globalReceiptToPublic(*existing)
		switch existing.Phase {
		case session.HostReceiptRejected:
			if pub.Error != nil {
				return nil, nil, pub.Error
			}
			return nil, nil, hostapi.NewError(hostapi.CodeInternal, "command was rejected")
		case session.HostReceiptSettled, session.HostReceiptTombstone:
			if existing.Disposition != "" || strings.TrimSpace(existing.ResultJSON) == "" {
				return nil, nil, hostapi.NewError(hostapi.CodeOutcomeUnknown, "previous global command requires reconciliation").WithDetails(pub)
			}
			if boundGlobalMethod(method) {
				var prior p4GlobalBinding
				if json.Unmarshal([]byte(existing.ResultJSON), &prior) != nil || len(prior.Reply) == 0 ||
					prior.Scope != binding.Scope || prior.Checkout != binding.Checkout || !slices.Equal(prior.Required, binding.Required) ||
					existing.Outcome != "succeeded" {
					return nil, nil, hostapi.NewError(hostapi.CodeOutcomeUnknown, "")
				}
				return prior.Reply, &pub, nil
			}
			if method == hostapi.MethodBotBindingPut || method == hostapi.MethodBotBindingRevoke {
				if err := d.bots.authorizeBindingReplay(ctx, client, existing.ResultJSON); err != nil {
					return nil, nil, botError(err)
				}
			}
			return json.RawMessage(existing.ResultJSON), &pub, nil
		default:
			return nil, nil, hostapi.NewError(hostapi.CodeOutcomeUnknown, "global command is still in progress; reconcile via command.receipt").WithDetails(pub)
		}
	}

	effect := &GlobalEffect{base: baseRec, store: d.globalReceipts, tracker: d.cleanup}
	commit := func(rec session.HostCommandReceipt) error {
		settleCtx := context.WithoutCancel(ctx)
		if len(effect.cleanup) == 0 {
			return d.globalReceipts.Commit(settleCtx, rec)
		}
		err := d.globalReceipts.settleCleanup(settleCtx, rec, engineStateDirs(effect.verified))
		key := cleanupKey{rec.Namespace, rec.CommandID}
		for _, eng := range effect.cleanup {
			proven := slices.Contains(effect.verified, eng)
			if err == nil && proven {
				d.cleanup.release(eng)
			} else {
				d.cleanup.attach(eng, key, proven)
			}
		}
		return err
	}
	resp, execErr := execFn(effect)
	if effect.armErr != nil {
		// Leave the reservation in place, without claiming that the failed
		// registration (or a refusal) was persisted. No effect was started.
		return nil, nil, hostapi.NewError(hostapi.CodeOutcomeUnknown, "could not establish durable cleanup authority; reconcile via command.receipt")
	}
	if execErr != nil {
		// WP-B2: Never falsely settle as 'rejected' once an irreversible global side effect
		// committed or entered an ambiguous write phase.
		if effect.committed || (effect.inProgress && !isProvablyPreEffectGlobalError(ctx, execErr)) {
			disp := effect.disposition
			if disp == "" {
				disp = session.HostDispositionOutcomeUnknown
			}
			outcome := "outcome_unknown"
			if effect.committed && disp == session.HostDispositionCleanupPending {
				outcome = "succeeded"
			}
			unkRec := baseRec
			unkRec.Phase = session.HostReceiptSettled
			unkRec.Outcome = outcome
			unkRec.Disposition = disp
			if cerr := commit(unkRec); cerr != nil {
				return nil, nil, hostapi.NewError(hostapi.CodeOutcomeUnknown, "global command side effect may have committed, and durable receipt settlement failed; reconcile via command.receipt")
			}
			pub := globalReceiptToPublic(unkRec)
			return nil, nil, hostapi.NewError(hostapi.CodeOutcomeUnknown, "global command side effect may have committed before an error occurred; reconcile via command.receipt").WithDetails(pub)
		}
		he, ok := hostapi.AsError(execErr)
		if !ok {
			he = hostapi.NewError(hostapi.CodeInternal, "global daemon command failed")
		}
		errRaw, _ := json.Marshal(he)
		rejRec := baseRec
		rejRec.Phase = session.HostReceiptRejected
		rejRec.ErrorJSON = string(errRaw)
		if cerr := commit(rejRec); cerr != nil {
			// P2INC-OPUS-F04: the refusal is not durably recorded, so command.receipt cannot report it
			// (the reservation stays in flight and startup recovery settles it outcome_unknown). Never
			// answer with a rejection the durable record does not hold.
			return nil, nil, hostapi.NewError(hostapi.CodeOutcomeUnknown, "the command was refused, but its durable receipt could not be settled; reconcile via command.receipt")
		}
		return nil, nil, he
	}

	var rawOut []byte
	var encErr error
	if d.testEncodeHook != nil {
		encErr = d.testEncodeHook(method, resp)
	}
	if encErr == nil {
		rawOut, encErr = json.Marshal(resp)
	}
	if encErr != nil || len(rawOut) > hostapi.MaxPageBytes {
		// V12-04: global side effect ALREADY committed; never mark rejected. An unverified cleanup
		// stays cleanup_pending: its release then leaves outcome_unknown, because no result was
		// recorded for the caller (SOL-P2-CONS-01).
		unkRec := baseRec
		unkRec.Phase = session.HostReceiptSettled
		unkRec.Outcome = "succeeded"
		if hostapi.IsV17Skill(method) {
			unkRec.Outcome = "outcome_unknown"
		}
		unkRec.Disposition = session.HostDispositionOutcomeUnknown
		if effect.disposition == session.HostDispositionCleanupPending {
			unkRec.Disposition = session.HostDispositionCleanupPending
		}
		_ = commit(unkRec)
		return nil, nil, hostapi.NewError(hostapi.CodeOutcomeUnknown, "global command committed, but response encoding failed; reconcile via command.receipt")
	}

	settledRec := baseRec
	settledRec.Phase = session.HostReceiptSettled
	settledRec.Outcome = "succeeded"
	if effect.disposition == session.HostDispositionOutcomeUnknown {
		settledRec.Outcome = string(hostapi.OutcomeUnknown)
	}
	settledRec.Disposition = effect.disposition
	settledRec.ResultJSON = string(rawOut)
	if boundGlobalMethod(method) {
		settledRec.ResultJSON = binding.seal(rawOut)
	}
	if cerr := commit(settledRec); cerr != nil {
		// P2-FINAL-03 (SOL-P2-F03): global side effect ALREADY committed, but durable receipt
		// settlement write failed. Never return INTERNAL or fabricate unpersisted settled receipt
		// details; preserve the 'reserved' row & replay fence and return honest OUTCOME_UNKNOWN
		// (outbound revocation in serveDaemonHandler still converts to PERMISSION_DENIED with zero disclosure).
		return nil, nil, hostapi.NewError(hostapi.CodeOutcomeUnknown, "global command committed, but durable receipt settlement failed; reconcile via command.receipt")
	}
	pub := globalReceiptToPublic(settledRec)
	return json.RawMessage(rawOut), &pub, nil
}

func (d *Daemon) handleGlobalEvalConfig(context.Context, *AuthenticatedClient, hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
	return host.P4EvalConfig(d.workspaces.cfg.Eval), nil, nil
}

func (d *Daemon) handleGlobalCommandReceipt(ctx context.Context, client *AuthenticatedClient, req hostapi.ReceiptRequest) (hostapi.CommandReceipt, error) {
	if strings.TrimSpace(req.CommandNamespace) == "" || strings.TrimSpace(req.CommandID) == "" {
		return hostapi.CommandReceipt{}, hostapi.NewError(hostapi.CodeInvalidArgument, "commandNamespace and commandId are required")
	}
	release, err := d.acquireGlobalFlight(ctx, req.CommandNamespace+"\x00"+req.CommandID)
	if err != nil {
		return hostapi.CommandReceipt{}, err
	}
	release()
	rec, err := d.globalReceipts.Get(ctx, req.CommandNamespace, req.CommandID, client.ClientID)
	if err != nil {
		return hostapi.CommandReceipt{}, d.mapGlobalReceiptError(ctx, client.ClientID, err)
	}
	if hostapi.IsBotMethod(rec.Method) {
		if err := holdBotReceipt(ctx, client, rec); err != nil {
			return hostapi.CommandReceipt{}, err
		}
	}
	if boundGlobalMethod(rec.Method) {
		if err := d.holdP4GlobalReceipt(ctx, client, rec); err != nil {
			return hostapi.CommandReceipt{}, err
		}
	}
	return globalReceiptToPublic(rec), nil
}

// handleGlobalReceiptAcknowledge serves execution.receipt.acknowledge for the global control receipt
// domain (scope.workspaceId empty; P2INC-OPUS-F03). The authenticated client may acknowledge only its
// own settled outcome-unknown receipts; nothing is reserved, so it works when the principal's
// new-command budget is exhausted.
func (d *Daemon) handleGlobalReceiptAcknowledge(ctx context.Context, client *AuthenticatedClient, cmd *hostapi.IPCCommandMeta, req hostapi.AcknowledgeReceiptRequest) (hostapi.AcknowledgeReceiptResult, error) {
	if err := host.ValidateAcknowledgeTarget(req, cmd); err != nil {
		return hostapi.AcknowledgeReceiptResult{}, err
	}
	release, err := d.acquireGlobalFlight(ctx, req.CommandNamespace+"\x00"+req.CommandID)
	if err != nil {
		return hostapi.AcknowledgeReceiptResult{}, err
	}
	release()
	rec, gerr := d.globalReceipts.Get(ctx, req.CommandNamespace, req.CommandID, client.ClientID)
	if gerr != nil {
		return hostapi.AcknowledgeReceiptResult{}, host.AcknowledgeReceiptError(gerr)
	}
	if hostapi.IsBotMethod(rec.Method) {
		if err := holdBotReceipt(ctx, client, rec); err != nil {
			return hostapi.AcknowledgeReceiptResult{}, err
		}
	} else if boundGlobalMethod(rec.Method) {
		if err := d.holdP4GlobalReceipt(ctx, client, rec); err != nil {
			return hostapi.AcknowledgeReceiptResult{}, err
		}
	}
	res, err := d.globalReceipts.AcknowledgeOutcomeUnknown(ctx, req.CommandNamespace, req.CommandID, client.ClientID)
	if err != nil {
		return hostapi.AcknowledgeReceiptResult{}, host.AcknowledgeReceiptError(err)
	}
	return hostapi.AcknowledgeReceiptResult{
		Receipt:             globalReceiptToPublic(res.Receipt),
		Acknowledged:        res.Acknowledged,
		AlreadyAcknowledged: res.AlreadyAcknowledged,
	}, nil
}

func (d *Daemon) handleWorkspaceOpen(ctx context.Context, client *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
	var p hostapi.WorkspaceOpenRequest
	if err := host.DecodeStrict(req.Params, &p); err != nil {
		return nil, nil, err
	}
	digest := PlainIntentDigest(hostapi.MethodWorkspaceOpen, client.ClientID, req.Params)
	result, receipt, err := d.RunGlobalDurable(ctx, client, hostapi.MethodWorkspaceOpen, req, digest, func(effect *GlobalEffect) (any, error) {
		effect.MarkInProgress()
		view, err := d.workspaces.Open(ctx, client, p.Path, p.KeepOpen)
		if err != nil {
			return nil, err
		}
		effect.MarkCommitted()
		if herr := d.checkPostEffectHook(hostapi.MethodWorkspaceOpen); herr != nil {
			return nil, herr
		}
		return view, nil
	})
	// A durable replay is a historical result. A close and reopen can keep the
	// same workspace and database IDs without preserving this attachment. Keep
	// the receipt intact, but never hand out a dead attachment as a live one.
	if replay, ok := result.(json.RawMessage); ok && err == nil {
		var opened hostapi.WorkspaceOpenView
		if json.Unmarshal(replay, &opened) != nil {
			return nil, nil, hostapi.NewError(hostapi.CodeOutcomeUnknown, "invalid workspace.open result")
		}
		if _, err := d.workspaces.CheckAttachment(client.ClientID, opened.Workspace.WorkspaceID, opened.AttachmentID); err != nil {
			return nil, nil, err
		}
	}
	return result, receipt, err
}

func (d *Daemon) handleWorkspaceRelease(ctx context.Context, client *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
	var p hostapi.WorkspaceReleaseRequest
	if err := host.DecodeStrict(req.Params, &p); err != nil {
		return nil, nil, err
	}
	digest := PlainIntentDigest(hostapi.MethodWorkspaceRelease, client.ClientID, req.Params)
	return d.RunGlobalDurable(ctx, client, hostapi.MethodWorkspaceRelease, req, digest, func(effect *GlobalEffect) (any, error) {
		effect.MarkInProgress()
		res, err := d.workspaces.Release(client, p.Scope.WorkspaceID, p.AttachmentID)
		if err != nil {
			return nil, err
		}
		effect.MarkCommitted()
		if herr := d.checkPostEffectHook(hostapi.MethodWorkspaceRelease); herr != nil {
			return nil, herr
		}
		return res, nil
	})
}

func (d *Daemon) handleWorkspaceClose(ctx context.Context, client *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
	var p hostapi.WorkspaceCloseRequest
	if err := host.DecodeStrict(req.Params, &p); err != nil {
		return nil, nil, err
	}
	digest := PlainIntentDigest(hostapi.MethodWorkspaceClose, client.ClientID, req.Params)
	return d.RunGlobalDurable(ctx, client, hostapi.MethodWorkspaceClose, req, digest, func(effect *GlobalEffect) (any, error) {
		res, err := d.workspaces.Close(ctx, client, p.Scope.WorkspaceID, p.Confirm, func(eng *runtime.Engine) error {
			return effect.armCleanup(ctx, eng)
		}, effect.verifyCleanup)
		if err != nil {
			return nil, err
		}
		effect.MarkCommitted()
		if res.State == hostapi.WorkspaceStateClosed {
			d.cleanup.poke() // Another command may be waiting for this Engine.
		}
		if herr := d.checkPostEffectHook(hostapi.MethodWorkspaceClose); herr != nil {
			return nil, herr
		}
		return res, nil
	})
}

func (d *Daemon) handleWorkspaceList(ctx context.Context, client *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
	var p hostapi.WorkspaceListRequest
	if err := host.DecodeStrict(req.Params, &p); err != nil {
		return nil, nil, err
	}
	return hostapi.WorkspaceListView{
		Workspaces: d.workspaces.List(ctx, client),
	}, nil, nil
}

func (d *Daemon) handleDaemonHealth(_ context.Context, _ *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
	var p hostapi.DaemonHealthRequest
	if err := host.DecodeStrict(req.Params, &p); err != nil {
		return nil, nil, err
	}
	total, degraded := d.workspaces.Counts()
	return hostapi.DaemonHealthView{
		ServerInstanceID: d.instance.Endpoint.ServerInstanceID,
		HostAPI:          hostapi.APIVersion,
		WireProtocol:     hostapi.WireProtocolVersion,
		ProductVersion:   d.workspaces.cfg.ProductVersion,
		State:            d.State(),
		StartedAt:        d.instance.Endpoint.StartedAt,
		WorkspaceCount:   total,
		DegradedCount:    degraded,
		ActiveStreams:    d.tracker.ActiveStreams(),
		ConfigGeneration: d.configGeneration.Load(),
	}, nil, nil
}

func (d *Daemon) handleDaemonDrain(ctx context.Context, client *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
	var p hostapi.DaemonDrainRequest
	if err := host.DecodeStrict(req.Params, &p); err != nil {
		return nil, nil, err
	}
	digest := PlainIntentDigest(hostapi.MethodDaemonDrain, client.ClientID, req.Params)
	var stop *drainStop
	result, receipt, err := d.RunGlobalDurable(ctx, client, hostapi.MethodDaemonDrain, req, digest, func(effect *GlobalEffect) (any, error) {
		return d.drain(ctx, client, p, effect, &stop)
	})
	// The last writer is this command's settlement, including on an encode
	// failure. Only its initiating call participates, never a replay.
	if stop != nil {
		defer stop.cancel()
		close(stop.settled)
		if stop.clean {
			select {
			case <-stop.released:
				if d.stopErr != nil {
					return nil, nil, hostapi.NewError(hostapi.CodeOutcomeUnknown, "daemon cleanup could not be confirmed")
				}
			case <-stop.wait.Done():
				if err == nil {
					return hostapi.DaemonDrainResult{State: hostapi.DaemonStateStopping, Unconfirmed: true, Workspaces: []hostapi.ManagedWorkspaceView{}}, receipt, nil
				}
			}
		}
	}
	return result, receipt, err
}
