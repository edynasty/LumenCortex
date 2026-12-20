package backend

import (
	"context"
	"github.com/edynasty/LumenCortex/hostapi"
)

func (r *Runtime) recoveryCommand(generation uint64, ref hostapi.RecoveryCommandRef, call func(*hostAdapter) error) error {
	r.mu.RLock()
	defer r.mu.RUnlock()
	h, _, err := r.daemonHostLocked()
	if err != nil {
		return err
	}
	if r.generation != generation {
		return ErrWorkspaceChanged
	}
	return call(h)
}

func (r *Runtime) RecoveryChildInspectCommand(ctx context.Context, generation uint64, ref hostapi.RecoveryCommandRef, req hostapi.RecoveryChildInspectRequest) (hostapi.RecoveryChildInspectResult, *hostapi.CommandReceipt, error) {
	if req.ExecutionID == "" {
		return hostapi.RecoveryChildInspectResult{}, nil, hostapi.NewError(hostapi.CodeInvalidArgument, "executionId is required")
	}
	var out hostapi.RecoveryChildInspectResult
	var receipt *hostapi.CommandReceipt
	err := r.recoveryCommand(generation, ref, func(h *hostAdapter) error {
		req.Scope = h.client.Session(req.Scope.SessionID)
		var e error
		out, receipt, e = h.client.RecoveryChildInspect(ctx, ref, req)
		return e
	})
	return out, receipt, err
}
func (r *Runtime) RecoveryChildReviewCommand(ctx context.Context, generation uint64, ref hostapi.RecoveryCommandRef, req hostapi.RecoveryChildReviewRequest) (hostapi.RecoveryChildReviewResult, *hostapi.CommandReceipt, error) {
	var out hostapi.RecoveryChildReviewResult
	var receipt *hostapi.CommandReceipt
	err := r.recoveryCommand(generation, ref, func(h *hostAdapter) error {
		req.Scope = h.client.Session(req.Scope.SessionID)
		var e error
		out, receipt, e = h.client.RecoveryChildReview(ctx, ref, req)
		return e
	})
	return out, receipt, err
}
func (r *Runtime) RecoveryChildReconcileCommand(ctx context.Context, generation uint64, ref hostapi.RecoveryCommandRef, req hostapi.RecoveryChildReconcileRequest) (hostapi.RecoveryChildReconcileResult, *hostapi.CommandReceipt, error) {
	var out hostapi.RecoveryChildReconcileResult
	var receipt *hostapi.CommandReceipt
	err := r.recoveryCommand(generation, ref, func(h *hostAdapter) error {
		req.Scope = h.client.Session(req.Scope.SessionID)
		var e error
		out, receipt, e = h.client.RecoveryChildReconcile(ctx, ref, req)
		return e
	})
	return out, receipt, err
}
func (r *Runtime) RecoveryChildAuthorizeCommand(ctx context.Context, generation uint64, ref hostapi.RecoveryCommandRef, req hostapi.RecoveryChildAuthorizeRequest) (hostapi.RecoveryChildAuthorizeResult, *hostapi.CommandReceipt, error) {
	var out hostapi.RecoveryChildAuthorizeResult
	var receipt *hostapi.CommandReceipt
	err := r.recoveryCommand(generation, ref, func(h *hostAdapter) error {
		req.Scope = h.client.Session(req.Scope.SessionID)
		var e error
		out, receipt, e = h.client.RecoveryChildAuthorize(ctx, ref, req)
		return e
	})
	return out, receipt, err
}
func (r *Runtime) RecoveryChildRecoverCommand(ctx context.Context, generation uint64, ref hostapi.RecoveryCommandRef, req hostapi.RecoveryChildRecoverRequest) (hostapi.RecoveryChildRecoverResult, *hostapi.CommandReceipt, error) {
	var out hostapi.RecoveryChildRecoverResult
	var receipt *hostapi.CommandReceipt
	err := r.recoveryCommand(generation, ref, func(h *hostAdapter) error {
		req.Scope = h.client.Session(req.Scope.SessionID)
		var e error
		out, receipt, e = h.client.RecoveryChildRecover(ctx, ref, req)
		return e
	})
	return out, receipt, err
}
