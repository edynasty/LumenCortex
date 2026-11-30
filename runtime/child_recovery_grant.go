package runtime

import (
	"context"
	"errors"

	"github.com/edynasty/LumenCortex/internal/session"
)

// AuthorizeNativeChildRecovery reserves exactly one additional fault Resume after
// exhaustion. Pass the SAME command to RecoverNativeChild to execute it. Granting
// and repeating a grant never start a Run. A later epoch needs a new Host decision.
func (s *RunSupervisor) AuthorizeNativeChildRecovery(ctx context.Context, c ChildRecoveryCommand) error {
	if c.Action != ChildResume || c.IsParentResume() {
		return session.ErrRunAdmission
	}
	ctx = session.WithHostRecovery(ctx, c)
	e := s.engine
	// Repeated decisions and read-only children need no filesystem access. A
	// new execution grant needs a current observation before it can be reserved.
	if err := e.store.AuthorizeChildRecovery(ctx, c, ""); !errors.Is(err, ErrWorktreeUnverifiable) {
		return err
	}
	lock, err := e.acquireRun(ctx, c.ChildID)
	if err != nil {
		return err
	}
	defer lock.Release()
	_, lease, err := e.leaseWorkspaceMode(ctx, c.ChildID, true)
	if err != nil {
		return err
	}
	defer lease.Release()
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
	return e.store.AuthorizeChildRecovery(ctx, c, measured)
}
