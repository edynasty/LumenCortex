package runtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
)

func TestRefusedHostDeleteLeavesJobWorktreeAndSessionIntact(t *testing.T) {
	engine, root := worktreeEngine(t)
	handle, identity := attachedSession(t, engine, "refused delete")
	ctx := context.Background()
	// A queued row without a worker is stable: a delete would have to cancel it, but this fixture
	// never starts a command. The checkout and branch are real temporary Git resources.
	job := session.Job{ID: "job_host_delete", Kind: "shell", Source: session.JobSourceHost,
		SessionID: handle.ID, Workspace: identity.Path, Command: "unused", State: session.JobQueued,
		RunnerID: "delete-test-fixture", RunnerPID: os.Getpid(), CreatedAt: time.Now().UTC()}
	if err := engine.store.InsertJob(ctx, job, 0, 0); err != nil {
		t.Fatal(err)
	}
	refused := errors.New("host grant replaced")
	// While the checkout directory exists on disk, Sol Option A refuses pre-effect before entering the Host guard.
	if _, err := engine.DeleteHostSession(ctx, handle.ID, WorktreeCleanup{}, func(context.Context, func() error) error {
		return refused
	}); !errors.Is(err, ErrWorktreeAutoMoveUnsupported) {
		t.Fatalf("delete over existing checkout: %v, want ErrWorktreeAutoMoveUnsupported", err)
	}
	if row, err := engine.store.GetJob(ctx, job.ID); err != nil || row.State != session.JobQueued || row.CancelRequested {
		t.Fatalf("refused delete changed the job: %+v, %v", row, err)
	}
	if !pathExists(identity.Path) || !branchExists(root, identity.Branch) {
		t.Fatal("refused delete removed the worktree or its branch")
	}
	// After only the directory is removed while Git registration remains, pre-effect refusal fires before Host guard.
	if err := os.RemoveAll(identity.Path); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.DeleteHostSession(ctx, handle.ID, WorktreeCleanup{}, func(context.Context, func() error) error {
		return refused
	}); !errors.Is(err, ErrWorktreeRegistrationPending) {
		t.Fatalf("delete with pending registration: %v, want ErrWorktreeRegistrationPending", err)
	}
	// After resolving the Git worktree registration locally, a revoked Host guard refuses before job cancel or branch deletion.
	gitIn(t, root, "worktree", "prune", "--expire", "now")
	if _, err := engine.DeleteHostSession(ctx, handle.ID, WorktreeCleanup{}, func(context.Context, func() error) error {
		return refused
	}); !errors.Is(err, refused) {
		t.Fatalf("delete was not refused by Host guard: %v", err)
	}
	if row, err := engine.store.GetJob(ctx, job.ID); err != nil || row.State != session.JobQueued || row.CancelRequested {
		t.Fatalf("refused delete changed the job: %+v, %v", row, err)
	}
	if !branchExists(root, identity.Branch) {
		t.Fatal("refused delete removed the worktree's branch")
	}
	if _, _, err := engine.Session(ctx, handle.ID); err != nil {
		t.Fatalf("refused delete changed the session: %v", err)
	}
	if n := countRows(t, engine, `SELECT count(*) FROM source_fences WHERE scope_ref = ?`, handle.ID); n != 0 {
		t.Fatalf("refused delete wrote %d fences", n)
	}
}

func TestAdmittedHostDeleteCommitsItsEffectsBeforePurge(t *testing.T) {
	engine, root := worktreeEngine(t)
	handle, identity := attachedSession(t, engine, "admitted delete")
	ctx := context.Background()
	job := session.Job{ID: "job_host_delete", Kind: "shell", Source: session.JobSourceHost,
		SessionID: handle.ID, Workspace: identity.Path, Command: "unused", State: session.JobQueued,
		RunnerID: "delete-test-fixture", RunnerPID: os.Getpid(), CreatedAt: time.Now().UTC()}
	if err := engine.store.InsertJob(ctx, job, 0, 0); err != nil {
		t.Fatal(err)
	}
	// User disposes of the checkout directory and Git registration locally before admitted Host delete completes job cancel, branch delete, and purge.
	gitIn(t, root, "worktree", "remove", "--force", identity.Path)
	result, err := engine.DeleteHostSession(ctx, handle.ID, WorktreeCleanup{}, func(_ context.Context, effect func() error) error {
		if n := countRows(t, engine, `SELECT count(*) FROM source_fences WHERE scope_ref = ?`, handle.ID); n != 0 {
			t.Fatalf("entered effect with %d existing fences", n)
		}
		if err := effect(); err != nil {
			return err
		}
		if row, err := engine.store.GetJob(ctx, job.ID); err != nil || row.State != session.JobCancelled {
			t.Fatalf("effect released before cancelling its job: %+v, %v", row, err)
		}
		if pathExists(identity.Path) || branchExists(root, identity.Branch) {
			t.Fatal("effect released before removing its branch")
		}
		if states := privacyStates(t, engine, handle.ID); !slices.Equal(states, []string{"cleanup_pending"}) {
			t.Fatalf("effect released without the durable purge handoff: %v", states)
		}
		return nil
	})
	if err != nil || result.Worktree.DirectoryRemoved || !result.Worktree.BranchDeleted {
		t.Fatalf("delete: %+v, %v", result, err)
	}
	if states := privacyStates(t, engine, handle.ID); !slices.Equal(states, []string{"cleaned"}) {
		t.Fatalf("purge did not settle the admitted deletion: %v", states)
	}
}

func TestHostRetryOfPendingDeleteMustAuthorizePurgeButCoreOpenDoesNot(t *testing.T) {
	workspace := t.TempDir()
	engine, err := Open(Options{Workspace: workspace})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = engine.Close() })
	handle := newTestSession(t, engine, privacySentinel)
	ctx := context.Background()
	if _, _, err := engine.store.BeginPrivacyDeletion(ctx, []string{handle.ID}); err != nil {
		t.Fatal(err)
	}

	refused := errors.New("host grant replaced")
	if _, err := engine.DeleteHostSession(ctx, handle.ID, WorktreeCleanup{}, func(context.Context, func() error) error {
		return refused
	}); !errors.Is(err, refused) {
		t.Fatalf("fresh Host retry was not refused: %v", err)
	}
	if states := privacyStates(t, engine, handle.ID); !slices.Equal(states, []string{"cleanup_pending"}) {
		t.Fatalf("refused Host retry changed the committed obligation: %v", states)
	}
	if _, err := engine.store.Get(ctx, handle.ID); err != nil {
		t.Fatalf("refused Host retry erased the session row: %v", err)
	}

	t.Run("authorized retry", func(t *testing.T) {
		other := newTestSession(t, engine, "pending Host retry")
		if _, _, err := engine.store.BeginPrivacyDeletion(ctx, []string{other.ID}); err != nil {
			t.Fatal(err)
		}
		if _, err := engine.DeleteHostSession(ctx, other.ID, WorktreeCleanup{}, func(_ context.Context, effect func() error) error {
			if err := effect(); err != nil {
				return err
			}
			if states := privacyStates(t, engine, other.ID); !slices.Equal(states, []string{"cleaned"}) {
				t.Fatalf("retry effect released before its purge: %v", states)
			}
			return nil
		}); err != nil {
			t.Fatalf("admitted retry: %v", err)
		}
	})

	if err := engine.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(Options{Workspace: workspace})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if states := privacyStates(t, reopened, handle.ID); !slices.Equal(states, []string{"cleaned"}) {
		t.Fatalf("Core Open did not finish the durable deletion: %v", states)
	}
	if _, err := reopened.store.Get(ctx, handle.ID); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("Core Open did not erase the session: %v", err)
	}
	if found := sentinelAtRest(t, reopened.store.Path()); len(found) != 0 {
		t.Fatalf("the deleted content is still at rest in %v", found)
	}
	if _, err := os.Stat(filepath.Join(reopened.runDir(), handle.ID+".lock")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Core Open left the deleted session's run lock: %v", err)
	}
}
