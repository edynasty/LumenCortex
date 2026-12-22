package main

import (
	"context"

	"github.com/edynasty/LumenCortex/desktop/internal/backend"
)

func (a *App) startManagedTerminal(generation uint64, sessionID string, cols, rows int) (string, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	terminal, err := a.backend.StartManagedTerminal(ctx, generation, sessionID, cols, rows)
	if err != nil {
		return "", err
	}
	if a.isClosed() || a.backend.Generation() != generation {
		// The daemon owns the shell; even a late start can be found again by the workspace.
		return "", errAppClosing
	}
	return terminal.ID, nil
}

// ListManagedTerminals returns the (possibly empty) live inventory of the daemon's terminals. Session
// scopes are limited to the same page as the workspace state, never a full sweep.
func (a *App) ListManagedTerminals() ([]backend.ManagedTerminal, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.ListWorkspaceManagedTerminals(ctx, a.backend.Generation())
}

// AttachManagedTerminal attaches one view to an exact daemon terminal generation. The view token
// labels its events and makes a delayed detach harmless to a replacement observer.
func (a *App) AttachManagedTerminal(id, observer, offset string, generation uint64) error {
	if a.isClosed() {
		return errAppClosing
	}
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return a.terminals.attachManaged(ctx, a.backend, generation, id, observer, offset)
}

// DetachManagedTerminal releases only this view's output stream, never the shell.
func (a *App) DetachManagedTerminal(id, observer string) {
	a.terminals.detachManaged(id, observer)
}

func (a *App) withTerminalObserver(id string, action func(context.Context, *backend.ManagedTerminalObserver) error) error {
	if a.isClosed() {
		return errAppClosing
	}
	observer, err := a.terminals.managedObserver(id, a.backend.Generation())
	if err != nil {
		return err
	}
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return action(ctx, observer)
}
