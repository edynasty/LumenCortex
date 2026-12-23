package main

import (
	"context"
	"errors"
	"strings"
	"time"

	lcx "github.com/edynasty/LumenCortex/runtime"
)

// deliveryHookMargin is the time before the deadline in which the hook lets the run end: the longest
// default deadline reserve.
const deliveryHookMargin = 120 * time.Second

// deliveryStopHook asks a run whose host contract is provably unmet to finish it. It is this host's
// opt-in (LCX_DELIVERY_STOP_HOOK=1), not a Core gate: Core never corrects a run over its delivery and
// settles the contract after the run (ADR-0006). The hook registry bounds the refusals.
type deliveryStopHook struct {
	engine   *lcx.Engine
	deadline *time.Time
}

func (deliveryStopHook) ID() string                           { return "cli.delivery" }
func (deliveryStopHook) Version() int                         { return 1 }
func (deliveryStopHook) Events() []lcx.LifecycleEvent         { return []lcx.LifecycleEvent{lcx.LifecycleStop} }
func (deliveryStopHook) Priority() int                        { return 0 }
func (deliveryStopHook) Timeout() time.Duration               { return 10 * time.Second }
func (deliveryStopHook) FailurePolicy() lcx.HookFailurePolicy { return lcx.HookFailOpen }
func (deliveryStopHook) MutableArgs() bool                    { return false }
func (deliveryStopHook) Safety() bool                         { return false }

func (h deliveryStopHook) Handle(ctx context.Context, req lcx.LifecycleRequest) (lcx.LifecycleResult, error) {
	pass := lcx.LifecycleResult{Decision: lcx.HookContinue}
	if h.deadline != nil && time.Until(*h.deadline) < deliveryHookMargin {
		return pass, nil
	}
	got, err := h.engine.ObserveDelivery(ctx, req.SessionID)
	if errors.Is(err, lcx.ErrNoDeliveryContract) {
		return pass, nil
	}
	if err != nil || got.Status != lcx.DeliveryFailed {
		return pass, err
	}
	return lcx.LifecycleResult{Decision: lcx.HookDeny, Reason: "delivery contract unmet",
		Feedback: "The host's delivery contract is not met: " + strings.Join(got.Missing, "; ") +
			". Finish it, then give your final answer."}, nil
}
