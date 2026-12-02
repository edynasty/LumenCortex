package main

import (
	"context"
	"github.com/edynasty/LumenCortex-Desktop/internal/backend"
	"time"
)

func (a *App) inspectionContext() (context.Context, context.CancelFunc) {
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithTimeout(ctx, 10*time.Second)
}

// controlContext allows a debugger control call to wait for a stop for as long as Core's own cap
// (30s) plus room to send the wait result, so the Wails timeout never turns a legitimate timeout
// StopInfo into a transport error.
func (a *App) controlContext() (context.Context, context.CancelFunc) {
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithTimeout(ctx, 35*time.Second)
}

// secondsToDuration converts a UI wait in seconds. Zero and negatives select Core's default wait;
// a value above Core's 30s cap is clamped here so the UI shows the same bound Core enforces.
func secondsToDuration(seconds float64) time.Duration {
	if seconds <= 0 {
		return 0
	}
	wait := time.Duration(seconds * float64(time.Second))
	if wait > 30*time.Second {
		wait = 30 * time.Second
	}
	return wait
}
func (a *App) QueryRuntimeEvents(q backend.RuntimeEventQuery) (backend.RuntimeEventPage, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.QueryRuntimeEvents(ctx, q)
}

// GetEventsHistory reads one page of the session's durable history through the Host (events.history).
// The timeline's text search does not come here: the page sends a search to ResumeRuntimeEvents.
func (a *App) GetEventsHistory(sessionID, after string, limit int) (backend.HostEventsPage, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.EventsHistory(ctx, sessionID, after, limit)
}
func (a *App) ResumeRuntimeEvents(q backend.RuntimeEventQuery) (backend.RuntimeEventPage, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.ResumeRuntimeEvents(ctx, q)
}
func (a *App) GetRunSnapshot(sessionID string) (backend.RunSnapshot, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.GetRunSnapshot(ctx, sessionID)
}
func (a *App) GetWorkerTree(sessionID string) (backend.WorkerTree, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.GetWorkerTree(ctx, sessionID)
}
func (a *App) GetExecutionTimeline(q backend.RuntimeEventQuery) (backend.RuntimeEventPage, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.GetExecutionTimeline(ctx, q)
}

func (a *App) GetRuntimeEventDetails(sessionID, eventID string) (backend.RuntimeEventDetails, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.GetRuntimeEventDetails(ctx, sessionID, eventID)
}
