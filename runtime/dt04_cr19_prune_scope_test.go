package runtime

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
)

// pruneScopeFixture builds a real Git repository containing all five worktrees required by
// DT04-CR-19 SOL-CR19-SCOPE-01 / OPUS-SCOPE-01 regression verification:
//  1. Main worktree (root)
//  2. Target Core Session worktree (target, targetWT)
//  3. Another Core Session with a missing checkout (otherCore, otherCoreWT)
//  4. Unrelated detached user worktree with an unpushed commit and missing directory (userDetached, userCommit)
//  5. Locked user worktree with missing directory (userLocked)
type pruneScopeFixture struct {
	engine       *Engine
	root         string
	target       *SessionHandle
	targetWT     SessionRuntime
	otherCore    *SessionHandle
	otherCoreWT  SessionRuntime
	userDetached string
	userCommit   string
	userLocked   string
}

func newPruneScopeFixture(t *testing.T) *pruneScopeFixture {
	t.Helper()
	engine, root := worktreeEngine(t)
	target, targetWT := attachedSession(t, engine, "prune-scope target")
	otherCore, otherCoreWT := attachedSession(t, engine, "other core session")

	userDetached := filepath.Join(t.TempDir(), "user-detached")
	gitIn(t, root, "worktree", "add", "--detach", userDetached, "HEAD")
	commitIn(t, userDetached, "only-here.txt", "unrelated detached history\n")
	userCommit := gitIn(t, userDetached, "rev-parse", "HEAD")

	userLocked := filepath.Join(t.TempDir(), "user-locked")
	gitIn(t, root, "worktree", "add", "--detach", userLocked, "HEAD")
	gitIn(t, root, "worktree", "lock", userLocked)

	// Make the unrelated worktrees and the other Core session missing on disk while keeping their registrations.
	for _, p := range []string{otherCoreWT.Path, userDetached, userLocked} {
		if err := os.RemoveAll(p); err != nil {
			t.Fatal(err)
		}
	}

	f := &pruneScopeFixture{
		engine:       engine,
		root:         root,
		target:       target,
		targetWT:     targetWT,
		otherCore:    otherCore,
		otherCoreWT:  otherCoreWT,
		userDetached: userDetached,
		userCommit:   userCommit,
		userLocked:   userLocked,
	}
	f.requireRegistrations(t, root, targetWT.Path, otherCoreWT.Path, userDetached, userLocked)
	f.requireDetachedReachable(t)
	return f
}

func (f *pruneScopeFixture) registrationPaths(t *testing.T) []string {
	t.Helper()
	wts, err := f.engine.repo.GitWorktrees(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, 0, len(wts))
	for _, wt := range wts {
		out = append(out, wt.Path)
	}
	return out
}

func (f *pruneScopeFixture) hasRegistration(t *testing.T, wantPath string) bool {
	t.Helper()
	for _, p := range f.registrationPaths(t) {
		if sameDirectory(p, wantPath) {
			return true
		}
	}
	return false
}

func (f *pruneScopeFixture) requireRegistrations(t *testing.T, wantPaths ...string) {
	t.Helper()
	got := f.registrationPaths(t)
	for _, want := range wantPaths {
		if !f.hasRegistration(t, want) {
			t.Fatalf("missing expected git worktree registration %s in %v", want, got)
		}
	}
}

func (f *pruneScopeFixture) requireDetachedReachable(t *testing.T) {
	t.Helper()
	wts, err := f.engine.repo.GitWorktrees(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, wt := range wts {
		if sameDirectory(wt.Path, f.userDetached) && wt.Detached && wt.Head == f.userCommit {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("unrelated detached registration/HEAD %s (%s) disappeared", f.userDetached, f.userCommit)
	}
	cmd := exec.Command("git", "fsck", "--unreachable", "--no-reflogs", "--no-progress")
	cmd.Dir = f.root
	out, _ := cmd.CombinedOutput()
	if strings.Contains(string(out), f.userCommit) {
		t.Fatalf("unrelated detached commit %s became unreachable (gc-eligible): %s", f.userCommit, string(out))
	}
}

// resolveOnlyTargetRegistration disposes of the target checkout and its Git registration alone,
// without executing repository-wide `git worktree prune`, leaving all unrelated registrations intact.
func resolveOnlyTargetRegistration(t *testing.T, root, targetPath string) {
	t.Helper()
	gitIn(t, root, "worktree", "remove", "--force", targetPath)
}

// Scenario A: Delete target while its checkout is absent and its Git worktree registration still exists.
// Must refuse pre-effect with ErrWorktreeRegistrationPending, preserve Session/binding/branch/all
// registrations/detached commit reachability, and skip job cancellation, service shutdown, and fencing.
func TestCR19PruneScope_A_DeleteRefusesPreEffectWhileRegistrationExists(t *testing.T) {
	ctx := context.Background()
	f := newPruneScopeFixture(t)

	// Remove only the target directory on disk; leave its Git registration in place.
	if err := os.RemoveAll(f.targetWT.Path); err != nil {
		t.Fatal(err)
	}

	in, err := f.engine.InspectSessionWorktree(ctx, f.target.ID)
	if err != nil || in.Exists || !in.Registered || !in.BranchExists {
		t.Fatalf("setup: want target absent+registered+branchExists, got %+v, %v", in, err)
	}

	// Track service shutdown to prove no side effect runs before refusal.
	servicesStopped := false
	f.engine.testHookAfterStopServices = func(string) { servicesStopped = true }
	defer func() { f.engine.testHookAfterStopServices = nil }()

	// Seed a queued background job on target to prove no job cancellation occurs before refusal.
	jobID := "job_prune_scope_pre_effect"
	if err := f.engine.store.InsertJob(ctx, session.Job{
		ID:        jobID,
		Kind:      "shell",
		Source:    session.JobSourceHost,
		SessionID: f.target.ID,
		Workspace: f.targetWT.Path,
		Command:   "unused",
		State:     session.JobQueued,
		RunnerID:  "prune-scope-fixture",
		RunnerPID: os.Getpid(),
		CreatedAt: time.Now().UTC(),
	}, 0, 0); err != nil {
		t.Fatal(err)
	}

	modes := []struct {
		name string
		opts WorktreeCleanup
	}{
		{"default", WorktreeCleanup{}},
		{"default_expect", WorktreeCleanup{Expect: in.Expectation()}},
		{"keep_branch", WorktreeCleanup{KeepBranch: true}},
		{"keep_branch_expect", WorktreeCleanup{KeepBranch: true, Expect: in.Expectation()}},
		{"discard", WorktreeCleanup{
			Discard: &WorktreeDiscard{ExpectHead: in.Head, ExpectStatusDigest: in.StatusDigest},
			Expect:  in.Expectation(),
		}},
	}
	for _, tc := range modes {
		t.Run(tc.name, func(t *testing.T) {
			_, err := f.engine.DeleteSession(ctx, f.target.ID, tc.opts)
			if !errors.Is(err, ErrWorktreeRegistrationPending) {
				t.Fatalf("DeleteSession(%s) err=%v, want ErrWorktreeRegistrationPending", tc.name, err)
			}
			cls := ClassifyCleanupError(err)
			if !cls.ProvablyPreEffect || cls.SideEffectStarted || cls.PrivacyFenced || cls.DirectoryRemoved {
				t.Fatalf("DeleteSession(%s) cls=%+v, want ProvablyPreEffect=true SideEffectStarted=false", tc.name, cls)
			}
			if !strings.Contains(err.Error(), "git worktree prune") || !strings.Contains(err.Error(), "all eligible missing registrations") {
				t.Fatalf("DeleteSession(%s) error lacks truthful repo-wide prune guidance: %v", tc.name, err)
			}
			var refusal *WorktreeRefusal
			if !errors.As(err, &refusal) || refusal.Inspection.Exists || !refusal.Inspection.Registered {
				t.Fatalf("DeleteSession(%s) missing structured WorktreeRefusal inspection: %v", tc.name, err)
			}
		})
	}

	if servicesStopped {
		t.Fatal("services were stopped before ErrWorktreeRegistrationPending refusal")
	}
	job, err := f.engine.store.GetJob(ctx, jobID)
	if err != nil || job.State != session.JobQueued || job.CancelRequested {
		t.Fatalf("queued job was mutated before refusal: %+v, %v", job, err)
	}
	if pending, err := f.engine.store.PendingPrivacyDeletion(ctx, f.target.ID); err != nil || pending != nil {
		t.Fatalf("privacy fence committed before refusal: %+v, %v", pending, err)
	}
	if _, err := f.engine.store.Get(ctx, f.target.ID); err != nil {
		t.Fatalf("target session deleted despite refusal: %v", err)
	}
	if rt, err := f.engine.recordedRuntime(ctx, f.target.ID); err != nil || rt.Kind != RuntimeWorktree {
		t.Fatalf("target binding lost despite refusal: %+v, %v", rt, err)
	}
	if head, err := f.engine.repo.GitBranchHead(ctx, f.targetWT.Branch); err != nil || head == "" {
		t.Fatalf("target branch deleted despite refusal: head=%q err=%v", head, err)
	}
	f.requireRegistrations(t, f.root, f.targetWT.Path, f.otherCoreWT.Path, f.userDetached, f.userLocked)
	f.requireDetachedReachable(t)
}

// Scenario B: Delete target after its Git registration has been explicitly resolved.
// Target cleanup succeeds, branch deletion uses inspected-tip CAS, and all unrelated registrations
// and detached commits remain unchanged.
func TestCR19PruneScope_B_DeleteAfterRegistrationResolvedWithBranchCAS(t *testing.T) {
	ctx := context.Background()

	t.Run("target_cleanup_succeeds_and_preserves_unrelated", func(t *testing.T) {
		f := newPruneScopeFixture(t)
		resolveOnlyTargetRegistration(t, f.root, f.targetWT.Path)

		in, err := f.engine.InspectSessionWorktree(ctx, f.target.ID)
		if err != nil || in.Exists || in.Registered || !in.BranchExists {
			t.Fatalf("setup: want target absent+unregistered+branchExists, got %+v, %v", in, err)
		}

		res, err := f.engine.DeleteSession(ctx, f.target.ID, WorktreeCleanup{Expect: in.Expectation()})
		if err != nil {
			t.Fatalf("DeleteSession after registration resolved: %v", err)
		}
		if res.Worktree.Action != "removed" || res.Worktree.DirectoryRemoved || !res.Worktree.BranchDeleted {
			t.Fatalf("unexpected cleanup result: %+v", res.Worktree)
		}
		if head, err := f.engine.repo.GitBranchHead(ctx, f.targetWT.Branch); err != nil || head != "" {
			t.Fatalf("target branch still exists after authorized delete: head=%q err=%v", head, err)
		}
		if f.hasRegistration(t, f.targetWT.Path) {
			t.Fatal("target registration unexpectedly present")
		}
		f.requireRegistrations(t, f.root, f.otherCoreWT.Path, f.userDetached, f.userLocked)
		f.requireDetachedReachable(t)
		if _, err := f.engine.store.Get(ctx, f.otherCore.ID); err != nil {
			t.Fatalf("other Core session affected: %v", err)
		}
		if head, err := f.engine.repo.GitBranchHead(ctx, f.otherCoreWT.Branch); err != nil || head == "" {
			t.Fatalf("other Core branch affected: head=%q err=%v", head, err)
		}
	})

	t.Run("branch_deletion_uses_inspected_tip_cas", func(t *testing.T) {
		f := newPruneScopeFixture(t)
		resolveOnlyTargetRegistration(t, f.root, f.targetWT.Path)

		in, err := f.engine.InspectSessionWorktree(ctx, f.target.ID)
		if err != nil || in.Exists || in.Registered || !in.BranchExists {
			t.Fatalf("setup: %+v, %v", in, err)
		}

		// Simulate a concurrent ref move after inspection & replan, right before GitDeleteBranchAt.
		var advancedTip string
		f.engine.testHookAfterStopServices = func(string) {
			// Create a new commit object on the target branch so its tip moves past inspected in.Head.
			newCommit := gitIn(t, f.root, "commit-tree", in.Head+"^{tree}", "-p", in.Head, "-m", "late branch tip move")
			gitIn(t, f.root, "update-ref", "refs/heads/"+f.targetWT.Branch, newCommit, in.Head)
			advancedTip = newCommit
		}
		defer func() { f.engine.testHookAfterStopServices = nil }()

		_, err = f.engine.DeleteSession(ctx, f.target.ID, WorktreeCleanup{Expect: in.Expectation()})
		if err == nil {
			t.Fatal("expected branch-tip CAS failure when branch moved after inspection, got nil")
		}
		head, herr := f.engine.repo.GitBranchHead(ctx, f.targetWT.Branch)
		if herr != nil || head != advancedTip {
			t.Fatalf("branch-tip CAS failed to protect moved tip: head=%q want=%q err=%v", head, advancedTip, herr)
		}
		if _, gerr := f.engine.store.Get(ctx, f.target.ID); gerr != nil {
			t.Fatalf("target session deleted despite branch-tip CAS failure: %v", gerr)
		}
		f.requireRegistrations(t, f.root, f.otherCoreWT.Path, f.userDetached, f.userLocked)
		f.requireDetachedReachable(t)
	})
}

// Scenario C: Delete a target when unrelated stale registrations exist (both Default and KeepBranch);
// never prune any unrelated registration.
func TestCR19PruneScope_C_NeverPrunesUnrelatedStaleRegistrations(t *testing.T) {
	ctx := context.Background()
	for _, keepBranch := range []bool{false, true} {
		name := "default"
		if keepBranch {
			name = "keep_branch"
		}
		t.Run(name, func(t *testing.T) {
			f := newPruneScopeFixture(t)
			resolveOnlyTargetRegistration(t, f.root, f.targetWT.Path)

			in, err := f.engine.InspectSessionWorktree(ctx, f.target.ID)
			if err != nil || in.Exists || in.Registered {
				t.Fatalf("setup: %+v, %v", in, err)
			}

			res, err := f.engine.DeleteSession(ctx, f.target.ID, WorktreeCleanup{
				KeepBranch: keepBranch,
				Expect:     in.Expectation(),
			})
			if err != nil {
				t.Fatalf("DeleteSession(%s): %v", name, err)
			}
			if res.Worktree.DirectoryRemoved {
				t.Fatalf("DirectoryRemoved=true when directory was already absent: %+v", res.Worktree)
			}
			if keepBranch && (!res.Worktree.BranchKept || res.Worktree.BranchDeleted) {
				t.Fatalf("KeepBranch outcome wrong: %+v", res.Worktree)
			}
			if !keepBranch && (!res.Worktree.BranchDeleted || res.Worktree.BranchKept) {
				t.Fatalf("Default outcome wrong: %+v", res.Worktree)
			}
			f.requireRegistrations(t, f.root, f.otherCoreWT.Path, f.userDetached, f.userLocked)
			f.requireDetachedReachable(t)
		})
	}
}

// Scenario D: RemoveSessionWorktree enforces the exact same pre-effect authorization boundary as DeleteSession.
func TestCR19PruneScope_D_RemoveSessionWorktreeMatchesDeleteBoundary(t *testing.T) {
	ctx := context.Background()
	f := newPruneScopeFixture(t)

	if err := os.RemoveAll(f.targetWT.Path); err != nil {
		t.Fatal(err)
	}
	in, err := f.engine.InspectSessionWorktree(ctx, f.target.ID)
	if err != nil || in.Exists || !in.Registered {
		t.Fatalf("setup: %+v, %v", in, err)
	}

	servicesStopped := false
	f.engine.testHookAfterStopServices = func(string) { servicesStopped = true }
	defer func() { f.engine.testHookAfterStopServices = nil }()

	// While target registration exists, RemoveSessionWorktree refuses pre-effect.
	for _, opts := range []WorktreeCleanup{
		{},
		{Expect: in.Expectation()},
		{KeepBranch: true, Expect: in.Expectation()},
		{Discard: &WorktreeDiscard{ExpectHead: in.Head, ExpectStatusDigest: in.StatusDigest}, Expect: in.Expectation()},
	} {
		_, err := f.engine.RemoveSessionWorktree(ctx, f.target.ID, opts)
		if !errors.Is(err, ErrWorktreeRegistrationPending) {
			t.Fatalf("RemoveSessionWorktree(%+v) err=%v, want ErrWorktreeRegistrationPending", opts, err)
		}
		if cls := ClassifyCleanupError(err); !cls.ProvablyPreEffect || cls.SideEffectStarted {
			t.Fatalf("RemoveSessionWorktree(%+v) cls=%+v, want ProvablyPreEffect=true", opts, cls)
		}
	}
	if servicesStopped {
		t.Fatal("RemoveSessionWorktree stopped services before ErrWorktreeRegistrationPending refusal")
	}
	if rt, err := f.engine.recordedRuntime(ctx, f.target.ID); err != nil || rt.Kind != RuntimeWorktree {
		t.Fatalf("RemoveSessionWorktree dropped binding despite refusal: %+v, %v", rt, err)
	}
	f.requireRegistrations(t, f.root, f.targetWT.Path, f.otherCoreWT.Path, f.userDetached, f.userLocked)
	f.requireDetachedReachable(t)

	// Explicitly resolve ONLY the target's registration (recreate empty dir temporarily for git worktree remove,
	// or remove the target's own gitdir via a clean second fixture). Use a fresh fixture for the resolved phase
	// so we never invoke repository-wide prune even inside the test.
	f2 := newPruneScopeFixture(t)
	resolveOnlyTargetRegistration(t, f2.root, f2.targetWT.Path)
	in2, err := f2.engine.InspectSessionWorktree(ctx, f2.target.ID)
	if err != nil || in2.Exists || in2.Registered {
		t.Fatalf("f2 setup: %+v, %v", in2, err)
	}
	res, err := f2.engine.RemoveSessionWorktree(ctx, f2.target.ID, WorktreeCleanup{Expect: in2.Expectation()})
	if err != nil {
		t.Fatalf("RemoveSessionWorktree after registration resolved: %v", err)
	}
	if res.Action != "removed" || res.DirectoryRemoved || !res.BranchDeleted {
		t.Fatalf("unexpected RemoveSessionWorktree result: %+v", res)
	}
	if _, err := f2.engine.store.Get(ctx, f2.target.ID); err != nil {
		t.Fatalf("RemoveSessionWorktree must keep Session: %v", err)
	}
	if rt, err := f2.engine.recordedRuntime(ctx, f2.target.ID); err != nil || rt.Kind != RuntimeLocal {
		t.Fatalf("RemoveSessionWorktree did not unbind session: %+v, %v", rt, err)
	}
	f2.requireRegistrations(t, f2.root, f2.otherCoreWT.Path, f2.userDetached, f2.userLocked)
	f2.requireDetachedReachable(t)
}

// Scenario E: A target path recreated after inspection is never removed by DeleteSession or RemoveSessionWorktree.
func TestCR19PruneScope_E_RecreatedTargetPathAfterInspectionNeverRemoved(t *testing.T) {
	ctx := context.Background()

	t.Run("plain_directory_recreated_before_delete_and_remove", func(t *testing.T) {
		f := newPruneScopeFixture(t)
		resolveOnlyTargetRegistration(t, f.root, f.targetWT.Path)

		in, err := f.engine.InspectSessionWorktree(ctx, f.target.ID)
		if err != nil || in.Exists || in.Registered {
			t.Fatalf("setup: %+v, %v", in, err)
		}

		// Recreate target path with user data after inspection.
		if err := os.MkdirAll(f.targetWT.Path, 0o755); err != nil {
			t.Fatal(err)
		}
		precious := filepath.Join(f.targetWT.Path, "precious.txt")
		if err := os.WriteFile(precious, []byte("do not delete\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		if _, err := f.engine.DeleteSession(ctx, f.target.ID, WorktreeCleanup{Expect: in.Expectation()}); !errors.Is(err, ErrWorktreeChanged) {
			t.Fatalf("DeleteSession+Expect on recreated plain dir: err=%v, want ErrWorktreeChanged", err)
		}
		if _, err := f.engine.DeleteSession(ctx, f.target.ID, WorktreeCleanup{}); !errors.Is(err, ErrWorktreeOwnership) {
			t.Fatalf("DeleteSession default on recreated plain dir: err=%v, want ErrWorktreeOwnership", err)
		}
		if _, err := f.engine.RemoveSessionWorktree(ctx, f.target.ID, WorktreeCleanup{Expect: in.Expectation()}); !errors.Is(err, ErrWorktreeChanged) {
			t.Fatalf("RemoveSessionWorktree+Expect on recreated plain dir: err=%v, want ErrWorktreeChanged", err)
		}
		if _, err := f.engine.RemoveSessionWorktree(ctx, f.target.ID, WorktreeCleanup{}); !errors.Is(err, ErrWorktreeOwnership) {
			t.Fatalf("RemoveSessionWorktree default on recreated plain dir: err=%v, want ErrWorktreeOwnership", err)
		}
		raw, err := os.ReadFile(precious)
		if err != nil || string(raw) != "do not delete\n" {
			t.Fatalf("recreated target path was modified or removed: %q, %v", string(raw), err)
		}
		f.requireRegistrations(t, f.root, f.otherCoreWT.Path, f.userDetached, f.userLocked)
		f.requireDetachedReachable(t)
	})

	t.Run("git_worktree_recreated_before_delete_and_remove", func(t *testing.T) {
		f := newPruneScopeFixture(t)
		resolveOnlyTargetRegistration(t, f.root, f.targetWT.Path)

		in, err := f.engine.InspectSessionWorktree(ctx, f.target.ID)
		if err != nil || in.Exists || in.Registered {
			t.Fatalf("setup: %+v, %v", in, err)
		}

		// Recreate a clean Git worktree on the same path and branch after inspection.
		gitIn(t, f.root, "worktree", "add", f.targetWT.Path, f.targetWT.Branch)
		recreated := filepath.Join(f.targetWT.Path, "recreated.txt")
		if err := os.WriteFile(recreated, []byte("keep me\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		if _, err := f.engine.DeleteSession(ctx, f.target.ID, WorktreeCleanup{Expect: in.Expectation()}); err == nil {
			t.Fatal("DeleteSession+Expect on recreated git worktree unexpectedly succeeded")
		}
		if _, err := f.engine.RemoveSessionWorktree(ctx, f.target.ID, WorktreeCleanup{}); err == nil {
			t.Fatal("RemoveSessionWorktree on recreated git worktree unexpectedly succeeded")
		}
		raw, err := os.ReadFile(recreated)
		if err != nil || string(raw) != "keep me\n" {
			t.Fatalf("recreated git worktree was modified or removed: %q, %v", string(raw), err)
		}
		f.requireRegistrations(t, f.root, f.otherCoreWT.Path, f.userDetached, f.userLocked)
		f.requireDetachedReachable(t)
	})

	t.Run("directory_recreated_mid_executeCleanup_never_removed", func(t *testing.T) {
		f := newPruneScopeFixture(t)
		resolveOnlyTargetRegistration(t, f.root, f.targetWT.Path)

		in, err := f.engine.InspectSessionWorktree(ctx, f.target.ID)
		if err != nil || in.Exists || in.Registered {
			t.Fatalf("setup: %+v, %v", in, err)
		}

		lateFile := filepath.Join(f.targetWT.Path, "late-arrival.txt")
		f.engine.testHookAfterStopServices = func(string) {
			if err := os.MkdirAll(f.targetWT.Path, 0o755); err != nil {
				t.Errorf("mkdir late path: %v", err)
				return
			}
			if err := os.WriteFile(lateFile, []byte("arrived mid-cleanup\n"), 0o644); err != nil {
				t.Errorf("write late file: %v", err)
			}
		}
		defer func() { f.engine.testHookAfterStopServices = nil }()

		res, err := f.engine.DeleteSession(ctx, f.target.ID, WorktreeCleanup{Expect: in.Expectation()})
		if err != nil {
			t.Fatalf("DeleteSession: %v", err)
		}
		if res.Worktree.DirectoryRemoved {
			t.Fatalf("must report DirectoryRemoved=false: %+v", res.Worktree)
		}
		raw, err := os.ReadFile(lateFile)
		if err != nil || string(raw) != "arrived mid-cleanup\n" {
			t.Fatalf("directory recreated mid-executeCleanup was removed or corrupted: %q, %v", string(raw), err)
		}
		f.requireRegistrations(t, f.root, f.otherCoreWT.Path, f.userDetached, f.userLocked)
		f.requireDetachedReachable(t)
	})

	t.Run("keep_branch_recreated_during_drain_caught_by_replan", func(t *testing.T) {
		f := newPruneScopeFixture(t)
		resolveOnlyTargetRegistration(t, f.root, f.targetWT.Path)

		in, err := f.engine.InspectSessionWorktree(ctx, f.target.ID)
		if err != nil || in.Exists || in.Registered {
			t.Fatalf("setup: %+v, %v", in, err)
		}

		lock, err := f.engine.acquireRun(ctx, f.target.ID)
		if err != nil {
			t.Fatal(err)
		}
		defer lock.Release()

		recreatedFile := filepath.Join(f.targetWT.Path, "keep-branch-late.txt")
		_, lease, err := f.engine.cleanupOwnedWorktree(ctx, f.target.ID, WorktreeCleanup{KeepBranch: true, Expect: in.Expectation()}, func(prepare func(context.Context) error, worktree func(context.Context) error) error {
			if err := prepare(ctx); err != nil {
				return err
			}
			if err := os.MkdirAll(f.targetWT.Path, 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(recreatedFile, []byte("keep-branch-late\n"), 0o644); err != nil {
				return err
			}
			return worktree(ctx)
		}, nil)
		if lease != nil {
			_ = lease.Release()
		}
		if err == nil {
			t.Fatal("KeepBranch replan must refuse when target path is recreated during drain")
		}
		raw, rerr := os.ReadFile(recreatedFile)
		if rerr != nil || string(raw) != "keep-branch-late\n" {
			t.Fatalf("recreated file under KeepBranch drain was touched: %q, %v", string(raw), rerr)
		}
		f.requireRegistrations(t, f.root, f.otherCoreWT.Path, f.userDetached, f.userLocked)
		f.requireDetachedReachable(t)
	})
}
