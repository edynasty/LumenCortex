package runtime

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// A shutdown before target admission commits must keep the store open until the
// in-flight handoff exits cleanly, and MUST prove no Task Lease moved before commit.
// Reopening must show the source holding its exact original lease identity and
// the target never admitted.
func TestHubShutdownWaitsForHandoffRollback(t *testing.T) {
	useGlobalConfig(t, withConcurrency(8, 4))
	dir := t.TempDir()
	e, err := Open(Options{Workspace: dir})
	if err != nil {
		t.Fatal(err)
	}
	sup, err := NewRunSupervisor(e)
	if err != nil {
		t.Fatal(err)
	}
	reached, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(func() {
		unblock()
		sup.Close()
		e.Close()
		testHookBeforeHandoffStart = nil
	})
	p := &handoffProvider{hold: true, gate: make(chan struct{})}
	source := newParentSession(t, e, p)
	target := newParentSession(t, e, p)
	ctx := context.Background()
	if err := e.ConfigureHub(ctx, source, []HubTaskSpec{{ID: "u1", Goal: "HUB:unit"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := sup.Start(ctx, source, AgentOptions{Policy: "read-only", Interactive: true, MaxSteps: 3}); err != nil {
		t.Fatal(err)
	}
	p.waitRequest(t)
	origLease, err := e.ClaimHubTask(ctx, HubLeaseRequest{Root: source, Unit: "u1", Holder: source, TTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	testHookBeforeHandoffStart = func() { close(reached); <-release }
	result := make(chan error, 1)
	go func() {
		_, err := sup.Handoff(ctx, HubHandoff{
			Source: source,
			Target: target,
			Mode:   HubHandoffModeTaskTransfer,
			Leases: []HubTaskLeaseRef{leaseRefFor(origLease)},
			Note:   "shutdown before target commit",
		})
		result <- err
	}()
	select {
	case <-reached:
	case <-time.After(10 * time.Second):
		t.Fatal("handoff did not reach pre-commit start boundary")
	}
	// Crucial Option A invariant: BEFORE BeginRun commits, ZERO leases have moved to target
	// (source still holds u1 under its exact original LeaseID).
	leases, err := e.store.TaskLeases(ctx, source)
	if err != nil || len(leases) != 1 || leases[0].Holder != source || leases[0].LeaseID != origLease.LeaseID {
		t.Fatalf("lease moved before commit: got=%+v (err=%v), want holder=%s leaseId=%s", leases, err, source, origLease.LeaseID)
	}
	preCommitLease := leases[0]
	closed := make(chan error, 1)
	go func() { closed <- e.Close() }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		sup.mu.RLock()
		closing := sup.closed
		sup.mu.RUnlock()
		if closing {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("supervisor did not enter shutdown")
		}
		time.Sleep(time.Millisecond)
	}
	// A second Close must join the same shutdown instead of letting its caller close the store early.
	joined := make(chan struct{})
	go func() { sup.Close(); close(joined) }()
	select {
	case err := <-closed:
		t.Fatalf("Engine.Close returned before in-flight handoff finished: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	select {
	case <-joined:
		t.Fatal("concurrent supervisor Close returned before in-flight handoff finished")
	case <-time.After(100 * time.Millisecond):
	}
	unblock()
	select {
	case err := <-result:
		if !errors.Is(err, ErrRunSupervisorClosed) {
			t.Fatalf("handoff during shutdown: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("handoff did not finish shutdown refusal")
	}
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Engine.Close did not join the handoff")
	}
	select {
	case <-joined:
	case <-time.After(10 * time.Second):
		t.Fatal("concurrent supervisor Close did not join shutdown")
	}
	reopened, err := Open(Options{Workspace: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	leases, err = reopened.store.TaskLeases(ctx, source)
	if err != nil || len(leases) != 1 || leases[0].Holder != source ||
		leases[0].LeaseID != preCommitLease.LeaseID || !leases[0].UpdatedAt.Equal(preCommitLease.UpdatedAt) || !leases[0].ExpiresAt.Equal(preCommitLease.ExpiresAt) {
		t.Fatalf("claim after reopen: %+v, %v; want untouched pre-commit %+v", leases, err, preCommitLease)
	}
	targetRow, err := reopened.store.Get(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	if targetRow.Status == "running" || targetRow.RunEpoch != 0 {
		t.Fatalf("refused handoff admitted target: status=%q epoch=%d", targetRow.Status, targetRow.RunEpoch)
	}
	page, err := reopened.QueryRuntimeEvents(ctx, RuntimeEventQuery{SessionID: source, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	var stoppedCount int
	for _, ev := range page.Events {
		if ev.Type == "run.stopped" {
			stoppedCount++
		}
		if ev.Type == "task.lease.transferred" || ev.Type == "agent.handoff" {
			t.Fatalf("refused pre-commit shutdown handoff published %s", ev.Type)
		}
	}
	if stoppedCount != 1 {
		t.Fatalf("source run.stopped after reopen = %d, want 1", stoppedCount)
	}
}
