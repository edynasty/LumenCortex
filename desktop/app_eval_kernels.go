package main

import (
	"context"

	"github.com/edynasty/LumenCortex-Desktop/internal/backend"
)

// Eval kernel control for the Desktop inspector: the persistent Python and JavaScript workers of a
// session, their enforcement, one console execution and the session's process census. Every method
// is a thin pass-through; Core owns the kernels, the bounds and the census.
func (a *App) EvalKernels(sessionID string) ([]backend.EvalKernel, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.EvalKernels(ctx, sessionID)
}

func (a *App) CreateEvalKernel(sessionID, runtimeID string) (backend.EvalKernel, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.CreateEvalKernel(ctx, sessionID, runtimeID)
}

// ExecuteEvalKernel blocks for as long as the cell runs. Core bounds the cell by the kernel's wall
// budget and ends it on InterruptEvalKernel (the request id Core reports as the kernel's
// ActiveRequestID). A call deadline shorter than that budget would have Core kill the worker under a
// legitimate cell and lose the kernel state, so the call runs under the app's lifetime only: it
// returns when the app shuts down, and the kernel stays the daemon's (LIFE-02).
//
// generation is the kernel generation the panel read; the daemon session refuses the cell on a kernel
// that restarted since (0 binds none).
func (a *App) ExecuteEvalKernel(sessionID, kernelID, code string, inputs []backend.EvalKernelInput, generation float64) (backend.EvalKernelResult, error) {
	base := a.ctx
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithCancel(base)
	defer cancel()
	defer context.AfterFunc(a.life, cancel)()
	return a.backend.ExecuteEvalKernel(ctx, sessionID, kernelID, code, inputs, uint64(generation))
}

func (a *App) InspectEvalKernel(sessionID, kernelID string, names []string, limit int) (backend.EvalKernelInspection, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.InspectEvalKernel(ctx, sessionID, kernelID, names, limit)
}

func (a *App) RestartEvalKernel(sessionID, kernelID string) (backend.EvalKernel, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.RestartEvalKernel(ctx, sessionID, kernelID)
}

func (a *App) ResetEvalKernel(sessionID, kernelID string) (backend.EvalKernel, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.ResetEvalKernel(ctx, sessionID, kernelID)
}

func (a *App) InterruptEvalKernel(sessionID, kernelID, requestID string, generation float64) (backend.EvalKernelInterruptOutcome, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.InterruptEvalKernel(ctx, sessionID, kernelID, requestID, uint64(generation))
}

func (a *App) CloseEvalKernel(sessionID, kernelID string) error {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.CloseEvalKernel(ctx, sessionID, kernelID)
}

// ProcessCensus lists the session's supervised child processes with the enforcement actually applied.
func (a *App) ProcessCensus(sessionID string) ([]backend.ProcessInfo, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.ProcessCensus(ctx, sessionID)
}
