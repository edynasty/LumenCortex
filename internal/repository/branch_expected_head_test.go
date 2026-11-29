package repository

import (
	"context"
	"os/exec"
	"strings"
	"testing"
)

// GitDeleteBranchAt deletes a branch only while it points at the expected commit: a tip that moved is kept.
func TestGitDeleteBranchAtPreservesAdvancedHead(t *testing.T) {
	s, root := blobWorkspace(t)
	ctx := context.Background()
	git := func(args ...string) string {
		t.Helper()
		full := append([]string{"-C", root, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)
		out, err := exec.Command("git", full...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write(t, root+"/a.txt", "one\n")
	git("add", "a.txt")
	git("commit", "-q", "-m", "one")
	original := git("rev-parse", "HEAD")
	git("branch", "fixture-branch", original)
	write(t, root+"/a.txt", "two\n")
	git("commit", "-q", "-am", "two")
	advanced := git("rev-parse", "HEAD")
	git("update-ref", "refs/heads/fixture-branch", advanced)

	if err := s.GitDeleteBranchAt(ctx, "fixture-branch", original); err == nil {
		t.Fatal("a stale expected head deleted the branch")
	}
	if got := git("rev-parse", "refs/heads/fixture-branch"); got != advanced {
		t.Fatalf("branch moved to %s, want %s kept", got, advanced)
	}
	if err := s.GitDeleteBranchAt(ctx, "fixture-branch", ""); err == nil {
		t.Fatal("an empty expected head was accepted")
	}
	if err := s.GitDeleteBranchAt(ctx, "fixture-branch", advanced); err != nil {
		t.Fatalf("delete at the current head: %v", err)
	}
}
