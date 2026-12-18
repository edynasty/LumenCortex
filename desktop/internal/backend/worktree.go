package backend

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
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
	Workspace             string `json:"workspace,omitempty"`
	WorkspaceGeneration   uint64 `json:"workspaceGeneration,omitempty"`
	InspectionToken       string `json:"inspectionToken,omitempty"`
	RemoveInspectionToken string `json:"removeInspectionToken,omitempty"`
}

// WorktreeCleanup carries Core's cleanup choice plus Desktop's immutable target-owner binding
// (R3-SOL-07): expected workspace, generation, checkout path, operation ("delete"/"remove"),
// inspection token, and — for a removal that could touch an owner's checkout — the inspected HEAD and
// status digest. Verified under Runtime.mu.RLock() before any Host/Engine mutation.
//
// ExpectedHead/ExpectedStatusDigest are Desktop's own identity CAS, not a Core contract field: Core
// 9ccc200 only compares head/digest when Discard is set, and silently ignores a Discard for a local
// session (planCleanup returns Action "none" before it looks at Discard). Desktop therefore refuses
// before dispatch when the confirmed identity differs from the inspection it issued, when a discard
// names anything but an owner checkout, and when a discard is requested for a target Core would not
// honor it for. See the contract gap DT04-CR-19.
type WorktreeCleanup struct {
	KeepBranch                  bool             `json:"keepBranch,omitempty"`
	Discard                     *WorktreeDiscard `json:"discard,omitempty"`
	ExpectedWorkspace           string           `json:"expectedWorkspace,omitempty"`
	ExpectedWorkspaceGeneration uint64           `json:"expectedWorkspaceGeneration,omitempty"`
	ExpectedCheckoutPath        string           `json:"expectedCheckoutPath,omitempty"`
	ExpectedOperation           string           `json:"expectedOperation,omitempty"`
	InspectionToken             string           `json:"inspectionToken,omitempty"`
	ExpectedHead                string           `json:"expectedHead,omitempty"`
	ExpectedStatusDigest        string           `json:"expectedStatusDigest,omitempty"`
}

func (c WorktreeCleanup) toCore() lcx.WorktreeCleanup {
	return lcx.WorktreeCleanup{KeepBranch: c.KeepBranch, Discard: c.Discard}
}

func (c WorktreeCleanup) hasAnyBinding() bool {
	return c.ExpectedWorkspace != "" ||
		c.ExpectedWorkspaceGeneration != 0 ||
		c.ExpectedCheckoutPath != "" ||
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
	engine     *lcx.Engine
	sessionID  string
	operation  string
	// inspection is Core's answer at issue time, kept whole so a destructive dispatch can compare the
	// target it was confirmed against with the target observed immediately before the mutation.
	inspection lcx.WorktreeInspection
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
// another owner keep the R3-SOL-07 rule: a different checkout path invalidates them.
func (r *Runtime) bindWorktreeInspection(pin workspacePin, sessionID string, inspection lcx.WorktreeInspection, observedAfter uint64) WorktreeInspection {
	r.inspectionMu.Lock()
	defer r.inspectionMu.Unlock()
	if r.worktreeInspections == nil {
		r.worktreeInspections = make(map[string]worktreeInspectionRecord)
	}
	for key, existing := range r.worktreeInspections {
		if existing.sessionID != sessionID {
			continue
		}
		if existing.workspace != pin.workspace || existing.generation != pin.generation || existing.host != pin.host || existing.engine != pin.engine {
			if existing.inspection.Path != inspection.Path {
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
			workspace: pin.workspace, generation: pin.generation, host: pin.host, engine: pin.engine,
			sessionID: sessionID, operation: operation, inspection: inspection, issued: r.inspectionSeq,
		}
		return token
	}
	return WorktreeInspection{
		WorktreeInspection: inspection, Workspace: pin.workspace, WorkspaceGeneration: pin.generation,
		InspectionToken: issue("delete"), RemoveInspectionToken: issue("remove"),
	}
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

// preflightWorktree verifies deterministic Git prerequisites before writing any session row to Core
// (SR-06, R3 E): a non-Git workspace, an empty Git repo with no commits (no HEAD), or an unresolvable
// base ref is refused with zero persistent side effects. Supports both working-tree and bare Git
// repositories (`git rev-parse --git-dir`) and Git's "-" previous-branch shorthand (`@{-1}`), while
// refusing option flags like "--detach" or "-f".
func preflightWorktree(ctx context.Context, workspace, base string) error {
	if strings.TrimSpace(workspace) == "" {
		return ErrNoWorkspace
	}
	base = strings.TrimSpace(base)
	if base == "" {
		base = "HEAD"
	}
	verifySpec := base + "^{commit}"
	if base == "-" {
		verifySpec = "@{-1}^{commit}"
	} else if strings.HasPrefix(base, "-") {
		return fmt.Errorf("invalid worktree base ref %q", base)
	}
	gitDir := exec.CommandContext(ctx, "git", "-C", workspace, "rev-parse", "--git-dir")
	out, err := gitDir.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) == "" {
		msg := strings.TrimSpace(string(out))
		if msg == "" && err != nil {
			msg = err.Error()
		}
		return fmt.Errorf("worktree requires a git repository: %s", msg)
	}
	rev := exec.CommandContext(ctx, "git", "-C", workspace, "rev-parse", "--verify", "--quiet", verifySpec)
	if revOut, err := rev.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(revOut))
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("worktree base %q is not a valid commit: %s", base, msg)
	}
	return nil
}

func (r *Runtime) CreateSessionWithRuntime(ctx context.Context, goal string, paths []string, runtimeKind, base string) (Session, error) {
	runtimeKind = strings.TrimSpace(runtimeKind)
	if runtimeKind == "" {
		runtimeKind = RuntimeLocal
	}
	if runtimeKind != RuntimeLocal && runtimeKind != RuntimeWorktree {
		return Session{}, errors.New("invalid session runtime")
	}

	// Capture one consistent workspace owner identity (generation + canonical root + Engine + Host)
	// for the entire user intent (R3 E): preflight, session write, worktree attach, and row readback
	// can never split across a workspace switch onto a different project.
	pin, err := r.pinWorkspace()
	if err != nil {
		return Session{}, err
	}

	if runtimeKind == RuntimeWorktree {
		if err := preflightWorktree(ctx, pin.workspace, base); err != nil {
			return Session{}, err
		}
		if r.worktreeCreateStageHook != nil {
			r.worktreeCreateStageHook("after_preflight")
		}
	}

	created, err := r.createSessionWithContextPinned(ctx, pin, goal, paths)
	if err != nil {
		return Session{}, err
	}
	if runtimeKind == RuntimeLocal {
		return r.createdRowPinned(ctx, pin, created, goal), nil
	}
	if r.worktreeCreateStageHook != nil {
		r.worktreeCreateStageHook("after_create")
	}

	r.mu.RLock()
	if r.engine == nil || r.generation != pin.generation || r.engine != pin.engine {
		reason := ErrWorkspaceChanged.Error()
		if r.engine == nil {
			reason = ErrNoWorkspace.Error()
		}
		r.mu.RUnlock()
		// Session was already persisted on workspace A before switching/closing: preserve its real
		// ID and explicit WorktreeError without touching workspace B or retrying creation (R3 E).
		return Session{ID: created, Kind: "thread", Goal: goal, WorktreeError: reason}, nil
	}
	hook := r.attachWorktreeHook
	var attachErr error
	if hook != nil {
		attachErr = hook(ctx, created, base)
	} else {
		_, attachErr = pin.engine.AttachWorktree(ctx, created, base)
	}
	row, rowErr := pin.host.sessionRow(ctx, created)
	r.mu.RUnlock()
	if rowErr != nil {
		row = Session{ID: created, Kind: "thread", Goal: goal}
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

func (r *Runtime) SessionRuntime(ctx context.Context, sessionID string) (SessionRuntime, error) {
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return SessionRuntime{}, ErrNoWorkspace
	}
	return engine.SessionRuntime(ctx, sessionID)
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

// worktreeRefusal classifies err when it is a refusal the user can act on; other
// errors stay errors. Any embedded Core fresh inspection is stamped with the active workspace
// owner binding and a fresh inspection token so a subsequent retry remains bound (R3-SOL-07).
// observedAfter is the worktreeObservationMark taken before the Core call that produced err.
func (r *Runtime) worktreeRefusal(pin workspacePin, sessionID string, err error, observedAfter uint64) *WorktreeRefusal {
	out := &WorktreeRefusal{Message: err.Error()}
	var refusal *lcx.WorktreeRefusal
	var dependents *lcx.DependentsError
	switch {
	case errors.As(err, &dependents):
		out.Code, out.Dependents = WorktreeRefusalDependents, dependents.Dependents
		return out
	case errors.As(err, &refusal):
		wrapped := r.bindWorktreeInspection(pin, sessionID, refusal.Inspection, observedAfter)
		out.Inspection = &wrapped
	}
	codes := []struct {
		err  error
		code string
	}{
		{lcx.ErrWorktreeRegistrationPending, WorktreeRefusalRegistrationPending},
		{lcx.ErrWorktreeAutoMoveUnsupported, WorktreeRefusalAutoMoveUnsupported},
		{lcx.ErrWorktreeDirty, WorktreeRefusalDirty},
		{lcx.ErrWorktreeUnapplied, WorktreeRefusalUnapplied},
		{lcx.ErrWorktreeIgnored, WorktreeRefusalIgnored},
		{lcx.ErrWorktreeOwnership, WorktreeRefusalOwnership},
		{lcx.ErrWorktreeBorrowed, WorktreeRefusalBorrowed},
		{lcx.ErrDiscardStale, WorktreeRefusalStale},
		// OPUS-HBS08-I01: Core 1.3 compares the confirmed head and status digest under its lease and
		// refuses a change made after Desktop's last check. That is the same stale target the user must
		// review again, with Core's fresh inspection bound above.
		{lcx.ErrWorktreeChanged, WorktreeRefusalStale},
		{lcx.ErrWorktreeBusy, WorktreeRefusalBusy},
		{lcx.ErrRunHeld, WorktreeRefusalRunHeld},
	}
	for _, c := range codes {
		if errors.Is(err, c.err) {
			out.Code = c.code
			return out
		}
	}
	return nil
}

// validateWorktreeTargetLocked verifies Desktop's end-to-end Delete/Remove owner binding while
// holding r.mu.RLock() so no workspace switch or Host swap can intervene before mutation (R3-SOL-07).
// Purely in-memory against the pinned owner and the immutable inspection table: the MIGRATED_HOST
// DeleteSession binding stays free of direct Engine calls.
//
// It also applies Desktop's own, non-atomic identity CAS (DT04-CR-19). Core 9ccc200 only compares the
// head/status digest a caller sends when Discard is set, and its planCleanup returns Action "none"
// for a local session before it reads Discard, so a discard naming a local or borrowed target would
// be accepted and silently ignored. A cleanup whose confirmed identity is not provably the inspected
// owner checkout is refused here, before any Host/Engine mutation. This does not make Desktop's lock
// a Core lock: Core's run lock, worktree lease and (for a discard) its own head/digest comparison
// remain the authoritative preconditions, and a change Core makes after this check is judged by
// Core's cleanup matrix, not by Desktop.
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
	if rec.workspace != pin.workspace || rec.generation != pin.generation || rec.host != pin.host || rec.engine != pin.engine || rec.sessionID != sessionID {
		return worktreeInspectionRecord{}, false, fmt.Errorf("%w: inspection token %q does not belong to active workspace/session/host owner", ErrDeleteTargetStale, cleanup.InspectionToken)
	}
	if rec.operation != operation {
		return worktreeInspectionRecord{}, false, fmt.Errorf("%w: inspection is for %q, not %q", ErrDeleteTargetStale, rec.operation, operation)
	}
	if cleanup.ExpectedCheckoutPath != "" && rec.inspection.Path != cleanup.ExpectedCheckoutPath {
		return worktreeInspectionRecord{}, false, fmt.Errorf("%w: expected checkout %q does not match inspected %q", ErrDeleteTargetStale, cleanup.ExpectedCheckoutPath, rec.inspection.Path)
	}
	if err := validateInspectedCleanup(rec.inspection, cleanup); err != nil {
		return worktreeInspectionRecord{}, false, err
	}
	return rec, true, nil
}

// validateInspectedCleanup refuses a cleanup whose declared destructive intent cannot be honored for
// the target Desktop inspected. It is a compare against the identity Desktop issued, not against
// Core's current state; the pre-dispatch observation is separate (and also non-atomic).
func validateInspectedCleanup(inspected lcx.WorktreeInspection, cleanup WorktreeCleanup) error {
	owner := inspected.Role == lcx.WorktreeOwner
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
	if owner && inspected.Exists {
		// Removing a checkout that still exists is destructive even without a discard: the directory
		// goes and its branch may go with it. The confirmation must name the inspected HEAD and status
		// digest, so a dialog that showed another state (or another session's inspection) is refused.
		if cleanup.ExpectedHead == "" || cleanup.ExpectedStatusDigest == "" {
			return fmt.Errorf("%w: removing an existing owner checkout requires the inspected head and status digest", ErrDeleteTargetStale)
		}
		if cleanup.ExpectedHead != inspected.Head || cleanup.ExpectedStatusDigest != inspected.StatusDigest {
			return fmt.Errorf("%w: confirmed head or status digest differs from the inspected target", ErrDeleteTargetStale)
		}
		return nil
	}
	if cleanup.ExpectedHead != "" && cleanup.ExpectedHead != inspected.Head {
		return fmt.Errorf("%w: confirmed head %q differs from inspected %q", ErrDeleteTargetStale, cleanup.ExpectedHead, inspected.Head)
	}
	if cleanup.ExpectedStatusDigest != "" && cleanup.ExpectedStatusDigest != inspected.StatusDigest {
		return fmt.Errorf("%w: confirmed status digest differs from the inspected target", ErrDeleteTargetStale)
	}
	return nil
}

// worktreeIdentityDrift compares the target Core reported at inspection time with the target observed
// immediately before a destructive dispatch. Any difference is a target that is already known to have
// changed, so the caller stops before the mutation. Fields Core derives from the main checkout
// (TargetHead, UnappliedCommits) are context, not the target's identity: a commit on the main checkout
// does not make the worktree a different target, and Core re-evaluates it under its own lease.
func worktreeIdentityDrift(recorded, current lcx.WorktreeInspection) error {
	switch {
	case recorded.Role != current.Role:
		return fmt.Errorf("%w: role changed from %q to %q", ErrDeleteTargetStale, recorded.Role, current.Role)
	case recorded.Owner != current.Owner:
		return fmt.Errorf("%w: worktree owner changed", ErrDeleteTargetStale)
	case recorded.Path != current.Path:
		return fmt.Errorf("%w: checkout changed from %q to %q", ErrDeleteTargetStale, recorded.Path, current.Path)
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
	case recorded.Uncertain != current.Uncertain:
		return fmt.Errorf("%w: checkout certainty changed after inspection", ErrDeleteTargetStale)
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
// A worktree inspection is identified by the path or branch Core reported, not by Role: a
// provisioning binding is a worktree whose Role is not established yet.
func deleteRuntimeDrift(inspected lcx.WorktreeInspection, runtime *SessionRuntimeRecord) error {
	if runtime == nil {
		return fmt.Errorf("%w: the session's runtime is not provable", ErrDeleteTargetStale)
	}
	inspectedWorktree := inspected.Path != "" || inspected.Branch != ""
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
	return deleteRuntimeDrift(rec.inspection, row.Runtime)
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
	raw, err := pin.engine.InspectSessionWorktree(ctx, sessionID)
	if err != nil {
		return WorktreeInspection{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.engine == nil || r.host == nil || r.generation != pin.generation || r.engine != pin.engine || r.host != pin.host {
		return WorktreeInspection{}, ErrWorkspaceChanged
	}
	return r.bindWorktreeInspection(pin, sessionID, raw, observedAfter), nil
}

// RemoveSessionWorktree unbinds the session from its worktree under Core's cleanup
// matrix; the session stays. A Discard is re-validated by Core against the HEAD and
// status digest it carries. Any target-owner binding supplied in cleanup is verified
// under Runtime.mu.RLock() before touching Engine, and the target is inspected again
// immediately before dispatch so a checkout that is already known to have changed is
// refused rather than re-planned by Core against a different state (DT04-CR-19).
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
	if r.engine == nil || r.host == nil {
		return WorktreeCleanupOutcome{}, ErrNoWorkspace
	}
	pin := workspacePin{
		generation: r.generation,
		workspace:  r.workspace,
		engine:     r.engine,
		host:       r.host,
	}
	rec, hasRecord, err := r.validateWorktreeTargetLocked(pin, sessionID, "remove", cleanup, requireBinding)
	if err != nil {
		if refusal, ok := staleTargetRefusal(err); ok {
			return WorktreeCleanupOutcome{Refusal: refusal}, nil
		}
		return WorktreeCleanupOutcome{}, err
	}
	generation, err := pin.host.embedded.removeGate.Capture(hostapi.CapSessionsDelete)
	if err != nil {
		return WorktreeCleanupOutcome{}, err
	}
	opts := cleanup.toCore()
	if hasRecord {
		// Known-stale stop: compare the target the user confirmed with the target Core reports now.
		// This is read-only and best-effort; Core re-inspects under its exclusive lease and its own
		// matrix remains authoritative.
		current, err := pin.engine.InspectSessionWorktree(ctx, sessionID)
		if err != nil {
			return WorktreeCleanupOutcome{}, err
		}
		if err := worktreeIdentityDrift(rec.inspection, current); err != nil {
			refusal, _ := staleTargetRefusal(err)
			return WorktreeCleanupOutcome{Refusal: refusal}, nil
		}
		opts.Expect = rec.inspection.Expectation()
	}
	if r.deleteDispatchHook != nil {
		r.deleteDispatchHook("remove", pin.workspace, pin.generation, sessionID)
	}
	release, err := pin.host.embedded.removeGate.HoldGeneration(ctx, hostapi.CapSessionsDelete, generation, hostapi.CapSessionDeleteConfirm)
	if err != nil {
		return WorktreeCleanupOutcome{}, err
	}
	defer release()
	observedAfter := r.worktreeObservationMark()
	result, err := pin.engine.RemoveSessionWorktree(ctx, sessionID, opts)
	if err != nil {
		if refusal := r.worktreeRefusal(pin, sessionID, err, observedAfter); refusal != nil {
			return WorktreeCleanupOutcome{Refusal: refusal}, nil
		}
		return WorktreeCleanupOutcome{}, err
	}
	r.invalidateWorktreeInspectionsForSession(sessionID)
	return WorktreeCleanupOutcome{Result: &result}, nil
}

// DeleteSession deletes the session, its worktree under the same matrix, and its finished temporary
// subagents through Host session.delete. Unlike removing the worktree, it also deletes the transcript.
// An unresolved or cleanup-pending answer is never a success or a signal to replay.
//
// When the call carries an inspection token, the session's runtime kind is re-read through the Host
// row before dispatch: a local target that became a worktree (or the reverse) is refused. The Host
// row does not carry the checkout's HEAD or status digest, and this binding makes no Engine call, so
// the delete also requires that Core's inspection was read again after the confirmed one was issued
// and observed the same target (bindWorktreeInspection, OPUS-R5-D01). A read that observed a change
// already removed the confirmation. Either way a target that is known to differ is refused with zero
// Host mutations, and the delete itself never falls back to the Engine. These are Desktop's
// non-atomic stops: a change after the last read is judged by Core alone (DT04-CR-19).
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
	pin := workspacePin{
		generation: r.generation,
		workspace:  r.workspace,
		engine:     r.engine,
		host:       h,
	}
	rec, hasRecord, err := r.validateWorktreeTargetLocked(pin, sessionID, "delete", cleanup, requireBinding)
	if err != nil {
		if refusal, ok := staleTargetRefusal(err); ok {
			return DeleteSessionOutcome{Refusal: refusal}, nil
		}
		return DeleteSessionOutcome{}, err
	}
	if requireBinding && h.apiMinor < 3 {
		return DeleteSessionOutcome{}, hostapi.NewError(hostapi.CodeVersionIncompatible, "confirmed deletion requires Host API 1.3")
	}
	if hasRecord {
		if err := r.deleteTargetRuntimeDrift(ctx, h, sessionID, rec); err != nil {
			if refusal, ok := staleTargetRefusal(err); ok {
				return DeleteSessionOutcome{Refusal: refusal}, nil
			}
			return DeleteSessionOutcome{}, err
		}
		// Looked up again after the Host read, so a re-read that observed a change in the meantime
		// is honored.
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
			exp := rec.inspection.Expectation()
			req.Expect = &hostapi.WorktreeExpectation{RuntimeKind: exp.RuntimeKind, Role: exp.Role,
				Branch: exp.Branch, CheckoutIdentity: exp.CheckoutIdentity, Head: exp.Head,
				StatusDigest: exp.StatusDigest, HasIgnored: exp.HasIgnored}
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

func (r *Runtime) SessionGitStatus(ctx context.Context, sessionID string) (GitStatus, error) {
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return GitStatus{}, ErrNoWorkspace
	}
	return engine.SessionGitStatus(ctx, sessionID)
}

func (r *Runtime) SessionGitDiff(ctx context.Context, sessionID, path string, staged bool) (GitDiff, error) {
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return GitDiff{}, ErrNoWorkspace
	}
	return engine.SessionGitDiff(ctx, sessionID, path, staged)
}

func (r *Runtime) SessionGitStage(ctx context.Context, sessionID, path string) (GitActionResult, error) {
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return GitActionResult{}, ErrNoWorkspace
	}
	return engine.SessionGitStage(ctx, sessionID, path)
}

func (r *Runtime) SessionGitUnstage(ctx context.Context, sessionID, path string) (GitActionResult, error) {
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return GitActionResult{}, ErrNoWorkspace
	}
	return engine.SessionGitUnstage(ctx, sessionID, path)
}

func (r *Runtime) SessionGitRevert(ctx context.Context, sessionID, path string) (GitActionResult, error) {
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return GitActionResult{}, ErrNoWorkspace
	}
	return engine.SessionGitRevert(ctx, sessionID, path)
}

func (r *Runtime) SessionGitCommit(ctx context.Context, sessionID, message string) (GitActionResult, error) {
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return GitActionResult{}, ErrNoWorkspace
	}
	return engine.SessionGitCommit(ctx, sessionID, message)
}

func (r *Runtime) SessionGitPush(ctx context.Context, sessionID string) (GitActionResult, error) {
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return GitActionResult{}, ErrNoWorkspace
	}
	return engine.SessionGitPush(ctx, sessionID)
}

func (r *Runtime) WorktreeConflicts(ctx context.Context) ([]WorktreeConflict, error) {
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return nil, ErrNoWorkspace
	}
	return engine.WorktreeConflicts(ctx)
}

func (r *Runtime) WorktreeHandoffPlan(ctx context.Context, sessionID string) (WorktreeHandoffPlan, error) {
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return WorktreeHandoffPlan{}, ErrNoWorkspace
	}
	return engine.WorktreeHandoffPlan(ctx, sessionID)
}

// ApplySessionWorktree cherry-picks the worktree's commits onto the main checkout.
// Core refuses while the session or any borrower runs (ErrRunHeld, ErrWorktreeBusy)
// and serializes Applies on the main checkout.
func (r *Runtime) ApplySessionWorktree(ctx context.Context, sessionID string) (WorktreeApplyResult, error) {
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return WorktreeApplyResult{}, ErrNoWorkspace
	}
	return engine.ApplySessionWorktree(ctx, sessionID)
}
