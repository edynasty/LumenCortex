//go:build cgo

package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// The barriers straddle exactly the two ownership edges. No poll or scheduler
// delay is used for the oracle. All sessions, providers and stores are local.
func TestChildStopCheckpointOwnershipBoundary(t *testing.T) {
	ctx := context.Background()
	root, _ := taskRepo(t)
	e, s := openTaskEngine(t, root)
	defer e.Close()
	peer, ps := openTaskEngine(t, root)
	defer peer.Close()
	defer ps.Close()
	pre, allowWrite := make(chan struct{}), make(chan struct{})
	left, allowNotify := make(chan struct{}), make(chan struct{})
	write := sync.OnceFunc(func() { close(allowWrite) })
	notify := sync.OnceFunc(func() { close(allowNotify) })
	testHookBeforeStopCheckpoint = func() { close(pre); <-allowWrite }
	testHookAfterRunLeaves = func() { close(left); <-allowNotify }
	defer func() { write(); notify(); s.Close(); testHookBeforeStopCheckpoint = nil; testHookAfterRunLeaves = nil }()
	hold := &lifecycleProvider{entered: make(chan struct{})}
	parent := newParentSession(t, e, hold)
	ctrl := subagentController{supervisor: s, parentID: parent}
	sp, err := ctrl.Spawn(ctx, "controlled stop", "", "")
	if err != nil {
		t.Fatal(err)
	}
	child := sp.(SubagentNode).SessionID
	awaitLifecycle(t, hold.entered)
	if !s.Cancel(child) {
		t.Fatal("cancellation did not find the owned child")
	}
	// On the old implementation the released-ownership barrier is first. Break
	// both barriers on failure so the historical RED cannot be a fixture timeout.
	select {
	case <-pre:
	case <-left:
		t.Fatal("ownership released before the parent stop-checkpoint attempt")
	case <-ctxForStopTest(t).Done():
		t.Fatal("no cleanup barrier reached")
	}
	if !s.Active(child) {
		t.Fatal("inactive before the parent stop checkpoint")
	}
	if _, err := peer.DeleteSession(ctx, child, WorktreeCleanup{}); !errors.Is(err, ErrRunHeld) {
		t.Fatalf("peer deletion while stop owns child: %v", err)
	}
	write()
	awaitLifecycle(t, left)
	if s.Active(child) {
		t.Fatal("session still active after ownership release")
	}
	lock, err := peer.acquireRun(ctx, child)
	if err != nil {
		t.Fatalf("O07: inactive session lock not immediately available: %v", err)
	}
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, peer, "SELECT count(*) FROM session_checkpoints WHERE session_id=? AND reason='subagent.stopped' AND json->>'$.childSessionId'=?", parent, child); n != 1 {
		t.Fatalf("parent stop checkpoint at release = %d", n)
	}
	for i := range 202 {
		if _, err := peer.store.AppendCheckpoint(ctx, parent, "after-resume", i); err != nil {
			t.Fatal(err)
		}
	}
	notify()
	s.Close()
	if n := countRows(t, peer, "SELECT count(*) FROM session_checkpoints WHERE session_id=? AND reason='after-resume'", parent); n != 200 {
		t.Fatalf("after stop joined: retained %d ordinary checkpoints", n)
	}
	if n := countRows(t, peer, "SELECT count(*) FROM session_checkpoints WHERE session_id=? AND reason='after-resume' AND CAST(json AS INTEGER)<2", parent); n != 0 {
		t.Fatal("oldest ordinary checkpoints survived")
	}
}

// The released run can be paused arbitrarily long without its delayed public
// notification performing another checkpoint write or reading a newer run.
func TestChildStopCheckpointAfterRelease(t *testing.T) {
	for _, mode := range []string{"retention", "resume"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			root, _ := taskRepo(t)
			e, s := openTaskEngine(t, root)
			defer e.Close()
			peer, ps := openTaskEngine(t, root)
			defer peer.Close()
			defer ps.Close()
			left, release := make(chan struct{}), make(chan struct{})
			proceed := sync.OnceFunc(func() { close(release) })
			firstOnly := sync.OnceFunc(func() { close(left); <-release })
			testHookAfterRunLeaves = firstOnly
			defer func() { proceed(); s.Close(); testHookAfterRunLeaves = nil }()
			hold := &lifecycleProvider{entered: make(chan struct{})}
			parent := newParentSession(t, e, hold)
			c := subagentController{supervisor: s, parentID: parent}
			sp, err := c.Spawn(ctx, "controlled cancellation", "", "")
			if err != nil {
				t.Fatal(err)
			}
			child := sp.(SubagentNode).SessionID
			awaitLifecycle(t, hold.entered)
			s.mu.Lock()
			done := s.runs[child].done
			s.mu.Unlock()
			if !s.Cancel(child) {
				t.Fatal("could not cancel original generation")
			}
			awaitLifecycle(t, left)
			if s.Active(child) {
				t.Fatal("before release")
			}
			if mode == "retention" {
				for i := range 202 {
					if _, err := peer.store.AppendCheckpoint(ctx, parent, "after-resume", i); err != nil {
						t.Fatal(err)
					}
				}
				proceed()
				awaitLifecycle(t, done)
				if n := countRows(t, peer, "SELECT count(*) FROM session_checkpoints WHERE session_id=? AND reason='after-resume'", parent); n != 200 {
					t.Fatalf("joined stop retained %d ordinary checkpoints; want 200", n)
				}
				return
			}
			marks, err := peer.store.TaskNotifications(ctx, parent)
			if err != nil || len(marks) != 1 || marks[0].Status != "interrupted" {
				t.Fatalf("initial terminal notification: %v %v", marks, err)
			}
			m := marks[0]
			events, unsub := e.Events(256)
			defer unsub()
			next := &lifecycleProvider{entered: make(chan struct{})}
			bindRef(e, "b0", next)
			cmd := ChildRecoveryCommand{CommandID: "ordered-resume", Action: ChildResume, ParentID: parent, ChildID: child, RunID: m.SourceRunID, Epoch: m.Generation}
			resumed, err := s.RecoverNativeChild(ctx, cmd)
			if err != nil || resumed.Epoch != m.Generation+1 || resumed.RunID == m.SourceRunID {
				t.Fatalf("successor admission at ownership release: %+v %v", resumed, err)
			}
			awaitLifecycle(t, next.entered)
			proceed()
			awaitLifecycle(t, done)
			deadline := ctxForStopTest(t)
			for {
				select {
				case ev := <-events:
					if ev.Type != "subagent.stopped" || ev.SessionID != parent {
						continue
					}
					var p struct{ ChildSessionID, Status string }
					if err := json.Unmarshal(ev.Data, &p); err != nil || p.ChildSessionID != child || p.Status != "interrupted" {
						t.Fatalf("old stop was attributed to successor: %s (%v)", ev.Data, err)
					}
					if !s.Active(child) {
						t.Fatal("old cleanup removed the newer generation")
					}
					if !s.Cancel(child) {
						t.Fatal("could not cancel successor")
					}
					return
				case <-deadline.Done():
					t.Fatal("missing old generation stop event")
				}
			}
		})
	}
}

func ctxForStopTest(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// A genuine SQLite INSERT failure must neither strand ownership nor invent a
// durable row. The two existing public stop notifications keep their order.
func TestChildStopCheckpointPersistenceFailure(t *testing.T) {
	ctx := context.Background()
	root, _ := taskRepo(t)
	e, s := openTaskEngine(t, root)
	defer e.Close()
	defer s.Close()
	db, err := sql.Open("sqlite3", "file:"+e.store.Path()+"?mode=rw&_busy_timeout=5000")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec("CREATE TRIGGER test_fail_child_stop BEFORE INSERT ON session_checkpoints WHEN NEW.reason='subagent.stopped' BEGIN SELECT RAISE(ABORT,'synthetic stop checkpoint unavailable'); END")
	if err != nil {
		t.Fatal(err)
	}
	events, unsub := e.Events(256)
	defer unsub()
	parent := newParentSession(t, e, &finalProvider{})
	ctrl := subagentController{supervisor: s, parentID: parent}
	sp, err := ctrl.Spawn(ctx, "stop with persistence fault", "", "")
	if err != nil {
		t.Fatal(err)
	}
	child := sp.(SubagentNode).SessionID
	done := ctxForStopTest(t)
	var childStops int
	for {
		select {
		case ev := <-events:
			if ev.Type == "run.stopped" && ev.SessionID == child {
				childStops++
			}
			if ev.Type != "subagent.stopped" || ev.SessionID != parent {
				continue
			}
			var id struct{ ChildSessionID string }
			if err := json.Unmarshal(ev.Data, &id); err != nil || id.ChildSessionID != child {
				t.Fatalf("wrong notification: %s %v", ev.Data, err)
			}
			if childStops != 1 || s.Active(child) {
				t.Fatalf("event order/ownership: stops=%d active=%v", childStops, s.Active(child))
			}
			s.Close()
			if n := countRows(t, e, "SELECT count(*) FROM session_checkpoints WHERE session_id=? AND reason='subagent.stopped'", parent); n != 0 {
				t.Fatalf("failed transaction wrote %d checkpoints", n)
			}
			if err := e.Close(); err != nil {
				t.Fatal(err)
			} // drain the asynchronous diagnostic writer
			if !strings.Contains(diagLogText(t, e), "subagent.stop_checkpoint_failed") {
				t.Fatal("failed terminal checkpoint has no diagnostic")
			}
			return
		case <-done.Done():
			t.Fatal("stop failed to drain after checkpoint persistence error")
		}
	}
}
