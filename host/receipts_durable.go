package host

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

// mutationEffect tracks the pre-effect -> in-progress -> committed side-effect barrier for one
// durable workspace IPC mutation so an error occurring after a side effect started or committed is
// NEVER misrepresented as phase='rejected' (WP-B2).
type mutationEffect struct {
	inProgress  bool
	committed   bool
	sessionID   string
	disposition string
	apply       *session.HostCommandReceipt
}

func (h *callEnv) markEffectInProgress() {
	if h != nil && h.effect != nil {
		h.effect.inProgress = true
	}
}

func (h *callEnv) markEffectCommitted(sessionID, disposition string) {
	if h != nil && h.effect != nil {
		h.effect.inProgress = true
		h.effect.committed = true
		if sessionID != "" {
			h.effect.sessionID = sessionID
		}
		if disposition != "" {
			h.effect.disposition = disposition
		}
	}
}

func (h *callEnv) checkPostEffectHook(method string) error {
	if h != nil && h.WorkspaceFacade != nil && h.WorkspaceFacade.testPostEffectHook != nil {
		return h.WorkspaceFacade.testPostEffectHook(method)
	}
	return nil
}

// isProvablyPreEffectError reports whether err is a known deterministic refusal that happens
// before any irreversible state write commits (validation, CAS conflict, permission, missing row).
func isProvablyPreEffectError(ctx context.Context, err error) bool {
	if err == nil {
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
	switch {
	case errors.Is(err, session.ErrNotFound),
		errors.Is(err, session.ErrRunSuperseded),
		errors.Is(err, runtime.ErrRunHeld),
		errors.Is(err, runtime.ErrApprovalStale),
		errors.Is(err, runtime.ErrAcceptanceStale),
		errors.Is(err, runtime.ErrSpecUnapproved),
		errors.Is(err, runtime.ErrNoFingerprint),
		errors.Is(err, runtime.ErrUnknownCheck),
		errors.Is(err, runtime.ErrNoWorkflow),
		errors.Is(err, runtime.ErrUnknownWorkflowGate),
		errors.Is(err, runtime.ErrWorkflowGateNotHuman),
		errors.Is(err, runtime.ErrWorkflowGateNotPending),
		errors.Is(err, runtime.ErrToolPolicyConflict),
		errors.Is(err, runtime.ErrToolPolicySourceChanged),
		errors.Is(err, runtime.ErrToolPolicyInvalid),
		errors.Is(err, runtime.ErrWorktreeBusy),
		errors.Is(err, runtime.ErrWorktreeDirty),
		errors.Is(err, runtime.ErrWorktreeUnapplied),
		errors.Is(err, runtime.ErrWorktreeIgnored),
		errors.Is(err, runtime.ErrWorktreeBorrowed),
		errors.Is(err, runtime.ErrWorktreeOwnership):
		return true
	}
	return false
}

// maybeRotateSaturatedDaemonNamespace checks whether a daemon-issued command namespace reached the
// store's MaxActiveReceiptsPerNamespace cap after a terminal workspace commit and, if so, retires
// and rotates it in lockstep across global_receipts.db and lumencortex.db (WP-B1).
func (f *WorkspaceFacade) maybeRotateSaturatedDaemonNamespace(ctx context.Context, cc *CallContext, ns string) {
	if cc == nil || cc.RetireDaemonNamespace == nil || !strings.HasPrefix(ns, "gns_") {
		return
	}
	bg := context.WithoutCancel(ctx)
	sat, err := f.engine.ActiveHostNamespaceSaturated(bg, ns)
	if err != nil || !sat {
		return
	}
	if _, rotated, rerr := cc.RetireDaemonNamespace(bg, ns); rerr == nil && rotated {
		_ = f.engine.SyncHostNamespace(bg, ns, cc.ClientID, f.workspaceID, session.HostNamespaceRetired)
	}
}

// durableFlight serializes concurrent in-process duplicate IPC mutations targeting the same
// (namespace, commandID) so only one goroutine runs while duplicates wait and observe the exact
// committed durable receipt (P2-ENG-02).
type durableFlight struct {
	mu     sync.Mutex
	active map[string]*flightCall
}

type flightCall struct {
	done chan struct{}
}

func (df *durableFlight) acquire(ctx context.Context, key string) (release func(), err error) {
	for {
		df.mu.Lock()
		if df.active == nil {
			df.active = make(map[string]*flightCall)
		}
		if existing, ok := df.active[key]; ok {
			df.mu.Unlock()
			select {
			case <-existing.done:
				continue
			case <-ctx.Done():
				return nil, hostapi.NewError(hostapi.CodeOutcomeUnknown, "the command is still being admitted; read its receipt again")
			}
		}
		fc := &flightCall{done: make(chan struct{})}
		df.active[key] = fc
		df.mu.Unlock()
		return func() {
			df.mu.Lock()
			delete(df.active, key)
			close(fc.done)
			df.mu.Unlock()
		}, nil
	}
}

func canonicalCommandRequiredCaps(meta *hostapi.IPCCommandMeta) ([]string, error) {
	if meta == nil || len(meta.RequiredCapabilities) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(meta.RequiredCapabilities))
	for _, c := range meta.RequiredCapabilities {
		trimmed := strings.TrimSpace(c)
		if trimmed == "" || len(trimmed) > maxCommandID || trimmed != c {
			return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "command.requiredCapabilities entries must be non-empty 1-128 byte capability names")
		}
		out = append(out, trimmed)
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// canonicalIntentPreimage is the exact canonical byte string whose digest binds an intent to its
// method, payload (sans transport envelope fields) and required-capability conjunction.
func canonicalIntentPreimage(method string, raw json.RawMessage, requiredCaps []string) []byte {
	var body []byte
	var obj map[string]any
	// Do not alias two adjacent int64 CAS operands through float64. Keep
	// canonicalization of all prior versions byte-for-byte compatible.
	var err error
	if hostapi.IsV16WP3Method(method) || hostapi.IsV17Method(method) {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		err = dec.Decode(&obj)
	} else {
		err = json.Unmarshal(raw, &obj)
	}
	if err == nil && obj != nil {
		delete(obj, "commandNamespace")
		if method != hostapi.MethodWorktreesResolveApply {
			delete(obj, "commandId") // resolveApply's commandId is the original obligation
		}
		if method == hostapi.MethodWorktreesVerifyAndApply || method == hostapi.MethodWorktreesResolveApply {
			// Reconnection rotates the attachment. P4 checks the current one and
			// the original physical checkout separately from the durable intent.
			delete(obj, "attachmentId")
		}
		if method == hostapi.MethodRecoveryChildAuthorize || method == hostapi.MethodRecoveryChildRecover {
			if v, ok := obj["confirmWorktreeDigest"]; ok && v == "" {
				delete(obj, "confirmWorktreeDigest")
			}
		}
		body, _ = json.Marshal(obj)
	} else {
		body = raw
	}
	var pre []byte
	pre = append(pre, method...)
	pre = append(pre, '\n')
	pre = append(pre, body...)
	if len(requiredCaps) > 0 {
		pre = append(pre, "\nrequired:"...)
		pre = append(pre, strings.Join(requiredCaps, ",")...)
	}
	return pre
}

func canonicalIntentDigest(method string, raw json.RawMessage, requiredCaps []string) string {
	sum := sha256.Sum256(canonicalIntentPreimage(method, raw, requiredCaps))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func (f *WorkspaceFacade) activeDurableNamespace(ctx context.Context, cc *CallContext) string {
	if cc != nil && cc.HandshakeNamespace != "" {
		return cc.HandshakeNamespace
	}
	if cc == nil || strings.TrimSpace(cc.ClientID) == "" {
		return ""
	}
	ns, err := f.engine.EnsureActiveHostNamespace(ctx, cc.ClientID, f.workspaceID)
	if err != nil {
		return ""
	}
	return ns.Namespace
}

func (f *WorkspaceFacade) continuityInfo(ctx context.Context, namespace, principalID string) (WorkspaceContinuityInfo, error) {
	seq, err := f.engine.HostReceiptContinuitySeq(ctx, namespace)
	if err != nil {
		return WorkspaceContinuityInfo{}, err
	}
	return WorkspaceContinuityInfo{
		Namespace:     namespace,
		PrincipalID:   principalID,
		WorkspaceID:   f.workspaceID,
		StoreID:       f.engine.HostReceiptStoreID(),
		DBIncarnation: f.engine.StateInfo().DBIncarnation,
		CurrentSeq:    seq,
	}, nil
}

// syncNamespaceFromDaemon ensures that a daemon-issued principal namespace is mirrored into the
// workspace SQLite host_command_namespaces table ONLY when external continuity proof confirms the
// workspace database has not been restored to an older backup or rebuilt (P2-FINAL-01).
func (f *WorkspaceFacade) syncNamespaceFromDaemon(ctx context.Context, cc *CallContext, namespace string) error {
	_, err := f.verifyDaemonNamespace(ctx, cc, namespace)
	return err
}

// verifyDaemonNamespace reports verified pruned history separately from other
// refusals. Every refusal, including known prune, still blocks business commands.
func (f *WorkspaceFacade) verifyDaemonNamespace(ctx context.Context, cc *CallContext, namespace string) (pruned bool, err error) {
	if cc == nil {
		return false, nil
	}
	var status, activeNS string
	switch {
	case cc.WorkspaceContinuity != nil:
		info, ierr := f.continuityInfo(ctx, namespace, cc.ClientID)
		if ierr != nil {
			return false, f.mapError(ierr)
		}
		status, activeNS, err = cc.WorkspaceContinuity.Verify(ctx, info)
	case cc.ResolveDaemonNamespace != nil:
		status, activeNS, err = cc.ResolveDaemonNamespace(ctx, namespace)
	default:
		return false, nil
	}
	if err != nil {
		if errors.Is(err, session.ErrHostNamespaceUnknown) {
			// Fail closed locally as well so a stale active mirror can never survive.
			_ = f.engine.RetireHostNamespaceIfPresent(context.WithoutCancel(ctx), namespace, cc.ClientID, f.workspaceID)
			if activeNS == "" {
				activeNS = f.activeDurableNamespace(ctx, cc)
			}
			return errors.Is(err, session.ErrHostNamespacePruned), reconcile(activeNS)
		}
		if errors.Is(err, session.ErrHostReceiptForbidden) {
			return false, hostapi.NewError(hostapi.CodePermissionDenied, "command namespace belongs to another client")
		}
		return false, f.mapError(err)
	}
	if status == session.HostNamespaceActive || status == session.HostNamespaceRetired {
		if serr := f.engine.SyncHostNamespace(ctx, namespace, cc.ClientID, f.workspaceID, status); serr != nil {
			return false, f.mapDurableReceiptError(ctx, cc, serr)
		}
	}
	return false, nil
}

// reconcileRetiredDaemonNamespaces synchronizes verified globally-retired (or fenced/pruned)
// daemon namespaces into this workspace DB's local mirror table and triggers bounded retired-row GC
// without deleting unresolved/protected receipts or loosening hard storage caps (SOL-P2-INC-02).
func (f *WorkspaceFacade) reconcileRetiredDaemonNamespaces(ctx context.Context, cc *CallContext) (int, error) {
	if cc == nil || cc.WorkspaceContinuity == nil {
		return 0, nil
	}
	activeGns, err := f.engine.ActiveSyncedHostNamespaces(ctx, f.workspaceID)
	if err != nil || len(activeGns) == 0 {
		return 0, err
	}
	retiredNS, err := cc.WorkspaceContinuity.FilterRetiredNamespaces(ctx, f.workspaceID, activeGns)
	if err != nil || len(retiredNS) == 0 {
		return 0, err
	}
	return f.engine.RetireHostNamespaces(context.WithoutCancel(ctx), f.workspaceID, retiredNS)
}

// reserveWithContinuity performs pre-effect durable command reservation coupled to the external
// Global Control Receipt Domain continuity protocol (P2-FINAL-01):
//  1. Verify external continuity (fails closed with RECONCILIATION_REQUIRED on restore/rebuild/crash).
//  2. Check existing workspace receipt first so authorized replays/reconciliations never bump seq.
//  3. For genuinely new commands:
//     a) BeginReserve durably bumps pending_seq in global_receipts.db BEFORE workspace reserve.
//     b) ReserveHostReceiptWithContinuity atomically inserts 'reserved' + bumps workspace seq.
//     On capacity rejection, reconcile verified globally-retired local mirrors once (SOL-P2-INC-02).
//     c) ConfirmReserve durably bumps committed_seq in global_receipts.db BEFORE any side effect.
func (f *WorkspaceFacade) reserveWithContinuity(ctx context.Context, cc *CallContext, baseRec session.HostCommandReceipt) (*session.HostCommandReceipt, bool, error) {
	continuous := cc != nil && cc.WorkspaceContinuity != nil
	legacyDelete := cc != nil && cc.HostAPIMinor < 12 && baseRec.Method == hostapi.MethodDeleteSession
	if continuous {
		f.continuityMu.Lock()
		defer f.continuityMu.Unlock()
	}

	if err := f.syncNamespaceFromDaemon(ctx, cc, baseRec.Namespace); err != nil {
		return nil, false, err
	}

	// Check existing command receipt BEFORE touching external pending_seq so replays on active or
	// retired namespaces reconcile cleanly without advancing continuity state.
	if continuous || legacyDelete {
		cur, gerr := f.engine.GetHostReceipt(ctx, baseRec.Namespace, baseRec.CommandID, baseRec.PrincipalID, baseRec.WorkspaceID)
		if gerr == nil {
			if cur.PrincipalID != baseRec.PrincipalID {
				return nil, false, f.mapDurableReceiptError(ctx, cc, session.ErrHostReceiptForbidden)
			}
			if cur.WorkspaceID != baseRec.WorkspaceID || cur.Method != baseRec.Method || cur.IntentDigest != baseRec.IntentDigest {
				return nil, false, f.mapDurableReceiptError(ctx, cc, session.ErrHostReceiptConflict)
			}
			return &cur, false, nil
		}
		if !errors.Is(gerr, session.ErrHostReceiptNotFound) {
			return nil, false, f.mapDurableReceiptError(ctx, cc, gerr)
		}
	}
	// Only a fresh delete needs an executor check. Do it before reserving a
	// command ID, not in the effect guard: Core retires the peer before that guard.
	if legacyDelete {
		if err := f.deleteExecutorAccess(ctx, baseRec.SessionID, cc.HostAPIMinor); err != nil {
			return nil, false, f.mapError(err)
		}
	}
	if !continuous {
		existing, created, err := f.engine.ReserveHostReceipt(ctx, baseRec)
		if err != nil {
			if errors.Is(err, session.ErrHostNamespaceSaturated) {
				return nil, false, f.rotateSaturatedNamespace(ctx, cc, baseRec)
			}
			return nil, false, f.mapDurableReceiptError(ctx, cc, err)
		}
		return existing, created, nil
	}

	reconciledOnce := false
	coordinatedReclaims := 0
	for {
		info, err := f.continuityInfo(ctx, baseRec.Namespace, baseRec.PrincipalID)
		if err != nil {
			return nil, false, f.mapError(err)
		}
		expectedSeq, err := cc.WorkspaceContinuity.BeginReserve(ctx, info)
		if err != nil {
			if errors.Is(err, session.ErrHostNamespaceUnknown) {
				_ = f.engine.RetireHostNamespaceIfPresent(context.WithoutCancel(ctx), baseRec.Namespace, baseRec.PrincipalID, f.workspaceID)
				return nil, false, reconcile("")
			}
			return nil, false, f.mapDurableReceiptError(ctx, cc, err)
		}

		existing, created, newSeq, rerr := f.engine.ReserveHostReceiptWithContinuity(ctx, baseRec, expectedSeq)
		if rerr != nil {
			// Only roll back external pending_seq when workspace reservation provably refused admission
			// without writing a row (e.g. capacity limit, conflict, retired/unknown namespace). On any
			// ambiguous I/O or cancellation error, leave pending_seq advanced so recovery fails closed.
			if errors.Is(rerr, session.ErrHostReceiptConflict) ||
				errors.Is(rerr, session.ErrHostNamespaceUnknown) ||
				errors.Is(rerr, session.ErrHostReceiptForbidden) ||
				errors.Is(rerr, session.ErrHostReceiptCapacityExceeded) {
				cc.WorkspaceContinuity.AbortReserve(context.WithoutCancel(ctx), info, expectedSeq)
			}
			switch {
			case errors.Is(rerr, session.ErrHostNamespaceSaturated):
				// P2INC-OPUS-F02: whatever filled the namespace (startIntent, delete, outcome-unknown or
				// encode-failure settlements), the next new command rotates it through the authority.
				return nil, false, f.rotateSaturatedNamespace(ctx, cc, baseRec)
			case errors.Is(rerr, session.ErrHostStoreCapacityExceeded):
				// SOL-P2-INC-02: if stale local mirrors of externally retired global namespaces are still
				// marked active in the workspace DB, reconcile verified retirements once and retry
				// pre-effect admission without loosening hard caps or deleting unresolved rows.
				if !reconciledOnce {
					reconciledOnce = true
					if retired, recErr := f.reconcileRetiredDaemonNamespaces(ctx, cc); recErr == nil && retired > 0 {
						continue
					}
				}
				// P2INC-OPUS-F05: the store reclaimed what it could itself; the remaining reclaimable
				// history sits in daemon-issued namespaces, which only the authority may rotate.
				if coordinatedReclaims < maxCoordinatedReclaims {
					coordinatedReclaims++
					progress, ownFresh, ownRotated, recErr := f.reclaimDaemonNamespace(ctx, cc, baseRec.Namespace)
					if recErr != nil {
						return nil, false, hostapi.NewError(hostapi.CodeUnavailable, "durable receipt reclaim could not be coordinated; retry the same command")
					}
					if ownRotated {
						return nil, false, reconcile(ownFresh)
					}
					if progress {
						continue
					}
				}
			}
			return nil, false, f.mapDurableReceiptError(ctx, cc, rerr)
		}
		if !created && existing != nil {
			cc.WorkspaceContinuity.AbortReserve(context.WithoutCancel(ctx), info, expectedSeq)
			return existing, false, nil
		}
		if cerr := cc.WorkspaceContinuity.ConfirmReserve(context.WithoutCancel(ctx), info, newSeq); cerr != nil {
			// Workspace reservation committed AND external pending_seq is durably recorded, but
			// ConfirmReserve failed before any business side effect began: fail closed without running
			// the business effect.
			return nil, false, hostapi.NewError(hostapi.CodeOutcomeUnknown, "failed to confirm external receipt continuity before execution; reconcile via command.receipt")
		}
		// P2INC-OPUS-F02: rotate as soon as this reservation fills the namespace, so a handshake that
		// follows already receives a usable namespace. The admitted command keeps its receipt in the
		// retired namespace (settlement and replay address rows directly). Admission-time rotation
		// above remains the guarantee when this best-effort step fails.
		f.maybeRotateSaturatedDaemonNamespace(ctx, cc, baseRec.Namespace)
		return nil, true, nil
	}
}

// maxCoordinatedReclaims bounds how many daemon-namespace victims one admission may ask the authority
// to rotate before refusing with the classified store-wide error.
const maxCoordinatedReclaims = 4

// rotateSaturatedNamespace answers a saturated-namespace refusal (P2INC-OPUS-F02). Daemon-issued
// namespaces rotate through the global authority first (lockstep for every workspace of the
// principal), then the workspace mirror is retired; workspace-local namespaces rotate in this store.
// The command was not admitted: the reply is RECONCILIATION_REQUIRED naming the fresh namespace.
// When the authority cannot rotate, the refusal fails closed and the same command may be retried.
func (f *WorkspaceFacade) rotateSaturatedNamespace(ctx context.Context, cc *CallContext, rec session.HostCommandReceipt) error {
	bg := context.WithoutCancel(ctx)
	if strings.HasPrefix(rec.Namespace, "gns_") {
		if cc == nil || cc.RetireDaemonNamespace == nil {
			return DurableCapacityError(session.ErrHostNamespaceSaturated)
		}
		fresh, _, err := cc.RetireDaemonNamespace(bg, rec.Namespace)
		if err != nil {
			return DurableCapacityError(session.ErrHostNamespaceSaturated)
		}
		// A failed mirror update is recovered by the global fence (the old namespace is retired in
		// the authority, so BeginReserve refuses it) and by SOL-P2-INC-02 reconciliation.
		_ = f.engine.RetireHostNamespaceIfPresent(bg, rec.Namespace, rec.PrincipalID, f.workspaceID)
		return reconcile(fresh)
	}
	fresh, err := f.engine.RotateHostNamespace(bg, rec.PrincipalID, f.workspaceID)
	if err != nil {
		return DurableCapacityError(session.ErrHostNamespaceSaturated)
	}
	return reconcile(fresh.Namespace)
}

// reclaimDaemonNamespace asks the namespace authority to rotate the heaviest daemon-issued namespace
// holding reclaimable history in this workspace store, then mirrors the retirement locally (global
// first, never the reverse, so a mirror can never be re-activated against a still-active authority).
// ownRotated reports that the victim was the requester's own namespace (the command must be resent in
// ownFresh).
func (f *WorkspaceFacade) reclaimDaemonNamespace(ctx context.Context, cc *CallContext, ownNamespace string) (progress bool, ownFresh string, ownRotated bool, err error) {
	if cc == nil || cc.ReclaimDaemonNamespace == nil {
		return false, "", false, nil
	}
	bg := context.WithoutCancel(ctx)
	cands, err := f.engine.HostReclaimCandidates(ctx)
	if err != nil {
		return false, "", false, err
	}
	for _, c := range cands {
		if !strings.HasPrefix(c.Namespace, "gns_") || c.WorkspaceID != f.workspaceID {
			continue
		}
		_, active, rotated, rerr := cc.ReclaimDaemonNamespace(bg, c.Namespace)
		if rerr != nil {
			return false, "", false, rerr
		}
		if !rotated {
			// Already retired (or unknown) in the authority: a stale mirror, which is SOL-P2-INC-02
			// reconciliation's job (it ran before this step). Never duplicate it here.
			continue
		}
		if _, rerr := f.engine.RetireHostNamespaces(bg, f.workspaceID, []string{c.Namespace}); rerr != nil {
			return false, "", false, rerr
		}
		if c.Namespace == ownNamespace {
			return true, active, true, nil
		}
		return true, "", false, nil
	}
	return false, "", false, nil
}

// DurableCapacityError maps a classified durable-receipt admission refusal to CAPACITY_EXCEEDED with
// a machine-readable class in Details ("namespace", "unresolved" or "store"), so a client can tell
// a saturated namespace from exhausted unresolved budget (recover by settling or acknowledging
// outcome-unknown receipts) from a store-wide bound held by unreclaimable receipts.
func DurableCapacityError(err error) *hostapi.Error {
	class, msg := "store", "durable command receipt capacity exceeded; settle or reconcile pending commands before submitting new work"
	switch {
	case errors.Is(err, session.ErrHostNamespaceSaturated):
		class, msg = "namespace", "the command namespace is full and could not be rotated now; retry the same command"
	case errors.Is(err, session.ErrHostUnresolvedCapacityExceeded):
		class, msg = "unresolved", "too many commands are in flight or have an unknown outcome; settle them or acknowledge reconciled outcome-unknown receipts before submitting new work"
	case errors.Is(err, session.ErrHostStoreCapacityExceeded):
		class = "store"
	}
	return hostapi.NewError(hostapi.CodeCapacityExceeded, msg).WithDetails(map[string]string{"capacity": class})
}

func (f *WorkspaceFacade) mapDurableReceiptError(ctx context.Context, cc *CallContext, err error) error {
	switch {
	case errors.Is(err, session.ErrHostNamespaceUnknown):
		active := f.activeDurableNamespace(ctx, cc)
		return reconcile(active)
	case errors.Is(err, session.ErrHostReceiptForbidden):
		return hostapi.NewError(hostapi.CodePermissionDenied, "command receipt belongs to another client")
	case errors.Is(err, session.ErrHostReceiptConflict):
		return hostapi.NewError(hostapi.CodeIdempotencyConflict, "commandId reused with different intent or scope")
	case errors.Is(err, session.ErrHostReceiptNotFound):
		return hostapi.NewError(hostapi.CodeNotFound, "no command with this id was received in this namespace")
	case errors.Is(err, session.ErrHostReceiptCapacityExceeded):
		return DurableCapacityError(err)
	default:
		return f.mapError(err)
	}
}

func (f *WorkspaceFacade) commandMetaOf(cc *CallContext) (namespace, commandID string, err error) {
	if cc == nil || cc.CommandMeta == nil {
		return "", "", hostapi.NewError(hostapi.CodeInvalidArgument, "command metadata (commandNamespace and commandId) is required")
	}
	ns := strings.TrimSpace(cc.CommandMeta.CommandNamespace)
	cid := strings.TrimSpace(cc.CommandMeta.CommandID)
	if ns == "" || len(ns) > maxCommandID || cid == "" || len(cid) > maxCommandID {
		return "", "", hostapi.NewError(hostapi.CodeInvalidArgument, "invalid command namespace or commandId")
	}
	return ns, cid, nil
}

func encodeSanitizedError(he *hostapi.Error) string {
	if he == nil {
		return ""
	}
	raw, err := json.Marshal(he)
	if err != nil {
		return ""
	}
	return string(raw)
}

func decodeSanitizedError(raw string) *hostapi.Error {
	if strings.TrimSpace(raw) == "" {
		return hostapi.NewError(hostapi.CodeInternal, "command was rejected")
	}
	var he hostapi.Error
	if err := json.Unmarshal([]byte(raw), &he); err != nil || he.Code == "" {
		return hostapi.NewError(hostapi.CodeInternal, "command was rejected")
	}
	return &he
}

func durableToPublicReceipt(rec session.HostCommandReceipt) hostapi.CommandReceipt {
	out := hostapi.CommandReceipt{
		CommandNamespace: rec.Namespace,
		CommandID:        rec.CommandID,
		SessionID:        rec.SessionID,
		RunID:            rec.RunID,
		Durability:       hostapi.ReceiptDurabilityDurable,
		DispositionRef:   rec.Disposition,
	}
	if rec.RunEpoch > 0 {
		out.SessionEpoch = strconv.FormatInt(rec.RunEpoch, 10)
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
		out.Error = decodeSanitizedError(rec.ErrorJSON)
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
	default:
		out.Phase = hostapi.ReceiptPhase(rec.Phase)
	}
	switch outcome {
	case "succeeded":
		out.Outcome = hostapi.OutcomeSucceeded
	case "failed":
		out.Outcome = hostapi.OutcomeFailed
	case "cancelled":
		out.Outcome = hostapi.OutcomeCancelled
	case "interrupted", "outcome_unknown":
		out.Outcome = hostapi.OutcomeUnknown
	case "waiting_gate":
		out.SettlementKind = hostapi.SettlementWaitingForApproval
	}
	if rec.Disposition == session.HostDispositionOutcomeUnknown && out.Phase == hostapi.PhaseSettled && out.Outcome == "" {
		out.Outcome = hostapi.OutcomeUnknown
	}
	if rec.Method == hostapi.MethodDebugAgentStart {
		if proof, ok := p4ProofBinding(rec); ok && len(proof.Reply) > 0 {
			var effective hostapi.EffectiveIntent
			if json.Unmarshal(proof.Reply, &effective) == nil && effective.Mode != "" {
				out.EffectiveIntent = &effective
			}
		}
	} else if rec.Method == hostapi.MethodStartIntent || rec.Method == hostapi.MethodStartExecution {
		if rec.ResultJSON != "" {
			var eff hostapi.EffectiveIntent
			if json.Unmarshal([]byte(rec.ResultJSON), &eff) == nil && eff.Mode != "" {
				out.EffectiveIntent = &eff
			}
		}
	}
	return out
}

func (f *WorkspaceFacade) encodeChecked(method string, resp any) (json.RawMessage, error) {
	if f.testEncodeHook != nil {
		if err := f.testEncodeHook(method, resp); err != nil {
			return nil, err
		}
	}
	out, err := f.encodeResponse(resp)
	if err != nil && hostapi.CodeOf(err) == hostapi.CodePayloadTooLarge && (method == hostapi.MethodHarnessState || method == hostapi.MethodAnswerHarnessPermission) {
		// JSON escaping can push a large catalog over the envelope budget.
		// Never truncate individual choices or strand a pending permission.
		if v, ok := resp.(hostapi.HarnessView); ok && len(v.ConfigOptions) > 0 {
			v.ConfigOptions = nil
			return f.encodeResponse(v)
		}
	}
	if (hostapi.IsV16WP3Method(method) || hostapi.IsV17Method(method)) && len(out) > hostapi.MaxProjectionPageBytes {
		return nil, hostapi.NewError(hostapi.CodePayloadTooLarge, "")
	}
	return out, err
}

// durableStartHost implements durable SQLite-backed execution.startIntent over daemon IPC (P2-ENG-02).
func (h *callEnv) durableStartHost(
	ctx context.Context,
	scope hostapi.Scope,
	namespace, commandID, digest, capability string,
	required []string,
	opts runtime.AgentOptions,
	limits *runtime.HostIntentLimits,
) (hostapi.CommandReceipt, error) {
	metaCaps, err := canonicalCommandRequiredCaps(h.cc.CommandMeta)
	if err != nil {
		return hostapi.CommandReceipt{}, err
	}
	// Debug starts have no nested requiredCapabilities field. Their HMAC
	// already binds the preflight union, including every caller addition.
	if len(metaCaps) > 0 && h.p4 == nil {
		if len(required) > 0 {
			paramCaps := slices.Clone(required)
			slices.Sort(paramCaps)
			paramCaps = slices.Compact(paramCaps)
			if !slices.Equal(metaCaps, paramCaps) {
				return hostapi.CommandReceipt{}, hostapi.NewError(hostapi.CodeInvalidArgument, "command.requiredCapabilities conflicts with params.requiredCapabilities")
			}
		} else {
			required = metaCaps
		}
		// Bind command.requiredCapabilities into digest so replaying startIntent with a changed
		// requiredCapabilities list returns IDEMPOTENCY_CONFLICT (Opus O05).
		sum := sha256.Sum256([]byte(digest + "\nrequired:" + strings.Join(metaCaps, ",")))
		digest = "sha256:" + hex.EncodeToString(sum[:])
	}
	// Server-mandated authority is independent of optional caller constraints.
	// Hold it at the same generation as the SQLite admission commit, including
	// when a raw client omits requiredCapabilities entirely.
	if externalHarness(opts.Harness) && !slices.Contains(required, hostapi.CapExternalHarness) {
		required = append(required, hostapi.CapExternalHarness)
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
	if strings.TrimSpace(commandID) == "" || len(commandID) > maxCommandID || strings.TrimSpace(namespace) == "" || len(namespace) > maxCommandID {
		return hostapi.CommandReceipt{}, hostapi.NewError(hostapi.CodeInvalidArgument, "invalid command identifier")
	}
	principalID := strings.TrimSpace(h.cc.ClientID)
	if principalID == "" {
		return hostapi.CommandReceipt{}, hostapi.NewError(hostapi.CodeNotAuthenticated, "missing authenticated client identity")
	}
	if externalHarness(opts.Harness) {
		if err := h.engine.ValidateHarness(opts.Harness); err != nil {
			return hostapi.CommandReceipt{}, h.mapError(err)
		}
	}
	methodName := hostapi.MethodStartExecution
	if limits != nil {
		methodName = hostapi.MethodStartIntent
	}
	if h.p4 != nil {
		methodName = h.p4.method.Name
		guard = func(effectCtx context.Context, effect func() error) error {
			// BeginRun already owns the only SQLite connection here and
			// checks session fences in that transaction. Never query the
			// store recursively from its commit guard.
			p := h.p4
			release, err := h.cc.Gate.HoldGeneration(effectCtx, capability, p.generation, p.required...)
			if err != nil {
				return wp8MapHoldError(err)
			}
			defer release()
			if h.closed.Load() || h.quiescing.Load() {
				return hostapi.NewError(hostapi.CodeServerDraining, "")
			}
			if _, err := h.cc.CheckAttachment(h.workspaceID, p.attachment); err != nil {
				return hostapi.NewError(hostapi.CodeNotFound, "")
			}
			select {
			case <-p.release:
				return hostapi.NewError(hostapi.CodeNotFound, "")
			default:
			}
			if view, err := h.workspaceView(); err != nil || !view.Trusted {
				return hostapi.NewError(hostapi.CodeWorkspaceUntrusted, "")
			}
			return effect()
		}
	}

	releaseFlight, err := h.flight.acquire(ctx, namespace+"\x00"+commandID)
	if err != nil {
		return hostapi.CommandReceipt{}, err
	}
	defer releaseFlight()

	baseRec := session.HostCommandReceipt{
		Namespace:    namespace,
		CommandID:    commandID,
		PrincipalID:  principalID,
		WorkspaceID:  h.workspaceID,
		Method:       methodName,
		IntentDigest: digest,
		SessionID:    scope.SessionID,
	}
	if h.p4 != nil {
		baseRec.ResultJSON, err = h.p4.p4Seal(nil)
		if err != nil {
			return hostapi.CommandReceipt{}, hostapi.NewError(hostapi.CodeInternal, "")
		}
	}
	existing, created, err := h.reserveWithContinuity(ctx, h.cc, baseRec)
	if err != nil {
		return hostapi.CommandReceipt{}, err
	}
	if !created && existing != nil {
		if h.p4 != nil {
			proof, ok := p4ProofBinding(*existing)
			if !ok || proof.Scope != scope || proof.CheckoutDigest != h.p4.checkoutDigest || !slices.Equal(proof.Required, required) {
				return hostapi.CommandReceipt{}, hostapi.NewError(hostapi.CodeOutcomeUnknown, "")
			}
			if err := h.checkMutationErrorAccess(ctx, capability, h.p4.generation, required...); err != nil {
				return hostapi.CommandReceipt{}, err
			}
		}
		return h.replayDurableStartReceipt(ctx, *existing, capability, required)
	}

	commitRec := baseRec
	commitRec.Phase = session.HostReceiptAdmitted
	var admitted runtime.HostRunAdmission
	var runErr error
	if h.p4 != nil {
		// The full checkout guard must run outside the transaction.
		runErr = h.recheckP4(ctx)
		if runErr == nil && methodName == hostapi.MethodDebugAgentStart && opts.Input == "" {
			runErr = h.checkP4DebugStart(ctx)
		}
	}
	if runErr == nil {
		admitted, runErr = h.supervisor.StartHostRunWithReceipt(ctx, scope.SessionID, opts, limits, &commitRec, guard, nil)
	}
	if runErr != nil && admitted.RunID == "" {
		// WP-B2 / P2-FINAL-03: verify SQLite did not already commit phase='admitted'/'settled'
		// before recording rejected. If GetHostReceipt itself fails on a non-pre-effect error,
		// fail closed with OUTCOME_UNKNOWN rather than overwriting the reserved fence to rejected.
		latest, gerr := h.engine.GetHostReceipt(context.WithoutCancel(ctx), namespace, commandID, principalID, h.workspaceID)
		if gerr == nil && (latest.Phase == session.HostReceiptAdmitted || latest.Phase == session.HostReceiptSettled || latest.Phase == session.HostReceiptTombstone) {
			pub := durableToPublicReceipt(latest)
			return hostapi.CommandReceipt{}, hostapi.NewError(hostapi.CodeOutcomeUnknown, "execution may have been admitted in Core; reconcile via command.receipt").WithDetails(pub)
		}
		if gerr != nil && !isProvablyPreEffectError(ctx, runErr) {
			return hostapi.CommandReceipt{}, hostapi.NewError(hostapi.CodeOutcomeUnknown, "execution admission outcome could not be verified; reconcile via command.receipt")
		}
		he := h.mapError(runErr)
		var refusal hostapi.StartRefusalReason
		if slices.Contains(required, hostapi.CapStartRefusals) {
			refusal = startRefusalReason(runErr, he.Code)
		}
		storedErr := he
		if refusal != "" {
			cp := *he
			storedErr = cp.WithDetails(hostapi.StartRefusalDetails{Reason: refusal})
		}
		rejectErr := h.commitRejectedReceipt(ctx, baseRec, storedErr)
		if rejectErr == nil {
			h.maybeRotateSaturatedDaemonNamespace(ctx, h.cc, namespace)
		}
		generation, _ := ctx.Value(callGrantKey{}).(uint64)
		if rejectErr == nil && refusal != "" {
			release, gerr := h.holdGrantGeneration(ctx, capability, generation, hostapi.CapStartRefusals)
			if gerr != nil {
				return hostapi.CommandReceipt{}, gerr
			}
			defer release()
			return hostapi.CommandReceipt{}, storedErr
		}
		// Revocation first, as on the other durable workspace paths: a caller whose grant changed
		// gets the revocation, never the refusal. When the refusal is not durably recorded the reply
		// is the OUTCOME_UNKNOWN the in-flight receipt supports, without the unpersisted refusal or its
		// details (NEW-OPUS-OBS-01 / NEON-P2-CONSOL-05).
		if authErr := h.checkOutboundGrant(ctx, h.cc.Gate, capability, generation, required...); authErr != nil {
			return hostapi.CommandReceipt{}, authErr
		}
		if rejectErr != nil {
			return hostapi.CommandReceipt{}, rejectErr
		}
		return hostapi.CommandReceipt{}, he
	}

	// BeginRun already atomically committed phase='admitted' with run_id and run_epoch.
	// Best-effort attach the sanitized EffectiveIntent JSON without ever downgrading phase.
	if eff := publicIntent(admitted.Effective); eff != nil {
		if effRaw, merr := json.Marshal(eff); merr == nil {
			updateRec := baseRec
			updateRec.Phase = session.HostReceiptAdmitted
			updateRec.SessionID = scope.SessionID
			updateRec.RunID = admitted.RunID
			updateRec.RunEpoch = admitted.Epoch
			updateRec.ResultJSON = string(effRaw)
			if h.p4 != nil {
				updateRec.ResultJSON, _ = h.p4.p4Seal(effRaw)
			}
			_ = h.engine.CommitHostReceipt(context.WithoutCancel(ctx), updateRec)
		}
	}
	latest, gerr := h.engine.GetHostReceipt(context.WithoutCancel(ctx), namespace, commandID, principalID, h.workspaceID)
	if gerr == nil {
		return durableToPublicReceipt(latest), nil
	}
	return hostapi.CommandReceipt{
		CommandNamespace: namespace,
		CommandID:        commandID,
		SessionID:        scope.SessionID,
		RunID:            admitted.RunID,
		SessionEpoch:     strconv.FormatInt(admitted.Epoch, 10),
		Phase:            hostapi.PhaseAdmitted,
		Durability:       hostapi.ReceiptDurabilityDurable,
		EffectiveIntent:  publicIntent(admitted.Effective),
	}, nil
}

func (h *callEnv) replayDurableStartReceipt(ctx context.Context, rec session.HostCommandReceipt, capability string, required []string) (hostapi.CommandReceipt, error) {
	if rec.Phase == session.HostReceiptRejected {
		he := decodeSanitizedError(rec.ErrorJSON)
		if slices.Contains(required, hostapi.CapStartRefusals) {
			generation, _ := ctx.Value(callGrantKey{}).(uint64)
			release, gerr := h.holdGrantGeneration(ctx, capability, generation, hostapi.CapStartRefusals)
			if gerr != nil {
				return hostapi.CommandReceipt{}, gerr
			}
			defer release()
		} else if he != nil && len(he.Details) > 0 {
			// Strip opt-in refusal details if this replay did not ask for CapStartRefusals.
			cp := *he
			cp.Details = nil
			he = &cp
		}
		return hostapi.CommandReceipt{}, he
	}
	return durableToPublicReceipt(rec), nil
}

// durableLookupReceipt serves command.receipt over daemon IPC from SQLite host_command_receipts.
func (h *callEnv) durableLookupReceipt(ctx context.Context, req hostapi.ReceiptRequest) (hostapi.CommandReceipt, error) {
	principalID := strings.TrimSpace(h.cc.ClientID)
	if principalID == "" {
		return hostapi.CommandReceipt{}, hostapi.NewError(hostapi.CodeNotAuthenticated, "missing authenticated client identity")
	}
	if strings.TrimSpace(req.CommandNamespace) == "" || strings.TrimSpace(req.CommandID) == "" {
		return hostapi.CommandReceipt{}, hostapi.NewError(hostapi.CodeInvalidArgument, "commandNamespace and commandId are required")
	}
	// If the command is currently executing in-process, wait for admission/settlement first.
	releaseFlight, err := h.flight.acquire(ctx, req.CommandNamespace+"\x00"+req.CommandID)
	if err != nil {
		return hostapi.CommandReceipt{}, err
	}
	releaseFlight()

	pruned, verr := h.verifyDaemonNamespace(ctx, h.cc, req.CommandNamespace)
	if verr != nil && !pruned {
		return hostapi.CommandReceipt{}, verr
	}
	// A verified prune permits only existing history, bound to this workspace
	// and authenticated principal. An absent control record alone never suffices.
	rec, err := h.engine.GetHostReceipt(ctx, req.CommandNamespace, req.CommandID, principalID, h.workspaceID)
	if err != nil {
		if verr != nil {
			return hostapi.CommandReceipt{}, verr
		}
		return hostapi.CommandReceipt{}, h.mapDurableReceiptError(ctx, h.cc, err)
	}
	if hostapi.IsP4Method(rec.Method) {
		m, known := hostapi.LookupMethod(rec.Method)
		if !known || !hostapi.MethodAvailableAt(m, h.cc.HostAPIMinor) || m.Kind != hostapi.KindCommand {
			return hostapi.CommandReceipt{}, hostapi.NewError(hostapi.CodeNotSupported, "")
		}
		proof, bound := p4ProofBinding(rec)
		if !bound {
			return hostapi.CommandReceipt{}, hostapi.NewError(hostapi.CodeNotFound, "")
		}
		gen, _ := ctx.Value(callGrantKey{}).(uint64)
		required := append(slices.Clone(proof.Required), m.Capability)
		slices.Sort(required)
		required = slices.Compact(required)
		release, err := h.holdGrantGeneration(ctx, m.Capability, gen, required...)
		if err != nil {
			return hostapi.CommandReceipt{}, err
		}
		defer release()
		// Session binding: the original session must still be visible, and a request-scoped
		// session filter applies exactly — even when the request carries no session at all,
		// the proof's own session is still validated.
		if req.Scope.SessionID != "" && proof.Scope.SessionID != "" && req.Scope.SessionID != proof.Scope.SessionID {
			return hostapi.CommandReceipt{}, hostapi.NewError(hostapi.CodeNotFound, "no command with this id was received for this session")
		}
		if err := h.p4SessionAccess(ctx, proof.Scope.SessionID, proof.createdSession); err != nil {
			return hostapi.CommandReceipt{}, err
		}
		// Checkout rotation invalidates the authority the original execution was admitted
		// under; the receipt stays durable truth but its conjunction is no longer live.
		if current, cerr := h.p4BoundCheckout(ctx, proof.Scope, proof.CheckoutDigest); cerr != nil || current != proof.CheckoutDigest {
			return hostapi.CommandReceipt{}, hostapi.NewError(hostapi.CodeOutcomeUnknown, "previous command execution requires reconciliation")
		}
		h.outboundReceiptCaps = append(h.outboundReceiptCaps, required...)
		h.outboundReceiptProof = &proof
	} else if strings.HasPrefix(rec.Method, "recovery.child.") {
		m, known := hostapi.LookupMethod(rec.Method)
		if !known || h.cc.HostAPIMinor < 5 || m.Kind != hostapi.KindCommand {
			return hostapi.CommandReceipt{}, hostapi.NewError(hostapi.CodeNotSupported, "")
		}
		gen, _ := ctx.Value(callGrantKey{}).(uint64)
		proof, bound := p3Binding(rec)
		required := p3Conjunction(rec.Method)
		if bound {
			required = append(required, proof.Required...)
		}
		release, err := h.holdGrantGeneration(ctx, m.Capability, gen, required...)
		if err != nil {
			return hostapi.CommandReceipt{}, err
		}
		defer release()
		// Without private parent/action binding, a retained legacy or
		// compacted receipt cannot authorize even a redacted public lookup.
		if !bound || rec.Method == hostapi.MethodRecoveryChildRecover &&
			!slices.Contains(required, hostapi.CapExecutionIntent) &&
			!slices.Contains(required, hostapi.CapStopRun) {
			return hostapi.CommandReceipt{}, p3Hidden()
		}
		for _, id := range []string{proof.Parent, rec.SessionID} {
			if err := h.engine.HostSessionAccess(ctx, id); err != nil {
				return hostapi.CommandReceipt{}, h.p3Error(err)
			}
		}
		if req.Scope.SessionID != "" && rec.SessionID != "" && req.Scope.SessionID != rec.SessionID {
			return hostapi.CommandReceipt{}, p3Hidden()
		}
		h.outboundReceiptCaps = append(required, m.Capability)
	} else if req.Scope.SessionID != "" && rec.SessionID != "" && req.Scope.SessionID != rec.SessionID {
		return hostapi.CommandReceipt{}, hostapi.NewError(hostapi.CodeNotFound, "no command with this id was received for this session")
	}
	out := durableToPublicReceipt(rec)
	if rec.Method == hostapi.MethodWorktreesVerifyAndApply && rec.Disposition == session.HostDispositionOutcomeUnknown && h.outboundReceiptProof != nil {
		if v, ok := pendingApplyView(*h.outboundReceiptProof); ok {
			out.DispositionRef = hostapi.MethodWorktreesResolveApply + ":" + v.State + ":" + v.ProofDigest
		}
	}
	// Receipt lookup is not an opt-in request for the command's structured refusal details.
	if out.Error != nil && len(out.Error.Details) > 0 && (rec.Method == hostapi.MethodStartIntent || rec.Method == hostapi.MethodStartExecution || rec.Method == hostapi.MethodDeleteSession || strings.HasPrefix(rec.Method, "recovery.child.")) {
		cp := *out.Error
		cp.Details = nil
		out.Error = &cp
	}
	return out, nil
}

// Deletion must be able to resume a privacy purge even after the source is
// fenced or the root row has been removed. Check only the executor binding;
// Core distinguishes a missing session from an outstanding cleanup obligation.
func (f *WorkspaceFacade) deleteExecutorAccess(ctx context.Context, sid string, minor int) error {
	err := f.executorAccess(ctx, sid, minor)
	if errors.Is(err, session.ErrNotFound) {
		return nil
	}
	return err
}

// callDurableDeleteSession executes session.delete over daemon IPC with pre-effect reservation
// (before job-cancel/worktree-cleanup) and atomic tombstone commit inside privacy deletion (P2-ENG-02).
func (f *WorkspaceFacade) callDurableDeleteSession(
	ctx context.Context,
	env *callEnv,
	request json.RawMessage,
	grant uint64,
	reqCaps []string,
	write func(out json.RawMessage, receipt *hostapi.CommandReceipt) error,
) error {
	var req hostapi.DeleteSessionRequest
	opts, reqCaps, wantConfirm, err := env.prepareDelete(request, &req, reqCaps)
	if err != nil {
		return err
	}
	guard, err := env.mutationGuard(ctx, hostapi.CapSessionsDelete, req.Scope, true, reqCaps...)
	if err != nil {
		return err
	}
	for _, name := range reqCaps {
		if err := env.checkCapabilityStatus(name, true); err != nil {
			return err
		}
	}
	ns, cid, err := f.commandMetaOf(env.cc)
	if err != nil {
		return err
	}
	principalID := strings.TrimSpace(env.cc.ClientID)
	if principalID == "" {
		return hostapi.NewError(hostapi.CodeNotAuthenticated, "missing authenticated client identity")
	}
	digest := canonicalIntentDigest(hostapi.MethodDeleteSession, request, reqCaps)

	releaseFlight, err := f.flight.acquire(ctx, ns+"\x00"+cid)
	if err != nil {
		return err
	}
	defer releaseFlight()

	baseRec := session.HostCommandReceipt{
		Namespace:    ns,
		CommandID:    cid,
		PrincipalID:  principalID,
		WorkspaceID:  f.workspaceID,
		Method:       hostapi.MethodDeleteSession,
		IntentDigest: digest,
		SessionID:    req.Scope.SessionID,
	}
	existing, created, err := f.reserveWithContinuity(ctx, env.cc, baseRec)
	if err != nil {
		return err
	}
	if !created && existing != nil {
		return f.deliverReplayedMutation(ctx, env, hostapi.CapSessionsDelete, grant, reqCaps, *existing, write)
	}

	tombRec := baseRec
	tombRec.Phase = session.HostReceiptTombstone
	tombRec.Outcome = "succeeded"
	res, delErr := f.engine.DeleteHostSessionWithReceipt(ctx, req.Scope.SessionID, opts, guard, &tombRec)
	if delErr != nil {
		he := f.mapError(delErr)
		// WP-B2 / P2-FINAL-03: Check whether SQLite already committed the privacy fence
		// (admitted/tombstone) or a post-job-cancel/worktree-cleanup outcome_unknown receipt before
		// a later step failed; if so, NEVER downgrade the receipt to rejected, never fabricate
		// unpersisted receipt fields, and prioritize revocation (PERMISSION_DENIED, zero disclosure).
		latest, gerr := f.engine.GetHostReceipt(context.WithoutCancel(ctx), ns, cid, principalID, f.workspaceID)
		if gerr == nil {
			switch latest.Phase {
			case session.HostReceiptAdmitted, session.HostReceiptTombstone:
				aerr := f.engine.AttachHostReceiptDisposition(context.WithoutCancel(ctx), ns, cid, session.HostDispositionCleanupPending)
				if authErr := f.checkOutboundGrant(ctx, env.cc.Gate, hostapi.CapSessionsDelete, grant, reqCaps...); authErr != nil {
					return authErr
				}
				if aerr != nil {
					return hostapi.NewError(hostapi.CodeOutcomeUnknown, "session deletion committed, and durable receipt disposition update failed; reconcile via command.receipt")
				}
				latest.Disposition = session.HostDispositionCleanupPending
				pub := durableToPublicReceipt(latest)
				return hostapi.NewError(hostapi.CodeOutcomeUnknown, "session deletion committed, but post-delete cleanup reported an error; reconcile via command.receipt").WithDetails(pub)
			case session.HostReceiptSettled:
				if authErr := f.checkOutboundGrant(ctx, env.cc.Gate, hostapi.CapSessionsDelete, grant, reqCaps...); authErr != nil {
					return authErr
				}
				pub := durableToPublicReceipt(latest)
				return hostapi.NewError(hostapi.CodeOutcomeUnknown, "session deletion began irreversible side effects before failing; reconcile via command.receipt").WithDetails(pub)
			}
		}
		// A still-reserved row is not proof of pre-effect failure: the runtime's attempt to
		// advance it after an irreversible effect may have failed. Only the recorded cleanup
		// stage can authorize a rejection; otherwise leave the row for reconciliation.
		if !runtime.ClassifyCleanupError(delErr).ProvablyPreEffect {
			if authErr := f.checkOutboundGrant(ctx, env.cc.Gate, hostapi.CapSessionsDelete, grant, reqCaps...); authErr != nil {
				return authErr
			}
			return hostapi.NewError(hostapi.CodeOutcomeUnknown, "session deletion outcome could not be verified; reconcile via command.receipt")
		}
		if wantConfirm {
			if details, ok := worktreeRefusalDetails(delErr, he.Code); ok {
				he = he.WithDetails(details)
			}
		}
		rejectErr := f.commitRejectedReceipt(ctx, baseRec, he)
		if rejectErr == nil {
			f.maybeRotateSaturatedDaemonNamespace(ctx, env.cc, ns)
		}
		if authErr := f.checkOutboundGrant(ctx, env.cc.Gate, hostapi.CapSessionsDelete, grant, reqCaps...); authErr != nil {
			return authErr
		}
		if rejectErr != nil {
			return rejectErr
		}
		return he
	}

	delView := deleteSessionView(res)
	out, encErr := f.encodeChecked(hostapi.MethodDeleteSession, delView)
	if encErr != nil {
		// V12-04 / P2-FINAL-03: deletion already committed and purged; persist tombstone with
		// outcome_unknown disposition and NEVER overwrite to rejected or leak to a revoked client.
		tombRec.Disposition = session.HostDispositionOutcomeUnknown
		_ = f.engine.CommitHostReceipt(context.WithoutCancel(ctx), tombRec)
		if authErr := f.checkOutboundGrant(ctx, env.cc.Gate, hostapi.CapSessionsDelete, grant, reqCaps...); authErr != nil {
			return authErr
		}
		return hostapi.NewError(hostapi.CodeOutcomeUnknown, "session deletion committed, but response encoding failed; reconcile via command.receipt")
	}

	tombRec.ResultJSON = string(out)
	if cerr := f.engine.CommitHostReceipt(context.WithoutCancel(ctx), tombRec); cerr != nil {
		// P2-FINAL-03 / Opus O02: deletion already committed, but final tombstone receipt commit
		// failed. Never ignore the write error or fabricate a settled receipt; prioritize revocation
		// (PERMISSION_DENIED, zero disclosure) and otherwise return honest OUTCOME_UNKNOWN.
		if authErr := f.checkOutboundGrant(ctx, env.cc.Gate, hostapi.CapSessionsDelete, grant, reqCaps...); authErr != nil {
			return authErr
		}
		return hostapi.NewError(hostapi.CodeOutcomeUnknown, "session deletion committed, but durable receipt settlement failed; reconcile via command.receipt")
	}
	f.maybeRotateSaturatedDaemonNamespace(ctx, env.cc, ns)
	pubReceipt := durableToPublicReceipt(tombRec)
	return f.deliverGuardedResponse(ctx, env.cc.Gate, hostapi.CapSessionsDelete, grant, reqCaps, out, &pubReceipt, write)
}

// callDurableWorkspaceMutation wraps all non-start, non-delete workspace IPC mutations with durable
// reserve -> execute -> V12-04 post-commit encode guard -> commit -> grant-guarded write.
func (f *WorkspaceFacade) callDurableWorkspaceMutation(
	ctx context.Context,
	env *callEnv,
	m hostapi.Method,
	request json.RawMessage,
	hfn handler,
	grant uint64,
	reqCaps []string,
	write func(out json.RawMessage, receipt *hostapi.CommandReceipt) error,
) error {
	ns, cid, err := f.commandMetaOf(env.cc)
	if err != nil {
		return err
	}
	principalID := strings.TrimSpace(env.cc.ClientID)
	if principalID == "" {
		return hostapi.NewError(hostapi.CodeNotAuthenticated, "missing authenticated client identity")
	}
	var digest string
	sensitive := hostapi.IsV16WP3Method(m.Name) || hostapi.IsV17Method(m.Name)
	switch m.Name {
	case hostapi.MethodTerminalWrite, hostapi.MethodTerminalControl, hostapi.MethodTerminalResize,
		hostapi.MethodTerminalClose, hostapi.MethodLSPSyncDisk,
		hostapi.MethodDebugDAPEvaluate, hostapi.MethodDebugDAPStart, hostapi.MethodDebugDAPSetBreakpoints,
		hostapi.MethodDebugAgentControl, hostapi.MethodPluginsDeclarativeAction, hostapi.MethodSessionImportCommit:
		sensitive = true
	}
	if sensitive {
		// Input-sensitive payloads — PTY input, controller authority over a live terminal, and
		// controlled file paths — are bound by a server-keyed HMAC, never an offline enumerable
		// plain digest of canonical plaintext. The HMAC input is the exact canonical digest
		// preimage INCLUDING the capability conjunction, so a replay under differing caps is a
		// conflict, never a silent replay. The keyed digest is mandatory: without it the command
		// fails closed before any effect rather than degrading to plaintext binding.
		if env.cc.SensitiveDigest == nil {
			return hostapi.NewError(hostapi.CodeNotSupported, "input-sensitive digest authority is unavailable on this transport")
		}
		digest = env.cc.SensitiveDigest(m.Name, canonicalIntentPreimage(m.Name, request, reqCaps))
		if digest == "" {
			return hostapi.NewError(hostapi.CodeNotSupported, "input-sensitive digest authority is unavailable on this transport")
		}
	} else {
		digest = canonicalIntentDigest(m.Name, request, reqCaps)
	}
	reqSessionID := extractRequestSessionID(request)

	releaseFlight, err := f.flight.acquire(ctx, ns+"\x00"+cid)
	if err != nil {
		return err
	}
	defer releaseFlight()

	baseRec := session.HostCommandReceipt{
		Namespace:    ns,
		CommandID:    cid,
		PrincipalID:  principalID,
		WorkspaceID:  f.workspaceID,
		Method:       m.Name,
		IntentDigest: digest,
		SessionID:    reqSessionID,
	}
	if env.p3 != nil {
		baseRec.RunID, baseRec.RunEpoch = env.p3.run, env.p3.epoch
		if m.Name != hostapi.MethodRecoveryChildRecover && m.Name != hostapi.MethodRecoveryChildReconcile {
			env.p3.native = session.NativeCommandID(baseRec, env.p3.incarnation)
		}
		meta, err := env.p3.seal(nil)
		if err != nil {
			return hostapi.NewError(hostapi.CodeInternal, "")
		}
		baseRec.ResultJSON = meta
		env.p3.receipt = baseRec
	}
	if env.p4 != nil {
		// Reserve the private proof atomically with the row: scope, exact conjunction and pinned
		// checkout digest are bound before any effect runs, and preserved on failure.
		meta, err := env.p4.p4Seal(nil)
		if err != nil {
			return hostapi.NewError(hostapi.CodeInternal, "")
		}
		baseRec.ResultJSON = meta
	}
	if m.Name == hostapi.MethodWorktreesVerifyAndApply || m.Name == hostapi.MethodWorktreesResolveApply {
		return env.callApply(ctx, baseRec, write)
	}
	existing, created, err := f.reserveWithContinuity(ctx, env.cc, baseRec)
	if err != nil {
		return err
	}
	if !created && existing != nil {
		if env.recheckP4Mutation() {
			if m.Name == hostapi.MethodSessionCreateWithContext {
				env.p4.createdSession = existing.SessionID
			}
			if err := env.checkMutationErrorAccess(ctx, m.Capability, grant, reqCaps...); err != nil {
				return err
			}
		}
		return f.deliverReplayedMutation(ctx, env, m.Capability, grant, reqCaps, *existing, write)
	}

	if m.Name == hostapi.MethodWorktreesResolveDispatchHold {
		return env.resolveTargetHold(ctx, baseRec, write)
	}
	env.effect = &mutationEffect{}
	var resp any
	var execErr error
	if hostapi.IsV16WP3Method(m.Name) || hostapi.IsV17Method(m.Name) {
		resp, execErr = env.executeTracked(ctx, request, hfn)
	} else {
		resp, execErr = hfn(ctx, env, request)
	}
	if execErr != nil {
		// WP-B2: Never falsely settle a command as 'rejected' once an irreversible side effect
		// committed or entered an ambiguous write phase (e.g. post-commit read-back error,
		// context cancellation during commit, or storage/IO ambiguity).
		if env.effect.committed || (env.effect.inProgress && !isProvablyPreEffectError(ctx, execErr) && !p3RecoverCapacityRefusal(ctx, m.Name, execErr)) {
			disp := env.effect.disposition
			if disp == "" {
				disp = session.HostDispositionOutcomeUnknown
			}
			outcome := "outcome_unknown"
			if env.effect.committed && disp == session.HostDispositionCleanupPending {
				outcome = "succeeded"
			}
			unkRec := baseRec
			unkRec.ResultJSON = "" // preserve the most recent binding on the reserved row
			if env.p4 != nil && env.p4.v17 != nil {
				unkRec.ResultJSON, _ = env.p4.p4Seal(nil)
			}
			unkRec.Phase = session.HostReceiptSettled
			unkRec.Outcome = outcome
			unkRec.Disposition = disp
			if env.effect.sessionID != "" {
				unkRec.SessionID = env.effect.sessionID
			}
			cerr := f.engine.CommitHostReceipt(context.WithoutCancel(ctx), unkRec)
			if authErr := env.checkMutationErrorAccess(ctx, m.Capability, grant, reqCaps...); authErr != nil {
				return authErr
			}
			if cerr != nil {
				return hostapi.NewError(hostapi.CodeOutcomeUnknown, "command side effect may have committed, and durable receipt settlement failed; reconcile via command.receipt")
			}
			pub := durableToPublicReceipt(unkRec)
			return hostapi.NewError(hostapi.CodeOutcomeUnknown, "command side effect may have committed before an error occurred; reconcile via command.receipt").WithDetails(pub)
		}
		he := f.mapError(execErr)
		rejectErr := f.commitRejectedReceipt(ctx, baseRec, he)
		if rejectErr == nil {
			f.maybeRotateSaturatedDaemonNamespace(ctx, env.cc, ns)
		}
		if authErr := env.checkMutationErrorAccess(ctx, m.Capability, grant, reqCaps...); authErr != nil {
			return authErr
		}
		if rejectErr != nil {
			return rejectErr
		}
		return he
	}

	out, encErr := f.encodeChecked(m.Name, resp)
	if env.p3 != nil && encErr == nil {
		encErr = ctx.Err()
	}
	if encErr != nil {
		// V12-04 / P2-FINAL-03: Core mutation ALREADY committed; preserve settled truth with
		// outcome_unknown disposition and NEVER overwrite to rejected or disclose to revoked client.
		unknownRec := baseRec
		unknownRec.ResultJSON = "" // preserve the most recent binding on the reserved row
		unknownRec.Phase = session.HostReceiptSettled
		unknownRec.Outcome = "succeeded"
		if env.p4 != nil && env.p4.v17 != nil {
			unknownRec.Outcome = "outcome_unknown"
			unknownRec.ResultJSON, _ = env.p4.p4Seal(nil)
		}
		unknownRec.Disposition = session.HostDispositionOutcomeUnknown
		if sid := extractResponseSessionID(resp); sid != "" {
			unknownRec.SessionID = sid
		} else if env.effect.sessionID != "" {
			unknownRec.SessionID = env.effect.sessionID
		}
		_ = f.engine.CommitHostReceipt(context.WithoutCancel(ctx), unknownRec)
		if authErr := env.checkMutationErrorAccess(ctx, m.Capability, grant, reqCaps...); authErr != nil {
			return authErr
		}
		return hostapi.NewError(hostapi.CodeOutcomeUnknown, "command committed in Core, but response encoding failed; reconcile via command.receipt")
	}

	settledRec := baseRec
	settledRec.Phase = session.HostReceiptSettled
	settledRec.Outcome = "succeeded"
	settledRec.ResultJSON = string(out)
	if env.p4 != nil {
		reply := out
		if m.Name == hostapi.MethodDebugDAPEvaluate {
			// An adapter may echo the expression verbatim. A live result is
			// not a replayable value or a valid future variables reference.
			reply = mustMarshalP4(hostapi.DebugDAPEvaluateResult{Omitted: true})
		}
		var sealed string
		var sealErr error
		if hostapi.IsV17Method(m.Name) {
			reply, sealErr = v17ReceiptReply(resp)
		} else if hostapi.IsV16WP3Method(m.Name) {
			reply, sealErr = wp3ReceiptReply(resp)
		}
		if sealErr == nil {
			sealed, sealErr = env.p4.p4Seal(reply)
		}
		if sealErr != nil {
			settledRec.Outcome = "outcome_unknown"
			settledRec.ResultJSON = ""
			settledRec.Disposition = session.HostDispositionOutcomeUnknown
			_ = f.engine.CommitHostReceipt(context.WithoutCancel(ctx), settledRec)
			if authErr := f.checkOutboundGrant(ctx, env.cc.Gate, m.Capability, grant, reqCaps...); authErr != nil {
				return authErr
			}
			return hostapi.NewError(hostapi.CodeOutcomeUnknown, "")
		}
		settledRec.ResultJSON = sealed
	}
	if env.p3 != nil {
		sealed, sealErr := env.p3.seal(out)
		if sealErr != nil {
			settledRec.Outcome = "outcome_unknown"
			settledRec.ResultJSON = ""
			settledRec.Disposition = session.HostDispositionOutcomeUnknown
			_ = f.engine.CommitHostReceipt(context.WithoutCancel(ctx), settledRec)
			if authErr := f.checkOutboundGrant(ctx, env.cc.Gate, m.Capability, grant, reqCaps...); authErr != nil {
				return authErr
			}
			return hostapi.NewError(hostapi.CodeOutcomeUnknown, "")
		}
		settledRec.ResultJSON = sealed
	}
	if sid := extractResponseSessionID(resp); sid != "" {
		settledRec.SessionID = sid
	} else if env.effect.sessionID != "" {
		settledRec.SessionID = env.effect.sessionID
	}
	if cerr := f.engine.CommitHostReceipt(context.WithoutCancel(ctx), settledRec); cerr != nil {
		// P2-FINAL-03 (SOL-P2-F03): Core side effect ALREADY committed, but durable receipt write
		// failed. Keep the durable 'reserved' row & replay fence intact, never return INTERNAL or
		// attach unpersisted settled receipt details, and return PERMISSION_DENIED (zero disclosure)
		// if the client's authorization was revoked concurrently.
		if authErr := env.checkMutationErrorAccess(ctx, m.Capability, grant, reqCaps...); authErr != nil {
			return authErr
		}
		return hostapi.NewError(hostapi.CodeOutcomeUnknown, "command committed in Core, but durable receipt settlement failed; reconcile via command.receipt")
	}
	f.maybeRotateSaturatedDaemonNamespace(ctx, env.cc, ns)
	pubReceipt := durableToPublicReceipt(settledRec)
	return f.deliverGuardedResponse(ctx, env.cc.Gate, m.Capability, grant, reqCaps, out, &pubReceipt, env.p3GuardedWrite(ctx, write))
}

// A recovery capacity error is pre-effect only when performD10 has not marked
// the effect committed (it does so if native lookup finds a record or is ambiguous).
func p3RecoverCapacityRefusal(ctx context.Context, method string, err error) bool {
	he, ok := hostapi.AsError(err)
	return ctx.Err() == nil && method == hostapi.MethodRecoveryChildRecover && ok && he.Code == hostapi.CodeCapacityExceeded
}

// commitRejectedReceipt durably settles a provably pre-effect refusal as 'rejected'. When that write
// fails, the reservation stays in flight (restart recovery settles it outcome_unknown and replay
// answers OUTCOME_UNKNOWN), so the caller must not answer with a refusal the durable record does not
// hold: the returned error is the OUTCOME_UNKNOWN to send after the outbound grant check
// (NEW-OPUS-OBS-01 / NEON-P2-CONSOL-05, the workspace form of the global P2INC-OPUS-F04 rule).
func (f *WorkspaceFacade) commitRejectedReceipt(ctx context.Context, rec session.HostCommandReceipt, he *hostapi.Error) error {
	rec.Phase = session.HostReceiptRejected
	rec.ErrorJSON = encodeSanitizedError(he)
	if f.testRejectCommitHook != nil {
		f.testRejectCommitHook(rec.Method)
	}
	if err := f.engine.CommitHostReceipt(context.WithoutCancel(ctx), rec); err != nil {
		return hostapi.NewError(hostapi.CodeOutcomeUnknown, "the command was refused, but its durable receipt could not be settled; reconcile via command.receipt")
	}
	return nil
}

func (f *WorkspaceFacade) deliverReplayedMutation(
	ctx context.Context,
	env *callEnv,
	capability string,
	grant uint64,
	reqCaps []string,
	rec session.HostCommandReceipt,
	write func(out json.RawMessage, receipt *hostapi.CommandReceipt) error,
) error {
	switch rec.Phase {
	case session.HostReceiptRejected:
		if authErr := f.checkOutboundGrant(ctx, env.cc.Gate, capability, grant, reqCaps...); authErr != nil {
			return authErr
		}
		if env.p3 != nil {
			if err := env.recheckP3(ctx); err != nil {
				return err
			}
		}
		return decodeSanitizedError(rec.ErrorJSON)
	case session.HostReceiptSettled, session.HostReceiptTombstone:
		if env.p3 != nil {
			if authErr := f.checkOutboundGrant(ctx, env.cc.Gate, capability, grant, reqCaps...); authErr != nil {
				return authErr
			}
			if err := env.recheckP3(ctx); err != nil {
				return err
			}
		}
		if rec.Disposition != "" || strings.TrimSpace(rec.ResultJSON) == "" {
			if authErr := f.checkOutboundGrant(ctx, env.cc.Gate, capability, grant, reqCaps...); authErr != nil {
				return authErr
			}
			pub := durableToPublicReceipt(rec)
			return hostapi.NewError(hostapi.CodeOutcomeUnknown, "previous command execution requires reconciliation").
				WithDetails(pub)
		}
		pub := durableToPublicReceipt(rec)
		if env.p4 != nil {
			proof, ok := p4ProofOpen(rec)
			// A replay is authorized only under the original scope, checkout identity and
			// capability conjunction; anything else is a conflict, never a silent replay.
			if !ok || proof.Scope != env.p4.scope || proof.CheckoutDigest != env.p4.checkoutDigest ||
				!slices.Equal(proof.Required, env.p4.required) {
				return hostapi.NewError(hostapi.CodeIdempotencyConflict, "a different command already uses this id")
			}
			if authErr := f.checkOutboundGrant(ctx, env.cc.Gate, capability, grant, reqCaps...); authErr != nil {
				return authErr
			}
			if err := env.recheckP4(ctx); err != nil {
				return err
			}
			return f.deliverGuardedResponse(ctx, env.cc.Gate, capability, grant, reqCaps, proof.Reply, &pub, env.p4GuardedWrite(ctx, write))
		}
		if env.p3 != nil {
			proof, ok := p3Open(rec)
			if !ok || proof.Parent != env.p3.parent || proof.Revision != env.p3.revision {
				return hostapi.NewError(hostapi.CodeOutcomeUnknown, "")
			}
			if rec.Method == hostapi.MethodRecoveryChildRecover {
				var v hostapi.RecoveryChildRecoverResult
				if json.Unmarshal(proof.Reply, &v) != nil || v.Result.ResultSessionID == "" {
					return hostapi.NewError(hostapi.CodeOutcomeUnknown, "")
				}
				env.p3.successor = v.Result.ResultSessionID
			}
			return f.deliverGuardedResponse(ctx, env.cc.Gate, capability, grant, reqCaps, proof.Reply, &pub, env.p3GuardedWrite(ctx, write))
		}
		return f.deliverGuardedResponse(ctx, env.cc.Gate, capability, grant, reqCaps, json.RawMessage(rec.ResultJSON), &pub, write)
	default:
		if authErr := f.checkOutboundGrant(ctx, env.cc.Gate, capability, grant, reqCaps...); authErr != nil {
			return authErr
		}
		if env.p3 != nil {
			if err := env.recheckP3(ctx); err != nil {
				return err
			}
		}
		pub := durableToPublicReceipt(rec)
		return hostapi.NewError(hostapi.CodeOutcomeUnknown, "command is not yet settled; read its receipt again").
			WithDetails(pub)
	}
}

func (h *callEnv) recheckP4Mutation() bool {
	return h.p4 != nil && (h.p4.v17 != nil || hostapi.IsV16WP3Method(h.p4.method.Name) ||
		h.p4.sessionID != "" && h.cc.HostAPIMinor < 12)
}

// An error can carry a public receipt. Recheck the original scope under the
// grant hold even on failure, without cancelling durable settlement itself.
func (h *callEnv) checkMutationErrorAccess(ctx context.Context, capability string, grant uint64, required ...string) error {
	if !h.recheckP4Mutation() {
		return h.checkOutboundGrant(ctx, h.cc.Gate, capability, grant, required...)
	}
	ctx = context.WithoutCancel(ctx)
	release, err := h.cc.Gate.HoldGeneration(ctx, capability, grant, required...)
	if err != nil {
		return h.mapError(err)
	}
	defer release()
	return h.recheckP4(ctx)
}

func (f *WorkspaceFacade) checkOutboundGrant(ctx context.Context, gate *GrantGate, capability string, grant uint64, required ...string) error {
	if gate == nil {
		return nil
	}
	unlock, err := gate.HoldGeneration(context.WithoutCancel(ctx), capability, grant, required...)
	if err != nil {
		return f.mapError(err)
	}
	unlock()
	return nil
}

func (f *WorkspaceFacade) deliverGuardedResponse(
	ctx context.Context,
	gate *GrantGate,
	capability string,
	grant uint64,
	required []string,
	out json.RawMessage,
	receipt *hostapi.CommandReceipt,
	write func(out json.RawMessage, receipt *hostapi.CommandReceipt) error,
) error {
	unlock, err := gate.HoldGeneration(ctx, capability, grant, required...)
	if err != nil {
		return f.mapError(err)
	}
	defer unlock()
	if write != nil {
		return write(out, receipt)
	}
	return nil
}

func extractRequestSessionID(raw json.RawMessage) string {
	var env struct {
		Scope struct {
			SessionID string `json:"sessionId"`
		} `json:"scope"`
	}
	if json.Unmarshal(raw, &env) == nil {
		return env.Scope.SessionID
	}
	return ""
}

func extractResponseSessionID(resp any) string {
	switch v := resp.(type) {
	case hostapi.SessionView:
		return v.SessionID
	case hostapi.SessionPresentationPatched:
		return v.SessionID
	case hostapi.DeleteSessionResult:
		return v.SessionID
	case hostapi.CheckAcceptanceView:
		return v.SessionID
	case hostapi.WorkflowView:
		return v.SessionID
	}
	return ""
}
