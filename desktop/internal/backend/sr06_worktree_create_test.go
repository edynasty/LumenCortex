package backend

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"testing"
)

// SR-06: pre-write preflight rejects non-Git workspace, Git repo with no commits (no HEAD), and invalid
// base ref BEFORE writing any session to Core (zero orphan sessions).
func TestSR06_WorktreePreflightRejectsInvalidRepoOrRefBeforeWritingSession(t *testing.T) {
	ctx := context.Background()

	t.Run("non-git workspace", func(t *testing.T) {
		r := openRuntime(t, canonicalDir(t))
		row, err := r.CreateSessionWithRuntime(ctx, "worktree on non-git", nil, RuntimeWorktree, "HEAD")
		if err == nil || row.ID != "" {
			t.Fatalf("got row=%+v err=%v, want error and empty row", row, err)
		}
		state, err := r.State(ctx)
		if err != nil || len(state.Sessions) != 0 {
			t.Fatalf("sessions persisted after failed worktree preflight: %d (%v)", len(state.Sessions), err)
		}
	})

	t.Run("git repo with no commits (missing HEAD)", func(t *testing.T) {
		if _, err := exec.LookPath("git"); err != nil {
			t.Skip("git not installed")
		}
		root, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("git", "init")
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git init: %v: %s", err, out)
		}
		r := openRuntime(t, root)
		row, err := r.CreateSessionWithRuntime(ctx, "worktree without HEAD", nil, RuntimeWorktree, "HEAD")
		if err == nil || row.ID != "" {
			t.Fatalf("got row=%+v err=%v, want error and empty row", row, err)
		}
		state, err := r.State(ctx)
		if err != nil || len(state.Sessions) != 0 {
			t.Fatalf("sessions persisted on empty git repo: %d (%v)", len(state.Sessions), err)
		}
	})

	t.Run("valid git repo with nonexistent base ref", func(t *testing.T) {
		root := setupGitWorkspace(t)
		r := openRuntime(t, root)
		row, err := r.CreateSessionWithRuntime(ctx, "worktree bad base", nil, RuntimeWorktree, "refs/heads/does-not-exist")
		if err == nil || row.ID != "" {
			t.Fatalf("got row=%+v err=%v, want error and empty row", row, err)
		}
		state, err := r.State(ctx)
		if err != nil || len(state.Sessions) != 0 {
			t.Fatalf("sessions persisted for nonexistent base ref: %d (%v)", len(state.Sessions), err)
		}
	})
}

// SR-06: when preflight passes (valid Git repo + HEAD) and Core ALREADY persisted the session, if
// AttachWorktree subsequently fails (e.g. disk/git/lock error), CreateSessionWithRuntime MUST return the
// persisted session's real ID plus explicit WorktreeError (never an empty ID) — even if row read also fails.
func TestSR06_PostWriteAttachWorktreeFailureReturnsPersistedSessionAndProvisionError(t *testing.T) {
	root := setupGitWorkspace(t)
	r := openRuntime(t, root)
	ctx := context.Background()

	// Simulate AttachWorktree failing AFTER NewSession already committed.
	r.attachWorktreeHook = func(context.Context, string, string) error {
		return errors.New("simulated worktree directory permission denied")
	}

	row, err := r.CreateSessionWithRuntime(ctx, "post-write attach failure", nil, RuntimeWorktree, "HEAD")
	if err != nil {
		t.Fatalf("post-write attach failure returned error (which drops Session over Wails): %v", err)
	}
	if row.ID == "" {
		t.Fatal("post-write attach failure returned empty session ID")
	}
	if row.WorktreeError == "" {
		t.Fatal("post-write attach failure did not populate WorktreeError")
	}
	if row.Runtime != nil && row.Runtime.Kind == RuntimeWorktree {
		t.Fatalf("failed attach falsely claimed worktree runtime: %+v", row.Runtime)
	}
	state, err := r.State(ctx)
	if err != nil || len(state.Sessions) != 1 || state.Sessions[0].ID != row.ID {
		t.Fatalf("persisted state mismatch: sessions=%+v err=%v", state.Sessions, err)
	}

	// Even when the post-create Host row read ALSO fails, identity + WorktreeError are still preserved!
	r.host.rowReadHook = func(string) error { return errors.New("row read unavailable") }
	row2, err := r.CreateSessionWithRuntime(ctx, "post-write attach + readback failure", nil, RuntimeWorktree, "HEAD")
	if err != nil || row2.ID == "" || row2.WorktreeError == "" || row2.Goal != "post-write attach + readback failure" {
		t.Fatalf("attach + readback failure = %+v, %v", row2, err)
	}
}
