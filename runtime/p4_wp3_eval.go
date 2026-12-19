package runtime

import (
	"context"

	"github.com/edynasty/LumenCortex/evalapi"
	"github.com/edynasty/LumenCortex/evalruntime"
)

// CloneEvalOptions snapshots host configuration, including the broker and boundary.
func CloneEvalOptions(opts *EvalOptions) *EvalOptions { return cloneEvalOptions(opts) }

// EvalConfiguration returns an independent copy of the options bound at Open.
// It never probes an interpreter or consumes a one-use broker grant.
func (e *Engine) EvalConfiguration() *EvalOptions { return cloneEvalOptions(e.evalOptions) }

// existingEvalHost never initializes the manager. Kernels are manager-local:
// an enabled but unopened manager cannot have any sessions yet.
func (e *Engine) existingEvalHost(ctx context.Context) (evalruntime.Host, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if e.evalOptions == nil {
		return nil, ErrEvalDisabled
	}
	e.evalMu.Lock()
	defer e.evalMu.Unlock()
	if e.evalManager == nil {
		return nil, evalapi.ErrNotFound
	}
	return e.evalManager, nil
}

// HostEvalSession applies the same owner-only rule as the kernel list. A
// runtime read grant is not authority to operate on another session's heap.
func (e *Engine) HostEvalSession(ctx context.Context, sessionID, evalID string) (evalapi.Session, error) {
	if err := e.evalSessionAllowed(ctx, sessionID); err != nil {
		return evalapi.Session{}, err
	}
	manager, err := e.existingEvalHost(ctx)
	if err != nil {
		return evalapi.Session{}, err
	}
	kernel, err := manager.Session(ctx, evalID, sessionID)
	if err != nil {
		return evalapi.Session{}, err
	}
	if kernel.OwnerID != sessionID {
		return evalapi.Session{}, evalapi.ErrNotFound
	}
	return kernel, nil
}

// HostCreateEvalSession revalidates admission after cold discovery, immediately
// before creating the owner's private workspace and starting its worker.
func (e *Engine) HostCreateEvalSession(ctx context.Context, sessionID, runtimeID string, before func(context.Context) error) (evalapi.Session, error) {
	if before == nil {
		return evalapi.Session{}, evalapi.ErrDenied
	}
	return e.createEvalSession(ctx, sessionID, runtimeID, "", before)
}

// HostExecuteEval keeps the normal execution hooks and tracking. The runtime
// checks the generation and calls before again after waiting for the kernel.
func (e *Engine) HostExecuteEval(ctx context.Context, sessionID string, req evalapi.Request, generation uint64, before func(context.Context) error) (evalapi.Result, error) {
	if before == nil {
		return evalapi.Result{}, evalapi.ErrDenied
	}
	return e.executeEval(ctx, sessionID, req, nil, generation, before)
}
