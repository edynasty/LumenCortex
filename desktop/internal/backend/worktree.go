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
type WorktreeInspection = lcx.WorktreeInspection
type WorktreeCleanup = lcx.WorktreeCleanup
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
// errors stay errors.
func worktreeRefusal(err error) *WorktreeRefusal {
	out := &WorktreeRefusal{Message: err.Error()}
	var refusal *lcx.WorktreeRefusal
	var dependents *lcx.DependentsError
	switch {
	case errors.As(err, &dependents):
		out.Code, out.Dependents = WorktreeRefusalDependents, dependents.Dependents
		return out
	case errors.As(err, &refusal):
		inspection := refusal.Inspection
		out.Inspection = &inspection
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

// InspectSessionWorktree is Core's read of what a cleanup of the session's worktree
// would affect; the UI shows it before offering KeepBranch or Discard.
func (r *Runtime) InspectSessionWorktree(ctx context.Context, sessionID string) (WorktreeInspection, error) {
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return WorktreeInspection{}, ErrNoWorkspace
	}
	return engine.InspectSessionWorktree(ctx, sessionID)
}

// RemoveSessionWorktree unbinds the session from its worktree under Core's cleanup
// matrix; the session stays. A Discard is re-validated by Core against the HEAD and
// status digest it carries.
func (r *Runtime) RemoveSessionWorktree(ctx context.Context, sessionID string, cleanup WorktreeCleanup) (WorktreeCleanupOutcome, error) {
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return WorktreeCleanupOutcome{}, ErrNoWorkspace
	}
	result, err := engine.RemoveSessionWorktree(ctx, sessionID, cleanup)
	if err != nil {
		if refusal := worktreeRefusal(err); refusal != nil {
			return WorktreeCleanupOutcome{Refusal: refusal}, nil
		}
		return WorktreeCleanupOutcome{}, err
	}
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
	r.mu.RLock()
	h, err := r.hostLocked()
	r.mu.RUnlock()
	if err != nil {
		return DeleteSessionOutcome{}, err
	}
	if err := h.supported(hostapi.CapSessionsDelete); err != nil {
		return DeleteSessionOutcome{}, err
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
