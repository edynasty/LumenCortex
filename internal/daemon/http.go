package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
)

// ExpectedIPCHost is the strict Host header required on every local Unix socket HTTP/1.1 request
// to defeat DNS-rebinding and cross-origin local requests (HP-06).
const ExpectedIPCHost = "lumencortex.local"

// WorkspaceResolver resolves a workspaceId to its live shared *host.WorkspaceFacade.
type WorkspaceResolver interface {
	ResolveWorkspace(workspaceID string) (*host.WorkspaceFacade, string /* canonicalPath */, error)
}

// DaemonMethodHandler handles one daemon-scoped Host API 1.3 method (workspace.*, daemon.*,
// config.*, credentials.*, mcp.*, plugins.*).
type DaemonMethodHandler func(ctx context.Context, client *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error)

// HandshakeHook supplies daemon-level handshake fields when a client calls POST /host/handshake
// without a workspace scope (or with a workspace scope).
type HandshakeHook func(ctx context.Context, client *AuthenticatedClient, req hostapi.HandshakeRequest) (hostapi.HandshakeResponse, error)

// IPCServerConfig configures the strict HTTP/1.1-over-UDS server.
type IPCServerConfig struct {
	ServerInstanceID string
	ProductVersion   string
	Clients          *ClientStore
	Tracker          *ConnTracker
	Workspaces       WorkspaceResolver
	Handshake        HandshakeHook
	// DaemonHandlers maps daemon-scoped methods (workspace.*, daemon.*, config.*, credentials.*,
	// mcp.*, plugins.*) to their implementations.
	DaemonHandlers map[string]DaemonMethodHandler
	// NamespaceForClient returns the active durable CommandNamespace for (clientID, workspaceID)
	// without rotating it on ordinary workspace calls.
	NamespaceForClient func(clientID, workspaceID string) string
	// HandshakeNamespaceForClient returns the active durable CommandNamespace for host.handshake,
	// rotating away from any namespace carrying a fenced workspace continuity record (P2-FINAL-01).
	HandshakeNamespaceForClient func(clientID string) string
	// WorkspaceContinuity binds workspace receipt namespaces to external global continuity (P2-FINAL-01).
	WorkspaceContinuity host.WorkspaceContinuityCoordinator
	// ResolveNamespace validates a client-supplied commandNamespace against the daemon's
	// authoritative namespace registry and returns its status ("active"|"retired") and current active namespace.
	ResolveNamespace func(ctx context.Context, clientID, namespace string) (status string, activeNamespace string, err error)
	// RetireNamespace atomically retires a saturated daemon-issued namespace in global_receipts.db
	// and mints a fresh active namespace so workspace traffic stays bounded (WP-B1).
	RetireNamespace func(ctx context.Context, clientID, namespace string) (newActiveNamespace string, rotated bool, err error)
	// ReclaimNamespace lets the namespace authority rotate a daemon-issued namespace of any principal
	// that a workspace store selected as a store-wide reclaim victim (P2INC-OPUS-F05).
	ReclaimNamespace func(ctx context.Context, namespace string) (principalID, activeNamespace string, rotated bool, err error)
	// GlobalEvalConfig serves only the unscoped form. Scoped reads require a live attachment.
	GlobalEvalConfig DaemonMethodHandler
	// GlobalReceiptLookup resolves command.receipt calls whose scope.workspaceId is empty against
	// the daemon's Global Control Receipt Domain (<stateDir>/global_receipts.db).
	GlobalReceiptLookup func(ctx context.Context, client *AuthenticatedClient, req hostapi.ReceiptRequest) (hostapi.CommandReceipt, error)
	// GlobalReceiptAcknowledge resolves execution.receipt.acknowledge calls whose scope.workspaceId is
	// empty against the Global Control Receipt Domain (P2INC-OPUS-F03).
	GlobalReceiptAcknowledge func(ctx context.Context, client *AuthenticatedClient, cmd *hostapi.IPCCommandMeta, req hostapi.AcknowledgeReceiptRequest) (hostapi.AcknowledgeReceiptResult, error)
	// SensitiveIntentDigest computes the server-keyed HMAC binding for input-sensitive durable
	// commands (terminal.write); wired to the daemon's global receipt domain.
	SensitiveIntentDigest func(method, clientID string, canonical []byte) string
	// UnaryWriteTimeout overrides DefaultUnaryWriteTimeout when positive.
	UnaryWriteTimeout time.Duration
	// StreamWriteTimeout overrides DefaultStreamWriteTimeout when positive.
	StreamWriteTimeout time.Duration
	// PeerVerifier overrides OS peer-credential verification (tests only).
	PeerVerifier func(net.Conn) (PeerCredentials, error)
}

// IPCServer serves the Host API 1.3 over a local Unix domain socket using strict HTTP/1.1 + JSON
// and NDJSON streams.
type IPCServer struct {
	cfg            IPCServerConfig
	unaryTimeout   time.Duration
	streamTimeout  time.Duration
	httpServer     *http.Server
	mu             sync.RWMutex
	daemonHandlers map[string]DaemonMethodHandler
	draining       atomic.Bool
	requests       map[*ipcRequest]context.CancelFunc // guarded by mu; sealed before waiting
	requestsDone   sync.WaitGroup
	sealed         bool
}

type localPeerKey struct{}

// NewIPCServer constructs an IPCServer ready to serve a Unix domain socket listener.
func NewIPCServer(cfg IPCServerConfig) *IPCServer {
	if cfg.Tracker == nil {
		cfg.Tracker = NewConnTracker()
	}
	unaryTimeout := cfg.UnaryWriteTimeout
	if unaryTimeout <= 0 {
		unaryTimeout = DefaultUnaryWriteTimeout
	}
	streamTimeout := cfg.StreamWriteTimeout
	if streamTimeout <= 0 {
		streamTimeout = DefaultStreamWriteTimeout
	}
	handlers := make(map[string]DaemonMethodHandler, len(cfg.DaemonHandlers))
	for k, v := range cfg.DaemonHandlers {
		handlers[k] = v
	}
	s := &IPCServer{
		cfg:            cfg,
		unaryTimeout:   unaryTimeout,
		streamTimeout:  streamTimeout,
		daemonHandlers: handlers,
		requests:       make(map[*ipcRequest]context.CancelFunc),
	}
	s.httpServer = &http.Server{
		Handler:           s,
		ReadHeaderTimeout: DefaultHeaderReadTimeout,
		IdleTimeout:       DefaultIdleTimeout,
		MaxHeaderBytes:    16 << 10,
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			tc := &TrackedConn{conn: c}
			if pc, ok := c.(*peerAuthedConn); ok {
				tc.conn = pc.Conn
				tc.creds = pc.creds
				// A test verifier or another transport cannot authorize Finder targets.
				if _, local := pc.Conn.(*net.UnixConn); local && s.cfg.PeerVerifier == nil {
					ctx = context.WithValue(ctx, localPeerKey{}, true)
				}
			}
			return context.WithValue(ctx, trackedConnKey{}, tc)
		},
	}
	return s
}

// SetDaemonHandler registers or replaces one daemon-scoped method handler.
func (s *IPCServer) SetDaemonHandler(method string, h DaemonMethodHandler) {
	s.mu.Lock()
	s.daemonHandlers[method] = h
	s.mu.Unlock()
}

// SetDraining toggles server-wide draining refusal for new admissions.
func (s *IPCServer) SetDraining(v bool) { s.draining.Store(v) }

// Serve accepts Unix domain socket connections from ln, enforcing OS peer-credential checks before
// HTTP parsing.
func (s *IPCServer) Serve(ln net.Listener) error {
	if ln == nil {
		return net.ErrClosed
	}
	wrapped := &peerCredListener{Listener: ln, verify: s.cfg.PeerVerifier}
	return s.httpServer.Serve(wrapped)
}

// Shutdown gracefully drains the HTTP server and severs remaining tracked connections on timeout.
func (s *IPCServer) Shutdown(ctx context.Context) error {
	s.draining.Store(true)
	err := s.httpServer.Shutdown(ctx)
	s.cfg.Tracker.SeverAll()
	return err
}

// Close immediately closes the HTTP server and severs every tracked connection.
func (s *IPCServer) Close() error {
	s.draining.Store(true)
	s.cfg.Tracker.SeverAll()
	return s.httpServer.Close()
}

// ServeHTTP enforces strict HTTP/1.1, Host, forbidden browser/proxy headers, Content-Type,
// MaxRequestBytes, bearer authentication, A3 IPC allowlist, and P2-ENG-03 outbound grant guards.
func (s *IPCServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	if r.Method != http.MethodPost {
		writeHostError(w, hostapi.NewError(hostapi.CodeInvalidArgument, "IPC endpoints require POST"))
		return
	}
	if !strings.EqualFold(strings.TrimSpace(r.Host), ExpectedIPCHost) {
		writeHostError(w, hostapi.NewError(hostapi.CodePermissionDenied, "invalid IPC Host header"))
		return
	}
	for _, forbidden := range []string{"Origin", "Referer", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "Forwarded"} {
		if r.Header.Get(forbidden) != "" {
			writeHostError(w, hostapi.NewError(hostapi.CodePermissionDenied, "browser or proxy headers are rejected on local IPC"))
			return
		}
	}
	ct := r.Header.Get("Content-Type")
	mediaType, _, err := mime.ParseMediaType(ct)
	if err != nil || !strings.EqualFold(mediaType, "application/json") {
		writeHostError(w, hostapi.NewError(hostapi.CodeInvalidArgument, "Content-Type must be application/json"))
		return
	}

	token, ok := parseBearerToken(r.Header.Get("Authorization"))
	if !ok {
		writeHostError(w, hostapi.NewError(hostapi.CodeNotAuthenticated, "missing or invalid Authorization bearer token"))
		return
	}
	if s.cfg.Clients == nil {
		writeHostError(w, hostapi.NewError(hostapi.CodeInternal, "daemon client store is not configured"))
		return
	}
	// Authenticate may synchronize revocations into the receipt store. Track
	// even a stalled body, so shutdown can interrupt it before closing storage.
	s.mu.Lock()
	if s.sealed {
		s.mu.Unlock()
		writeHostError(w, hostapi.NewError(hostapi.CodeServerDraining, "daemon is shutting down"))
		return
	}
	tc, _ := r.Context().Value(trackedConnKey{}).(*TrackedConn)
	ticket := &ipcRequest{done: make(chan struct{}), conn: tc}
	ctx, cancel := context.WithCancel(r.Context())
	s.requests[ticket] = cancel
	s.requestsDone.Add(1)
	s.mu.Unlock()
	defer func() {
		cancel()
		s.mu.Lock()
		if _, ok := s.requests[ticket]; ok {
			delete(s.requests, ticket)
			s.requestsDone.Done()
		}
		s.mu.Unlock()
		close(ticket.done)
	}()
	r = r.WithContext(context.WithValue(ctx, ipcRequestKey{}, ticket))
	client, err := s.cfg.Clients.Authenticate(token)
	if err != nil {
		writeHostError(w, hostapi.NewError(hostapi.CodeNotAuthenticated, "client authentication failed"))
		return
	}

	rawBody, err := readBoundedBody(w, r)
	if err != nil {
		writeHostError(w, err)
		return
	}

	switch {
	case r.URL.Path == "/host/handshake":
		s.handleRPC(w, r, client, hostapi.MethodHandshake, rawBody)
	case strings.HasPrefix(r.URL.Path, "/host/v1/rpc/"):
		method := strings.TrimPrefix(r.URL.Path, "/host/v1/rpc/")
		s.handleRPC(w, r, client, method, rawBody)
	case strings.HasPrefix(r.URL.Path, "/host/v1/stream/"):
		method := strings.TrimPrefix(r.URL.Path, "/host/v1/stream/")
		s.handleStream(w, r, client, method, rawBody)
	default:
		writeHostError(w, hostapi.NewError(hostapi.CodeNotFound, "unknown IPC route"))
	}
}

func (s *IPCServer) handleRPC(w http.ResponseWriter, r *http.Request, client *AuthenticatedClient, method string, rawBody []byte) {
	if s.draining.Load() && method != hostapi.MethodDaemonHealth && method != hostapi.MethodWorkspaceList {
		writeHostError(w, hostapi.NewError(hostapi.CodeServerDraining, "daemon is shutting down"))
		return
	}
	m, ok := hostapi.LookupMethod(method)
	if !ok {
		writeHostError(w, hostapi.NewError(hostapi.CodeNotSupported, fmt.Sprintf("method %q is not in Host API %s", method, hostapi.APIVersion)))
		return
	}
	if !hostapi.IPCMethodAllowed(m.Name) {
		writeHostError(w, hostapi.NewError(hostapi.CodeNotSupported, fmt.Sprintf("method %q is embedded-only and not exposed over daemon IPC", m.Name)))
		return
	}
	if m.Kind != hostapi.KindQuery && m.Kind != hostapi.KindCommand {
		writeHostError(w, hostapi.NewError(hostapi.CodeInvalidArgument, fmt.Sprintf("method %q is a %s method; use /host/v1/stream/%s", m.Name, m.Kind, m.Name)))
		return
	}

	var envReq hostapi.IPCRequest
	if err := host.DecodeStrict(rawBody, &envReq); err != nil {
		writeHostError(w, err)
		return
	}
	if len(envReq.Params) == 0 {
		envReq.Params = json.RawMessage(`{}`)
	}

	tc, _ := r.Context().Value(trackedConnKey{}).(*TrackedConn)
	var offer *string
	if m.Name == hostapi.MethodHandshake {
		var hs hostapi.HandshakeRequest
		if err := host.DecodeStrict(envReq.Params, &hs); err != nil {
			writeHostError(w, err)
			return
		}
		offer = &hs.HostAPI
	}
	r, minor, err := admitIPCMethod(r, tc, m, offer)
	if err != nil {
		writeHostError(w, err)
		return
	}

	// WP8 parameters are strictly decoded and granted before workspace resolution.
	wp8 := host.IsWP8Method(m.Name)
	if wp8 {
		ctx, err := host.PreflightWP8Read(r.Context(), minor, client.Gate, m.Name, envReq.Params, envReq.Command, hostapi.TransportDaemon)
		if err != nil {
			writeHostError(w, err)
			return
		}
		r = r.WithContext(ctx)
	}
	// All Host API 1.6+ parameters are validated and authorized before workspace
	// resolution too: no workspace probe or namespace creation happens for a refused request.
	if hostapi.IsP4Method(m.Name) || m.Capability == hostapi.CapExternalHarness {
		ctx, err := host.PreflightP4(r.Context(), minor, client.Gate, m.Name, envReq.Params, envReq.Command)
		if err != nil {
			writeHostError(w, err)
			return
		}
		r = r.WithContext(ctx)
	}

	// Enforce P2-ENG-01 / P2-ENG-02 business command identity on IPC mutations and Opus O05
	// IPCCommandMeta.RequiredCapabilities on all RPCs carrying requiredCapabilities.
	spec, hasSpec := hostapi.LookupIPCMethod(m.Name)
	requireCmdID := hasSpec && spec.RequiresCommandID
	if requireCmdID || (envReq.Command != nil && len(envReq.Command.RequiredCapabilities) > 0) {
		if err := validateIPCCommandMeta(m.Name, envReq, client, minor, requireCmdID); err != nil {
			writeHostError(w, err)
			return
		}
	}

	// Route 1: Daemon-level handshake (when no workspace scope or when custom hook handles it).
	if m.Name == hostapi.MethodHandshake && s.cfg.Handshake != nil {
		s.serveDaemonHandler(w, r, tc, client, m, envReq, func(ctx context.Context, cli *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
			var hsReq hostapi.HandshakeRequest
			if err := host.DecodeStrict(req.Params, &hsReq); err != nil {
				return nil, nil, err
			}
			resp, err := s.cfg.Handshake(ctx, cli, hsReq)
			return resp, nil, err
		})
		return
	}

	// Route 2: Daemon-scoped handlers (workspace.*, daemon.*, config.*, credentials.*, mcp.*, plugins.*).
	s.mu.RLock()
	dh, hasDaemonHandler := s.daemonHandlers[m.Name]
	s.mu.RUnlock()
	if hasDaemonHandler && (!hostapi.IsV17Skill(m.Name) || host.GlobalSkillRequest(r.Context())) {
		s.serveDaemonHandler(w, r, tc, client, m, envReq, dh)
		return
	}

	// Route 3: Workspace-scoped Host API methods dispatched through shared *host.WorkspaceFacade.
	wsID, err := extractWorkspaceID(envReq.Params)
	if err != nil {
		writeHostError(w, err)
		return
	}
	if wsID == "" {
		if m.Name == hostapi.MethodHandshake {
			// Fallback handshake when no custom hook and no workspaceId was provided.
			s.serveDaemonHandler(w, r, tc, client, m, envReq, s.defaultHandshake)
			return
		}
		// PreflightP4 accepts only an absent scope for the global form of eval.config.
		if m.Name == hostapi.MethodEvalConfig && s.cfg.GlobalEvalConfig != nil {
			s.serveDaemonHandler(w, r, tc, client, m, envReq, s.cfg.GlobalEvalConfig)
			return
		}
		if m.Name == hostapi.MethodCommandReceipt && s.cfg.GlobalReceiptLookup != nil {
			s.serveDaemonHandler(w, r, tc, client, m, envReq, func(ctx context.Context, cli *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
				var rr hostapi.ReceiptRequest
				if err := host.DecodeStrict(req.Params, &rr); err != nil {
					return nil, nil, err
				}
				rec, err := s.cfg.GlobalReceiptLookup(ctx, cli, rr)
				return rec, nil, err
			})
			return
		}
		if m.Name == hostapi.MethodAcknowledgeReceipt && s.cfg.GlobalReceiptAcknowledge != nil {
			s.serveDaemonHandler(w, r, tc, client, m, envReq, func(ctx context.Context, cli *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
				var ar hostapi.AcknowledgeReceiptRequest
				if err := host.DecodeStrict(req.Params, &ar); err != nil {
					return nil, nil, err
				}
				res, err := s.cfg.GlobalReceiptAcknowledge(ctx, cli, req.Command, ar)
				return res, nil, err
			})
			return
		}
		writeHostError(w, hostapi.NewError(hostapi.CodeInvalidArgument, "scope.workspaceId is required"))
		return
	}
	if s.cfg.Workspaces == nil {
		writeHostError(w, hostapi.NewError(hostapi.CodeNotFound, "workspace resolver is not configured"))
		return
	}
	facade, canonicalPath, err := s.cfg.Workspaces.ResolveWorkspace(wsID)
	if (hostapi.IsV16WP2Method(m.Name) || hostapi.IsV16WP3Method(m.Name) || hostapi.IsV17Method(m.Name) || m.Capability == hostapi.CapExternalHarness) && (err != nil || !client.WorkspaceAllowed(canonicalPath, wsID)) {
		writeHostError(w, hostapi.NewError(hostapi.CodeNotFound, ""))
		return
	}
	if err != nil {
		if wp8 && !client.WorkspaceAllowed("", wsID) {
			err = hostapi.NewError(hostapi.CodeNotFound, "workspace not available")
		}
		writeHostError(w, err)
		return
	}
	if !client.WorkspaceAllowed(canonicalPath, wsID) {
		if wp8 {
			writeHostError(w, hostapi.NewError(hostapi.CodeNotFound, "workspace not available"))
			return
		}
		writeHostError(w, hostapi.NewError(hostapi.CodePermissionDenied, "client is not authorized for this workspace"))
		return
	}

	var (
		capturedGen   uint64
		unbindConn    func()
		bindFailed    bool
		headerWritten bool
	)
	defer func() {
		if unbindConn != nil {
			unbindConn()
		}
	}()

	var ns string
	if s.cfg.NamespaceForClient != nil && !wp8 && m.Capability != hostapi.CapExternalHarness && !(m.Since == "1.5" && m.Kind == hostapi.KindQuery) &&
		!(hostapi.IsP4Method(m.Name) && m.Kind != hostapi.KindCommand) {
		ns = s.cfg.NamespaceForClient(client.ClientID, wsID)
	}
	cc := &host.CallContext{
		ClientID:            client.ClientID,
		Principal:           client.Principal,
		IntentAuthority:     client.IntentAuthority,
		Gate:                client.Gate,
		AllowEmbeddedLegacy: false,
		TransportKind:       hostapi.TransportDaemon,
		HostAPIMinor:        minor,
		WireProtocol:        hostapi.WireProtocolVersion,
		ServerInstanceID:    s.cfg.ServerInstanceID,
		StrictGrantErrors:   true,
		CommandMeta:         envReq.Command,
		HandshakeNamespace:  ns,
		LocalPeerVerified:   r.Context().Value(localPeerKey{}) == true,
		WorkspaceContinuity: s.cfg.WorkspaceContinuity,
		CheckAttachment: func(workspaceID, attachmentID string) (<-chan struct{}, error) {
			checker, ok := s.cfg.Workspaces.(interface {
				CheckAttachment(clientID, wsID, attachmentID string) (<-chan struct{}, error)
			})
			if !ok {
				return nil, hostapi.NewError(hostapi.CodeNotSupported, "")
			}
			return checker.CheckAttachment(client.ClientID, workspaceID, attachmentID)
		},
		SensitiveDigest: func(method string, canonical []byte) string {
			if s.cfg.SensitiveIntentDigest == nil {
				return ""
			}
			return s.cfg.SensitiveIntentDigest(method, client.ClientID, canonical)
		},
		ResolveDaemonNamespace: func(ctx context.Context, namespace string) (string, string, error) {
			if s.cfg.ResolveNamespace == nil {
				return "", "", nil
			}
			return s.cfg.ResolveNamespace(ctx, client.ClientID, namespace)
		},
		RetireDaemonNamespace: func(ctx context.Context, namespace string) (string, bool, error) {
			if s.cfg.RetireNamespace == nil {
				return "", false, nil
			}
			return s.cfg.RetireNamespace(ctx, client.ClientID, namespace)
		},
		ReclaimDaemonNamespace: func(ctx context.Context, namespace string) (string, string, bool, error) {
			if s.cfg.ReclaimNamespace == nil {
				return "", "", false, errors.New("daemon namespace reclaim is not configured")
			}
			return s.cfg.ReclaimNamespace(ctx, namespace)
		},
		ObservedGeneration: func(gen uint64) {
			capturedGen = gen
			release, ok := s.cfg.Tracker.Bind(tc, client.ClientID, gen, nil)
			if !ok {
				bindFailed = true
				return
			}
			unbindConn = release
		},
	}

	err = facade.CallWithReceiptWriter(r.Context(), cc, m.Name, envReq.Params, func(out json.RawMessage, receipt *hostapi.CommandReceipt) error {
		if bindFailed {
			return hostapi.NewError(hostapi.CodePermissionDenied, "authorization changed")
		}
		if capturedGen == 0 {
			return hostapi.NewError(hostapi.CodeInternal, "missing captured grant generation")
		}
		return s.writeIPCResponse(w, tc, minor, m.Name, out, receipt, offer != nil, &headerWritten)
	})
	if err != nil && !headerWritten {
		writeHostError(w, host.ProjectError(minor, err))
	}
}

func (s *IPCServer) serveDaemonHandler(
	w http.ResponseWriter,
	r *http.Request,
	tc *TrackedConn,
	client *AuthenticatedClient,
	m hostapi.Method,
	envReq hostapi.IPCRequest,
	dh DaemonMethodHandler,
) {
	minor := effectiveIPCMinor(r.Context())
	if !client.Gate.Permitted(m.Capability) {
		writeHostError(w, hostapi.NewError(hostapi.CodePermissionDenied, fmt.Sprintf("capability %s is not granted", m.Capability)))
		return
	}
	var reqCaps []string
	if envReq.Command != nil && len(envReq.Command.RequiredCapabilities) > 0 {
		var rerr error
		reqCaps, rerr = canonicalRequiredCapabilities(envReq.Command.RequiredCapabilities)
		if rerr != nil {
			writeHostError(w, rerr)
			return
		}
		if verr := verifyDaemonRequiredCapabilities(client, minor, reqCaps); verr != nil {
			writeHostError(w, verr)
			return
		}
	}
	var gen uint64
	var hold func(context.Context) (func(), error)
	if hostapi.IsP4Method(m.Name) {
		// Reuse the full conjunction and generation captured before routing.
		admission, aerr := s.admitP4Global(r.Context(), client, m, envReq)
		if aerr != nil {
			writeHostError(w, aerr)
			return
		}
		gen = admission.Generation()
		hold = admission.Hold
		r = r.WithContext(context.WithValue(r.Context(), p4GlobalKey{}, admission))
	} else {
		var err error
		gen, err = client.Gate.Capture(m.Capability)
		if err != nil {
			writeHostError(w, err)
			return
		}
		hold = func(ctx context.Context) (func(), error) {
			return client.Gate.HoldGeneration(ctx, m.Capability, gen, reqCaps...)
		}
	}
	if hostapi.IsBotMethod(m.Name) {
		r = r.WithContext(context.WithValue(r.Context(), botGenerationKey{}, gen))
	}
	if m.Name == hostapi.MethodCommandReceipt || m.Name == hostapi.MethodAcknowledgeReceipt {
		delivery := &p4ReceiptDelivery{client: client, capability: m.Capability, generation: gen, required: reqCaps}
		defer delivery.close()
		hold = delivery.hold
		r = r.WithContext(context.WithValue(r.Context(), p4ReceiptDeliveryKey{}, delivery))
	}
	unbind, ok := s.cfg.Tracker.Bind(tc, client.ClientID, gen, nil)
	if !ok {
		writeHostError(w, hostapi.NewError(hostapi.CodePermissionDenied, "authorization changed"))
		return
	}
	defer unbind()

	resp, receipt, err := dh(r.Context(), client, envReq)
	if err != nil {
		// P2-FINAL-03 / Opus O05: verify grant generation and requiredCapabilities before returning
		// error/reconciliation details so a client revoked or downgraded concurrently receives
		// PERMISSION_DENIED with zero disclosure.
		unlockErr, herr := hold(context.WithoutCancel(r.Context()))
		if herr != nil {
			writeHostError(w, herr)
			return
		}
		defer unlockErr()
		writeHostError(w, host.ProjectError(minor, err))
		return
	}
	out, err := json.Marshal(resp)
	if err != nil {
		unlockErr, herr := hold(context.WithoutCancel(r.Context()))
		if herr != nil {
			writeHostError(w, herr)
			return
		}
		defer unlockErr()
		writeHostError(w, hostapi.NewError(hostapi.CodeInternal, "failed to encode response"))
		return
	}
	unlock, err := hold(r.Context())
	if err != nil {
		writeHostError(w, err)
		return
	}
	defer unlock()

	if hostapi.IsP4Method(m.Name) && len(out) > hostapi.MaxProjectionPageBytes {
		writeHostError(w, hostapi.NewError(hostapi.CodePayloadTooLarge, ""))
		return
	}
	var headerWritten bool
	if err := s.writeIPCResponse(w, tc, minor, m.Name, out, receipt, m.Name == hostapi.MethodHandshake, &headerWritten); err != nil && !headerWritten {
		writeHostError(w, err)
	}
}

// prepareIPCResponse applies the canonical Host API version projection and response size bound to
// both the method result and any attached envelope receipt before publishing on the wire.
// It never mutates persisted SQLite receipts, ResultJSON, cleanup obligations, namespaces, or capacity.
func prepareIPCResponse(minor int, method string, result json.RawMessage, receipt *hostapi.CommandReceipt) (json.RawMessage, []byte, error) {
	projectedResult, err := host.ProjectResponse(minor, method, result)
	if err != nil {
		if hostapi.CodeOf(err) == hostapi.CodePayloadTooLarge {
			if receipt != nil {
				// The canonical receipt is already durable. This is a delivery
				// failure, not a business refusal or permission to resubmit.
				return nil, nil, hostapi.NewError(hostapi.CodeOutcomeUnknown, "command settled, but the result exceeds the negotiated API limit; reconcile via command.receipt")
			}
			return nil, nil, err
		}
		if hostapi.CodeOf(err) == hostapi.CodeNotSupported {
			return nil, nil, err
		}
		return nil, nil, hostapi.NewError(hostapi.CodeInternal, "failed to project response")
	}
	if len(projectedResult) > hostapi.MaxPageBytes {
		return nil, nil, hostapi.NewError(hostapi.CodePayloadTooLarge, "encoded response exceeds Host API limit")
	}
	var receiptJSON json.RawMessage
	if receipt != nil {
		raw, err := json.Marshal(receipt)
		if err == nil {
			receiptJSON, err = host.ProjectResponse(minor, hostapi.MethodCommandReceipt, raw)
		}
		if err != nil {
			return nil, nil, hostapi.NewError(hostapi.CodeInternal, "failed to project receipt")
		}
	}
	payload, err := json.Marshal(struct {
		Result  json.RawMessage `json:"result"`
		Receipt json.RawMessage `json:"receipt,omitempty"`
	}{Result: projectedResult, Receipt: receiptJSON})
	if err != nil {
		return nil, nil, hostapi.NewError(hostapi.CodeInternal, "failed to encode IPC response")
	}
	return projectedResult, payload, nil
}

func (s *IPCServer) writeIPCResponse(w http.ResponseWriter, tc *TrackedConn, minor int, method string, result json.RawMessage, receipt *hostapi.CommandReceipt, bindHandshake bool, headerWritten *bool) error {
	projectedResult, payload, err := prepareIPCResponse(minor, method, result, receipt)
	if err != nil {
		return err
	}
	if bindHandshake {
		var hs hostapi.HandshakeResponse
		if json.Unmarshal(projectedResult, &hs) != nil || hs.HostAPI != ipcVersion(minor) {
			return hostapi.NewError(hostapi.CodeInternal, "handshake returned a different Host API version")
		}
		if err := bindIPCMinor(tc, minor); err != nil {
			return err
		}
	}
	if tc != nil && tc.conn != nil {
		_ = tc.conn.SetWriteDeadline(time.Now().Add(s.unaryTimeout))
		defer func() { _ = tc.conn.SetWriteDeadline(time.Time{}) }()
	}
	w.Header().Set("Content-Type", "application/json")
	if headerWritten != nil {
		*headerWritten = true
	}
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(payload); err != nil {
		return err
	}
	if fl, ok := w.(http.Flusher); ok {
		fl.Flush()
	}
	return nil
}

func (s *IPCServer) handleStream(w http.ResponseWriter, r *http.Request, client *AuthenticatedClient, method string, rawBody []byte) {
	if s.draining.Load() {
		writeHostError(w, hostapi.NewError(hostapi.CodeServerDraining, "daemon is shutting down"))
		return
	}
	m, ok := hostapi.LookupMethod(method)
	if !ok {
		writeHostError(w, hostapi.NewError(hostapi.CodeNotSupported, fmt.Sprintf("method %q is not in Host API %s", method, hostapi.APIVersion)))
		return
	}
	if !hostapi.IPCMethodAllowed(m.Name) {
		writeHostError(w, hostapi.NewError(hostapi.CodeNotSupported, fmt.Sprintf("method %q is embedded-only and not exposed over daemon IPC", m.Name)))
		return
	}
	if m.Kind != hostapi.KindStream {
		writeHostError(w, hostapi.NewError(hostapi.CodeInvalidArgument, fmt.Sprintf("method %q is a %s method; use /host/v1/rpc/%s", m.Name, m.Kind, m.Name)))
		return
	}

	var envReq hostapi.IPCRequest
	if err := host.DecodeStrict(rawBody, &envReq); err != nil {
		writeHostError(w, err)
		return
	}
	tc, _ := r.Context().Value(trackedConnKey{}).(*TrackedConn)
	r, minor, err := admitIPCMethod(r, tc, m, nil)
	if err != nil {
		writeHostError(w, err)
		return
	}
	if hostapi.IsP4Method(m.Name) {
		ctx, err := host.PreflightP4(r.Context(), minor, client.Gate, m.Name, envReq.Params, envReq.Command)
		if err != nil {
			writeHostError(w, err)
			return
		}
		r = r.WithContext(ctx)
	}
	wsID, err := extractWorkspaceID(envReq.Params)
	if err != nil {
		writeHostError(w, err)
		return
	}
	if wsID == "" {
		writeHostError(w, hostapi.NewError(hostapi.CodeInvalidArgument, "scope.workspaceId is required"))
		return
	}
	if s.cfg.Workspaces == nil {
		writeHostError(w, hostapi.NewError(hostapi.CodeNotFound, "workspace resolver is not configured"))
		return
	}
	facade, canonicalPath, err := s.cfg.Workspaces.ResolveWorkspace(wsID)
	if hostapi.IsV16WP2Method(m.Name) && (err != nil || !client.WorkspaceAllowed(canonicalPath, wsID)) {
		writeHostError(w, hostapi.NewError(hostapi.CodeNotFound, ""))
		return
	}
	if err != nil {
		writeHostError(w, err)
		return
	}
	if !client.WorkspaceAllowed(canonicalPath, wsID) {
		writeHostError(w, hostapi.NewError(hostapi.CodePermissionDenied, "client is not authorized for this workspace"))
		return
	}

	releaseSlot, ok := s.cfg.Tracker.AcquireStream()
	if !ok {
		writeHostError(w, hostapi.NewError(hostapi.CodeCapacityExceeded, "maximum concurrent daemon streams reached"))
		return
	}
	defer releaseSlot()

	streamCtx, streamCancel := context.WithCancel(r.Context())
	defer streamCancel()

	var (
		capturedGen uint64
		unbindConn  func()
		bindFailed  bool
	)
	defer func() {
		if unbindConn != nil {
			unbindConn()
		}
	}()

	cc := &host.CallContext{
		ClientID:            client.ClientID,
		Principal:           client.Principal,
		IntentAuthority:     client.IntentAuthority,
		Gate:                client.Gate,
		AllowEmbeddedLegacy: false,
		TransportKind:       hostapi.TransportDaemon,
		HostAPIMinor:        minor,
		WireProtocol:        hostapi.WireProtocolVersion,
		ServerInstanceID:    s.cfg.ServerInstanceID,
		StrictGrantErrors:   true,
		ObservedGeneration: func(gen uint64) {
			capturedGen = gen
			release, ok := s.cfg.Tracker.Bind(tc, client.ClientID, gen, streamCancel)
			if !ok {
				bindFailed = true
				streamCancel()
				return
			}
			unbindConn = release
		},
		CheckAttachment: func(workspaceID, attachmentID string) (<-chan struct{}, error) {
			checker, ok := s.cfg.Workspaces.(interface {
				CheckAttachment(clientID, wsID, attachmentID string) (<-chan struct{}, error)
			})
			if !ok {
				return nil, hostapi.NewError(hostapi.CodeNotSupported, "")
			}
			return checker.CheckAttachment(client.ClientID, workspaceID, attachmentID)
		},
	}

	stream, err := facade.OpenStream(streamCtx, cc, m.Name, envReq.Params)
	if err != nil {
		writeHostError(w, err)
		return
	}
	defer stream.Close()
	if bindFailed || capturedGen == 0 {
		writeHostError(w, hostapi.NewError(hostapi.CodePermissionDenied, "authorization changed"))
		return
	}
	// A guarded stream revalidates its own admission across the ACTUAL write and keeps its reader's
	// place itself, so it needs neither the queue nor the generic event overflow frame.
	if holder, ok := stream.(guardedDelivery); ok {
		s.serveGuardedStream(w, streamCtx, stream, holder, tc, flusher0(w), minor)
		return
	}

	// Stream header written inside generation guard.
	unlockHead, err := client.Gate.HoldGeneration(streamCtx, m.Capability, capturedGen)
	if err != nil {
		writeHostError(w, err)
		return
	}
	if tc != nil && tc.conn != nil {
		_ = tc.conn.SetWriteDeadline(time.Now().Add(s.streamTimeout))
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	if flusher != nil {
		flusher.Flush()
	}
	unlockHead()

	// Bounded per-stream queue decouples Core event bus delivery from slow IPC readers (HP-05).
	type queueItem struct {
		data []byte
		err  error
	}
	q := newBoundedStreamQueue(s.cfg.Tracker, MaxStreamQueueItems, MaxStreamQueueBytes)
	defer q.Close()

	pumpDone := make(chan struct{})
	go func() {
		defer close(pumpDone)
		for {
			item, err := stream.Recv(streamCtx)
			if err != nil {
				q.PushError(err)
				return
			}
			if !q.Push(item) {
				// Slow client overflowed bounded per-stream or global stream budget: emit gap and close.
				gapFrame, _ := json.Marshal(hostapi.ScopedStreamItem{
					Kind: hostapi.StreamGap,
					Gap:  &hostapi.StreamGapInfo{Lost: 1},
				})
				q.PushOverflow(gapFrame)
				streamCancel()
				return
			}
		}
	}()

	for {
		data, recvErr, overflow, ok := q.Pop(streamCtx)
		if !ok {
			break
		}
		if recvErr != nil {
			he, isHost := hostapi.AsError(host.ProjectError(minor, recvErr))
			if !isHost {
				he = hostapi.NewError(hostapi.CodeUnavailable, "stream ended; re-read state and history")
			}
			// Attempt to send one final error NDJSON frame if still authorized/open, then exit.
			frame, _ := json.Marshal(struct {
				Error *hostapi.Error `json:"error"`
			}{Error: he})
			if tc != nil && tc.conn != nil {
				_ = tc.conn.SetWriteDeadline(time.Now().Add(s.streamTimeout))
			}
			_, _ = w.Write(append(frame, '\n'))
			if flusher != nil {
				flusher.Flush()
			}
			break
		}
		unlock, err := client.Gate.HoldGeneration(streamCtx, m.Capability, capturedGen)
		if err != nil {
			break
		}
		if tc != nil && tc.conn != nil {
			_ = tc.conn.SetWriteDeadline(time.Now().Add(s.streamTimeout))
		}
		_, writeErr := w.Write(append(data, '\n'))
		if writeErr == nil && flusher != nil {
			flusher.Flush()
		}
		unlock()
		if writeErr != nil || overflow {
			break
		}
	}
	streamCancel()
	_ = stream.Close()
	<-pumpDone
}

// defaultHandshake serves host.handshake when no workspace-specific or custom hook is wired.
func (s *IPCServer) defaultHandshake(_ context.Context, client *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
	var hs hostapi.HandshakeRequest
	if err := host.DecodeStrict(req.Params, &hs); err != nil {
		return nil, nil, err
	}
	minor, err := handshakeIPCMinor(hs.HostAPI)
	if err != nil {
		return nil, nil, err
	}
	caps := daemonHandshakeCapabilities(client.Gate, minor)
	byName := make(map[string]hostapi.CapabilityStatus, len(caps))
	for _, c := range caps {
		byName[c.Name] = c
	}
	var unsupported, denied []string
	for _, name := range hs.RequiredCapabilities {
		c, ok := byName[name]
		switch {
		case !ok || !c.Supported || !c.Available:
			unsupported = append(unsupported, name)
		case !c.Permitted:
			denied = append(denied, name)
		}
	}
	if len(unsupported) > 0 {
		return nil, nil, hostapi.NewError(hostapi.CodeNotSupported, "required capabilities are not supported").
			WithDetails(map[string][]string{"capabilities": unsupported})
	}
	if len(denied) > 0 {
		return nil, nil, hostapi.NewError(hostapi.CodePermissionDenied, "required capabilities are not granted").
			WithDetails(map[string][]string{"capabilities": denied})
	}
	ns := "ns_" + s.cfg.ServerInstanceID
	if s.cfg.HandshakeNamespaceForClient != nil {
		if custom := s.cfg.HandshakeNamespaceForClient(client.ClientID); custom != "" {
			ns = custom
		}
	} else if s.cfg.NamespaceForClient != nil {
		if custom := s.cfg.NamespaceForClient(client.ClientID, ""); custom != "" {
			ns = custom
		}
	}
	return hostapi.HandshakeResponse{
		HostAPI:          ipcVersion(minor),
		WireProtocol:     hostapi.WireProtocolVersion,
		ProductVersion:   s.cfg.ProductVersion,
		Transport:        hostapi.TransportDaemon,
		ServerInstanceID: s.cfg.ServerInstanceID,
		CommandNamespace: ns,
		Capabilities:     caps,
	}, nil, nil
}

// ReadWorkspaceProof is the non-mutating sibling of Verify for historical
// decision reads. A query must neither install a new continuity binding nor
// repair or fence an existing one. A pruned proof is history-only.
func (g *GlobalReceiptStore) ReadWorkspaceProof(ctx context.Context, info host.WorkspaceContinuityInfo) bool {
	if g == nil || info.CurrentSeq < 1 || info.Namespace == "" || info.PrincipalID == "" || info.WorkspaceID == "" || info.DBIncarnation == "" || info.StoreID == "" {
		return false
	}
	var matches int
	err := g.db.QueryRowContext(ctx, `SELECT EXISTS(
 SELECT 1 FROM host_command_namespaces n JOIN workspace_receipt_continuity w
   ON w.namespace=n.namespace AND w.principal_id=n.principal_id
 WHERE n.namespace=?1 AND n.status IN ('active','retired') AND n.principal_id=?2
   AND w.workspace_id=?3 AND w.store_id=?4 AND w.db_incarnation=?5 AND w.status='active'
   AND w.committed_seq=?6 AND w.pending_seq<=?6
 UNION ALL
 SELECT 1 FROM pruned_workspace_receipt_continuity p
 WHERE p.namespace=?1 AND p.principal_id=?2 AND p.workspace_id=?3
   AND p.store_id=?4 AND p.db_incarnation=?5 AND p.min_seq<=?6
   AND NOT EXISTS (SELECT 1 FROM host_command_namespaces WHERE namespace=?1)
 )`, info.Namespace, info.PrincipalID, info.WorkspaceID, info.StoreID, info.DBIncarnation, info.CurrentSeq).Scan(&matches)
	return err == nil && matches == 1
}

func daemonHandshakeCapabilities(gate *host.GrantGate, minor int) []hostapi.CapabilityStatus {
	var out []hostapi.CapabilityStatus
	for _, name := range hostapi.SupportedCapabilities() {
		if minor < 7 && hostapi.IsV17ExplicitCapability(name) {
			if reason := hostapi.LegacyV17Reason(name); reason != "" {
				out = append(out, hostapi.CapabilityStatus{Name: name, Reason: reason})
			}
			continue
		}
		if minor < 5 && name == hostapi.CapRecoveryChild {
			out = append(out, hostapi.CapabilityStatus{Name: name, Reason: hostapi.LegacyRecoveryChildReason})
			continue
		}
		if minor < 18 && hostapi.IsDispatchCapability(name) || minor < 17 && hostapi.IsSentinelCapability(name) || minor < 16 && hostapi.IsGoalCapability(name) || minor < 15 && hostapi.IsBotCapability(name) {
			continue
		}
		if (minor < 14 && name == hostapi.CapGitHistory) || (minor < 11 && hostapi.IsV111AddedCapability(name)) || (minor < 10 && name == hostapi.CapExternalHarness) ||
			(minor < 8 && hostapi.IsV18AddedCapability(name)) || (minor < 5 && hostapi.IsV15AddedCapability(name)) || (minor < 3 && hostapi.IsV13AddedCapability(name)) ||
			(minor < 4 && hostapi.IsV14AddedCapability(name)) ||
			(minor < 6 && hostapi.IsV16AddedCapability(name)) ||
			(minor < 2 && name == hostapi.CapStartRefusals) {
			continue
		}
		if reason := hostapi.LegacyV16Reason(name); minor < 6 && reason != "" {
			out = append(out, hostapi.CapabilityStatus{Name: name, Reason: reason})
			continue
		}
		if minor < 3 {
			switch name {
			case hostapi.CapReceiptsDurable:
				out = append(out, hostapi.CapabilityStatus{Name: name, Reason: "HP-P2: durable admission receipts"})
				continue
			case hostapi.CapDaemonDetach:
				out = append(out, hostapi.CapabilityStatus{Name: name, Reason: "HP-P2: local daemon host"})
				continue
			case hostapi.CapConfiguration:
				out = append(out, hostapi.CapabilityStatus{Name: name, Reason: "not in Host API v1"})
				continue
			}
		}
		if minor < 4 && name == hostapi.CapFilesWriteCAS {
			out = append(out, hostapi.CapabilityStatus{Name: name, Reason: "not in Host API v1 (CORE-REQ-02 writes are not implemented in Core)"})
			continue
		}
		if hostapi.EmbeddedOnlyAt(name, minor) {
			out = append(out, hostapi.CapabilityStatus{Name: name, Reason: "embedded-only legacy capability"})
			continue
		}
		out = append(out, hostapi.CapabilityStatus{
			Name:      name,
			Supported: true,
			Available: true,
			Permitted: gate.Permitted(name) && (name != hostapi.CapSessionDeleteConfirm || gate.Permitted(hostapi.CapSessionsDelete)),
		})
	}
	unsup := hostapi.UnsupportedCapabilities()
	unsupNames := make([]string, 0, len(unsup))
	for name := range unsup {
		if (minor < 3 && hostapi.IsV13AddedCapability(name)) || (minor < 4 && hostapi.IsV14AddedCapability(name)) {
			continue
		}
		unsupNames = append(unsupNames, name)
	}
	slices.Sort(unsupNames)
	for _, name := range unsupNames {
		out = append(out, hostapi.CapabilityStatus{Name: name, Reason: unsup[name]})
	}
	return out
}

func canonicalRequiredCapabilities(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(raw))
	for _, c := range raw {
		trimmed := strings.TrimSpace(c)
		if trimmed == "" || len(trimmed) > 128 || trimmed != c {
			return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "command.requiredCapabilities entries must be non-empty 1-128 byte capability names")
		}
		out = append(out, trimmed)
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

func verifyDaemonRequiredCapabilities(client *AuthenticatedClient, minor int, reqCaps []string) error {
	if len(reqCaps) == 0 {
		return nil
	}
	caps := daemonHandshakeCapabilities(client.Gate, minor)
	byName := make(map[string]hostapi.CapabilityStatus, len(caps))
	for _, c := range caps {
		byName[c.Name] = c
	}
	var unsupported, denied []string
	for _, name := range reqCaps {
		c, ok := byName[name]
		switch {
		case !ok || !c.Supported || !c.Available:
			unsupported = append(unsupported, name)
		case !c.Permitted:
			denied = append(denied, name)
		}
	}
	if len(unsupported) > 0 {
		return hostapi.NewError(hostapi.CodeNotSupported, "required capabilities are not supported").
			WithDetails(map[string][]string{"capabilities": unsupported})
	}
	if len(denied) > 0 {
		return hostapi.NewError(hostapi.CodePermissionDenied, "required capabilities are not granted").
			WithDetails(map[string][]string{"capabilities": denied})
	}
	return nil
}

func validateIPCCommandMeta(method string, req hostapi.IPCRequest, client *AuthenticatedClient, minor int, requireCommandID bool) error {
	meta := req.Command
	// Allow startIntent / legacy command DTOs that carry commandId directly in params if Command
	// matches or fills it, but reject mismatches and require non-empty commandId on all IPC mutations.
	var embedded struct {
		CommandNamespace     string   `json:"commandNamespace"`
		CommandID            string   `json:"commandId"`
		RequiredCapabilities []string `json:"requiredCapabilities"`
		Harness              string   `json:"harness"`
	}
	_ = json.Unmarshal(req.Params, &embedded)
	// resolveApply identifies an *earlier* command in its body. Only the
	// envelope carries the resolution ID; neither can stand in for the other.
	if method == hostapi.MethodWorktreesResolveApply {
		embedded.CommandID, embedded.CommandNamespace = "", ""
	}
	// StartIntent predates P4. A caller need not name its implicit external
	// grant; check it here, before resolving even an unknown workspace.
	if method == hostapi.MethodStartIntent && embedded.Harness != "" && embedded.Harness != "lcx" {
		if err := hostapi.CheckExternalHarnessID(embedded.Harness, minor); err != nil {
			return err
		}
		if err := verifyDaemonRequiredCapabilities(client, minor, append(embedded.RequiredCapabilities, hostapi.CapExecutionIntent, hostapi.CapExternalHarness)); err != nil {
			return err
		}
	}

	if meta != nil && len(meta.RequiredCapabilities) > 0 {
		metaCaps, err := canonicalRequiredCapabilities(meta.RequiredCapabilities)
		if err != nil {
			return err
		}
		if len(embedded.RequiredCapabilities) > 0 {
			embCaps, err := canonicalRequiredCapabilities(embedded.RequiredCapabilities)
			if err != nil {
				return err
			}
			if !slices.Equal(metaCaps, embCaps) {
				return hostapi.NewError(hostapi.CodeInvalidArgument, "command.requiredCapabilities conflicts with params.requiredCapabilities")
			}
		}
		if err := verifyDaemonRequiredCapabilities(client, minor, metaCaps); err != nil {
			return err
		}
	}

	if !requireCommandID {
		return nil
	}
	if meta == nil {
		if embedded.CommandID != "" && embedded.CommandNamespace != "" {
			return nil
		}
		return hostapi.NewError(hostapi.CodeInvalidArgument, fmt.Sprintf("command metadata (commandNamespace and commandId) is required for IPC mutation %q", method))
	}
	if strings.TrimSpace(meta.CommandID) == "" || len(meta.CommandID) > 128 {
		return hostapi.NewError(hostapi.CodeInvalidArgument, "command.commandId must be 1-128 bytes")
	}
	if strings.TrimSpace(meta.CommandNamespace) == "" || len(meta.CommandNamespace) > 128 {
		return hostapi.NewError(hostapi.CodeInvalidArgument, "command.commandNamespace must be 1-128 bytes")
	}
	if embedded.CommandID != "" && embedded.CommandID != meta.CommandID {
		return hostapi.NewError(hostapi.CodeInvalidArgument, "command.commandId conflicts with params.commandId")
	}
	if embedded.CommandNamespace != "" && embedded.CommandNamespace != meta.CommandNamespace {
		return hostapi.NewError(hostapi.CodeInvalidArgument, "command.commandNamespace conflicts with params.commandNamespace")
	}
	return nil
}

func extractWorkspaceID(params json.RawMessage) (string, error) {
	if len(params) == 0 {
		return "", nil
	}
	var env struct {
		Scope *hostapi.Scope `json:"scope"`
	}
	if err := json.Unmarshal(params, &env); err != nil {
		return "", hostapi.NewError(hostapi.CodeInvalidArgument, "invalid JSON params")
	}
	if env.Scope == nil {
		return "", nil
	}
	return env.Scope.WorkspaceID, nil
}

func parseBearerToken(header string) (string, bool) {
	parts := strings.SplitN(strings.TrimSpace(header), " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return "", false
	}
	tok := strings.TrimSpace(parts[1])
	if tok == "" {
		return "", false
	}
	return tok, true
}

func readBoundedBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	r.Body = http.MaxBytesReader(w, r.Body, hostapi.MaxRequestBytes)
	defer r.Body.Close()
	data, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return nil, hostapi.NewError(hostapi.CodePayloadTooLarge, "request body exceeds MaxRequestBytes")
		}
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "failed to read request body")
	}
	if len(data) == 0 {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "empty request body")
	}
	return data, nil
}

func writeHostError(w http.ResponseWriter, err error) {
	he, ok := hostapi.AsError(err)
	if !ok {
		he = hostapi.NewError(hostapi.CodeInternal, "internal daemon error")
	}
	status := httpStatusForCode(he.Code)
	raw, _ := json.Marshal(he)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

func httpStatusForCode(code hostapi.Code) int {
	switch code {
	case hostapi.CodeInvalidArgument:
		return http.StatusBadRequest
	case hostapi.CodeNotAuthenticated:
		return http.StatusUnauthorized
	case hostapi.CodePermissionDenied, hostapi.CodeWorkspaceUntrusted:
		return http.StatusForbidden
	case hostapi.CodeNotFound:
		return http.StatusNotFound
	case hostapi.CodePayloadTooLarge:
		return http.StatusRequestEntityTooLarge
	case hostapi.CodeRunHeld, hostapi.CodeLeaseConflict, hostapi.CodePreconditionFailed,
		hostapi.CodeStaleEpoch, hostapi.CodeIdempotencyConflict, hostapi.CodeReconciliationRequired,
		hostapi.CodeOutcomeUnknown, hostapi.CodeCursorExpired, hostapi.CodeCursorScopeMismatch,
		hostapi.CodeSchemaTooNew:
		return http.StatusConflict
	case hostapi.CodeCapacityExceeded:
		return http.StatusTooManyRequests
	case hostapi.CodeNotSupported, hostapi.CodeVersionIncompatible:
		return http.StatusNotImplemented
	case hostapi.CodeServerDraining, hostapi.CodeUnavailable:
		return http.StatusServiceUnavailable
	case hostapi.CodeDeadlineExceeded:
		return http.StatusGatewayTimeout
	case hostapi.CodeCancelled:
		return http.StatusRequestTimeout
	default:
		return http.StatusInternalServerError
	}
}

// boundedStreamQueue enforces MaxStreamQueueItems, MaxStreamQueueBytes, and global
// MaxGlobalStreamBytes without blocking Core's event bus.
type boundedStreamQueue struct {
	tracker  *ConnTracker
	maxItems int
	maxBytes int64

	mu       sync.Mutex
	notify   chan struct{}
	items    [][]byte
	bytes    int64
	overflow []byte
	termErr  error
	closed   bool
}

func newBoundedStreamQueue(tracker *ConnTracker, maxItems int, maxBytes int64) *boundedStreamQueue {
	return &boundedStreamQueue{
		tracker:  tracker,
		maxItems: maxItems,
		maxBytes: maxBytes,
		notify:   make(chan struct{}, 1),
	}
}

func (q *boundedStreamQueue) signal() {
	select {
	case q.notify <- struct{}{}:
	default:
	}
}

func (q *boundedStreamQueue) Push(data []byte) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed || q.termErr != nil || q.overflow != nil {
		return false
	}
	n := int64(len(data))
	if len(q.items) >= q.maxItems || q.bytes+n > q.maxBytes {
		return false
	}
	if !q.tracker.TryReserveStreamBytes(n) {
		return false
	}
	cp := append([]byte(nil), data...)
	q.items = append(q.items, cp)
	q.bytes += n
	q.signal()
	return true
}

func (q *boundedStreamQueue) PushOverflow(gapFrame []byte) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return
	}
	q.overflow = append([]byte(nil), gapFrame...)
	q.signal()
}

func (q *boundedStreamQueue) PushError(err error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed || q.termErr != nil {
		return
	}
	q.termErr = err
	q.signal()
}

func (q *boundedStreamQueue) Pop(ctx context.Context) (data []byte, err error, overflow bool, ok bool) {
	for {
		q.mu.Lock()
		if len(q.items) > 0 {
			item := q.items[0]
			q.items = q.items[1:]
			n := int64(len(item))
			q.bytes -= n
			q.tracker.ReleaseStreamBytes(n)
			q.mu.Unlock()
			return item, nil, false, true
		}
		if q.overflow != nil {
			frame := q.overflow
			q.overflow = nil
			q.closed = true
			q.mu.Unlock()
			return frame, nil, true, true
		}
		if q.termErr != nil {
			e := q.termErr
			q.termErr = nil
			q.closed = true
			q.mu.Unlock()
			return nil, e, false, true
		}
		if q.closed {
			q.mu.Unlock()
			return nil, nil, false, false
		}
		q.mu.Unlock()

		select {
		case <-ctx.Done():
			return nil, nil, false, false
		case <-q.notify:
		}
	}
}

func (q *boundedStreamQueue) Close() {
	q.mu.Lock()
	if !q.closed {
		q.closed = true
		if q.bytes > 0 {
			q.tracker.ReleaseStreamBytes(q.bytes)
			q.bytes = 0
		}
		q.items = nil
		q.signal()
	}
	q.mu.Unlock()
}

// guardedDelivery is the optional guarded-delivery seam implemented by the Host API 1.6 streams and
// session.reply.watch: the held generation covers the actual header/frame write, not just enqueueing.
type guardedDelivery interface {
	HoldDelivery(ctx context.Context) (func(), error)
}

func flusher0(w http.ResponseWriter) http.Flusher {
	f, _ := w.(http.Flusher)
	return f
}

// serveGuardedStream is the direct bounded one-item pull writer of the guarded streams:
// no generic event queue, no synthetic overflow frame. A slow reader simply backs pressure into
// the pull, bounded by the write deadline; revocation/attachment release ends the stream without
// further frames.
func (s *IPCServer) serveGuardedStream(w http.ResponseWriter, streamCtx context.Context, stream hostapi.Stream, holder guardedDelivery, tc *TrackedConn, flusher http.Flusher, minor int) {
	unlockHead, err := holder.HoldDelivery(streamCtx)
	if err != nil {
		writeHostError(w, err)
		return
	}
	if tc != nil && tc.conn != nil {
		_ = tc.conn.SetWriteDeadline(time.Now().Add(s.streamTimeout))
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.WriteHeader(http.StatusOK)
	if flusher != nil {
		flusher.Flush()
	}
	unlockHead()
	// writeFrame performs one bounded, generation-held, byte-accounted frame write. The global
	// stream byte budget covers every byte including the newline; a frame that cannot be
	// accounted is never written. Returns false when the response must end.
	writeFrame := func(frame []byte) bool {
		if len(frame) > 64<<10 {
			return false
		}
		if !s.cfg.Tracker.TryReserveStreamBytes(int64(len(frame) + 1)) {
			return false
		}
		unlock, gerr := holder.HoldDelivery(streamCtx)
		if gerr != nil {
			s.cfg.Tracker.ReleaseStreamBytes(int64(len(frame) + 1))
			return false
		}
		if tc != nil && tc.conn != nil {
			_ = tc.conn.SetWriteDeadline(time.Now().Add(s.streamTimeout))
		}
		_, writeErr := w.Write(append(frame, '\n'))
		if writeErr == nil && flusher != nil {
			flusher.Flush()
		}
		unlock()
		s.cfg.Tracker.ReleaseStreamBytes(int64(len(frame) + 1))
		return writeErr == nil
	}
	for {
		item, recvErr := stream.Recv(streamCtx)
		if recvErr != nil {
			he, isHost := hostapi.AsError(host.ProjectError(minor, recvErr))
			if !isHost {
				he = hostapi.NewError(hostapi.CodeUnavailable, "stream ended; re-read state")
			}
			frame, _ := json.Marshal(struct {
				Error *hostapi.Error `json:"error"`
			}{Error: he})
			if len(frame) <= 64<<10 {
				writeFrame(frame)
			}
			return
		}
		var probe struct {
			Kind string `json:"kind"`
		}
		_ = json.Unmarshal(item, &probe)
		if !writeFrame(item) {
			return
		}
		// A terminal end frame is the last byte of the stream: the response closes with EOF —
		// never a trailing error frame after end.
		if probe.Kind == "end" {
			return
		}
	}
}
