package runtime

import (
	"context"
	"sync"
	"testing"
	"time"
)

// TestPriorRunStopKeepsSuccessorRunIdentity is the HP1-F11 barrier: run A's cleanup is held just before
// it publishes run.stopped, run B starts on the same session and records itself as the session's run,
// then A is released. A's stop must carry A's captured identity and must not clear B's association: a
// later event of B keeps B, and the authoritative session still names B.
func TestPriorRunStopKeepsSuccessorRunIdentity(t *testing.T) {
	useGlobalConfig(t, withConcurrency(4, 3))
	e, err := Open(Options{Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	sup, err := NewRunSupervisor(e)
	if err != nil {
		t.Fatal(err)
	}
	defer sup.Close()
	id := newParentSession(t, e, &finalProvider{})
	ctx := context.Background()

	held, release := make(chan struct{}), make(chan struct{})
	var blocking sync.Once
	var unblock sync.Once
	unblockCleanup := func() { unblock.Do(func() { close(release) }) }
	defer unblockCleanup()
	testHookBeforeRunStopped = func() {
		block := false
		blocking.Do(func() { block = true })
		if block {
			close(held)
			<-release
		}
	}
	defer func() { testHookBeforeRunStopped = nil }()

	_, runA, err := sup.StartRun(ctx, id, AgentOptions{Policy: "read-only", ModelRef: bind(e, &finalProvider{})})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-held:
	case <-time.After(10 * time.Second):
		t.Fatal("run A never reached its stop barrier")
	}

	// A has left the supervisor and released its lock; B is admitted and records itself.
	startedB := make(chan struct{})
	_, runB, err := sup.StartRun(ctx, id, AgentOptions{Policy: "read-only", ModelRef: bind(e, &multiBlockingProvider{started: startedB})})
	if err != nil {
		t.Fatal(err)
	}
	if runA == runB {
		t.Fatalf("the successor reused run id %q", runA)
	}
	select {
	case <-startedB:
	case <-time.After(10 * time.Second):
		t.Fatal("run B never started answering")
	}
	if ev := e.events.publish("tool.start", id, map[string]any{"name": "read_file"}); ev.RunID != runB {
		t.Fatalf("an event before the prior stop names run %q, want the successor %q", ev.RunID, runB)
	}

	// Release A: its stop must keep its own identity although the bus now names B.
	unblockCleanup()
	awaitDurableRunID(t, e, id, "run.stopped", runA)
	if ev := e.events.publish("tool.start", id, map[string]any{"name": "read_file"}); ev.RunID != runB {
		t.Fatalf("an event after the prior stop names run %q, want the successor %q", ev.RunID, runB)
	}

	// The authoritative session names B and is still running; A's stop changed nothing durable.
	identity, err := e.RunIdentity(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if identity.RunID != runB || identity.Status != "running" {
		t.Fatalf("authoritative session after A's stop: run=%q status=%q, want %q running", identity.RunID, identity.Status, runB)
	}
	if active, ok := sup.ActiveRun(id); !ok || active.RunID != runB {
		t.Fatalf("the supervisor's active run after A's stop: %+v ok=%v", active, ok)
	}

	// B's own stop carries B; every stop stays distinct.
	if !sup.Cancel(id) {
		t.Fatal("the successor was not cancellable")
	}
	awaitDurableRunID(t, e, id, "run.stopped", runB)
	page, err := e.QueryRuntimeEvents(ctx, RuntimeEventQuery{SessionID: id, Type: "run.stopped", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Events) != 2 || page.Events[0].RunID == page.Events[1].RunID {
		t.Fatalf("durable stops: %+v", page.Events)
	}
}

// awaitDurableRunID waits until the session has a durable event of kind with the given run identity.
func awaitDurableRunID(t *testing.T, e *Engine, sessionID, kind, runID string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		page, err := e.QueryRuntimeEvents(context.Background(), RuntimeEventQuery{SessionID: sessionID, Type: kind, Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range page.Events {
			if ev.RunID == runID {
				return
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("run %s never published a durable %s with its own identity", runID, kind)
}
