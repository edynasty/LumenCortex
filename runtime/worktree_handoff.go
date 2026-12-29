package runtime

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/edynasty/LumenCortex/internal/commandeffect"
	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/runlock"
	"github.com/edynasty/LumenCortex/internal/taskstate"
)

// targetCheckoutLeaseID names the lease that serializes writes Apply makes to the
// main checkout.
const targetCheckoutLeaseID = "target_checkout"

type WorktreeHandoffPlan struct {
	SessionID        string         `json:"sessionId"`
	Runtime          SessionRuntime `json:"runtime"`
	TargetBranch     string         `json:"targetBranch,omitempty"`
	TargetHead       string         `json:"targetHead,omitempty"`
	SourceHead       string         `json:"sourceHead,omitempty"`
	Commits          []string       `json:"commits"`
	SourceFiles      []string       `json:"sourceFiles"`
	TargetFiles      []string       `json:"targetFiles"`
	OverlappingFiles []string       `json:"overlappingFiles"`
	SourceDirty      bool           `json:"sourceDirty"`
	TargetDirty      bool           `json:"targetDirty"`
	CanApply         bool           `json:"canApply"`
	BlockedReason    string         `json:"blockedReason,omitempty"`
}

type WorktreeApplyResult struct {
	Plan       WorktreeHandoffPlan `json:"plan"`
	Action     GitActionResult     `json:"action"`
	TargetHead string              `json:"targetHead"`
}

func (e *Engine) WorktreeHandoffPlan(ctx context.Context, sessionID string) (WorktreeHandoffPlan, error) {
	return e.worktreeHandoffPlan(ctx, sessionID, nil)
}

// wp8PlanStatus carries the WP8 pinned checkouts into the shared plan computation so the
// status observation happens exactly once, through the caller's authorized reads.
type wp8PlanStatus struct {
	source, target WP8Checkout
	incomplete     bool
}

// WP8WorktreePlan is the WP8 plan read: both checkouts are the caller's pinned ones, the
// status observation happens once through them, and cut observations report as incomplete.
func (e *Engine) WP8WorktreePlan(ctx context.Context, id string, src, dst WP8Checkout) (WorktreeHandoffPlan, bool, error) {
	ob := wp8PlanStatus{source: src, target: dst}
	p, err := e.worktreeHandoffPlan(ctx, id, &ob)
	return p, ob.incomplete, err
}

func (e *Engine) worktreeHandoffPlan(ctx context.Context, sessionID string, observed *wp8PlanStatus) (WorktreeHandoffPlan, error) {
	identity, err := e.SessionRuntime(ctx, sessionID)
	if err != nil {
		return WorktreeHandoffPlan{}, err
	}
	if identity.Kind != RuntimeWorktree {
		return WorktreeHandoffPlan{}, errors.New("session does not use a worktree runtime")
	}
	role, _, roleReason, err := e.worktreeRole(ctx, sessionID, identity)
	if err != nil {
		return WorktreeHandoffPlan{}, err
	}

	sourceRepo, err := repository.New(e.worktreeResourcePath(identity.Path))
	if err != nil {
		return WorktreeHandoffPlan{}, err
	}
	var sourceStatus, targetStatus repository.GitStatus
	if observed != nil {
		if role == WorktreeUncertain || identity.Head == "" || !sameDirectory(identity.Path, observed.source.root) {
			return WorktreeHandoffPlan{}, ErrWP8CheckoutUnavailable
		}
		var sc, tc bool
		sourceStatus.Files, sc, err = observed.source.Status(ctx)
		if err == nil {
			targetStatus.Files, tc, err = observed.target.Status(ctx)
		}
		observed.incomplete = !sc || !tc
	} else {
		sourceStatus, err = sourceRepo.GitStatus(ctx)
		if err == nil {
			targetStatus, err = e.repo.GitStatus(ctx)
		}
	}
	if err != nil {
		return WorktreeHandoffPlan{}, err
	}
	sourceHead, err := sourceRepo.GitHead(ctx)
	if err != nil {
		return WorktreeHandoffPlan{}, err
	}
	targetHead, err := e.repo.GitHead(ctx)
	if err != nil {
		return WorktreeHandoffPlan{}, err
	}
	targetBranch, err := e.repo.GitCurrentBranch(ctx)
	if err != nil {
		return WorktreeHandoffPlan{}, err
	}

	base := identity.Head
	if base == "" {
		return WorktreeHandoffPlan{}, errors.New("worktree base commit is missing")
	}
	commits, err := sourceRepo.GitUnappliedCommits(ctx, targetHead, sourceHead, base)
	if err != nil {
		return WorktreeHandoffPlan{}, err
	}
	sourceFiles, err := sourceRepo.GitChangedFilesBetween(ctx, base, sourceHead)
	if err != nil {
		return WorktreeHandoffPlan{}, err
	}
	targetFiles, err := e.repo.GitChangedFilesBetween(ctx, base, targetHead)
	if err != nil {
		return WorktreeHandoffPlan{}, err
	}
	overlap := intersectPaths(sourceFiles, targetFiles)

	plan := WorktreeHandoffPlan{
		SessionID:        sessionID,
		Runtime:          identity,
		TargetBranch:     targetBranch,
		TargetHead:       targetHead,
		SourceHead:       sourceHead,
		Commits:          commits,
		SourceFiles:      sourceFiles,
		TargetFiles:      targetFiles,
		OverlappingFiles: overlap,
		SourceDirty:      len(sourceStatus.Files) > 0,
		TargetDirty:      len(targetStatus.Files) > 0,
	}
	switch {
	case role == WorktreeBorrower:
		plan.BlockedReason = ErrWorktreeBorrowed.Error()
	case role == WorktreeUncertain:
		plan.BlockedReason = fmt.Sprintf("%s: %s", ErrWorktreeOwnership, roleReason)
	case plan.SourceDirty:
		plan.BlockedReason = "worktree has uncommitted changes"
	case plan.TargetDirty:
		plan.BlockedReason = "target workspace has uncommitted changes"
	case len(plan.Commits) == 0:
		plan.BlockedReason = "worktree has no commits to apply"
	case len(plan.OverlappingFiles) > 0:
		plan.BlockedReason = "worktree and target changed overlapping files"
	default:
		plan.CanApply = true
	}
	return plan, nil
}

// ApplySessionWorktree cherry-picks the worktree's unapplied commits onto the main
// checkout. Only the owner may apply (ErrWorktreeBorrowed, ErrWorktreeOwnership); it
// takes the session's run lock (ErrRunHeld) and the worktree's exclusive lease
// (ErrWorktreeBusy), so no run or host write is using the worktree meanwhile.
func (e *Engine) ApplySessionWorktree(ctx context.Context, sessionID string) (WorktreeApplyResult, error) {
	lock, err := e.acquireRun(ctx, sessionID)
	if err != nil {
		return WorktreeApplyResult{}, err
	}
	defer lock.Release()
	identity, err := e.SessionRuntime(ctx, sessionID)
	if err != nil {
		return WorktreeApplyResult{}, err
	}
	if identity.Kind == RuntimeWorktree {
		role, _, reason, err := e.worktreeRole(ctx, sessionID, identity)
		switch {
		case err != nil:
			return WorktreeApplyResult{}, err
		case role == WorktreeBorrower:
			return WorktreeApplyResult{}, ErrWorktreeBorrowed
		case role == WorktreeUncertain:
			return WorktreeApplyResult{}, fmt.Errorf("%w: %s", ErrWorktreeOwnership, reason)
		}
		lease, err := e.ownerCheckoutLease(ctx, sessionID, identity.Path)
		if err != nil {
			return WorktreeApplyResult{}, err
		}
		defer lease.Release()
		if err := e.checkWorkspaceJobs(ctx, identity.Path); err != nil {
			return WorktreeApplyResult{}, err
		}
	}
	// The cherry-pick writes the main checkout, which no source lease covers. One
	// exclusive target lease serializes Applies across sessions and processes, so the
	// plan is computed and executed against the same target HEAD and a failed pick
	// never aborts another Apply's sequence.
	target, err := runlock.TryAcquire(e.runDir(), targetCheckoutLeaseID)
	if errors.Is(err, runlock.ErrHeld) {
		return WorktreeApplyResult{}, fmt.Errorf("%w: another apply is updating the main checkout", ErrWorktreeBusy)
	}
	if err != nil {
		return WorktreeApplyResult{}, err
	}
	defer target.Release()
	plan, err := e.WorktreeHandoffPlan(ctx, sessionID)
	if err != nil {
		return WorktreeApplyResult{}, err
	}
	if !plan.CanApply {
		return WorktreeApplyResult{Plan: plan}, errors.New(plan.BlockedReason)
	}

	// Even a failed pick can leave a partial sequence or an unconfirmed abort.
	commandeffect.Mark(ctx)
	action, err := e.repo.GitCherryPick(ctx, plan.Commits)
	if err != nil {
		return WorktreeApplyResult{Plan: plan, Action: action}, err
	}
	head, err := e.repo.GitHead(ctx)
	if err != nil {
		return WorktreeApplyResult{Plan: plan, Action: action}, err
	}
	e.events.publish("worktree.applied", sessionID, map[string]any{
		"branch":     plan.Runtime.Branch,
		"commits":    len(plan.Commits),
		"targetHead": head,
	})
	// Applying discharges pending application only; the thread is latched done only if that was the
	// last obligation and there is acceptance evidence (ADR-0006 D2).
	e.latchEvidence(ctx, sessionID, taskstate.ReasonApply)
	return WorktreeApplyResult{Plan: plan, Action: action, TargetHead: head}, nil
}

func intersectPaths(left, right []string) []string {
	rightSet := make(map[string]struct{}, len(right))
	for _, path := range right {
		rightSet[path] = struct{}{}
	}
	out := make([]string, 0)
	for _, path := range left {
		if _, ok := rightSet[path]; ok {
			out = append(out, path)
		}
	}
	sort.Strings(out)
	return out
}
