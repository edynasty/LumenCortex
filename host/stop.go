package host

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

func stopEpoch(value string) (int64, error) {
	if value == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil || n <= 0 || strconv.FormatInt(n, 10) != value {
		return 0, hostapi.NewError(hostapi.CodeInvalidArgument, "invalid session epoch")
	}
	return n, nil
}

func (h *callEnv) stopExact(ctx context.Context, capability string, scope hostapi.Scope, runID, epoch string) (hostapi.CancelExecutionResult, error) {
	var result hostapi.CancelExecutionResult
	guard, err := h.mutationGuard(ctx, capability, scope, true)
	if err != nil {
		return result, err
	}
	if runID == "" {
		return result, hostapi.NewError(hostapi.CodeInvalidArgument, "runId is required")
	}
	n, err := stopEpoch(epoch)
	if err != nil {
		return result, err
	}
	if err := h.engine.HostSessionAccess(ctx, scope.SessionID); err != nil {
		return result, err
	}
	target := runtime.HostStopTarget{SessionID: scope.SessionID, RunID: runID, Epoch: n}
	var state string
	if err := guard(ctx, func() error {
		state = h.supervisor.StopHostRun(target)
		return nil
	}); err != nil {
		return result, err
	}
	if state == runtime.HostStopRequested {
		h.markEffectCommitted(scope.SessionID, "")
		if err := h.checkPostEffectHook(hostapi.MethodStopRun); err != nil {
			return result, err
		}
	}
	if state == runtime.HostStopEnded {
		state, err = h.engine.HostExactRunStatus(ctx, target)
		if err != nil {
			return result, err
		}
	}
	result.RunID = runID
	switch state {
	case runtime.HostStopRequested:
		result.Requested = true
	case runtime.HostStopStale:
		return result, hostapi.NewError(hostapi.CodeStaleEpoch, "")
	case runtime.HostStopPreparing:
		return result, hostapi.NewError(hostapi.CodePreconditionFailed, "the Run has not been admitted")
	case runtime.HostStopForeign:
		return result, hostapi.NewError(hostapi.CodeRunHeld, "the Run is not held by this supervisor")
	}
	return result, nil
}

func handleStopRun(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.StopRunRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	return h.stopExact(ctx, hostapi.CapStopRun, req.Scope, req.RunID, req.SessionEpoch)
}

func stopViews(rows []runtime.HostStopView, truncated bool) hostapi.StopSubtreeResult {
	out := hostapi.StopSubtreeResult{Targets: make([]hostapi.StopTargetView, 0, len(rows)), Truncated: truncated}
	for _, v := range rows {
		out.Targets = append(out.Targets, hostapi.StopTargetView{SessionID: v.SessionID, RunID: v.RunID, SessionEpoch: strconv.FormatInt(v.Epoch, 10), State: v.State})
	}
	return out
}

func handlePreviewStopSubtree(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.PreviewStopSubtreeRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, true); err != nil {
		return nil, err
	}
	if err := h.engine.HostSessionAccess(ctx, req.Scope.SessionID); err != nil {
		return nil, err
	}
	rows, more, err := h.supervisor.PreviewHostSubtree(ctx, req.Scope.SessionID, hostapi.MaxStopTargets)
	if err != nil {
		return nil, err
	}
	return stopViews(rows, more), nil
}

func handleStopSubtree(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.StopSubtreeRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	guard, err := h.mutationGuard(ctx, hostapi.CapStopSubtree, req.Scope, true)
	if err != nil {
		return nil, err
	}
	if len(req.Targets) == 0 || len(req.Targets) > hostapi.MaxStopTargets {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "invalid number of stop targets")
	}
	targets := make([]runtime.HostStopTarget, 0, len(req.Targets))
	seen := make(map[string]bool, len(req.Targets))
	for _, target := range req.Targets {
		epoch, err := stopEpoch(target.SessionEpoch)
		if err != nil || epoch == 0 || target.RunID == "" || target.SessionID == "" || seen[target.SessionID] {
			return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "each stop target needs a unique session and exact Run/Epoch")
		}
		seen[target.SessionID] = true
		targets = append(targets, runtime.HostStopTarget{SessionID: target.SessionID, RunID: target.RunID, Epoch: epoch})
	}
	if err := h.engine.HostSessionAccess(ctx, req.Scope.SessionID); err != nil {
		return nil, err
	}
	rows, more, err := h.supervisor.PreviewHostSubtree(ctx, req.Scope.SessionID, hostapi.MaxStopTargets)
	if err != nil {
		return nil, err
	}
	var result []runtime.HostStopView
	if err := guard(ctx, func() error { result = h.supervisor.ApplyHostSubtree(rows, targets); return nil }); err != nil {
		return nil, err
	}
	h.markEffectCommitted(req.Scope.SessionID, "")
	if err := h.checkPostEffectHook(hostapi.MethodStopSubtree); err != nil {
		return nil, err
	}
	return stopViews(result, more), nil
}
