package runtime

import (
	"context"
	"errors"

	"github.com/edynasty/LumenCortex/internal/session"
)

// ChildReconciliation is the advisory result of ReconcileNativeChild.
type ChildReconciliation = session.ChildReconciliation
type NativeChildSubject = session.NativeChildSubject

var ErrChildSubjectChanged = session.ErrChildSubjectChanged

func (e *Engine) NativeChildSubject(ctx context.Context, parentID, childID string) (NativeChildSubject, error) {
	return e.store.NativeChildSubject(ctx, parentID, childID)
}

func (e *Engine) ReconcileNativeChildExpected(ctx context.Context, parentID, childID, runID string, epoch int64, revision string) (out ChildReconciliation, err error) {
	lock, err := e.acquireRun(ctx, childID)
	if err != nil {
		return ChildReconciliation{}, err
	}
	defer func() {
		if releaseErr := lock.Release(); releaseErr != nil {
			out, err = ChildReconciliation{}, errors.Join(err, releaseErr)
		}
	}()
	return e.store.ReconcileNativeChildExpected(ctx, parentID, childID, runID, epoch, revision)
}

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

// ChildEffectQuery, UnknownChildEffect and ChildEffectPage are the public view of a native child's unknown tool effects.
type (
	ChildEffectQuery   = session.ChildEffectQuery
	UnknownChildEffect = session.UnknownChildEffect
	ChildEffectPage    = session.ChildEffectPage
)

// ListNativeChildUnknownEffects reads one bounded page of a native child's unknown tool effects. It changes nothing and
// authorizes no effect: it holds the child's run lock for the read, as the explicit reconciliation does.
func (e *Engine) ListNativeChildUnknownEffects(ctx context.Context, parentID, childID string, query ChildEffectQuery) (out ChildEffectPage, err error) {
	lock, err := e.acquireRun(ctx, childID)
	if err != nil {
		return ChildEffectPage{}, err
	}
	defer func() {
		if releaseErr := lock.Release(); releaseErr != nil {
			out, err = ChildEffectPage{}, errors.Join(err, releaseErr)
		}
	}()
	out, err = e.store.ListNativeChildUnknownEffects(ctx, parentID, childID, query)
	if err != nil {
		return ChildEffectPage{}, err
	}
	return out, nil
}
