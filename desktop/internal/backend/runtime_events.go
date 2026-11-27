package backend

import (
	"context"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

type RuntimeEventQuery = lcx.RuntimeEventQuery
type RuntimeEventPage = lcx.RuntimeEventPage
type RunSnapshot = lcx.RunSnapshot
type WorkerTree = lcx.WorkerTree
type RuntimeEventDetails = lcx.RuntimeEventDetails

func (r *Runtime) QueryRuntimeEvents(ctx context.Context, q RuntimeEventQuery) (RuntimeEventPage, error) {
	engine, err := r.currentEngine()
	if err != nil {
		return RuntimeEventPage{}, err
	}
	return engine.QueryRuntimeEvents(ctx, q)
}
func (r *Runtime) ResumeRuntimeEvents(ctx context.Context, q RuntimeEventQuery) (RuntimeEventPage, error) {
	engine, err := r.currentEngine()
	if err != nil {
		return RuntimeEventPage{}, err
	}
	return engine.ResumeRuntimeEvents(ctx, q)
}
func (r *Runtime) GetRunSnapshot(ctx context.Context, sessionID string) (RunSnapshot, error) {
	engine, err := r.currentEngine()
	if err != nil {
		return RunSnapshot{}, err
	}
	return engine.GetRunSnapshot(ctx, sessionID)
}
func (r *Runtime) GetWorkerTree(ctx context.Context, sessionID string) (WorkerTree, error) {
	r.mu.RLock()
	supervisor := r.supervisor
	r.mu.RUnlock()
	if supervisor == nil {
		return WorkerTree{}, ErrNoWorkspace
	}
	return supervisor.GetWorkerTree(ctx, sessionID)
}
func (r *Runtime) GetExecutionTimeline(ctx context.Context, q RuntimeEventQuery) (RuntimeEventPage, error) {
	engine, err := r.currentEngine()
	if err != nil {
		return RuntimeEventPage{}, err
	}
	return engine.GetExecutionTimeline(ctx, q)
}

func (r *Runtime) GetRuntimeEventDetails(ctx context.Context, sessionID, eventID string) (RuntimeEventDetails, error) {
	engine, err := r.currentEngine()
	if err != nil {
		return RuntimeEventDetails{}, err
	}
	return engine.GetRuntimeEventDetails(ctx, sessionID, eventID)
}
