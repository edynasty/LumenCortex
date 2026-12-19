package main

import "github.com/edynasty/LumenCortex-Desktop/internal/backend"

// Editing surfaces for the Desktop inspector: write leases, live edit revisions and the diff of a
// committed change. Core owns the revision store and the leases; these methods only forward.
func (a *App) WriteLeases() ([]backend.WriteLease, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.WriteLeases(ctx)
}

func (a *App) AcquireWriteLease(request backend.WriteLeaseRequest) (backend.WriteLease, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.AcquireWriteLease(ctx, request)
}

func (a *App) ReleaseWriteLease(request backend.ReleaseWriteLeaseRequest) error {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.ReleaseWriteLease(ctx, request)
}

func (a *App) GetFileRevision(path string) (string, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.FileRevision(ctx, path)
}

func (a *App) GetEditDiff(path, beforeRev, afterRev string) (string, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.EditDiff(ctx, path, beforeRev, afterRev)
}

func (a *App) GetEditSnapshot() (backend.EditSnapshot, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.EditSnapshot(ctx)
}
