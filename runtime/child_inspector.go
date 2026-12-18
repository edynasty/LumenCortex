package runtime

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/runlock"
	"github.com/edynasty/LumenCortex/internal/session"
)

// Inspection is the Host's explicit, body-free observation of one unknown effect of an interrupted native child. It is
// advisory: it executes nothing, sends no request, cancels no job and grants no Resume.
type (
	ChildInspectionCommand = session.ChildInspectionCommand
	ChildInspectionReview  = session.ChildInspectionReview
	ChildInspectionQuery   = session.ChildInspectionQuery
	ChildInspectionReceipt = session.ChildInspectionReceipt
	ChildInspectionPage    = session.ChildInspectionPage
)

// Dispositions a Host may record on an inspection. None of them starts, retries or repairs anything.
const (
	InspectDisposeAck    = session.InspectDisposeAck
	InspectDisposeRepair = session.InspectDisposeRepair
	InspectDisposeAuthz  = session.InspectDisposeAuthz
)

// ErrInspectionBinding reports that the child's workspace binding could not be proven. It carries no path.
var ErrInspectionBinding = errors.New("inspection binding is not proven")

// InspectNativeChildEffect records one body-free inspection of an unknown effect of an interrupted native child, pinned to
// the child's current Run and epoch. The child's run lock is held throughout; a managed worktree is also held under its
// exclusive lease through the final commit. A reused command id returns the stored receipt.
func (e *Engine) InspectNativeChildEffect(ctx context.Context, parentID, childID string, c ChildInspectionCommand) (out ChildInspectionReceipt, err error) {
	runLock, err := e.acquireRun(ctx, childID)
	if err != nil {
		return ChildInspectionReceipt{}, err
	}
	var lease *runlock.Lock
	defer func() {
		if lease != nil {
			if releaseErr := lease.Release(); releaseErr != nil {
				out, err = ChildInspectionReceipt{}, errors.Join(err, releaseErr)
			}
		}
		if releaseErr := runLock.Release(); releaseErr != nil {
			out, err = ChildInspectionReceipt{}, errors.Join(err, releaseErr)
		}
	}()
	launch, err := e.store.ChildLaunch(ctx, childID)
	if err != nil {
		return ChildInspectionReceipt{}, err
	}
	if launch == nil {
		return ChildInspectionReceipt{}, session.ErrChildLaunchContract
	}
	observe := func(ctx context.Context, src session.InspectorSource) (session.InspectorObservation, error) {
		if launch.Workspace.Kind == RuntimeWorktree && lease == nil {
			l, err := e.acquireWorktreeLease(launch.Workspace.Path, true)
			if err != nil {
				return session.InspectorObservation{}, err
			}
			lease = l
		}
		svc, err := e.inspectionService(ctx, childID, launch)
		if err != nil {
			return session.InspectorObservation{}, err
		}
		bounded, cancel := context.WithTimeout(ctx, inspectionTimeout)
		defer cancel()
		obs, dec, reason, digest := svc.ObserveInspection(bounded, src.ExecutionID, src.PreRef, src.Witness)
		if err := bounded.Err(); err != nil {
			return session.InspectorObservation{}, err
		}
		if e.afterEffectSample != nil {
			e.afterEffectSample()
		}
		return session.InspectorObservation{Observation: obs, Decision: dec, Reason: reason, CurrentDigest: digest}, nil
	}
	return e.store.InspectChild(ctx, parentID, childID, c, observe)
}

// inspectionTimeout bounds one observation, so a stalled workspace read cannot hold the child's locks indefinitely.
const inspectionTimeout = 5 * time.Second

// inspectionService proves the child's launch binding against the recorded runtime and the git registration, and returns a
// repository reader rooted at that exact workspace, with the private state directory excluded. A managed worktree is proven
// only when the child owns it, its base matches the launch, the worktree role is owner, and git registers the exact path and
// branch. Nothing is read before the binding is proven.
func (e *Engine) inspectionService(ctx context.Context, childID string, launch *session.ChildLaunchContract) (*repository.Service, error) {
	recorded, err := e.recordedRuntime(ctx, childID)
	if err != nil {
		return nil, ErrInspectionBinding
	}
	b := launch.Workspace
	switch b.Kind {
	case RuntimeLocal:
		if recorded.Kind != RuntimeLocal || !sameDirectory(b.Path, e.workspace) {
			return nil, ErrInspectionBinding
		}
		return e.repo.WithInspectionStateDir(e.repoDir), nil
	case RuntimeWorktree:
		if recorded.Provisioning || recorded.Kind != RuntimeWorktree || b.Owner != childID || recorded.Owner != childID ||
			filepath.Clean(recorded.Path) != filepath.Clean(b.Path) || recorded.Branch != b.Branch || recorded.Base != b.Base {
			return nil, ErrInspectionBinding
		}
		role, owner, reason, err := e.worktreeRole(ctx, childID, recorded)
		if err != nil || role != WorktreeOwner || owner != childID || reason != "" {
			return nil, ErrInspectionBinding
		}
		worktrees, err := e.repo.GitWorktrees(ctx)
		if err != nil {
			return nil, ErrInspectionBinding
		}
		path := e.worktreeResourcePath(b.Path)
		registered := false
		for _, w := range worktrees {
			if sameDirectory(w.Path, path) && !w.Detached && !w.Prunable && w.Branch == b.Branch {
				registered = true
				break
			}
		}
		if !registered {
			return nil, ErrInspectionBinding
		}
		svc, err := repository.New(path)
		if err != nil {
			return nil, ErrInspectionBinding
		}
		return svc.WithInspectionStateDir(e.repoDir), nil
	}
	return nil, ErrInspectionBinding
}

// Sentinels a Host classifies without importing internal/session. They name the refusal, never a path.
var (
	ErrInspectionStale      = session.ErrRunSuperseded
	ErrInspectionFenced     = session.ErrFenced
	ErrInspectionTransition = session.ErrInvalidTransition
	ErrInspectionInvalid    = session.ErrInvalid
)

// ReviewNativeChildEffect records a host disposition of one committed inspection of the child's current Run.
func (e *Engine) ReviewNativeChildEffect(ctx context.Context, parentID, childID string, c ChildInspectionReview) (ChildInspectionReceipt, error) {
	runLock, err := e.acquireRun(ctx, childID)
	if err != nil {
		return ChildInspectionReceipt{}, err
	}
	out, err := e.store.ReviewChildInspection(ctx, parentID, childID, c)
	if releaseErr := runLock.Release(); releaseErr != nil {
		return ChildInspectionReceipt{}, errors.Join(err, releaseErr)
	}
	if err != nil {
		return ChildInspectionReceipt{}, err
	}
	return out, nil
}

func (e *Engine) ReviewNativeChildEffectCAS(ctx context.Context, parentID, childID string, c ChildInspectionReview, expectedExecutionID, expectedEvidenceDigest string, expectedReviewID *string) (out ChildInspectionReceipt, err error) {
	runLock, err := e.acquireRun(ctx, childID)
	if err != nil {
		return ChildInspectionReceipt{}, err
	}
	defer func() {
		if releaseErr := runLock.Release(); releaseErr != nil {
			out, err = ChildInspectionReceipt{}, errors.Join(err, releaseErr)
		}
	}()
	return e.store.ReviewChildInspectionCAS(ctx, parentID, childID, c, expectedExecutionID, expectedEvidenceDigest, expectedReviewID)
}

type ChildCurrentEffect = session.ChildCurrentEffect

func (e *Engine) NativeChildCurrentEffect(ctx context.Context, parentID, childID, runID string, epoch int64, executionID string) (ChildCurrentEffect, error) {
	return e.store.NativeChildCurrentEffect(ctx, parentID, childID, runID, epoch, executionID)
}

func (e *Engine) NativeChildInspectionWithCurrent(ctx context.Context, parentID, childID, runID string, epoch int64, commandID string, revision ...string) (ChildInspectionReceipt, ChildCurrentEffect, error) {
	return e.store.NativeChildInspectionWithCurrent(ctx, parentID, childID, runID, epoch, commandID, revision...)
}

type ChildEffectsWithCurrentPage = session.ChildEffectsWithCurrentPage

func (e *Engine) NativeChildEffectsWithCurrent(ctx context.Context, parentID, childID string, q ChildEffectQuery, revision ...string) (ChildEffectsWithCurrentPage, error) {
	return e.store.NativeChildEffectsWithCurrent(ctx, parentID, childID, q, revision...)
}

func (e *Engine) NativeChildHistoricalInspection(ctx context.Context, parentID, childID, runID string, epoch int64, commandID string) (ChildInspectionReceipt, error) {
	return e.store.NativeChildHistoricalInspection(ctx, parentID, childID, runID, epoch, commandID)
}

// GetNativeChildInspection returns one stored inspection or review of the named Run and epoch. It reads only receipts.
func (e *Engine) GetNativeChildInspection(ctx context.Context, parentID, childID, runID string, epoch int64, commandID string) (ChildInspectionReceipt, error) {
	return e.store.GetChildInspection(ctx, parentID, childID, runID, epoch, commandID)
}

// ListNativeChildInspections pages the stored inspections of the named Run and epoch. It reads only receipts.
func (e *Engine) ListNativeChildInspections(ctx context.Context, parentID, childID string, q ChildInspectionQuery) (ChildInspectionPage, error) {
	return e.store.ListChildInspections(ctx, parentID, childID, q)
}

// ChildReadObservation is the body-free durable-result answer for one read-only call of a native child.
type ChildReadObservation = session.ChildReadObservation

// ObserveNativeChildRead reports, from one read-only snapshot, whether a read-only call of a native child has a durable
// result. It takes no lock, writes nothing and runs no tool.
func (e *Engine) ObserveNativeChildRead(ctx context.Context, parentID, childID, runID string, epoch int64, requestID, toolCallID string) (ChildReadObservation, error) {
	return e.store.ObserveChildRead(ctx, parentID, childID, runID, epoch, requestID, toolCallID)
}

// ObserveNativeChildReadExpected retains the established single-snapshot
// observation. Bracket it with the pinned subject; never return the observation
// when the revision changed while resolving the read.
func (e *Engine) ObserveNativeChildReadExpected(ctx context.Context, parentID, childID, runID string, epoch int64, requestID, toolCallID, revision string) (ChildReadObservation, error) {
	pin := d10RecoveryPin{revision: revision}
	command := ChildRecoveryCommand{ParentID: parentID, ChildID: childID, RunID: runID, Epoch: epoch}
	if err := e.checkD10RecoveryPin(ctx, command, pin); err != nil {
		return ChildReadObservation{}, err
	}
	out, err := e.store.ObserveChildRead(ctx, parentID, childID, runID, epoch, requestID, toolCallID)
	if err != nil {
		return ChildReadObservation{}, err
	}
	if err := e.checkD10RecoveryPin(ctx, command, pin); err != nil {
		return ChildReadObservation{}, err
	}
	return out, nil
}
