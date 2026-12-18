package host

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

// ---- Host API 1.1: the three approval paths (HP-P1C, C3) ----
//
// Each handler reads and validates first, then commits under h.mutationGuard: the grant generation is
// captured before preparation and re-checked with the grant read lock held across the bounded store
// write only. Nothing here runs a check command, starts a run or settles a session.

// approvalFailure translates the approval refusals Core reports into a stable code. Anything else keeps
// Embedded.mapError's mapping.
func approvalFailure(err error) error {
	if err == nil {
		return nil
	}
	var he *hostapi.Error
	if errors.As(err, &he) {
		return err
	}
	switch {
	case errors.Is(err, runtime.ErrApprovalStale):
		return hostapi.NewError(hostapi.CodePreconditionFailed, "")
	case errors.Is(err, runtime.ErrAcceptanceStale):
		return hostapi.NewError(hostapi.CodePreconditionFailed, "the workspace changed since the acceptance was prepared")
	case errors.Is(err, runtime.ErrSpecUnapproved):
		return hostapi.NewError(hostapi.CodePreconditionFailed, "the check definition is not the approved one now")
	case errors.Is(err, runtime.ErrNoFingerprint):
		return hostapi.NewError(hostapi.CodePreconditionFailed, "the workspace has no check fingerprint to accept")
	case errors.Is(err, runtime.ErrUnknownCheck):
		return hostapi.NewError(hostapi.CodeNotFound, "the check is not defined here")
	case errors.Is(err, runtime.ErrNoWorkflow):
		return hostapi.NewError(hostapi.CodeNotFound, "the session has no workflow")
	case errors.Is(err, runtime.ErrUnknownWorkflowGate):
		return hostapi.NewError(hostapi.CodeNotFound, "the workflow has no such gate")
	case errors.Is(err, runtime.ErrWorkflowGateNotHuman):
		return hostapi.NewError(hostapi.CodeInvalidArgument, "the workflow gate is not a human gate")
	case errors.Is(err, runtime.ErrWorkflowGateNotPending):
		return hostapi.NewError(hostapi.CodePreconditionFailed, "the workflow gate is no longer pending")
	case errors.Is(err, session.ErrRunSuperseded):
		return hostapi.NewError(hostapi.CodeStaleEpoch, "")
	}
	return err
}

// safeCheckIdentity projects any path-bearing fingerprint or worktree identity into its
// opaque form. Path-free values (the legacy local fingerprints) pass through unchanged.
func safeCheckIdentity(s string) string {
	if strings.ContainsAny(s, "/\\") {
		return runtime.OpaqueCheckFingerprint(s)
	}
	return s
}

// ---- view mappers ----

func checkResultView(r *runtime.CheckResult) *hostapi.CheckResultView {
	if r == nil {
		return nil
	}
	return &hostapi.CheckResultView{Seq: r.Seq, CheckID: r.Check, Kind: r.Kind, Status: r.Status,
		Provenance: r.Provenance, Fingerprint: safeCheckIdentity(r.Fingerprint), SpecDigest: r.SpecDigest, ApprovalEpoch: r.ApprovalEpoch,
		EpisodeID: r.EpisodeID, EpisodeStatus: r.EpisodeStatus, At: r.At, WorkUnitID: r.WorkUnitID}
}

func sessionChecksView(info runtime.ChecksInfo) hostapi.SessionChecksView {
	v := hostapi.SessionChecksView{SessionID: info.SessionID, SetDigest: info.SetDigest, Approved: info.Approved,
		Epoch: info.Epoch, ApprovalRevision: info.ApprovalRevision,
		Env: hostapi.CheckEnvView{Head: info.Env.Head, DirtyHash: info.Env.DirtyHash, IgnoredHash: info.Env.IgnoredHash,
			WorktreeID: safeCheckIdentity(info.Env.WorktreeID), Truncated: info.Env.Truncated},
		Checks: make([]hostapi.SessionCheckView, 0, len(info.Checks))}
	for _, c := range info.Checks {
		item := hostapi.SessionCheckView{ID: c.Spec.ID, Kind: c.Spec.Kind, Required: c.Spec.Required, Source: c.Spec.Source,
			Files: c.Spec.Files, SpecDigest: c.SpecDigest, Approved: c.Approved, Satisfied: c.Satisfied,
			Deciding: checkResultView(c.Deciding), Newest: checkResultView(c.Newest), Refused: c.Refused}
		if c.Acceptance != nil {
			item.Acceptance = &hostapi.AcceptanceTargetView{SpecDigest: c.Acceptance.SpecDigest,
				ApprovalEpoch: c.Acceptance.ApprovalEpoch, Fingerprint: safeCheckIdentity(c.Acceptance.Fingerprint)}
		}
		v.Checks = append(v.Checks, item)
	}
	return v
}

func workflowGateViews(gates []runtime.WorkflowGate) []hostapi.WorkflowGateView {
	out := make([]hostapi.WorkflowGateView, 0, len(gates))
	for _, g := range gates {
		out = append(out, hostapi.WorkflowGateView{ID: g.ID, Type: g.Type, Title: g.Title,
			Description: g.Description, WaitingForApproval: g.WaitingForApproval})
	}
	return out
}

func workflowView(view runtime.WorkflowView) hostapi.WorkflowView {
	return hostapi.WorkflowView{SessionID: view.SessionID, Present: view.Present, WorkflowID: view.WorkflowID,
		Title: view.Title, CurrentAction: view.CurrentAction, CurrentTitle: view.CurrentTitle,
		WorkflowStatus: view.WorkflowStatus, SessionStatus: hostapi.SessionStatus(view.SessionStatus),
		Terminal: view.Terminal, CanFinish: view.CanFinish, AllowedTools: view.AllowedTools,
		PendingGates: workflowGateViews(view.PendingGates), WaitingGates: workflowGateViews(view.WaitingGates),
		Revision: "tv" + strconv.FormatInt(view.Revision, 10), PendingEdits: view.PendingEdits,
		RunID: view.RunID, RunEpoch: strconv.FormatInt(view.RunEpoch, 10)}
}

// taskStateRevision parses the "tv<N>" revision token of a TaskStateView/WorkflowView. It is an equality
// token, never compared by size.
func taskStateRevision(token string) (int64, error) {
	digits, ok := strings.CutPrefix(token, "tv")
	if !ok || digits == "" {
		return 0, hostapi.NewError(hostapi.CodeInvalidArgument, "expectedRevision is not a Task State revision")
	}
	n, err := strconv.ParseInt(digits, 10, 64)
	if err != nil || n < 0 || strconv.FormatInt(n, 10) != digits {
		return 0, hostapi.NewError(hostapi.CodeInvalidArgument, "expectedRevision is not a Task State revision")
	}
	return n, nil
}

// sessionEpoch parses a decimal run epoch ("" is no run).
func sessionEpoch(value string) (int64, error) {
	if value == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil || n < 0 || strconv.FormatInt(n, 10) != value {
		return 0, hostapi.NewError(hostapi.CodeInvalidArgument, "expectedRunEpoch is not a run epoch")
	}
	return n, nil
}

// ---- checks.approveCurrent ----

func handleApproveCurrentChecks(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.ApproveCurrentChecksRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, false); err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.SetDigest) == "" {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "setDigest is required")
	}
	prepared, err := h.engine.PrepareCheckSetApproval(ctx, runtime.ApproveChecksCurrentRequest{
		SetDigest: req.SetDigest, ExpectedEpoch: req.ExpectedEpoch, ExpectedState: req.ExpectedState,
		ApprovedBy: session.ApprovedByUser, Actor: h.cc.Principal.Name, DecisionRef: req.DecisionRef,
	})
	if err != nil {
		return nil, approvalFailure(err)
	}
	guard, err := h.mutationGuard(ctx, hostapi.CapChecksApproveCurrent, req.Scope, false)
	if err != nil {
		return nil, err
	}
	if err := guard(ctx, func() error {
		h.markEffectInProgress()
		_, commitErr := prepared.Commit(ctx)
		return commitErr
	}); err != nil {
		return nil, approvalFailure(err)
	}
	h.markEffectCommitted("", "")
	if err := h.checkPostEffectHook(hostapi.MethodApproveCurrentChecks); err != nil {
		return nil, err
	}
	state, err := h.engine.CheckApprovalState(ctx)
	if err != nil {
		return nil, err
	}
	return checkApprovalView(state), nil
}

// ---- checks.sessionView ----

func handleChecksSessionView(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.SessionChecksRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, true); err != nil {
		return nil, err
	}
	info, err := h.engine.SessionChecks(ctx, req.Scope.SessionID)
	if err != nil {
		return nil, err
	}
	return sessionChecksView(info), nil
}

// ---- checks.acceptResult ----

func handleAcceptCheckResult(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.AcceptCheckResultRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, true); err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.CheckID) == "" {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "checkId is required")
	}
	if strings.TrimSpace(req.ExpectedSpecDigest) == "" {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "expectedSpecDigest is required")
	}
	if strings.TrimSpace(req.ExpectedFingerprint) == "" {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "expectedFingerprint is required")
	}
	prepared, err := h.engine.PrepareCheckAcceptance(ctx, runtime.AcceptCheckRequest{
		SessionID: req.Scope.SessionID, CheckID: req.CheckID, ExpectedSpecDigest: req.ExpectedSpecDigest,
		ExpectedApprovalEpoch: req.ExpectedApprovalEpoch, ExpectedFingerprint: req.ExpectedFingerprint,
		Actor: h.cc.Principal.Name, DecisionRef: req.DecisionRef,
	})
	if err != nil {
		return nil, approvalFailure(err)
	}
	guard, err := h.mutationGuard(ctx, hostapi.CapChecksAcceptResult, req.Scope, true)
	if err != nil {
		return nil, err
	}
	var result runtime.CheckResult
	if err := guard(ctx, func() error {
		h.markEffectInProgress()
		var commitErr error
		result, commitErr = prepared.Commit(ctx)
		return commitErr
	}); err != nil {
		return nil, approvalFailure(err)
	}
	h.markEffectCommitted(req.Scope.SessionID, "")
	if err := h.checkPostEffectHook(hostapi.MethodAcceptCheckResult); err != nil {
		return nil, err
	}
	if req.ExpectedFingerprint == runtime.OpaqueCheckFingerprint(result.Fingerprint) {
		result.Fingerprint = req.ExpectedFingerprint
	}
	return acceptanceView(req.Scope.SessionID, result), nil
}

func acceptanceView(sessionID string, r runtime.CheckResult) hostapi.CheckAcceptanceView {
	return hostapi.CheckAcceptanceView{SessionID: sessionID, CheckID: r.Check, Seq: r.Seq, Status: r.Status,
		Provenance: r.Provenance, Fingerprint: safeCheckIdentity(r.Fingerprint), SpecDigest: r.SpecDigest, ApprovalEpoch: r.ApprovalEpoch,
		EpisodeID: r.EpisodeID, EpisodeStatus: r.EpisodeStatus, At: r.At}
}

// ---- workflow.summary ----

func handleWorkflowSummary(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.WorkflowSummaryRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, true); err != nil {
		return nil, err
	}
	view, err := h.engine.SessionWorkflow(ctx, req.Scope.SessionID)
	if err != nil {
		return nil, approvalFailure(err)
	}
	return workflowView(view), nil
}

// ---- workflow.approveGate ----

func handleApproveWorkflowGate(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.ApproveWorkflowGateRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, true); err != nil {
		return nil, err
	}
	for name, value := range map[string]string{"workflowId": req.WorkflowID, "actionId": req.ActionID, "gateId": req.GateID} {
		if strings.TrimSpace(value) == "" {
			return nil, hostapi.NewError(hostapi.CodeInvalidArgument, name+" is required")
		}
	}
	revision, err := taskStateRevision(req.ExpectedRevision)
	if err != nil {
		return nil, err
	}
	epoch, err := sessionEpoch(req.ExpectedRunEpoch)
	if err != nil {
		return nil, err
	}
	prepared, err := h.engine.PrepareWorkflowGateApproval(ctx, runtime.WorkflowGateApproval{
		SessionID: req.Scope.SessionID, GateID: req.GateID, Actor: h.cc.Principal.Name, DecisionRef: req.DecisionRef,
		Preconditions: &runtime.WorkflowGatePreconditions{WorkflowID: req.WorkflowID, Action: req.ActionID,
			Revision: revision, RunID: req.ExpectedRunID, RunEpoch: epoch},
	})
	if err != nil {
		return nil, approvalFailure(err)
	}
	defer prepared.Abort()
	guard, err := h.mutationGuard(ctx, hostapi.CapWorkflowApprove, req.Scope, true)
	if err != nil {
		return nil, err
	}
	var view runtime.WorkflowView
	if err := guard(ctx, func() error {
		h.markEffectInProgress()
		var commitErr error
		view, commitErr = prepared.Commit(ctx)
		return commitErr
	}); err != nil {
		return nil, approvalFailure(err)
	}
	h.markEffectCommitted(req.Scope.SessionID, "")
	if err := h.checkPostEffectHook(hostapi.MethodApproveWorkflowGate); err != nil {
		return nil, err
	}
	prepared.After(ctx)
	return workflowView(view), nil
}
