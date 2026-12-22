package main

import "github.com/edynasty/LumenCortex/desktop/internal/backend"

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
