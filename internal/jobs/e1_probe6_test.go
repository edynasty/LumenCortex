//go:build !windows

package jobs

import (
	"context"
	"database/sql"
	"fmt"
	"syscall"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
)

// e1ActiveSnapshotStore returns a fixed active-job snapshot from ListJobs, the way a caller that read the rows
// before another writer moved one of them would see them. Every other call goes to the real store.
type e1ActiveSnapshotStore struct {
	*session.Store
	snapshot []session.Job
}

func (s e1ActiveSnapshotStore) ListJobs(ctx context.Context, filter session.JobFilter) ([]session.Job, error) {
	if filter.SessionID != "" {
		return s.snapshot, nil
	}
	return s.Store.ListJobs(ctx, filter)
}

// TestE1Probe6CancelSessionStopsLiveSiblingPastAnUnknownOne: a session with two running jobs. Another writer
// moves the first to outcome_unknown after the snapshot is taken. The healthy sibling must still be stopped
// and counted exactly once, and CancelSession must report the unknown outcome.
func TestE1Probe6CancelSessionStopsLiveSiblingPastAnUnknownOne(t *testing.T) {
	for _, phase := range []string{"lost_queued_cas", "after_request"} {
		t.Run(phase, func(t *testing.T) { e1CancelSibling(t, phase) })
	}
}

func e1CancelSibling(t *testing.T, phase string) {
	_, store, dir := newManager(t, defaultLimits())
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	if err := store.Create(ctx, session.Session{ID: "session_e1_probe6", Goal: "probe6"}); err != nil {
		t.Fatal(err)
	}
	owner, err := New(Options{Store: store, StateDir: dir, Limits: func() config.Execution { return defaultLimits() }})
	if err != nil {
		t.Fatal(err)
	}
	if err := owner.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close() })
	spec := Spec{Command: "exec sleep 30", Workspace: t.TempDir(), SessionID: "session_e1_probe6", RunID: "run_e1_probe6"}
	var ids []string
	for range 2 {
		job, err := owner.Submit(ctx, spec)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, job.ID)
	}
	var pids []int
	for _, id := range ids {
		for {
			row, err := store.GetJob(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if row.State == session.JobRunning && row.PID > 0 {
				pids = append(pids, row.PID)
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	var snapshot []session.Job
	for _, id := range ids {
		row, err := store.GetJob(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		snapshot = append(snapshot, row)
	}
	reason := "owner could not confirm"
	now := time.Now().UTC()
	lose := func(id string) {
		if id != ids[0] {
			return
		}
		moved, err := store.UpdateJob(ctx, id, session.JobRunning, session.JobChange{State: session.JobOutcomeUnknown, Error: &reason, FinishedAt: &now})
		if err != nil || !moved {
			t.Fatalf("external unknown transition: moved=%t err=%v", moved, err)
		}
	}
	probe := e1ActiveSnapshotStore{Store: store, snapshot: snapshot}
	if phase == "lost_queued_cas" {
		snapshot[0].State = session.JobQueued
		lose(ids[0])
	} else {
		db, err := sql.Open("sqlite3", store.Path())
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		// Commit the unconfirmed outcome in the request transaction, before the
		// owner can observe the flag or the canceller starts its waits.
		_, err = db.Exec(fmt.Sprintf(`CREATE TRIGGER e1_unknown AFTER UPDATE OF cancel_requested ON jobs
			WHEN NEW.job_id='%s' BEGIN UPDATE jobs SET state='outcome_unknown',error='unknown after request' WHERE job_id=NEW.job_id; END`, ids[0]))
		if err != nil {
			t.Fatal(err)
		}
	}
	canceller, err := New(Options{Store: probe, StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = canceller.Close() })
	n, err := canceller.CancelSession(ctx, "session_e1_probe6")
	if err == nil || n != 1 {
		t.Fatalf("CancelSession moved=%d err=%v, want one confirmed stop and one unknown", n, err)
	}
	// The healthy sibling (ids[1]) was running when the snapshot was taken and has an owner that can act, so
	// CancelSession must have stopped it before returning.
	if syscall.Kill(pids[1], 0) == nil {
		t.Fatalf("healthy sibling process %d still alive when CancelSession returned", pids[1])
	}
}
