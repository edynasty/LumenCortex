package jobs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
)

// e1FailStore wraps a real store and injects failures on the queued-cancel call the close path makes.
type e1FailStore struct {
	*session.Store
	cancelErr error
}

func (s e1FailStore) UpdateJob(ctx context.Context, id, from string, c session.JobChange) (bool, error) {
	if s.cancelErr != nil && from == session.JobQueued && c.State == session.JobCancelled {
		return false, s.cancelErr
	}
	return s.Store.UpdateJob(ctx, id, from, c)
}

// e1ObserveStore reports every GetJob for a job id to onGet, so a test can act exactly when a read happens.
type e1ObserveStore struct {
	*session.Store
	onGet func(id string)
}

func (s e1ObserveStore) GetJob(ctx context.Context, id string) (session.Job, error) {
	row, err := s.Store.GetJob(ctx, id)
	if s.onGet != nil {
		s.onGet(id)
	}
	return row, err
}

// TestE1Probe5CloseReturnsQueuedCancelError: a queued job of this manager that cannot be cancelled on Close
// must make Close report the failure, not return nil.
func TestE1Probe5CloseReturnsQueuedCancelError(t *testing.T) {
	st, err := session.Open(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	injected := errors.New("injected queued cancel failure")
	m, err := New(Options{Store: e1FailStore{Store: st, cancelErr: injected}, StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	row := session.Job{
		ID: "job_e1_probe5", Kind: "shell", Source: session.JobSourceHost, Workspace: t.TempDir(),
		Command: "true", State: session.JobQueued, RunnerID: m.RunnerID(), RunnerPID: os.Getpid(), CreatedAt: now,
	}
	if err := st.InsertJob(context.Background(), row, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := m.Close(); !errors.Is(err, injected) {
		t.Fatalf("Close with an uncancelled queued job: err=%v, want the injected failure", err)
	}
}

// TestE1Probe3WaitObservesExternalTerminal: a waiter that has read its job must return promptly once another
// writer records a terminal state, without waiting for its own deadline. The external write happens only
// after the waiter's read is observed through the store wrapper, so the wait is already in progress.
func TestE1Probe3WaitObservesExternalTerminal(t *testing.T) {
	st, err := session.Open(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	var armed atomic.Bool
	var jobID atomic.Value
	seen := make(chan struct{})
	var seenOnce sync.Once
	observed := e1ObserveStore{Store: st, onGet: func(id string) {
		if armed.Load() && id == jobID.Load() {
			seenOnce.Do(func() { close(seen) })
		}
	}}
	m, err := New(Options{Store: observed, StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	job, err := m.Submit(context.Background(), Spec{Command: "sleep 30", Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	jobID.Store(job.ID)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	for {
		row, err := st.GetJob(ctx, job.ID)
		if err != nil {
			t.Fatal(err)
		}
		if row.State == session.JobRunning && row.PID > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	armed.Store(true)
	type result struct {
		ended bool
		err   error
		took  time.Duration
	}
	done := make(chan result, 1)
	go func() {
		start := time.Now()
		_, ended, err := m.Wait(context.Background(), []string{job.ID}, 5*time.Second)
		done <- result{ended, err, time.Since(start)}
	}()
	select {
	case <-seen:
	case <-time.After(10 * time.Second):
		t.Fatal("no read of the job was observed")
	}
	now := time.Now().UTC()
	reason := "external terminal"
	moved, err := st.UpdateJob(context.Background(), job.ID, session.JobRunning, session.JobChange{
		State: session.JobCancelled, Error: &reason, FinishedAt: &now,
	})
	if err != nil || !moved {
		t.Fatalf("external terminal transition: moved=%t err=%v", moved, err)
	}
	r := <-done
	if r.err != nil || !r.ended || r.took > 4*time.Second {
		t.Fatalf("Wait on a job another writer ended: ended=%t err=%v after %s, want ended promptly", r.ended, r.err, r.took)
	}
}
