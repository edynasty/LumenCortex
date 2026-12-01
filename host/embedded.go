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
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

// Principal is the authenticated identity of the host using this server. It is configured by the
// trusted embedding code, never read from a request: approvals record it as their actor.
type Principal struct {
	// Name is recorded as the actor of approvals (1-40 bytes).
	Name string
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
	ProductVersion string
}

// maxReceipts bounds the receipt table of one command namespace; reaching it rotates the namespace.
const maxReceipts = 4096

// Embedded serves Host API v1 in process. It implements hostapi.Transport.
type Embedded struct {
	engine     *runtime.Engine
	supervisor *runtime.RunSupervisor
	principal  Principal
	product    string

	instanceID    string
	workspaceID   string
	workspacePath string

	grantsMu sync.RWMutex
	grants   map[string]bool // nil: all supported

	receipts receiptTable
	diag     diagRing

	ctx    context.Context
	cancel context.CancelFunc
	closed atomic.Bool
}

var _ hostapi.Transport = (*Embedded)(nil)

// NewEmbedded builds an Embedded server over an open Engine and its supervisor. Closing the server does
// not close either: their owner does.
func NewEmbedded(cfg Config) (*Embedded, error) {
	if cfg.Engine == nil || cfg.Supervisor == nil {
		return nil, errors.New("host: Engine and Supervisor are required")
	}
	if n := len(cfg.Principal.Name); n == 0 || n > 40 {
		return nil, errors.New("host: Principal.Name must be 1-40 bytes")
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, fmt.Errorf("host: instance id: %w", err)
	}
	info := cfg.Engine.StateInfo()
	path := info.Workspace
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	sum := sha256.Sum256([]byte(path))
	product := cfg.ProductVersion
	if product == "" {
		product = cfg.Engine.Health().Version
	}
	ctx, cancel := context.WithCancel(context.Background())
	h := &Embedded{
		engine: cfg.Engine, supervisor: cfg.Supervisor, principal: cfg.Principal, product: product,
		instanceID:  hex.EncodeToString(id[:]),
		workspaceID: "ws_" + hex.EncodeToString(sum[:16]), workspacePath: info.Workspace,
		ctx: ctx, cancel: cancel,
	}
	h.receipts.init(h.instanceID)
	h.SetGrants(cfg.Grants)
	return h, nil
}

// SetGrants replaces the principal's grants. A revoked capability is refused from the next call on;
// open streams of a revoked capability end at their next item.
func (h *Embedded) SetGrants(grants []string) {
	var m map[string]bool
	if grants != nil {
		m = make(map[string]bool, len(grants))
		for _, g := range grants {
			m[g] = true
		}
	}
	h.grantsMu.Lock()
	h.grants = m
	h.grantsMu.Unlock()
}

func (h *Embedded) permitted(capability string) bool {
	if capability == hostapi.CapHandshake {
		return true
	}
	h.grantsMu.RLock()
	defer h.grantsMu.RUnlock()
	return h.grants == nil || h.grants[capability]
}

// Close ends the server's streams and refuses further calls with SERVER_DRAINING. Runs it started keep
// running under their supervisor.
func (h *Embedded) Close() error {
	if h.closed.CompareAndSwap(false, true) {
		h.cancel()
	}
	return nil
}

// WorkspaceID is the opaque id of the server's workspace.
func (h *Embedded) WorkspaceID() string { return h.workspaceID }

// Diagnostic returns the internal error a DiagnosticID names, for the host's own logs. It is never sent
// to a client.
func (h *Embedded) Diagnostic(id string) (string, bool) { return h.diag.get(id) }

type handler func(ctx context.Context, h *Embedded, raw json.RawMessage) (any, error)

var handlers = map[string]handler{
	hostapi.MethodHandshake:         handleHandshake,
	hostapi.MethodDescribeWorkspace: handleDescribeWorkspace,
	hostapi.MethodCreateSession:     handleCreateSession,
	hostapi.MethodListSessions:      handleListSessions,
	hostapi.MethodGetSession:        handleGetSession,
	hostapi.MethodSessionMessages:   handleMessages,
	hostapi.MethodUpdateSessionUI:   handleUpdateSessionUI,
	hostapi.MethodDeleteSession:     handleDeleteSession,
	hostapi.MethodStartExecution:    handleStartExecution,
	hostapi.MethodCancelExecution:   handleCancelExecution,
	hostapi.MethodGetExecution:      handleGetExecution,
	hostapi.MethodCommandReceipt:    handleCommandReceipt,
	hostapi.MethodListJobs:          handleListJobs,
	hostapi.MethodGetJob:            handleGetJob,
	hostapi.MethodJobOutput:         handleJobOutput,
	hostapi.MethodCancelJob:         handleCancelJob,
	hostapi.MethodTaskState:         handleTaskState,
	hostapi.MethodQueryEvents:       handleQueryEvents,
	hostapi.MethodToolCapabilities:  handleToolCapabilities,
	hostapi.MethodReadFile:          handleReadFile,
	hostapi.MethodCheckApproval:     handleCheckApproval,
	hostapi.MethodApproveChecks:     handleApproveChecks,
	hostapi.MethodPlugins:           handlePlugins,
	hostapi.MethodSubagentTree:      handleSubagentTree,
}

// Call implements hostapi.Transport.
func (h *Embedded) Call(ctx context.Context, method string, request json.RawMessage) (json.RawMessage, error) {
	m, err := h.admit(ctx, method, hostapi.KindQuery, hostapi.KindCommand)
	if err != nil {
		return nil, err
	}
	resp, err := handlers[m.Name](ctx, h, request)
	if err != nil {
		return nil, h.mapError(err)
	}
	out, err := json.Marshal(resp)
	if err != nil {
		return nil, h.mapError(err)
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
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = json.RawMessage(`{}`)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return hostapi.NewError(hostapi.CodeInvalidArgument, "the request is not a valid "+requestName(v)+": "+decodeProblem(err))
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return hostapi.NewError(hostapi.CodeInvalidArgument, "the request has data after its JSON object")
	}
	return nil
}

func requestName(v any) string {
	return fmt.Sprintf("%T", v)[len("*hostapi."):]
}

// decodeProblem describes a decoding failure without echoing request content.
func decodeProblem(err error) string {
	var syntax *json.SyntaxError
	var typeErr *json.UnmarshalTypeError
	switch {
	case errors.As(err, &syntax):
		return fmt.Sprintf("malformed JSON at offset %d", syntax.Offset)
	case errors.As(err, &typeErr):
		return fmt.Sprintf("field %q has the wrong type", typeErr.Field)
	default:
		msg := err.Error()
		if len(msg) > 120 {
			msg = msg[:120]
		}
		return msg
	}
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
