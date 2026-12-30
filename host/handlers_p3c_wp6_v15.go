package host

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

// One ephemeral admission record. Nothing here confers persistent authority.
type p3Call struct {
	method                             hostapi.Method
	scope                              hostapi.Scope
	parent, run, revision, incarnation string
	epoch                              int64
	required                           []string
	request                            any
	receipt                            session.HostCommandReceipt
	native                             string
	generation                         uint64
	revalidate                         func(context.Context) error
	successor                          string
}

var (
	p3ID     = regexp.MustCompile("^[A-Za-z0-9._:-]{1,128}$")
	p3Epoch  = regexp.MustCompile("^[1-9][0-9]{0,18}$")
	p3Digest = regexp.MustCompile("^sha256:[0-9a-f]{64}$")
)

func p3Invalid() error {
	return hostapi.NewError(hostapi.CodeInvalidArgument, "invalid recovery or projection parameters")
}
func p3Stale() error {
	return hostapi.NewError(hostapi.CodePreconditionFailed, "refresh the authorized observation")
}
func p3Hidden() error { return hostapi.NewError(hostapi.CodeNotFound, "session not available") }
func p3Ref(r hostapi.RecoveryCommandRef) bool {
	return p3ID.MatchString(r.CommandNamespace) && p3ID.MatchString(r.CommandID)
}
func p3Key(parts ...string) string {
	b, _ := json.Marshal(parts)
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}
func (h *callEnv) p3ScopeKey() string {
	return p3Key("lc.projection.v1", hex.EncodeToString(h.p3CursorKey[:]), strconv.FormatUint(h.p3.generation, 10), h.instanceID, h.cc.ClientID, h.cc.Principal.Name, h.workspaceID, h.p3.incarnation, h.p3.scope.SessionID)
}

func p3Conjunction(method string) []string {
	r := []string{hostapi.CapSessionsRead}
	if strings.HasPrefix(method, "recovery.child.") {
		r = append(r, hostapi.CapSubagentsRead)
		if method == hostapi.MethodRecoveryChildDecision {
			r = append(r, hostapi.CapExecutionRead)
		}
		if m, ok := hostapi.LookupMethod(method); ok && m.Kind == hostapi.KindCommand {
			r = append(r, hostapi.CapRecoveryChild, hostapi.CapRecoveryChildRead, hostapi.CapExecutionRead, hostapi.CapReceiptsDurable)
		}
	}
	return r
}

func (h *callEnv) admitP3(ctx context.Context, m hostapi.Method, raw json.RawMessage, grant uint64, explicit []string) error {
	if strings.TrimSpace(h.cc.ClientID) == "" || h.cc.Principal.Name == "" {
		return hostapi.NewError(hostapi.CodeNotAuthenticated, "")
	}
	if IsWP8Method(m.Name) {
		return h.admitWP8(ctx, m, grant, explicit)
	}
	if m.Kind == hostapi.KindCommand && (h.cc.TransportKind != hostapi.TransportDaemon || h.cc.WorkspaceContinuity == nil) {
		return hostapi.NewError(hostapi.CodeNotSupported, "recovery requires daemon receipt continuity")
	}
	if m.Kind == hostapi.KindQuery && h.cc.CommandMeta != nil && (h.cc.CommandMeta.CommandID != "" || h.cc.CommandMeta.CommandNamespace != "") {
		return p3Invalid()
	}
	p := &p3Call{method: m, generation: grant, required: append(slices.Clone(explicit), p3Conjunction(m.Name)...)}
	h.p3 = p
	for _, c := range p.required {
		if !h.cc.Gate.Permitted(c) {
			return hostapi.NewError(hostapi.CodePermissionDenied, "")
		}
	}
	switch m.Name {
	case hostapi.MethodSessionContextWindow:
		p.request = &hostapi.ContextWindowRequest{}
	case hostapi.MethodSessionContextGraph:
		p.request = &hostapi.ContextGraphRequest{}
	case hostapi.MethodVerificationGet:
		p.request = &hostapi.VerificationGetRequest{}
	case hostapi.MethodRecoveryChildPlan:
		p.request = &hostapi.RecoveryChildPlanRequest{}
	case hostapi.MethodRecoveryChildEffects:
		p.request = &hostapi.RecoveryChildEffectsRequest{}
	case hostapi.MethodRecoveryChildInspections:
		p.request = &hostapi.RecoveryChildInspectionsRequest{}
	case hostapi.MethodRecoveryChildInspection:
		p.request = &hostapi.RecoveryChildInspectionRequest{}
	case hostapi.MethodRecoveryChildReadObservation:
		p.request = &hostapi.RecoveryChildReadObservationRequest{}
	case hostapi.MethodRecoveryChildDecision:
		p.request = &hostapi.RecoveryChildDecisionRequest{}
	case hostapi.MethodRecoveryChildInspect:
		p.request = &hostapi.RecoveryChildInspectRequest{}
	case hostapi.MethodRecoveryChildReview:
		p.request = &hostapi.RecoveryChildReviewRequest{}
	case hostapi.MethodRecoveryChildReconcile:
		p.request = &hostapi.RecoveryChildReconcileRequest{}
	case hostapi.MethodRecoveryChildAuthorize:
		p.request = &hostapi.RecoveryChildAuthorizeRequest{}
	case hostapi.MethodRecoveryChildRecover:
		p.request = &hostapi.RecoveryChildRecoverRequest{}
	case hostapi.MethodSessionConfirmMembership:
		p.request = &hostapi.SessionMembershipConfirmRequest{}
	default:
		return hostapi.NewError(hostapi.CodeNotSupported, "")
	}
	if err := decode(raw, p.request); err != nil {
		return err
	}
	// Extract common fields only after exact concrete decoding, including duplicate,
	// null and unknown-field checks. Never accept client-supplied native authority.
	var args struct {
		Scope                                      hostapi.Scope
		ParentID, RunID, RunEpoch, SubjectRevision string
	}
	if json.Unmarshal(raw, &args) != nil {
		return p3Invalid()
	}
	p.scope, p.parent, p.run, p.revision = args.Scope, args.ParentID, args.RunID, args.SubjectRevision
	membership := m.Name == hostapi.MethodSessionConfirmMembership
	if membership {
		if err := p.request.(*hostapi.SessionMembershipConfirmRequest).Validate(); err != nil {
			return err
		}
	}
	if err := h.scope(p.scope, !membership); err != nil {
		return err
	}
	if !membership && !p3ID.MatchString(p.scope.SessionID) {
		return p3Invalid()
	}
	if strings.HasPrefix(m.Name, "recovery.child.") && m.Name != hostapi.MethodRecoveryChildPlan {
		if !p3ID.MatchString(p.parent) || p.parent == p.scope.SessionID {
			return p3Invalid()
		}
		if m.Name != hostapi.MethodRecoveryChildDecision {
			epoch, err := strconv.ParseInt(args.RunEpoch, 10, 64)
			if err != nil || !p3Epoch.MatchString(args.RunEpoch) || !p3ID.MatchString(p.run) || !p3Digest.MatchString(p.revision) {
				return p3Invalid()
			}
			p.epoch = epoch
		}
	}
	switch a := p.request.(type) {
	case *hostapi.ContextGraphRequest:
		if a.IncludeExperience {
			p.required = append(p.required, hostapi.CapSessionContextExperience)
		}
	case *hostapi.RecoveryChildDecisionRequest:
		if !p3Ref(a.Command) {
			return p3Invalid()
		}
	case *hostapi.RecoveryChildEffectsRequest:
		if a.Limit < 0 || a.Limit > 100 {
			return p3Invalid()
		}
	case *hostapi.RecoveryChildInspectionsRequest:
		if a.Limit < 0 || a.Limit > 100 {
			return p3Invalid()
		}
	case *hostapi.RecoveryChildReadObservationRequest:
		if !p3ID.MatchString(a.RequestID) || a.ToolCallID == "" || len(a.ToolCallID) > 512 {
			return p3Invalid()
		}
	case *hostapi.RecoveryChildInspectionRequest:
		if !p3ID.MatchString(a.RecordID) {
			return p3Invalid()
		}
	case *hostapi.RecoveryChildInspectRequest:
		if !p3ID.MatchString(a.ExecutionID) {
			return p3Invalid()
		}
	case *hostapi.RecoveryChildReviewRequest:
		if !p3ID.MatchString(a.ExecutionID) || !p3ID.MatchString(a.InspectionID) || !p3Digest.MatchString(a.ExpectedEvidenceDigest) || (a.ExpectedReviewID != nil && !p3ID.MatchString(*a.ExpectedReviewID)) {
			return p3Invalid()
		}
		switch a.Disposition {
		case runtime.InspectDisposeAck, runtime.InspectDisposeRepair, runtime.InspectDisposeAuthz:
		default:
			return p3Invalid()
		}
	case *hostapi.RecoveryChildAuthorizeRequest:
		if a.Action != "resume" || a.ConfirmWorktreeDigest != "" && !p3Digest.MatchString(a.ConfirmWorktreeDigest) {
			return p3Invalid()
		}
	case *hostapi.RecoveryChildRecoverRequest:
		if a.Action != "resume" && (a.Authorization != nil || a.ConfirmWorktreeDigest != "") {
			return p3Invalid()
		}
		if a.Authorization != nil && !p3Ref(*a.Authorization) || a.ConfirmWorktreeDigest != "" && !p3Digest.MatchString(a.ConfirmWorktreeDigest) {
			return p3Invalid()
		}
		switch a.Action {
		case runtime.ChildResume, runtime.ChildRestart, runtime.ChildReexplore:
			p.required = append(p.required, hostapi.CapExecutionIntent)
		case runtime.ChildAbandon:
			p.required = append(p.required, hostapi.CapStopRun)
		default:
			return p3Invalid()
		}
	}
	slices.Sort(p.required)
	p.required = slices.Compact(p.required)
	release, err := h.holdGrantGeneration(ctx, m.Capability, grant, p.required...)
	if err != nil {
		return err
	}
	defer release()
	p.incarnation = h.engine.StateInfo().DBIncarnation
	return h.recheckP3(ctx)
}
func (h *callEnv) recheckP3(ctx context.Context) error {
	p := h.p3
	if err := ctx.Err(); err != nil {
		return h.mapError(err)
	}
	if h.closed.Load() {
		return hostapi.NewError(hostapi.CodeServerDraining, "")
	}
	if p.incarnation == "" || p.incarnation != h.engine.StateInfo().DBIncarnation {
		return p3Stale()
	}
	if IsWP8Method(p.method.Name) {
		// History discloses repository-wide metadata, unlike the original
		// path-scoped WP8 reads. Recheck trust both at admission and delivery.
		if p.method.Capability == hostapi.CapGitHistory {
			if ws, err := h.workspaceView(); err != nil || !ws.Trusted {
				return hostapi.NewError(hostapi.CodeWorkspaceUntrusted, "")
			}
		}
		if id := p.scope.SessionID; id != "" {
			check := h.engine.WP8SessionAccess
			if p.method.Name == hostapi.MethodWP8HubView || p.method.Name == hostapi.MethodWP8HubMessages {
				check = h.engine.WP8RootAccess
			}
			if err := check(ctx, id); err != nil {
				return h.p3Error(err)
			}
		}
	} else if p.method.Name != hostapi.MethodSessionConfirmMembership {
		if ws, err := h.workspaceView(); err != nil || !ws.Trusted {
			return hostapi.NewError(hostapi.CodeWorkspaceUntrusted, "")
		}
		for _, id := range []string{p.scope.SessionID, p.parent, p.successor} {
			if id != "" {
				if err := h.engine.HostSessionAccess(ctx, id); err != nil {
					return h.p3Error(err)
				}
			}
		}
	}
	if p.revalidate != nil {
		return p.revalidate(ctx)
	}
	return nil
}

func (h *callEnv) pinSubject(ctx context.Context) error {
	p := h.p3
	subject, err := h.engine.NativeChildSubject(ctx, p.parent, p.scope.SessionID)
	if err != nil {
		return h.p3Error(err)
	}
	if subject.RunID != p.run || subject.RunEpoch != p.epoch {
		return hostapi.NewError(hostapi.CodeStaleEpoch, "")
	}
	if subject.Revision != p.revision {
		return p3Stale()
	}
	return nil
}
func (h *callEnv) p3Error(err error) error {
	if err == nil {
		return nil
	}
	var drift *session.ChildWorktreeDrift
	switch {
	case errors.As(err, &drift) && p3Digest.MatchString(drift.CurrentDigest):
		return hostapi.NewError(hostapi.CodePreconditionFailed, "").WithDetails(map[string]any{"reason": "worktree_confirmation_required", "currentDigest": drift.CurrentDigest, "missingWitness": drift.MissingWitness})
	case errors.Is(err, session.ErrFenced), errors.Is(err, session.ErrChildLaunchContract), errors.Is(err, session.ErrNotFound):
		return p3Hidden()
	case errors.Is(err, runtime.ErrRunCognitionDisabled):
		return hostapi.NewError(hostapi.CodePermissionDenied, "")
	case errors.Is(err, runtime.ErrContextProjectionTooLarge):
		return hostapi.NewError(hostapi.CodePayloadTooLarge, "")
	case errors.Is(err, runtime.ErrContextExperienceUnavailable):
		return hostapi.NewError(hostapi.CodeNotSupported, "")
	case errors.Is(err, session.ErrChildSubjectChanged), errors.Is(err, runtime.ErrContextObservationDrift), errors.Is(err, runtime.ErrInspectionBinding), errors.Is(err, session.ErrWorktreeUnverifiable), errors.Is(err, session.ErrInvalidTransition), errors.Is(err, session.ErrRunAdmission), errors.Is(err, session.ErrRecoveryLimit):
		return p3Stale()
	}
	return hostapi.NewError(h.mapError(err).Code, "")
}

// Only the public DTO leaves Host; copying across the boundary does not
// import internal types or expose future runtime fields to older clients.
func p3Copy(src, dst any) error {
	b, err := json.Marshal(src)
	if err != nil || json.Unmarshal(b, dst) != nil {
		return hostapi.NewError(hostapi.CodeInternal, "invalid projection")
	}
	return nil
}
func p3Bounded(v any, n int) (any, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, hostapi.NewError(hostapi.CodeInternal, "")
	}
	if len(b) > n {
		return nil, hostapi.NewError(hostapi.CodePayloadTooLarge, "")
	}
	return v, nil
}
func handleSessionContextWindow(ctx context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	s := h.p3.scope
	w, err := h.engine.ObserveContextWindow(ctx, s.SessionID)
	if err != nil {
		return nil, h.p3Error(err)
	}
	var v hostapi.ContextWindowView
	if err := p3Copy(w, &v); err != nil {
		return nil, err
	}
	v.Scope = s
	v.CapturedAt = time.Now().UTC()
	v.ObservationID = p3Key(h.p3ScopeKey(), "window", w.Cut)
	h.p3.revalidate = func(ctx context.Context) error {
		latest, err := h.engine.ObserveContextWindow(ctx, s.SessionID)
		if err != nil {
			return h.p3Error(err)
		}
		if latest.Cut != w.Cut {
			return p3Stale()
		}
		return nil
	}
	return p3Bounded(v, 8<<10)
}
func handleSessionContextGraph(ctx context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	a := h.p3.request.(*hostapi.ContextGraphRequest)
	key := h.p3ScopeKey()
	graph, err := h.engine.ObserveContextGraph(ctx, a.Scope.SessionID, a.IncludeExperience, key)
	if err != nil {
		return nil, h.p3Error(err)
	}
	var v hostapi.ContextGraphView
	if err := p3Copy(graph, &v); err != nil {
		return nil, err
	}
	v.Scope = a.Scope
	v.CapturedAt = time.Now().UTC()
	v.ObservationID = p3Key(key, "graph", graph.Cut)
	h.p3.revalidate = func(ctx context.Context) error {
		latest, err := h.engine.ObserveContextGraph(ctx, a.Scope.SessionID, a.IncludeExperience, key)
		if err != nil {
			return h.p3Error(err)
		}
		if latest.Cut != graph.Cut {
			return p3Stale()
		}
		return nil
	}
	return p3Bounded(v, 128<<10)
}
func handleVerificationGet(ctx context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	s := h.p3.scope
	b, err := h.engine.ObserveVerification(ctx, s.SessionID)
	if err != nil {
		return nil, h.p3Error(err)
	}
	var v hostapi.VerificationView
	if err := p3Copy(b, &v); err != nil {
		return nil, err
	}
	v.Scope = s
	h.p3.revalidate = func(ctx context.Context) error {
		latest, err := h.engine.ObserveVerification(ctx, s.SessionID)
		if err != nil {
			return h.p3Error(err)
		}
		if latest.Cut != b.Cut {
			return p3Stale()
		}
		return nil
	}
	return v, nil
}

// Cursor encryption hides native keys (including withdrawn child IDs); the
// authenticated binding covers principal, incarnation, subject and filter.
// Re-read the prior cut before accepting a continuation. A cursor is never
// a right to read an old snapshot after withdrawal.
type p3Position struct{ After, Next, Cut string }

func (h *callEnv) p3Cipher() (cipher.AEAD, error) {
	block, err := aes.NewCipher(h.p3CursorKey[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

type p3PageRead func(context.Context, string) (any, string, error)

func p3PageCut(v any, next string) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", hostapi.NewError(hostapi.CodeInternal, "")
	}
	return p3Key("lc.recovery.page.v1", string(b), next), nil
}
func (h *callEnv) p3Page(ctx context.Context, cursor string, limit int, read p3PageRead) (any, error) {
	p := h.p3
	if p.run != "" {
		if err := h.pinSubject(ctx); err != nil {
			return nil, err
		}
	}
	seal, err := h.p3Cipher()
	if err != nil {
		return nil, hostapi.NewError(hostapi.CodeInternal, "")
	}
	ad := []byte(p3Key(h.p3ScopeKey(), p.method.Name, p.parent, p.run, strconv.FormatInt(p.epoch, 10), p.revision, strconv.Itoa(limit)))
	after := ""
	if cursor != "" {
		if len(cursor) > 1024 {
			return nil, p3Invalid()
		}
		enc, err := base64.RawURLEncoding.Strict().DecodeString(cursor)
		n := seal.NonceSize()
		if err != nil || len(enc) <= n {
			return nil, p3Invalid()
		}
		plain, err := seal.Open(nil, enc[:n], enc[n:], ad)
		var pos p3Position
		if err != nil || json.Unmarshal(plain, &pos) != nil || pos.Next == "" {
			return nil, hostapi.NewError(hostapi.CodeCursorScopeMismatch, "")
		}
		prior, next, err := read(ctx, pos.After)
		if err != nil {
			return nil, h.p3Error(err)
		}
		hash, err := p3PageCut(prior, next)
		if err != nil {
			return nil, err
		}
		if hash != pos.Cut || next != pos.Next {
			return nil, hostapi.NewError(hostapi.CodeCursorExpired, "")
		}
		after = next
	}
	page, next, err := read(ctx, after)
	if err != nil {
		return nil, h.p3Error(err)
	}
	hash, err := p3PageCut(page, next)
	if err != nil {
		return nil, err
	}
	p.revalidate = func(ctx context.Context) error {
		if p.run != "" {
			if err := h.pinSubject(ctx); err != nil {
				return err
			}
		}
		latest, key, err := read(ctx, after)
		if err != nil {
			return h.p3Error(err)
		}
		cut, err := p3PageCut(latest, key)
		if err != nil {
			return err
		}
		if cut != hash {
			return p3Stale()
		}
		return nil
	}
	if next != "" {
		nonce := make([]byte, seal.NonceSize())
		if _, err := rand.Read(nonce); err != nil {
			return nil, hostapi.NewError(hostapi.CodeInternal, "")
		}
		plain, err := json.Marshal(p3Position{after, next, hash})
		if err != nil {
			return nil, hostapi.NewError(hostapi.CodeInternal, "")
		}
		token := base64.RawURLEncoding.EncodeToString(seal.Seal(nonce, nonce, plain, ad))
		switch v := page.(type) {
		case *hostapi.RecoveryChildPlanResult:
			v.Next = token
		case *hostapi.RecoveryChildEffectsResult:
			v.Next = token
		case *hostapi.RecoveryChildInspectionsResult:
			v.Next = token
		}
	}
	return p3Bounded(page, hostapi.MaxPageBytes)
}
func handleRecoveryChildPlan(ctx context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	a := h.p3.request.(*hostapi.RecoveryChildPlanRequest)
	return h.p3Page(ctx, a.Cursor, 16, func(ctx context.Context, after string) (any, string, error) {
		entries, err := h.engine.NativeChildRecoveryPlan(ctx, a.Scope.SessionID, after)
		if err != nil {
			return nil, "", err
		}
		out := &hostapi.RecoveryChildPlanResult{Entries: []hostapi.RecoveryPlanEntry{}}
		for _, entry := range entries {
			if entry.Withdrawn {
				continue
			}
			if !p3ID.MatchString(entry.SessionID) {
				return nil, "", p3Hidden()
			}
			child := hostapi.RecoveryPlanEntry{ChildID: entry.SessionID, Kind: entry.Kind, Status: entry.Status, Reason: entry.Reason, FaultRecoveriesRemaining: entry.FaultRemaining, WorktreeDigest: entry.WorktreeDigest}
			if s := entry.Subject; s != nil {
				child.Subject = &hostapi.RecoverySubject{Scope: hostapi.Scope{WorkspaceID: h.workspaceID, SessionID: entry.SessionID}, ParentID: a.Scope.SessionID, RunID: s.RunID, RunEpoch: strconv.FormatInt(s.RunEpoch, 10), SubjectRevision: s.Revision}
			}
			out.Entries = append(out.Entries, child)
		}
		next := ""
		if len(entries) == 16 {
			next = entries[15].SessionID
		}
		return out, next, nil
	})
}
func p3Current(x runtime.ChildCurrentEffect) hostapi.RecoveryCurrentEffect {
	return hostapi.RecoveryCurrentEffect{ExecutionID: x.ExecutionID, LatestInspectionID: x.LatestInspectionID, LatestReviewID: x.LatestReviewID, LatestDisposition: x.LatestDisposition, ReviewSatisfied: x.ReviewSatisfied}
}
func p3Observation(x runtime.ChildInspectionReceipt) hostapi.RecoveryObservation {
	return hostapi.RecoveryObservation{RecordID: x.CommandID, Kind: x.Kind, ExecutionID: x.ExecutionID, SourceRunID: x.SourceRunID, Observation: x.Observation, Decision: x.Decision, Reason: x.Reason, InspectorVersion: x.InspectorVersion, EvidenceDigest: x.EvidenceDigest, CreatedAt: x.CreatedAt, InspectionID: x.InspectionID, Disposition: x.Disposition}
}
func handleRecoveryChildEffects(ctx context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	p := h.p3
	a := p.request.(*hostapi.RecoveryChildEffectsRequest)
	return h.p3Page(ctx, a.Cursor, a.Limit, func(ctx context.Context, after string) (any, string, error) {
		var key int64
		if after != "" {
			v, err := strconv.ParseInt(after, 10, 64)
			if err != nil {
				return nil, "", p3Invalid()
			}
			key = v
		}
		records, err := h.engine.NativeChildEffectsWithCurrent(ctx, p.parent, p.scope.SessionID, runtime.ChildEffectQuery{RunID: p.run, RunEpoch: p.epoch, After: key, Limit: a.Limit}, p.revision)
		if err != nil {
			return nil, "", err
		}
		out := &hostapi.RecoveryChildEffectsResult{Effects: []hostapi.RecoveryEffect{}}
		for _, e := range records.Effects {
			if !p3ID.MatchString(e.Tool) || !p3ID.MatchString(e.ExecutionID) || e.RunID != "" && !p3ID.MatchString(e.RunID) || !p3Digest.MatchString(e.ArgsDigest) {
				return nil, "", p3Stale()
			}
			out.Effects = append(out.Effects, hostapi.RecoveryEffect{ExecutionID: e.ExecutionID, SourceRunID: e.RunID, Tool: e.Tool, ArgsDigest: e.ArgsDigest, HasPreState: e.HasPreState, Current: p3Current(e.Current)})
		}
		next := ""
		if records.Next > 0 {
			next = strconv.FormatInt(records.Next, 10)
		}
		return out, next, nil
	})
}
func handleRecoveryChildInspections(ctx context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	p := h.p3
	a := p.request.(*hostapi.RecoveryChildInspectionsRequest)
	return h.p3Page(ctx, a.Cursor, a.Limit, func(ctx context.Context, after string) (any, string, error) {
		page, err := h.engine.ListNativeChildInspections(ctx, p.parent, p.scope.SessionID, runtime.ChildInspectionQuery{SubjectRevision: p.revision, RunID: p.run, RunEpoch: p.epoch, After: after, Limit: a.Limit})
		if err != nil {
			return nil, "", err
		}
		out := &hostapi.RecoveryChildInspectionsResult{Records: []hostapi.RecoveryObservation{}}
		for _, r := range page.Inspections {
			out.Records = append(out.Records, p3Observation(r))
		}
		return out, page.Next, nil
	})
}
func handleRecoveryChildInspection(ctx context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	p := h.p3
	a := p.request.(*hostapi.RecoveryChildInspectionRequest)
	return h.p3Page(ctx, "", 1, func(ctx context.Context, _ string) (any, string, error) {
		item, head, err := h.engine.NativeChildInspectionWithCurrent(ctx, p.parent, p.scope.SessionID, p.run, p.epoch, a.RecordID, p.revision)
		if err != nil {
			return nil, "", err
		}
		return hostapi.RecoveryChildInspectionResult{Record: p3Observation(item), Current: p3Current(head)}, "", nil
	})
}
func handleRecoveryChildReadObservation(ctx context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	p := h.p3
	a := p.request.(*hostapi.RecoveryChildReadObservationRequest)
	return h.p3Page(ctx, "", 1, func(ctx context.Context, _ string) (any, string, error) {
		r, err := h.engine.ObserveNativeChildReadExpected(ctx, p.parent, p.scope.SessionID, p.run, p.epoch, a.RequestID, a.ToolCallID, p.revision)
		if err != nil {
			return nil, "", err
		}
		return hostapi.RecoveryChildReadObservationResult{RequestID: r.RequestID, ToolCallDigest: r.ToolCallDigest, Observation: r.Observation, Reason: r.Reason}, "", nil
	})
}

// The public reply never contains a native command key. The private envelope
// binds the authorized parent and pre-action subject across rotation/replay.
// Missing envelope or mismatched proof never authorizes another debit.
type p3Settlement struct {
	Parent   string
	Revision string
	Native   string
	Required []string
	Reply    json.RawMessage
}

func (p *p3Call) seal(reply json.RawMessage) (string, error) {
	b, err := json.Marshal(p3Settlement{p.parent, p.revision, p.native, p.required, reply})
	return string(b), err
}

// p3Binding reads the private authority metadata independently of reply
// availability. It never certifies that a native mutation took effect.
func p3Binding(rec session.HostCommandReceipt) (p3Settlement, bool) {
	var s p3Settlement
	ok := json.Unmarshal([]byte(rec.ResultJSON), &s) == nil && p3Digest.MatchString(s.Revision) && p3ID.MatchString(s.Parent)
	return s, ok
}

func p3Open(rec session.HostCommandReceipt) (p3Settlement, bool) {
	s, ok := p3Binding(rec)
	return s, ok && rec.Phase == session.HostReceiptSettled && rec.Outcome == "succeeded" && rec.Disposition == "" && len(s.Reply) > 0
}

func (h *callEnv) pinP3NativeReceipt(ctx context.Context, native string) error {
	p := h.p3
	p.native = native
	meta, err := p.seal(nil)
	if err != nil {
		return hostapi.NewError(hostapi.CodeInternal, "")
	}
	intent := p.receipt
	intent.Phase = session.HostReceiptReserved
	intent.ResultJSON = meta
	// Do not call the native mutation unless its resolved identity is readable
	// even if later Host settlement fails or the reply is unavailable.
	if err := h.engine.CommitHostReceipt(ctx, intent); err != nil {
		return h.p3Error(err)
	}
	return nil
}

func (h *callEnv) p3Receipt(ctx context.Context, ref hostapi.RecoveryCommandRef) (session.HostCommandReceipt, error) {
	// Do not use verifyDaemonNamespace on a query: its repair step is a write.
	if h.cc.WorkspaceContinuity == nil {
		return session.HostCommandReceipt{}, hostapi.NewError(hostapi.CodeNotSupported, "durable authority unavailable")
	}
	info, err := h.continuityInfo(ctx, ref.CommandNamespace, h.cc.ClientID)
	if err != nil {
		return session.HostCommandReceipt{}, p3Stale()
	}
	if h.p3.method.Kind == hostapi.KindQuery {
		reader, ok := h.cc.WorkspaceContinuity.(interface {
			ReadWorkspaceProof(context.Context, WorkspaceContinuityInfo) bool
		})
		if !ok || !reader.ReadWorkspaceProof(ctx, info) {
			return session.HostCommandReceipt{}, p3Stale()
		}
	} else {
		state, _, err := h.cc.WorkspaceContinuity.Verify(ctx, info)
		if !errors.Is(err, session.ErrHostNamespacePruned) && (err != nil || (state != session.HostNamespaceActive && state != session.HostNamespaceRetired)) {
			return session.HostCommandReceipt{}, p3Stale()
		}
	}
	return h.engine.GetHostReceipt(ctx, ref.CommandNamespace, ref.CommandID, h.cc.ClientID, h.workspaceID)
}
func (h *callEnv) p3GrantCommand(ctx context.Context, c runtime.ChildRecoveryCommand, ref hostapi.RecoveryCommandRef) (runtime.ChildRecoveryCommand, error) {
	p := h.p3
	if ref.CommandNamespace == p.receipt.Namespace && ref.CommandID == p.receipt.CommandID {
		return c, p3Invalid()
	}
	rec, err := h.p3Receipt(ctx, ref)
	proof, ok := p3Binding(rec)
	if err != nil || !ok || rec.Phase == session.HostReceiptRejected || rec.Method != hostapi.MethodRecoveryChildAuthorize || rec.SessionID != c.ChildID || rec.RunID != c.RunID || rec.RunEpoch != c.Epoch || rec.PrincipalID != p.receipt.PrincipalID || rec.WorkspaceID != p.scope.WorkspaceID || proof.Parent != c.ParentID || proof.Revision != p.revision {
		return c, p3Stale()
	}
	a := hostapi.RecoveryChildAuthorizeRequest{Scope: p.scope, ParentID: c.ParentID, RunID: c.RunID, RunEpoch: strconv.FormatInt(c.Epoch, 10), SubjectRevision: p.revision, Action: runtime.ChildResume, ConfirmWorktreeDigest: c.ConfirmWorktreeDigest}
	b, err := json.Marshal(a)
	if err != nil || canonicalIntentDigest(rec.Method, b, proof.Required) != rec.IntentDigest {
		return c, p3Stale()
	}
	c.CommandID = session.NativeCommandID(rec, p.incarnation)
	if c.CommandID != proof.Native {
		return c, p3Stale()
	}
	state, err := h.engine.NativeChildGrant(ctx, c, true)
	if err != nil || state != "recorded" {
		return c, p3Stale()
	}
	return c, nil
}
func p3Result(action, stage string, r runtime.ChildRecoveryResult) hostapi.RecoveryResultFact {
	out := hostapi.RecoveryResultFact{Action: action, Stage: stage, ResultSessionID: r.SessionID, FaultDebit: r.FaultDebit}
	if stage == "admitted" && r.RunID != "" && r.Epoch > 0 {
		out.ResultRunID = r.RunID
		out.ResultEpoch = strconv.FormatInt(r.Epoch, 10)
	}
	return out
}
func handleRecoveryChildDecision(ctx context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	p := h.p3
	a := p.request.(*hostapi.RecoveryChildDecisionRequest)
	unknown := hostapi.RecoveryChildDecisionResult{State: "unknown"}
	rec, err := h.p3Receipt(ctx, a.Command)
	if err != nil || rec.SessionID != p.scope.SessionID || rec.PrincipalID != h.cc.ClientID || rec.WorkspaceID != h.workspaceID || rec.RunEpoch < 1 {
		return unknown, nil
	}
	m, ok := hostapi.LookupMethod(rec.Method)
	if !ok || m.Since != "1.5" || m.Kind != hostapi.KindCommand {
		return unknown, nil
	}
	proof, bound := p3Binding(rec)
	if !bound || proof.Parent != p.parent {
		return unknown, nil
	}
	required := append(p3Conjunction(m.Name), m.Capability)
	required = append(required, proof.Required...)
	generation, _ := ctx.Value(callGrantKey{}).(uint64)
	release, err := h.holdGrantGeneration(ctx, p.method.Capability, generation, required...)
	if err != nil {
		return nil, err
	}
	defer release()
	p.required = append(p.required, required...)
	if rec.Phase == session.HostReceiptRejected || rec.Method == hostapi.MethodRecoveryChildReconcile {
		return unknown, nil
	}
	p.revalidate = func(ctx context.Context) error {
		again, err := h.p3Receipt(ctx, a.Command)
		if err != nil || again.IntentDigest != rec.IntentDigest || again.Phase != rec.Phase || again.Disposition != rec.Disposition || again.ResultJSON != rec.ResultJSON {
			return p3Stale()
		}
		return nil
	}
	n := session.NativeCommandID(rec, p.incarnation)
	out := hostapi.RecoveryChildDecisionResult{State: "proven"}
	switch rec.Method {
	case hostapi.MethodRecoveryChildInspect, hostapi.MethodRecoveryChildReview:
		r, err := h.engine.NativeChildHistoricalInspection(ctx, p.parent, rec.SessionID, rec.RunID, rec.RunEpoch, n)
		if err != nil {
			if errors.Is(err, session.ErrNotFound) {
				return unknown, nil
			}
			return nil, h.p3Error(err)
		}
		if r.CommandID != n {
			return unknown, nil
		}
		obs := p3Observation(r)
		out.Inspection = &obs
	case hostapi.MethodRecoveryChildAuthorize:
		state, err := h.engine.NativeChildGrant(ctx, runtime.ChildRecoveryCommand{CommandID: n, ParentID: p.parent, ChildID: rec.SessionID, RunID: rec.RunID, Epoch: rec.RunEpoch, Action: runtime.ChildResume}, false)
		if err != nil {
			return nil, h.p3Error(err)
		}
		if state == "unknown" {
			return unknown, nil
		}
		out.Grant = &hostapi.RecoveryGrantFact{Authorization: a.Command, State: state}
	case hostapi.MethodRecoveryChildRecover:
		if !p3ID.MatchString(proof.Native) {
			return unknown, nil
		}
		n = proof.Native
		action, stage, r, err := h.engine.NativeChildRecoveryDecision(ctx, n, p.parent, rec.SessionID, rec.RunID, rec.RunEpoch)
		if err != nil {
			return nil, h.p3Error(err)
		}
		if stage == "unknown" {
			return unknown, nil
		}
		cap := hostapi.CapExecutionIntent
		if action == runtime.ChildAbandon {
			cap = hostapi.CapStopRun
		}
		if !slices.Contains(required, cap) {
			return unknown, nil
		}
		fact := p3Result(action, stage, r)
		out.Recovery = &fact
		p.successor = r.SessionID
	default:
		return unknown, nil
	}
	return out, nil
}

// Unique command keys are allocated by the existing receipt path before the
// native function can observe a grant. No second scheduler or execution loop.
func (h *callEnv) performD10(ctx context.Context) (any, error) {
	p := h.p3
	child := p.scope.SessionID
	gen, _ := ctx.Value(callGrantKey{}).(uint64)
	release, err := h.holdGrantGeneration(ctx, p.method.Capability, gen, p.required...)
	if err != nil {
		return nil, err
	}
	defer release()
	if err := h.recheckP3(ctx); err != nil {
		return nil, err
	}
	if err := h.pinSubject(ctx); err != nil {
		return nil, err
	}
	if p.method.Name != hostapi.MethodRecoveryChildReconcile {
		p.native = session.NativeCommandID(p.receipt, p.incarnation)
	}
	var reply any
	switch a := p.request.(type) {
	case *hostapi.RecoveryChildInspectRequest:
		h.markEffectInProgress()
		r, err := h.engine.InspectNativeChildEffect(ctx, p.parent, child, runtime.ChildInspectionCommand{SubjectRevision: p.revision, CommandID: p.native, RunID: p.run, RunEpoch: p.epoch, ExecutionID: a.ExecutionID})
		if err != nil {
			return nil, h.p3Error(err)
		}
		if r.Observation == "closed" {
			reply = hostapi.RecoveryChildInspectResult{Observation: "closed", Decision: "closed", Reason: "child_completed"}
		} else {
			obs := p3Observation(r)
			reply = hostapi.RecoveryChildInspectResult{Stored: true, Record: &obs}
		}
	case *hostapi.RecoveryChildReviewRequest:
		h.markEffectInProgress()
		r, err := h.engine.ReviewNativeChildEffectCAS(ctx, p.parent, child, runtime.ChildInspectionReview{SubjectRevision: p.revision, CommandID: p.native, RunID: p.run, RunEpoch: p.epoch, InspectionID: a.InspectionID, Disposition: a.Disposition}, a.ExecutionID, a.ExpectedEvidenceDigest, a.ExpectedReviewID)
		if err != nil {
			return nil, h.p3Error(err)
		}
		reply = hostapi.RecoveryChildReviewResult{Record: p3Observation(r)}
	case *hostapi.RecoveryChildReconcileRequest:
		h.markEffectInProgress()
		r, err := h.engine.ReconcileNativeChildExpected(ctx, p.parent, child, p.run, p.epoch, p.revision)
		if err != nil {
			return nil, h.p3Error(err)
		}
		v := hostapi.RecoveryChildReconcileResult{SessionID: child, RunID: p.run, RunEpoch: a.RunEpoch, Status: r.Status, Decision: r.Decision}
		if r.Decision == runtime.ChildReconciled || r.Decision == runtime.ChildNeedsInspection {
			v.AppendedToolRows = &r.AppendedToolRows
			v.UnknownRequests = &r.UnknownRequests
			v.UnknownExecutions = &r.UnknownExecutions
		}
		reply = v
	case *hostapi.RecoveryChildAuthorizeRequest:
		c := runtime.ChildRecoveryCommand{CommandID: p.native, ParentID: p.parent, ChildID: child, RunID: p.run, Epoch: p.epoch, Action: runtime.ChildResume, ConfirmWorktreeDigest: a.ConfirmWorktreeDigest}
		h.markEffectInProgress()
		if err := h.supervisor.AuthorizeNativeChildRecoveryExpected(ctx, c, p.revision); err != nil {
			return nil, h.p3Error(err)
		}
		reply = hostapi.RecoveryChildAuthorizeResult{Authorization: hostapi.RecoveryCommandRef{CommandNamespace: p.receipt.Namespace, CommandID: p.receipt.CommandID}, Decision: "recorded", Action: runtime.ChildResume}
	case *hostapi.RecoveryChildRecoverRequest:
		if h.quiescing.Load() {
			return nil, hostapi.NewError(hostapi.CodeServerDraining, "")
		}
		c := runtime.ChildRecoveryCommand{CommandID: p.native, ParentID: p.parent, ChildID: child, RunID: p.run, Epoch: p.epoch, Action: a.Action, ConfirmWorktreeDigest: a.ConfirmWorktreeDigest}
		if a.Authorization != nil {
			c, err = h.p3GrantCommand(ctx, c, *a.Authorization)
			if err != nil {
				return nil, err
			}
		}
		if err := h.pinP3NativeReceipt(ctx, c.CommandID); err != nil {
			return nil, err
		}
		h.markEffectInProgress()
		r, err := h.supervisor.RecoverNativeChildExpected(ctx, c, p.revision, a.Authorization != nil)
		if err != nil {
			// Once a command (even an unlaunched reservation) exists, no
			// subsequent error may turn its Host receipt into a refusal.
			_, stage, _, lookupErr := h.engine.NativeChildRecoveryDecision(context.WithoutCancel(ctx), c.CommandID, p.parent, child, p.run, p.epoch)
			if lookupErr != nil || stage != "unknown" {
				h.markEffectCommitted(child, "")
			}
			return nil, h.p3Error(err)
		}
		stage := "admitted"
		if a.Action == runtime.ChildAbandon {
			stage = "abandoned"
		} else if r.RunID == "" {
			stage = "reserved"
		}
		p.successor = r.SessionID
		reply = hostapi.RecoveryChildRecoverResult{Result: p3Result(c.Action, stage, r)}
	default:
		return nil, p3Invalid()
	}
	h.markEffectCommitted(child, "")
	if err := h.checkPostEffectHook(p.method.Name); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return reply, nil
}
func handleRecoveryChildInspect(ctx context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	return h.performD10(ctx)
}
func handleRecoveryChildReview(ctx context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	return h.performD10(ctx)
}
func handleRecoveryChildReconcile(ctx context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	return h.performD10(ctx)
}
func handleRecoveryChildAuthorize(ctx context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	return h.performD10(ctx)
}
func handleRecoveryChildRecover(ctx context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	return h.performD10(ctx)
}
