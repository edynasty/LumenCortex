package host

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/debugger"
	"github.com/edynasty/LumenCortex/internal/debugger/dap"
	"github.com/edynasty/LumenCortex/internal/diag"
	"github.com/edynasty/LumenCortex/runtime"
)

func p4DAPGuard(h *callEnv) *runtime.DebugHostGuard {
	return &runtime.DebugHostGuard{
		ServerInstanceID: h.engine.HostServerInstanceID(h.cc.ServerInstanceID),
		CheckoutDigest:   h.p4.checkoutDigest,
	}
}

// The same target must survive a takeover or a disconnect for receipt
// reconciliation. Neither epoch nor grant is evidence of ownership.
func p4ValidateDAPOwner(ctx context.Context, h *callEnv, target hostapi.DebugDAPRef) error {
	guard := p4DAPGuard(h)
	if target.ServerInstanceID != guard.ServerInstanceID {
		return hostapi.NewError(hostapi.CodeNotFound, "")
	}
	_, err := h.engine.HostDebugTarget(ctx, runtime.DebugControl{
		SessionID: h.p4.sessionID, DebugID: target.DebugID, Host: guard,
	})
	if err != nil {
		return hostapi.NewError(hostapi.CodeNotFound, "")
	}
	return nil
}

// The manager calls this inside the per-target operation slot, after CAS,
// never while holding the registry lock or waiting for a subsequent stop.
func p4DAPEffect(ctx context.Context, h *callEnv) func() (func(), error) {
	return func() (func(), error) {
		release, err := h.p4EffectBarrier(ctx)
		if err != nil {
			return nil, err
		}
		h.markEffectInProgress()
		return release, nil
	}
}

func p4DAPControl(ctx context.Context, h *callEnv, target hostapi.DebugDAPRef) runtime.DebugControl {
	g := p4DAPGuard(h)
	if h.p4.method.Kind == hostapi.KindCommand {
		g.Enter = p4DAPEffect(ctx, h)
	}
	return runtime.DebugControl{
		SessionID: h.p4.sessionID, DebugID: target.DebugID, Epoch: parseP4Pos(target.ControlEpoch), Host: g,
	}
}

func p4DAPCommitted(h *callEnv, view any) (any, error) {
	h.markEffectCommitted(h.p4.sessionID, "")
	if err := h.checkPostEffectHook(h.p4.method.Name); err != nil {
		return nil, hostapi.NewError(hostapi.CodeOutcomeUnknown, "")
	}
	return p4Bounded(h.p4.method.Name, view)
}

func p4DAPError(err error) error {
	if err == nil {
		return nil
	}
	if e, ok := hostapi.AsError(err); ok {
		return e
	}
	var rejected *dap.ResponseError
	switch {
	case errors.Is(err, debugger.ErrNotFound):
		return hostapi.NewError(hostapi.CodeNotFound, "")
	case errors.Is(err, debugger.ErrStale), errors.Is(err, debugger.ErrStaleReference):
		return hostapi.NewError(hostapi.CodeStaleEpoch, "")
	case errors.Is(err, runtime.ErrDebugDisabled), errors.Is(err, debugger.ErrEvaluateNotGranted), errors.Is(err, debugger.ErrDenied):
		return hostapi.NewError(hostapi.CodePermissionDenied, "")
	case errors.Is(err, debugger.ErrState), errors.Is(err, dap.ErrFutureOffset), errors.As(err, &rejected):
		return hostapi.NewError(hostapi.CodePreconditionFailed, "")
	case errors.Is(err, context.Canceled):
		return hostapi.NewError(hostapi.CodeCancelled, "")
	case errors.Is(err, context.DeadlineExceeded):
		return hostapi.NewError(hostapi.CodeDeadlineExceeded, "")
	case errors.Is(err, debugger.ErrEvaluationChangedStop):
		return hostapi.NewError(hostapi.CodeOutcomeUnknown, "")
	default:
		// Neither adapter diagnostics nor native path and hook errors are wire data.
		return hostapi.NewError(hostapi.CodeUnavailable, "")
	}
}

func p4DAPID(value string) string {
	if hostapi.ValidP4ID(value) && diag.MaskSecrets(value) == value {
		return value
	}
	return ""
}

func p4DAPGrant(g runtime.DebugGrant) hostapi.DebugDAPGrantView {
	return hostapi.DebugDAPGrantView{Enabled: g.Enabled, AllowAttach: g.AllowAttach, AllowEvaluate: g.AllowEvaluate}
}

func p4DAPSession(h *callEnv, s runtime.DebugSnapshot) hostapi.DebugDAPSessionView {
	view := hostapi.DebugDAPSessionView{
		Target: hostapi.DebugDAPRef{
			ServerInstanceID: h.engine.HostServerInstanceID(h.cc.ServerInstanceID),
			DebugID:          s.ID,
			ControlEpoch:     strconv.FormatUint(s.Epoch, 10),
		},
		AdapterID: p4DAPID(s.AdapterID), RunID: p4DAPID(s.RunID), State: s.State, Owner: s.Owner, ThreadID: s.ThreadID,
		StopEpoch: strconv.FormatUint(s.StopEpoch, 10), ExceptionFilters: []string{},
		FirstOffset: strconv.FormatUint(s.FirstOffset, 10), NextOffset: strconv.FormatUint(s.NextOffset, 10),
	}
	switch s.StopReason {
	case "step", "breakpoint", "exception", "pause", "entry", "goto", "function breakpoint",
		"data breakpoint", "instruction breakpoint", "terminated", "exited", "lost":
		view.StopReason = s.StopReason
	}
	for _, f := range s.ExceptionFilters {
		if id := p4DAPID(f); id != "" {
			view.ExceptionFilters = append(view.ExceptionFilters, id)
		}
	}
	return view
}

func handleP4DebugDAPGrantSet(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.DebugDAPGrantSetRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	grant := runtime.DebugGrant{Enabled: req.Enabled, AllowAttach: req.AllowAttach, AllowEvaluate: req.AllowEvaluate}
	if err := h.engine.HostSetDebugGrant(ctx, h.p4.sessionID, grant, p4DAPEffect(ctx, h)); err != nil {
		return nil, p4DAPError(err)
	}
	return p4DAPCommitted(h, p4DAPGrant(grant))
}

func handleP4DebugDAPState(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.DebugDAPStateRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	grant, err := h.engine.DebugGrant(ctx, h.p4.sessionID)
	if err != nil {
		return nil, p4DAPError(err)
	}
	view := hostapi.DebugDAPStateView{
		Grant: p4DAPGrant(grant), Adapters: []hostapi.DebugDAPAdapterView{}, Sessions: []hostapi.DebugDAPSessionView{},
	}
	for _, a := range h.engine.DebugAdapters() {
		if id := p4DAPID(a.ID); id != "" {
			adapter := hostapi.DebugDAPAdapterView{ID: id, Language: p4DAPID(a.Language), Version: p4DAPID(a.Version), Available: a.Available, Preset: a.Preset}
			if !a.Available && a.Reason != "" {
				adapter.Reason = "adapter unavailable"
			}
			view.Adapters = append(view.Adapters, adapter)
		}
	}
	sessions, err := h.engine.HostDebugSessions(ctx, h.p4.sessionID, p4DAPGuard(h))
	if err != nil {
		return nil, p4DAPError(err)
	}
	for _, s := range sessions {
		view.Sessions = append(view.Sessions, p4DAPSession(h, s))
	}
	return p4Bounded(h.p4.method.Name, view)
}

func handleP4DebugDAPStart(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.DebugDAPStartRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := p4DAPFile(ctx, h, req.Program); err != nil {
		return nil, err
	}
	if len(req.Args) > 128 {
		return nil, p3Invalid()
	}
	if req.RunID != "" {
		run, err := h.engine.RunIdentity(ctx, h.p4.sessionID)
		if err != nil || req.RunID != run.RunID {
			return nil, hostapi.NewError(hostapi.CodeNotFound, "")
		}
	}
	guard := p4DAPGuard(h)
	guard.Enter = p4DAPEffect(ctx, h)
	s, err := h.engine.DebugStart(ctx, runtime.DebugStartOptions{
		SessionID: h.p4.sessionID, RunID: req.RunID, AdapterID: req.AdapterID, Program: req.Program,
		Args: req.Args, PrepareForAttach: req.PrepareForAttach, Host: guard,
	})
	if err != nil {
		return nil, p4DAPError(err)
	}
	return p4DAPCommitted(h, p4DAPSession(h, s))
}

func handleP4DebugDAPControlAndWait(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.DebugDAPControlAndWaitRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	c := p4DAPControl(ctx, h, req.Target)
	c.ThreadID, c.Action = req.ThreadID, req.Action
	view := hostapi.DebugDAPControlWaitResult{Accepted: true}
	if req.Action == "stop" {
		terminate := req.TerminateDebuggee == nil || *req.TerminateDebuggee
		s, cleanup, err := h.engine.DebugDisconnect(ctx, c, terminate)
		if err != nil {
			return nil, p4DAPError(err)
		}
		view.Session, view.Cleanup, view.TerminateDebuggee = p4DAPSession(h, s), cleanup, &terminate
		view.WaitOutcome = "terminated"
		if !terminate || !s.TargetExited {
			view.WaitOutcome = "pending"
		}
		return p4DAPCommitted(h, view)
	}
	s, stop, err := h.engine.DebugControlAndWait(ctx, c, runtime.DebugWaitOptions{
		Async: req.Async, Timeout: time.Duration(req.TimeoutMS) * time.Millisecond,
	})
	if err != nil {
		return nil, p4DAPError(err)
	}
	view.Session = p4DAPSession(h, s)
	view.StopReason = view.Session.StopReason
	switch {
	case stop.Reason == "pending", stop.Reason == "timeout":
		view.WaitOutcome = stop.Reason
	case stop.State == "lost":
		view.WaitOutcome = "lost"
	case stop.State == "terminated", stop.State == "closed":
		view.WaitOutcome = "terminated"
	case stop.State == "stopped":
		view.WaitOutcome = "stopped"
		if stop.Exception != nil {
			view.ExceptionID = p4DAPID(stop.Exception.ID)
		}
	default:
		view.WaitOutcome = "pending"
	}
	return p4DAPCommitted(h, view)
}

func handleP4DebugDAPStop(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.DebugDAPStopRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	s, cleanup, err := h.engine.DebugDisconnect(ctx, p4DAPControl(ctx, h, req.Target), req.TerminateDebuggee)
	if err != nil {
		return nil, p4DAPError(err)
	}
	// An adapter acknowledging disconnect and exiting is not proof of what
	// happened to the target. Only an actual exited event is such evidence.
	outcome := "unknown"
	switch {
	case s.TargetExited:
		outcome = "exited"
	case cleanup == "disconnect" && req.TerminateDebuggee:
		outcome = "terminate_requested"
	case cleanup == "disconnect" || cleanup == "detach":
		outcome = "detach_requested"
	}
	return p4DAPCommitted(h, hostapi.DebugDAPStopResult{
		Session: p4DAPSession(h, s), TerminateDebuggee: req.TerminateDebuggee,
		Cleanup: cleanup, AdapterState: s.State, TargetOutcome: outcome,
	})
}

func handleP4DebugDAPTakeover(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.DebugDAPTakeoverRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	s, err := h.engine.DebugTakeover(ctx, p4DAPControl(ctx, h, req.Target), req.Owner)
	if err != nil {
		return nil, p4DAPError(err)
	}
	return p4DAPCommitted(h, p4DAPSession(h, s))
}
