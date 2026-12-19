package agent

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

func TestP4WP2AgentDebugBoundaries(t *testing.T) {
	want := []string{
		"BeforeModelCall", "AfterModelCall", "BeforeToolCall", "AfterToolCall",
		"ToolFailure", "PermissionDenied", "BeforeSubagentStart", "AfterSubagentEnd",
		"WorkflowTransition", "BeforeDelivery",
	}
	if got := DebugEvents(); !slices.Equal(got, want) {
		t.Fatalf("boundary catalog %v", got)
	}
	for i, event := range want {
		t.Run(event, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			first := DebugBoundary{Event: event, Step: int64(i + 1), Agent: "worker",
				Failed: event == "ToolFailure" || event == "PermissionDenied", Denied: event == "PermissionDenied"}
			next := DebugBoundary{Event: "BeforeModelCall", Step: first.Step + 1, Agent: "worker"}
			d, err := NewDebugControl("run-A", &DebugOptions{Breakpoints: []DebugBreakpoint{
				{ID: "once", Event: event, Enabled: true, Once: true, Conditions: map[string]string{"agent": "worker"}},
			}}, nil)
			if err != nil {
				t.Fatal(err)
			}
			initial, changed := d.WatchSnapshot()
			done := make(chan error, 1)
			go func() {
				if err := d.Boundary(ctx, first, nil); err != nil {
					done <- err
					return
				}
				done <- d.Boundary(ctx, next, nil)
			}()
			await := func(signal <-chan struct{}) {
				t.Helper()
				select {
				case <-signal:
				case err := <-done:
					t.Fatalf("boundary returned without a decision: %v", err)
				case <-ctx.Done():
					t.Fatal("no notification for boundary")
				}
			}
			await(changed)
			paused, changed := d.WatchSnapshot()
			if paused.RunID != "run-A" || paused.Revision != initial.Revision+1 || paused.State != "paused" ||
				paused.Boundary != first || paused.Reason != "once" || paused.Breakpoints != nil {
				t.Fatal("watch did not capture the requested pause as metadata only")
			}
			if _, err := d.CommandForRun(ctx, "run-B", paused.Revision, "step_agent", nil, nil); !errors.Is(err, ErrDebugStale) {
				t.Fatalf("foreign run step: %v", err)
			}
			select {
			case <-changed:
				t.Fatal("foreign step or inspection woke the run")
			default:
			}
			stepped, err := d.CommandForRun(ctx, paused.RunID, paused.Revision, "step_agent", nil, nil)
			if err != nil || stepped.State != "running" || stepped.Revision != paused.Revision+1 {
				t.Fatalf("step: state=%q revision=%d error=%v", stepped.State, stepped.Revision, err)
			}
			await(changed)
			if _, err := d.Command(paused.Revision, "step_agent", nil); !errors.Is(err, ErrDebugStale) {
				t.Fatalf("step replay: %v", err)
			}
			if s, signal := d.WatchSnapshot(); s.Revision == stepped.Revision {
				await(signal)
			}
			refresh := d.Snapshot()
			if refresh.RunID != paused.RunID || refresh.Revision != stepped.Revision+1 ||
				refresh.Boundary != next || refresh.State != "paused" || refresh.Reason != "step_agent" ||
				len(refresh.Breakpoints) != 1 || refresh.Breakpoints[0].Enabled {
				t.Fatal("refresh did not show exactly one step to the next boundary")
			}
			if _, err := d.Command(refresh.Revision, "continue", nil); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestP4WP2AgentDebugRunningWatch(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	d, err := NewDebugControl("run", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	s, signal := d.WatchSnapshot()
	point := DebugBoundary{Event: "BeforeModelCall", Step: 1}
	if err := d.Boundary(ctx, point, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-signal:
	default:
		t.Fatal("running boundary lost the change between snapshot and wait")
	}
	if _, err := d.Command(s.Revision, "pause", nil); !errors.Is(err, ErrDebugStale) {
		t.Fatalf("accepted pause with stale boundary revision: %v", err)
	}
	s, signal = d.WatchSnapshot()
	if s.Boundary != point || s.State != "running" {
		t.Fatal("running status does not describe the observed boundary")
	}
	request, err := d.Command(s.Revision, "pause", nil)
	if err != nil || request.State != "pause_requested" {
		t.Fatalf("request pause: %s %v", request.State, err)
	}
	select {
	case <-signal:
	default:
		t.Fatal("pause request not published")
	}
	_, signal = d.WatchSnapshot()
	done := make(chan error, 1)
	go func() { done <- d.Boundary(ctx, DebugBoundary{Event: "AfterModelCall", Step: 1}, nil) }()
	select {
	case <-signal:
	case <-ctx.Done():
		t.Fatal("pause not published")
	}
	s, _ = d.WatchSnapshot()
	if s.State != "paused" || s.Boundary.Event != "AfterModelCall" || s.Revision != request.Revision+1 {
		t.Fatal("pause did not stop at next safe boundary")
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("stopped boundary: %v", err)
	}
}

func TestP4WP2AgentDebugConcurrentDecision(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for i := 0; i < 32; i++ {
		run, stop := context.WithCancel(ctx)
		d, err := NewDebugControl("run", &DebugOptions{PauseOnStart: true}, nil)
		if err != nil {
			t.Fatal(err)
		}
		before, changed := d.WatchSnapshot()
		done := make(chan error, 1)
		go func() { done <- d.Boundary(run, DebugBoundary{Event: "BeforeToolCall"}, nil) }()
		select {
		case <-changed:
		case <-ctx.Done():
			stop()
			t.Fatal("pause never published")
		}
		pause, signal := d.WatchSnapshot()
		if pause.State != "paused" {
			stop()
			t.Fatal("run not paused")
		}
		for _, bad := range []DebugSnapshot{before, {RunID: "old", Revision: pause.Revision}} {
			if _, err := d.CommandForRun(ctx, bad.RunID, bad.Revision, "cancel", nil, stop); !errors.Is(err, ErrDebugStale) || run.Err() != nil {
				stop()
				t.Fatalf("stale cancel: %v", err)
			}
		}
		select {
		case <-signal:
			stop()
			t.Fatal("stale cancel changed controller state")
		default:
		}
		start := make(chan struct{})
		result := make(chan error, 2)
		for _, action := range []string{"step_agent", "cancel"} {
			go func() {
				<-start
				_, err := d.CommandForRun(ctx, pause.RunID, pause.Revision, action, nil, stop)
				result <- err
			}()
		}
		close(start)
		a, b := <-result, <-result
		if a == nil {
			a, b = b, a
		}
		out := d.Snapshot()
		err = <-done
		stop()
		if !errors.Is(a, ErrDebugStale) || b != nil || out.Revision != pause.Revision+1 {
			t.Fatalf("two decisions for one pause: %v / %v; revision %d", a, b, out.Revision)
		}
		if !(out.State == "running" && err == nil || out.State == "cancel_requested" && errors.Is(err, context.Canceled)) {
			t.Fatalf("committed state %s, boundary result %v", out.State, err)
		}
	}
}
