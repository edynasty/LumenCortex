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
	Workspace           string `json:"workspace,omitempty"`
	WorkspaceGeneration uint64 `json:"workspaceGeneration,omitempty"`
	InspectionToken     string `json:"inspectionToken,omitempty"`
}

// WorktreeCleanup carries Core's cleanup choice plus Desktop's immutable target-owner binding
// (R3-SOL-07): expected workspace, generation, checkout path, operation ("delete"/"remove"), and
// inspection token. Verified atomically under Runtime.mu.RLock() before any Host/Engine mutation.
type WorktreeCleanup struct {
	KeepBranch                  bool             `json:"keepBranch,omitempty"`
	Discard                     *WorktreeDiscard `json:"discard,omitempty"`
	ExpectedWorkspace           string           `json:"expectedWorkspace,omitempty"`
	ExpectedWorkspaceGeneration uint64           `json:"expectedWorkspaceGeneration,omitempty"`
	ExpectedCheckoutPath        string           `json:"expectedCheckoutPath,omitempty"`
	ExpectedOperation           string           `json:"expectedOperation,omitempty"`
	InspectionToken             string           `json:"inspectionToken,omitempty"`
}

func (c WorktreeCleanup) toCore() lcx.WorktreeCleanup {
	return lcx.WorktreeCleanup{KeepBranch: c.KeepBranch, Discard: c.Discard}
}

func (c WorktreeCleanup) hasAnyBinding() bool {
	return c.ExpectedWorkspace != "" ||
		c.ExpectedWorkspaceGeneration != 0 ||
		c.ExpectedCheckoutPath != "" ||
		c.ExpectedOperation != "" ||
		c.InspectionToken != ""
}

// HasRequiredBinding reports whether all mandatory target-owner binding fields are populated.
func (c WorktreeCleanup) HasRequiredBinding() bool {
	return c.ExpectedWorkspace != "" &&
		c.ExpectedWorkspaceGeneration != 0 &&
		c.ExpectedOperation != "" &&
		c.InspectionToken != ""
}

type worktreeInspectionRecord struct {
	workspace    string
	generation   uint64
	host         *hostAdapter
	engine       *lcx.Engine
	sessionID    string
	checkoutPath string
	role         string
}

const maxWorktreeInspections = 256

func (r *Runtime) recordWorktreeInspection(pin workspacePin, sessionID, checkoutPath, role string) string {
	r.inspectionMu.Lock()
	defer r.inspectionMu.Unlock()
	if r.worktreeInspections == nil {
		r.worktreeInspections = make(map[string]worktreeInspectionRecord)
	}
	// Any earlier inspection token for the same session whose checkout path no longer matches the
	// newly observed path is stale and invalidated immediately (R3-SOL-07).
	for key, existing := range r.worktreeInspections {
		if existing.sessionID == sessionID && existing.checkoutPath != checkoutPath {
			delete(r.worktreeInspections, key)
		}
	}
	if len(r.worktreeInspections) >= maxWorktreeInspections {
		clear(r.worktreeInspections)
	}
	r.inspectionSeq++
	token := fmt.Sprintf("wtinsp-%d-%d", pin.generation, r.inspectionSeq)
	r.worktreeInspections[token] = worktreeInspectionRecord{
		workspace:    pin.workspace,
		generation:   pin.generation,
		host:         pin.host,
		engine:       pin.engine,
		sessionID:    sessionID,
		checkoutPath: checkoutPath,
		role:         role,
	}
	return token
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
	WorktreeRefusalDirty      = "dirty"
	WorktreeRefusalUnapplied  = "unapplied"
	WorktreeRefusalIgnored    = "ignored"
	WorktreeRefusalOwnership  = "ownership"
	WorktreeRefusalBorrowed   = "borrowed"
	WorktreeRefusalStale      = "stale"
	WorktreeRefusalBusy       = "busy"
	WorktreeRefusalRunHeld    = "runHeld"
	WorktreeRefusalDependents = "dependents"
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

// worktreeRefusal classifies err when it is a refusal the user can act on; other
// errors stay errors. Any embedded Core fresh inspection is stamped with the active workspace
// owner binding and a fresh inspection token so a subsequent retry remains bound (R3-SOL-07).
func (r *Runtime) worktreeRefusal(pin workspacePin, sessionID string, err error) *WorktreeRefusal {
	out := &WorktreeRefusal{Message: err.Error()}
	var refusal *lcx.WorktreeRefusal
	var dependents *lcx.DependentsError
	switch {
	case errors.As(err, &dependents):
		out.Code, out.Dependents = WorktreeRefusalDependents, dependents.Dependents
		return out
	case errors.As(err, &refusal):
		raw := refusal.Inspection
		token := r.recordWorktreeInspection(pin, sessionID, raw.Path, raw.Role)
		wrapped := WorktreeInspection{
			WorktreeInspection:  raw,
			Workspace:           pin.workspace,
			WorkspaceGeneration: pin.generation,
			InspectionToken:     token,
		}
		out.Inspection = &wrapped
	}
	codes := []struct {
		err  error
		code string
	}{
		{lcx.ErrWorktreeDirty, WorktreeRefusalDirty},
		{lcx.ErrWorktreeUnapplied, WorktreeRefusalUnapplied},
		{lcx.ErrWorktreeIgnored, WorktreeRefusalIgnored},
		{lcx.ErrWorktreeOwnership, WorktreeRefusalOwnership},
		{lcx.ErrWorktreeBorrowed, WorktreeRefusalBorrowed},
		{lcx.ErrDiscardStale, WorktreeRefusalStale},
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
// Purely in-memory against the pinned owner and immutable inspection table so MIGRATED_HOST
// DeleteSession never introduces direct Engine calls outside the allowlist.
func (r *Runtime) validateWorktreeTargetLocked(
	pin workspacePin,
	sessionID string,
	operation string,
	cleanup WorktreeCleanup,
	requireBinding bool,
) error {
	if requireBinding && !cleanup.HasRequiredBinding() {
		return fmt.Errorf("%w: missing required workspace, generation, operation, or inspection token binding", ErrDeleteTargetStale)
	}
	if !cleanup.hasAnyBinding() {
		return nil
	}
	if cleanup.ExpectedOperation != "" && cleanup.ExpectedOperation != operation {
		return fmt.Errorf("%w: operation %q does not match %q", ErrDeleteTargetStale, cleanup.ExpectedOperation, operation)
	}
	if cleanup.ExpectedWorkspace != "" && cleanup.ExpectedWorkspace != pin.workspace {
		return fmt.Errorf("%w: workspace %q does not match active %q", ErrDeleteTargetStale, cleanup.ExpectedWorkspace, pin.workspace)
	}
	if cleanup.ExpectedWorkspaceGeneration != 0 && cleanup.ExpectedWorkspaceGeneration != pin.generation {
		return fmt.Errorf("%w: workspace generation %d does not match active %d", ErrDeleteTargetStale, cleanup.ExpectedWorkspaceGeneration, pin.generation)
	}
	if cleanup.InspectionToken != "" {
		rec, ok := r.lookupWorktreeInspection(cleanup.InspectionToken)
		if !ok {
			return fmt.Errorf("%w: inspection token %q is unknown or invalidated", ErrDeleteTargetStale, cleanup.InspectionToken)
		}
		if rec.workspace != pin.workspace || rec.generation != pin.generation || rec.host != pin.host || rec.engine != pin.engine || rec.sessionID != sessionID {
			return fmt.Errorf("%w: inspection token %q does not belong to active workspace/session/host owner", ErrDeleteTargetStale, cleanup.InspectionToken)
		}
		if cleanup.ExpectedCheckoutPath != "" && rec.checkoutPath != cleanup.ExpectedCheckoutPath {
			return fmt.Errorf("%w: expected checkout %q does not match inspected %q", ErrDeleteTargetStale, cleanup.ExpectedCheckoutPath, rec.checkoutPath)
		}
	}
	return nil
}

// InspectSessionWorktree is Core's read of what a cleanup of the session's worktree
// would affect; the UI shows it before offering KeepBranch or Discard.
func (r *Runtime) InspectSessionWorktree(ctx context.Context, sessionID string) (WorktreeInspection, error) {
	pin, err := r.pinWorkspace()
	if err != nil {
		return WorktreeInspection{}, err
	}
	raw, err := pin.engine.InspectSessionWorktree(ctx, sessionID)
	if err != nil {
		return WorktreeInspection{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.engine == nil || r.host == nil || r.generation != pin.generation || r.engine != pin.engine || r.host != pin.host {
		return WorktreeInspection{}, ErrWorkspaceChanged
	}
	token := r.recordWorktreeInspection(pin, sessionID, raw.Path, raw.Role)
	return WorktreeInspection{
		WorktreeInspection:  raw,
		Workspace:           pin.workspace,
		WorkspaceGeneration: pin.generation,
		InspectionToken:     token,
	}, nil
}

// RemoveSessionWorktree unbinds the session from its worktree under Core's cleanup
// matrix; the session stays. A Discard is re-validated by Core against the HEAD and
// status digest it carries. Any target-owner binding supplied in cleanup is verified
// atomically under Runtime.mu.RLock() before touching Engine.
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
	if err := r.validateWorktreeTargetLocked(pin, sessionID, "remove", cleanup, requireBinding); err != nil {
		return WorktreeCleanupOutcome{}, err
	}
	if r.deleteDispatchHook != nil {
		r.deleteDispatchHook("remove", pin.workspace, pin.generation, sessionID)
	}
	result, err := pin.engine.RemoveSessionWorktree(ctx, sessionID, cleanup.toCore())
	if err != nil {
		if refusal := r.worktreeRefusal(pin, sessionID, err); refusal != nil {
			return WorktreeCleanupOutcome{Refusal: refusal}, nil
		}
		return WorktreeCleanupOutcome{}, err
	}
	r.invalidateWorktreeInspectionsForSession(sessionID)
	return WorktreeCleanupOutcome{Result: &result}, nil
}

// DeleteSession deletes the session, its worktree under the same matrix, and its finished temporary
// subagents through the Host's session.delete (DT-04, MIGRATED_HOST). It is a different operation from
// removing the worktree: the session and its transcript are gone afterwards. Core authorizes the
// deletion and each of its effects (jobs, worktree, fence); a refusal is reported, never retried
// through the Engine. A failure after Core committed the deletion as cleanup_pending is an error: Core
// owns finishing it (the next deletion of the session or the next Open), and the page does not
// present the session as deleted.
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
	if err := r.validateWorktreeTargetLocked(pin, sessionID, "delete", cleanup, requireBinding); err != nil {
		return DeleteSessionOutcome{}, err
	}
	if r.deleteDispatchHook != nil {
		r.deleteDispatchHook("delete", pin.workspace, pin.generation, sessionID)
	}
	req := hostapi.DeleteSessionRequest{Scope: h.client.Session(sessionID), KeepBranch: cleanup.KeepBranch}
	if cleanup.Discard != nil {
		req.Discard = &hostapi.WorktreeDiscard{ExpectHead: cleanup.Discard.ExpectHead, ExpectStatusDigest: cleanup.Discard.ExpectStatusDigest}
	}
	result, err := h.client.DeleteSession(ctx, req)
	if err != nil {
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

// hostDeleteRefusal classifies the Host refusals the cleanup dialog can act on. Anything else
// (PERMISSION_DENIED, NOT_FOUND, an internal failure, a cleanup Core left pending) stays an error.
func hostDeleteRefusal(err error) *WorktreeRefusal {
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
