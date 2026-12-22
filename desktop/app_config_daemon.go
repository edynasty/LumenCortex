package main

import (
	"context"

	"github.com/edynasty/LumenCortex/desktop/internal/backend"
	"github.com/edynasty/LumenCortex/hostapi"
)

func (a *App) ListWorktreeVault(generation uint64) (hostapi.QuarantineVaultView, error) {
	return a.backend.ListWorktreeVault(context.Background(), generation)
}

func (a *App) InspectWorktreeVault(generation uint64, id string) (hostapi.QuarantineItemView, error) {
	return a.backend.InspectWorktreeVault(context.Background(), generation, id)
}

// GetDaemonStatus reads the Host this window talks to: "embedded", or the daemon's health and managed
// workspaces (daemon.health, workspace.list). It never opens or releases a workspace (DT-08).
func (a *App) GetDaemonStatus() (backend.DaemonStatus, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.DaemonStatus(ctx)
}

// DrainDaemon sends one explicit daemon.drain ("quiesce", "cancel_quiesce" or "stop") with the
// caller's command identity. Closing a window or quitting never calls it (LIFE-01/02).
func (a *App) DrainDaemon(action string, confirm bool, commandID string) (backend.DaemonDrainOutcome, error) {
	return a.backend.DrainDaemon(context.Background(), action, confirm, commandID)
}
