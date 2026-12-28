package main

import (
	"context"

	"github.com/edynasty/LumenCortex/desktop/internal/backend"
	"github.com/edynasty/LumenCortex/hostapi"
)

func (a *App) CreateHarnessSession(goal string, paths []string, runtimeKind, base, harness string, generation uint64) (backend.Session, error) {
	ctx, cancel := a.controlContext()
	defer cancel()
	defer context.AfterFunc(a.life, cancel)()
	return a.backend.CreateHarnessSession(ctx, goal, paths, runtimeKind, base, harness, generation)
}

func (a *App) DiscoverHarness(sessionID, harness string, settings []hostapi.HarnessSetting, generation uint64) (hostapi.HarnessView, error) {
	ctx, cancel := a.controlContext()
	defer cancel()
	defer context.AfterFunc(a.life, cancel)()
	return a.backend.ProbeHarness(ctx, sessionID, harness, settings, generation)
}

func (a *App) HarnessState(sessionID string) (hostapi.HarnessView, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.HarnessState(ctx, sessionID)
}

func (a *App) AnswerHarnessPermission(sessionID, runID, permissionID, optionID string) (hostapi.HarnessView, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.AnswerHarnessPermission(ctx, sessionID, runID, permissionID, optionID)
}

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

// The five D-10 child recovery writes (recovery.child.{inspect,review,reconcile,authorize,recover}),
// daemon session only. Each is one user click carrying the command ref the page minted for it; the
// receipt comes back with the result so an unknown outcome can be checked with that same ref, never
// resent. Wails binds at most one value and an error, hence the result/receipt pairs.

type RecoveryInspectCommandResult struct {
	Result  hostapi.RecoveryChildInspectResult `json:"result"`
	Receipt *hostapi.CommandReceipt            `json:"receipt"`
}

type RecoveryReviewCommandResult struct {
	Result  hostapi.RecoveryChildReviewResult `json:"result"`
	Receipt *hostapi.CommandReceipt           `json:"receipt"`
}

type RecoveryReconcileCommandResult struct {
	Result  hostapi.RecoveryChildReconcileResult `json:"result"`
	Receipt *hostapi.CommandReceipt              `json:"receipt"`
}

type RecoveryAuthorizeCommandResult struct {
	Result  hostapi.RecoveryChildAuthorizeResult `json:"result"`
	Receipt *hostapi.CommandReceipt              `json:"receipt"`
}

type RecoveryRecoverCommandResult struct {
	Result  hostapi.RecoveryChildRecoverResult `json:"result"`
	Receipt *hostapi.CommandReceipt            `json:"receipt"`
}

func (a *App) RecoveryChildInspectCommand(generation uint64, ref hostapi.RecoveryCommandRef, req hostapi.RecoveryChildInspectRequest) (RecoveryInspectCommandResult, error) {
	result, receipt, err := a.backend.RecoveryChildInspectCommand(context.Background(), generation, ref, req)
	return RecoveryInspectCommandResult{result, receipt}, err
}

func (a *App) RecoveryChildReviewCommand(generation uint64, ref hostapi.RecoveryCommandRef, req hostapi.RecoveryChildReviewRequest) (RecoveryReviewCommandResult, error) {
	result, receipt, err := a.backend.RecoveryChildReviewCommand(context.Background(), generation, ref, req)
	return RecoveryReviewCommandResult{result, receipt}, err
}

func (a *App) RecoveryChildReconcileCommand(generation uint64, ref hostapi.RecoveryCommandRef, req hostapi.RecoveryChildReconcileRequest) (RecoveryReconcileCommandResult, error) {
	result, receipt, err := a.backend.RecoveryChildReconcileCommand(context.Background(), generation, ref, req)
	return RecoveryReconcileCommandResult{result, receipt}, err
}

func (a *App) RecoveryChildAuthorizeCommand(generation uint64, ref hostapi.RecoveryCommandRef, req hostapi.RecoveryChildAuthorizeRequest) (RecoveryAuthorizeCommandResult, error) {
	result, receipt, err := a.backend.RecoveryChildAuthorizeCommand(context.Background(), generation, ref, req)
	return RecoveryAuthorizeCommandResult{result, receipt}, err
}

func (a *App) RecoveryChildRecoverCommand(generation uint64, ref hostapi.RecoveryCommandRef, req hostapi.RecoveryChildRecoverRequest) (RecoveryRecoverCommandResult, error) {
	result, receipt, err := a.backend.RecoveryChildRecoverCommand(context.Background(), generation, ref, req)
	return RecoveryRecoverCommandResult{result, receipt}, err
}
