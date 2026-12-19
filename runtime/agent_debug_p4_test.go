package runtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/protocol"
)

// Hold the provider after it sees cancellation. Cleanup cannot retire the
// controller and accidentally make a replay look like a rejected command.
func TestP4WP2AgentDebugCancelCAS(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	e := openTestEngine(t)
	sup, err := NewRunSupervisor(e)
	if err != nil {
		t.Fatal(err)
	}
	defer sup.Close()
	entered, stopped, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer close(release)
	id := newParentSession(t, e, &exitProvider{fn: func(run context.Context, _ int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		close(entered)
		<-run.Done()
		close(stopped)
		<-release
		return protocol.ProviderResponse{}, run.Err()
	}})
	_, runID, err := sup.StartRun(ctx, id, AgentOptions{Interactive: true, Debug: &AgentDebugOptions{}})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("provider not entered")
	}
	s, err := e.AgentDebugSnapshot(ctx, id)
	if err != nil || s.RunID != runID || s.State != "running" {
		t.Fatalf("running snapshot: state=%q err=%v", s.State, err)
	}
	cmd := AgentDebugCommand{SessionID: id, RunID: runID, Revision: s.Revision, Action: "cancel"}
	got, err := e.ControlAgentDebug(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	case <-ctx.Done():
		t.Fatal("explicit cancel did not reach provider")
	}
	if _, err := e.ControlAgentDebug(ctx, cmd); !errors.Is(err, agent.ErrDebugStale) {
		t.Errorf("duplicate cancel accepted at consumed revision: %v", err)
	}
	if got.Revision != s.Revision+1 || got.State != "cancel_requested" || got.RunID != runID {
		t.Fatalf("cancel did not consume revision %d: got %d (%s)", s.Revision, got.Revision, got.State)
	}
	cmd.Revision = got.Revision
	cmd.Action = "pause"
	if _, err := e.ControlAgentDebug(ctx, cmd); !errors.Is(err, agent.ErrDebugState) {
		t.Fatalf("cancelled controller accepted a new decision: %v", err)
	}
}

func p4AgentPaused(t *testing.T, ctx context.Context, watch *AgentDebugWatch, runID, event string) AgentDebugSnapshot {
	t.Helper()
	for {
		s, changed, err := watch.Snapshot(ctx)
		if err != nil || s.RunID != runID || changed == nil || s.Breakpoints != nil {
			t.Fatalf("watch lost run or exposed breakpoints: state=%s err=%v", s.State, err)
		}
		if s.State == "paused" {
			if s.Boundary.Event != event {
				t.Fatalf("paused at %s, want %s", s.Boundary.Event, event)
			}
			return s
		}
		select {
		case <-changed:
		case <-ctx.Done():
			t.Fatalf("no pause at %s", event)
		}
	}
}

func TestP4WP2AgentDebugStepUnitsAndPinnedWatch(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	e := openTestEngine(t)
	sup, err := NewRunSupervisor(e)
	if err != nil {
		t.Fatal(err)
	}
	defer sup.Close()
	p := &debuggerProvider{}
	id := newParentSession(t, e, p)
	opts := AgentOptions{Policy: "workspace", Interactive: true, Debug: &AgentDebugOptions{PauseOnStart: true}}
	_, runID, err := sup.StartRun(ctx, id, opts)
	if err != nil {
		t.Fatal(err)
	}
	watch, err := e.WatchAgentDebug(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	s := p4AgentPaused(t, ctx, watch, runID, "BeforeModelCall")
	for _, tc := range []struct {
		action, event string
		models, tools int
	}{
		{"step_model", "AfterModelCall", 1, 0},
		{"step_agent", "BeforeToolCall", 1, 0},
		{"step_tool", "AfterToolCall", 1, 1},
		{"step_turn", "BeforeModelCall", 1, 2},
		{"step_model", "AfterModelCall", 2, 2},
		{"step_tool", "BeforeDelivery", 2, 2},
	} {
		cmd := AgentDebugCommand{SessionID: id, RunID: runID, Revision: s.Revision, Action: tc.action}
		accepted, err := e.ControlAgentDebug(ctx, cmd)
		if err != nil || accepted.State != "running" || accepted.Revision != s.Revision+1 {
			t.Fatalf("%s: revision %d, error %v", tc.action, accepted.Revision, err)
		}
		s = p4AgentPaused(t, ctx, watch, runID, tc.event)
		if s.Reason != tc.action || s.Revision <= accepted.Revision || p.calls.Load() != int64(tc.models) {
			t.Fatalf("%s: revision=%d calls=%d", tc.action, s.Revision, p.calls.Load())
		}
		if _, err := e.ControlAgentDebug(ctx, cmd); !errors.Is(err, agent.ErrDebugStale) {
			t.Fatalf("stale %s: %v", tc.action, err)
		}
		for i, path := range []string{"first.txt", "second.txt"} {
			_, err := os.Stat(filepath.Join(e.workspace, path))
			if i < tc.tools && err != nil || i >= tc.tools && !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("wrong number of tool effects after %s", tc.action)
			}
		}
	}
	_, changed, err := watch.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	events, unsubscribe := e.Events(32)
	defer unsubscribe()
	commandDebug(t, e, id, s, "cancel")
	waitForEventWith(t, events, "run.stopped", runID)
	info, cause := sessionState(t, e, id)
	if info.Status != agent.StatusInterrupted || cause == nil || cause.Kind != agent.KindCancelled {
		t.Fatal("explicit cancellation did not settle the original run as interrupted")
	}
	select {
	case <-changed:
	default:
		t.Fatal("end lost its notification")
	}
	_, replacement, err := sup.StartRun(ctx, id, opts)
	if err != nil || replacement == runID {
		t.Fatalf("replacement start: %v", err)
	}
	current, err := e.WatchAgentDebug(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	pause := p4AgentPaused(t, ctx, current, replacement, "BeforeModelCall")
	old, signal, err := watch.Snapshot(ctx)
	if err != nil || old.State != "closed" || old.RunID != runID || signal != nil {
		t.Fatal("late watch followed replacement instead of ending")
	}
	_, err = e.ControlAgentDebug(ctx, AgentDebugCommand{SessionID: id, RunID: runID, Revision: pause.Revision, Action: "cancel"})
	if !errors.Is(err, agent.ErrDebugStale) {
		t.Fatalf("old run cancel against replacement: %v", err)
	}
	commandDebug(t, e, id, pause, "continue")
	waitForEventWith(t, events, "run.stopped", replacement)
	if info, _ := sessionState(t, e, id); info.Status != agent.StatusCompleted || p.calls.Load() != 3 {
		t.Fatalf("replacement status=%s, calls=%d", info.Status, p.calls.Load())
	}
}
