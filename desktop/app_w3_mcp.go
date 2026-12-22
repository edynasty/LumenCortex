package main

import (
	"github.com/edynasty/LumenCortex/desktop/internal/backend"
	"github.com/edynasty/LumenCortex/hostapi"
)

// MCPConfigScopeView exposes the redacted read and CAS basis that the legacy bindings cannot carry.
func (a *App) MCPConfigScopeView(scope string) (*backend.DaemonMCPScopeView, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.MCPConfigScopeView(ctx, scope)
}

// ApplyMCPConfigChange reports persistence and runtime reconciliation independently.
func (a *App) ApplyMCPConfigChange(change backend.DaemonMCPChange) (hostapi.MCPConfigRecordMutationResult, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.ApplyMCPConfigChange(ctx, change)
}
