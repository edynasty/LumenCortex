package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/verify"
)

// DebugBoundary contains observable execution metadata only, never model content.
type DebugBoundary struct {
	Event      string `json:"event"`
	Step       int64  `json:"step"`
	Tool       string `json:"tool,omitempty"`
	ToolCallID string `json:"toolCallId,omitempty"`
	Agent      string `json:"agent,omitempty"`
	Failed     bool   `json:"failed,omitempty"`
	Denied     bool   `json:"denied,omitempty"`
}

type DebugBreakpoint struct {
	ID      string `json:"id"`
	Event   string `json:"event"`
	Enabled bool   `json:"enabled"`
	Once    bool   `json:"once,omitempty"`
	Tool    string `json:"tool,omitempty"`
	Agent   string `json:"agent,omitempty"`
	// Conditions are exact matches on observable metadata, not executable expressions.
	Conditions map[string]string `json:"conditions,omitempty"`
}

type DebugOptions struct {
	PauseOnStart bool              `json:"pauseOnStart,omitempty"`
	Breakpoints  []DebugBreakpoint `json:"breakpoints,omitempty"`
}

type DebugSnapshot struct {
	RunID       string            `json:"runId"`
	State       string            `json:"state"`
	Revision    uint64            `json:"revision"`
	Boundary    DebugBoundary     `json:"boundary"`
	Breakpoints []DebugBreakpoint `json:"breakpoints"`
	Reason      string            `json:"reason,omitempty"`
}

var ErrDebugStale = errors.New("debug control is stale; refresh the run snapshot")
var ErrDebugState = errors.New("debug command is not valid in the current state")
var ErrDebugPersistence = errors.New("debug state could not be persisted")

// DebugEvents returns the ordered boundary vocabulary, not an execution trace.
func DebugEvents() []string {
	return []string{
		"BeforeModelCall", "AfterModelCall", "BeforeToolCall", "AfterToolCall",
		"ToolFailure", "PermissionDenied", "BeforeSubagentStart", "AfterSubagentEnd",
		"WorkflowTransition", "BeforeDelivery",
	}
}

func ValidDebugEvent(event string) bool {
	return slices.Contains(DebugEvents(), event)
}

func copyBreakpoints(in []DebugBreakpoint) ([]DebugBreakpoint, error) {
	if len(in) > 64 {
		return nil, errors.New("at most 64 breakpoints are allowed")
	}
	out := make([]DebugBreakpoint, len(in))
	ids := make(map[string]bool, len(in))
	for i, b := range in {
		if b.ID == "" || len(b.ID) > 128 || ids[b.ID] || !ValidDebugEvent(b.Event) || len(b.Tool) > 128 || len(b.Agent) > 128 {
			return nil, errors.New("invalid breakpoint identity or event")
		}
		ids[b.ID] = true
		out[i] = b
		out[i].Conditions = make(map[string]string, len(b.Conditions))
		for k, v := range b.Conditions {
			switch k {
			case "step", "tool", "agent", "failed", "denied":
			default:
				return nil, errors.New("unsupported breakpoint condition")
			}
			if len(v) > 128 {
				return nil, errors.New("breakpoint condition too long")
			}
			out[i].Conditions[k] = v
		}
	}
	return out, nil
}

// DebugControl belongs to one live trackedRun. No process suspension or replay is used.
type DebugControl struct {
	mu            sync.Mutex
	snapshot      DebugSnapshot
	changed       chan struct{}
	mode          string
	emit          func(DebugSnapshot)
	pendingReason string
	// Persist stores a pause or a resume before it is published. It is set once, before the control is
	// shared, and must not call back into DebugControl: it runs under the control's lock.
	Persist func(DebugSnapshot) error
}

func NewDebugControl(runID string, opts *DebugOptions, emit func(DebugSnapshot)) (*DebugControl, error) {
	d := &DebugControl{changed: make(chan struct{}), emit: emit, snapshot: DebugSnapshot{RunID: runID, State: "running", Revision: 1}}
	if opts != nil {
		var err error
		d.snapshot.Breakpoints, err = copyBreakpoints(opts.Breakpoints)
		if err != nil {
			return nil, err
		}
		if opts.PauseOnStart {
			d.snapshot.State = "pause_requested"
		}
	}
	return d, nil
}
func (d *DebugControl) snapshotLocked() DebugSnapshot {
	s := d.snapshot
	s.Breakpoints, _ = copyBreakpoints(s.Breakpoints)
	return s
}
func (d *DebugControl) Snapshot() DebugSnapshot {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.snapshotLocked()
}

// WatchSnapshot pairs metadata with the signal for the very next change. A
// reader can drop either value without releasing a pause or owning a subscription.
func (d *DebugControl) WatchSnapshot() (DebugSnapshot, <-chan struct{}) {
	d.mu.Lock()
	defer d.mu.Unlock()
	s := d.snapshot
	s.Breakpoints = nil
	if s.State == "closed" {
		return s, nil
	}
	return s, d.changed
}

func (d *DebugControl) wakeLocked() {
	close(d.changed)
	d.changed = make(chan struct{})
	d.snapshot.Revision++
}

// pauseLocked makes the current boundary a pause and stores it before anyone can observe it. On a refused
// store the previous state is restored, so nothing reports a pause that was not kept.
func (d *DebugControl) pauseLocked(reason string) error {
	prevState, prevReason, prevMode := d.snapshot.State, d.snapshot.Reason, d.mode
	d.snapshot.State, d.snapshot.Reason, d.mode = "paused", reason, ""
	if d.Persist != nil {
		next := d.snapshotLocked()
		next.Revision = d.snapshot.Revision + 1
		if err := d.Persist(next); err != nil {
			d.snapshot.State, d.snapshot.Reason, d.mode = prevState, prevReason, prevMode
			return fmt.Errorf("%w: persist debug pause: %w", ErrDebugPersistence, err)
		}
	}
	return nil
}

// Command addresses this controller directly. Its RunID is immutable.
func (d *DebugControl) Command(revision uint64, action string, breakpoints []DebugBreakpoint) (DebugSnapshot, error) {
	return d.CommandForRun(context.Background(), d.snapshot.RunID, revision, action, breakpoints, nil)
}

// CommandForRun linearizes all commands, including cancellation, with a pause,
// resume or Close. cancel must be the owning run's non-blocking context cancel.
func (d *DebugControl) CommandForRun(ctx context.Context, runID string, revision uint64, action string, breakpoints []DebugBreakpoint, cancel context.CancelFunc) (DebugSnapshot, error) {
	var copied []DebugBreakpoint
	if action == "breakpoints" {
		var err error
		copied, err = copyBreakpoints(breakpoints)
		if err != nil {
			return DebugSnapshot{}, err
		}
	}
	d.mu.Lock()
	if err := ctx.Err(); err != nil {
		d.mu.Unlock()
		return DebugSnapshot{}, err
	}
	if runID != d.snapshot.RunID || revision != d.snapshot.Revision {
		d.mu.Unlock()
		return DebugSnapshot{}, ErrDebugStale
	}
	if d.snapshot.State == "closed" || d.snapshot.State == "cancel_requested" {
		d.mu.Unlock()
		return DebugSnapshot{}, ErrDebugState
	}
	switch action {
	case "cancel":
		if cancel == nil {
			d.mu.Unlock()
			return DebugSnapshot{}, ErrDebugState
		}
		d.snapshot.State, d.snapshot.Reason, d.mode = "cancel_requested", "", ""
		cancel()
	case "pause":
		if d.snapshot.State != "paused" {
			d.snapshot.State = "pause_requested"
		}
		d.mode = ""
	case "continue", "step_agent", "step_model", "step_tool", "step_turn":
		if d.snapshot.State != "paused" {
			d.mu.Unlock()
			return DebugSnapshot{}, ErrDebugState
		}
		prevReason, prevMode := d.snapshot.Reason, d.mode
		d.snapshot.State = "running"
		d.snapshot.Reason = ""
		d.mode = action
		if d.Persist != nil {
			next := d.snapshotLocked()
			next.Revision = d.snapshot.Revision + 1
			if err := d.Persist(next); err != nil {
				d.snapshot.State, d.snapshot.Reason, d.mode = "paused", prevReason, prevMode
				d.mu.Unlock()
				return DebugSnapshot{}, fmt.Errorf("%w: persist debug resume: %w", ErrDebugPersistence, err)
			}
		}
	case "breakpoints":
		d.snapshot.Breakpoints = copied
	default:
		d.mu.Unlock()
		return DebugSnapshot{}, ErrDebugState
	}
	d.wakeLocked()
	s := d.snapshotLocked()
	d.mu.Unlock()
	// Cancellation is a request, not a resume or the run's terminal event.
	if d.emit != nil && action != "cancel" {
		d.emit(s)
	}
	return s, nil
}
func (d *DebugControl) Close() {
	d.mu.Lock()
	d.snapshot.State = "closed"
	d.wakeLocked()
	s := d.snapshotLocked()
	d.mu.Unlock()
	if d.emit != nil {
		d.emit(s)
	}
}

func matchesBreakpoint(b DebugBreakpoint, p DebugBoundary) bool {
	if !b.Enabled || b.Event != p.Event || (b.Tool != "" && b.Tool != p.Tool) || (b.Agent != "" && b.Agent != p.Agent) {
		return false
	}
	for k, v := range b.Conditions {
		var got string
		switch k {
		case "step":
			got = fmt.Sprint(p.Step)
		case "tool":
			got = p.Tool
		case "agent":
			got = p.Agent
		case "failed":
			got = fmt.Sprint(p.Failed)
		case "denied":
			got = fmt.Sprint(p.Denied)
		}
		if got != v {
			return false
		}
	}
	return true
}

// Observe latches an asynchronous child completion; the parent pauses only at its
// own next safe boundary. The child is never held while its parent waits for it.
func (d *DebugControl) Observe(point DebugBoundary) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.snapshot.State == "closed" || d.snapshot.State == "cancel_requested" {
		return
	}
	for i, breakpoint := range d.snapshot.Breakpoints {
		if matchesBreakpoint(breakpoint, point) {
			if d.pendingReason == "" {
				d.pendingReason = breakpoint.ID
			}
			if breakpoint.Once {
				d.snapshot.Breakpoints[i].Enabled = false
			}
			return
		}
	}
}

// Boundary rechecks session access only around an actual pause. An unpaused run must observe
// revocation in its next admission or settlement transaction, which records the refusal.
func (d *DebugControl) Boundary(ctx context.Context, p DebugBoundary, recheck func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	d.mu.Lock()
	if d.snapshot.State == "cancel_requested" {
		d.mu.Unlock()
		return context.Canceled
	}
	if d.snapshot.State == "closed" {
		d.mu.Unlock()
		return ErrDebugState
	}
	reason := d.pendingReason
	d.pendingReason = ""
	if d.snapshot.State == "pause_requested" {
		reason = "pause"
	}
	switch d.mode {
	case "step_agent":
		reason = "step_agent"
	case "step_model":
		if p.Event == "AfterModelCall" || p.Event == "BeforeDelivery" {
			reason = "step_model"
		}
	case "step_tool":
		if p.Event == "AfterToolCall" || p.Event == "BeforeDelivery" {
			reason = "step_tool"
		}
	case "step_turn":
		if p.Event == "BeforeModelCall" || p.Event == "BeforeDelivery" {
			reason = "step_turn"
		}
	}
	for i, b := range d.snapshot.Breakpoints {
		if matchesBreakpoint(b, p) {
			reason = b.ID
			if b.Once {
				d.snapshot.Breakpoints[i].Enabled = false
			}
			break
		}
	}
	if reason == "" {
		d.snapshot.Boundary = p
		d.wakeLocked()
		d.mu.Unlock()
		return ctx.Err()
	}
	d.mu.Unlock()
	if recheck != nil {
		if err := recheck(); err != nil {
			return err
		}
	}
	d.mu.Lock()
	if d.snapshot.State == "cancel_requested" {
		d.mu.Unlock()
		return context.Canceled
	}
	if d.snapshot.State == "closed" {
		d.mu.Unlock()
		return ErrDebugState
	}
	prev := d.snapshot.Boundary
	d.snapshot.Boundary = p
	if err := d.pauseLocked(reason); err != nil {
		d.snapshot.Boundary = prev
		d.mu.Unlock()
		return err
	}
	d.wakeLocked()
	s := d.snapshotLocked()
	d.mu.Unlock()
	if d.emit != nil {
		d.emit(s)
	}
	for {
		d.mu.Lock()
		state := d.snapshot.State
		changed := d.changed
		if state == "pause_requested" {
			// A pause requested after a resume is a new pause of this boundary: it is stored before it is shown.
			if err := d.pauseLocked("pause"); err != nil {
				d.mu.Unlock()
				return err
			}
			d.wakeLocked()
			s := d.snapshotLocked()
			d.mu.Unlock()
			if d.emit != nil {
				d.emit(s)
			}
			continue
		}
		d.mu.Unlock()
		if state == "closed" {
			return ErrDebugState
		}
		if state == "cancel_requested" {
			return context.Canceled
		}
		if state != "paused" {
			if err := ctx.Err(); err != nil || recheck == nil {
				return err
			}
			return recheck()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-changed:
		}
	}
}

func (l *Loop) debugBoundary(ctx context.Context, p DebugBoundary) error {
	if l.DebugBoundary != nil {
		if err := l.DebugBoundary(ctx, p); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Existing tool/eval/subagent dispatchers own their full authorization
	// context. Here only model boundaries and failure observation are added.
	if p.Event == "BeforeModelCall" || p.Event == "AfterModelCall" || p.Event == "ToolFailure" || p.Event == "BeforeDelivery" {
		sessionID, _ := ctx.Value(hookSessionKey{}).(string)
		out := l.runHook(ctx, sessionID, runIDFrom(ctx), verify.Event(p.Event), HookRequest{Step: p.Step, ToolName: p.Tool, ToolCallID: p.ToolCallID, Detail: map[string]any{"failed": p.Failed, "denied": p.Denied}})
		if out.Denied() && (p.Event == "BeforeModelCall" || p.Event == "BeforeDelivery") {
			return fmt.Errorf("lifecycle %s denied: %s", p.Event, hookFeedback(out))
		}
	}
	return nil
}

// Debug observation cannot relabel a permission fence as a user cancellation.
func debugFailureExit(err error) ExitCause {
	if errors.Is(err, session.ErrFenced) {
		return *storeExit(err)
	}
	if errors.Is(err, ErrDebugPersistence) {
		return ExitCause{Status: StatusFailed, Kind: KindStorage, Err: err}
	}
	return ExitCause{Status: StatusInterrupted, Kind: KindCancelled, Err: err}
}
