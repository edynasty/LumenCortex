package hostclient

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
)

const (
	ipcHostHeader      = "lumencortex.local"
	defaultCallTimeout = 30 * time.Second
	maxIPCBodyBytes    = hostapi.MaxPageBytes + (64 << 10)
)

// IPCConfig configures a local daemon IPC transport (Unix domain socket on macOS/Linux, with an
// optional DialContext hook for tests or future named-pipe transports).
type IPCConfig struct {
	SocketPath string
	Token      string
	// DialContext overrides the default Unix domain socket dialer when non-nil.
	DialContext func(ctx context.Context, network, addr string) (net.Conn, error)
	// CallTimeout bounds unary RPCs when the caller's context has no shorter deadline.
	CallTimeout time.Duration
	// CommandNamespace sets the initial command namespace before handshake; updated on handshake.
	CommandNamespace string
}

type commandMetaKey struct{}
type receiptSinkKey struct{}

// WithCommand attaches explicit Host API 1.3 IPC command identity metadata to ctx so callers can
// send deterministic CommandIDs and safely retry/reconcile on transport failures without mutating
// frozen v1.0/v1.1/v1.2 request DTOs (P2-ENG-01).
func WithCommand(ctx context.Context, meta hostapi.IPCCommandMeta) context.Context {
	return context.WithValue(ctx, commandMetaKey{}, meta)
}

// WithReceiptSink attaches a callback to ctx that receives the IPCResponse.Receipt returned by the
// daemon on unary mutations, when present.
func WithReceiptSink(ctx context.Context, sink func(*hostapi.CommandReceipt)) context.Context {
	return context.WithValue(ctx, receiptSinkKey{}, sink)
}

// IPCTransport implements hostapi.Transport over HTTP/1.1 on a local Unix domain socket.
// It uses only the Go standard library and hostapi (HP-G01).
type IPCTransport struct {
	cfg          IPCConfig
	httpClient   *http.Client
	streamClient *http.Client

	mu        sync.RWMutex
	namespace string
	version   string // empty until the first successful handshake
}

var _ hostapi.Transport = (*IPCTransport)(nil)

// NewIPCTransport constructs a local IPC transport targeting cfg.SocketPath (or cfg.DialContext).
func NewIPCTransport(cfg IPCConfig) (*IPCTransport, error) {
	if cfg.DialContext == nil && strings.TrimSpace(cfg.SocketPath) == "" {
		return nil, errors.New("hostclient: IPCConfig.SocketPath or DialContext is required")
	}
	if strings.TrimSpace(cfg.Token) == "" {
		return nil, errors.New("hostclient: IPCConfig.Token is required")
	}
	dial := cfg.DialContext
	if dial == nil {
		sockPath := cfg.SocketPath
		dial = func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sockPath)
		}
	}
	callTimeout := cfg.CallTimeout
	if callTimeout <= 0 {
		callTimeout = defaultCallTimeout
	}
	makeTransport := func() *http.Transport {
		return &http.Transport{
			DialContext:           dial,
			Proxy:                 nil, // Never route local IPC through HTTP_PROXY/HTTPS_PROXY.
			MaxIdleConns:          16,
			MaxIdleConnsPerHost:   16,
			IdleConnTimeout:       45 * time.Second,
			ResponseHeaderTimeout: callTimeout,
			ForceAttemptHTTP2:     false,
		}
	}
	refuseRedirect := func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	streamTr := makeTransport()
	streamTr.ResponseHeaderTimeout = callTimeout

	return &IPCTransport{
		cfg: cfg,
		httpClient: &http.Client{
			Transport:     makeTransport(),
			CheckRedirect: refuseRedirect,
			Timeout:       callTimeout,
		},
		streamClient: &http.Client{
			Transport:     streamTr,
			CheckRedirect: refuseRedirect,
		},
		namespace: cfg.CommandNamespace,
	}, nil
}

// Close closes idle HTTP connections held by this transport.
func (t *IPCTransport) Close() {
	if t == nil {
		return
	}
	t.httpClient.CloseIdleConnections()
	t.streamClient.CloseIdleConnections()
}

// SetNamespace updates the default CommandNamespace used when WithCommand omits it.
func (t *IPCTransport) SetNamespace(ns string) {
	t.mu.Lock()
	t.namespace = ns
	t.mu.Unlock()
}

func (t *IPCTransport) negotiatedState() (version, namespace string) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.version, t.namespace
}

func (t *IPCTransport) acceptHandshake(raw json.RawMessage) error {
	var hs hostapi.HandshakeResponse
	if err := json.Unmarshal(raw, &hs); err != nil {
		return hostapi.NewError(hostapi.CodeInternal, "cannot decode IPC handshake response")
	}
	major, minor, err := hostapi.ParseVersion(hs.HostAPI)
	if err != nil || major != hostapi.APIMajor || minor > hostapi.APIMinor {
		return hostapi.NewError(hostapi.CodeVersionIncompatible, "unsupported negotiated IPC Host API version")
	}
	version := fmt.Sprintf("%d.%d", major, minor)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.version != "" && t.version != version {
		return hostapi.NewError(hostapi.CodeVersionIncompatible, "this IPC transport already negotiated a different Host API version")
	}
	t.version = version
	if hs.CommandNamespace != "" {
		t.namespace = hs.CommandNamespace
	}
	return nil
}

// Call implements hostapi.Transport for unary RPC methods and host.handshake.
// Transport disconnect/timeout on a mutation NEVER auto-retries with a new commandId; it maps to
// UNAVAILABLE/DEADLINE_EXCEEDED with RetryAfterReconcile.
func (t *IPCTransport) Call(ctx context.Context, method string, request json.RawMessage) (json.RawMessage, error) {
	result, receipt, err := t.CallWithReceipt(ctx, method, request)
	if err != nil {
		return nil, err
	}
	if sink, ok := ctx.Value(receiptSinkKey{}).(func(*hostapi.CommandReceipt)); ok && sink != nil {
		sink(receipt)
	}
	return result, nil
}

// CallWithReceipt executes one unary IPC request and returns both the raw result DTO and optional
// durable CommandReceipt.
func (t *IPCTransport) CallWithReceipt(ctx context.Context, method string, request json.RawMessage) (json.RawMessage, *hostapi.CommandReceipt, error) {
	spec, hasSpec := hostapi.LookupIPCMethod(method)
	isMutation := hasSpec && spec.RequiresCommandID
	version, namespace := t.negotiatedState()
	if hostapi.IsBotMethod(method) || method == hostapi.MethodWorktreesDispatchHolds || method == hostapi.MethodWorktreesResolveDispatchHold || method == hostapi.MethodHubRespawnDriftedTask || method == hostapi.MethodWorktreesPendingApply || method == hostapi.MethodWorktreesVerifyAndApply || method == hostapi.MethodWorktreesResolveApply {
		meta, supplied := ctx.Value(commandMetaKey{}).(hostapi.IPCCommandMeta)
		if supplied != isMutation || isMutation && (!hostapi.ValidP4ID(meta.CommandNamespace) || !hostapi.ValidP4ID(meta.CommandID)) {
			return nil, nil, hostapi.NewError(hostapi.CodeInvalidArgument, "commands require explicit command identity; queries must omit it")
		}
		if _, err := negotiatedDaemonMethod(version, method); err != nil {
			return nil, nil, err
		}
	}

	if len(request) == 0 {
		request = json.RawMessage(`{}`)
	}
	envReq := hostapi.IPCRequest{Params: request}
	if meta, ok := ctx.Value(commandMetaKey{}).(hostapi.IPCCommandMeta); ok {
		if meta.CommandNamespace == "" {
			if hostapi.IsP4Method(method) {
				return nil, nil, hostapi.NewError(hostapi.CodeInvalidArgument, "this command requires an explicit caller-chosen commandNamespace; the transport never assumes one")
			}
			meta.CommandNamespace = namespace
		}
		if meta.CommandID == "" && isMutation {
			if hostapi.IsP4Method(method) {
				return nil, nil, hostapi.NewError(hostapi.CodeInvalidArgument, "this command requires an explicit caller-chosen commandId; the transport never generates one")
			}
			meta.CommandID = newClientCommandID()
		}
		envReq.Command = &meta
	} else if isMutation {
		// Check if request DTO already carries embedded commandNamespace+commandId (e.g. startIntent).
		var embedded struct {
			CommandNamespace string `json:"commandNamespace"`
			CommandID        string `json:"commandId"`
		}
		_ = json.Unmarshal(request, &embedded)
		ns := embedded.CommandNamespace
		if ns == "" {
			if hostapi.IsP4Method(method) {
				return nil, nil, hostapi.NewError(hostapi.CodeInvalidArgument, "this command requires an explicit caller-chosen commandNamespace; the transport never assumes one")
			}
			ns = namespace
		}
		cid := embedded.CommandID
		if cid == "" {
			if hostapi.IsP4Method(method) {
				return nil, nil, hostapi.NewError(hostapi.CodeInvalidArgument, "this command requires an explicit caller-chosen commandId; the transport never generates one")
			}
			cid = newClientCommandID()
		}
		envReq.Command = &hostapi.IPCCommandMeta{
			CommandNamespace: ns,
			CommandID:        cid,
		}
	}

	body, err := json.Marshal(envReq)
	if err != nil {
		return nil, nil, hostapi.NewError(hostapi.CodeInvalidArgument, "cannot encode IPC request")
	}
	if len(body) > hostapi.MaxRequestBytes {
		return nil, nil, hostapi.NewError(hostapi.CodePayloadTooLarge, "request exceeds MaxRequestBytes")
	}

	route := "/host/v1/rpc/" + method
	if method == hostapi.MethodHandshake {
		route = "/host/handshake"
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+ipcHostHeader+route, bytes.NewReader(body))
	if err != nil {
		return nil, nil, hostapi.NewError(hostapi.CodeInvalidArgument, "cannot build IPC HTTP request")
	}
	httpReq.Host = ipcHostHeader
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+t.cfg.Token)
	if version != "" {
		httpReq.Header.Set(hostapi.IPCHostAPIVersionHeader, version)
	} else if method != hostapi.MethodHandshake {
		// A legacy request can bind its socket to the fallback version. Do not reuse that
		// socket for this transport's first handshake or for a subsequently negotiated call.
		httpReq.Close = true
	}

	resp, err := t.httpClient.Do(httpReq)
	if err != nil {
		return nil, nil, mapTransportError(ctx, err, isMutation)
	}
	defer resp.Body.Close()

	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxIPCBodyBytes+1))
	if readErr != nil {
		return nil, nil, mapTransportError(ctx, readErr, isMutation)
	}
	if len(raw) > maxIPCBodyBytes {
		return nil, nil, hostapi.NewError(hostapi.CodePayloadTooLarge, "IPC response exceeds maximum size")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, nil, decodeHostError(resp.StatusCode, raw, isMutation)
	}

	var envResp hostapi.IPCResponse
	if err := json.Unmarshal(raw, &envResp); err != nil {
		if isMutation {
			return nil, nil, &hostapi.Error{
				Code:    hostapi.CodeUnavailable,
				Message: "corrupted IPC response after mutation; reconcile receipt before retrying",
				Retry:   hostapi.RetryAfterReconcile,
			}
		}
		return nil, nil, hostapi.NewError(hostapi.CodeInternal, "cannot decode IPC response")
	}

	if method == hostapi.MethodHandshake {
		if err := t.acceptHandshake(envResp.Result); err != nil {
			return nil, nil, err
		}
	}
	return envResp.Result, envResp.Receipt, nil
}

// Stream implements hostapi.Transport for NDJSON event streams over local UDS IPC.
func (t *IPCTransport) Stream(ctx context.Context, method string, request json.RawMessage) (hostapi.Stream, error) {
	if len(request) == 0 {
		request = json.RawMessage(`{}`)
	}
	body, err := json.Marshal(hostapi.IPCRequest{Params: request})
	if err != nil {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "cannot encode IPC stream request")
	}
	if len(body) > hostapi.MaxRequestBytes {
		return nil, hostapi.NewError(hostapi.CodePayloadTooLarge, "request exceeds MaxRequestBytes")
	}

	streamCtx, cancel := context.WithCancel(ctx)
	httpReq, err := http.NewRequestWithContext(streamCtx, http.MethodPost, "http://"+ipcHostHeader+"/host/v1/stream/"+method, bytes.NewReader(body))
	if err != nil {
		cancel()
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "cannot build IPC stream HTTP request")
	}
	httpReq.Host = ipcHostHeader
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+t.cfg.Token)
	if version, _ := t.negotiatedState(); version != "" {
		httpReq.Header.Set(hostapi.IPCHostAPIVersionHeader, version)
	} else {
		httpReq.Close = true
	}

	resp, err := t.streamClient.Do(httpReq)
	if err != nil {
		cancel()
		return nil, mapTransportError(ctx, err, false)
	}
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxIPCBodyBytes))
		_ = resp.Body.Close()
		cancel()
		return nil, decodeHostError(resp.StatusCode, raw, false)
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64<<10), maxIPCBodyBytes)
	return &ipcStream{
		body:    resp.Body,
		scanner: scanner,
		cancel:  cancel,
	}, nil
}

type ipcStream struct {
	body    io.ReadCloser
	scanner *bufio.Scanner
	cancel  context.CancelFunc
	once    sync.Once
}

func (s *ipcStream) Recv(ctx context.Context) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, mapTransportError(ctx, err, false)
	}
	type scanResult struct {
		ok   bool
		line []byte
		err  error
	}
	ch := make(chan scanResult, 1)
	go func() {
		if s.scanner.Scan() {
			cp := append([]byte(nil), s.scanner.Bytes()...)
			ch <- scanResult{ok: true, line: cp}
			return
		}
		ch <- scanResult{ok: false, err: s.scanner.Err()}
	}()

	select {
	case <-ctx.Done():
		_ = s.Close()
		return nil, mapTransportError(ctx, ctx.Err(), false)
	case res := <-ch:
		if !res.ok {
			_ = s.Close()
			if res.err != nil {
				return nil, mapTransportError(ctx, res.err, false)
			}
			return nil, hostapi.NewError(hostapi.CodeUnavailable, "the stream ended; re-read state and history")
		}
		// Check if daemon sent a terminal NDJSON error frame {"error": ...}.
		var errFrame struct {
			Error *hostapi.Error `json:"error"`
		}
		if json.Unmarshal(res.line, &errFrame) == nil && errFrame.Error != nil && errFrame.Error.Code != "" {
			_ = s.Close()
			return nil, errFrame.Error
		}
		return json.RawMessage(res.line), nil
	}
}

func (s *ipcStream) Close() error {
	var err error
	s.once.Do(func() {
		s.cancel()
		err = s.body.Close()
	})
	return err
}

func mapTransportError(ctx context.Context, err error, isMutation bool) *hostapi.Error {
	code := hostapi.CodeUnavailable
	msg := "local daemon transport unavailable"
	switch {
	case errors.Is(err, context.Canceled), errors.Is(ctx.Err(), context.Canceled):
		code = hostapi.CodeCancelled
		msg = "request cancelled"
	case errors.Is(err, context.DeadlineExceeded), errors.Is(ctx.Err(), context.DeadlineExceeded):
		code = hostapi.CodeDeadlineExceeded
		msg = "request timed out"
	}
	he := hostapi.NewError(code, msg)
	if isMutation {
		// Never allow blind retry with a new commandId after an uncertain mutation transport failure!
		he.Retry = hostapi.RetryAfterReconcile
	}
	return he
}

func decodeHostError(status int, raw []byte, isMutation bool) *hostapi.Error {
	var he hostapi.Error
	if json.Unmarshal(raw, &he) == nil && he.Code != "" {
		if he.Retry == "" {
			he.Retry = he.Code.DefaultRetry()
		}
		return &he
	}
	code := hostapi.CodeUnavailable
	switch status {
	case http.StatusUnauthorized:
		code = hostapi.CodeNotAuthenticated
	case http.StatusForbidden:
		code = hostapi.CodePermissionDenied
	case http.StatusBadRequest:
		code = hostapi.CodeInvalidArgument
	case http.StatusRequestEntityTooLarge:
		code = hostapi.CodePayloadTooLarge
	case http.StatusNotImplemented:
		code = hostapi.CodeNotSupported
	case http.StatusServiceUnavailable:
		code = hostapi.CodeServerDraining
	}
	out := hostapi.NewError(code, fmt.Sprintf("daemon HTTP %d", status))
	if isMutation && status >= 500 {
		out.Retry = hostapi.RetryAfterReconcile
	}
	return out
}

func newClientCommandID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return "cmd_" + hex.EncodeToString(b[:])
}
