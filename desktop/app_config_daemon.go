package main

import (
	"context"

	"github.com/edynasty/LumenCortex/desktop/internal/backend"
	"github.com/edynasty/LumenCortex/desktop/internal/update"
	"github.com/edynasty/LumenCortex/hostapi"
)

const updateEventName = "desktop:update"

// Optional build-time pin; no release is trusted when the pin is absent.
var updatePublicKey string

func (a *App) GetUpdateState() update.State { return a.updates.State() }

func (a *App) UpdateAction(action string) (update.State, error) {
	return a.updates.Action(action)
}

// These callbacks stay on the install worker, never on a Wails binding thread.
type updateDaemon struct{ app *App }

func (d updateDaemon) UpdateActivity(ctx context.Context) (int, error) {
	return d.app.backend.UpdateActivity(ctx)
}

func (d updateDaemon) DrainForUpdate(ctx context.Context, progress func(int)) error {
	return d.app.backend.DrainForUpdate(ctx, progress)
}

func (d updateDaemon) ResumeAfterUpdateFailure() {
	a := d.app
	a.lifecycleMu.Lock()
	defer a.lifecycleMu.Unlock()
	defer a.retirePreviousObservers(a.backend.Generation())
	a.backend.ResumeAfterUpdateFailure()
}

func (a *App) ListWorktreeVault(generation uint64) (hostapi.QuarantineVaultView, error) {
	return a.backend.ListWorktreeVault(context.Background(), generation)
}

func (a *App) InspectWorktreeVault(generation uint64, id string) (hostapi.QuarantineItemView, error) {
	return a.backend.InspectWorktreeVault(context.Background(), generation, id)
}

// DiscoverProviderModels lists the models a provider saved in scope offers (providers.discoverModels).
func (a *App) DiscoverProviderModels(scope, providerID string) (backend.ProviderModelsResult, error) {
	ctx, cancel := a.controlContext()
	defer cancel()
	return a.backend.DiscoverProviderModels(ctx, scope, providerID)
}

// TestProviderConnection reaches a provider saved in scope (providers.testConnection), with draftAPIKey
// instead of its saved credential when the page holds one that is not saved.
func (a *App) TestProviderConnection(scope, providerID, draftAPIKey string) (backend.ProviderConnectionResult, error) {
	ctx, cancel := a.controlContext()
	defer cancel()
	return a.backend.TestProviderConnection(ctx, scope, providerID, draftAPIKey)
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
	if action == "restart" {
		a.lifecycleMu.Lock()
		defer a.lifecycleMu.Unlock()
		if a.isClosed() {
			return backend.DaemonDrainOutcome{}, errAppClosing
		}
		defer a.retirePreviousObservers(a.backend.Generation())
	}
	return a.backend.DrainDaemon(context.Background(), action, confirm, commandID)
}
