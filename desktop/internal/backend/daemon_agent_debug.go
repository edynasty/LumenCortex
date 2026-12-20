package backend

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

func daemonDebugSnapshot(v hostapi.AgentDebugSnapshotView) AgentDebugSnapshot {
	revision, _ := strconv.ParseUint(v.Revision, 10, 64)
	raw, _ := json.Marshal(struct {
		RunID       string                             `json:"runId"`
		State       string                             `json:"state"`
		Revision    uint64                             `json:"revision"`
		Boundary    hostapi.AgentDebugBoundary         `json:"boundary"`
		Reason      string                             `json:"reason,omitempty"`
		Breakpoints []hostapi.AgentDebugBreakpointSpec `json:"breakpoints"`
	}{v.RunID, v.State, revision, v.Boundary, v.Reason, nil})
	var snapshot AgentDebugSnapshot
	_ = json.Unmarshal(raw, &snapshot)
	snapshot.Breakpoints = nil
	snapshot.BreakpointsUnknown = true
	return snapshot
}

// AgentDebugWatchItem is one debug.agent.watch frame with its snapshot in Desktop's DTO, so the page
// keeps one snapshot shape (numeric revision) whether it was read or watched.
type AgentDebugWatchItem struct {
	Kind     string             `json:"kind"`
	Sequence string             `json:"sequence"`
	Snapshot AgentDebugSnapshot `json:"snapshot"`
}

// AgentDebugWatchBatch is one bounded observation read. Closing the stream has no control effect.
// Unavailable is set in the Embedded session, which has no watch: the page then relies on its
// revision-driven snapshot reads alone.
type AgentDebugWatchBatch struct {
	Items       []AgentDebugWatchItem `json:"items"`
	Unavailable bool                  `json:"unavailable,omitempty"`
}

// agentDebugWatchWait bounds how long one watch read waits for a frame before returning an empty
// batch; the caller's context must outlive it.
const agentDebugWatchWait = 20 * time.Second

// WatchAgentDebug reads a short batch from debug.agent.watch. Gap/end frames are returned unchanged.
// r.mu is held only to capture the attachment: a release or switch closes the adapter and so the
// stream, and a waiting watch never holds up OpenWorkspace.
func (r *Runtime) WatchAgentDebug(ctx context.Context, sessionID, runID, afterRevision string) (AgentDebugWatchBatch, error) {
	if !r.daemonRequested {
		return AgentDebugWatchBatch{Items: []AgentDebugWatchItem{}, Unavailable: true}, nil
	}
	h, attachment, err := r.daemonAgentDebugHost()
	if err != nil {
		return AgentDebugWatchBatch{}, err
	}
	if err := h.supported(hostapi.CapAgentDebugRead); err != nil {
		return AgentDebugWatchBatch{}, err
	}
	stream, err := h.client.DebugAgentWatch(ctx, hostapi.DebugAgentWatchRequest{Scope: h.client.Session(sessionID), AttachmentID: attachment.AttachmentID, RunID: runID})
	if err != nil {
		return AgentDebugWatchBatch{}, err
	}
	defer stream.Close()
	read, cancel := context.WithTimeout(ctx, agentDebugWatchWait)
	defer cancel()
	batch := AgentDebugWatchBatch{Items: []AgentDebugWatchItem{}}
	for range 8 {
		item, err := stream.Next(read)
		if err != nil {
			if ctx.Err() == nil && read.Err() == context.DeadlineExceeded && hostapi.CodeOf(err) == hostapi.CodeDeadlineExceeded {
				return batch, nil
			}
			return AgentDebugWatchBatch{}, err
		}
		if item.Kind == "open" && afterRevision != "" && item.Snapshot.Revision == afterRevision {
			continue
		}
		batch.Items = append(batch.Items, AgentDebugWatchItem{Kind: item.Kind, Sequence: item.Sequence, Snapshot: daemonDebugSnapshot(item.Snapshot)})
		if item.Kind == "end" || item.Kind == "gap" {
			break
		}
	}
	return batch, nil
}

// startDebugDaemonLocked dispatches a debug start through Host API 1.6. The caller holds r.mu.RLock.
// It deliberately does not reconcile or retry: a refusal or unknown result is the user's answer.
func (r *Runtime) startDebugDaemonLocked(ctx context.Context, sessionID, input string, cfg AgentConfig) (StartOutcome, error) {
	h, attachment, err := r.daemonHostLocked()
	if err != nil {
		return StartOutcome{}, err
	}
	if err := h.supported(hostapi.CapAgentDebugStart); err != nil {
		return StartOutcome{}, err
	}
	if !validEffort(cfg.Effort) {
		return StartOutcome{}, lcx.ErrInvalidEffort
	}
	limits, err := debugLimits(cfg)
	if err != nil {
		return StartOutcome{}, err
	}
	intent := hostapi.AgentDebugStartIntent{
		Mode: hostapi.ModeInteractive, Input: input, Model: strings.TrimSpace(cfg.ModelRef),
		Effort: strings.TrimSpace(cfg.Effort), Limits: limits,
		DeniedToolIDs: mergeToolDenylists(cfg.ToolDenylist),
	}
	// Core's two-layer contract distinguishes the first turn from a continuation. A new
	// session's run epoch is zero; existing history with no follow-up is a continuation.
	run, err := h.client.GetExecution(ctx, sessionID)
	if err != nil {
		return StartOutcome{}, err
	}
	intent.ContinueFlag = debugContinueFlag(run.SessionEpoch, input)
	req := hostapi.DebugAgentStartRequest{
		Scope: h.client.Session(sessionID), AttachmentID: attachment.AttachmentID,
		Intent: intent, Debug: debugStartOptions(cfg.Debug),
	}
	meta := h.command("agent-debug-start")
	receipt, err := h.client.DebugAgentStart(ctx, meta, req)
	if err != nil {
		return StartOutcome{}, err
	}
	if receipt.Phase == hostapi.PhaseRejected {
		if receipt.Error != nil {
			return StartOutcome{}, receipt.Error
		}
		return StartOutcome{}, hostapi.NewError(hostapi.CodeOutcomeUnknown, "")
	}
	out := StartOutcome{SessionID: sessionID, RunID: receipt.RunID, Phase: string(receipt.Phase), Outcome: string(receipt.Outcome), Settlement: receipt.SettlementKind}
	row, err := h.sessionRow(ctx, sessionID)
	if err != nil {
		out.ReadError = err.Error()
		return out, nil
	}
	out.Session = &row
	return out, nil
}

func debugContinueFlag(sessionEpoch, input string) bool {
	if strings.TrimSpace(input) != "" {
		return false
	}
	return sessionEpoch != "" && sessionEpoch != "0"
}

func debugLimits(cfg AgentConfig) (*hostapi.ExecutionLimits, error) {
	var limits hostapi.ExecutionLimits
	for _, item := range []struct {
		name  string
		value int
		dst   **int
	}{
		{"maxSteps", cfg.MaxSteps, &limits.MaxSteps},
		{"maxTokens", cfg.MaxTokens, &limits.MaxTokens},
		{"maxToolCallsPerStep", cfg.MaxToolCallsPerStep, &limits.MaxToolCallsPerStep},
	} {
		if item.value < 0 {
			return nil, fmtStartOption(item.name)
		}
		if item.value > 0 {
			value := item.value
			*item.dst = &value
		}
	}
	if limits == (hostapi.ExecutionLimits{}) {
		return nil, nil
	}
	return &limits, nil
}

func fmtStartOption(name string) error {
	return fmt.Errorf("%w: negative %s", ErrStartOptionUnsupported, name)
}

func debugStartOptions(opts *lcx.AgentDebugOptions) hostapi.AgentDebugStartOptions {
	if opts == nil {
		return hostapi.AgentDebugStartOptions{}
	}
	points := make([]hostapi.AgentDebugBreakpointSpec, len(opts.Breakpoints))
	for i, b := range opts.Breakpoints {
		points[i] = hostapi.AgentDebugBreakpointSpec{ID: b.ID, Event: b.Event, Enabled: b.Enabled, Once: b.Once, Tool: b.Tool, Agent: b.Agent, Conditions: b.Conditions}
	}
	return hostapi.AgentDebugStartOptions{PauseOnStart: opts.PauseOnStart, Breakpoints: points}
}

// daemonAgentDebugHost captures the attachment under r.mu and releases it before the RPC. The Embedded
// path must not run under it: currentEngine takes r.mu itself, and a nested RLock deadlocks once an
// OpenWorkspace writer queues in between.
func (r *Runtime) daemonAgentDebugHost() (*hostAdapter, daemonAttachment, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.daemonHostLocked()
}

func (r *Runtime) AgentDebugSnapshot(ctx context.Context, id string) (AgentDebugSnapshot, error) {
	if r.daemonRequested {
		h, attachment, err := r.daemonAgentDebugHost()
		if err != nil {
			return AgentDebugSnapshot{}, err
		}
		if err := h.supported(hostapi.CapAgentDebugRead); err != nil {
			return AgentDebugSnapshot{}, err
		}
		view, err := h.client.DebugAgentSnapshot(ctx, hostapi.DebugAgentSnapshotRequest{Scope: h.client.Session(id), AttachmentID: attachment.AttachmentID})
		if err != nil {
			return AgentDebugSnapshot{}, err
		}
		return daemonDebugSnapshot(view), nil
	}
	e, err := r.currentEngine()
	if err != nil {
		return AgentDebugSnapshot{}, err
	}
	core, err := e.AgentDebugSnapshot(ctx, id)
	if err != nil {
		return AgentDebugSnapshot{}, err
	}
	return agentDebugSnapshotFromCore(core), nil
}

func (r *Runtime) ControlAgentDebug(ctx context.Context, command AgentDebugCommand) (AgentDebugSnapshot, error) {
	if r.daemonRequested {
		h, attachment, err := r.daemonAgentDebugHost()
		if err != nil {
			return AgentDebugSnapshot{}, err
		}
		if err := h.supported(hostapi.CapAgentDebugControl); err != nil {
			return AgentDebugSnapshot{}, err
		}
		if command.Action == "close" {
			return AgentDebugSnapshot{}, hostapi.NewError(hostapi.CodeInvalidArgument, "")
		}
		specs := make([]hostapi.AgentDebugBreakpointSpec, len(command.Breakpoints))
		for i, b := range command.Breakpoints {
			specs[i] = hostapi.AgentDebugBreakpointSpec{ID: b.ID, Event: b.Event, Enabled: b.Enabled, Once: b.Once, Tool: b.Tool, Agent: b.Agent, Conditions: b.Conditions}
		}
		view, _, err := h.client.DebugAgentControl(ctx, h.command("agent-debug-control"), hostapi.DebugAgentControlRequest{Scope: h.client.Session(command.SessionID), AttachmentID: attachment.AttachmentID, RunID: command.RunID, Revision: strconv.FormatUint(command.Revision, 10), Action: command.Action, Breakpoints: specs})
		if err != nil {
			return AgentDebugSnapshot{}, err
		}
		return daemonDebugSnapshot(view), nil
	}
	e, err := r.currentEngine()
	if err != nil {
		return AgentDebugSnapshot{}, err
	}
	result, err := e.ControlAgentDebug(ctx, command)
	if err != nil {
		return AgentDebugSnapshot{}, err
	}
	return agentDebugSnapshotFromCore(result), nil
}
