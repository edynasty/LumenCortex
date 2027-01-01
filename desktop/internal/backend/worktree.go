package backend

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

type SessionRuntime = lcx.SessionRuntime
type RuntimeOwner = lcx.RuntimeOwner
type WorktreeConflict = lcx.WorktreeConflict
type WorktreeHandoffPlan = lcx.WorktreeHandoffPlan
type WorktreeApplyResult = lcx.WorktreeApplyResult

// WorktreeInspection embeds Core's worktree inspection and stamps Desktop's immutable workspace
// owner identity (canonical workspace, generation, inspection token) so subsequent DeleteSession
// and RemoveSessionWorktree calls fail closed if the active workspace or checkout drifted (R3-SOL-07).
type WorktreeInspection struct {
	lcx.WorktreeInspection
	Incomplete            bool   `json:"incomplete,omitempty"`
	Workspace             string `json:"workspace,omitempty"`
	WorkspaceGeneration   uint64 `json:"workspaceGeneration,omitempty"`
	InspectionToken       string `json:"inspectionToken,omitempty"`
	RemoveInspectionToken string `json:"removeInspectionToken,omitempty"`
}

// WorktreeCleanup carries Core's cleanup choice plus Desktop's immutable target-owner binding
// (R3-SOL-07): expected workspace, generation, checkout identity, operation ("delete"/"remove"),
// inspection token, and — for a removal that could touch an owner's checkout — the inspected HEAD and
// status digest. Verified under Runtime.mu.RLock() before any Host/Engine mutation.
//
// The confirmed identity, HEAD and status digest must match the Host inspection. Desktop also
// refuses a discard for any non-owner target, including local sessions where Core would not use it.
type WorktreeCleanup struct {
	KeepBranch                  bool             `json:"keepBranch,omitempty"`
	Discard                     *WorktreeDiscard `json:"discard,omitempty"`
	ExpectedWorkspace           string           `json:"expectedWorkspace,omitempty"`
	ExpectedWorkspaceGeneration uint64           `json:"expectedWorkspaceGeneration,omitempty"`
	ExpectedCheckoutIdentity    string           `json:"expectedCheckoutIdentity,omitempty"`
	ExpectedOperation           string           `json:"expectedOperation,omitempty"`
	InspectionToken             string           `json:"inspectionToken,omitempty"`
	ExpectedHead                string           `json:"expectedHead,omitempty"`
	ExpectedStatusDigest        string           `json:"expectedStatusDigest,omitempty"`
}

// expectation carries only facts in the Host inspection. Core's borrower
// expectation is limited to role/branch; a borrower has no cleanup witness of its own.
func (in WorktreeInspection) expectation() *hostapi.WorktreeExpectation {
	exp := &hostapi.WorktreeExpectation{RuntimeKind: in.RuntimeKind, Role: in.Role, Branch: in.Branch}
	if in.Role != lcx.WorktreeBorrower {
		exp.CheckoutIdentity, exp.Head, exp.StatusDigest = in.CheckoutIdentity, in.Head, in.StatusDigest
	}
	if in.Role == lcx.WorktreeOwner && in.Exists {
		hasIgnored := len(in.IgnoredFiles) != 0
		exp.HasIgnored = &hasIgnored
	}
	return exp
}

func (c WorktreeCleanup) hasAnyBinding() bool {
	return c.ExpectedWorkspace != "" ||
		c.ExpectedWorkspaceGeneration != 0 ||
		c.ExpectedCheckoutIdentity != "" ||
		c.ExpectedOperation != "" ||
		c.InspectionToken != "" ||
		c.ExpectedHead != "" ||
		c.ExpectedStatusDigest != ""
}

// HasRequiredBinding reports whether all mandatory target-owner binding fields are populated.
func (c WorktreeCleanup) HasRequiredBinding() bool {
	return c.ExpectedWorkspace != "" &&
		c.ExpectedWorkspaceGeneration != 0 &&
		c.ExpectedOperation != "" &&
		c.InspectionToken != ""
}

type worktreeInspectionRecord struct {
	workspace  string
	generation uint64
	host       *hostAdapter
	sessionID  string
	operation  string
	// inspection is Core's answer at issue time, kept whole so a destructive dispatch can compare the
	// target it was confirmed against with the target observed immediately before the mutation.
	inspection WorktreeInspection
	// issued is the inspection sequence the token was issued at. reread reports that a Core
	// inspection started after issued observed the same target; a read that observed a different
	// target removes the record instead (bindWorktreeInspection, OPUS-R5-D01). A Delete that accepts
	// the confirmation clears reread, so every Delete needs a read of its own (consumeRereadConfirmation).
	issued uint64
	reread bool
}

const maxWorktreeInspections = 256

// worktreeObservationMark returns the inspection sequence before a Core read of a worktree starts.
// Every record issued at or before the mark existed when the read began, so the read saw the target no
// earlier than that record's own inspection did.
func (r *Runtime) worktreeObservationMark() uint64 {
	r.inspectionMu.Lock()
	defer r.inspectionMu.Unlock()
	return r.inspectionSeq
}

// bindWorktreeInspection stamps Core's inspection with the owner and issues its delete and remove
// tokens. observedAfter is the worktreeObservationMark taken before Core produced the inspection.
//
// The inspection is also compared with each earlier record of the same session and owner that was
// issued before the read started (OPUS-R5-D01). A target that differs from the confirmed one removes
// that record, so the confirmation can no longer reach a destructive call; an unchanged target marks
// it reread. A record issued after the read started is left alone: the read may predate it. Records of
// another owner keep the R3-SOL-07 rule: a different checkout identity invalidates them.
func (r *Runtime) bindWorktreeInspection(pin workspacePin, sessionID string, inspection WorktreeInspection, observedAfter uint64) WorktreeInspection {
	r.inspectionMu.Lock()
	defer r.inspectionMu.Unlock()
	if r.worktreeInspections == nil {
		r.worktreeInspections = make(map[string]worktreeInspectionRecord)
	}
	for key, existing := range r.worktreeInspections {
		if existing.sessionID != sessionID {
			continue
		}
		if existing.workspace != pin.workspace || existing.generation != pin.generation || existing.host != pin.host {
			if existing.inspection.CheckoutIdentity != inspection.CheckoutIdentity {
				delete(r.worktreeInspections, key)
			}
			continue
		}
		if existing.issued > observedAfter {
			continue
		}
		if worktreeIdentityDrift(existing.inspection, inspection) != nil {
			delete(r.worktreeInspections, key)
			continue
		}
		existing.reread = true
		r.worktreeInspections[key] = existing
	}
	if len(r.worktreeInspections) > maxWorktreeInspections-2 {
		clear(r.worktreeInspections)
	}
	issue := func(operation string) string {
		r.inspectionSeq++
		token := fmt.Sprintf("wtinsp-%d-%d", pin.generation, r.inspectionSeq)
		r.worktreeInspections[token] = worktreeInspectionRecord{
			workspace: pin.workspace, generation: pin.generation, host: pin.host,
			sessionID: sessionID, operation: operation, inspection: inspection, issued: r.inspectionSeq,
		}
		return token
	}
	inspection.Workspace, inspection.WorkspaceGeneration = pin.workspace, pin.generation
	inspection.InspectionToken, inspection.RemoveInspectionToken = issue("delete"), issue("remove")
	return inspection
}

func (r *Runtime) invalidateWorktreeInspectionsForSession(sessionIDs ...string) {
	if len(sessionIDs) == 0 {
		return
	}
	r.inspectionMu.Lock()
	defer r.inspectionMu.Unlock()
	if len(r.worktreeInspections) == 0 {
		return
	}
	targets := make(map[string]struct{}, len(sessionIDs))
	for _, id := range sessionIDs {
		if id != "" {
			targets[id] = struct{}{}
		}
	}
	for key, existing := range r.worktreeInspections {
		if _, match := targets[existing.sessionID]; match {
			delete(r.worktreeInspections, key)
		}
	}
}

func (r *Runtime) lookupWorktreeInspection(token string) (worktreeInspectionRecord, bool) {
	r.inspectionMu.Lock()
	defer r.inspectionMu.Unlock()
	rec, ok := r.worktreeInspections[token]
	return rec, ok
}

func (r *Runtime) clearWorktreeInspections() {
	r.inspectionMu.Lock()
	defer r.inspectionMu.Unlock()
	if r.worktreeInspections != nil {
		clear(r.worktreeInspections)
	}
}

type WorktreeDiscard = lcx.WorktreeDiscard
type WorktreeCleanupResult = lcx.WorktreeCleanupResult
type DeleteSessionResult = lcx.DeleteSessionResult
type SessionDependent = lcx.SessionDependent

const (
	RuntimeLocal    = lcx.RuntimeLocal
	RuntimeWorktree = lcx.RuntimeWorktree
)

// CreateSessionWithRuntime creates a thread with its context attachments and, for a worktree runtime,
// gives it its own worktree (SR-06): worktrees.preflight verifies the base before anything is written,
// session.createWithContext writes the session, and worktrees.attach provisions its worktree. One
// workspace owner (generation, Host, attachment) is pinned for the whole intent (R3 E), so no step
// reaches another project after a switch.
func (r *Runtime) CreateSessionWithRuntime(ctx context.Context, goal string, paths []string, runtimeKind, base string) (Session, error) {
	return r.createSessionWithRuntime(ctx, goal, paths, runtimeKind, base, "", nil)
}

// CreateHarnessSession binds the executor as part of the original create, never as a later patch.
func (r *Runtime) CreateHarnessSession(ctx context.Context, goal string, paths []string, runtimeKind, base, harness string, generation uint64) (Session, error) {
	return r.createSessionWithRuntime(ctx, goal, paths, runtimeKind, base, harness, &generation)
}

func (r *Runtime) createSessionWithRuntime(ctx context.Context, goal string, paths []string, runtimeKind, base, harness string, expected *uint64) (Session, error) {
	if harness == "lcx" {
		harness = ""
	}
	if harness != "" && !externalHarness(harness) {
		return Session{}, errInvalidHarness
	}
	runtimeKind = strings.TrimSpace(runtimeKind)
	if runtimeKind == "" {
		runtimeKind = RuntimeLocal
	}
	if runtimeKind != RuntimeLocal && runtimeKind != RuntimeWorktree {
		return Session{}, errors.New("invalid session runtime")
	}
	pin, err := r.pinHarnessWorkspace(expected)
	if err != nil {
		return Session{}, err
	}
	if harness != "" {
		if err := pin.host.supported(hostapi.CapExternalHarness); err != nil {
			return Session{}, err
		}
	}
	if err := composerFits(goal, ""); err != nil {
		return Session{}, err
	}
	if len(paths) > maxContextPaths {
		return Session{}, fmt.Errorf("too many context paths (max %d)", maxContextPaths)
	}
	// Core takes workspace-relative paths only; an absolute or escaping path is resolved (or refused)
	// against the pinned workspace here, as the page's picker already does.
	paths, err = normalizeContextPaths(pin.workspace, paths)
	if err != nil {
		return Session{}, err
	}
	h := pin.host
	if runtimeKind == RuntimeWorktree {
		if _, err := h.client.WorktreesPreflight(ctx, hostapi.WorktreesPreflightRequest{Scope: h.client.Workspace(), AttachmentID: pin.attachmentID, Base: base}); err != nil {
			return Session{}, err
		}
		if r.worktreeCreateStageHook != nil {
			r.worktreeCreateStageHook("after_preflight")
		}
	}
	if !r.ownsWorkspacePin(pin) {
		return Session{}, ErrWorkspaceChanged
	}
	view, _, err := h.client.SessionCreateWithContext(ctx, h.command("session-create"), hostapi.SessionCreateWithContextRequest{
		Scope: h.client.Workspace(), AttachmentID: pin.attachmentID, Goal: goal, ContextPaths: paths, Harness: harness,
	})
	if err != nil {
		if isHostCode(err, hostapi.CodePayloadTooLarge) {
			return Session{}, fmt.Errorf("%w (%w)", ErrGoalTooLarge, err)
		}
		return Session{}, err
	}
	created := Session{ID: view.SessionID, Kind: "thread", Goal: goal, Harness: harness}
	if runtimeKind == RuntimeLocal {
		return r.createdRowPinned(ctx, pin, created), nil
	}
	if r.worktreeCreateStageHook != nil {
		r.worktreeCreateStageHook("after_create")
	}

	r.mu.RLock()
	if r.host == nil || r.generation != pin.generation || r.host != pin.host {
		r.mu.RUnlock()
		// Session was already persisted on workspace A before switching/closing: preserve its real
		// ID and explicit WorktreeError without touching workspace B or retrying creation (R3 E).
		created.WorktreeError = ErrWorkspaceChanged.Error()
		return created, nil
	}
	_, _, attachErr := h.client.WorktreesAttach(ctx, h.command("worktree-attach"), hostapi.WorktreesAttachRequest{
		Scope: h.client.Session(created.ID), AttachmentID: pin.attachmentID, Base: base,
	})
	row, rowErr := h.sessionRow(ctx, created.ID)
	r.mu.RUnlock()
	if rowErr != nil {
		row = created
	}
	if attachErr != nil {
		// SR-06: Core already persisted `created`, so never return an empty Session with an error
		// (which Wails drops over the bridge and leads callers to create duplicate sessions). Return
		// the persisted identity with an explicit WorktreeError so the UI navigates to the thread,
		// does not treat it as worktree-ready, and does not auto-start a local run.
		row.WorktreeError = attachErr.Error()
		return row, nil
	}
	return row, nil
}

// Worktree cleanup and session deletion are enforced by Core (ADR-0005): the run lock,
// the cross-process worktree lease, ownership and the cleanup matrix. The adapter
// only classifies Core's typed refusals for the UI; it keeps no guard of its own.

// WorktreeRefusal is a cleanup or deletion Core refused before writing anything.
// Code is one of the WorktreeRefusal* constants; Inspection is Core's fresh view of
// what would have been lost, when it has one.
type WorktreeRefusal struct {
	Code       string              `json:"code"`
	Message    string              `json:"message"`
	Inspection *WorktreeInspection `json:"inspection,omitempty"`
	Dependents []SessionDependent  `json:"dependents,omitempty"`
}

const (
	WorktreeRefusalDirty               = "dirty"
	WorktreeRefusalUnapplied           = "unapplied"
	WorktreeRefusalIgnored             = "ignored"
	WorktreeRefusalOwnership           = "ownership"
	WorktreeRefusalBorrowed            = "borrowed"
	WorktreeRefusalStale               = "stale"
	WorktreeRefusalBusy                = "busy"
	WorktreeRefusalRunHeld             = "runHeld"
	WorktreeRefusalDependents          = "dependents"
	WorktreeRefusalRegistrationPending = string(hostapi.WorktreeRefusalRegistrationPending)
	WorktreeRefusalAutoMoveUnsupported = string(hostapi.WorktreeRefusalAutoMoveUnsupported)
	// WorktreeRefusalRefused is the Host's generic refusal of a deletion (PRECONDITION_FAILED): a
	// dependent session, a worktree no longer in the inspected state, an unapplied or ignored change,
	// an uncertain binding or a background job still running. The Host does not say which (DT04-CR-11),
	// so the page reads Core's inspection again instead of naming a reason.
	WorktreeRefusalRefused = "refused"
)

// WorktreeCleanupOutcome holds exactly one of Result and Refusal.
type WorktreeCleanupOutcome struct {
	Result  *WorktreeCleanupResult `json:"result,omitempty"`
	Refusal *WorktreeRefusal       `json:"refusal,omitempty"`
}

// DeleteSessionOutcome holds exactly one of Result and Refusal.
type DeleteSessionOutcome struct {
	Result  *DeleteSessionResult `json:"result,omitempty"`
	Refusal *WorktreeRefusal     `json:"refusal,omitempty"`
}

// staleTargetRefusal turns Desktop's own pre-dispatch stop into the typed refusal the cleanup dialog
// already acts on: nothing was written, and the user must review the current state and choose again.
// A stale stop is not a failure (no mutation was attempted and none is pending), so it is reported as
// a refusal with the WorktreeRefusalStale code instead of an opaque error the page could only print.
// Every other error stays an error.
func staleTargetRefusal(outcomeErr error) (*WorktreeRefusal, bool) {
	if !errors.Is(outcomeErr, ErrDeleteTargetStale) {
		return nil, false
	}
	return &WorktreeRefusal{Code: WorktreeRefusalStale, Message: outcomeErr.Error()}, true
}

// validateWorktreeTargetLocked verifies Desktop's end-to-end Delete/Remove owner binding while
// holding r.mu.RLock() so no workspace switch or Host swap can intervene before mutation (R3-SOL-07).
// Purely in-memory against the pinned owner and the immutable inspection table: the MIGRATED_HOST
// DeleteSession binding stays free of direct Engine calls.
//
// Before any mutation, refuse a confirmation that does not match the Host witness. This does not
// make Desktop's lock a Core lock: Core enforces the expectation under its own cleanup lease.
//
// The returned record is the inspection the caller was bound to (present when a token was supplied);
// callers use it to compare the target observed immediately before dispatch.
func (r *Runtime) validateWorktreeTargetLocked(
	pin workspacePin,
	sessionID string,
	operation string,
	cleanup WorktreeCleanup,
	requireBinding bool,
) (worktreeInspectionRecord, bool, error) {
	if requireBinding && !cleanup.HasRequiredBinding() {
		return worktreeInspectionRecord{}, false, fmt.Errorf("%w: missing required workspace, generation, operation, or inspection token binding", ErrDeleteTargetStale)
	}
	if !cleanup.hasAnyBinding() {
		return worktreeInspectionRecord{}, false, nil
	}
	if cleanup.ExpectedOperation != "" && cleanup.ExpectedOperation != operation {
		return worktreeInspectionRecord{}, false, fmt.Errorf("%w: operation %q does not match %q", ErrDeleteTargetStale, cleanup.ExpectedOperation, operation)
	}
	if cleanup.ExpectedWorkspace != "" && cleanup.ExpectedWorkspace != pin.workspace {
		return worktreeInspectionRecord{}, false, fmt.Errorf("%w: workspace %q does not match active %q", ErrDeleteTargetStale, cleanup.ExpectedWorkspace, pin.workspace)
	}
	if cleanup.ExpectedWorkspaceGeneration != 0 && cleanup.ExpectedWorkspaceGeneration != pin.generation {
		return worktreeInspectionRecord{}, false, fmt.Errorf("%w: workspace generation %d does not match active %d", ErrDeleteTargetStale, cleanup.ExpectedWorkspaceGeneration, pin.generation)
	}
	if cleanup.KeepBranch && cleanup.Discard != nil {
		return worktreeInspectionRecord{}, false, fmt.Errorf("%w: keepBranch and discard are mutually exclusive", ErrDeleteTargetStale)
	}
	if cleanup.InspectionToken == "" {
		return worktreeInspectionRecord{}, false, nil
	}
	rec, ok := r.lookupWorktreeInspection(cleanup.InspectionToken)
	if !ok {
		return worktreeInspectionRecord{}, false, fmt.Errorf("%w: inspection token %q is unknown or invalidated", ErrDeleteTargetStale, cleanup.InspectionToken)
	}
	if rec.workspace != pin.workspace || rec.generation != pin.generation || rec.host != pin.host || rec.sessionID != sessionID {
		return worktreeInspectionRecord{}, false, fmt.Errorf("%w: inspection token %q does not belong to active workspace/session/host owner", ErrDeleteTargetStale, cleanup.InspectionToken)
	}
	if rec.operation != operation {
		return worktreeInspectionRecord{}, false, fmt.Errorf("%w: inspection is for %q, not %q", ErrDeleteTargetStale, rec.operation, operation)
	}
	if cleanup.ExpectedCheckoutIdentity != rec.inspection.CheckoutIdentity {
		return worktreeInspectionRecord{}, false, fmt.Errorf("%w: expected checkout identity does not match the inspection", ErrDeleteTargetStale)
	}
	if err := validateInspectedCleanup(rec.inspection, cleanup); err != nil {
		return worktreeInspectionRecord{}, false, err
	}
	return rec, true, nil
}

// validateInspectedCleanup refuses a cleanup whose declared destructive intent cannot be honored for
// the target Desktop inspected. It is a compare against the identity Desktop issued, not against
// Core's current state; the pre-dispatch observation is separate (and also non-atomic).
func validateInspectedCleanup(inspected WorktreeInspection, cleanup WorktreeCleanup) error {
	owner := inspected.Role == lcx.WorktreeOwner
	if inspected.Incomplete && (owner || inspected.Role == "") {
		return fmt.Errorf("%w: the Host could not provide a complete checkout witness", ErrDeleteTargetStale)
	}
	if owner && inspected.Exists && inspected.CheckoutIdentity == "" {
		return fmt.Errorf("%w: the owner checkout's identity is not provable", ErrDeleteTargetStale)
	}
	if cleanup.ExpectedHead != "" && cleanup.ExpectedHead != inspected.Head {
		return fmt.Errorf("%w: confirmed head %q differs from inspected %q", ErrDeleteTargetStale, cleanup.ExpectedHead, inspected.Head)
	}
	if cleanup.ExpectedStatusDigest != "" && cleanup.ExpectedStatusDigest != inspected.StatusDigest {
		return fmt.Errorf("%w: confirmed status digest differs from inspected %q", ErrDeleteTargetStale, inspected.StatusDigest)
	}
	if cleanup.Discard != nil {
		// A discard destroys uncommitted work. Only an owner checkout can be discarded, and only
		// against the exact head and status digest the user was shown.
		if !owner {
			return fmt.Errorf("%w: discard requires an inspected owner checkout, not %q", ErrDeleteTargetStale, inspected.Role)
		}
		if inspected.Head == "" || inspected.StatusDigest == "" {
			return fmt.Errorf("%w: discard cannot be bound to an inspection without a head and status digest", ErrDeleteTargetStale)
		}
		if cleanup.Discard.ExpectHead != inspected.Head || cleanup.Discard.ExpectStatusDigest != inspected.StatusDigest {
			return fmt.Errorf("%w: discard names a head or status digest that differs from the inspected target", ErrDeleteTargetStale)
		}
		return nil
	}
	// Removing an existing owner checkout still needs the full witness without Discard.
	if owner && inspected.Exists && (cleanup.ExpectedHead == "" || cleanup.ExpectedStatusDigest == "") {
		return fmt.Errorf("%w: removing an existing owner checkout requires the inspected head and status digest", ErrDeleteTargetStale)
	}
	return nil
}

// worktreeIdentityDrift compares the target Core reported at inspection time with the target observed
// immediately before a destructive dispatch. Any difference is a target that is already known to have
// changed, so the caller stops before the mutation. Fields Core derives from the main checkout
// (TargetHead, UnappliedCommits) are context, not the target's identity: a commit on the main checkout
// does not make the worktree a different target, and Core re-evaluates it under its own lease.
func worktreeIdentityDrift(recorded, current WorktreeInspection) error {
	switch {
	case recorded.RuntimeKind != current.RuntimeKind:
		return fmt.Errorf("%w: runtime kind changed from %q to %q", ErrDeleteTargetStale, recorded.RuntimeKind, current.RuntimeKind)
	case recorded.Incomplete != current.Incomplete:
		return fmt.Errorf("%w: checkout certainty changed after inspection", ErrDeleteTargetStale)
	case recorded.Role != current.Role:
		return fmt.Errorf("%w: role changed from %q to %q", ErrDeleteTargetStale, recorded.Role, current.Role)
	case recorded.Owner != current.Owner:
		return fmt.Errorf("%w: worktree owner changed", ErrDeleteTargetStale)
	case recorded.Branch != current.Branch:
		return fmt.Errorf("%w: branch changed from %q to %q", ErrDeleteTargetStale, recorded.Branch, current.Branch)
	case recorded.CheckoutIdentity != current.CheckoutIdentity:
		return fmt.Errorf("%w: checkout identity changed", ErrDeleteTargetStale)
	case recorded.Exists != current.Exists:
		return fmt.Errorf("%w: checkout presence changed", ErrDeleteTargetStale)
	case recorded.Registered != current.Registered:
		return fmt.Errorf("%w: checkout registration changed", ErrDeleteTargetStale)
	case recorded.BranchExists != current.BranchExists:
		return fmt.Errorf("%w: branch presence changed", ErrDeleteTargetStale)
	case recorded.Head != current.Head:
		return fmt.Errorf("%w: checkout head changed from %q to %q", ErrDeleteTargetStale, recorded.Head, current.Head)
	case recorded.StatusDigest != current.StatusDigest:
		return fmt.Errorf("%w: checkout status changed after inspection", ErrDeleteTargetStale)
	}
	return nil
}

// deleteRuntimeDrift compares the runtime binding the Host records for a session with the target the
// inspection named. It is the target identity the Host-only Delete binding can observe without
// reaching the Engine: the recorded runtime kind and, for a worktree, the recorded branch.
//
// The branch is part of the confirmed target: a session re-bound to another worktree branch is a
// different checkout even when the runtime kind did not change. A known difference always refuses. A
// branch that cannot be read (the Host projection omits it) is unprovable; removing an owner checkout
// is destructive, so that case fails closed. A borrower or an uncertain binding touches no disk, so
// an unprovable branch does not block the session delete there.
//
// RuntimeKind identifies provisioning bindings too, even when Role is not established yet.
func deleteRuntimeDrift(inspected lcx.WorktreeInspection, runtime *SessionRuntimeRecord) error {
	if runtime == nil {
		return fmt.Errorf("%w: the session's runtime is not provable", ErrDeleteTargetStale)
	}
	inspectedWorktree := inspected.RuntimeKind == lcx.RuntimeWorktree
	switch runtime.Kind {
	case lcx.RuntimeLocal:
		if inspectedWorktree {
			return fmt.Errorf("%w: the session became local after it was inspected as a worktree", ErrDeleteTargetStale)
		}
	case lcx.RuntimeWorktree:
		if !inspectedWorktree {
			return fmt.Errorf("%w: the session became a worktree after it was inspected as local", ErrDeleteTargetStale)
		}
		if inspected.Branch != "" && runtime.Branch != "" && inspected.Branch != runtime.Branch {
			return fmt.Errorf("%w: worktree branch changed from %q to %q", ErrDeleteTargetStale, inspected.Branch, runtime.Branch)
		}
		if inspected.Role == lcx.WorktreeOwner && (inspected.Branch == "" || runtime.Branch == "") {
			return fmt.Errorf("%w: the owner checkout's branch is not provable", ErrDeleteTargetStale)
		}
	default:
		return fmt.Errorf("%w: the session's runtime kind %q is unknown", ErrDeleteTargetStale, runtime.Kind)
	}
	return nil
}

// deleteTargetRuntimeDrift reads the Host's session row (sessions.read) and applies deleteRuntimeDrift
// before a Host-only Delete is dispatched.
//
// A missing row is not fresh authorization to resume a deletion that may have committed.
// Leave cleanup to Core; stop on any failed authoritative read.
func (r *Runtime) deleteTargetRuntimeDrift(ctx context.Context, h *hostAdapter, sessionID string, rec worktreeInspectionRecord) error {
	row, err := h.sessionRow(ctx, sessionID)
	if err != nil {
		return err
	}
	return deleteRuntimeDrift(rec.inspection.WorktreeInspection, row.Runtime)
}

// InspectSessionWorktree is Core's read of what a cleanup of the session's worktree
// would affect; the UI shows it before offering KeepBranch or Discard. Each read is also compared with
// the confirmations issued before it started (bindWorktreeInspection): the cleanup dialog reads again
// immediately before a Delete, and the Host-only Delete accepts only a confirmation such a read found
// unchanged (OPUS-R5-D01).
func (r *Runtime) InspectSessionWorktree(ctx context.Context, sessionID string) (WorktreeInspection, error) {
	pin, err := r.pinWorkspace()
	if err != nil {
		return WorktreeInspection{}, err
	}
	observedAfter := r.worktreeObservationMark()
	raw, err := pin.host.worktreeInspection(ctx, sessionID)
	if err != nil {
		return WorktreeInspection{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.host == nil || r.generation != pin.generation || r.host != pin.host {
		return WorktreeInspection{}, ErrWorkspaceChanged
	}
	return r.bindWorktreeInspection(pin, sessionID, raw, observedAfter), nil
}

// RemoveSessionWorktree unbinds the session from its worktree through worktrees.remove, under Core's
// cleanup matrix; the session stays. Any target-owner binding supplied in cleanup is verified under
// Runtime.mu.RLock() before the Host call, and the target is inspected again immediately before
// dispatch so a checkout already known to have changed is refused rather than re-planned by Core
// against a different state (DT04-CR-19). Core compares the expectation (and a Discard's HEAD and
// status digest) again under its own cleanup lease.
func (r *Runtime) RemoveSessionWorktree(ctx context.Context, sessionID string, cleanup WorktreeCleanup) (WorktreeCleanupOutcome, error) {
	return r.removeSessionWorktree(ctx, sessionID, cleanup, false)
}

// RemoveSessionWorktreeBound enforces mandatory end-to-end target-owner binding at the Wails App boundary (R3-SOL-07).
func (r *Runtime) RemoveSessionWorktreeBound(ctx context.Context, sessionID string, cleanup WorktreeCleanup) (WorktreeCleanupOutcome, error) {
	return r.removeSessionWorktree(ctx, sessionID, cleanup, true)
}

func (r *Runtime) removeSessionWorktree(ctx context.Context, sessionID string, cleanup WorktreeCleanup, requireBinding bool) (WorktreeCleanupOutcome, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	h, att, err := r.daemonHostLocked()
	if err != nil {
		return WorktreeCleanupOutcome{}, err
	}
	pin := workspacePin{generation: r.generation, workspace: r.workspace, host: h, attachmentID: att.AttachmentID}
	rec, hasRecord, err := r.validateWorktreeTargetLocked(pin, sessionID, "remove", cleanup, requireBinding)
	if err != nil {
		if refusal, ok := staleTargetRefusal(err); ok {
			return WorktreeCleanupOutcome{Refusal: refusal}, nil
		}
		return WorktreeCleanupOutcome{}, err
	}
	// Known-stale stop: compare the target the user confirmed with the target Core reports now. Without
	// a confirmation the current inspection is the expectation. Read-only and best-effort; Core
	// re-inspects under its exclusive lease and its own matrix remains authoritative.
	current, err := h.worktreeInspection(ctx, sessionID)
	if err != nil {
		return WorktreeCleanupOutcome{}, err
	}
	confirmed := current
	if hasRecord {
		if err := worktreeIdentityDrift(rec.inspection, current); err != nil {
			r.invalidateWorktreeInspectionsForSession(sessionID)
			refusal, _ := staleTargetRefusal(err)
			return WorktreeCleanupOutcome{Refusal: refusal}, nil
		}
		confirmed = rec.inspection
	}
	if cleanup.Discard != nil {
		if err := validateInspectedCleanup(confirmed, cleanup); err != nil {
			if refusal, ok := staleTargetRefusal(err); ok {
				refusal.Inspection = &current
				return WorktreeCleanupOutcome{Refusal: refusal}, nil
			}
			return WorktreeCleanupOutcome{}, err
		}
	}
	req := hostapi.WorktreesRemoveRequest{
		Scope: h.client.Session(sessionID), AttachmentID: att.AttachmentID,
		Expect: *confirmed.expectation(), KeepBranch: cleanup.KeepBranch,
	}
	if cleanup.Discard != nil {
		req.Discard = &hostapi.WorktreeDiscard{ExpectHead: cleanup.Discard.ExpectHead, ExpectStatusDigest: cleanup.Discard.ExpectStatusDigest}
	}
	if r.deleteDispatchHook != nil {
		r.deleteDispatchHook("remove", pin.workspace, pin.generation, sessionID)
	}
	view, _, err := h.client.WorktreesRemove(ctx, h.command("worktree-remove"), req)
	if err != nil {
		if needsReconcile(err) {
			r.invalidateWorktreeInspectionsForSession(sessionID)
			return WorktreeCleanupOutcome{}, unresolvedHostError(err)
		}
		return WorktreeCleanupOutcome{}, err
	}
	if view.Refusal != nil {
		code := worktreeRemovalRefusalCode(view.Refusal.Reason)
		if code == WorktreeRefusalStale {
			r.invalidateWorktreeInspectionsForSession(sessionID)
		}
		refusal := &WorktreeRefusal{Code: code, Message: "Core refused the worktree removal: " + code}
		if view.Refusal.Inspection != nil {
			// Advisory: only a Host inspection read through InspectSessionWorktree issues a cleanup
			// token, so the dialog refreshes before the user chooses again.
			inspection := inspectionFromHost(sessionID, view.Refusal.Inspection, false)
			refusal.Inspection = &inspection
		}
		return WorktreeCleanupOutcome{Refusal: refusal}, nil
	}
	r.invalidateWorktreeInspectionsForSession(sessionID)
	if view.Result == nil {
		return WorktreeCleanupOutcome{}, hostapi.NewError(hostapi.CodeInternal, "worktrees.remove answered neither a result nor a refusal")
	}
	res := view.Result
	return WorktreeCleanupOutcome{Result: &WorktreeCleanupResult{
		Action: res.Action, Branch: res.Branch, DirectoryRemoved: res.DirectoryRemoved, BranchDeleted: res.BranchDeleted,
		BranchKept: res.BranchKept, Discarded: res.Discarded, Commits: res.Commits,
	}}, nil
}

// DeleteSession deletes the session, its worktree under the same matrix, and its finished temporary
// subagents through Host session.delete. Unlike removing the worktree, it also deletes the transcript.
// An unresolved or cleanup-pending answer is never a success or a signal to replay.
//
// A confirmed delete requires an unchanged dialog reread, then verifies the Host session's
// recorded runtime kind/branch and the current checkout witness before dispatch. The Host
// compares the supplied expectation under its own lease; no Engine fallback is allowed.
func (r *Runtime) DeleteSession(ctx context.Context, sessionID string, cleanup WorktreeCleanup) (DeleteSessionOutcome, error) {
	return r.deleteSession(ctx, sessionID, cleanup, false)
}

// DeleteSessionBound enforces mandatory end-to-end target-owner binding at the Wails App boundary (R3-SOL-07).
func (r *Runtime) DeleteSessionBound(ctx context.Context, sessionID string, cleanup WorktreeCleanup) (DeleteSessionOutcome, error) {
	return r.deleteSession(ctx, sessionID, cleanup, true)
}

func (r *Runtime) deleteSession(ctx context.Context, sessionID string, cleanup WorktreeCleanup, requireBinding bool) (DeleteSessionOutcome, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	h, err := r.hostLocked()
	if err != nil {
		return DeleteSessionOutcome{}, err
	}
	if err := h.supported(hostapi.CapSessionsDelete); err != nil {
		return DeleteSessionOutcome{}, err
	}
	pin := workspacePin{generation: r.generation, workspace: r.workspace, host: h, attachmentID: r.attachment.AttachmentID}
	rec, hasRecord, err := r.validateWorktreeTargetLocked(pin, sessionID, "delete", cleanup, requireBinding)
	if err != nil {
		if refusal, ok := staleTargetRefusal(err); ok {
			return DeleteSessionOutcome{Refusal: refusal}, nil
		}
		return DeleteSessionOutcome{}, err
	}
	if hasRecord && h.apiMinor < 5 {
		return DeleteSessionOutcome{}, hostapi.NewError(hostapi.CodeVersionIncompatible, "confirmed deletion requires Host API 1.5")
	}
	if hasRecord {
		if err := r.deleteTargetRuntimeDrift(ctx, h, sessionID, rec); err != nil {
			if refusal, ok := staleTargetRefusal(err); ok {
				return DeleteSessionOutcome{Refusal: refusal}, nil
			}
			return DeleteSessionOutcome{}, err
		}
		// The dialog reread is required but may already be out of date. Recheck the
		// same Host witness at dispatch; Core uses it again under its cleanup lease.
		current, err := h.worktreeInspection(ctx, sessionID)
		if err != nil {
			return DeleteSessionOutcome{}, err
		}
		if err := worktreeIdentityDrift(rec.inspection, current); err != nil {
			r.invalidateWorktreeInspectionsForSession(sessionID)
			refusal, _ := staleTargetRefusal(err)
			return DeleteSessionOutcome{Refusal: refusal}, nil
		}
		// Look up the token again after both Host reads to honor concurrent invalidation.
		if err := r.consumeRereadConfirmation(cleanup.InspectionToken); err != nil {
			refusal, _ := staleTargetRefusal(err)
			return DeleteSessionOutcome{Refusal: refusal}, nil
		}
	}
	if r.deleteDispatchHook != nil {
		r.deleteDispatchHook("delete", pin.workspace, pin.generation, sessionID)
	}
	req := hostapi.DeleteSessionRequest{Scope: h.client.Session(sessionID), KeepBranch: cleanup.KeepBranch}
	if h.apiMinor >= 3 {
		req.RequiredCapabilities = []string{hostapi.CapSessionDeleteConfirm}
		if hasRecord {
			req.Expect = rec.inspection.expectation()
		}
	}
	if cleanup.Discard != nil {
		req.Discard = &hostapi.WorktreeDiscard{ExpectHead: cleanup.Discard.ExpectHead, ExpectStatusDigest: cleanup.Discard.ExpectStatusDigest}
	}
	result, err := h.client.DeleteSession(ctx, req)
	if err != nil {
		if needsReconcile(err) {
			r.invalidateWorktreeInspectionsForSession(sessionID)
			return DeleteSessionOutcome{}, unresolvedHostError(err)
		}
		if isHostCode(err, hostapi.CodePreconditionFailed) || isHostCode(err, hostapi.CodeNotSupported) {
			r.invalidateWorktreeInspectionsForSession(sessionID)
		}
		if refusal := hostDeleteRefusal(err); refusal != nil {
			return DeleteSessionOutcome{Refusal: refusal}, nil
		}
		return DeleteSessionOutcome{}, err
	}
	r.invalidateWorktreeInspectionsForSession(append([]string{sessionID}, result.DeletedChildren...)...)
	return DeleteSessionOutcome{Result: &DeleteSessionResult{
		SessionID:       result.SessionID,
		DeletedChildren: result.DeletedChildren,
		// The Host result carries what was done, not the path, branch or commits (the dialog showed
		// those from Core's inspection before the choice).
		Worktree: WorktreeCleanupResult{
			Action: result.WorktreeAction, DirectoryRemoved: result.DirectoryRemoved,
			BranchKept: result.BranchKept, BranchDeleted: result.BranchDeleted, Discarded: result.Discarded,
		},
	}}, nil
}

// consumeRereadConfirmation accepts a Delete confirmation only while its record still exists and a
// Core inspection started after it was issued observed the same target (OPUS-R5-D01). Accepting it
// uses that read up: another Delete with the same confirmation, after a Host refusal for example,
// needs a read of its own. The read is not a lock; a change after it is judged by Core (DT04-CR-19).
func (r *Runtime) consumeRereadConfirmation(token string) error {
	r.inspectionMu.Lock()
	defer r.inspectionMu.Unlock()
	rec, ok := r.worktreeInspections[token]
	switch {
	case !ok:
		return fmt.Errorf("%w: the target changed after the confirmed inspection, or the confirmation was invalidated", ErrDeleteTargetStale)
	case !rec.reread:
		return fmt.Errorf("%w: the confirmed inspection was not read again before the delete", ErrDeleteTargetStale)
	}
	rec.reread = false
	r.worktreeInspections[token] = rec
	return nil
}

// worktreeRemovalRefusalCode translates Core 1.7 worktrees.remove refusal reasons to the
// canonical WorktreeRefusal* codes shared with session.delete and the frontend.
func worktreeRemovalRefusalCode(reason string) string {
	switch reason {
	case "registration_pending":
		return WorktreeRefusalRegistrationPending
	case "auto_move_unsupported":
		return WorktreeRefusalAutoMoveUnsupported
	default:
		return reason
	}
}

// hostDeleteRefusal classifies the Host refusals the cleanup dialog can act on. Anything else
// (PERMISSION_DENIED, NOT_FOUND, an internal failure, a cleanup Core left pending) stays an error.
func hostDeleteRefusal(err error) *WorktreeRefusal {
	if details, ok := hostapi.DecodeWorktreeRefusalDetails(err); ok {
		switch details.Reason {
		case hostapi.WorktreeRefusalRegistrationPending, hostapi.WorktreeRefusalAutoMoveUnsupported:
			return &WorktreeRefusal{Code: string(details.Reason), Message: err.Error()}
		}
	}
	switch {
	case isHostCode(err, hostapi.CodePreconditionFailed):
		return &WorktreeRefusal{Code: WorktreeRefusalRefused, Message: err.Error()}
	case isHostCode(err, hostapi.CodeRunHeld):
		return &WorktreeRefusal{Code: WorktreeRefusalRunHeld, Message: err.Error()}
	case isHostCode(err, hostapi.CodeLeaseConflict):
		return &WorktreeRefusal{Code: WorktreeRefusalBusy, Message: err.Error()}
	}
	return nil
}

// Workspace scope and attachment come from one pinned daemon connection, never the page.
type WorktreeVerifyApplyRequest struct {
	GoalID       string `json:"goalId"`
	DeliveryOID  string `json:"deliveryOid"`
	TargetBranch string `json:"targetBranch"`
	ExpectedHead string `json:"expectedHead"`
}

type WorktreeApplyResolution struct {
	Namespace     string `json:"namespace"`
	CommandID     string `json:"commandId"`
	ExpectedState string `json:"expectedState"`
	ProofDigest   string `json:"proofDigest"`
}

func (r *Runtime) applyCommand(generation uint64, ref hostapi.RecoveryCommandRef) (workspacePin, hostapi.IPCCommandMeta, error) {
	pin, err := r.pinWorkspace()
	if err != nil {
		return workspacePin{}, hostapi.IPCCommandMeta{}, err
	}
	if pin.generation != generation || pin.attachmentID == "" {
		return workspacePin{}, hostapi.IPCCommandMeta{}, ErrWorkspaceChanged
	}
	if ref.CommandNamespace != pin.host.client.Handshake().CommandNamespace {
		return workspacePin{}, hostapi.IPCCommandMeta{}, hostapi.NewError(hostapi.CodeStaleEpoch, "the daemon command namespace changed")
	}
	return pin, hostapi.IPCCommandMeta{CommandNamespace: ref.CommandNamespace, CommandID: ref.CommandID}, nil
}

func (r *Runtime) VerifyAndApplySessionWorktree(ctx context.Context, generation uint64, ref hostapi.RecoveryCommandRef, req WorktreeVerifyApplyRequest) (hostapi.WorktreesVerifyApplyView, error) {
	pin, meta, err := r.applyCommand(generation, ref)
	if err != nil {
		return hostapi.WorktreesVerifyApplyView{}, err
	}
	client := pin.host.client
	view, _, err := client.WorktreesVerifyAndApply(ctx, meta, hostapi.WorktreesVerifyApplyRequest{
		Scope: client.Workspace(), AttachmentID: pin.attachmentID, GoalID: req.GoalID,
		DeliveryOID: req.DeliveryOID, TargetBranch: req.TargetBranch, ExpectedHead: req.ExpectedHead,
	})
	// Wails discards the value on error. A validated hint refers to the prior
	// command, not a successful execution of the current request.
	if (isHostCode(err, hostapi.CodePreconditionFailed) || isHostCode(err, hostapi.CodeCapacityExceeded)) && view.Reason == "reconciliation_required" && view.Namespace != "" && view.CommandID != "" {
		return view, nil
	}
	if isHostCode(err, hostapi.CodeOutcomeUnknown) && (view.State == "partial" || view.State == "outcome_unknown") ||
		isHostCode(err, hostapi.CodePreconditionFailed) && view.State == "unchanged" {
		return view, nil
	}
	return view, err
}

func (r *Runtime) ResolveWorktreeApply(ctx context.Context, generation uint64, ref hostapi.RecoveryCommandRef, req WorktreeApplyResolution) (hostapi.WorktreesVerifyApplyView, error) {
	pin, meta, err := r.applyCommand(generation, ref)
	if err != nil {
		return hostapi.WorktreesVerifyApplyView{}, err
	}
	client := pin.host.client
	// The original execution may belong to a retired namespace, unlike meta.
	view, _, err := client.WorktreesResolveApply(ctx, meta, hostapi.ApplyResolution{
		Scope: client.Workspace(), AttachmentID: pin.attachmentID, Namespace: req.Namespace,
		CommandID: req.CommandID, ExpectedState: req.ExpectedState, ProofDigest: req.ProofDigest,
	})
	return view, err
}

// ApplySessionWorktree cherry-picks the worktree's commits onto the main checkout (worktrees.apply).
// Core refuses while the session or any borrower runs and serializes Applies on the main checkout. An
// Apply Core blocked (dirty source or target, no commits, conflicts) applied nothing and is an error
// naming the reason and the conflicting files the Host could show.
func (r *Runtime) ApplySessionWorktree(ctx context.Context, sessionID string) (WorktreeApplyResult, error) {
	h, att, err := r.daemonHost()
	if err != nil {
		return WorktreeApplyResult{}, err
	}
	view, _, err := h.client.WorktreesApply(ctx, h.command("worktree-apply"), hostapi.WorktreesApplyRequest{
		Scope: h.client.Session(sessionID), AttachmentID: att.AttachmentID,
	})
	if err != nil {
		return WorktreeApplyResult{}, err
	}
	if !view.Applied {
		message := "worktree apply blocked: " + view.BlockedReason
		if len(view.Conflicts) > 0 {
			message += " (" + strings.Join(view.Conflicts, ", ") + ")"
		}
		if view.Incomplete {
			message += "; some conflicting files are not shown"
		}
		return WorktreeApplyResult{}, errors.New(message)
	}
	return WorktreeApplyResult{TargetHead: view.TargetHead}, nil
}
