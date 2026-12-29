package host

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/lsp"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/terminal"
)

// Host API 1.6 (CORE-P4-SubWP1) admission and unary handlers. Every method is daemon-only and
// follows the common execution order: authenticated caller, service ready, negotiated version and
// transport, strict bounded decode, exact conjunction at one grant generation, authorized
// workspace and live client attachment, session existence and fencing, pinned checkout and
// resources, trust for effecting actions, and revalidation at the effect point and before any
// publication.

func mustMarshalP4(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

type p4Call struct {
	method         hostapi.Method
	generation     uint64
	required       []string
	scope          hostapi.Scope
	incarnation    string
	revalidate     func(ctx context.Context) error
	trusted        bool
	requiresTrust  bool
	attachment     string
	release        <-chan struct{}
	sessionID      string
	checkoutDigest string
	debugContinue  bool
	v17            *v17Admission
	createdSession string
}

// p4ReceiptProof is the private durable-authority envelope sealed into the receipt row of every
// settled 1.6 command. It binds the exact capability conjunction, immutable scope and pinned
// checkout identity to the sanitized typed reply, so a replay is only authorized for the same
// principal, scope and conjunction — never by receipt id alone. No observer ids, paths or PTY
// bytes are ever stored inside: the reply is the already-sanitized typed whitelist result.
type p4ReceiptProof struct {
	createdSession string          // recovered from the receipt row, not the replay DTO
	Required       []string        `json:"required"`
	Scope          hostapi.Scope   `json:"scope"`
	CheckoutDigest string          `json:"checkoutDigest"`
	Reply          json.RawMessage `json:"reply,omitempty"`
}

func (p *p4Call) p4Seal(reply json.RawMessage) (string, error) {
	b, err := json.Marshal(p4ReceiptProof{Required: p.required, Scope: p.scope, CheckoutDigest: p.checkoutDigest, Reply: reply})
	return string(b), err
}

// p4ProofOpen recovers the private proof of a settled successful receipt.
func p4ProofOpen(rec session.HostCommandReceipt) (p4ReceiptProof, bool) {
	var proof p4ReceiptProof
	ok := json.Unmarshal([]byte(rec.ResultJSON), &proof) == nil && len(proof.Required) > 0 &&
		rec.Phase == session.HostReceiptSettled && rec.Outcome == "succeeded" && rec.Disposition == "" && len(proof.Reply) > 0
	if ok && rec.Method == hostapi.MethodSessionCreateWithContext {
		proof.createdSession = rec.SessionID
	}
	return proof, ok
}

// p4ProofBinding reads authority metadata independently of reply availability.
func p4ProofBinding(rec session.HostCommandReceipt) (p4ReceiptProof, bool) {
	var proof p4ReceiptProof
	ok := json.Unmarshal([]byte(rec.ResultJSON), &proof) == nil && len(proof.Required) > 0
	if ok && rec.Method == hostapi.MethodSessionCreateWithContext {
		proof.createdSession = rec.SessionID
	}
	return proof, ok
}

// validateP4Wire strictly decodes the exact method-specific request shape and validates every
// field against the wire rules. It is shared verbatim by PreflightP4 (before workspace resolution)
// and admitP4 (after it), so a request can never be admitted under a shape the preflight refused.
// It returns the envelope scope and attachment id; nothing client-supplied is ever authority.
func validateP4Wire(m hostapi.Method, raw json.RawMessage) (hostapi.Scope, string, error) {
	if hostapi.IsV16WP3Method(m.Name) {
		return validateP4WP3(m.Name, raw)
	}
	if hostapi.IsV16WP2Method(m.Name) {
		return validateP4WP2(m.Name, raw)
	}
	var scope hostapi.Scope
	var attachmentID, sessionID string
	decodeBase := func(v any) error {
		if err := decode(raw, v); err != nil {
			return err
		}
		var base struct {
			Scope        hostapi.Scope `json:"scope"`
			AttachmentID string        `json:"attachmentId"`
		}
		if json.Unmarshal(raw, &base) != nil {
			return p3Invalid()
		}
		scope, attachmentID, sessionID = base.Scope, base.AttachmentID, base.Scope.SessionID
		return nil
	}

	// Exact concrete decoding and per-method field validation. Nothing native or client-supplied
	// authority is accepted.
	validRef := func(r hostapi.TerminalRef) bool {
		return hostapi.ValidP4ID(r.ServerInstanceID) && hostapi.ValidP4ID(r.TerminalID) && hostapi.ValidP4Pos(r.Generation)
	}
	validLSPRef := func(r hostapi.LSPRef) bool {
		return hostapi.ValidP4ID(r.ServerInstanceID) && hostapi.ValidP4ID(r.Language) && hostapi.ValidP4Pos(r.Generation)
	}
	validControl := func(observerID, gen string) bool {
		return hostapi.ValidP4ID(observerID) && hostapi.ValidP4Pos(gen)
	}
	validControlTransition := func(observerID, gen string) bool {
		return hostapi.ValidP4ID(observerID) && hostapi.ValidP4Dec(gen)
	}
	switch m.Name {
	case hostapi.MethodTerminalList:
		var req hostapi.TerminalListRequest
		if err := decodeBase(&req); err != nil {
			return hostapi.Scope{}, "", err
		}
		if req.Target != nil && !validRef(*req.Target) {
			return hostapi.Scope{}, "", p3Invalid()
		}
	case hostapi.MethodTerminalStart:
		var req hostapi.TerminalStartRequest
		if err := decodeBase(&req); err != nil {
			return hostapi.Scope{}, "", err
		}
		if req.Cols < 1 || req.Cols > 1000 || req.Rows < 1 || req.Rows > 1000 {
			return hostapi.Scope{}, "", p3Invalid()
		}
	case hostapi.MethodTerminalControl:
		var req hostapi.TerminalControlRequest
		if err := decodeBase(&req); err != nil {
			return hostapi.Scope{}, "", err
		}
		if !validRef(req.Target) || !validControlTransition(req.ObserverID, req.ExpectedControllerGeneration) {
			return hostapi.Scope{}, "", p3Invalid()
		}
		if req.Action != "acquire" && req.Action != "release" {
			return hostapi.Scope{}, "", p3Invalid()
		}
	case hostapi.MethodTerminalWrite:
		var req hostapi.TerminalWriteRequest
		if err := decodeBase(&req); err != nil {
			return hostapi.Scope{}, "", err
		}
		if !validRef(req.Target) || !validControl(req.ObserverID, req.ControllerGeneration) ||
			!hostapi.ValidP4Pos(req.InputSequence) || !hostapi.ValidP4Base64(req.DataBase64) {
			return hostapi.Scope{}, "", p3Invalid()
		}
		data, err := base64.StdEncoding.DecodeString(req.DataBase64)
		if err != nil || len(data) == 0 || len(data) > terminal.MaxWriteBatch {
			return hostapi.Scope{}, "", p3Invalid()
		}
	case hostapi.MethodTerminalResize:
		var req hostapi.TerminalResizeRequest
		if err := decodeBase(&req); err != nil {
			return hostapi.Scope{}, "", err
		}
		if !validRef(req.Target) || !validControl(req.ObserverID, req.ControllerGeneration) ||
			req.Cols < 1 || req.Cols > 1000 || req.Rows < 1 || req.Rows > 1000 {
			return hostapi.Scope{}, "", p3Invalid()
		}
	case hostapi.MethodTerminalClose:
		var req hostapi.TerminalCloseRequest
		if err := decodeBase(&req); err != nil {
			return hostapi.Scope{}, "", err
		}
		if !validRef(req.Target) || !validControl(req.ObserverID, req.ControllerGeneration) {
			return hostapi.Scope{}, "", p3Invalid()
		}
	case hostapi.MethodTerminalOutput:
		var req hostapi.TerminalOutputRequest
		if err := decodeBase(&req); err != nil {
			return hostapi.Scope{}, "", err
		}
		if !validRef(req.Target) || !hostapi.ValidP4Dec(req.Offset) {
			return hostapi.Scope{}, "", p3Invalid()
		}
	case hostapi.MethodLSPStatus:
		var req hostapi.LSPStatusRequest
		if err := decodeBase(&req); err != nil {
			return hostapi.Scope{}, "", err
		}
	case hostapi.MethodLSPStart:
		var req hostapi.LSPStartRequest
		if err := decodeBase(&req); err != nil {
			return hostapi.Scope{}, "", err
		}
		if !hostapi.ValidP4ID(req.Language) {
			return hostapi.Scope{}, "", p3Invalid()
		}
	case hostapi.MethodLSPStop:
		var req hostapi.LSPStopRequest
		if err := decodeBase(&req); err != nil {
			return hostapi.Scope{}, "", err
		}
		if !validLSPRef(req.Target) {
			return hostapi.Scope{}, "", p3Invalid()
		}
	case hostapi.MethodLSPSyncDisk:
		var req hostapi.LSPSyncDiskRequest
		if err := decodeBase(&req); err != nil {
			return hostapi.Scope{}, "", err
		}
		if !validLSPRef(req.Target) || !hostapi.ValidP4RelativePath(req.Path) || !hostapi.ValidP4Digest(req.ExpectedRevision) {
			return hostapi.Scope{}, "", p3Invalid()
		}
	case hostapi.MethodLSPDiagnostics:
		var req hostapi.LSPDiagnosticsRequest
		if err := decodeBase(&req); err != nil {
			return hostapi.Scope{}, "", err
		}
		if !hostapi.ValidP4ID(req.Language) || !hostapi.ValidP4RelativePath(req.Path) {
			return hostapi.Scope{}, "", p3Invalid()
		}
		if req.ExpectedRevision != "" && !hostapi.ValidP4Digest(req.ExpectedRevision) {
			return hostapi.Scope{}, "", p3Invalid()
		}
		if req.Cursor != "" && !hostapi.ValidP4Cursor(req.Cursor) {
			return hostapi.Scope{}, "", p3Invalid()
		}
		if req.Limit < 0 || req.Limit > 200 {
			return hostapi.Scope{}, "", p3Invalid()
		}
		// An explicit limit of zero is a client error, never a default: absence selects the
		// default page size, zero would ambiguously mean both.
		var probe struct {
			Limit *int `json:"limit"`
		}
		if json.Unmarshal(raw, &probe) == nil && probe.Limit != nil && *probe.Limit == 0 {
			return hostapi.Scope{}, "", p3Invalid()
		}
	case hostapi.MethodLSPWatch:
		var req hostapi.LSPWatchRequest
		if err := decodeBase(&req); err != nil {
			return hostapi.Scope{}, "", err
		}
		if !validLSPRef(req.Target) {
			return hostapi.Scope{}, "", p3Invalid()
		}
	default:
		return hostapi.Scope{}, "", hostapi.NewError(hostapi.CodeNotSupported, "")
	}
	if !hostapi.ValidP4ID(attachmentID) {
		return hostapi.Scope{}, "", p3Invalid()
	}
	if sessionID != "" && !p3ID.MatchString(sessionID) {
		return hostapi.Scope{}, "", p3Invalid()
	}
	return scope, attachmentID, nil
}

func (h *callEnv) admitP4(ctx context.Context, m hostapi.Method, raw json.RawMessage, grant uint64, explicit []string) error {
	if strings.TrimSpace(h.cc.ClientID) == "" || h.cc.Principal.Name == "" {
		return hostapi.NewError(hostapi.CodeNotAuthenticated, "")
	}
	if h.cc.TransportKind != hostapi.TransportDaemon {
		return hostapi.NewError(hostapi.CodeNotSupported, "this method requires the local daemon")
	}
	coordinator := p4CoordinatorMethod(m.Name) || GlobalSkillRequest(ctx)
	if m.Kind == hostapi.KindCommand && !coordinator && h.cc.WorkspaceContinuity == nil {
		return hostapi.NewError(hostapi.CodeNotSupported, "this command requires daemon receipt continuity")
	}
	if !coordinator && h.cc.CheckAttachment == nil {
		return hostapi.NewError(hostapi.CodeNotSupported, "live workspace attachment validation is unavailable on this transport")
	}
	p := &p4Call{method: m, generation: grant}
	h.p4 = p
	var scope hostapi.Scope
	var attachmentID string
	var fixed []string
	if hostapi.IsV17Method(m.Name) {
		pf, _ := ctx.Value(p4PreflightKey{}).(*p4Preflight)
		if pf == nil || pf.v17 == nil || pf.method != m.Name {
			return hostapi.NewError(hostapi.CodePermissionDenied, "")
		}
		p.v17 = pf.v17
		scope, attachmentID = p.v17.scope, p.v17.attachment
		if m.Name == hostapi.MethodFilesLocalTarget && !h.cc.LocalPeerVerified {
			return hostapi.NewError(hostapi.CodeNotSupported, "")
		}
		fixed = p.v17.requiredCapabilities(m.Name)
	} else {
		var err error
		scope, attachmentID, err = validateP4Wire(m, raw)
		if err != nil {
			return err
		}
		fixed = hostapi.V16RequiredCapabilities(m.Name, scope.SessionID != "", scope.WorkspaceID != "")
	}
	sessionID := scope.SessionID

	// Capability conjunction: catalog primary first, exact row union, caller additions may only
	// narrow. One generation covers the whole conjunction.
	required := append(slices.Clone(explicit), fixed...)
	slices.Sort(required)
	required = slices.Compact(required)
	for _, c := range required {
		if !h.cc.Gate.Permitted(c) {
			return hostapi.NewError(hostapi.CodePermissionDenied, "")
		}
	}
	p.required = required
	p.scope = scope
	p.attachment = attachmentID
	p.sessionID = sessionID
	// The front-door preflight generation is the only authorization basis: admission never
	// recaptures a changed generation — a mismatch is a refusal, not a re-authorization.
	if pf, ok := ctx.Value(p4PreflightKey{}).(*p4Preflight); ok {
		if pf.gate != h.cc.Gate || pf.method != m.Name || pf.generation != grant || !slices.Equal(pf.required, required) {
			return hostapi.NewError(hostapi.CodePermissionDenied, "authorization changed")
		}
	}
	if coordinator && scope.WorkspaceID == "" {
		unlock, err := h.cc.Gate.HoldGeneration(ctx, m.Capability, grant, required...)
		if err != nil {
			return wp8MapHoldError(err)
		}
		unlock()
		return nil
	}
	if h.WorkspaceFacade == nil || h.cc.CheckAttachment == nil {
		return hostapi.NewError(hostapi.CodeNotFound, "")
	}
	// Workspace scope is mandatory; a session is optional — when present it is validated below
	// against existence and fencing, when absent the terminal or server belongs to the root.
	if err := h.scope(scope, false); err != nil {
		if p.v17 != nil || hostapi.IsV16WP2Method(m.Name) || hostapi.IsV16WP3Method(m.Name) {
			return hostapi.NewError(hostapi.CodeNotFound, "")
		}
		return err
	}

	// The live attachment of THIS client is mandatory; it is never an authorization credential.
	release, err := h.cc.CheckAttachment(h.workspaceID, attachmentID)
	if err != nil {
		if p.v17 != nil || hostapi.IsV16WP2Method(m.Name) || hostapi.IsV16WP3Method(m.Name) {
			return hostapi.NewError(hostapi.CodeNotFound, "")
		}
		return h.p4Error(err)
	}
	p.release = release

	// The checkout digest binds the durable proof to the exact immutable scope and the real
	// mutable checkout identity (database, canonical root, open-checkout resolution) under which
	// the command was admitted; a rotated checkout or differing scope can never replay. It is
	// computed only after the workspace and attachment are pinned, never before.
	checkoutDigest, err := h.p4Checkout(ctx, scope)
	if err != nil && m.Name == hostapi.MethodWorktreesRemove {
		checkoutDigest, err = h.removalBinding(ctx, scope)
	}
	if err != nil {
		return err
	}
	p.checkoutDigest = checkoutDigest

	// A known session ID must not bypass executor visibility, even on optional
	// session scopes, queries and streams. Check before reserving any receipt.
	if sessionID != "" && (p.v17 == nil || h.cc.HostAPIMinor < 12) {
		if err := h.p4SessionAccess(ctx, sessionID, ""); err != nil {
			return err
		}
	}
	// WP3 and 1.7 use the checkout pinned above, never a terminal working directory.
	if sessionID != "" && p.v17 == nil && !hostapi.IsV16WP3Method(m.Name) {
		if _, _, err := h.engine.HostTerminalCwd(ctx, sessionID); err != nil {
			return h.p4Error(err)
		}
	}

	if hostapi.IsV16WP2Method(m.Name) {
		if err := h.checkP4WP2Owner(ctx, m.Name, raw); err != nil {
			return err
		}
	}

	// Trust is required for anything that starts or injects a shell, starts or syncs a language
	// server, or supplies sensitive output; explicit cleanup (close, control release, stop) is
	// never blocked by untrust.
	if p.v17 != nil {
		p.requiresTrust = requiresV17Trust(m.Name) || (hostapi.IsV17Skill(m.Name) && !p.v17.globalSkill)
		if create, ok := p.v17.body.(*hostapi.SessionCreateWithContextRequest); ok && externalHarness(create.Harness) {
			if err := h.engine.ValidateHarness(create.Harness); err != nil {
				return h.mapError(err)
			}
			p.requiresTrust = true
		}
	} else {
		p.requiresTrust = p4RequiresTrust(m.Name, raw)
	}
	if !p.projectionOnly() {
		ws, err := h.workspaceView()
		if err != nil {
			return err
		}
		p.trusted = ws.Trusted
		if p.requiresTrust && !ws.Trusted {
			return hostapi.NewError(hostapi.CodeWorkspaceUntrusted, "")
		}
	}

	release2, err := h.holdGrantGeneration(ctx, m.Capability, grant, required...)
	if err != nil {
		return err
	}
	defer release2()
	p.incarnation = h.engine.StateInfo().DBIncarnation
	return h.recheckP4(ctx)
}

// p4RequiresTrust classifies the effecting operations. Reads and explicit cleanup are exempt at
// admission; sensitive supply is still cut the moment trust is lost through recheckP4.
func p4RequiresTrust(method string, raw json.RawMessage) bool {
	if hostapi.IsV16WP3Method(method) {
		m, _ := hostapi.LookupMethod(method)
		return m.Kind == hostapi.KindCommand
	}
	switch method {
	case hostapi.MethodDebugDAPStart, hostapi.MethodDebugDAPTakeover, hostapi.MethodDebugDAPInspect,
		hostapi.MethodDebugDAPEvaluate, hostapi.MethodDebugDAPOutput, hostapi.MethodDebugDAPSetBreakpoints,
		hostapi.MethodDebugDAPSetExceptionBreakpoints, hostapi.MethodDebugAgentStart, hostapi.MethodDebugAgentWatch,
		hostapi.MethodPluginsDeclarativeData, hostapi.MethodPluginsDeclarativeAction,
		hostapi.MethodSessionImportList, hostapi.MethodSessionImportPreview, hostapi.MethodSessionImportCommit:
		return true
	case hostapi.MethodDebugDAPGrantSet:
		var req hostapi.DebugDAPGrantSetRequest
		_ = json.Unmarshal(raw, &req)
		return req.Enabled
	case hostapi.MethodDebugDAPControlAndWait, hostapi.MethodDebugAgentControl:
		var req struct {
			Action string `json:"action"`
		}
		_ = json.Unmarshal(raw, &req)
		return req.Action != "cancel" && req.Action != "stop"
	case hostapi.MethodTerminalStart, hostapi.MethodTerminalWrite, hostapi.MethodTerminalResize,
		hostapi.MethodLSPStart, hostapi.MethodLSPSyncDisk:
		return true
	case hostapi.MethodTerminalControl:
		var req struct {
			Action string `json:"action"`
		}
		_ = json.Unmarshal(raw, &req)
		return req.Action == "acquire"
	case hostapi.MethodTerminalList, hostapi.MethodTerminalOutput, hostapi.MethodLSPStatus,
		hostapi.MethodLSPDiagnostics, hostapi.MethodLSPWatch:
		// Output bytes and diagnostics are sensitive supply: they require trust too, but list and
		// status metadata stay readable so a client can operate explicit cleanup.
		return method == hostapi.MethodTerminalOutput || method == hostapi.MethodLSPDiagnostics || method == hostapi.MethodLSPWatch
	default:
		return false
	}
}

// WP3 queries do not load configuration or gate on workspace trust.
func (p *p4Call) projectionOnly() bool {
	return p.method.Kind == hostapi.KindQuery && (p.v17 != nil || hostapi.IsV16WP3Method(p.method.Name))
}

// A create-with-context receipt has a workspace scope but binds the session
// it created. Use that durable ID, not an optional receipt lookup filter.
func (h *callEnv) p4SessionAccess(ctx context.Context, sid, created string) error {
	if sid != "" {
		if err := h.executionAccess(ctx, sid); err != nil {
			if hostapi.CodeOf(err) == hostapi.CodeNotSupported {
				return err
			}
			if h.p4 != nil && (h.p4.v17 != nil || hostapi.IsV16WP3Method(h.p4.method.Name)) {
				return hostapi.NewError(hostapi.CodeNotFound, "")
			}
			return h.p3Error(err)
		}
	}
	if created != "" {
		if h.engine.WP8SessionAccess(ctx, created) != nil {
			return hostapi.NewError(hostapi.CodeNotFound, "")
		}
		if err := h.executorAccess(ctx, created, h.cc.HostAPIMinor); err != nil {
			return h.p3Error(err)
		}
	}
	return nil
}

func (h *callEnv) recheckP4(ctx context.Context) error {
	p := h.p4
	if err := ctx.Err(); err != nil {
		return h.mapError(err)
	}
	if h.closed.Load() {
		return hostapi.NewError(hostapi.CodeServerDraining, "")
	}
	if p.incarnation == "" || p.incarnation != h.engine.StateInfo().DBIncarnation {
		return p3Stale()
	}
	// The grant generation and conjunction are held by deliverGuardedResponse/HoldGeneration; the
	// live attachment must still belong to this client.
	if h.cc.CheckAttachment != nil {
		if _, err := h.cc.CheckAttachment(h.workspaceID, p.attachment); err != nil {
			if p.v17 != nil {
				return hostapi.NewError(hostapi.CodeNotFound, "")
			}
			return h.p4Error(err)
		}
	}
	select {
	case <-p.release:
		return hostapi.NewError(hostapi.CodeNotFound, "")
	default:
	}
	if err := h.p4SessionAccess(ctx, p.sessionID, p.createdSession); err != nil {
		return err
	}
	// A handoff may start a second session. The source's executor grants no
	// authority over the destination, including on replay.
	if p.v17 != nil && h.cc.HostAPIMinor < 12 {
		if r, ok := p.v17.body.(*hostapi.HubControlRequest); ok && r.Args != nil && r.Args.Target != "" && r.Args.Target != p.sessionID {
			if err := h.p4SessionAccess(ctx, r.Args.Target, ""); err != nil {
				return err
			}
		}
	}
	if current, cerr := h.p4BoundCheckout(ctx, p.scope, p.checkoutDigest); cerr != nil || current != p.checkoutDigest {
		return hostapi.NewError(hostapi.CodeNotFound, "")
	}
	if !p.projectionOnly() {
		ws, err := h.workspaceView()
		if err != nil || !ws.Trusted {
			if p.requiresTrust || p.trusted != (err == nil && ws.Trusted) {
				return hostapi.NewError(hostapi.CodeWorkspaceUntrusted, "")
			}
		}
	}
	if p.revalidate != nil {
		return p.revalidate(ctx)
	}
	return nil
}

// p4Error maps manager/service errors onto the fixed Host API codes. Names, counts, offsets and
// OS detail never cross.
func (h *callEnv) p4Error(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, terminal.ErrNotFound), errors.Is(err, lsp.ErrServerNotFound):
		return hostapi.NewError(hostapi.CodeNotFound, "")
	case errors.Is(err, terminal.ErrStaleGeneration), errors.Is(err, lsp.ErrGenerationStale):
		return hostapi.NewError(hostapi.CodeStaleEpoch, "")
	case errors.Is(err, terminal.ErrControllerConflict), errors.Is(err, lsp.ErrServerBusy):
		return hostapi.NewError(hostapi.CodeLeaseConflict, "")
	case errors.Is(err, terminal.ErrNotController):
		return hostapi.NewError(hostapi.CodePreconditionFailed, "")
	case errors.Is(err, terminal.ErrSequence), errors.Is(err, terminal.ErrSequenceSealed), errors.Is(err, terminal.ErrFutureOffset):
		return hostapi.NewError(hostapi.CodePreconditionFailed, "")
	case errors.Is(err, terminal.ErrCapacity), errors.Is(err, terminal.ErrObserverCapacity):
		return hostapi.NewError(hostapi.CodeCapacityExceeded, "")
	case errors.Is(err, terminal.ErrInvalidDimension):
		return hostapi.NewError(hostapi.CodeInvalidArgument, "")
	case errors.Is(err, terminal.ErrUnavailable):
		return hostapi.NewError(hostapi.CodeNotSupported, "terminal hosting is unavailable on this platform")
	case errors.Is(err, terminal.ErrAmbiguous):
		return hostapi.NewError(hostapi.CodeOutcomeUnknown, "input write outcome is unknown; re-observe before continuing")
	case errors.Is(err, lsp.ErrUnknownLanguage):
		return hostapi.NewError(hostapi.CodeNotFound, "")
	case errors.Is(err, lsp.ErrNotReady), errors.Is(err, terminal.ErrNotReady):
		return hostapi.NewError(hostapi.CodePreconditionFailed, "")
	case errors.Is(err, lsp.ErrHostServiceClosed), errors.Is(err, terminal.ErrClosed):
		return hostapi.NewError(hostapi.CodeServerDraining, "")
	case errors.Is(err, context.Canceled):
		return hostapi.NewError(hostapi.CodeCancelled, "")
	case errors.Is(err, context.DeadlineExceeded):
		return hostapi.NewError(hostapi.CodeDeadlineExceeded, "")
	}
	return h.mapError(err)
}

func parseP4Pos(value string) uint64 {
	n, _ := strconv.ParseUint(value, 10, 64)
	return n
}

func p4TerminalRef(r terminal.View) hostapi.TerminalRef {
	return hostapi.TerminalRef{
		ServerInstanceID: r.ServerInstanceID,
		TerminalID:       r.TerminalID,
		Generation:       strconv.FormatUint(r.Generation, 10),
	}
}

func p4TerminalView(v terminal.View) hostapi.TerminalView {
	out := hostapi.TerminalView{
		Target:               p4TerminalRef(v),
		State:                string(v.State),
		CwdKind:              string(v.CwdKind),
		Cols:                 v.Cols,
		Rows:                 v.Rows,
		ControllerGeneration: strconv.FormatUint(v.ControllerGeneration, 10),
		Controlled:           v.Controlled,
		FirstOffset:          strconv.FormatUint(v.FirstOffset, 10),
		NextOffset:           strconv.FormatUint(v.NextOffset, 10),
		ExitKnown:            v.ExitKnown,
	}
	if v.ExitKnown {
		code := int32(v.ExitCode)
		out.ExitCode = &code
	}
	return out
}

func p4LSPRef(serverInstanceID, language string, generation uint64) hostapi.LSPRef {
	return hostapi.LSPRef{
		ServerInstanceID: serverInstanceID,
		Language:         language,
		Generation:       strconv.FormatUint(generation, 10),
	}
}

func p4LSPServerView(serverInstanceID string, v lsp.HostServerView) hostapi.LSPServerView {
	out := hostapi.LSPServerView{
		Language: v.Language,
		Name:     sanitizeP4Text(v.Name, 128),
		State:    v.State,
		Ready:    v.Ready,
		Reason:   sanitizeP4Text(v.Reason, 256),
	}
	if v.Generation > 0 && (v.State == lsp.HostStateRunning || v.State == lsp.HostStateIdle || v.State == lsp.HostStateStarting || v.State == lsp.HostStateStopping) {
		ref := p4LSPRef(serverInstanceID, v.Language, v.Generation)
		out.Target = &ref
	}
	if v.HasStarted {
		t := v.StartedAt.UTC()
		out.StartedAt = &t
	}
	if v.HasLastUsed {
		t := v.LastUsedAt.UTC()
		out.LastUsedAt = &t
	}
	return out
}

// sanitizeP4Text whitelists text the wire may carry: printable unicode without controls, bidi
// marks, path separators or markup; anything unrepresentable is dropped entirely.
func sanitizeP4Text(value string, maxBytes int) string {
	if !utf8.ValidString(value) {
		return ""
	}
	var b strings.Builder
	for _, r := range value {
		if unicode.IsControl(r) || r == 0x2028 || r == 0x2029 || unicode.Is(unicode.Cf, r) {
			continue
		}
		if r == '<' || r == '>' || r == '\\' || r == '/' {
			continue
		}
		b.WriteRune(r)
		if b.Len() >= maxBytes {
			break
		}
	}
	out := b.String()
	if len(out) > maxBytes {
		out = out[:maxBytes]
		for !utf8.ValidString(out) && len(out) > 0 {
			out = out[:len(out)-1]
		}
	}
	return out
}

// ---- unary handlers ----

func handleP4TerminalList(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.TerminalListRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	manager, err := h.engine.HostTerminalManager(h.cc.ServerInstanceID)
	if err != nil {
		return nil, h.p4Error(err)
	}
	items := manager.List(req.Scope.SessionID)
	out := hostapi.TerminalListView{Items: []hostapi.TerminalView{}}
	if h.p4 != nil && h.p4.checkoutDigest != "" {
		kept := items[:0]
		for _, v := range items {
			if v.CheckoutDigest == "" || v.CheckoutDigest == h.p4.checkoutDigest {
				kept = append(kept, v)
			}
		}
		items = kept
	}
	for _, v := range items {
		if req.Target != nil {
			if v.TerminalID != req.Target.TerminalID || v.ServerInstanceID != req.Target.ServerInstanceID ||
				strconv.FormatUint(v.Generation, 10) != req.Target.Generation {
				continue
			}
		}
		out.Items = append(out.Items, p4TerminalView(v))
	}
	// An exact target of a PREVIOUS server instance that this manager no longer owns is listed as
	// lost only on unique durable proof: the authorized, settled terminal.start receipt of this
	// exact principal, scope, terminal id and un-rotated checkout. Without proof the terminal is
	// indistinguishable from one that never existed — the listing stays empty. No new shell is
	// ever spawned and no process state is fabricated: exit is unknown, control is free.
	if req.Target != nil && len(out.Items) == 0 &&
		req.Target.ServerInstanceID != h.engine.HostServerInstanceID(h.cc.ServerInstanceID) {
		proofs, err := h.engine.HostTerminalStartProofs(ctx, h.cc.ClientID, h.workspaceID, req.Scope.SessionID, req.Target.TerminalID)
		if err == nil && len(proofs) == 1 {
			var proof p4ReceiptProof
			if json.Unmarshal([]byte(proofs[0]), &proof) == nil && len(proof.Required) > 0 &&
				proof.Scope == req.Scope && proof.CheckoutDigest == h.p4.checkoutDigest {
				var reply hostapi.TerminalView
				if json.Unmarshal(proof.Reply, &reply) == nil &&
					reply.Target.TerminalID == req.Target.TerminalID &&
					reply.Target.ServerInstanceID == req.Target.ServerInstanceID &&
					reply.Target.Generation == req.Target.Generation {
					h.outboundReceiptCaps = append(h.outboundReceiptCaps, proof.Required...)
					// The lost view carries the proof's original shape where valid — dimensions,
					// cwd kind — but never fabricated process truth: state lost, no control, no
					// exit knowledge.
					lost := reply
					lost.Target = *req.Target
					lost.State = string(terminal.StateLost)
					lost.Controlled = false
					lost.ControllerGeneration = "0"
					lost.ExitKnown = false
					lost.ExitCode = nil
					lost.FirstOffset = "0"
					lost.NextOffset = "0"
					out.Items = append(out.Items, lost)
				}
			}
		}
	}
	return p4Bounded(hostapi.MethodTerminalList, out)
}

func handleP4TerminalStart(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.TerminalStartRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	manager, err := h.engine.HostTerminalManager(h.cc.ServerInstanceID)
	if err != nil {
		return nil, h.p4Error(err)
	}
	cwd, kind, err := h.engine.HostTerminalCwd(ctx, req.Scope.SessionID)
	if err != nil {
		return nil, h.p4Error(err)
	}
	effectRelease, err := h.p4EffectBarrier(ctx)
	if err != nil {
		return nil, err
	}
	defer effectRelease()
	h.markEffectInProgress()
	view, err := manager.Start(terminal.StartRequest{
		SessionID:      req.Scope.SessionID,
		CwdKind:        kind,
		Cwd:            cwd,
		Cols:           req.Cols,
		Rows:           req.Rows,
		CheckoutDigest: h.p4.checkoutDigest,
	})
	if err != nil {
		return nil, h.p4Error(err)
	}
	h.markEffectCommitted(req.Scope.SessionID, "")
	return p4Bounded(hostapi.MethodTerminalStart, p4TerminalView(view))
}

// p4PinTerminal resolves the exact target instance, enforcing the server instance binding.
// Scope ordering is strict: the exact session match is enforced BEFORE any generation error, so
// a terminal of another session is indistinguishable from absence even with a stale generation.
func p4PinTerminal(h *callEnv, ref hostapi.TerminalRef) (*terminal.Terminal, error) {
	manager, err := h.engine.HostTerminalManager(h.cc.ServerInstanceID)
	if err != nil {
		return nil, h.p4Error(err)
	}
	t, err := manager.LookupAny(ref.TerminalID)
	if err != nil {
		return nil, h.p4Error(err)
	}
	v := t.View()
	if v.ServerInstanceID != ref.ServerInstanceID {
		return nil, hostapi.NewError(hostapi.CodeNotFound, "")
	}
	// Exact session scope is part of the pin: a terminal of one session is invisible to another,
	// indistinguishable from absence. The admitted scope session (empty selects root only) must
	// match the terminal's owner session exactly.
	if h.p4 != nil && v.SessionID != h.p4.scope.SessionID {
		return nil, hostapi.NewError(hostapi.CodeNotFound, "")
	}
	// Checkout rotation invalidates the admission binding: the terminal of the old checkout is
	// indistinguishable from absence — enforced BEFORE any generation comparison, so a cross-checkout
	// probe can never even distinguish staleness. Terminals pre-dating this binding (empty digest,
	// only in tests) are unaffected.
	if v.CheckoutDigest != "" && h.p4 != nil && v.CheckoutDigest != h.p4.checkoutDigest {
		return nil, hostapi.NewError(hostapi.CodeNotFound, "")
	}
	if strconv.FormatUint(v.Generation, 10) != ref.Generation {
		return nil, hostapi.NewError(hostapi.CodeStaleEpoch, "")
	}
	return t, nil
}

// p4ObserverOwner is the accepted binding the observer of this admission must carry: the exact
// authenticated client, principal, live attachment and grant generation of THIS call.
func p4ObserverOwner(h *callEnv) terminal.ObserverOwner {
	return terminal.ObserverOwner{
		ClientID:     h.cc.ClientID,
		Principal:    h.cc.Principal.Name,
		AttachmentID: h.p4.attachment,
		Generation:   h.p4.generation,
	}
}

// p4ObserverValidBound enforces the full observer binding before any effect: the observer must
// be live and owned by exactly this client, principal, attachment and grant generation — an
// observer attached under a replaced grant or a different attachment is nothing. Liveness alone
// is never sufficient for an effect.
func p4ObserverValidBound(h *callEnv, t *terminal.Terminal, observerID string) error {
	if !t.ObserverOwnedBy(observerID, p4ObserverOwner(h)) {
		return hostapi.NewError(hostapi.CodeNotFound, "")
	}
	return nil
}

func handleP4TerminalControl(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.TerminalControlRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	t, err := p4PinTerminal(h, req.Target)
	if err != nil {
		return nil, err
	}
	if err := p4ObserverValidBound(h, t, req.ObserverID); err != nil {
		return nil, err
	}
	expected := parseP4Pos(req.ExpectedControllerGeneration)
	effectRelease, err := h.p4EffectBarrier(ctx)
	if err != nil {
		return nil, err
	}
	defer effectRelease()
	h.markEffectInProgress()
	var generation, nextInput uint64
	var held bool
	switch req.Action {
	case "acquire":
		generation, nextInput, err = t.AcquireController(req.ObserverID, expected)
		if err != nil {
			return nil, h.p4Error(err)
		}
		held = true
	case "release":
		generation, err = t.ReleaseController(req.ObserverID, expected)
		if err != nil {
			return nil, h.p4Error(err)
		}
		// This release resets the input sequence to 1 as part of the transition; never sample
		// a later holder's state here.
		nextInput = 1
		held = false
	}
	h.markEffectCommitted(req.Scope.SessionID, "")
	return p4Bounded(hostapi.MethodTerminalControl, hostapi.TerminalControlResult{
		Target:               req.Target,
		ControllerGeneration: strconv.FormatUint(generation, 10),
		Held:                 held,
		NextInputSequence:    strconv.FormatUint(nextInput, 10),
	})
}

func handleP4TerminalWrite(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.TerminalWriteRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	t, err := p4PinTerminal(h, req.Target)
	if err != nil {
		return nil, err
	}
	if err := p4ObserverValidBound(h, t, req.ObserverID); err != nil {
		return nil, err
	}
	data, err := base64.StdEncoding.DecodeString(req.DataBase64)
	if err != nil {
		return nil, p3Invalid()
	}
	generation := parseP4Pos(req.ControllerGeneration)
	sequence := parseP4Pos(req.InputSequence)
	effectRelease, err := h.p4EffectBarrier(ctx)
	if err != nil {
		return nil, err
	}
	defer effectRelease()
	h.markEffectInProgress()
	accepted, err := t.Write(req.ObserverID, generation, sequence, data)
	if err != nil {
		return nil, h.p4Error(err)
	}
	h.markEffectCommitted(req.Scope.SessionID, "")
	return p4Bounded(hostapi.MethodTerminalWrite, hostapi.TerminalWriteResult{
		Target:               req.Target,
		ControllerGeneration: req.ControllerGeneration,
		InputSequence:        req.InputSequence,
		AcceptedBytes:        accepted,
	})
}

func handleP4TerminalResize(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.TerminalResizeRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	t, err := p4PinTerminal(h, req.Target)
	if err != nil {
		return nil, err
	}
	effectRelease, err := h.p4EffectBarrier(ctx)
	if err != nil {
		return nil, err
	}
	defer effectRelease()
	if err := p4ObserverValidBound(h, t, req.ObserverID); err != nil {
		return nil, err
	}
	h.markEffectInProgress()
	if err := t.Resize(req.ObserverID, parseP4Pos(req.ControllerGeneration), req.Cols, req.Rows); err != nil {
		return nil, h.p4Error(err)
	}
	h.markEffectCommitted(req.Scope.SessionID, "")
	return p4Bounded(hostapi.MethodTerminalResize, hostapi.TerminalSizeResult{
		Target: req.Target, Cols: req.Cols, Rows: req.Rows,
	})
}

func handleP4TerminalClose(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.TerminalCloseRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	t, err := p4PinTerminal(h, req.Target)
	if err != nil {
		return nil, err
	}
	effectRelease, err := h.p4EffectBarrier(ctx)
	if err != nil {
		return nil, err
	}
	defer effectRelease()
	if err := p4ObserverValidBound(h, t, req.ObserverID); err != nil {
		return nil, err
	}
	h.markEffectInProgress()
	view, err := t.Close(req.ObserverID, parseP4Pos(req.ControllerGeneration))
	if err != nil {
		return nil, h.p4Error(err)
	}
	h.markEffectCommitted(req.Scope.SessionID, "")
	out := hostapi.TerminalCloseResult{
		Target:    req.Target,
		State:     string(view.State),
		Reaped:    view.State == terminal.StateExited,
		ExitKnown: view.ExitKnown,
	}
	if view.ExitKnown {
		code := int32(view.ExitCode)
		out.ExitCode = &code
	}
	return p4Bounded(hostapi.MethodTerminalClose, out)
}

func handleP4LSPStatus(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.LSPStatusRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	svc, _, err := h.engine.HostLSPService(ctx, req.Scope.SessionID)
	if err != nil {
		return nil, h.p4Error(err)
	}
	// lsp.status is a read: it never creates the terminal manager as a side effect.
	views := svc.Status()
	out := hostapi.LSPStatusView{Items: []hostapi.LSPServerView{}, Complete: true}
	instID := h.engine.HostServerInstanceID(h.cc.ServerInstanceID)
	for _, v := range views {
		out.Items = append(out.Items, p4LSPServerView(instID, v))
	}
	return p4Bounded(hostapi.MethodLSPStatus, out)
}

func handleP4LSPStart(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.LSPStartRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	svc, _, err := h.engine.HostLSPService(ctx, req.Scope.SessionID)
	if err != nil {
		return nil, h.p4Error(err)
	}
	effectRelease, err := h.p4EffectBarrier(ctx)
	if err != nil {
		return nil, err
	}
	defer effectRelease()
	h.markEffectInProgress()
	view, err := svc.Start(ctx, req.Language)
	if err != nil {
		return nil, h.p4Error(err)
	}
	h.markEffectCommitted(req.Scope.SessionID, "")
	instID := h.engine.HostServerInstanceID(h.cc.ServerInstanceID)
	return p4Bounded(hostapi.MethodLSPStart, p4LSPServerView(instID, view))
}

func handleP4LSPStop(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.LSPStopRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	svc, _, err := h.engine.HostLSPService(ctx, req.Scope.SessionID)
	if err != nil {
		return nil, h.p4Error(err)
	}
	// The exact server instance is pinned before any effect: a reference minted by another
	// daemon instance never stops a server of this one.
	instID := h.engine.HostServerInstanceID(h.cc.ServerInstanceID)
	if req.Target.ServerInstanceID != instID {
		return nil, hostapi.NewError(hostapi.CodeNotFound, "")
	}
	effectRelease, err := h.p4EffectBarrier(ctx)
	if err != nil {
		return nil, err
	}
	defer effectRelease()
	h.markEffectInProgress()
	stopped, err := svc.Stop(ctx, req.Target.Language, parseP4Pos(req.Target.Generation))
	if err != nil {
		return nil, h.p4Error(err)
	}
	h.markEffectCommitted(req.Scope.SessionID, "")
	return p4Bounded(hostapi.MethodLSPStop, hostapi.LSPStopResult{Target: req.Target, Stopped: stopped})
}
