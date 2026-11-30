package runtime

import (
	"context"

	"github.com/edynasty/LumenCortex/internal/session"
)

// AuthorizeNativeChildRecovery reserves exactly one additional fault Resume after
// exhaustion. Pass the SAME command to RecoverNativeChild to execute it. Granting
// and repeating a grant never start a Run. A later epoch needs a new Host decision.
func (s *RunSupervisor) AuthorizeNativeChildRecovery(ctx context.Context, c ChildRecoveryCommand) error {
	if c.Action != ChildResume {
		return session.ErrRunAdmission
	}
	return s.engine.store.AuthorizeChildRecovery(session.WithHostRecovery(ctx, c), c)
}
