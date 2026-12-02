package runtime

import (
	"context"
	"errors"

	"github.com/edynasty/LumenCortex/internal/session"
)

// CognitionMode is fixed once per Run at admission. The zero value inherits the
// database's persistent activation at that transaction, preserving host APIs.
type CognitionMode = session.CognitionMode

const (
	CognitionInherit  = session.CognitionInherit
	CognitionEnabled  = session.CognitionEnabled
	CognitionDisabled = session.CognitionDisabled
)

// Explicit enabled requires EnableCognition first. Explicit disabled refuses
// persistent activation; it never disables the project or changes another Run.
var ErrCognitionPostureConflict = session.ErrCognitionPostureConflict
var ErrRunCognitionDisabled = session.ErrRunCognitionDisabled
var ErrChildLaunchContract = session.ErrChildLaunchContract
var ErrOrphanChild = session.ErrOrphanChild
var ErrSessionStarted = session.ErrSessionStarted

type cognitionRunKey struct{}

func withCognitionRun(ctx context.Context, enabled bool) context.Context {
	return context.WithValue(ctx, cognitionRunKey{}, enabled)
}

func cognitionReadAllowed(ctx context.Context) bool {
	enabled, bound := ctx.Value(cognitionRunKey{}).(bool)
	return !bound || enabled
}

// admitCognitionRun runs under the session run lock, before child constraints,
// Reconcile, checks, lifecycle hooks, provider construction or model requests.
func (e *Engine) admitCognitionRun(ctx context.Context, id string, opts AgentOptions) (AgentOptions, error) {
	purpose, err := e.store.SessionPurpose(ctx, id)
	if err != nil {
		return opts, err
	}
	if (purpose == session.PurposeMaintenance) != opts.maintenance {
		return opts, errors.New("a maintenance session runs only as cognitive maintenance, and maintenance only on one")
	}
	runID, err := newRunID()
	if err != nil {
		return opts, err
	}
	a, err := e.store.AdmitLaunch(ctx, id, runID, opts.Cognition, opts.parentAdmission, opts.parentSessionID)
	if err != nil {
		return opts, err
	}
	opts.admission = &a
	return opts, nil
}

// DiscardUnstartedSession is initialization rollback, not ordinary deletion. The
// run lock spans the check and existing privacy deletion lifecycle, so another
// Engine cannot start or finish the session between the predicate and deletion.
// Active, previously executed and parent sessions are refused. Worktree safety,
// privacy fencing, pending cleanup and error reporting are unchanged.
func (e *Engine) DiscardUnstartedSession(ctx context.Context, id string, cleanup WorktreeCleanup) (DeleteSessionResult, error) {
	return e.deleteSession(ctx, id, cleanup, true, nil, nil, nil)
}
