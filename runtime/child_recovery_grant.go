package runtime

import (
	"context"
	"errors"

	"github.com/edynasty/LumenCortex/internal/session"
)

func (e *Engine) NativeChildGrant(ctx context.Context, c ChildRecoveryCommand, checkIntent bool) (string, error) {
	return e.store.NativeChildGrant(ctx, c, checkIntent)
}

func (e *Engine) NativeChildRecoveryDecision(ctx context.Context, nativeID, parentID, childID, runID string, epoch int64) (action, stage string, result ChildRecoveryResult, err error) {
	return e.store.NativeChildRecoveryDecision(ctx, nativeID, parentID, childID, runID, epoch)
}

// AuthorizeNativeChildRecovery reserves exactly one additional fault Resume after
// exhaustion. Pass the SAME command to RecoverNativeChild to execute it. Granting
// and repeating a grant never start a Run. A later epoch needs a new Host decision.
func (s *RunSupervisor) AuthorizeNativeChildRecovery(ctx context.Context, c ChildRecoveryCommand) error {
	return s.authorizeNativeChildRecovery(ctx, c, "")
}

func (s *RunSupervisor) AuthorizeNativeChildRecoveryExpected(ctx context.Context, c ChildRecoveryCommand, revision string) error {
	if revision == "" {
		return session.ErrRunAdmission
	}
	return s.authorizeNativeChildRecovery(session.WithRecoveryRevision(ctx, c, revision), c, revision)
}

func (s *RunSupervisor) authorizeNativeChildRecovery(ctx context.Context, c ChildRecoveryCommand, revision string) (retErr error) {
	if c.Action != ChildResume || c.IsParentResume() {
		return session.ErrRunAdmission
	}
	ctx = session.WithHostRecovery(ctx, c)
	e := s.engine
	if revision != "" {
		lock, err := e.acquireRun(ctx, c.ChildID)
		if err != nil {
			return err
		}
		defer finishRecoveryRelease(&retErr, lock.Release)
		if err := e.checkD10RecoveryPin(ctx, c, d10RecoveryPin{revision: revision}); err != nil {
			return err
		}
		return s.authorizeNativeChildRecoveryUnderLock(ctx, c, revision)
	}
	// Repeated decisions and read-only children need no filesystem access. A
	// new execution grant needs a current observation before it can be reserved.
	if err := e.store.AuthorizeChildRecovery(ctx, c, ""); !errors.Is(err, ErrWorktreeUnverifiable) {
		return err
	}
	lock, err := e.acquireRun(ctx, c.ChildID)
	if err != nil {
		return err
	}
	defer finishRecoveryRelease(&retErr, lock.Release)
	return s.authorizeNativeChildRecoveryUnderLock(ctx, c, "")
}

func (s *RunSupervisor) authorizeNativeChildRecoveryUnderLock(ctx context.Context, c ChildRecoveryCommand, revision string) (retErr error) {
	e := s.engine
	if revision != "" {
		if err := e.store.AuthorizeChildRecovery(ctx, c, ""); !errors.Is(err, ErrWorktreeUnverifiable) {
			return err
		}
	}
	_, lease, err := e.leaseWorkspaceMode(ctx, c.ChildID, true)
	if err != nil {
		return err
	}
	defer finishRecoveryRelease(&retErr, lease.Release)
	launch, err := e.store.ChildLaunch(ctx, c.ChildID)
	if err != nil {
		return err
	}
	if launch == nil || launch.ParentID != c.ParentID || launch.Kind != RelationExecution {
		return ErrChildLaunchContract
	}
	measured, err := e.childWorktreeDigest(ctx, launch)
	if err != nil {
		return err
	}
	if err := e.checkD10RecoveryPin(ctx, c, d10RecoveryPin{revision: revision}); err != nil {
		return err
	}
	return e.store.AuthorizeChildRecovery(ctx, c, measured)
}

// finishRecoveryRelease preserves the operation error as well as release uncertainty.
// Called even after the native store commits: release failure must not become success.
func finishRecoveryRelease(result *error, release func() error) {
	if e := release(); e != nil {
		*result = errors.Join(*result, e)
	}
}
