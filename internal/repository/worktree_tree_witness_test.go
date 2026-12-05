package repository

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func witnessRepo(t *testing.T) (string, string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	base := t.TempDir()
	main := filepath.Join(base, "main")
	run := func(dir string, args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	if err := os.MkdirAll(main, 0o755); err != nil {
		t.Fatal(err)
	}
	run(main, "init", "-q")
	run(main, "config", "user.email", "t@example.com")
	run(main, "config", "user.name", "T")
	if err := os.WriteFile(filepath.Join(main, ".gitignore"), []byte("deps/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(main, "add", ".gitignore")
	run(main, "commit", "-qm", "base")
	wt := filepath.Join(base, "wt")
	run(main, "worktree", "add", "-q", "-b", "lc/w", wt)
	if err := os.MkdirAll(filepath.Join(wt, "deps", "a", "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, "deps", "a", "b", "x.js"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return main, wt
}

func statusOf(t *testing.T, dir string) WorktreeStatus {
	t.Helper()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	st, err := s.GitWorktreeStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// The witness follows a checkout through its quarantine rename and changes on a nested edit inside an ignored
// directory that git lists as one "deps/" entry.
func TestWorktreeDigestSurvivesTheQuarantineAndSeesNestedIgnoredEdits(t *testing.T) {
	main, wt := witnessRepo(t)
	before := statusOf(t, wt)
	if before.Unverifiable != "" || len(before.Ignored) != 1 || before.Ignored[0] != "deps/" {
		t.Fatalf("status=%+v", before)
	}
	s, err := New(main)
	if err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(filepath.Dir(wt), ".q")
	if err := s.GitMoveWorktree(context.Background(), wt, moved); err != nil {
		t.Fatal(err)
	}
	if after := statusOf(t, moved); after.Digest != before.Digest {
		t.Fatal("a rename of the same checkout changed its digest")
	}
	if err := os.WriteFile(filepath.Join(moved, "deps", "a", "b", "y.js"), []byte("y\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if after := statusOf(t, moved); after.Digest == before.Digest {
		t.Fatal("a nested file inside an ignored directory did not change the digest")
	}
	if err := os.MkdirAll(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s.GitMoveWorktree(context.Background(), moved, wt); err == nil {
		t.Fatal("a move onto an existing directory must be refused, not nested")
	}
	if _, err := os.Stat(filepath.Join(moved, "deps")); err != nil {
		t.Fatalf("the refused move changed the source: %v", err)
	}
}

// Past the entry bound the digest cannot bind a confirmation.
func TestWorktreeDigestPastTheBoundIsUnverifiable(t *testing.T) {
	_, wt := witnessRepo(t)
	old := worktreeTreeEntryLimit
	worktreeTreeEntryLimit = 2
	t.Cleanup(func() { worktreeTreeEntryLimit = old })
	if st := statusOf(t, wt); st.Unverifiable == "" {
		t.Fatalf("status=%+v, want unverifiable", st)
	}
}

// SOL-CR19-05: on a platform without a reliable directory identity the checkout cannot be bound to a confirmation.
// The witness and the status report it unverifiable with an empty identity instead of falling back to path, size
// and mtime, so every destructive confirmation is refused.
func TestWorktreeWithoutCheckoutIdentityIsUnverifiable(t *testing.T) {
	_, wt := witnessRepo(t)
	old := checkoutRootIdentity
	checkoutRootIdentity = func(string) string { return "" }
	t.Cleanup(func() { checkoutRootIdentity = old })
	w, err := ComputeWorktreeTreeWitness(wt)
	if err != nil || w.Unverifiable != checkoutIdentityUnavailable || w.RootIdentity != "" {
		t.Fatalf("witness=%+v err=%v, want unverifiable without identity", w, err)
	}
	if st := statusOf(t, wt); st.Unverifiable == "" || st.RootIdentity != "" {
		t.Fatalf("status=%+v, want unverifiable without identity", st)
	}
}
