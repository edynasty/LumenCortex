package main

import (
	"context"

	"github.com/edynasty/LumenCortex/hostapi"
)

func (a *App) ListWorktreeVault(generation uint64) (hostapi.QuarantineVaultView, error) {
	return a.backend.ListWorktreeVault(context.Background(), generation)
}

func (a *App) InspectWorktreeVault(generation uint64, id string) (hostapi.QuarantineItemView, error) {
	return a.backend.InspectWorktreeVault(context.Background(), generation, id)
}
