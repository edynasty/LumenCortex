package runtime

import (
	"context"
	"errors"

	"github.com/edynasty/LumenCortex/internal/session"
)

// ChildReconciliation is the advisory result of ReconcileNativeChild.
type ChildReconciliation = session.ChildReconciliation

const (
	ChildReconciled      = session.ChildReconciled
	ChildNeedsInspection = session.ChildNeedsInspection
	ChildNeedsRepair     = session.ChildNeedsRepair
	ChildNotInterrupted  = session.ChildNotInterrupted
)

// ReconcileNativeChild classifies the durable residue of one interrupted or stale-running native child of parentID. It is a
// targeted, database-only entry: it executes no tool, sends no request, cancels no job and grants no Resume. reconciled
// classifies residue only and is not permission to start another Run; a child with a queued, running or unknown job needs repair.
func (e *Engine) ReconcileNativeChild(ctx context.Context, parentID, childID string) (out ChildReconciliation, err error) {
	lock, err := e.acquireRun(ctx, childID)
	if err != nil {
		return ChildReconciliation{}, err
	}
	defer func() {
		if releaseErr := lock.Release(); releaseErr != nil {
			out, err = ChildReconciliation{}, errors.Join(err, releaseErr)
		}
	}()
	out, err = e.store.ReconcileNativeChild(ctx, parentID, childID)
	if err != nil {
		return ChildReconciliation{}, err
	}
	return out, nil
}
