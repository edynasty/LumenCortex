package jobs

import (
	"context"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
)

// WaitRevoked reconciles a running job whose owner is confirmed dead: the job is outcome_unknown, and the
// revocation reports it as unconfirmed rather than as a stopped job.
func TestWaitRevokedReportsDeadOwnerAsUnknown(t *testing.T) {
	manager, store, _ := newManager(t, defaultLimits())
	workspace := t.TempDir()
	e1InsertForeignRunning(t, store, workspace, "job_wr_dead", "runner_wr_dead", e1DeadRunnerPID(t))
	err := manager.WaitRevoked(context.Background(), []string{"job_wr_dead"})
	if err == nil || !strings.Contains(err.Error(), session.JobOutcomeUnknown) {
		t.Fatalf("WaitRevoked on a dead owner: %v, want an outcome_unknown report", err)
	}
	if row, rowErr := store.GetJob(context.Background(), "job_wr_dead"); rowErr != nil || row.State != session.JobOutcomeUnknown {
		t.Fatalf("row after WaitRevoked: %+v %v", row, rowErr)
	}
}
