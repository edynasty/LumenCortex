package runtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
)

// A queued or running job keeps its session's worktree: a peer engine can neither remove it nor apply from it until
// the job is terminal, and the refusal happens before anything on disk changes.
func TestRetainedJobBlocksPeerWorktreeCleanup(t *testing.T) {
	engine, root := worktreeEngine(t)
	handle, identity := attachedSession(t, engine, "job worktree")
	ctx := context.Background()
	peer := openEngineAt(t, root)

	t.Run("running job", func(t *testing.T) {
		job, err := engine.SubmitJob(ctx, JobRequest{SessionID: handle.ID, Command: "sleep 90"})
		if err != nil {
			t.Fatal(err)
		}
		defer engine.CancelJob(ctx, job.ID)
		waitJobState(t, engine, job.ID, session.JobRunning, 20*time.Second)
		if _, err := peer.RemoveSessionWorktree(ctx, handle.ID, WorktreeCleanup{}); !errors.Is(err, ErrWorktreeBusy) {
			t.Fatalf("removal with a running job: %v, want ErrWorktreeBusy", err)
		}
		if _, err := peer.ApplySessionWorktree(ctx, handle.ID); !errors.Is(err, ErrWorktreeBusy) {
			t.Fatalf("apply with a running job: %v, want ErrWorktreeBusy", err)
		}
		if _, err := os.Stat(identity.Path); err != nil {
			t.Fatalf("worktree changed before the refusal: %v", err)
		}
		if _, err := engine.CancelJob(ctx, job.ID); err != nil {
			t.Fatal(err)
		}
		waitJobState(t, engine, job.ID, session.JobCancelled, 20*time.Second)
		if _, err := peer.RemoveSessionWorktree(ctx, handle.ID, WorktreeCleanup{}); err != nil {
			t.Fatalf("removal after the job ended: %v", err)
		}
	})

	t.Run("queued row", func(t *testing.T) {
		handle2, identity2 := attachedSession(t, engine, "queued worktree")
		now := time.Now().UTC()
		if err := engine.store.InsertJob(ctx, session.Job{ID: "job_q13_queued", Kind: "shell", Source: session.JobSourceHost,
			SessionID: handle2.ID, Workspace: identity2.Path, Command: "fixture-not-executed", State: session.JobQueued,
			RunnerID: "q13-fixture-runner", RunnerPID: os.Getpid(), CreatedAt: now}, 0, 0); err != nil {
			t.Fatal(err)
		}
		if _, err := peer.RemoveSessionWorktree(ctx, handle2.ID, WorktreeCleanup{}); !errors.Is(err, ErrWorktreeBusy) {
			t.Fatalf("removal with a queued row: %v, want ErrWorktreeBusy", err)
		}
		if _, err := os.Stat(identity2.Path); err != nil {
			t.Fatalf("worktree changed before the refusal: %v", err)
		}
	})
}

// The last write of a job can land after the first inspection, while its worktree is drained. The cleanup
// re-inspects under the same lease after the drain, so a discard authorized by the old digest is refused and the
// new bytes survive. The fixture is a disposable temporary worktree.
func TestCleanupRevalidatesDiscardAfterJobDrain(t *testing.T) {
	engine, _ := worktreeEngine(t)
	handle, identity := attachedSession(t, engine, "discard drain")
	ctx := context.Background()
	draft := filepath.Join(identity.Path, "draft.txt")
	if err := os.WriteFile(draft, []byte("first draft\n"), 0600); err != nil {
		t.Fatal(err)
	}
	in, err := engine.InspectSessionWorktree(ctx, handle.ID)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := engine.acquireRun(ctx, handle.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	discard := WorktreeCleanup{Discard: &WorktreeDiscard{ExpectHead: in.Head, ExpectStatusDigest: in.StatusDigest}}
	_, lease, err := engine.cleanupOwnedWorktree(ctx, handle.ID, discard, func(prepare func(context.Context) error, worktree func(context.Context) error) error {
		if err := prepare(ctx); err != nil {
			return err
		}
		if err := os.WriteFile(draft, []byte("new work written during drain\n"), 0600); err != nil {
			return err
		}
		return worktree(ctx)
	}, nil)
	if lease != nil {
		_ = lease.Release()
	}
	if !errors.Is(err, ErrDiscardStale) {
		t.Fatalf("discard after the drain: %v, want ErrDiscardStale", err)
	}
	got, readErr := os.ReadFile(draft)
	if readErr != nil || string(got) != "new work written during drain\n" {
		t.Fatalf("new work after the refused discard: %q %v", got, readErr)
	}
}
