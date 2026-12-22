package backend

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func initGitRepoWithBranchHistory(t *testing.T) string {
	t.Helper()
	dir := canonicalDir(t)
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-q", "-b", "main")
	runGit("config", "user.name", "Fixture")
	runGit("config", "user.email", "fixture@example.test")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("seed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "README.md")
	runGit("commit", "-qm", "seed")
	runGit("checkout", "-qb", "feature")
	if err := os.WriteFile(filepath.Join(dir, "feature.txt"), []byte("feat\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "feature.txt")
	runGit("commit", "-qm", "feature")
	runGit("checkout", "-q", "main")
	return dir
}

func initBareGitRepo(t *testing.T) string {
	t.Helper()
	src := initGitRepoWithBranchHistory(t)
	bare := filepath.Join(canonicalDir(t), "project.git")
	cmd := exec.Command("git", "clone", "--bare", "-q", src, bare)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git clone --bare: %v\n%s", err, out)
	}
	return bare
}

// Workpack E: preflightWorktree MUST NOT falsely reject bare Git repositories or Git's "-"
// previous-branch shorthand, while still refusing option flags like "--force" with zero sessions written.
func TestR3E_PreflightAllowsBareRepoAndDashShorthand(t *testing.T) {
	ctx := context.Background()

	t.Run("git dash previous-branch shorthand succeeds", func(t *testing.T) {
		repo := initGitRepoWithBranchHistory(t)
		r := openRuntime(t, repo)
		trustOpen(t, r)
		row, err := r.CreateSessionWithRuntime(ctx, "dash shorthand task", nil, RuntimeWorktree, "-")
		if err != nil {
			t.Fatalf("CreateSessionWithRuntime(base='-'): %v", err)
		}
		if row.ID == "" || row.WorktreeError != "" {
			t.Fatalf("expected attached worktree for '-', got id=%q worktreeError=%q", row.ID, row.WorktreeError)
		}
		rt, err := r.SessionRuntime(ctx, row.ID)
		if err != nil {
			t.Fatal(err)
		}
		if rt.Kind != RuntimeWorktree || rt.Branch == "" || rt.Path != "" {
			t.Fatalf("expected worktree runtime for '-', got %+v", rt)
		}
	})

	t.Run("bare git repository succeeds", func(t *testing.T) {
		bare := initBareGitRepo(t)
		r := openRuntime(t, bare)
		trustOpen(t, r)
		row, err := r.CreateSessionWithRuntime(ctx, "bare repo task", nil, RuntimeWorktree, "HEAD")
		if err != nil {
			t.Fatalf("CreateSessionWithRuntime(bare, HEAD): %v", err)
		}
		if row.ID == "" || row.WorktreeError != "" {
			t.Fatalf("expected attached worktree for bare repo, got id=%q worktreeError=%q", row.ID, row.WorktreeError)
		}
	})

	t.Run("option flag injection is still rejected before writing", func(t *testing.T) {
		repo := initGitRepoWithBranchHistory(t)
		r := openRuntime(t, repo)
		if _, err := r.CreateSessionWithRuntime(ctx, "flag injection", nil, RuntimeWorktree, "--detach"); err == nil {
			t.Fatal("expected --detach base ref to be rejected")
		}
		state, err := r.State(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(state.Sessions) != 0 {
			t.Fatalf("flag injection persisted %d sessions, want 0", len(state.Sessions))
		}
	})
}

// Workpack E: switching workspace between preflight and CreateSession refuses with ErrWorkspaceChanged
// and creates ZERO sessions in either workspace A or workspace B.
func TestR3E_SwitchAfterPreflightBeforeCreateHasZeroSideEffects(t *testing.T) {
	ctx := context.Background()
	wsA := initGitRepoWithBranchHistory(t)
	wsB := initGitRepoWithBranchHistory(t)

	r := openRuntime(t, wsA)
	r.worktreeCreateStageHook = func(stage string) {
		if stage == "after_preflight" {
			if _, err := r.OpenWorkspace(ctx, wsB); err != nil {
				t.Errorf("switch to B after preflight: %v", err)
			}
		}
	}

	row, err := r.CreateSessionWithRuntime(ctx, "should not land in B", nil, RuntimeWorktree, "HEAD")
	if err == nil || row.ID != "" {
		t.Fatalf("expected ErrWorkspaceChanged and empty row, got row=%+v err=%v", row, err)
	}

	// B must have 0 sessions.
	stateB, err := r.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stateB.Workspace != wsB || len(stateB.Sessions) != 0 {
		t.Fatalf("workspace B polluted: ws=%q sessions=%+v", stateB.Workspace, stateB.Sessions)
	}
	// Reopen A and verify A also has 0 sessions.
	stateA, err := r.OpenWorkspace(ctx, wsA)
	if err != nil {
		t.Fatal(err)
	}
	if len(stateA.Sessions) != 0 {
		t.Fatalf("workspace A polluted: sessions=%+v", stateA.Sessions)
	}
}

// Workpack E: switching workspace AFTER CreateSession persisted on A and BEFORE AttachWorktree
// MUST preserve A's real Session ID + WorktreeError, MUST NOT touch workspace B, and MUST NOT
// attach A's checkout onto B.
func TestR3E_SwitchAfterCreateBeforeAttachPreservesAIdentityAndNeverTouchesB(t *testing.T) {
	ctx := context.Background()
	wsA := initGitRepoWithBranchHistory(t)
	wsB := initGitRepoWithBranchHistory(t)

	r := openRuntime(t, wsA)
	r.worktreeCreateStageHook = func(stage string) {
		if stage == "after_create" {
			if _, err := r.OpenWorkspace(ctx, wsB); err != nil {
				t.Errorf("switch to B after create: %v", err)
			}
		}
	}

	row, err := r.CreateSessionWithRuntime(ctx, "created on A before switch", nil, RuntimeWorktree, "HEAD")
	if err != nil {
		t.Fatalf("post-write switch returned binding error (would drop ID over Wails): %v", err)
	}
	if row.ID == "" || row.WorktreeError == "" {
		t.Fatalf("expected persisted ID + WorktreeError, got %+v", row)
	}

	// Workspace B must have 0 sessions and 0 worktrees.
	stateB, err := r.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stateB.Workspace != wsB || len(stateB.Sessions) != 0 {
		t.Fatalf("workspace B polluted: ws=%q sessions=%+v", stateB.Workspace, stateB.Sessions)
	}
	// Reopen A: A has exactly 1 persisted session with row.ID (still local, not attached on B).
	stateA, err := r.OpenWorkspace(ctx, wsA)
	if err != nil {
		t.Fatal(err)
	}
	if len(stateA.Sessions) != 1 || stateA.Sessions[0].ID != row.ID {
		t.Fatalf("workspace A sessions=%+v, want [%s]", stateA.Sessions, row.ID)
	}
}

// Workpack E: switching workspace AFTER CreateSession persisted on A and concurrently with
// WorktreesAttach linearizes cleanly under r.mu.RLock() so A's attach finishes on A's pinned Host
// before B commits, with zero data race and zero pollution of B.
func TestR3E_SwitchDuringAttachLinearizesAndNeverTouchesB(t *testing.T) {
	ctx := context.Background()
	wsA := initGitRepoWithBranchHistory(t)
	wsB := initGitRepoWithBranchHistory(t)

	r := openRuntime(t, wsA)
	switchDone := make(chan error, 1)
	r.worktreeCreateStageHook = func(stage string) {
		if stage == "after_create" {
			go func() {
				_, err := r.OpenWorkspace(ctx, wsB)
				switchDone <- err
			}()
		}
	}

	row, err := r.CreateSessionWithRuntime(ctx, "attached on A during switch", nil, RuntimeWorktree, "HEAD")
	if err := <-switchDone; err != nil {
		t.Fatalf("OpenWorkspace(wsB): %v", err)
	}
	if err != nil || row.ID == "" {
		t.Fatalf("expected persisted session ID on A during concurrent switch, got row=%+v err=%v", row, err)
	}

	// B is now active with 0 sessions.
	stateB, err := r.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stateB.Workspace != wsB || len(stateB.Sessions) != 0 {
		t.Fatalf("workspace B polluted: ws=%q sessions=%+v", stateB.Workspace, stateB.Sessions)
	}
	// Reopen A: A has row.ID; if the switch won the lock before attach it carries WorktreeError,
	// otherwise attach finished cleanly on A with a valid worktree runtime.
	stateA, err := r.OpenWorkspace(ctx, wsA)
	if err != nil {
		t.Fatal(err)
	}
	if len(stateA.Sessions) != 1 || stateA.Sessions[0].ID != row.ID {
		t.Fatalf("workspace A sessions=%+v, want [%s]", stateA.Sessions, row.ID)
	}
	if row.WorktreeError == "" {
		rt, err := r.SessionRuntime(ctx, row.ID)
		if err != nil || rt.Kind != RuntimeWorktree {
			t.Fatalf("expected attached worktree on A, got rt=%+v err=%v", rt, err)
		}
	}
}
