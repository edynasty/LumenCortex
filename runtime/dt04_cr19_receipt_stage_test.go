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

// Workpack D: DeleteSession / RemoveSessionWorktree failures MUST be classified strictly by
// execution stage and actual side effects, NEVER by error type alone.
func TestCR19CleanupErrorStageAndSideEffectClassification(t *testing.T) {
	ctx := context.Background()

	t.Run("1_first_plan_refusal_is_provably_pre_effect", func(t *testing.T) {
		engine, _, handle, _ := ignoredWorktree(t)
		_, err := engine.DeleteSession(ctx, handle.ID, WorktreeCleanup{KeepBranch: true})
		refusal(t, err, ErrWorktreeIgnored)
		cls := ClassifyCleanupError(err)
		if cls.Stage != DeleteStagePreflight || cls.SideEffectStarted || !cls.ProvablyPreEffect {
			t.Fatalf("first-plan refusal must be provably pre-effect: %+v", cls)
		}
		// Same error sentinel (ErrWorktreeChanged) in preflight must be provably pre-effect.
		_, err = engine.DeleteSession(ctx, handle.ID, WorktreeCleanup{
			KeepBranch: true,
			Expect:     &WorktreeExpectation{Head: "deadbeef", StatusDigest: "sha256:bad"},
		})
		refusal(t, err, ErrWorktreeChanged)
		cls = ClassifyCleanupError(err)
		if cls.Stage != DeleteStagePreflight || cls.SideEffectStarted || !cls.ProvablyPreEffect {
			t.Fatalf("preflight ErrWorktreeChanged must be provably pre-effect: %+v", cls)
		}
	})

	t.Run("2_post_job_cancel_replan_refusal_is_outcome_unknown_not_pre_effect", func(t *testing.T) {
		engine, _, handle, identity := ignoredWorktree(t)
		in := inspect(t, engine, handle.ID)
		// Insert an active/queued job owned by this session so CancelSession cancels >=1 job.
		now := time.Now().UTC()
		if err := engine.store.InsertJob(ctx, session.Job{
			ID:        "job_cr19_stage_cancel",
			Kind:      "shell",
			Source:    session.JobSourceHost,
			SessionID: handle.ID,
			Workspace: identity.Path,
			Command:   "sleep 60",
			State:     session.JobQueued,
			RunnerID:  "cr19-stage-runner",
			RunnerPID: os.Getpid(),
			CreatedAt: now,
		}, 0, 0); err != nil {
			t.Fatal(err)
		}
		// Mutate the checkout right after job cancel via a wrapper guard? Even simpler:
		// CancelSession runs inside DeleteHostSession's guard; wait: mutate via a Discard+Expect
		// where the checkout changes during CancelSession? Even cleaner: mutate inside guard
		// before effect? No, before effect runs before CancelSession! Let's use a real file change
		// after CancelSession by cancelling a queued job AND failing at executeCleanup OR testing
		// the exact post-job-cancel replan path directly!
		// Wait: with a queued job, CancelSession cancels it (n=1), then worktree(ctx) runs;
		// if we inject a change at testHookAfterStopServices, executeCleanup runs -> SideEffectStarted=true!
		// And to test replan specifically with cancelledJobs > 0:
		// Suppose we have a second test using a real queued job + testHookQuarantined!
		engine.testHookAfterStopServices = func(path string) {
			_ = os.WriteFile(filepath.Join(path, ".env"), []byte("TOKEN=mutated_after_cancel\n"), 0o600)
		}
		t.Cleanup(func() { engine.testHookAfterStopServices = nil })

		_, err := engine.DeleteSession(ctx, handle.ID, confirmed(in))
		refusal(t, err, ErrWorktreeChanged)
		cls := ClassifyCleanupError(err)
		if cls.ProvablyPreEffect || !cls.SideEffectStarted || cls.Stage != DeleteStageExecuteCleanup {
			t.Fatalf("same ErrWorktreeChanged after job cancel + service stop must NOT be pre-effect: %+v", cls)
		}

		// Sub-case 2b: CancelSession cancels >=1 job of this session, then replan fails in
		// checkWorkspaceJobs (peer job still uses worktree) -> Stage=replan MUST still be SideEffectStarted=true!
		h2, id2 := attachedSession(t, engine, "replan after cancel")
		peer := newTestSession(t, engine, "peer job owner")
		if err := engine.store.InsertJob(ctx, session.Job{
			ID:        "job_cr19_own_cancel",
			Kind:      "shell",
			Source:    session.JobSourceHost,
			SessionID: h2.ID,
			Workspace: id2.Path,
			Command:   "sleep 60",
			State:     session.JobQueued,
			RunnerID:  "cr19-stage-runner",
			RunnerPID: os.Getpid(),
			CreatedAt: now,
		}, 0, 0); err != nil {
			t.Fatal(err)
		}
		if err := engine.store.InsertJob(ctx, session.Job{
			ID:        "job_cr19_peer_busy",
			Kind:      "shell",
			Source:    session.JobSourceHost,
			SessionID: peer.ID,
			Workspace: id2.Path,
			Command:   "sleep 60",
			State:     session.JobQueued,
			RunnerID:  "cr19-stage-runner",
			RunnerPID: os.Getpid(),
			CreatedAt: now,
		}, 0, 0); err != nil {
			t.Fatal(err)
		}
		_, err = engine.DeleteSession(ctx, h2.ID, WorktreeCleanup{})
		if !errors.Is(err, ErrWorktreeBusy) {
			t.Fatalf("want ErrWorktreeBusy on peer job, got %v", err)
		}
		cls = ClassifyCleanupError(err)
		if cls.Stage != DeleteStageReplan || !cls.SideEffectStarted || cls.ProvablyPreEffect {
			t.Fatalf("replan failure after cancelling >=1 job must be SideEffectStarted=true: %+v", cls)
		}
	})

	t.Run("3_quarantine_verify_failure_is_not_pre_effect_despite_WorktreeChanged", func(t *testing.T) {
		engine, _, handle, identity := ignoredWorktree(t)
		in := inspect(t, engine, handle.ID)
		withQuarantineHook(t, func(_, quarantine string) {
			_ = os.WriteFile(filepath.Join(quarantine, ".env"), []byte("TOKEN=race_in_quarantine\n"), 0o600)
		})
		_, err := engine.DeleteSession(ctx, handle.ID, confirmed(in))
		refusal(t, err, ErrWorktreeChanged)
		cls := ClassifyCleanupError(err)
		if cls.Stage != DeleteStageExecuteCleanup || !cls.SideEffectStarted || cls.ProvablyPreEffect || cls.QuarantineKept {
			t.Fatalf("quarantine verify failure with successful moveBack: %+v", cls)
		}
		if got := readFile(t, filepath.Join(identity.Path, ".env")); got != "TOKEN=race_in_quarantine\n" {
			t.Fatalf("checkout was not moved back: %q", got)
		}
	})

	t.Run("4_move_back_failure_sets_QuarantineKept_and_not_pre_effect", func(t *testing.T) {
		engine, _, handle, identity := ignoredWorktree(t)
		in := inspect(t, engine, handle.ID)
		withQuarantineHook(t, func(bound, quarantine string) {
			_ = os.WriteFile(filepath.Join(quarantine, ".env"), []byte("TOKEN=changed\n"), 0o600)
			// Recreate bound path so moveBack fails with ErrWorktreeOwnership!
			_ = os.MkdirAll(bound, 0o755)
			_ = os.WriteFile(filepath.Join(bound, "new.txt"), []byte("new\n"), 0o600)
		})
		_, err := engine.DeleteSession(ctx, handle.ID, confirmed(in))
		if !errors.Is(err, ErrWorktreeChanged) || !errors.Is(err, ErrWorktreeOwnership) {
			t.Fatalf("want ErrWorktreeChanged + ErrWorktreeOwnership, got %v", err)
		}
		cls := ClassifyCleanupError(err)
		if cls.Stage != DeleteStageExecuteCleanup || !cls.SideEffectStarted || !cls.QuarantineKept || cls.ProvablyPreEffect {
			t.Fatalf("move-back failure classification wrong: %+v", cls)
		}
		if got := readFile(t, filepath.Join(identity.Path, "new.txt")); got != "new\n" {
			t.Fatalf("recreated bound path was modified: %q", got)
		}
	})

	t.Run("5_post_directory_removal_branch_failure_sets_DirectoryRemoved_and_Quarantined", func(t *testing.T) {
		engine, root := worktreeEngine(t)
		handle, identity := attachedSession(t, engine, "branch cas fail")
		// After directory is vaulted and pruned, advance the branch tip right before GitDeleteBranchAt
		// or check out the branch elsewhere? Even simpler: check out a second worktree on a detached
		// commit, or mutate refs/heads/<branch> right when testHookAfterVaultMove fires!
		engine.testHookAfterVaultMove = func(_ string) {
			// Advance refs/heads/<branch> to a new commit so GitDeleteBranchAt CAS fails after vaulting!
			emptyTree := gitIn(t, root, "rev-parse", "HEAD^{tree}")
			newCommit := gitIn(t, root, "commit-tree", emptyTree, "-p", gitIn(t, root, "rev-parse", identity.Branch), "-m", "concurrent tip move")
			gitIn(t, root, "update-ref", "refs/heads/"+identity.Branch, newCommit)
		}
		t.Cleanup(func() { engine.testHookAfterVaultMove = nil })

		_, err := engine.DeleteSession(ctx, handle.ID, WorktreeCleanup{})
		if err == nil {
			t.Fatal("expected branch CAS delete failure")
		}
		cls := ClassifyCleanupError(err)
		if cls.Stage != DeleteStageExecuteCleanup || !cls.SideEffectStarted || !cls.DirectoryRemoved || !cls.Quarantined || cls.ProvablyPreEffect {
			t.Fatalf("post-dir-removal branch failure classification wrong: %+v (err=%v)", cls, err)
		}
		if !branchExists(root, identity.Branch) {
			t.Fatal("branch whose tip moved must be kept")
		}
	})

	t.Run("6_purge_failure_sets_PrivacyFenced_for_cleanup_pending", func(t *testing.T) {
		engine, _ := worktreeEngine(t)
		handle, _ := attachedSession(t, engine, "purge interrupted")
		pctx, cancel := context.WithCancel(ctx)
		testHookPurgeStep = func() {
			cancel()
		}
		t.Cleanup(func() { testHookPurgeStep = nil })

		_, err := engine.DeleteSession(pctx, handle.ID, WorktreeCleanup{})
		if err == nil {
			t.Fatal("expected purge cancellation error")
		}
		cls := ClassifyCleanupError(err)
		if cls.Stage != DeleteStagePurge || !cls.SideEffectStarted || !cls.PrivacyFenced || !cls.DirectoryRemoved || !cls.Quarantined || cls.ProvablyPreEffect {
			t.Fatalf("purge failure classification wrong: %+v (err=%v)", cls, err)
		}
		// Retry converges cleanly!
		res, err := engine.DeleteSession(ctx, handle.ID, WorktreeCleanup{})
		if err != nil || res.SessionID != handle.ID {
			t.Fatalf("retry of cleanup_pending deletion failed: %+v %v", res, err)
		}
	})

	t.Run("7_host_guard_rejection_before_effect_is_provably_pre_effect", func(t *testing.T) {
		engine, _ := worktreeEngine(t)
		handle, _ := attachedSession(t, engine, "guard reject")
		denied := errors.New("grant revoked before admission")
		_, err := engine.DeleteHostSession(ctx, handle.ID, WorktreeCleanup{}, func(context.Context, func() error) error {
			return denied
		})
		if !errors.Is(err, denied) {
			t.Fatalf("want guard denial, got %v", err)
		}
		cls := ClassifyCleanupError(err)
		if cls.Stage != DeleteStagePreflight || cls.SideEffectStarted || !cls.ProvablyPreEffect {
			t.Fatalf("pre-admission guard rejection must be pre-effect: %+v", cls)
		}
	})

	t.Run("8_unclassified_error_fails_closed", func(t *testing.T) {
		cls := ClassifyCleanupError(ErrWorktreeChanged)
		if cls.ProvablyPreEffect || !cls.SideEffectStarted {
			t.Fatalf("bare unwrapped sentinel must fail closed (never infer pre-effect from error type): %+v", cls)
		}
	})
}
