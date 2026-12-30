package host

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/diag"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

// Core records the matching ID as the pause reason. Use local slots instead
// of putting caller-controlled labels in pause rows or runtime events. The
// original, strictly validated IDs remain bound by the command digest.
func p4AgentBreakpoints(specs []hostapi.AgentDebugBreakpointSpec) []runtime.AgentDebugBreakpoint {
	points := make([]runtime.AgentDebugBreakpoint, len(specs))
	for i, b := range specs {
		points[i] = runtime.AgentDebugBreakpoint{
			ID: "breakpoint-" + strconv.Itoa(i+1), Event: b.Event, Enabled: b.Enabled,
			Once: b.Once, Tool: b.Tool, Agent: b.Agent, Conditions: b.Conditions,
		}
	}
	return points
}

func handleP4DebugAgentStart(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.DebugAgentStartRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	intent := hostapi.StartIntentRequest{
		Scope: req.Scope, Mode: req.Intent.Mode, Input: req.Intent.Input, ModelRef: req.Intent.Model,
		Effort: req.Intent.Effort, ServiceTier: req.Intent.ServiceTier, Limits: req.Intent.Limits, DeniedToolIDs: req.Intent.DeniedToolIDs,
	}
	opts := &runtime.AgentDebugOptions{
		PauseOnStart: req.Debug.PauseOnStart, Breakpoints: p4AgentBreakpoints(req.Debug.Breakpoints),
	}
	h.p4.debugContinue = req.Intent.ContinueFlag
	return startHostIntent(ctx, h, intent, opts, raw)
}

// Only newly reserved starts reach this check. A replay of the first empty
// start must return its original receipt, not re-evaluate changed history.
func (h *callEnv) checkP4DebugStart(ctx context.Context) error {
	run, err := h.engine.RunIdentity(ctx, h.p4.sessionID)
	if err != nil {
		return hostapi.NewError(hostapi.CodeNotFound, "")
	}
	created := run.Epoch == 0 && run.Status == string(hostapi.SessionCreated)
	if h.p4.debugContinue == created {
		return hostapi.NewError(hostapi.CodePreconditionFailed, "")
	}
	return nil
}

func p4AgentMetadataID(value string) string {
	if !p3ID.MatchString(value) || diag.MaskSecrets(value) != value {
		return ""
	}
	return value
}

func p4AgentSnapshot(s runtime.AgentDebugSnapshot) hostapi.AgentDebugSnapshotView {
	b := s.Boundary
	reason := s.Reason
	switch reason {
	case "", "pause", "step_agent", "step_model", "step_tool", "step_turn":
	default:
		reason = "breakpoint"
	}
	return hostapi.AgentDebugSnapshotView{
		RunID: s.RunID, Revision: strconv.FormatUint(s.Revision, 10), State: s.State,
		Reason: reason, Events: agent.DebugEvents(),
		Boundary: hostapi.AgentDebugBoundary{
			Event: b.Event, Step: b.Step, Tool: p4AgentMetadataID(b.Tool),
			ToolCallID: p4AgentMetadataID(b.ToolCallID), Agent: p4AgentMetadataID(b.Agent),
			Failed: b.Failed, Denied: b.Denied,
		},
	}
}

func p4AgentError(h *callEnv, err error) error {
	switch {
	case errors.Is(err, session.ErrFenced), errors.Is(err, session.ErrNotFound):
		return hostapi.NewError(hostapi.CodeNotFound, "")
	case errors.Is(err, agent.ErrDebugStale):
		return hostapi.NewError(hostapi.CodeStaleEpoch, "")
	case errors.Is(err, agent.ErrDebugState):
		return hostapi.NewError(hostapi.CodePreconditionFailed, "")
	}
	return h.p4Error(err)
}

// An old run of this session is stale. A foreign or unknown ID is absent:
// never expose a revision comparison without proof of ownership.
func p4AgentTarget(ctx context.Context, h *callEnv, id, current string) error {
	if id == current {
		return nil
	}
	page, err := h.engine.QueryRuntimeEvents(ctx, runtime.RuntimeEventQuery{
		SessionID: h.p4.sessionID, RunID: id, Type: "run.started", Limit: 1,
	})
	if err != nil {
		return p4AgentError(h, err)
	}
	if len(page.Events) == 0 {
		return hostapi.NewError(hostapi.CodeNotFound, "")
	}
	return hostapi.NewError(hostapi.CodeStaleEpoch, "")
}

func handleP4DebugAgentSnapshot(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.DebugAgentSnapshotRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	s, err := h.engine.AgentDebugSnapshot(ctx, req.Scope.SessionID)
	if err != nil {
		return nil, p4AgentError(h, err)
	}
	return p4Bounded(h.p4.method.Name, p4AgentSnapshot(s))
}

func handleP4DebugAgentControl(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.DebugAgentControlRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if req.Action == "close" {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "")
	}
	s, err := h.engine.AgentDebugSnapshot(ctx, h.p4.sessionID)
	if err != nil {
		return nil, p4AgentError(h, err)
	}
	if err := p4AgentTarget(ctx, h, req.RunID, s.RunID); err != nil {
		return nil, err
	}
	cmd := runtime.AgentDebugCommand{
		SessionID: h.p4.sessionID, RunID: req.RunID, Revision: parseP4Pos(req.Revision),
		Action: req.Action, Breakpoints: p4AgentBreakpoints(req.Breakpoints),
	}
	release, err := h.p4EffectBarrier(ctx)
	if err != nil {
		return nil, err
	}
	result, err := h.engine.ControlAgentDebug(ctx, cmd)
	release()
	if err != nil {
		if errors.Is(err, agent.ErrDebugPersistence) {
			h.markEffectInProgress()
			return nil, hostapi.NewError(hostapi.CodeOutcomeUnknown, "")
		}
		return nil, p4AgentError(h, err)
	}
	h.markEffectCommitted(h.p4.sessionID, "")
	if err := h.checkPostEffectHook(h.p4.method.Name); err != nil {
		return nil, err
	}
	return p4Bounded(h.p4.method.Name, p4AgentSnapshot(result))
}

func openP4DebugAgentWatchSource(ctx context.Context, h *callEnv, raw json.RawMessage) (p4FrameSource, error) {
	var req hostapi.DebugAgentWatchRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	watch, err := h.engine.WatchAgentDebug(ctx, h.p4.sessionID)
	if err != nil {
		return nil, p4AgentError(h, err)
	}
	s, changed, err := watch.Snapshot(ctx)
	if err != nil {
		return nil, p4AgentError(h, err)
	}
	if req.RunID != "" {
		if err := p4AgentTarget(ctx, h, req.RunID, s.RunID); err != nil {
			return nil, err
		}
	}
	var seq uint64
	pending := true
	return func(ctx context.Context) (any, bool, error) {
		if err := ctx.Err(); err != nil {
			return nil, false, h.p4Error(err)
		}
		kind := "status"
		switch {
		case seq == 0:
			kind = "open"
		case changed == nil:
			kind = "end"
		case !pending:
			select {
			case <-ctx.Done():
				return nil, false, h.p4Error(ctx.Err())
			case <-changed:
			}
			previous := s.Revision
			s, changed, err = watch.Snapshot(ctx)
			if err != nil {
				return nil, false, p4AgentError(h, err)
			}
			if s.Revision > previous+1 {
				kind = "gap"
			} else if changed == nil {
				kind = "end"
			}
		}
		// A gap is followed by the exact status (or end) captured with it.
		pending = kind == "gap"
		item := hostapi.AgentDebugWatchItem{
			Kind: kind, Sequence: strconv.FormatUint(seq, 10), Snapshot: p4AgentSnapshot(s),
		}
		seq++
		return item, kind == "end", nil
	}, nil
}
