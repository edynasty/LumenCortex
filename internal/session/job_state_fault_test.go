package session

import (
	"context"
	"strings"
	"testing"
	"time"
)

// One malformed enum on disk is not equivalent to an absent job. The foreign
// key, owner, run, other sessions and all other constraints remain real.
func TestInvalidJobStateIsConfinedToItsOwner(t *testing.T) {
	ctx := context.Background()
	s, child := reconcileFixture(t)
	x := settledFixture(t, s, child)
	before := transcriptRows(t, s, child)
	const bad = "job_invalid_state"
	j := jobRow(bad, JobCompleted, time.Now().Add(-time.Hour))
	j.SessionID, j.RunID, j.Workspace = child, "run1", t.TempDir()
	if err := s.InsertJob(ctx, j, 0, 0); err != nil {
		t.Fatal(err)
	}
	j.ID, j.State, j.CreatedAt = "job_recent", JobOutcomeUnknown, time.Now()
	if err := s.InsertJob(ctx, j, 0, 0); err != nil {
		t.Fatal(err)
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn.ExecContext(ctx, `PRAGMA ignore_check_constraints=ON; UPDATE jobs SET state='damaged' WHERE job_id='job_invalid_state'; PRAGMA ignore_check_constraints=OFF`)
	conn.Close()
	if err != nil {
		t.Fatal(err)
	}
	check := func(t *testing.T, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), bad) {
			t.Fatalf("expected storage error identifying %s; got %v", bad, err)
		}
	}
	t.Run("read", func(t *testing.T) { _, err := s.GetJob(ctx, bad); check(t, err) })
	t.Run("run_gate", func(t *testing.T) { _, err := s.ActiveJobsForRun(ctx, j.RunID); check(t, err) })
	t.Run("bounded_session_index", func(t *testing.T) {
		_, err := s.ListJobs(ctx, JobFilter{SessionID: child, States: []string{JobOutcomeUnknown}, Limit: 1})
		check(t, err)
	})
	t.Run("reconciliation", func(t *testing.T) {
		r, err := s.ReconcileNativeChild(ctx, "p", child)
		check(t, err)
		if r.Decision != "" {
			t.Fatalf("unexpected decision %q", r.Decision)
		}
		if err := s.ReconcileOnOpen(ctx, child); err != nil {
			t.Fatalf("one bad job blocked database open: %v", err)
		}
		checkReconcileState(t, s, child, "running", RequestAdmitted, OutcomeAdmitted, x.PreRef, before)
	})
	t.Run("workspace", func(t *testing.T) {
		_, err := s.WorkspaceHasActiveJob(ctx, func(workspace string) bool { return workspace == j.Workspace })
		check(t, err)
	})
	t.Run("other_run", func(t *testing.T) {
		rows, err := s.ActiveJobsForRun(ctx, "other_run")
		if err != nil || len(rows) != 0 {
			t.Fatalf("unrelated run affected: %+v %v", rows, err)
		}
	})
	t.Run("delete", func(t *testing.T) {
		_, _, err := s.BeginPrivacyDeletion(ctx, []string{child})
		check(t, err)
		if _, err := s.Get(ctx, child); err != nil {
			t.Fatal(err)
		}
	})
}
