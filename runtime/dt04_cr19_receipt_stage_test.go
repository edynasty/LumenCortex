package runtime

import (
	"context"
	"errors"
	"os"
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
		engine, _ := worktreeEngine(t)
		now := time.Now().UTC()

		// Sub-case 2a: User removed checkout directory locally, CancelSession cancels >=1 job of this session,
		// then replan fails in checkWorkspaceJobs (peer job still uses worktree) -> Stage=replan MUST be SideEffectStarted=true!
		h2, id2 := attachedSession(t, engine, "replan after cancel")
		if err := os.RemoveAll(id2.Path); err != nil {
			t.Fatal(err)
		}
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
		_, err := engine.DeleteSession(ctx, h2.ID, WorktreeCleanup{})
		if !errors.Is(err, ErrWorktreeBusy) {
			t.Fatalf("want ErrWorktreeBusy on peer job, got %v", err)
		}
		cls := ClassifyCleanupError(err)
		if cls.Stage != DeleteStageReplan || !cls.SideEffectStarted || cls.ProvablyPreEffect {
			t.Fatalf("replan failure after cancelling >=1 job must be SideEffectStarted=true: %+v", cls)
		}
	})

	t.Run("3_existing_checkout_auto_move_refusal_is_provably_pre_effect", func(t *testing.T) {
		engine, _, handle, identity := ignoredWorktree(t)
		in := inspect(t, engine, handle.ID)
		_, err := engine.DeleteSession(ctx, handle.ID, confirmed(in))
		refusal(t, err, ErrWorktreeAutoMoveUnsupported)
		cls := ClassifyCleanupError(err)
		if cls.Stage != DeleteStagePreflight || cls.SideEffectStarted || !cls.ProvablyPreEffect || cls.QuarantineKept {
			t.Fatalf("Sol Option A auto-move refusal must be ProvablyPreEffect=true: %+v", cls)
		}
		if got := readFile(t, identity.Path+"/.env"); got != "TOKEN=local\n" {
			t.Fatalf("checkout modified: %q", got)
		}
	})

	t.Run("4_post_prune_branch_failure_sets_SideEffectStarted_and_DirectoryRemoved_false", func(t *testing.T) {
		engine, root := worktreeEngine(t)
		handle, identity := attachedSession(t, engine, "branch cas fail")
		if err := os.RemoveAll(identity.Path); err != nil {
			t.Fatal(err)
		}
		// After preflight planning, advance refs/heads/<branch> at service-stop boundary so GitDeleteBranchAt CAS fails.
		engine.testHookAfterStopServices = func(_ string) {
			emptyTree := gitIn(t, root, "rev-parse", "HEAD^{tree}")
			newCommit := gitIn(t, root, "commit-tree", emptyTree, "-p", gitIn(t, root, "rev-parse", identity.Branch), "-m", "concurrent tip move")
			gitIn(t, root, "update-ref", "refs/heads/"+identity.Branch, newCommit)
		}
		t.Cleanup(func() { engine.testHookAfterStopServices = nil })

		_, err := engine.DeleteSession(ctx, handle.ID, WorktreeCleanup{})
		if err == nil {
			t.Fatal("expected branch CAS delete failure")
		}
		cls := ClassifyCleanupError(err)
		if cls.Stage != DeleteStageExecuteCleanup || !cls.SideEffectStarted || cls.DirectoryRemoved || cls.Quarantined || cls.ProvablyPreEffect {
			t.Fatalf("post-prune branch failure classification wrong: %+v (err=%v)", cls, err)
		}
		if !branchExists(root, identity.Branch) {
			t.Fatal("branch whose tip moved must be kept")
		}
	})

	t.Run("5_purge_failure_sets_PrivacyFenced_for_cleanup_pending_after_local_dir_removal", func(t *testing.T) {
		engine, _ := worktreeEngine(t)
		handle, identity := attachedSession(t, engine, "purge interrupted")
		if err := os.RemoveAll(identity.Path); err != nil {
			t.Fatal(err)
		}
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
		if cls.Stage != DeleteStagePurge || !cls.SideEffectStarted || !cls.PrivacyFenced || cls.DirectoryRemoved || cls.Quarantined || cls.ProvablyPreEffect {
			t.Fatalf("purge failure classification wrong: %+v (err=%v)", cls, err)
		}
		// Retry converges cleanly!
		res, err := engine.DeleteSession(ctx, handle.ID, WorktreeCleanup{})
		if err != nil || res.SessionID != handle.ID || res.Worktree.DirectoryRemoved {
			t.Fatalf("retry of cleanup_pending deletion failed: %+v %v", res, err)
		}
	})

	t.Run("7_host_guard_rejection_before_effect_is_provably_pre_effect", func(t *testing.T) {
		engine, _ := worktreeEngine(t)
		handle, identity := attachedSession(t, engine, "guard reject")
		if err := os.RemoveAll(identity.Path); err != nil {
			t.Fatal(err)
		}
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
