package main

import (
	"context"
	"time"

	"github.com/edynasty/LumenCortex/desktop/internal/backend"
)

// GetLSPDiagnosticsStatus returns the classified shared-disk diagnostics view
// (not-running, not-published, stale, clean, or published) without starting a language server.
// When syncDisk is true and the mapped server is already live and ready in daemon mode, it
// explicitly synchronizes the file from disk before reading diagnostics.
func (a *App) GetLSPDiagnosticsStatus(sessionID, path, language string, syncDisk bool) (backend.LSPDiagnosticsResult, error) {
	return a.backend.LSPDiagnosticsStatus(context.Background(), sessionID, path, language, syncDisk)
}

// GetProgramDebugHost reports the debugger configuration and the open project's adapters; it needs
// no session, so Settings can show it.
func (a *App) GetProgramDebugHost() (backend.ProgramDebugHost, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.ReadProgramDebugHost(ctx)
}

func (a *App) GetProgramDebugState(id string) (backend.ProgramDebugState, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.ProgramDebugState(ctx, id)
}
func (a *App) SetProgramDebugGrant(id string, g backend.ProgramDebugGrant) error {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.ProgramDebugGrant(ctx, id, g)
}
func (a *App) StartProgramDebug(o backend.ProgramDebugStart) (backend.ProgramDebugSnapshot, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.ProgramDebugStart(ctx, o)
}

// ControlAndWaitProgramDebug resumes, steps or pauses and waits for the stop. The inspector uses
// this one call, so the StopInfo (reason, frames, exception) and the async/timeout state come back
// with the control result instead of being guessed by polling. A stop action carries the caller's
// terminate-or-detach choice, as StopProgramDebug does.
func (a *App) ControlAndWaitProgramDebug(c backend.ProgramDebugControl, timeoutSec float64, async bool, terminateDebuggee bool) (backend.ProgramDebugStop, error) {
	// The wait may legitimately run to Core's 30s cap; the inspection context must not cut it short.
	ctx, cancel := a.controlContext()
	defer cancel()
	return a.backend.ProgramDebugControlWait(ctx, c, backend.ProgramDebugWait{
		Timeout: secondsToDuration(timeoutSec), Async: async,
	}, terminateDebuggee)
}

// StopProgramDebug stops the session and returns the cleanup Core ran (disconnect, detach or kill).
func (a *App) StopProgramDebug(c backend.ProgramDebugControl, terminateDebuggee bool) (backend.ProgramDebugStopResult, error) {
	ctx, cancel := a.controlContext()
	defer cancel()
	return a.backend.ProgramDebugStop(ctx, c, terminateDebuggee)
}

func (a *App) TakeoverProgramDebug(c backend.ProgramDebugControl, owner string) (backend.ProgramDebugSnapshot, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.ProgramDebugTakeover(ctx, c, owner)
}

// SetProgramBreakpoints returns the adapter's verification of each line, never an echo of the request.
func (a *App) SetProgramBreakpoints(c backend.ProgramDebugControl, path string, points []backend.ProgramDebugBreakpoint) (backend.ProgramDebugBreakpointResult, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.ProgramDebugBreakpoints(ctx, c, path, points)
}

// SetProgramExceptionBreakpoints replaces the session's exception filters.
func (a *App) SetProgramExceptionBreakpoints(c backend.ProgramDebugControl, filters []string) (backend.ProgramDebugExceptionResult, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.ProgramDebugExceptionFilters(ctx, c, filters)
}

func (a *App) InspectProgramDebug(c backend.ProgramDebugControl, kind string, reference, start, count int) (backend.ProgramDebugInspection, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.ProgramDebugView(ctx, c, kind, reference, start, count)
}
func (a *App) EvaluateProgramDebug(c backend.ProgramDebugControl, frame int, expression string, sideEffects bool) (backend.ProgramDebugEvaluation, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.ProgramDebugEvaluate(ctx, c, frame, expression, sideEffects)
}

func (a *App) SetDaemonProgramDebugDiscovery(on bool, expectedRevision string) (backend.ProgramDebugHost, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.SetDaemonProgramDebugDiscovery(ctx, on, expectedRevision)
}

func (a *App) ReadProgramDebugOutput(control backend.ProgramDebugControl, offset string) (backend.ProgramDebugOutputBatch, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.ReadProgramDebugOutput(ctx, control, offset)
}

func (a *App) GetAgentDebugSnapshot(id string) (backend.AgentDebugSnapshot, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.AgentDebugSnapshot(ctx, id)
}
func (a *App) ControlAgentDebug(command backend.AgentDebugCommand) (backend.AgentDebugSnapshot, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.ControlAgentDebug(ctx, command)
}

// WatchAgentDebug returns the next bounded batch of debug.agent.watch frames for one run (DESK-W3,
// C29): the backend waits up to 20s for a frame, so the call's own deadline sits above that. Closing
// the page only stops calling; nothing here sends a control or cancel.
func (a *App) WatchAgentDebug(sessionID, runID, afterRevision string) (backend.AgentDebugWatchBatch, error) {
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	return a.backend.WatchAgentDebug(ctx, sessionID, runID, afterRevision)
}
