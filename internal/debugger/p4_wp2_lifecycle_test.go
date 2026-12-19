//go:build unix

package debugger

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/debugger/dapfake"
)

func p4Trace(t *testing.T, root string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, dapfake.TraceName))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Fields(string(data))
}

func p4ToolTarget(t *testing.T, cfg dapfake.Config) (*Manager, Snapshot, string, *eventLog) {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "fixture.c"), []byte("int main(void) {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Trace = true
	path, err := dapfake.WriteConfig(root, cfg)
	if err != nil {
		t.Fatal(err)
	}
	log := &eventLog{}
	m, err := New(Options{Sandbox: testSandbox(t), Adapters: []Adapter{{ID: "fake", Command: exe, Args: dapfake.Args(path)}}, OnEvent: log.add})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	snap, err := m.Start(context.Background(), StartOptions{Actor: "agent", SessionID: "session", RunID: "tool-run",
		Workspace: root, CheckoutDigest: "bound", AdapterID: "fake", Program: "fixture.c", AllowEvaluate: true})
	if err != nil {
		t.Fatal(err)
	}
	return m, snap, root, log
}

func TestP4WP2ProgramDAPStepWithoutContinued(t *testing.T) {
	m, snap, _, _ := fakeFixture(t, dapfake.Config{RunAfterStep: true})
	c := control(snap)
	c.Action = "configure"
	_, stop, err := m.ControlAndWait(context.Background(), c, WaitOptions{})
	if err != nil || stop.State != "stopped" || len(stop.TopFrames) == 0 {
		t.Fatalf("initial stop: %+v, %v", stop, err)
	}
	c.ThreadID, c.Action = stop.ThreadID, "step_over"
	after, err := m.Control(context.Background(), c)
	if err != nil || after.State != "running" || after.StopEpoch <= stop.StopEpoch {
		t.Fatalf("step acknowledgement: state=%s epoch=%d (previous=%d), err=%v", after.State, after.StopEpoch, stop.StopEpoch, err)
	}
}

func TestP4WP2ProgramDAPConfigureOrdering(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name, want string
		early      bool
	}{
		{"no_event", "running", false},
		{"stop_first", "stopped", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, snap, root, _ := fakeFixture(t, dapfake.Config{Trace: true, RunAfterConfigure: !tc.early, StopBeforeConfigureReply: tc.early})
			c := control(snap)
			c.Action = "configure"
			s, stop, err := m.ControlAndWait(ctx, c, WaitOptions{Async: true})
			if err != nil || s.State != tc.want || stop.Reason != "pending" {
				t.Fatalf("configure: state=%q outcome=%q err=%v", s.State, stop.Reason, err)
			}
			if tc.early && (s.StopEpoch != 1 || s.StopReason != "breakpoint") {
				t.Fatalf("newer stop not retained: %+v", s)
			}
			commands := p4Trace(t, root)
			if !slices.Contains(commands, "configurationDone") || slices.Contains(commands, "continue") {
				t.Fatalf("unexpected requests: %v", commands)
			}
		})
	}
}

// Model a tool-owned target. A Host observer can inspect but must take
// control before issuing commands. Test a reused frame and variable number.
func TestP4WP2ProgramDAPHostEpochs(t *testing.T) {
	m, snap, root, _ := p4ToolTarget(t, dapfake.Config{ReuseReferences: true, EvaluateReference: true, RunAfterContinue: true})
	ctx := context.Background()
	c := control(snap)
	c.Action = "configure"
	snap, first, err := m.ControlAndWait(ctx, c, WaitOptions{})
	if err != nil || len(first.TopFrames) == 0 {
		t.Fatalf("configure: %v", err)
	}
	guard := &HostGuard{ServerInstanceID: "instance", CheckoutDigest: "bound", StopEpoch: first.StopEpoch}
	c.Actor, c.Host, c.ThreadID = "human", guard, first.ThreadID
	if _, err = m.Inspect(ctx, c, "threads", 0, 0, 0); err != nil {
		t.Fatalf("inspect as observer: %v", err)
	}
	c.Action = "continue"
	if _, err := m.Control(ctx, c); !errors.Is(err, ErrStale) {
		t.Fatalf("observer resumed target: %v", err)
	}
	taken, err := m.Transfer(ctx, c, "human")
	if err != nil || taken.Epoch != snap.Epoch+1 || taken.Owner != "human" {
		t.Fatalf("takeover: %+v %v", taken, err)
	}
	if _, err = m.Transfer(ctx, c, "agent"); !errors.Is(err, ErrStale) {
		t.Fatalf("stale transfer: %v", err)
	}
	if _, _, err = m.Disconnect(ctx, c, true); !errors.Is(err, ErrStale) {
		t.Fatalf("stale Host disconnect: %v", err)
	}
	c.Epoch = taken.Epoch
	raw, err := m.Evaluate(ctx, c, first.TopFrames[0].ID, "count", true)
	var eval struct{ VariablesReference int }
	if err != nil || json.Unmarshal(raw, &eval) != nil || eval.VariablesReference == 0 {
		t.Fatalf("fresh evaluate: %v", err)
	}
	c.Action = "step_into"
	_, step, err := m.ControlAndWait(ctx, c, WaitOptions{})
	if err != nil || step.StopEpoch <= first.StopEpoch || len(step.TopFrames) == 0 || step.TopFrames[0].ID != first.TopFrames[0].ID {
		t.Fatalf("reuse fixture: %+v %v", step, err)
	}
	before := p4Trace(t, root)
	for kind, ref := range map[string]int{"threads": 0, "stackTrace": 1, "scopes": first.TopFrames[0].ID, "variables": eval.VariablesReference} {
		if _, err := m.Inspect(ctx, c, kind, ref, 0, 0); !errors.Is(err, ErrStaleReference) {
			t.Fatalf("%s from old stop: %v", kind, err)
		}
	}
	if _, err := m.Evaluate(ctx, c, first.TopFrames[0].ID, "count", true); !errors.Is(err, ErrStaleReference) {
		t.Fatalf("stale evaluate: %v", err)
	}
	if after := p4Trace(t, root); !slices.Equal(before, after) {
		t.Fatalf("stale requests reached adapter: %v -> %v", before, after)
	}
	guard.StopEpoch = step.StopEpoch
	c.Action = "continue"
	continued, wait, err := m.ControlAndWait(ctx, c, WaitOptions{Timeout: time.Millisecond})
	if err != nil || wait.Reason != "timeout" || continued.State != "running" || continued.StopEpoch <= step.StopEpoch {
		t.Fatalf("acknowledged continue: %+v %+v %v", continued, wait, err)
	}
	if _, err := m.Inspect(ctx, c, "scopes", step.TopFrames[0].ID, 0, 0); !errors.Is(err, ErrStaleReference) {
		t.Fatalf("old frame after continue: %v", err)
	}
	// Legacy callers retain their existing stale-epoch cleanup exemption.
	c.Host, c.Epoch = nil, snap.Epoch
	if _, _, err := m.Disconnect(ctx, c, false); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(p4Trace(t, root), "disconnect:false") {
		t.Fatal("missing explicit detach at adapter")
	}
}

func TestP4WP2ProgramDAPStopChangesInsideGuard(t *testing.T) {
	m, snap, root, _ := p4ToolTarget(t, dapfake.Config{ReuseReferences: true})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c := control(snap)
	c.Action = "configure"
	_, first, err := m.ControlAndWait(ctx, c, WaitOptions{})
	if err != nil || len(first.TopFrames) == 0 {
		t.Fatalf("configure: %v", err)
	}
	s, err := m.lookup(c.SessionID, c.DebugID)
	if err != nil {
		t.Fatal(err)
	}
	c.Host = &HostGuard{ServerInstanceID: "instance", CheckoutDigest: "bound", StopEpoch: first.StopEpoch}
	released := 0
	c.Host.Enter = func() (func(), error) {
		// Cause a real asynchronous adapter stop after admission, before the
		// request is sent, even though the operation slot is still occupied.
		m.mu.Lock()
		ready := s.stopReady
		m.mu.Unlock()
		if err := s.client.Request(ctx, "pause", nil, nil); err != nil {
			return nil, err
		}
		select {
		case <-ready:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return func() { released++ }, nil
	}
	_, err = m.Evaluate(ctx, c, first.TopFrames[0].ID, "count", true)
	if !errors.Is(err, ErrStaleReference) || released != 1 || slices.Contains(p4Trace(t, root), "evaluate") {
		t.Fatalf("stale evaluation crossed adapter boundary: err=%v releases=%d", err, released)
	}
}

func TestP4WP2ProgramDAPDisconnectAndOutput(t *testing.T) {
	for _, tc := range []struct {
		state     string
		terminate bool
		crash     int
	}{
		{"closed", false, 0}, {"closed", true, 0}, {"terminated", true, 0}, {"lost", false, 5},
	} {
		t.Run(tc.state, func(t *testing.T) {
			const text = "observable-output"
			m, snap, root, log := p4ToolTarget(t, dapfake.Config{
				Trace: true, CrashAfter: tc.crash, ExitOnContinue: tc.state == "terminated", Output: text, OutputCount: 1,
			})
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			c := control(snap)
			s, err := m.lookup(snap.SessionID, snap.ID)
			if err != nil {
				t.Fatal(err)
			}
			c.Host = &HostGuard{ServerInstanceID: "host", CheckoutDigest: "bound"}
			c.Action = "configure"
			_, stop, err := m.ControlAndWait(ctx, c, WaitOptions{})
			if err != nil || stop.State != "stopped" {
				t.Fatalf("configure: %+v %v", stop, err)
			}
			c.ThreadID = stop.ThreadID
			if tc.state == "closed" {
				_, cleanup, err := m.Disconnect(ctx, c, tc.terminate)
				if err != nil || cleanup != "disconnect" {
					t.Fatalf("disconnect: %s %v", cleanup, err)
				}
				want := "disconnect:false"
				if tc.terminate {
					want = "disconnect:true"
				}
				if !slices.Contains(p4Trace(t, root), want) {
					t.Fatalf("adapter never received %s", want)
				}
			} else {
				c.Action = "continue"
				_, next, err := m.ControlAndWait(ctx, c, WaitOptions{})
				if tc.state == "lost" {
					if err == nil {
						t.Fatal("adapter crash acknowledged")
					}
					select {
					case <-s.done:
					case <-ctx.Done():
						t.Fatal("lost target did not clean up")
					}
				} else if err != nil || next.State != "terminated" {
					t.Fatalf("termination: %+v %v", next, err)
				}
			}
			data, err := m.ReadOutput(ctx, c, 0)
			if err != nil || string(data.Data) != text || data.Kind != "data" {
				t.Fatalf("output: kind=%s bytes=%d err=%v", data.Kind, len(data.Data), err)
			}
			end, err := m.ReadOutput(ctx, c, data.NextOffset)
			if err != nil || end.State != tc.state || end.Kind != "end" {
				t.Fatalf("end: %+v %v", end, err)
			}
			if log.count("debug.output") != 0 {
				t.Fatal("output reached event sink")
			}
			v, err := m.HostTarget(c)
			if err != nil || v.State != tc.state || v.NextOffset != data.NextOffset {
				t.Fatalf("not observable: %+v %v", v, err)
			}
			c.Host.CheckoutDigest = "rotated"
			c.Epoch++
			if _, err := m.ReadOutput(ctx, c, 0); !errors.Is(err, ErrNotFound) {
				t.Fatalf("cross-checkout distinguished from absence: %v", err)
			}
		})
	}
}
