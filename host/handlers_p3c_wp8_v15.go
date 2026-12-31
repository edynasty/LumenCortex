package host

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/skills"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
)

// wp8Request is a method-specific typed body. Scope is checked independently
// from field validation; neither phase can read a workspace or an Engine.
type wp8Request interface {
	Validate() error
}

type wp8Route struct {
	newRequest func() wp8Request
	handle     handler
}

var wp8Routes = map[string]wp8Route{
	hostapi.MethodWP8SubagentsTreeDetail:    {func() wp8Request { return &hostapi.WP8SubagentsTreeDetailRequest{} }, handleWP8SubagentsTreeDetail},
	hostapi.MethodWP8PluginsCatalogInspect:  {func() wp8Request { return &hostapi.WP8PluginsCatalogInspectRequest{} }, handleWP8PluginsCatalogInspect},
	hostapi.MethodWP8ReadScoped:             {func() wp8Request { return &hostapi.WP8ReadScopedRequest{} }, handleWP8ReadScoped},
	hostapi.MethodWP8ChecksSessionDetail:    {func() wp8Request { return &hostapi.WP8ChecksSessionDetailRequest{} }, handleWP8ChecksSessionDetail},
	hostapi.MethodWP8TaskContextView:        {func() wp8Request { return &hostapi.WP8TaskContextViewRequest{} }, handleWP8TaskContextView},
	hostapi.MethodWP8EventsHistorySearch:    {func() wp8Request { return &hostapi.WP8EventsHistorySearchRequest{} }, handleWP8EventsHistorySearch},
	hostapi.MethodWP8WorkspaceStorageHealth: {func() wp8Request { return &hostapi.WP8WorkspaceStorageHealthRequest{} }, handleWP8WorkspaceStorageHealth},
	hostapi.MethodWP8HubView:                {func() wp8Request { return &hostapi.WP8HubViewRequest{} }, handleWP8HubView},
	hostapi.MethodWP8HubMessages:            {func() wp8Request { return &hostapi.WP8HubMessagesRequest{} }, handleWP8HubMessages},
	hostapi.MethodWP8FilesInventory:         {func() wp8Request { return &hostapi.WP8FilesInventoryRequest{} }, handleWP8FilesInventory},
	hostapi.MethodWP8FilesRevision:          {func() wp8Request { return &hostapi.WP8FilesRevisionRequest{} }, handleWP8FilesRevision},
	hostapi.MethodWP8FilesEditDiff:          {func() wp8Request { return &hostapi.WP8FilesEditDiffRequest{} }, handleWP8FilesEditDiff},
	hostapi.MethodWP8GitStatus:              {func() wp8Request { return &hostapi.WP8GitStatusRequest{} }, handleWP8GitStatus},
	hostapi.MethodGitHistory:                {func() wp8Request { return &hostapi.GitHistoryRequest{} }, handleGitHistory},
	hostapi.MethodGitCommitDetail:           {func() wp8Request { return &hostapi.GitCommitDetailRequest{} }, handleGitCommitDetail},
	hostapi.MethodWP8GitPatch:               {func() wp8Request { return &hostapi.WP8GitPatchRequest{} }, handleWP8GitPatch},
	hostapi.MethodWP8WorktreesInspect:       {func() wp8Request { return &hostapi.WP8WorktreesInspectRequest{} }, handleWP8WorktreesInspect},
	hostapi.MethodWP8SkillsList:             {func() wp8Request { return &hostapi.WP8SkillsListRequest{} }, handleWP8SkillsList},
	hostapi.MethodWP8SkillsContent:          {func() wp8Request { return &hostapi.WP8SkillsContentRequest{} }, handleWP8SkillsContent},
}

func IsWP8Method(method string) bool {
	_, ok := wp8Routes[method]
	return ok
}

type wp8PreflightKey struct{}

type wp8Preflight struct {
	method     string
	gate       *GrantGate
	generation uint64
	request    wp8Request
	required   []string
	scope      hostapi.Scope
}

// PreflightWP8Read implements the same front-door order for public Embedded and
// daemon IPC. The daemon runs it before resolution; the facade verifies it
// again before ordinary admission and rejects a changed authorization basis.
// It never opens a workspace or acquires authority to publish a result.
func PreflightWP8Read(ctx context.Context, minor int, gate *GrantGate, method string, raw json.RawMessage, meta *hostapi.IPCCommandMeta, transport string) (context.Context, error) {
	route, ok := wp8Routes[method]
	m, known := hostapi.LookupMethod(method)
	if !ok || !known || !hostapi.MethodAvailableAt(m, minor) {
		return ctx, hostapi.NewError(hostapi.CodeNotSupported, "method unavailable at negotiated Host API version")
	}
	req := route.newRequest()
	if err := decode(raw, req); err != nil {
		return ctx, err
	}
	if err := req.Validate(); err != nil {
		return ctx, err
	}
	if meta != nil && (meta.CommandID != "" || meta.CommandNamespace != "") {
		return ctx, wp8BadRequest()
	}
	var envelope struct {
		Scope hostapi.Scope `json:"scope"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return ctx, wp8BadRequest()
	}
	var operation string
	if in, ok := req.(*hostapi.WP8FilesInventoryRequest); ok {
		operation = in.Operation
	}
	required, err := canonicalCommandRequiredCaps(meta)
	if err != nil {
		return ctx, err
	}
	supported := hostapi.SupportedCapabilities()
	for _, name := range required {
		if (minor < 5 && name == hostapi.CapRecoveryChild) ||
			!slices.Contains(supported, name) ||
			!capabilityAvailableAt(name, minor) ||
			(transport == hostapi.TransportDaemon && hostapi.EmbeddedOnlyAt(name, minor)) ||
			(transport != hostapi.TransportDaemon && hostapi.IsDaemonOnlyCapability(name)) {
			return ctx, hostapi.NewError(hostapi.CodeNotSupported, "required capabilities are not supported")
		}
	}
	extra := hostapi.WP8BaseCapabilities(method, envelope.Scope, operation)
	required = append(required, extra...)
	// Compound capabilities carry their base grant: a confirm or refusal modifier never
	// stands without the operation it modifies.
	if slices.Contains(required, hostapi.CapSessionDeleteConfirm) {
		required = append(required, hostapi.CapSessionsDelete)
	}
	if slices.Contains(required, hostapi.CapStartRefusals) {
		required = append(required, hostapi.CapExecutionIntent)
	}
	slices.Sort(required)
	required = slices.Compact(required)
	if gate == nil {
		return ctx, hostapi.NewError(hostapi.CodeNotAuthenticated, "")
	}
	generation, err := gate.Capture(m.Capability)
	if err != nil {
		return ctx, err
	}
	if previous, ok := ctx.Value(wp8PreflightKey{}).(*wp8Preflight); ok &&
		(previous.gate != gate || previous.method != method || previous.generation != generation) {
		return ctx, hostapi.NewError(hostapi.CodePermissionDenied, "authorization changed")
	}
	release, err := gate.HoldGeneration(ctx, m.Capability, generation, required...)
	if err != nil {
		return ctx, wp8MapHoldError(err)
	}
	defer release()
	if !wp8ScopeAllowed(method, req, envelope.Scope) {
		return ctx, wp8BadRequest()
	}
	return context.WithValue(ctx, wp8PreflightKey{}, &wp8Preflight{
		method: method, gate: gate, generation: generation, request: req,
		required: required, scope: envelope.Scope,
	}), nil
}

// wp8BoundedProjection is the shared atomic-projection bound for WP8 handlers that must
// succeed or fail as one page.
func wp8BoundedProjection(v any) (any, error) {
	return p3Bounded(v, hostapi.MaxProjectionPageBytes)
}

func wp8BadRequest() error {
	return hostapi.NewError(hostapi.CodeInvalidArgument, "invalid read parameters")
}

// wp8MapHoldError maps context cancellation inside a grant hold to the wire's typed
// cancellation codes instead of an opaque internal error.
func wp8MapHoldError(err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return hostapi.NewError(hostapi.CodeCancelled, "")
	case errors.Is(err, context.DeadlineExceeded):
		return hostapi.NewError(hostapi.CodeDeadlineExceeded, "")
	}
	return err
}

func wp8ScopeAllowed(method string, req wp8Request, scope hostapi.Scope) bool {
	if !p3ID.MatchString(scope.WorkspaceID) ||
		(scope.SessionID != "" && !p3ID.MatchString(scope.SessionID)) {
		return false
	}
	switch method {
	case hostapi.MethodWP8PluginsCatalogInspect, hostapi.MethodWP8WorkspaceStorageHealth, hostapi.MethodWP8FilesRevision, hostapi.MethodWP8FilesEditDiff, hostapi.MethodWP8SkillsList, hostapi.MethodWP8SkillsContent:
		return scope.SessionID == ""
	case hostapi.MethodWP8SubagentsTreeDetail, hostapi.MethodWP8ReadScoped, hostapi.MethodWP8ChecksSessionDetail, hostapi.MethodWP8TaskContextView, hostapi.MethodWP8EventsHistorySearch, hostapi.MethodWP8HubView, hostapi.MethodWP8HubMessages:
		return scope.SessionID != ""
	case hostapi.MethodWP8WorktreesInspect:
		return (req.(*hostapi.WP8WorktreesInspectRequest).Kind == "conflicts") == (scope.SessionID == "")
	default:
		return true
	}
}

func (h *callEnv) admitWP8(ctx context.Context, method hostapi.Method, grant uint64, _ []string) error {
	a, ok := ctx.Value(wp8PreflightKey{}).(*wp8Preflight)
	if !ok || a.gate != h.cc.Gate || a.method != method.Name || a.generation != grant {
		return hostapi.NewError(hostapi.CodePermissionDenied, "authorization changed")
	}
	release, err := h.holdGrantGeneration(ctx, method.Capability, grant, a.required...)
	if err != nil {
		return wp8MapHoldError(err)
	}
	defer release()
	if a.scope.WorkspaceID != h.workspaceID {
		return hostapi.NewError(hostapi.CodeNotFound, "workspace not available")
	}
	h.p3 = &p3Call{
		method: method, scope: a.scope, generation: grant, required: slices.Clone(a.required),
		request: a.request, incarnation: h.engine.StateInfo().DBIncarnation,
	}
	return h.recheckP3(ctx)
}

func wp8FileReason(reason string) error {
	return hostapi.NewError(hostapi.CodePreconditionFailed, "").WithDetails(map[string]string{"reason": reason})
}
func wp8FileError(h *callEnv, err error) error {
	var missing *runtime.WorktreeMissingError
	switch {
	case errors.As(err, &missing):
		return wp8FileReason("worktree_missing")
	case errors.Is(err, runtime.ErrWP8CheckoutNotReady):
		return wp8FileReason("worktree_not_ready")
	case errors.Is(err, runtime.ErrWP8CheckoutUnavailable):
		return wp8FileReason("worktree_unavailable")
	case runtime.WP8UnknownRevision(err):
		return wp8FileReason("unknown_rev")
	case errors.Is(err, runtime.ErrGitDiffPairForbiddenPath):
		return hostapi.NewError(hostapi.CodeNotSupported, "")
	}
	return h.p3Error(err)
}

func wp8FileCheckout(ctx context.Context, h *callEnv) (runtime.WP8Checkout, error) {
	return wp8PinCheckout(ctx, h, h.p3.scope.SessionID)
}

// wp8PinCheckout opens the session's checkout and pins its identity into the publication
// revalidation chain: any swap of the underlying checkout before the answer is published
// refuses the response.
func wp8PinCheckout(ctx context.Context, h *callEnv, sid string) (runtime.WP8Checkout, error) {
	c, err := h.engine.WP8OpenCheckout(ctx, sid)
	if err != nil {
		return c, wp8FileError(h, err)
	}
	prior := h.p3.revalidate
	h.p3.revalidate = func(ctx context.Context) error {
		if prior != nil {
			if err := prior(ctx); err != nil {
				return err
			}
		}
		next, err := h.engine.WP8OpenCheckout(ctx, sid)
		if err != nil {
			return wp8FileError(h, err)
		}
		if next.Identity() != c.Identity() {
			return wp8FileReason("worktree_unavailable")
		}
		return nil
	}
	return c, nil
}

func handleWP8ReadScoped(ctx context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	a := h.p3.request.(*hostapi.WP8ReadScopedRequest)
	c, err := wp8FileCheckout(ctx, h)
	if err != nil {
		return nil, err
	}
	f, err := h.engine.WP8ReadScoped(ctx, c, a.Path)
	if err != nil {
		return nil, wp8FileError(h, err)
	}
	var out hostapi.WP8ReadScopedResponse
	out.CheckoutRef = p3Key(h.p3ScopeKey(), c.Identity())
	if err := p3Copy(f, &out.File); err != nil {
		return nil, err
	}
	return out, nil
}

type wp8FilePosition struct {
	Offset int
	Cut    string
}

func wp8FilePage[T any](h *callEnv, rows []T, source string, criteria []string, cursor string, limit int, snapshot ...string) ([]T, string, error) {
	if limit == 0 {
		limit = 50
	}
	b, err := json.Marshal(rows)
	if err != nil {
		return nil, "", hostapi.NewError(hostapi.CodeInternal, "")
	}
	ad := []byte(p3Key(append([]string{h.p3ScopeKey(), h.p3.method.Name, source, strconv.Itoa(limit)}, criteria...)...))
	cut := p3Key(append([]string{"wp8.file.page.v1", string(b)}, snapshot...)...)
	cipher, err := h.p3Cipher()
	if err != nil {
		return nil, "", hostapi.NewError(hostapi.CodeInternal, "")
	}
	offset := 0
	if cursor != "" {
		enc, err := base64.RawURLEncoding.Strict().DecodeString(cursor)
		n := cipher.NonceSize()
		if err != nil || len(enc) <= n {
			return nil, "", hostapi.NewError(hostapi.CodeCursorScopeMismatch, "")
		}
		raw, err := cipher.Open(nil, enc[:n], enc[n:], ad)
		var p wp8FilePosition
		if err != nil || json.Unmarshal(raw, &p) != nil {
			return nil, "", hostapi.NewError(hostapi.CodeCursorScopeMismatch, "")
		}
		if p.Cut != cut || p.Offset < 1 || p.Offset >= len(rows) {
			return nil, "", hostapi.NewError(hostapi.CodeCursorExpired, "")
		}
		offset = p.Offset
	}
	end := min(len(rows), offset+limit)
	for end > offset {
		encoded, err := json.Marshal(rows[offset:end])
		if err != nil {
			return nil, "", hostapi.NewError(hostapi.CodeInternal, "")
		}
		if len(encoded) <= 510<<10 {
			break
		}
		end--
	}
	if end == offset && end < len(rows) {
		return nil, "", hostapi.NewError(hostapi.CodePayloadTooLarge, "")
	}
	if end == len(rows) {
		return rows[offset:end], "", nil
	}
	nonce := make([]byte, cipher.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, "", hostapi.NewError(hostapi.CodeInternal, "")
	}
	plain, _ := json.Marshal(wp8FilePosition{Offset: end, Cut: cut})
	return rows[offset:end], base64.RawURLEncoding.EncodeToString(cipher.Seal(nonce, nonce, plain, ad)), nil
}
func handleWP8FilesInventory(ctx context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	a := h.p3.request.(*hostapi.WP8FilesInventoryRequest)
	c, err := wp8FileCheckout(ctx, h)
	if err != nil {
		return nil, err
	}
	rows, reason, engine, err := c.Inventory(ctx, a.Operation, a.Path, a.Query)
	if err != nil {
		return nil, wp8FileError(h, err)
	}
	listed := make([]hostapi.WP8InventoryItem, 0, len(rows))
	for _, row := range rows {
		listed = append(listed, hostapi.WP8InventoryItem{Path: row.Path, Name: row.Name, Kind: row.Kind, Size: row.Size, Line: row.Line, Column: row.Column, Text: row.Text})
	}
	items, next, err := wp8FilePage(h, listed, c.Identity(), []string{a.Operation, a.Path, a.Query}, a.Cursor, a.Limit, reason, engine)
	if err != nil {
		return nil, err
	}
	return p3Bounded(hostapi.WP8FilesInventoryResponse{CheckoutRef: p3Key(h.p3ScopeKey(), c.Identity()), Items: items, HasMore: next != "", Next: next, IncompleteReason: reason, Engine: engine}, 512<<10)
}
func handleWP8FilesRevision(ctx context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	a := h.p3.request.(*hostapi.WP8FilesRevisionRequest)
	c, err := wp8FileCheckout(ctx, h)
	if err != nil {
		return nil, err
	}
	path, err := c.Authorize(a.Path, true)
	if err != nil {
		return nil, wp8FileError(h, err)
	}
	rev, err := c.WP8Revision(ctx, path)
	if err != nil {
		return nil, wp8FileError(h, err)
	}
	return hostapi.WP8FilesRevisionResponse{Path: path, Exists: rev != "", Revision: rev}, nil
}
func handleWP8FilesEditDiff(ctx context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	a := h.p3.request.(*hostapi.WP8FilesEditDiffRequest)
	path := a.Path
	c, err := wp8FileCheckout(ctx, h)
	if err != nil {
		return nil, err
	}
	path, err = c.Authorize(path, true)
	if err != nil {
		return nil, wp8FileError(h, err)
	}
	after, patch, err := c.WP8EditDiff(ctx, h.engine, path, a.BeforeRev, a.AfterRev)
	if err != nil {
		return nil, wp8FileError(h, err)
	}
	if !utf8.ValidString(patch) || strings.IndexByte(patch, 0) >= 0 {
		return nil, hostapi.NewError(hostapi.CodeNotSupported, "")
	}
	return p3Bounded(hostapi.WP8FilesEditDiffResponse{Path: path, BeforeRev: a.BeforeRev, AfterRev: after, Patch: patch, Bytes: len(patch)}, 512<<10)
}

// A Git byte cap alone does not bound JSON escaping. Keep complete rows
// and explicitly signal a shorter projection rather than failing the read.
func boundedGitProjection[T any](v any, rows *[]T, truncated *bool) (any, error) {
	for {
		out, err := wp8BoundedProjection(v)
		if hostapi.CodeOf(err) != hostapi.CodePayloadTooLarge || len(*rows) == 0 {
			return out, err
		}
		*rows = (*rows)[:len(*rows)/2]
		*truncated = true
	}
}

func gitHistoryError(err error) error {
	switch {
	case errors.Is(err, runtime.ErrNotGitRepository):
		return wp8FileReason("not_git_repository")
	case errors.Is(err, runtime.ErrGitDiffPairForbiddenPath):
		return hostapi.NewError(hostapi.CodeNotSupported, "")
	case errors.Is(err, runtime.ErrGitRevisionUnavailable):
		return hostapi.NewError(hostapi.CodeNotFound, "")
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return wp8MapHoldError(err)
	default:
		// Never expose Git diagnostics, credentialed URLs or local paths.
		return hostapi.NewError(hostapi.CodePreconditionFailed, "Git history unavailable")
	}
}

func handleGitHistory(ctx context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	a := h.p3.request.(*hostapi.GitHistoryRequest)
	c, err := wp8FileCheckout(ctx, h)
	if err != nil {
		return nil, err
	}
	history, err := c.GitHistory(ctx, a.Ref, a.Limit)
	if err != nil {
		return nil, gitHistoryError(err)
	}
	v := hostapi.GitHistory{Branches: make([]hostapi.GitBranch, len(history.Branches)), Commits: make([]hostapi.GitCommitSummary, len(history.Commits)), Truncated: history.Truncated}
	for i, b := range history.Branches {
		v.Branches[i] = hostapi.GitBranch{Name: b.Name, Hash: b.Hash, Remote: b.Remote, Current: b.Current}
	}
	for i, row := range history.Commits {
		v.Commits[i] = hostapi.GitCommitSummary{Hash: row.Hash, Parents: row.Parents, Subject: v17Sanitize(row.Subject), Author: v17Sanitize(row.Author), Timestamp: row.Timestamp}
	}
	return boundedGitProjection(&v, &v.Commits, &v.Truncated)
}

func handleGitCommitDetail(ctx context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	a := h.p3.request.(*hostapi.GitCommitDetailRequest)
	c, err := wp8FileCheckout(ctx, h)
	if err != nil {
		return nil, err
	}
	detail, err := c.GitCommitDetail(ctx, a.Hash)
	if err != nil {
		return nil, gitHistoryError(err)
	}
	v := hostapi.GitCommitDetail{Hash: detail.Hash, Body: v17Sanitize(detail.Body), Files: make([]hostapi.GitCommitFile, len(detail.Files)), Truncated: detail.Truncated}
	for i, file := range detail.Files {
		v.Files[i] = hostapi.GitCommitFile{Path: file.Path, Status: file.Status}
	}
	return boundedGitProjection(&v, &v.Files, &v.Truncated)
}

func handleWP8GitStatus(ctx context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	a := h.p3.request.(*hostapi.WP8GitStatusRequest)
	c, err := wp8FileCheckout(ctx, h)
	if err != nil {
		return nil, err
	}
	rows, complete, err := c.Status(ctx)
	if err != nil {
		return nil, wp8FileError(h, err)
	}
	listed := make([]hostapi.WP8StatusItem, 0, len(rows))
	for _, row := range rows {
		listed = append(listed, hostapi.WP8StatusItem{Path: row.Path, Index: row.Index, Worktree: row.Worktree})
	}
	items, next, err := wp8FilePage(h, listed, c.Identity(), nil, a.Cursor, a.Limit, strconv.FormatBool(complete))
	if err != nil {
		return nil, err
	}
	return p3Bounded(hostapi.WP8GitStatusResponse{CheckoutRef: p3Key(h.p3ScopeKey(), c.Identity()), Files: items, HasMore: next != "", Next: next, Complete: complete && next == ""}, 512<<10)
}
func handleWP8GitPatch(ctx context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	a := h.p3.request.(*hostapi.WP8GitPatchRequest)
	c, err := wp8FileCheckout(ctx, h)
	if err != nil {
		return nil, err
	}
	patch, err := c.Patch(ctx, a.Path, a.Staged)
	if err != nil {
		return nil, wp8FileError(h, err)
	}
	v := hostapi.WP8GitPatchResponse{CheckoutRef: p3Key(h.p3ScopeKey(), c.Identity()), Path: a.Path, Staged: a.Staged, Content: patch.Content, Bytes: patch.Bytes, Truncated: patch.Truncated}
	if b, err := json.Marshal(v); err == nil && len(b) > 512<<10 {
		v.Content = ""
		v.Bytes = 0
		v.Truncated = true
	}
	return p3Bounded(v, 512<<10)
}

func wp8WorktreeRuntime(h *callEnv, ctx context.Context, r runtime.SessionRuntime) (hostapi.WP8WorktreeRuntime, bool) {
	v := hostapi.WP8WorktreeRuntime{Kind: r.Kind, Branch: r.Branch, Base: r.Base, Head: r.Head, Owner: r.Owner, Provisioning: r.Provisioning}
	if r.Owner != "" && h.engine.HostSessionAccess(ctx, r.Owner) != nil {
		v.Owner = ""
		v.Branch = ""
		v.Base = ""
		v.Head = ""
		return v, true
	}
	return v, false
}
func wp8GuardPathList(c runtime.WP8Checkout, paths []string) ([]string, bool) {
	kept := make([]string, 0, len(paths))
	cut := false
	for _, p := range paths {
		if _, err := c.Authorize(p, true); err != nil {
			cut = true
			continue
		}
		kept = append(kept, p)
	}
	return kept, cut
}

func wp8PinVisibleOwner(h *callEnv, id string) {
	if id == "" {
		return
	}
	prior := h.p3.revalidate
	h.p3.revalidate = func(ctx context.Context) error {
		if prior != nil {
			if err := prior(ctx); err != nil {
				return err
			}
		}
		if h.engine.HostSessionAccess(ctx, id) != nil {
			return p3Hidden()
		}
		return nil
	}
}

func handleWP8WorktreesInspect(ctx context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	a := h.p3.request.(*hostapi.WP8WorktreesInspectRequest)
	sid := h.p3.scope.SessionID
	out := hostapi.WP8WorktreesInspectResponse{Kind: a.Kind}
	switch a.Kind {
	case "runtime":
		r, err := h.engine.WP8RecordedRuntime(ctx, sid)
		if err != nil {
			return nil, wp8FileError(h, err)
		}
		v, cut := wp8WorktreeRuntime(h, ctx, r)
		wp8PinVisibleOwner(h, v.Owner)
		out.Runtime = &v
		out.Incomplete = cut || r.Provisioning
	case "inspection":
		in, err := h.engine.InspectSessionWorktree(ctx, sid)
		if err != nil {
			return nil, wp8FileError(h, err)
		}
		v := hostapi.WP8WorktreeInspection{RuntimeKind: in.RuntimeKind, Role: in.Role, Owner: in.Owner, Branch: in.Branch, CheckoutIdentity: in.CheckoutIdentity, Head: in.Head, TargetHead: in.TargetHead, StatusDigest: in.StatusDigest, TreeWitness: in.TreeWitness, UnappliedCommits: in.UnappliedCommits}
		out.Incomplete = in.Uncertain != "" || in.Unverifiable != "" || in.IgnoredTruncated || in.Role == runtime.WorktreeBorrower
		if in.Owner != "" && h.engine.HostSessionAccess(ctx, in.Owner) != nil {
			v = hostapi.WP8WorktreeInspection{RuntimeKind: in.RuntimeKind, Uncertain: true}
			out.Incomplete = true
		} else if in.RuntimeKind == runtime.RuntimeWorktree {
			if !out.Incomplete {
				v.Exists = &in.Exists
				v.Registered = &in.Registered
				v.BranchExists = &in.BranchExists
			}
			if in.Exists {
				// Any visible existing worktree is pinned, complete or not; a genuinely
				// unavailable checkout fails closed typed rather than skipping the pin.
				c, err := wp8FileCheckout(ctx, h)
				if err != nil {
					return nil, err
				}
				if in.CheckoutIdentity != "" && in.CheckoutIdentity != c.Identity() {
					return nil, wp8FileReason("worktree_unavailable")
				}
				if !out.Incomplete {
					var d, i bool
					v.DirtyFiles, d = wp8GuardPathList(c, in.DirtyFiles)
					v.IgnoredFiles, i = wp8GuardPathList(c, in.IgnoredFiles)
					if d || i {
						out.Incomplete = true
					}
				}
			}
		}
		v.Uncertain = out.Incomplete
		if out.Incomplete {
			// An incomplete inspection never publishes digests: a cut projection with a
			// coherent-looking hash would be mistaken for a complete one.
			v.StatusDigest, v.TreeWitness = "", ""
		}
		wp8PinVisibleOwner(h, v.Owner)
		out.Inspection = &v
	case "plan":
		c, err := wp8FileCheckout(ctx, h)
		if err != nil {
			return nil, err
		}
		// A session without a live worktree binding cannot plan a handoff: refuse typed
		// before touching the repository rather than surfacing an internal error.
		rec, err := h.engine.WP8RecordedRuntime(ctx, sid)
		if err != nil {
			return nil, wp8FileError(h, err)
		}
		if rec.Kind != runtime.RuntimeWorktree || rec.Head == "" {
			return nil, wp8FileReason("worktree_unavailable")
		}
		if err := h.engine.WP8RequireWorktreeRoot(ctx); err != nil {
			return nil, wp8FileError(h, err)
		}
		// Both ends are pinned before planning: the plan's only status observation runs
		// through these exact checkouts, once each.
		target, err := wp8PinCheckout(ctx, h, "")
		if err != nil {
			return nil, err
		}
		plan, cut, err := h.engine.WP8WorktreePlan(ctx, sid, c, target)
		if err != nil {
			return nil, wp8FileError(h, err)
		}
		r, hidden := wp8WorktreeRuntime(h, ctx, plan.Runtime)
		if hidden {
			return nil, p3Hidden()
		}
		wp8PinVisibleOwner(h, r.Owner)
		src, cs := wp8GuardPathList(c, plan.SourceFiles)
		dst, ct := wp8GuardPathList(target, plan.TargetFiles)
		overlap, co := wp8GuardPathList(c, plan.OverlappingFiles)
		overlap, co2 := wp8GuardPathList(target, overlap)
		out.Incomplete = cs || ct || co || co2 || cut
		v := hostapi.WP8WorktreePlan{Runtime: r, TargetBranch: plan.TargetBranch, TargetHead: plan.TargetHead, SourceHead: plan.SourceHead, Commits: plan.Commits, SourceFiles: src, TargetFiles: dst, OverlappingFiles: overlap, CanApply: plan.CanApply && !out.Incomplete}
		if out.Incomplete {
			v.BlockedReason = "incomplete"
		} else {
			v.SourceDirty = &plan.SourceDirty
			v.TargetDirty = &plan.TargetDirty
			if !plan.CanApply {
				v.BlockedReason = "worktree_precondition"
			}
		}
		out.Plan = &v
	case "conflicts":
		if err := h.engine.WP8RequireWorktreeRoot(ctx); err != nil {
			return nil, wp8FileError(h, err)
		}
		// The main checkout is pinned before the raw load so a swap mid-projection is caught.
		checkout, err := wp8FileCheckout(ctx, h)
		if err != nil {
			return nil, err
		}
		raw, err := h.engine.WorktreeConflicts(ctx)
		if err != nil {
			return nil, wp8FileError(h, err)
		}
		list := make([]hostapi.WP8WorktreeConflict, 0, len(raw))
		cache := map[string]runtime.WP8Checkout{"": checkout}
		prior := h.p3.revalidate
		visible := make(map[string]string)
		for _, item := range raw {
			v := hostapi.WP8WorktreeConflict{Path: item.Path, Owners: make([]hostapi.WP8WorktreeOwner, 0, len(item.Owners))}
			for _, o := range item.Owners {
				other, ok := cache[o.SessionID]
				if !ok {
					if h.engine.WP8SessionAccess(ctx, o.SessionID) == nil {
						other, err = h.engine.WP8OpenCheckout(ctx, o.SessionID)
						if err != nil {
							other = runtime.WP8Checkout{}
						}
					}
					cache[o.SessionID] = other
				}
				if other.Identity() == "" && o.SessionID != "" {
					continue
				}
				if _, err := other.Authorize(item.Path, true); err != nil {
					continue
				}
				v.Owners = append(v.Owners, hostapi.WP8WorktreeOwner{SessionID: o.SessionID, Kind: o.Kind, Branch: o.Branch})
			}
			if len(v.Owners) > 1 {
				list = append(list, v)
				for _, o := range v.Owners {
					if o.SessionID != "" {
						visible[o.SessionID] = cache[o.SessionID].Identity()
					}
				}
			}
		}
		h.p3.revalidate = func(ctx context.Context) error {
			if err := prior(ctx); err != nil {
				return err
			}
			for id, recorded := range visible {
				if h.engine.HostSessionAccess(ctx, id) != nil {
					return p3Hidden()
				}
				active, err := h.engine.WP8OpenCheckout(ctx, id)
				if err != nil || active.Identity() != recorded {
					return p3Stale()
				}
			}
			return nil
		}
		// Legacy source skips unavailable rows, and has a capped session scan.
		out.Incomplete = true
		page, next, err := wp8FilePage(h, list, checkout.Identity(), []string{"conflicts"}, a.Cursor, a.Limit)
		if err != nil {
			return nil, err
		}
		out.Conflicts = &page
		out.Next = next
		out.HasMore = next != ""
	}
	return p3Bounded(out, 512<<10)
}

// Header imports for consolidation: context, crypto/rand, encoding/base64,
// encoding/json, path, slices, strconv, strings; hostapi; runtime; protocol.

func wp8SafeRelative(s string) bool {
	if len(s) == 0 || len(s) > 512 || !utf8.ValidString(s) || path.IsAbs(s) || path.Clean(s) != s ||
		s == "." || s == ".." || strings.HasPrefix(s, "../") || strings.ContainsAny(s, ":\\\x00\r\n") {
		return false
	}
	// Protected components are rejected case-insensitively in every segment: a case-folded
	// .git or .lumencortex resolves to the protected directory on case-insensitive filesystems.
	for _, part := range strings.Split(s, "/") {
		if strings.EqualFold(part, ".git") || strings.EqualFold(part, ".lumencortex") {
			return false
		}
	}
	return true
}

func (h *callEnv) wp8OptionalGrant(ctx context.Context, cap string) bool {
	release, err := h.holdGrantGeneration(ctx, h.p3.method.Capability, h.p3.generation, cap)
	if err != nil {
		return false
	}
	release()
	if !slices.Contains(h.p3.required, cap) {
		h.p3.required = append(h.p3.required, cap)
	}
	return true
}
func (h *callEnv) wp8RecheckIDs(ctx context.Context, ids []string) error {
	for _, id := range ids {
		if id != "" {
			if err := h.engine.WP8SessionAccess(ctx, id); err != nil {
				return h.p3Error(err)
			}
		}
	}
	return nil
}
func handleWP8SubagentsTreeDetail(ctx context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	a := h.p3.request.(*hostapi.WP8SubagentsTreeDetailRequest)
	tree, incomplete, err := h.supervisor.WP8SubagentTree(ctx, a.Scope.SessionID)
	if err != nil {
		return nil, h.p3Error(err)
	}
	files := h.wp8OptionalGrant(ctx, hostapi.CapFilesRead)
	ids := []string{}
	var project func([]runtime.SubagentNode) ([]hostapi.WP8ChildNode, error)
	project = func(nodes []runtime.SubagentNode) ([]hostapi.WP8ChildNode, error) {
		out := make([]hostapi.WP8ChildNode, 0, len(nodes))
		for _, n := range nodes {
			v := hostapi.WP8ChildNode{SessionID: n.SessionID, ParentSessionID: n.ParentSessionID, Kind: n.Kind, Withdrawn: n.Withdrawn}
			if n.Withdrawn {
				out = append(out, v)
				continue
			}
			ids = append(ids, n.SessionID)
			status := hostapi.SessionStatus(n.Status)
			role, owner, err := h.engine.WP8SubagentRole(ctx, n.SessionID, n.Runtime)
			if err != nil {
				return nil, h.p3Error(err)
			}
			v.Mode = n.Mode
			v.AgentID, v.Goal, v.Status, v.Active, v.RunID, v.ModelRef = n.Agent, n.Goal, &status, &n.Active, n.RunID, n.ModelRef
			v.CreatedAt, v.UpdatedAt = &n.CreatedAt, &n.UpdatedAt
			v.Verification, v.Completion = n.Verification, n.Completion
			// A borrowed binding publishes its runtime only while its owner is visible: a fenced
			// or missing owner withholds the whole runtime block rather than leaking the
			// worktree identity of a session the caller may not know exists.
			ownerVisible := true
			if owner != "" && owner != n.SessionID {
				if err := h.engine.WP8SessionAccess(ctx, owner); err != nil {
					ownerVisible = false
					incomplete = true
				} else {
					ids = append(ids, owner)
				}
			}
			if ownerVisible {
				v.Runtime = &hostapi.WP8ChildRuntime{Kind: n.Runtime.Kind, Branch: n.Runtime.Branch, Base: n.Runtime.Base, Head: n.Runtime.Head, Role: role, Provisioning: n.Runtime.Provisioning}
			}
			if n.Review != nil {
				// An independent review can include unrestricted strings and private metadata.
				// Export its verified status and timestamp; never pass its raw findings through.
				v.Review = &hostapi.WP8ChildReview{Passed: n.Review.Passed, At: n.Review.At, FindingsOmitted: len(n.Review.Findings) > 0}
				if p3ID.MatchString(n.Review.Source) {
					v.Review.Source = n.Review.Source
				}
			}
			if n.Delivery != nil {
				d := hostapi.WP8Delivery{Status: n.Delivery.Status, RunID: n.Delivery.RunID}
				for _, f := range n.Delivery.Files {
					if files && wp8SafeRelative(f.Path) {
						d.Files = append(d.Files, hostapi.WP8DeliveryFile{Path: f.Path, Change: f.Change})
					} else {
						d.Omitted = true
					}
				}
				for _, p := range n.Delivery.Missing {
					if files && wp8SafeRelative(p) {
						d.Missing = append(d.Missing, p)
					} else {
						d.Omitted = true
					}
				}
				if len(n.Delivery.Issues) > 0 {
					d.IssueClasses = []string{"DELIVERY_ISSUE_RECORDED"}
				}
				v.Delivery = &d
			}
			var usage protocol.Usage
			if string(n.Usage) != "null" && len(n.Usage) > 0 && n.Usage[0] == '{' && json.Unmarshal(n.Usage, &usage) == nil {
				v.Usage = &hostapi.WP8Usage{Requests: usage.Requests, PromptTokens: usage.PromptTokens, CompletionTokens: usage.CompletionTokens, TotalTokens: usage.TotalTokens}
			}
			v.Children, err = project(n.Children)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	}
	out, err := project(tree)
	if err != nil {
		return nil, err
	}
	h.p3.revalidate = func(ctx context.Context) error { return h.wp8RecheckIDs(ctx, ids) }
	return p3Bounded(hostapi.WP8SubagentsTreeDetailResponse{Nodes: out, Incomplete: incomplete}, hostapi.MaxProjectionPageBytes)
}

func wp8CheckResult(r *runtime.CheckResult, checkID string) (*hostapi.WP8CheckResult, error) {
	if r == nil {
		return nil, nil
	}
	if r.Check != checkID {
		return nil, hostapi.NewError(hostapi.CodeInternal, "")
	}
	var a hostapi.WP8CheckResult
	if err := p3Copy(checkResultView(r), &a); err != nil {
		return nil, err
	}
	// WP8 read-only surfaces never publish the raw workspace fingerprint: it encodes the
	// worktree layout. The opaque projection is stable per value, so a caller can still
	// present it back to AcceptCheckResult.
	a.Fingerprint = runtime.OpaqueCheckFingerprint(r.Fingerprint)
	a.ArtifactHashes = make([]string, 0, len(r.Artifacts))
	for _, digest := range r.Artifacts {
		if !p3Digest.MatchString(digest) {
			return nil, hostapi.NewError(hostapi.CodeInternal, "")
		}
		a.ArtifactHashes = append(a.ArtifactHashes, digest)
	}
	return &a, nil
}

func handleWP8ChecksSessionDetail(ctx context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	a := h.p3.request.(*hostapi.WP8ChecksSessionDetailRequest)
	view, trusted, err := h.engine.WP8SessionChecks(ctx, a.Scope.SessionID)
	if err != nil {
		return nil, h.p3Error(err)
	}
	digest, err := p3PageCut(view, strconv.FormatBool(trusted))
	if err != nil {
		return nil, hostapi.NewError(hostapi.CodeInternal, "")
	}
	// A fresh coherent read at publication time must reproduce the same digest; any fingerprint,
	// environment, approval or warning drift refuses the answer instead of mixing two states.
	h.p3.revalidate = func(rctx context.Context) error {
		again, trusted2, err := h.engine.WP8SessionChecks(rctx, a.Scope.SessionID)
		if err != nil {
			return h.p3Error(err)
		}
		cut, err := p3PageCut(again, strconv.FormatBool(trusted2))
		if err != nil || cut != digest {
			return p3Stale()
		}
		return nil
	}
	out := hostapi.WP8ChecksSessionDetailResponse{SessionID: view.SessionID, SetDigest: view.SetDigest, Approved: view.Approved, Epoch: view.Epoch, ApprovalRevision: view.ApprovalRevision,
		Env:    hostapi.WP8CheckEnvironment{Head: view.Env.Head, DirtyHash: view.Env.DirtyHash, IgnoredHash: view.Env.IgnoredHash, Truncated: view.Env.Truncated},
		Checks: []hostapi.WP8CheckView{}, WarningCodes: []string{}}
	// Report actual eligibility: the trust action is a daemon-only mutation, meaningful only
	// while the workspace is untrusted or overrides are pending, and requires the grant.
	pending := false
	for _, w := range view.Warnings {
		if w.Code == "untrusted_override" {
			pending = true
		}
	}
	out.TrustActionAllowed = h.cc.TransportKind == hostapi.TransportDaemon && (!trusted || pending) && h.wp8OptionalGrant(ctx, hostapi.CapConfigTrustWrite)
	for _, w := range view.Warnings {
		if p3ID.MatchString(w.Code) && !slices.Contains(out.WarningCodes, w.Code) {
			out.WarningCodes = append(out.WarningCodes, w.Code)
		}
	}
	for _, c := range view.Checks {
		v := hostapi.WP8CheckView{ID: c.Spec.ID, Kind: c.Spec.Kind, Required: c.Spec.Required, Source: c.Spec.Source, SpecDigest: c.SpecDigest,
			Approved: c.Approved, Satisfied: c.Satisfied, Refused: c.Refused}
		if c.Spec.Command != "" {
			v.CommandSummary = "configured command"
		}
		for _, p := range c.Spec.Files {
			if !wp8SafeRelative(p) {
				return nil, hostapi.NewError(hostapi.CodeUnavailable, "")
			}
			v.Files = append(v.Files, p)
		}
		if c.Acceptance != nil {
			v.Acceptance = &hostapi.AcceptanceTargetView{SpecDigest: c.Acceptance.SpecDigest, ApprovalEpoch: c.Acceptance.ApprovalEpoch, Fingerprint: runtime.OpaqueCheckFingerprint(c.Acceptance.Fingerprint)}
		}
		if v.Deciding, err = wp8CheckResult(c.Deciding, c.Spec.ID); err != nil {
			return nil, err
		}
		if v.Newest, err = wp8CheckResult(c.Newest, c.Spec.ID); err != nil {
			return nil, err
		}
		out.Checks = append(out.Checks, v)
	}
	return wp8BoundedProjection(out)
}

func handleWP8HubView(ctx context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	a := h.p3.request.(*hostapi.WP8HubViewRequest)
	root := a.Scope.SessionID
	jobs := h.wp8OptionalGrant(ctx, hostapi.CapJobsRead)
	ob, err := h.supervisor.WP8HubView(ctx, root, jobs)
	if err != nil {
		return nil, h.p3Error(err)
	}
	out := hostapi.WP8HubViewResponse{Root: root, GeneratedAt: ob.At, Incomplete: ob.Incomplete, Agents: []hostapi.WP8HubAgent{}, Tasks: []hostapi.WP8HubTask{}, LeasesState: "unavailable",
		EventCursor: hostapi.WP8HubCursor{State: "withheld"}}
	if h.wp8OptionalGrant(ctx, hostapi.CapEventsHistory) {
		history, err := h.engine.QueryRuntimeEvents(ctx, runtime.RuntimeEventQuery{SessionID: root, Limit: 1})
		if err != nil {
			if ctx.Err() != nil {
				return nil, h.p3Error(ctx.Err())
			}
			out.EventCursor.State = "unavailable"
			out.Incomplete = true
		} else {
			out.EventCursor = hostapi.WP8HubCursor{State: "available", Cursor: h.encodeCursor(h.cursorBinding("", hostapi.CursorSchemaV11), root, history.HighWatermark)}
		}
	}
	visible := map[string]bool{}
	var ids []string
	for _, n := range ob.Agents {
		if err := h.engine.HostSessionAccess(ctx, n.SessionID); err != nil {
			out.Incomplete = true
			continue
		}
		visible[n.SessionID] = true
		ids = append(ids, n.SessionID)
		v := hostapi.WP8HubAgent{SessionID: n.SessionID, ParentSessionID: n.ParentSessionID, Role: n.Role, RunID: n.RunID, Agent: n.Agent, Model: n.Model,
			State: n.State, Active: n.Live, Boundary: n.Boundary.Event, JobsState: "withheld", DebugState: "withheld", EvalState: "withheld"}
		if n.Live {
			v.Revision = strconv.FormatUint(n.Revision, 10)
		}
		if n.Paused != nil {
			v.PausedAt = &n.Paused.PausedAt
		}
		if n.Spend != nil {
			v.Usage = &hostapi.WP8Usage{Requests: n.Spend.Requests, PromptTokens: n.Spend.PromptTokens, CompletionTokens: n.Spend.CompletionTokens, TotalTokens: n.Spend.TotalTokens}
		}
		if jobs {
			v.JobsState = "unavailable"
			if n.Jobs == nil {
				// Jobs were requested but the source is unavailable: the view is incomplete.
				out.Incomplete = true
			}
			if n.Jobs != nil {
				v.JobsState = "available"
				for _, j := range n.Jobs {
					v.Jobs = append(v.Jobs, hostapi.WP8HubJob{ID: j.ID, RunID: j.RunID, State: j.State})
				}
				if len(n.Jobs) == 20 {
					v.JobsState = "incomplete"
					out.Incomplete = true
				}
			}
		}
		out.Agents = append(out.Agents, v)
	}
	byUnit := map[string]hostapi.WP8Lease{}
	if ob.LeasesAvailable {
		out.LeasesState = "available"
		ls := []hostapi.WP8Lease{}
		for _, l := range ob.Leases {
			if !visible[l.Holder] {
				out.Incomplete = true
				out.LeasesState = "incomplete"
				continue
			}
			v := hostapi.WP8Lease{UnitID: l.UnitID, Holder: l.Holder, LeaseID: l.LeaseID, ExpiresAt: l.ExpiresAt, UpdatedAt: l.UpdatedAt}
			byUnit[l.UnitID] = v
			ls = append(ls, v)
		}
		out.Leases = &ls
	}
	for _, t := range ob.Tasks {
		v := hostapi.WP8HubTask{ID: t.ID, TaskID: t.TaskID, Goal: t.Goal, DependsOn: t.DependsOn, State: t.State, WorkerID: t.WorkerID, Agent: t.Agent, Verification: t.Verification}
		if t.WorkerID != "" && !visible[t.WorkerID] {
			// A withheld task publishes identity and position only: state, goal, staffing and
			// verification all belong to the fenced or invisible worker's side.
			v.WorkerID, v.Goal, v.Agent, v.Verification, v.State = "", "", "", "", ""
			v.Withheld = true
			out.Incomplete = true
		}
		if !v.Withheld {
			if l, ok := byUnit[t.ID]; ok {
				v.Lease = &l
				if v.State == "ready" || v.State == "pending" {
					v.State = "leased"
				}
			}
		}
		out.Tasks = append(out.Tasks, v)
	}
	h.p3.revalidate = func(ctx context.Context) error {
		if err := h.engine.WP8RootAccess(ctx, root); err != nil {
			return h.p3Error(err)
		}
		return h.wp8RecheckIDs(ctx, ids)
	}
	return wp8BoundedProjection(out)
}

func handleWP8HubMessages(ctx context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	a := h.p3.request.(*hostapi.WP8HubMessagesRequest)
	root := a.Scope.SessionID
	limit := a.Limit
	if limit == 0 {
		limit = 50
	}
	cipher, err := h.p3Cipher()
	if err != nil {
		return nil, hostapi.NewError(hostapi.CodeInternal, "")
	}
	ad := []byte(p3Key(h.p3ScopeKey(), h.p3.method.Name, strconv.Itoa(limit)))
	var after int64
	if a.After != "" {
		enc, err := base64.RawURLEncoding.Strict().DecodeString(a.After)
		n := cipher.NonceSize()
		if err != nil || len(enc) <= n {
			return nil, p3Invalid()
		}
		plain, err := cipher.Open(nil, enc[:n], enc[n:], ad)
		if err != nil {
			return nil, hostapi.NewError(hostapi.CodeCursorScopeMismatch, "")
		}
		after, err = strconv.ParseInt(string(plain), 10, 64)
		if err != nil || after <= 0 {
			return nil, p3Invalid()
		}
	}
	read := func(ctx context.Context) (hostapi.WP8HubMessagesResponse, int64, error) {
		o := hostapi.WP8HubMessagesResponse{Root: root, Messages: []hostapi.WP8HubMessage{}}
		if err := h.engine.WP8RootAccess(ctx, root); err != nil {
			return o, 0, h.p3Error(err)
		}
		page, err := h.engine.WorkerMessages(ctx, root, root, after, limit, false)
		if err != nil {
			return o, 0, h.p3Error(err)
		}
		o.HasMore = page.HasMore
		pos := after
		size := 1024
		for _, m := range page.Messages {
			v := hostapi.WP8HubMessage{Seq: m.Seq, SenderID: m.SenderID, RecipientID: m.RecipientID, ID: m.ID, Body: m.Body, CreatedAt: m.CreatedAt, ReceivedAt: m.ReceivedAt,
				Withdrawn: m.Withdrawn, Delivery: m.Delivery, DeliveredSeq: m.DeliveredSeq, DeliveredRun: m.DeliveredRun, DeliveredAt: m.DeliveredAt, AckedAt: m.AckedAt, Attempts: m.Attempts}
			b, err := json.Marshal(v)
			if err != nil {
				return o, 0, hostapi.NewError(hostapi.CodeInternal, "")
			}
			if size+len(b)+1 > hostapi.MaxProjectionPageBytes {
				if pos == after {
					return o, 0, hostapi.NewError(hostapi.CodePayloadTooLarge, "")
				}
				o.HasMore = true
				break
			}
			size += len(b) + 1
			o.Messages = append(o.Messages, v)
			pos = m.Seq
		}
		return o, pos, nil
	}
	out, pos, err := read(ctx)
	if err != nil {
		return nil, err
	}
	hash, err := p3PageCut(out, strconv.FormatInt(pos, 10))
	if err != nil {
		return nil, err
	}
	h.p3.revalidate = func(ctx context.Context) error {
		latest, key, err := read(ctx)
		if err != nil {
			return err
		}
		cut, err := p3PageCut(latest, strconv.FormatInt(key, 10))
		if err != nil {
			return err
		}
		if cut != hash {
			return p3Stale()
		}
		return nil
	}
	if out.HasMore {
		nonce := make([]byte, cipher.NonceSize())
		if _, err := rand.Read(nonce); err != nil {
			return nil, hostapi.NewError(hostapi.CodeInternal, "")
		}
		out.Next = base64.RawURLEncoding.EncodeToString(cipher.Seal(nonce, nonce, []byte(strconv.FormatInt(pos, 10)), ad))
	}
	return wp8BoundedProjection(out)
}

// Draft imports: context, crypto/rand, encoding/base64, encoding/binary, encoding/json,
// errors, strings, hostapi, runtime.

// Fixed-size encrypted positions bind a cursor to one filter and serving principal.
func (h *callEnv) wp8EventPosition(binding string, after string) (uint64, error) {
	if after == "" {
		return 0, nil
	}
	seal, err := h.p3Cipher()
	if err != nil {
		return 0, hostapi.NewError(hostapi.CodeInternal, "")
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(after)
	n := seal.NonceSize()
	if err != nil || len(raw) != n+8+seal.Overhead() {
		return 0, p3Invalid()
	}
	plain, err := seal.Open(nil, raw[:n], raw[n:], []byte(binding))
	if err != nil {
		return 0, hostapi.NewError(hostapi.CodeCursorScopeMismatch, "")
	}
	return binary.BigEndian.Uint64(plain), nil
}
func (h *callEnv) wp8EventCursor(binding string, pos uint64) (string, error) {
	if pos == 0 {
		return "", nil
	}
	seal, err := h.p3Cipher()
	if err != nil {
		return "", hostapi.NewError(hostapi.CodeInternal, "")
	}
	nonce := make([]byte, seal.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", hostapi.NewError(hostapi.CodeInternal, "")
	}
	raw := binary.BigEndian.AppendUint64(nil, pos)
	return base64.RawURLEncoding.EncodeToString(seal.Seal(nonce, nonce, raw, []byte(binding))), nil
}

func wp8LowerASCII(s string) string {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 'A' && c <= 'Z' {
			b := []byte(s)
			for ; i < len(b); i++ {
				if b[i] >= 'A' && b[i] <= 'Z' {
					b[i] += 'a' - 'A'
				}
			}
			return string(b)
		}
	}
	return s
}

func wp8ContainsLowerASCII(haystack, lowerNeedle string) bool {
	return haystack != "" && strings.Contains(wp8LowerASCII(haystack), lowerNeedle)
}

func wp8JSONDataMatches(raw json.RawMessage, lowerNeedle string) bool {
	if len(raw) == 0 {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case string:
			if wp8ContainsLowerASCII(t, lowerNeedle) {
				return true
			}
		case json.Number:
			if wp8ContainsLowerASCII(t.String(), lowerNeedle) {
				return true
			}
		case bool:
			if (t && strings.Contains("true", lowerNeedle)) || (!t && strings.Contains("false", lowerNeedle)) {
				return true
			}
		}
	}
	s := string(raw)
	for _, pair := range [][2]string{{`\u003c`, `<`}, {`\u003C`, `<`}, {`\u003e`, `>`}, {`\u003E`, `>`}, {`\u0026`, `&`}} {
		s = strings.ReplaceAll(s, pair[0], pair[1])
	}
	return wp8ContainsLowerASCII(s, lowerNeedle)
}

// Match only the visible projected values of hostapi.EventEnvelope, before adding opaque
// cursor/revision text and without matching EventEnvelope/pluginapi.Event structural wrapper
// keys or any withheld Data/DataBytes on DataOmitted envelopes. ASCII is folded symmetrically
// on both needle and haystack (matching SQLite lower()), while non-Latin UTF-8 matches literally.
func wp8EventMatches(v hostapi.EventEnvelope, search string) bool {
	if search == "" {
		return false
	}
	needle := wp8LowerASCII(search)
	for _, field := range []string{v.ID, v.Type, v.Reliability, v.SessionID, v.RunID, v.WorkerID, v.TaskID, v.Phase} {
		if wp8ContainsLowerASCII(field, needle) {
			return true
		}
	}
	if !v.At.IsZero() {
		if wp8ContainsLowerASCII(v.At.Format(time.RFC3339Nano), needle) ||
			wp8ContainsLowerASCII(v.At.UTC().Format(time.RFC3339Nano), needle) {
			return true
		}
	}
	if !v.DataOmitted && len(v.Data) > 0 {
		return wp8JSONDataMatches(v.Data, needle)
	}
	return false
}

func handleWP8EventsHistorySearch(ctx context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	a := h.p3.request.(*hostapi.WP8EventsHistorySearchRequest)
	scope := h.p3ScopeKey()
	filter := p3Key(scope, "event-search-filter", a.Type, p3Key("literal", a.Search))
	binding := p3Key(scope, h.p3.method.Name, "event-search-v1", filter)
	after, err := h.wp8EventPosition(binding, a.After)
	if err != nil {
		return nil, err
	}
	limit := a.Limit
	if limit == 0 {
		limit = 50
	}
	out := hostapi.WP8EventsHistorySearchResponse{Events: []hostapi.EventEnvelope{}, CursorSchema: 3, Filter: filter, Instance: h.instanceID}
	const cursorBytes = 64 // Upper bound of the fixed-size opaque position, with JSON quotes.
	var high, pruned, next, lastRaw uint64
	boundary := h.cursorBinding(a.Type, hostapi.CursorSchemaV11)
	reset := func(reason string, pruned uint64) error {
		token, e := h.wp8EventCursor(binding, pruned)
		if e != nil {
			return e
		}
		return hostapi.NewError(hostapi.CodeCursorExpired, "").WithDetails(hostapi.CursorResetDetails{Reason: reason, Filter: filter, Instance: h.instanceID, PrunedThrough: token})
	}
	size := encodedSize(out) + 3*(cursorBytes+32) + 32
	scan := after
	// The durable source retains at most 10,000 events. Fix the first observed cut;
	// never extend a search indefinitely under an active writer.
	for first := true; ; first = false {
		page, err := h.engine.QueryRuntimeEvents(ctx, runtime.RuntimeEventQuery{SessionID: a.Scope.SessionID, Type: a.Type, After: scan, Limit: 200})
		if errors.Is(err, runtime.ErrEventCursorExpired) {
			return nil, reset(hostapi.CursorResetRetention, page.PrunedThrough)
		}
		if err != nil {
			return nil, h.p3Error(err)
		}
		if first {
			high, pruned = page.HighWatermark, page.PrunedThrough
			if after > high {
				return nil, reset(hostapi.CursorResetAhead, pruned)
			}
		} else if page.PrunedThrough != pruned {
			return nil, reset(hostapi.CursorResetRetention, page.PrunedThrough)
		}
		for _, e := range page.Events {
			if e.Cursor > high {
				break
			}
			if omitEvent(h.cc.HostAPIMinor, e.Type) {
				continue
			}
			v := h.envelope(e, boundary)
			if !wp8EventMatches(v, a.Search) {
				continue
			}
			if len(out.Events) == limit {
				out.HasMore = true
				break
			}
			v.Cursor, err = h.wp8EventCursor(binding, e.Cursor)
			if err != nil {
				return nil, err
			}
			n := encodedSize(v) + 1
			if size+n > hostapi.MaxProjectionPageBytes {
				if len(out.Events) == 0 {
					return nil, hostapi.NewError(hostapi.CodePayloadTooLarge, "")
				}
				out.HasMore = true
				break
			}
			size += n
			out.Events = append(out.Events, v)
			next = e.Cursor
			lastRaw = e.Cursor
		}
		if out.HasMore {
			break
		}
		if !page.HasMore || page.Cursor >= high {
			next = high
			break
		}
		if page.Cursor <= scan {
			return nil, hostapi.NewError(hostapi.CodeInternal, "")
		}
		scan = page.Cursor
	}
	if len(out.Events) > 0 && next == lastRaw {
		out.NextCursor = out.Events[len(out.Events)-1].Cursor
	} else {
		out.NextCursor, err = h.wp8EventCursor(binding, next)
		if err != nil {
			return nil, err
		}
	}
	out.HighWatermark, err = h.wp8EventCursor(binding, high)
	if err != nil {
		return nil, err
	}
	out.PrunedThrough, err = h.wp8EventCursor(binding, pruned)
	if err != nil {
		return nil, err
	}
	h.p3.revalidate = func(ctx context.Context) error {
		latest, err := h.engine.QueryRuntimeEvents(ctx, runtime.RuntimeEventQuery{SessionID: a.Scope.SessionID, Type: a.Type, After: high, Limit: 1})
		if errors.Is(err, runtime.ErrEventCursorExpired) {
			return p3Stale()
		}
		if err != nil {
			return h.p3Error(err)
		}
		if latest.PrunedThrough != pruned || latest.HighWatermark < high {
			return p3Stale()
		}
		return nil
	}
	return wp8BoundedProjection(out)
}

// Draft imports in addition to events: strconv.
func wp8ProjectTaskContext(view runtime.HostTaskContextWP8, start, refLimit int) (hostapi.WP8TaskContextViewResponse, int, error) {
	refBudget := hostapi.MaxProjectionPageBytes / 4
	editState := "none"
	if view.PendingEdits > 0 {
		editState = "queued"
		if !view.StateUnavailable && !view.Withdrawn {
			editState = "applied_in_view"
		}
	}
	out := hostapi.WP8TaskContextViewResponse{SessionID: view.SessionID, Revision: "tv" + strconv.FormatInt(view.Version, 10), RevisionBasis: "stored_version", StoredVersion: view.Version, PendingEdits: view.PendingEdits, PendingEditState: editState, Resolution: view.Resolution, ResolutionBy: view.ResolutionBy, Brief: view.Brief, BriefBytes: view.BriefBytes, BriefOmitted: view.BriefOmitted, Obligations: view.Obligations, EvidenceUnavailable: view.EvidenceUnavailable, Withdrawn: view.Withdrawn, StateUnavailable: view.StateUnavailable, Tasks: []hostapi.TaskViewItem{}, Notes: []hostapi.TaskViewNote{}, Notifications: []hostapi.TaskNotificationView{}, NotificationsHasMore: view.NotificationsHasMore}
	// Include the fixed-width revision in the response byte budget: the published revision is
	// a 64-character projection digest, so reserve exactly that.
	out.ResourceRevision = strings.Repeat("0", 64)
	// Keep the summary from starving a paged mark chronicle, even if every summary row is large.
	summaryBudget := hostapi.MaxProjectionPageBytes/4 - encodedSize(out) - 128
	for _, item := range view.Tasks {
		v := hostapi.TaskViewItem{TaskID: item.TaskID, State: item.State, SessionID: item.SessionID, AgentID: item.AgentID, WorkUnitID: item.WorkUnitID, Objective: item.Objective, ObjectiveBytes: item.ObjectiveBytes, ObjectiveOmitted: item.ObjectiveOmitted, ProposedAt: item.ProposedAt, StartedAt: item.StartedAt}
		summaryBudget -= encodedSize(v) + 1
		if summaryBudget < 0 {
			out.TasksTruncated = true
			break
		}
		out.Tasks = append(out.Tasks, v)
	}
	for _, n := range view.Notes {
		v := hostapi.TaskViewNote{ID: n.ID, Text: n.Text, By: n.By, At: n.At, Cites: n.Cites, NeedsReview: n.NeedsReview}
		summaryBudget -= encodedSize(v) + 1
		if summaryBudget < 0 {
			out.NotesTruncated = true
			break
		}
		out.Notes = append(out.Notes, v)
	}

	if view.StateUnavailable || view.Withdrawn {
		out.Resolution, out.ResolutionBy, out.Brief = "", "", ""
		out.BriefBytes = 0
		out.BriefOmitted = false
		out.Obligations, out.Tasks, out.Notes = nil, nil, nil
	} else if !view.EvidenceUnavailable {
		ready := view.ReadyForReview
		out.ReadyForReview = &ready
	}
	if view.EvidenceUnavailable {
		out.EvidenceWarning = "TASK_EVIDENCE_UNAVAILABLE"
		out.Obligations = nil
	}
	out.WindowStartSeq = view.WindowStart
	if view.WindowStart != nil {
		refs := make([]hostapi.WP8TaskReference, 0, min(len(view.References), refLimit))
		if start > len(view.References) {
			return hostapi.WP8TaskContextViewResponse{}, 0, p3Stale()
		}
		for _, item := range view.References[start:] {
			v := hostapi.WP8TaskReference{ID: item.ID, Kind: item.Kind, Target: item.Target, State: item.State, By: item.By, From: item.From, Note: item.Note, At: item.At, TargetWithheld: item.TargetWithheld, NoteOmitted: item.NoteOmitted}
			refBudget -= encodedSize(v) + 1
			if len(refs) == refLimit || refBudget < 0 {
				out.ReferenceHasMore = true
				break
			}
			refs = append(refs, v)
		}
		out.References = &refs
	}
	budget := hostapi.MaxProjectionPageBytes - encodedSize(out) - 256
	for _, n := range view.Notifications {
		v := hostapi.TaskNotificationView{Seq: n.Seq, NotificationID: n.NotificationID, Source: n.Source, SourceID: n.SourceID, Status: n.Status, TerminalClass: n.TerminalClass, Generation: n.Generation, SourceRunID: n.SourceRunID, NoticeSeq: n.NoticeSeq, Delivered: n.Delivered, Acknowledged: n.Acknowledged, Disposition: n.Disposition, Withdrawn: n.Withdrawn}
		budget -= encodedSize(v) + 1
		if budget < 0 {
			out.NotificationsHasMore = true
			break
		}
		if n.Status == "" {
			out.NotificationsOmitted++
		}
		out.Notifications = append(out.Notifications, v)
		out.NotificationsNextSeq = n.Seq
	}

	out.ResourceRevision = ""
	b, err := json.Marshal(out)
	if err != nil {
		return out, 0, hostapi.NewError(hostapi.CodeInternal, "")
	}
	// An over-budget page is never published truncated into incoherence: when even the first
	// item of a paged section cannot fit, or the encoded obligations alone exceed the hard
	// projection budget, the read fails typed instead of emitting a page that cannot continue.
	if len(b) > hostapi.MaxProjectionPageBytes {
		return out, 0, hostapi.NewError(hostapi.CodePayloadTooLarge, "")
	}
	if obl, err := json.Marshal(out.Obligations); err == nil && len(obl) > 128<<10 {
		return out, 0, hostapi.NewError(hostapi.CodePayloadTooLarge, "")
	}
	if out.ReferenceHasMore && (out.References == nil || len(*out.References) == 0) {
		return out, 0, hostapi.NewError(hostapi.CodePayloadTooLarge, "")
	}
	if out.NotificationsHasMore && len(out.Notifications) == 0 {
		return out, 0, hostapi.NewError(hostapi.CodePayloadTooLarge, "")
	}
	out.ResourceRevision = p3Key("task-context-projection", string(b))
	next := 0
	if out.ReferenceHasMore && out.References != nil {
		next = start + len(*out.References)
		if next <= start {
			return out, 0, hostapi.NewError(hostapi.CodeInternal, "")
		}
	}
	return out, next, nil
}

func handleWP8TaskContextView(ctx context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	a := h.p3.request.(*hostapi.WP8TaskContextViewRequest)
	limit := a.ReferenceLimit
	if limit == 0 {
		limit = 50
	}
	noticeLimit := a.NotificationLimit
	if noticeLimit == 0 {
		noticeLimit = 50
	}
	read := func(ctx context.Context) (runtime.HostTaskContextWP8, error) {
		return h.engine.HostTaskContextWP8(ctx, a.Scope.SessionID, runtime.HostTaskViewQuery{NotificationAfter: a.NotificationAfter, NotificationLimit: min(noticeLimit, hostapi.MaxTaskViewNotifications), MaxTextBytes: hostapi.MaxTaskSummaryBytes})
	}
	view, err := read(ctx)
	if err != nil {
		return nil, h.p3Error(err)
	}
	// The cursor binds to both the effective state and its authorized reference projection.
	// Any changed edit, target visibility, or workspace state invalidates the old basis.
	basis := func(v runtime.HostTaskContextWP8) (string, error) {
		refs, err := json.Marshal(v.References)
		if err != nil {
			return "", hostapi.NewError(hostapi.CodeInternal, "")
		}
		return p3Key(h.p3ScopeKey(), h.p3.method.Name, string(v.StateCut[:]), string(refs), strconv.FormatInt(v.Version, 10), strconv.Itoa(limit)), nil
	}
	key, err := basis(view)
	if err != nil {
		return nil, err
	}
	start, err := h.wp8EventPosition(key, a.ReferenceAfter)
	if err != nil {
		return nil, err
	}
	if start > uint64(len(view.References)) {
		return nil, p3Stale()
	}
	out, next, err := wp8ProjectTaskContext(view, int(start), limit)
	if err != nil {
		return nil, err
	}
	out.ResourceRevision = p3Key(key, out.ResourceRevision)
	revision := out.ResourceRevision
	if next > 0 {
		out.ReferenceNext, err = h.wp8EventCursor(key, uint64(next))
		if err != nil {
			return nil, err
		}
	}
	h.p3.revalidate = func(ctx context.Context) error {
		v, err := read(ctx)
		if err != nil {
			return h.p3Error(err)
		}
		k, err := basis(v)
		if err != nil {
			return err
		}
		if k != key {
			return p3Stale()
		}
		candidate, _, err := wp8ProjectTaskContext(v, int(start), limit)
		if err != nil {
			return err
		}
		if p3Key(k, candidate.ResourceRevision) != revision {
			return p3Stale()
		}
		return nil
	}
	return wp8BoundedProjection(out)
}

func handleWP8PluginsCatalogInspect(_ context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	return wp8ProjectPluginCatalog(h.engine.Plugins())
}

func wp8SafeImportText(s string, max int) bool {
	return s != "" && len(s) <= max && runtime.ValidWP8PluginText(s)
}

func wp8ProjectPluginCatalog(cat runtime.PluginCatalog) (any, error) {
	if len(cat.Plugins) > 256 {
		return nil, hostapi.NewError(hostapi.CodePayloadTooLarge, "")
	}
	v := hostapi.WP8PluginsCatalogInspectResponse{
		PluginAPIVersion: cat.APIVersion, StateReadable: cat.StateError == "",
		Plugins: make([]hostapi.WP8PluginCatalogRow, 0, len(cat.Plugins)),
	}
	if cat.StatePath != "" {
		v.StatePath = &hostapi.WP8SymbolicLocation{Kind: "global_plugins_file"}
	}
	if cat.StateError != "" {
		v.StateError = "PLUGIN_STATE_UNREADABLE"
	}
	previous := ""
	for _, p := range cat.Plugins {
		m := p.Manifest
		if previous != "" && m.ID <= previous {
			return nil, hostapi.NewError(hostapi.CodeInternal, "")
		}
		previous = m.ID
		// WP8 rows are rendered by remote clients: an unsafe manifest fails the whole
		// projection closed rather than publishing markup, control characters or locators.
		if !runtime.ValidWP8PluginManifest(m) {
			return nil, hostapi.NewError(hostapi.CodeInternal, "")
		}
		row := hostapi.WP8PluginCatalogRow{
			Manifest: hostapi.WP8PluginManifest{ID: m.ID, Name: m.Name, Version: m.Version, Description: m.Description, Icon: m.Icon, APIVersion: m.APIVersion, Capabilities: append([]string{}, m.Capabilities...)},
			Builtin:  p.Builtin, Enabled: p.Enabled, State: string(p.State), Failures: p.Failures,
		}
		if p.Error != "" {
			row.Error = "PLUGIN_FAILURE_RECORDED"
		}
		if p.LastFailureAt != nil && !p.LastFailureAt.IsZero() {
			row.LastFailureAt = p.LastFailureAt.UTC().Format(time.RFC3339Nano)
		}
		if s := p.ImportSource; s != nil {
			if s.ID != strings.TrimSpace(s.ID) || !runtime.ValidPluginID(s.ID) ||
				s.Name != strings.TrimSpace(s.Name) || !wp8SafeImportText(s.Name, 256) ||
				s.Converter <= 0 || uint64(s.Converter) > (1<<53)-1 {
				return nil, hostapi.NewError(hostapi.CodeInternal, "")
			}
			row.ImportSource = &hostapi.WP8PluginImportSource{ID: s.ID, Name: s.Name, Converter: s.Converter}
		}
		v.Plugins = append(v.Plugins, row)
	}
	const pluginCap = 256 << 10
	return p3Bounded(v, pluginCap)
}

func handleWP8WorkspaceStorageHealth(_ context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	s := h.engine.StorageHealthSnapshot()
	return hostapi.WP8WorkspaceStorageHealthResponse{
		Database:  hostapi.WP8SymbolicLocation{Kind: s.DatabaseKind},
		Budget:    hostapi.WP8StorageBudget{SoftBytes: s.Budget.SoftBytes, HardBytes: s.Budget.HardBytes, MaxAgents: s.Budget.MaxAgents},
		UsedBytes: s.UsedBytes, ActiveAgents: s.ActiveAgents, Pressure: s.Pressure,
	}, nil
}

func (h *callEnv) wp8SkillBasis(scope, cut string) string {
	return p3Key(h.p3ScopeKey(), "wp8.skill-catalog-basis.v1", scope, cut)
}

func (h *callEnv) wp8SkillRevalidate(scope, snapshotCut string) {
	h.p3.revalidate = func(_ context.Context) error {
		now, err := h.engine.InspectSkillsWP8(scope)
		if err != nil {
			return hostapi.NewError(hostapi.CodeUnavailable, "")
		}
		if now.Cut != snapshotCut {
			return p3Stale()
		}
		return nil
	}
}

func handleWP8SkillsList(_ context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	req := h.p3.request.(*hostapi.WP8SkillsListRequest)
	scope, limit := req.CatalogScope, req.Limit
	if scope == "" {
		scope = "effective"
	}
	if limit == 0 {
		limit = 50
	}
	cat, err := h.engine.InspectSkillsWP8(scope)
	if err != nil {
		return nil, hostapi.NewError(hostapi.CodeUnavailable, "")
	}
	out, err := h.wp8SkillPage(cat, scope, req.Cursor, limit)
	if err != nil {
		return nil, err
	}
	h.wp8SkillRevalidate(scope, cat.Cut)
	return out, nil
}

func (h *callEnv) wp8SkillPage(cat skills.WP8Catalog, scope, cursor string, limit int) (any, error) {
	basis := h.wp8SkillBasis(scope, cat.Cut)
	signPosition := func(p string) string {
		return p3Key(h.p3ScopeKey(), h.p3.method.Name, scope, basis, strconv.Itoa(limit), p)
	}
	start := 0
	if cursor != "" {
		position, mac, ok := strings.Cut(cursor, ".")
		offset, e := strconv.Atoi(position)
		if !ok || e != nil || offset < 1 || offset >= len(cat.Entries) || mac != signPosition(position) {
			return nil, hostapi.NewError(hostapi.CodeCursorScopeMismatch, "")
		}
		start = offset
	}
	count := min(limit, len(cat.Entries)-start)
	out := hostapi.WP8SkillsListResponse{Items: make([]hostapi.WP8SkillCatalogItem, count), Basis: basis}
	if cat.Incomplete {
		out.IncompleteReason = "CATALOG_SOURCE_LIMIT"
	}
	for i := range out.Items {
		v := &cat.Entries[start+i]
		out.Items[i] = hostapi.WP8SkillCatalogItem{
			ID: v.ID, Scope: v.Scope, Source: v.Source,
			Name: v.Name, Description: v.Description, Enabled: v.Enabled, ReadOnly: v.ReadOnly, Linked: v.Linked,
			Overridden: v.Overridden, ShadowedBy: v.ShadowedBy, Bytes: v.Bytes,
		}
		if v.Error != "" {
			out.Items[i].Error = "SKILL_SOURCE_UNAVAILABLE"
		}
	}
	page := func(n int) (any, error) {
		trial := out
		trial.Items = out.Items[:n:n]
		trial.HasMore = start+n < len(cat.Entries)
		if trial.HasMore {
			next := strconv.Itoa(start + n)
			trial.Next = next + "." + signPosition(next)
		}
		return p3Bounded(trial, 512<<10)
	}
	best, err := page(count)
	if err == nil || hostapi.CodeOf(err) != hostapi.CodePayloadTooLarge {
		return best, err
	}
	// Prefix sizes increase even at EOF: the smallest item is 105 JSON bytes,
	// more than the omitted next field (at most 19 digits + dot + 64 hex + framing).
	// Keep the original error if no nonempty prefix fits.
	for lo, hi := 0, count; lo+1 < hi; {
		mid := (lo + hi) / 2
		candidate, e := page(mid)
		if e == nil {
			best, err = candidate, nil
			lo = mid
		} else if hostapi.CodeOf(e) == hostapi.CodePayloadTooLarge {
			hi = mid
		} else {
			return nil, e
		}
	}
	return best, err
}

func handleWP8SkillsContent(_ context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	a := h.p3.request.(*hostapi.WP8SkillsContentRequest)
	cat, err := h.engine.InspectSkillsWP8(a.CatalogScope)
	if err != nil {
		return nil, hostapi.NewError(hostapi.CodeUnavailable, "")
	}
	if h.wp8SkillBasis(a.CatalogScope, cat.Cut) != a.Basis {
		return nil, p3Stale()
	}
	found, body, ok := cat.ReadWP8Source(a.SkillScope, a.Source, a.ID)
	if !ok {
		return nil, p3Stale()
	}
	h.wp8SkillRevalidate(a.CatalogScope, cat.Cut)
	return p3Bounded(hostapi.WP8SkillsContentResponse{
		Identity: hostapi.WP8SkillIdentity{ID: found.ID, Scope: found.Scope, Source: found.Source},
		Revision: found.Revision, Bytes: len(body), Content: body,
	}, 512<<10)
}
