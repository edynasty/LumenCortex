package host

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

// Register WP8 without modifying the published legacy dispatcher entries.
func init() {
	for name := range v17Routes {
		handlers[name] = handleV17
	}
	for name, entry := range wp8Routes {
		handlers[name] = entry.handle
	}
}

// ---- handshake and workspace ----

func handleHandshake(_ context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.HandshakeRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	major, minor, err := hostapi.ParseVersion(req.HostAPI)
	if err != nil {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "hostApi must be <major>.<minor>")
	}
	if major != hostapi.APIMajor {
		return nil, hostapi.NewError(hostapi.CodeVersionIncompatible,
			fmt.Sprintf("this server speaks Host API %s; a %d.x client is not supported", hostapi.APIVersion, major))
	}
	// Legacy 1.0 clients have always negotiated 1.1. Never upgrade a pinned minor.
	effective := min(max(1, minor), hostapi.APIMinor)
	version := fmt.Sprintf("1.%d", effective)
	if h.cc.embeddedPinned && h.cc.HostAPIMinor != effective {
		return nil, hostapi.NewError(hostapi.CodeVersionIncompatible, "this embedded transport already negotiated a different Host API version")
	}
	caps := slices.DeleteFunc(h.capabilitiesAt(effective), func(c hostapi.CapabilityStatus) bool {
		return !capabilityAvailableAt(c.Name, effective)
	})
	if effective < 3 {
		for i, c := range caps {
			switch c.Name {
			case hostapi.CapReceiptsDurable:
				caps[i] = hostapi.CapabilityStatus{Name: c.Name, Reason: "HP-P2: durable admission receipts"}
			case hostapi.CapDaemonDetach:
				caps[i] = hostapi.CapabilityStatus{Name: c.Name, Reason: "HP-P2: local daemon host"}
			case hostapi.CapConfiguration:
				caps[i] = hostapi.CapabilityStatus{Name: c.Name, Reason: "not in Host API v1"}
			}
		}
	}
	if effective < 5 {
		for i, c := range caps {
			if c.Name == hostapi.CapRecoveryChild {
				caps[i] = hostapi.CapabilityStatus{Name: c.Name, Reason: hostapi.LegacyRecoveryChildReason}
			}
		}
	}
	if effective < 4 {
		for i, c := range caps {
			if c.Name == hostapi.CapFilesWriteCAS {
				caps[i] = hostapi.CapabilityStatus{Name: c.Name, Reason: "not in Host API v1 (CORE-REQ-02 writes are not implemented in Core)"}
			}
		}
	}
	if effective < 7 {
		caps = append(caps, hostapi.CapabilityStatus{Name: hostapi.CapTaskStateEdit, Reason: hostapi.LegacyV17Reason(hostapi.CapTaskStateEdit)})
	}
	if effective < 6 {
		// The 1.6-promoted placeholders keep their frozen unsupported view on older contracts.
		for _, name := range hostapi.SupportedCapabilities() {
			if reason := hostapi.LegacyV16Reason(name); reason != "" {
				caps = append(caps, hostapi.CapabilityStatus{Name: name, Reason: reason})
			}
		}
	}
	byName := make(map[string]hostapi.CapabilityStatus, len(caps))
	for _, c := range caps {
		byName[c.Name] = c
	}
	var unsupported, denied []string
	for _, name := range req.RequiredCapabilities {
		c, ok := byName[name]
		switch {
		case !ok || !c.Supported || !c.Available:
			unsupported = append(unsupported, name)
		case !c.Permitted:
			denied = append(denied, name)
		}
	}
	if len(unsupported) > 0 {
		return nil, hostapi.NewError(hostapi.CodeNotSupported, "required capabilities are not supported").
			WithDetails(map[string][]string{"capabilities": unsupported})
	}
	if len(denied) > 0 {
		return nil, hostapi.NewError(hostapi.CodePermissionDenied, "required capabilities are not granted").
			WithDetails(map[string][]string{"capabilities": denied})
	}
	ws, err := h.workspaceView()
	if err != nil {
		return nil, err
	}
	ns := h.cc.HandshakeNamespace
	if ns == "" {
		ns = h.receipts.current()
	}
	instID := h.cc.ServerInstanceID
	if instID == "" {
		instID = h.instanceID
	}
	transport := h.cc.TransportKind
	if transport == "" {
		transport = hostapi.TransportEmbedded
	}
	return hostapi.HandshakeResponse{
		HostAPI: version, WireProtocol: h.cc.WireProtocol, ProductVersion: h.product, Transport: transport,
		ServerInstanceID: instID, CommandNamespace: ns, Workspace: ws, Capabilities: caps,
	}, nil
}

// capabilities is the handshake's capability list: every implemented capability (supported,
// available, permitted per transport and grant) followed by every defined but unimplemented one.
func (h *callEnv) capabilities() []hostapi.CapabilityStatus {
	return h.capabilitiesAt(h.cc.HostAPIMinor)
}
func (h *callEnv) capabilitiesAt(minor int) []hostapi.CapabilityStatus {
	engine, supervisor, jobs := h.supervisor.HostReady()
	gate := h.cc.Gate
	isDaemon := h.cc.TransportKind == hostapi.TransportDaemon
	var out []hostapi.CapabilityStatus
	for _, name := range hostapi.SupportedCapabilities() {
		if !isDaemon && hostapi.IsDaemonOnlyCapability(name) {
			reason := "HP-P2: requires local daemon host"
			if name == hostapi.CapReceiptsDurable {
				reason = "HP-P2: durable admission receipts"
			} else if name == hostapi.CapConfiguration {
				reason = "requires local daemon host"
			}
			out = append(out, hostapi.CapabilityStatus{Name: name, Reason: reason})
			continue
		}
		if isDaemon && !h.cc.AllowEmbeddedLegacy && hostapi.EmbeddedOnlyAt(name, minor) {
			out = append(out, hostapi.CapabilityStatus{Name: name, Reason: "embedded-only legacy capability; not exposed on daemon IPC"})
			continue
		}
		available := engine
		switch name {
		case hostapi.CapHandshake, hostapi.CapWorkspace, hostapi.CapReceiptsProcess,
			hostapi.CapDaemonDetach, hostapi.CapReceiptsDurable, hostapi.CapDaemonAdmin,
			hostapi.CapConfiguration, hostapi.CapCredentialsRead, hostapi.CapCredentialsWrite,
			hostapi.CapConfigTrustWrite, hostapi.CapConfigMCPWrite, hostapi.CapConfigPluginsWrite,
			hostapi.CapProvidersProbe:
			available = true
		case hostapi.CapExecutionStart, hostapi.CapExecutionCancel, hostapi.CapExecutionIntent, hostapi.CapStopRun, hostapi.CapStopSubtree, hostapi.CapActiveRuns, hostapi.CapStartRefusals, hostapi.CapExternalHarness:
			available = supervisor
		case hostapi.CapJobsRead, hostapi.CapJobsCancel:
			available = jobs
		}
		permitted := gate.Permitted(name)
		if name == hostapi.CapStartRefusals {
			permitted = permitted && gate.Permitted(hostapi.CapExecutionIntent)
		}
		if name == hostapi.CapSessionDeleteConfirm {
			permitted = permitted && gate.Permitted(hostapi.CapSessionsDelete)
		}
		c := hostapi.CapabilityStatus{Name: name, Supported: true, Available: available, Permitted: permitted}
		if !c.Available {
			c.Reason = "the Core service is unavailable"
		} else if !c.Permitted {
			c.Reason = "not granted to this client"
		}
		out = append(out, c)
	}
	unsupported := hostapi.UnsupportedCapabilities()
	names := make([]string, 0, len(unsupported))
	for name := range unsupported {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		out = append(out, hostapi.CapabilityStatus{Name: name, Reason: unsupported[name]})
	}
	return out
}

// BeginRun rechecks trust here while holding the only SQLite connection.
// Never sample workspace activity from this path.
func (f *WorkspaceFacade) workspaceView() (hostapi.WorkspaceView, error) {
	// Trust is read now, as a Start does (ADR-0013); the view never claims more than Core would grant.
	cfg, err := config.Load(f.workspacePath)
	trusted := err == nil && cfg.Effective().Trusted
	v := hostapi.WorkspaceView{
		WorkspaceID: f.workspaceID, Path: f.workspacePath, DisplayName: filepath.Base(f.workspacePath),
		Trusted: trusted, StateMode: string(f.engine.StateInfo().Mode),
	}
	v.ResourceRevision = WorkspaceResourceRevision(v, f.engine.StateInfo().DBIncarnation)
	return v, nil
}

func handleDescribeWorkspace(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.DescribeWorkspaceRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, false); err != nil {
		return nil, err
	}
	v, err := h.workspaceView()
	if err != nil {
		return nil, err
	}
	if h.cc.HostAPIMinor >= 20 && h.cc.Gate.Permitted(hostapi.CapSessionsRead) && h.cc.Gate.Permitted(hostapi.CapActiveRuns) {
		// A busy store must not break describe or certify an unchanged snapshot.
		if stamp, err := h.supervisor.StateRevision(ctx); err == nil && stamp != "" {
			v.StateRevision = opaqueRevision("workspace-state", h.instanceID, v.ResourceRevision, stamp)
		} else if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return v, nil
}

// ---- sessions ----

func sessionView(info runtime.SessionInfo) hostapi.SessionView {
	v := hostapi.SessionView{
		SessionID: info.ID, Status: hostapi.SessionStatus(info.Status), CreatedAt: info.CreatedAt, UpdatedAt: info.UpdatedAt,
		Goal: info.Goal, ModelRef: info.ModelRef, AgentID: info.Agent, Final: info.Final, Kind: "thread", Harness: info.Harness,
		ErrorKind: errorKind(info.Error),
	}
	if externalHarness(info.Harness) {
		v.ModelRef, v.AgentID = "", ""
	}
	var meta map[string]json.RawMessage
	if len(info.Metadata) > 0 && json.Unmarshal(info.Metadata, &meta) == nil {
		if _, ok := meta[session.MetadataKeySubagent]; ok {
			v.Kind = "child"
		} else if _, ok := meta[session.MetadataKeyPurpose]; ok {
			v.Kind = "maintenance"
		}
		var ui runtime.SessionUIState
		if rawUI, ok := meta["ui"]; ok && json.Unmarshal(rawUI, &ui) == nil {
			v.Title, v.Pinned, v.Archived = ui.Title, ui.Pinned, ui.Archived
		}
	}
	v.ResourceRevision = SessionResourceRevision(v)
	return v
}

func errorKind(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var e struct {
		Kind string `json:"kind"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return ""
	}
	return e.Kind
}

func handleCreateSession(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.CreateSessionRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	guard, err := h.mutationGuard(ctx, hostapi.CapSessionsWrite, req.Scope, false)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.Goal) == "" {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "goal is required")
	}
	var handle *runtime.SessionHandle
	if err := guard(ctx, func() error {
		h.markEffectInProgress()
		var err error
		handle, err = h.engine.NewSession(ctx, runtime.SessionOptions{Goal: req.Goal, Input: req.Input})
		return err
	}); err != nil {
		return nil, err
	}
	h.markEffectCommitted(handle.ID, "")
	if err := h.checkPostEffectHook(hostapi.MethodCreateSession); err != nil {
		return nil, err
	}
	_, info, err := h.engine.Session(ctx, handle.ID)
	if err != nil {
		return nil, err
	}
	v := sessionView(info)
	bounded, _, err := omitOversizedSessionFields(v, func(sv hostapi.SessionView) ([]byte, error) {
		return json.Marshal(sv)
	}, hostapi.MaxPageBytes-sessionPageOverheadBytes)
	if err != nil {
		return nil, err
	}
	return bounded, nil
}

const (
	sessionListPageTag       = "sessions"
	sessionRowsPageTag       = "rows"
	sessionPageTokenMaxBytes = 384 // accommodates a 128-byte Session ID and full scope/position
	sessionPageOverheadBytes = sessionPageTokenMaxBytes + 64
)

// Tokens bind the last visible SQLite sort position to the method and workspace.
func (h *callEnv) keysetPageToken(tag, updatedAtRaw, sessionID string) (string, error) {
	if !validSessionPageKey(updatedAtRaw, sessionID) {
		return "", hostapi.NewError(hostapi.CodePayloadTooLarge, "session position cannot fit in a bounded page token")
	}
	payload := strings.Join([]string{"k2", tag, h.workspaceID, h.engine.StateInfo().DBIncarnation, updatedAtRaw, sessionID}, "\x00")
	token := base64.RawURLEncoding.EncodeToString([]byte(payload))
	if len(token) > sessionPageTokenMaxBytes {
		return "", hostapi.NewError(hostapi.CodePayloadTooLarge, "session page token exceeds its size limit")
	}
	return token, nil
}

func validSessionPageKey(raw, id string) bool {
	_, err := time.Parse(time.RFC3339Nano, raw)
	return err == nil && len(raw) <= 40 && len(id) > 0 && !strings.ContainsRune(id, 0)
}

func (h *callEnv) parseKeysetPageToken(tag, token string) (string, string, error) {
	if token == "" {
		return "", "", nil
	}
	invalid := hostapi.NewError(hostapi.CodeInvalidArgument, "invalid session page token")
	reset := hostapi.NewError(hostapi.CodeCursorExpired, "session page token expired; restart at the first page")
	if len(token) > sessionPageTokenMaxBytes || strings.ContainsAny(token, "\r\n") {
		return "", "", invalid
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil {
		return "", "", invalid
	}
	s := string(raw)
	if strings.HasPrefix(s, "p") {
		if n, err := strconv.Atoi(s[1:]); err == nil && n >= 0 && strconv.Itoa(n) == s[1:] {
			return "", "", reset
		}
	}
	p := strings.Split(s, "\x00")
	if len(p) == 3 && p[0] == "k1:"+tag && validSessionPageKey(p[1], p[2]) {
		return "", "", reset
	}
	if len(p) != 6 || p[0] != "k2" || !validSessionPageKey(p[4], p[5]) {
		return "", "", invalid
	}
	if p[1] != tag || p[2] != h.workspaceID {
		return "", "", hostapi.NewError(hostapi.CodeCursorScopeMismatch, "")
	}
	if p[3] != h.engine.StateInfo().DBIncarnation {
		return "", "", reset
	}
	return p[4], p[5], nil
}

// omitOversizedSessionFields bounds a single oversized SessionView so list pagination never stalls
// on PAYLOAD_TOO_LARGE (V12-04). It preserves the canonical ResourceRevision of the full record and
// records omission metadata (required to deliver the result to a v1.4 reader).
func omitOversizedSessionFields(v hostapi.SessionView, encode func(hostapi.SessionView) ([]byte, error), maxBytes int) (hostapi.SessionView, []byte, error) {
	encoded, err := encode(v)
	if err != nil {
		return v, nil, err
	}
	if len(encoded)+1 <= maxBytes {
		return v, encoded, nil
	}
	originalBytes := len(encoded)
	var omitted []string
	// Omit largest/optional text fields deterministically until the single item fits.
	if v.Final != nil && *v.Final != "" {
		v.Final = nil
		omitted = append(omitted, "final")
		v.ContentOmitted = true
		v.OmittedFields = omitted
		v.OriginalBytes = originalBytes
		if encoded, err = encode(v); err != nil {
			return v, nil, err
		}
		if len(encoded)+1 <= maxBytes {
			return v, encoded, nil
		}
	}
	if v.Goal != "" {
		v.Goal = ""
		omitted = append(omitted, "goal")
		v.ContentOmitted = true
		v.OmittedFields = omitted
		v.OriginalBytes = originalBytes
		if encoded, err = encode(v); err != nil {
			return v, nil, err
		}
		if len(encoded)+1 <= maxBytes {
			return v, encoded, nil
		}
	}
	if v.Title != "" {
		v.Title = ""
		omitted = append(omitted, "title")
		v.ContentOmitted = true
		v.OmittedFields = omitted
		v.OriginalBytes = originalBytes
		if encoded, err = encode(v); err != nil {
			return v, nil, err
		}
		if len(encoded)+1 <= maxBytes {
			return v, encoded, nil
		}
	}
	return v, nil, hostapi.NewError(hostapi.CodePayloadTooLarge, "a session row exceeds the Host page limit")
}

func handleListSessions(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	return listSessionPage(ctx, h, raw, sessionListPageTag)
}

func listSessionPage(ctx context.Context, h *callEnv, raw json.RawMessage, tag string) (any, error) {
	var req hostapi.ListSessionsRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, false); err != nil {
		return nil, err
	}
	beforeUpdatedAt, beforeID, err := h.parseKeysetPageToken(tag, req.PageToken)
	if err != nil {
		return nil, err
	}
	limit := hostapi.ClampLimit(req.Limit, 50)
	details := tag == sessionRowsPageTag
	views := []hostapi.SessionView{}
	rows := []hostapi.SessionRow{}
	remaining := hostapi.MaxPageBytes - sessionPageOverheadBytes
	var updated, id string
	more, err := h.engine.VisitHostSessions(ctx, beforeUpdatedAt, beforeID, limit, details, func(item runtime.SessionCursorInfo) (int, error) {
		var row hostapi.SessionRow
		if details {
			row = sessionRow(item.Info)
		} else {
			row.Session = sessionView(item.Info)
		}
		encode := func(v hostapi.SessionView) ([]byte, error) {
			if !details {
				return json.Marshal(v)
			}
			row.Session = v
			return json.Marshal(row)
		}
		var encoded []byte
		var err error
		if len(views)+len(rows) == 0 {
			row.Session, encoded, err = omitOversizedSessionFields(row.Session, encode, remaining)
		} else {
			encoded, err = encode(row.Session)
		}
		if err != nil {
			return 0, err
		}
		remaining -= len(encoded) + 1
		if remaining >= 0 {
			if details {
				rows = append(rows, row)
			} else {
				views = append(views, row.Session)
			}
			updated, id = item.UpdatedAtRaw, item.Info.ID
		}
		return remaining, nil
	})
	if err != nil {
		return nil, err
	}
	var token string
	if more {
		token, err = h.keysetPageToken(tag, updated, id)
		if err != nil {
			return nil, err
		}
	}
	if details {
		return hostapi.SessionRowPage{Sessions: rows, NextPageToken: token}, nil
	}
	return hostapi.SessionPage{Sessions: views, NextPageToken: token}, nil
}

func handleGetSession(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.GetSessionRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, true); err != nil {
		return nil, err
	}
	if !h.cc.AllowEmbeddedLegacy {
		if err := h.engine.HostSessionAccess(ctx, req.Scope.SessionID); err != nil {
			return nil, err
		}
	}
	_, info, err := h.engine.Session(ctx, req.Scope.SessionID)
	if err != nil {
		return nil, err
	}
	v := sessionView(info)
	bounded, _, err := omitOversizedSessionFields(v, func(sv hostapi.SessionView) ([]byte, error) {
		return json.Marshal(sv)
	}, hostapi.MaxPageBytes-sessionPageOverheadBytes)
	if err != nil {
		return nil, err
	}
	return bounded, nil
}

func handleMessages(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.MessagesRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, true); err != nil {
		return nil, err
	}
	if req.Before < 0 {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "before must not be negative")
	}
	// Core pages from the newest row with a negative bound; the contract uses 0 (see MessagesRequest).
	before := req.Before
	if before == 0 {
		before = -1
	}
	return h.boundedLegacyMessages(ctx, req.Scope.SessionID, before, hostapi.ClampLimit(req.Limit, 50))
}

func handleUpdateSessionUI(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.UpdateSessionUIRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	guard, err := h.mutationGuard(ctx, hostapi.CapSessionsWrite, req.Scope, true)
	if err != nil {
		return nil, err
	}
	if !h.cc.AllowEmbeddedLegacy {
		if err := h.executionAccess(ctx, req.Scope.SessionID); err != nil {
			return nil, err
		}
	}
	var info runtime.SessionInfo
	if err := guard(ctx, func() error {
		h.markEffectInProgress()
		var err error
		info, err = h.engine.UpdateSessionUI(ctx, req.Scope.SessionID, runtime.SessionUIPatch{Title: req.Title, Pinned: req.Pinned, Archived: req.Archived})
		return err
	}); err != nil {
		return nil, err
	}
	h.markEffectCommitted(req.Scope.SessionID, "")
	if err := h.checkPostEffectHook(hostapi.MethodUpdateSessionUI); err != nil {
		return nil, err
	}
	v := sessionView(info)
	bounded, _, err := omitOversizedSessionFields(v, func(sv hostapi.SessionView) ([]byte, error) {
		return json.Marshal(sv)
	}, hostapi.MaxPageBytes-sessionPageOverheadBytes)
	if err != nil {
		return nil, err
	}
	return bounded, nil
}

func handleDeleteSession(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.DeleteSessionRequest
	opts, required, wantConfirm, err := h.prepareDelete(raw, &req, nil)
	if err != nil {
		return nil, err
	}
	guard, err := h.mutationGuard(ctx, hostapi.CapSessionsDelete, req.Scope, true, required...)
	if err != nil {
		return nil, err
	}
	for _, name := range required {
		if err := h.checkCapabilityStatus(name, true); err != nil {
			return nil, err
		}
	}
	if err := h.deleteExecutorAccess(ctx, req.Scope.SessionID, h.cc.HostAPIMinor); err != nil {
		return nil, err
	}
	res, err := h.engine.DeleteHostSession(ctx, req.Scope.SessionID, opts, guard)
	if err != nil {
		if wantConfirm {
			mapped := h.mapError(err)
			if details, ok := worktreeRefusalDetails(err, mapped.Code); ok {
				generation, _ := ctx.Value(callGrantKey{}).(uint64)
				release, gerr := h.holdGrantGeneration(ctx, hostapi.CapSessionsDelete, generation, required...)
				if gerr != nil {
					return nil, gerr
				}
				defer release()
				return nil, mapped.WithDetails(details)
			}
		}
		return nil, err
	}
	return deleteSessionView(res), nil
}

func (h *callEnv) prepareDelete(raw json.RawMessage, req *hostapi.DeleteSessionRequest, commandCaps []string) (runtime.WorktreeCleanup, []string, bool, error) {
	if err := decode(raw, req); err != nil {
		return runtime.WorktreeCleanup{}, nil, false, err
	}
	if h.cc.HostAPIMinor < 3 {
		// These fields are not part of the old schema, even with an empty expectation or array.
		var fields map[string]json.RawMessage
		_ = json.Unmarshal(raw, &fields) // decode already checked the object.
		if fields["expect"] != nil || fields["requiredCapabilities"] != nil {
			return runtime.WorktreeCleanup{}, nil, false, hostapi.NewError(hostapi.CodeNotSupported, "delete confirmation requires a negotiated Host API 1.3")
		}
	}
	required := slices.Concat(commandCaps, req.RequiredCapabilities)
	if req.Expect != nil {
		required = append(required, hostapi.CapSessionDeleteConfirm)
	}
	slices.Sort(required)
	required = slices.Compact(required)
	opts := runtime.WorktreeCleanup{KeepBranch: req.KeepBranch}
	if req.Expect != nil {
		opts.Expect = &runtime.WorktreeExpectation{
			RuntimeKind:      req.Expect.RuntimeKind,
			Role:             req.Expect.Role,
			Branch:           req.Expect.Branch,
			CheckoutIdentity: req.Expect.CheckoutIdentity,
			Head:             req.Expect.Head,
			StatusDigest:     req.Expect.StatusDigest,
			HasIgnored:       req.Expect.HasIgnored,
		}
	}
	if req.Discard != nil {
		if req.Discard.ExpectHead == "" || req.Discard.ExpectStatusDigest == "" {
			return runtime.WorktreeCleanup{}, nil, false, hostapi.NewError(hostapi.CodeInvalidArgument, "discard needs expectHead and expectStatusDigest")
		}
		opts.Discard = &runtime.WorktreeDiscard{ExpectHead: req.Discard.ExpectHead, ExpectStatusDigest: req.Discard.ExpectStatusDigest}
	}
	return opts, required, slices.Contains(required, hostapi.CapSessionDeleteConfirm), nil
}

func deleteSessionView(res runtime.DeleteSessionResult) hostapi.DeleteSessionResult {
	return hostapi.DeleteSessionResult{
		SessionID: res.SessionID, DeletedChildren: res.DeletedChildren, WorktreeAction: res.Worktree.Action,
		DirectoryRemoved: res.Worktree.DirectoryRemoved, BranchKept: res.Worktree.BranchKept,
		BranchDeleted: res.Worktree.BranchDeleted, Discarded: res.Worktree.Discarded,
		IgnoredFiles: res.Worktree.IgnoredFiles, Quarantined: res.Worktree.Quarantined, QuarantineID: res.Worktree.QuarantineID,
	}
}

// ---- execution ----

const maxCommandID = 128

func handleStartExecution(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.StartExecutionRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	switch req.Policy {
	case "", hostapi.PolicyReadOnly, hostapi.PolicyWorkspace, hostapi.PolicyFull:
	default:
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "policy is not a v1 policy")
	}
	opts := runtime.AgentOptions{
		Input: req.Input, Agent: req.AgentID, ModelRef: config.ModelRef(req.ModelRef), Effort: config.Effort(req.Effort),
		Policy: string(req.Policy), Interactive: req.Interactive,
		ManualModel: req.ModelRef != "",
	}
	return h.startHost(ctx, req.Scope, req.CommandNamespace, req.CommandID, intentOf(req), hostapi.CapExecutionStart, req.RequiredCapabilities, opts, nil)
}

func (h *callEnv) startHost(ctx context.Context, scope hostapi.Scope, namespace, commandID, digest, capability string, required []string, opts runtime.AgentOptions, limits *runtime.HostIntentLimits) (hostapi.CommandReceipt, error) {
	if h.cc.TransportKind == hostapi.TransportDaemon {
		return h.durableStartHost(ctx, scope, namespace, commandID, digest, capability, required, opts, limits)
	}
	if commandID == "" || len(commandID) > maxCommandID {
		return hostapi.CommandReceipt{}, hostapi.NewError(hostapi.CodeInvalidArgument, "invalid command identifier")
	}
	guard, err := h.mutationGuard(ctx, capability, scope, true, required...)
	if err != nil {
		return hostapi.CommandReceipt{}, err
	}
	for _, name := range required {
		if name == hostapi.CapStartRefusals && limits == nil {
			return hostapi.CommandReceipt{}, hostapi.NewError(hostapi.CodeNotSupported, "refusal details require StartIntent")
		}
		if err := h.requireCapabilityStatus(name); err != nil {
			return hostapi.CommandReceipt{}, err
		}
	}
	entry, owner, err := h.receipts.reserve(namespace, commandID, digest)
	if err != nil {
		return hostapi.CommandReceipt{}, err
	}
	if owner {
		entry.sessID = scope.SessionID
		entry.admitted, err = h.supervisor.StartHostRun(ctx, scope.SessionID, opts, limits, guard, entry.settle)
		if err != nil {
			entry.err = h.mapError(err)
			if entry.admitted.RunID == "" && slices.Contains(required, hostapi.CapStartRefusals) {
				entry.refusal = startRefusalReason(err, entry.err.Code)
			}
		}
		close(entry.done)
	} else if err := entry.wait(ctx); err != nil {
		return hostapi.CommandReceipt{}, err
	}
	if entry.err != nil {
		if entry.refusal != "" {
			// Check current grants at delivery too: validation can fail before the Start commit guard.
			generation, _ := ctx.Value(callGrantKey{}).(uint64)
			release, err := h.holdGrantGeneration(ctx, capability, generation, hostapi.CapStartRefusals)
			if err != nil {
				return hostapi.CommandReceipt{}, err
			}
			defer release()
			detailed := *entry.err
			return hostapi.CommandReceipt{}, detailed.WithDetails(hostapi.StartRefusalDetails{Reason: entry.refusal})
		}
		return hostapi.CommandReceipt{}, entry.err
	}
	return h.receipt(namespace, commandID, entry)
}

func (h *callEnv) requireCapabilityStatus(name string) error {
	return h.checkCapabilityStatus(name, h.cc.StrictGrantErrors)
}

func (h *callEnv) checkCapabilityStatus(name string, strictGrantErrors bool) error {
	if (h.cc.HostAPIMinor < 5 && name == hostapi.CapRecoveryChild) || !capabilityAvailableAt(name, h.cc.HostAPIMinor) || (h.cc.HostAPIMinor < 3 && hostapi.IsDaemonOnlyCapability(name)) {
		return hostapi.NewError(hostapi.CodeNotSupported, "a required capability is not available at this Host API version")
	}
	for _, c := range h.capabilities() {
		if c.Name == name {
			if !c.Supported || !c.Available {
				return hostapi.NewError(hostapi.CodeNotSupported, "a required capability is not usable")
			}
			if !c.Permitted {
				if strictGrantErrors {
					return hostapi.NewError(hostapi.CodePermissionDenied, "a required capability is not granted")
				}
				return hostapi.NewError(hostapi.CodeNotSupported, "a required capability is not usable")
			}
			return nil
		}
	}
	return hostapi.NewError(hostapi.CodeNotSupported, "a required capability is not usable")
}

func (f *WorkspaceFacade) receipt(namespace, commandID string, e *receiptEntry) (hostapi.CommandReceipt, error) {
	r := hostapi.CommandReceipt{
		CommandNamespace: namespace, CommandID: commandID, SessionID: e.sessID, RunID: e.admitted.RunID,
		Durability: hostapi.ReceiptDurabilityProcess,
	}
	if e.err != nil {
		r.Phase, r.Error = hostapi.PhaseRejected, e.err
		return r, nil
	}
	r.SessionEpoch = strconv.FormatInt(e.admitted.Epoch, 10)
	r.EffectiveIntent = publicIntent(e.admitted.Effective)
	terminal, done := e.terminal()
	if !done {
		r.Phase = hostapi.PhaseAdmitted
		return r, nil
	}
	r.Phase = hostapi.PhaseSettled
	switch hostapi.SessionStatus(terminal.Status) {
	case hostapi.SessionCompleted:
		r.Outcome = hostapi.OutcomeSucceeded
	case hostapi.SessionFailed:
		r.Outcome = hostapi.OutcomeFailed
	case hostapi.SessionWaitingGate:
		r.SettlementKind = hostapi.SettlementWaitingForApproval
	case hostapi.SessionInterrupted:
		r.Outcome = hostapi.OutcomeUnknown
		if terminal.Kind == "cancelled" {
			r.Outcome = hostapi.OutcomeCancelled
		}
	default:
		return hostapi.CommandReceipt{}, hostapi.NewError(hostapi.CodeReconciliationRequired, "the original Run did not leave a provable settlement")
	}
	return r, nil
}

func handleCommandReceipt(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.ReceiptRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, false); err != nil {
		return nil, err
	}
	if h.cc.TransportKind == hostapi.TransportDaemon {
		return h.durableLookupReceipt(ctx, req)
	}
	e, err := h.receipts.lookup(req.CommandNamespace, req.CommandID)
	if err != nil {
		return nil, err
	}
	if err := e.wait(ctx); err != nil {
		return nil, err
	}
	if req.Scope.SessionID != "" && req.Scope.SessionID != e.sessID {
		return nil, hostapi.NewError(hostapi.CodeNotFound, "no command with this id was received for this session")
	}
	return h.receipt(req.CommandNamespace, req.CommandID, e)
}

func handleCancelExecution(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.CancelExecutionRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	return h.stopExact(ctx, hostapi.CapExecutionCancel, req.Scope, req.Preconditions.RunID, "")
}

func handleGetExecution(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.GetExecutionRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, true); err != nil {
		return nil, err
	}
	if err := h.executionAccess(ctx, req.Scope.SessionID); err != nil {
		return nil, err
	}
	obs, err := h.engine.ObserveRun(ctx, h.supervisor, req.Scope.SessionID)
	if err != nil {
		return nil, err
	}
	v := hostapi.RunView{
		SessionID:       req.Scope.SessionID,
		Status:          hostapi.SessionStatus(obs.Status),
		RunID:           obs.RunID,
		ActiveHere:      obs.ActiveHere,
		Owner:           obs.Owner,
		CancelRequested: obs.CancelRequested,
		StartedAt:       obs.StartedAt,
	}
	if obs.Epoch > 0 {
		v.SessionEpoch = strconv.FormatInt(obs.Epoch, 10)
	}
	v.ResourceRevision = RunResourceRevision(v)
	return v, nil
}

// ---- jobs ----

func jobView(j runtime.JobInfo) hostapi.JobView {
	return hostapi.JobView{
		JobID: j.ID, SessionID: j.SessionID, RunID: j.RunID, Source: j.Source, State: hostapi.JobState(j.State),
		Command: j.Command, ExitCode: j.ExitCode, CreatedAt: j.CreatedAt, StartedAt: j.StartedAt, FinishedAt: j.FinishedAt,
		StdoutBytes: j.StdoutBytes, StderrBytes: j.StderrBytes, OutputTruncated: j.OutputTruncated,
	}
}

func handleListJobs(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.ListJobsRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, false); err != nil {
		return nil, err
	}
	q := runtime.JobQuery{SessionID: req.Scope.SessionID, Limit: hostapi.ClampLimit(req.Limit, 50)}
	for _, s := range req.States {
		if !s.Known() {
			return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "states names an unknown job state")
		}
		q.States = append(q.States, string(s))
	}
	items, err := h.engine.Jobs(ctx, q)
	if err != nil {
		return nil, err
	}
	page := hostapi.JobPage{Jobs: make([]hostapi.JobView, 0, len(items))}
	for _, j := range items {
		page.Jobs = append(page.Jobs, jobView(j))
	}
	return page, nil
}

// job reads a job and checks it belongs to the request's session, when one is named.
func (h *callEnv) job(ctx context.Context, raw json.RawMessage) (hostapi.JobRequest, runtime.JobInfo, error) {
	var req hostapi.JobRequest
	if err := decode(raw, &req); err != nil {
		return req, runtime.JobInfo{}, err
	}
	if err := h.scope(req.Scope, false); err != nil {
		return req, runtime.JobInfo{}, err
	}
	if req.JobID == "" {
		return req, runtime.JobInfo{}, hostapi.NewError(hostapi.CodeInvalidArgument, "jobId is required")
	}
	j, err := h.engine.Job(ctx, req.JobID)
	if err != nil {
		return req, runtime.JobInfo{}, err
	}
	if req.Scope.SessionID != "" && j.SessionID != req.Scope.SessionID {
		return req, runtime.JobInfo{}, hostapi.NewError(hostapi.CodeNotFound, "")
	}
	return req, j, nil
}

func handleGetJob(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	_, j, err := h.job(ctx, raw)
	if err != nil {
		return nil, err
	}
	return jobView(j), nil
}

func handleJobOutput(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	req, _, err := h.job(ctx, raw)
	if err != nil {
		return nil, err
	}
	out, err := h.engine.JobOutput(ctx, req.JobID)
	if err != nil {
		return nil, err
	}
	stream := func(s runtime.JobStream) hostapi.JobStream {
		return hostapi.JobStream{Head: s.Head, Tail: s.Tail, Total: s.Total, Truncated: s.Truncated, Omitted: s.Omitted}
	}
	return hostapi.JobOutputView{JobID: out.JobID, State: hostapi.JobState(out.State), Stdout: stream(out.Stdout), Stderr: stream(out.Stderr)}, nil
}

func handleCancelJob(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	req, _, err := h.job(ctx, raw)
	if err != nil {
		return nil, err
	}
	guard, err := h.mutationGuard(ctx, hostapi.CapJobsCancel, req.Scope, false)
	if err != nil {
		return nil, err
	}
	h.markEffectInProgress()
	j, err := h.engine.CancelHostJob(ctx, req.JobID, guard)
	if err != nil {
		return nil, err
	}
	h.markEffectCommitted(j.SessionID, "")
	if err := h.checkPostEffectHook(hostapi.MethodCancelJob); err != nil {
		return nil, err
	}
	return jobView(j), nil
}

// ---- task state ----

func handleTaskState(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.TaskStateRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, true); err != nil {
		return nil, err
	}
	ts, err := h.engine.HostLegacyTaskState(ctx, req.Scope.SessionID)
	if err != nil {
		return nil, err
	}
	if ts.Unavailable {
		return nil, hostapi.NewError(hostapi.CodePayloadTooLarge, "raw task state exceeds the Host API read bound; use task.view")
	}
	state, err := json.Marshal(ts.State)
	if err != nil {
		return nil, err
	}
	v := hostapi.TaskStateView{
		SessionID: ts.SessionID, Revision: "tv" + strconv.FormatInt(ts.Version, 10), PendingEdits: ts.PendingEdits,
		State: state, Obligations: ts.Obligations, ReadyForReview: ts.ReadyForReview, EvidenceError: ts.EvidenceError != "", NotificationsTruncated: ts.NotificationsTruncated,
	}
	if v.Obligations == nil {
		v.Obligations = []string{}
	}
	if len(ts.Notifications) > 0 {
		if v.Notifications, err = json.Marshal(ts.Notifications); err != nil {
			return nil, err
		}
	}
	v.ResourceRevision, err = legacyTaskViewRevision(v)
	if err != nil {
		return nil, err
	}
	return v, nil
}

// ---- tools, files, checks, plugins, subagents ----

func handleToolCapabilities(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.ToolCapabilitiesRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, false); err != nil {
		return nil, err
	}
	caps, err := h.engine.Capabilities(ctx, runtime.CapabilityQuery{SessionID: req.Scope.SessionID, Capability: req.Capability})
	if err != nil {
		return nil, err
	}
	out := hostapi.ToolCapabilityList{Tools: make([]hostapi.ToolCapabilityView, 0, len(caps))}
	for _, c := range caps {
		out.Tools = append(out.Tools, hostapi.ToolCapabilityView{
			ToolID: c.ToolID, DisplayName: c.DisplayName, Source: c.Source, Provider: c.Provider, Capability: c.Capability,
			Permission: c.Permission, Supported: true, Available: c.Availability.State == runtime.AvailabilityAvailable,
			Permitted: c.Enabled, AvailabilityState: c.Availability.State, DisabledReason: c.DisabledReason,
		})
	}
	return out, nil
}

func handleReadFile(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.ReadFileRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, false); err != nil {
		return nil, err
	}
	if req.Path == "" {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "path is required")
	}
	var f runtime.WorkspaceFile
	var err error
	if req.Scope.SessionID != "" {
		f, err = h.engine.SessionReadWorkspaceFile(ctx, req.Scope.SessionID, req.Path)
	} else {
		f, err = h.engine.ReadWorkspaceFile(ctx, req.Path)
	}
	if err != nil {
		return nil, err
	}
	return hostapi.FileView{Path: f.Path, Revision: f.Revision, Size: f.Size, Binary: f.Binary, Content: f.Content, BOM: f.BOM, EOL: f.EOL}, nil
}

func approvalView(r *runtime.ApprovalRecord) *hostapi.ApprovalView {
	if r == nil {
		return nil
	}
	return &hostapi.ApprovalView{
		Kind: r.Kind, CheckID: r.CheckID, SetDigest: r.SetDigest, Epoch: r.Epoch, ApprovedBy: r.ApprovedBy,
		Actor: r.Actor, DecisionRef: r.DecisionRef, State: r.State, CreatedAt: r.CreatedAt,
	}
}

func checkApprovalView(s runtime.CheckApprovalState) hostapi.CheckApprovalView {
	v := hostapi.CheckApprovalView{SetDigest: s.SetDigest, Approved: s.Approved, Epoch: s.Epoch, ApprovalRevision: s.ApprovalRevision,
		Checks: make([]hostapi.CheckItem, 0, len(s.Checks)), Previous: approvalView(s.Previous)}
	for _, c := range s.Checks {
		v.Checks = append(v.Checks, hostapi.CheckItem{
			ID: c.Spec.ID, Kind: c.Spec.Kind, Command: c.Spec.Command, Required: c.Spec.Required, Source: c.Spec.Source,
			Files: c.Spec.Files, SpecDigest: c.SpecDigest, Approved: c.Approved, Change: c.Change,
		})
	}
	for i := range s.Removed {
		v.Removed = append(v.Removed, *approvalView(&s.Removed[i]))
	}
	return v
}

func handleCheckApproval(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.CheckApprovalRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, false); err != nil {
		return nil, err
	}
	s, err := h.engine.CheckApprovalState(ctx)
	if err != nil {
		return nil, err
	}
	return checkApprovalView(s), nil
}

// handleApproveChecks records an approval by the user through this host. The approver kind is "user"
// and the actor is the configured principal: a request cannot name either (strict decoding refuses
// approvedBy/actor fields), and Core re-checks the set digest against the configuration now.
func handleApproveChecks(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.ApproveChecksRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, false); err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.SetDigest) == "" {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "setDigest is required")
	}
	prepared, err := h.engine.PrepareLegacyCheckSetApproval(ctx, runtime.ApproveChecksRequest{
		SetDigest: req.SetDigest, ApprovedBy: session.ApprovedByUser, Actor: h.cc.Principal.Name, DecisionRef: req.DecisionRef,
	})
	if err != nil {
		return nil, approvalFailure(err)
	}
	guard, err := h.mutationGuard(ctx, hostapi.CapChecksApprove, req.Scope, false)
	if err != nil {
		return nil, err
	}
	if err := guard(ctx, func() error {
		h.markEffectInProgress()
		_, commitErr := prepared.Commit(ctx)
		return commitErr
	}); err != nil {
		return nil, approvalFailure(err)
	}
	h.markEffectCommitted("", "")
	if err := h.checkPostEffectHook(hostapi.MethodApproveChecks); err != nil {
		return nil, err
	}
	s, err := h.engine.CheckApprovalState(ctx)
	if err != nil {
		return nil, err
	}
	return checkApprovalView(s), nil
}

func handlePlugins(_ context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.PluginsRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, false); err != nil {
		return nil, err
	}
	cat := h.engine.Plugins()
	v := hostapi.PluginCatalogView{PluginAPIVersion: cat.APIVersion, StateReadable: cat.StateError == "", Plugins: make([]hostapi.PluginView, 0, len(cat.Plugins))}
	for _, p := range cat.Plugins {
		caps := p.Manifest.Capabilities
		if caps == nil {
			caps = []string{}
		}
		v.Plugins = append(v.Plugins, hostapi.PluginView{
			ID: p.Manifest.ID, Name: p.Manifest.Name, Version: p.Manifest.Version, Description: p.Manifest.Description,
			Icon: p.Manifest.Icon, APIVersion: p.Manifest.APIVersion, Capabilities: caps, Builtin: p.Builtin,
			Enabled: p.Enabled, State: string(p.State), Failures: p.Failures,
		})
	}
	return v, nil
}

func subagentNodes(nodes []runtime.SubagentNode) []hostapi.SubagentNodeView {
	if len(nodes) == 0 {
		return nil
	}
	out := make([]hostapi.SubagentNodeView, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, hostapi.SubagentNodeView{
			SessionID: n.SessionID, ParentSessionID: n.ParentSessionID, Kind: n.Kind, AgentID: n.Agent, Goal: n.Goal,
			Status: hostapi.SessionStatus(n.Status), Final: n.Final, Withdrawn: n.Withdrawn, Verification: n.Verification,
			Completion: n.Completion, Active: n.Active, ModelRef: n.ModelRef, RunID: n.RunID, CreatedAt: n.CreatedAt,
			UpdatedAt: n.UpdatedAt, Children: subagentNodes(n.Children),
		})
	}
	return out
}

func handleSubagentTree(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.SubagentTreeRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, true); err != nil {
		return nil, err
	}
	nodes, err := h.supervisor.SubagentTree(ctx, req.Scope.SessionID)
	if err != nil {
		return nil, err
	}
	tree := hostapi.SubagentTree{Nodes: subagentNodes(nodes)}
	if tree.Nodes == nil {
		tree.Nodes = []hostapi.SubagentNodeView{}
	}
	return tree, nil
}
