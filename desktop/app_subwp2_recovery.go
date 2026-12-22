package main

import (
	"context"

	"github.com/edynasty/LumenCortex-Desktop/internal/backend"
	"github.com/edynasty/LumenCortex/hostapi"
)

func (a *App) ConfirmSessionMembership(generation uint64, sessionIDs []string) ([]hostapi.SessionMembershipEntry, error) {
	return a.backend.ConfirmSessionMembership(context.Background(), generation, sessionIDs)
}

func (a *App) RecoveryChildCapabilityStatus(generation uint64) (backend.RecoveryChildCapabilities, error) {
	return a.backend.RecoveryChildCapabilityStatus(generation)
}

func (a *App) RecoveryChildPlan(generation uint64, parentID, cursor string) (hostapi.RecoveryChildPlanResult, error) {
	return a.backend.RecoveryChildPlan(context.Background(), generation, parentID, cursor)
}

func (a *App) RecoveryChildEffects(generation uint64, req hostapi.RecoveryChildEffectsRequest) (hostapi.RecoveryChildEffectsResult, error) {
	return a.backend.RecoveryChildEffects(context.Background(), generation, req)
}

func (a *App) RecoveryChildInspections(generation uint64, req hostapi.RecoveryChildInspectionsRequest) (hostapi.RecoveryChildInspectionsResult, error) {
	return a.backend.RecoveryChildInspections(context.Background(), generation, req)
}

func (a *App) RecoveryChildInspection(generation uint64, req hostapi.RecoveryChildInspectionRequest) (hostapi.RecoveryChildInspectionResult, error) {
	return a.backend.RecoveryChildInspection(context.Background(), generation, req)
}

func (a *App) RecoveryChildReadObservation(generation uint64, req hostapi.RecoveryChildReadObservationRequest) (hostapi.RecoveryChildReadObservationResult, error) {
	return a.backend.RecoveryChildReadObservation(context.Background(), generation, req)
}

func (a *App) RecoveryChildDecision(generation uint64, parentID, childID string, ref hostapi.RecoveryCommandRef) (hostapi.RecoveryChildDecisionResult, error) {
	return a.backend.RecoveryChildDecision(context.Background(), generation, parentID, childID, ref)
}
