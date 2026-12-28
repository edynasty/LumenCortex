package runtime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
)

// TestMain owns this directory for the process lifetime. Never run commands
// against the seed after publishing it: each workspace gets its own .git,
// including the index and objects (no hard links or alternates).
var gitSeed = sync.OnceValues(func() (string, error) {
	root, err := os.MkdirTemp(os.Getenv(testHomeEnv), "git-seed-")
	if err != nil {
		return "", err
	}
	return root, seedGitRepo(root)
})

func newGitWorkspace(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	seed, err := gitSeed()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS(seed)); err != nil {
		t.Fatal(err)
	}
	return root
}

// Tests that initialize a particular directory still use a fresh git init.
func initGitRepo(t *testing.T, root string) {
	t.Helper()
	if err := seedGitRepo(root); err != nil {
		t.Fatal(err)
	}
}

func seedGitRepo(root string) error {
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("base\n"), 0o644); err != nil {
		return err
	}
	for _, args := range [][]string{
		{"init"}, {"config", "user.email", "test@example.com"}, {"config", "user.name", "Test"},
		{"add", "README.md"}, {"commit", "-m", "initial"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("git %v: %w: %s", args, err, out)
		}
	}
	return nil
}

func TestSessionWorktreeLifecycleAndAgentWorkspace(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := physical(t, t.TempDir())
	initGitRepo(t, root)

	engine, err := Open(Options{Workspace: root})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()

	handle, err := engine.NewSession(context.Background(), SessionOptions{Goal: "isolated task"})
	if err != nil {
		t.Fatal(err)
	}
	local, err := engine.SessionRuntime(context.Background(), handle.ID)
	if err != nil {
		t.Fatal(err)
	}
	if local.Kind != RuntimeLocal || local.Path != root {
		t.Fatalf("local=%#v", local)
	}

	identity, err := engine.AttachWorktree(context.Background(), handle.ID, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if identity.Kind != RuntimeWorktree || identity.Path == root || identity.Branch == "" {
		t.Fatalf("identity=%#v", identity)
	}
	if _, err := os.Stat(filepath.Join(identity.Path, "README.md")); err != nil {
		t.Fatal(err)
	}
	agentPath, err := engine.agentWorkspace(context.Background(), handle.ID)
	if err != nil {
		t.Fatal(err)
	}
	if agentPath != identity.Path {
		t.Fatalf("agent workspace=%q want=%q", agentPath, identity.Path)
	}

	if err := os.WriteFile(filepath.Join(identity.Path, "isolated.txt"), []byte("worktree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "isolated.txt")); !os.IsNotExist(err) {
		t.Fatalf("main workspace unexpectedly contains isolated file: %v", err)
	}
	if err := os.WriteFile(filepath.Join(identity.Path, "README.md"), []byte("changed in worktree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sessionStatus, err := engine.SessionGitStatus(context.Background(), handle.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessionStatus.Files) == 0 {
		t.Fatal("expected worktree session git status")
	}
	sessionDiff, err := engine.SessionGitDiff(context.Background(), handle.ID, "README.md", false)
	if err != nil {
		t.Fatal(err)
	}
	if sessionDiff.Content == "" {
		t.Fatal("expected worktree session diff")
	}
	mainStatus, err := engine.GitStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(mainStatus.Files) != 0 {
		t.Fatalf("main workspace should remain clean: %#v", mainStatus.Files)
	}
	if _, err := handle.RunShell(context.Background(), "printf shell-isolated > shell.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(identity.Path, "shell.txt")); err != nil {
		t.Fatalf("worktree shell output missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "shell.txt")); !os.IsNotExist(err) {
		t.Fatalf("main workspace unexpectedly contains shell output: %v", err)
	}

	// The worktree is dirty: the default refuses, and only a discard of the inspected
	// state removes it (ADR-0005).
	if _, err := engine.RemoveSessionWorktree(context.Background(), handle.ID, WorktreeCleanup{}); !errors.Is(err, ErrWorktreeDirty) {
		t.Fatalf("removing a dirty worktree: err=%v, want ErrWorktreeDirty", err)
	}
	discardWorktree(t, engine, handle.ID)
	after, err := engine.SessionRuntime(context.Background(), handle.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Kind != RuntimeLocal || after.Path != root {
		t.Fatalf("after=%#v", after)
	}
	if _, err := os.Stat(identity.Path); !os.IsNotExist(err) {
		t.Fatalf("worktree path still exists: %v", err)
	}
}

func TestManagedWorktreePathRejectsEscape(t *testing.T) {
	engine, err := Open(Options{Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	if err := engine.validateManagedWorktreePath(filepath.Join(filepath.Dir(engine.worktreeRoot), "escape")); err == nil {
		t.Fatal("expected managed worktree path escape rejection")
	}
}
