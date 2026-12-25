package main

import (
	"context"
	"sync/atomic"
	"time"

	lcx "github.com/edynasty/LumenCortex/runtime"
)

const firstExitAuditMargin = max(180*time.Second, 2*deliveryHookMargin)

const firstExitAuditFeedback = "Do one read-only audit before finishing. List the key assumptions you chose that the user did not explicitly specify (for example, address base, normalization formula, units, boundary format, or caller conventions). " +
	"Check each against independent tool evidence that does not share the implementation's assumptions. For any unsupported assumption, run a minimal read-only probe. " +
	"If all are supported, avoid speculative edits and immediately repeat your final answer."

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
	if req.SessionID != h.sessionID ||
		(h.deadline != nil && time.Until(*h.deadline) < firstExitAuditMargin) ||
		!h.spent.CompareAndSwap(false, true) {
		return lcx.LifecycleResult{Decision: lcx.HookContinue}, nil
	}
	return lcx.LifecycleResult{Decision: lcx.HookDeny, Reason: "first exit audit", Feedback: firstExitAuditFeedback}, nil
}
