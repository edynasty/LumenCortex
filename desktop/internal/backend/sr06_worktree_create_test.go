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

func TestHarnessPostCreateFailureKeepsPinnedExecutor(t *testing.T) {
	root := setupGitWorkspace(t)
	r := openRuntime(t, root)
	if row, err := r.CreateHarnessSession(t.Context(), "untrusted", nil, RuntimeLocal, "", "agy", r.Generation()); err == nil || row.ID != "" {
		t.Fatalf("untrusted creation: %+v, %v", row, err)
	}
	trustOpen(t, r)
	r.host.rowReadHook = func(string) error { return errors.New("readback unavailable") }
	local, err := r.CreateHarnessSession(t.Context(), "local", nil, RuntimeLocal, "", "agy", r.Generation())
	if err != nil || local.ID == "" || local.Harness != "agy" {
		t.Fatalf("lost readback: %+v, %v", local, err)
	}
	r.worktreeCreateStageHook = func(stage string) {
		if stage == "after_create" {
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
		}
	}
	isolated, err := r.CreateHarnessSession(t.Context(), "isolated", nil, RuntimeWorktree, "HEAD", "omp", r.Generation())
	if err != nil || isolated.ID == "" || isolated.Harness != "omp" || isolated.WorktreeError == "" {
		t.Fatalf("failed attachment: %+v, %v", isolated, err)
	}
	if _, err := r.OpenWorkspace(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	for _, created := range []Session{local, isolated} {
		row, err := r.GetSession(t.Context(), created.ID)
		if err != nil || row.Harness != created.Harness {
			t.Fatalf("fallback executor differs from persisted row: %+v, %v", row, err)
		}
	}
}

// SR-06: when preflight passes (valid Git repo + HEAD) and Core ALREADY persisted the session, if
// AttachWorktree subsequently fails (here because the workspace closed/switched between create and
// attach, as the daemon-only backend has no attachWorktreeHook), CreateSessionWithRuntime MUST return
// the persisted session's real ID plus explicit WorktreeError (never an empty ID).
func TestSR06_PostWriteAttachWorktreeFailureReturnsPersistedSessionAndProvisionError(t *testing.T) {
	root := setupGitWorkspace(t)
	r := openRuntime(t, root)
	ctx := context.Background()

	// Closing the runtime after session.createWithContext forces the post-write attach step to fail.
	r.worktreeCreateStageHook = func(stage string) {
		if stage == "after_create" {
			_ = r.Close()
		}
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
	if _, err := r.OpenWorkspace(ctx, root); err != nil {
		t.Fatal(err)
	}
	state, err := r.State(ctx)
	if err != nil || len(state.Sessions) != 1 || state.Sessions[0].ID != row.ID {
		t.Fatalf("persisted state mismatch: sessions=%+v err=%v", state.Sessions, err)
	}

	// Verify the row-read failure fallback on a local create as well.
	r.worktreeCreateStageHook = nil
	r.host.rowReadHook = func(string) error { return errors.New("row read unavailable") }
	row2, err := r.CreateSessionWithRuntime(ctx, "post-write readback failure", nil, RuntimeLocal, "")
	if err != nil || row2.ID == "" || row2.Goal != "post-write readback failure" {
		t.Fatalf("readback failure = %+v, %v", row2, err)
	}
}
