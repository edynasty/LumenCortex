package main

import (
	"context"
	"sync/atomic"
	"time"

	lcx "github.com/edynasty/LumenCortex/runtime"
)

const firstExitAuditMargin = max(180*time.Second, 2*deliveryHookMargin)

const firstExitAuditFeedback = "Identify the key assumptions you made that the user did not specify. Check them against independent tool evidence that does not rely on the same assumptions as your implementation. " +
	"Only if evidence is missing, run 1–2 minimal independent probes in total. If a probe disproves an assumption or reveals a real defect or omission, fix the deliverable and verify the fix before finishing. " +
	"If all key assumptions are supported, give a concise final answer directly, without speculative edits or an audit report."

// The registry is engine-wide. Only this CLI session's first eligible Stop may
// spend the audit, after cli.delivery has had a chance to deny the Stop.
type firstExitAuditHook struct {
	sessionID string
	deadline  *time.Time
	spent     atomic.Bool
}

func (*firstExitAuditHook) ID() string   { return "cli.first_exit_audit" }
func (*firstExitAuditHook) Version() int { return 1 }
func (*firstExitAuditHook) Events() []lcx.LifecycleEvent {
	return []lcx.LifecycleEvent{lcx.LifecycleStop}
}
func (*firstExitAuditHook) Priority() int                        { return 10 }
func (*firstExitAuditHook) Timeout() time.Duration               { return 10 * time.Second }
func (*firstExitAuditHook) FailurePolicy() lcx.HookFailurePolicy { return lcx.HookFailOpen }
func (*firstExitAuditHook) MutableArgs() bool                    { return false }
func (*firstExitAuditHook) Safety() bool                         { return false }

func (h *firstExitAuditHook) Handle(_ context.Context, req lcx.LifecycleRequest) (lcx.LifecycleResult, error) {
	if req.SessionID != h.sessionID || (h.deadline != nil && time.Until(*h.deadline) < firstExitAuditMargin) {
		return lcx.LifecycleResult{Decision: lcx.HookContinue}, nil
	}
	if req.Detail["probeBudgetAvailable"] == false {
		return lcx.LifecycleResult{Decision: lcx.HookContinue, Reason: "no room for an optional probe and verified reply"}, nil
	}
	if !h.spent.CompareAndSwap(false, true) {
		return lcx.LifecycleResult{Decision: lcx.HookContinue}, nil
	}
	return lcx.LifecycleResult{Decision: lcx.HookDeny, Reason: "first exit audit", Feedback: firstExitAuditFeedback}, nil
}
