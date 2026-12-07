package repository

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/edynasty/LumenCortex/internal/editing"
)

func runGitTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func initGitTestRepo(t *testing.T) (string, *Service) {
	t.Helper()
	dir := t.TempDir()
	runGitTest(t, dir, "init", "-b", "main")
	runGitTest(t, dir, "config", "user.name", "Test")
	runGitTest(t, dir, "config", "user.email", "test@example.com")
	svc, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	return dir, svc
}

func TestGitDiffPairStagedUnstagedAndHeadToWorktree(t *testing.T) {
	dir, svc := initGitTestRepo(t)
	ctx := context.Background()

	file := filepath.Join(dir, "app.txt")
	if err := os.WriteFile(file, []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, dir, "add", "app.txt")
	runGitTest(t, dir, "commit", "-m", "init")
	headOID := runGitTest(t, dir, "rev-parse", "HEAD")

	// Stage v2, then write v3 to worktree so HEAD != Index != Worktree.
	if err := os.WriteFile(file, []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, dir, "add", "app.txt")
	if err := os.WriteFile(file, []byte("v3\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	statusBefore := runGitTest(t, dir, "status", "--porcelain=v1")

	staged, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "app.txt", Mode: GitDiffPairStaged})
	if err != nil {
		t.Fatalf("staged: %v", err)
	}
	if staged.HeadOID != headOID || staged.UnbornHead || staged.Status != "modified" {
		t.Fatalf("staged meta: %+v", staged)
	}
	if staged.Left.Kind != DiffSideHead || staged.Left.State != DiffSideComplete || staged.Left.Content != "v1\n" || staged.Left.Revision != editing.RevOf([]byte("v1\n")) {
		t.Fatalf("staged left: %+v", staged.Left)
	}
	if staged.Right.Kind != DiffSideIndex || staged.Right.State != DiffSideComplete || staged.Right.Content != "v2\n" || staged.Right.Revision != editing.RevOf([]byte("v2\n")) {
		t.Fatalf("staged right: %+v", staged.Right)
	}
	if !strings.HasPrefix(staged.SnapshotRevision, "gdp1:") {
		t.Fatalf("snapshotRevision: %q", staged.SnapshotRevision)
	}

	unstaged, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "app.txt", Mode: GitDiffPairUnstaged})
	if err != nil {
		t.Fatalf("unstaged: %v", err)
	}
	if unstaged.Left.Kind != DiffSideIndex || unstaged.Left.Content != "v2\n" {
		t.Fatalf("unstaged left: %+v", unstaged.Left)
	}
	if unstaged.Right.Kind != DiffSideWorktree || unstaged.Right.Content != "v3\r\n" || unstaged.Right.EOL != "crlf" {
		t.Fatalf("unstaged right: %+v", unstaged.Right)
	}

	h2w, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "app.txt", Mode: GitDiffPairHeadToWorktree})
	if err != nil {
		t.Fatalf("head_to_worktree: %v", err)
	}
	if h2w.Left.Kind != DiffSideHead || h2w.Left.Content != "v1\n" || h2w.Right.Kind != DiffSideWorktree || h2w.Right.Content != "v3\r\n" {
		t.Fatalf("head_to_worktree: %+v", h2w)
	}
	if staged.SnapshotRevision == unstaged.SnapshotRevision || unstaged.SnapshotRevision == h2w.SnapshotRevision {
		t.Fatalf("distinct modes must produce distinct snapshot revisions")
	}

	// Read-only guarantee: status unchanged and no index.lock left behind.
	if statusAfter := runGitTest(t, dir, "status", "--porcelain=v1"); statusAfter != statusBefore {
		t.Fatalf("git status mutated: before=%q after=%q", statusBefore, statusAfter)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git", "index.lock")); !os.IsNotExist(err) {
		t.Fatalf("unexpected .git/index.lock")
	}
}

func TestGitDiffPairRenameBothPaths(t *testing.T) {
	dir, svc := initGitTestRepo(t)
	ctx := context.Background()

	if err := os.WriteFile(filepath.Join(dir, "old.txt"), []byte("line 1\nline 2\nline 3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, dir, "add", "old.txt")
	runGitTest(t, dir, "commit", "-m", "add old")

	runGitTest(t, dir, "mv", "old.txt", "new.txt")
	if err := os.WriteFile(filepath.Join(dir, "new.txt"), []byte("line 1\nline 2\nline 3\nline 4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, dir, "add", "new.txt")

	pair, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "new.txt", Mode: GitDiffPairStaged})
	if err != nil {
		t.Fatalf("staged rename: %v", err)
	}
	if pair.Status != "renamed" || pair.OldPath != "old.txt" || pair.NewPath != "new.txt" {
		t.Fatalf("rename metadata: %+v", pair)
	}
	if pair.Left.Path != "old.txt" || pair.Left.Content != "line 1\nline 2\nline 3\n" {
		t.Fatalf("rename left: %+v", pair.Left)
	}
	if pair.Right.Path != "new.txt" || pair.Right.Content != "line 1\nline 2\nline 3\nline 4\n" {
		t.Fatalf("rename right: %+v", pair.Right)
	}
}

func TestGitDiffPairUnbornHeadUntrackedEmptyVsMissingAndDeleted(t *testing.T) {
	dir, svc := initGitTestRepo(t)
	ctx := context.Background()

	// Unborn HEAD + empty staged file vs missing.
	if err := os.WriteFile(filepath.Join(dir, "empty.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, dir, "add", "empty.txt")
	if err := os.WriteFile(filepath.Join(dir, "untracked.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	stagedEmpty, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "empty.txt", Mode: GitDiffPairStaged})
	if err != nil {
		t.Fatalf("staged empty on unborn HEAD: %v", err)
	}
	if !stagedEmpty.UnbornHead || stagedEmpty.HeadOID != "" || stagedEmpty.Status != "added" {
		t.Fatalf("unborn staged meta: %+v", stagedEmpty)
	}
	if stagedEmpty.Left.State != DiffSideMissing {
		t.Fatalf("expected left missing on unborn HEAD, got %+v", stagedEmpty.Left)
	}
	if stagedEmpty.Right.State != DiffSideComplete || stagedEmpty.Right.Size != 0 || stagedEmpty.Right.Revision != editing.RevOf(nil) {
		t.Fatalf("empty file must be complete with size=0 and exact empty revision, got %+v", stagedEmpty.Right)
	}

	untracked, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "untracked.txt", Mode: GitDiffPairUnstaged})
	if err != nil {
		t.Fatalf("untracked: %v", err)
	}
	if untracked.Status != "untracked" || untracked.Left.State != DiffSideMissing || untracked.Right.State != DiffSideComplete || untracked.Right.Content != "hello\n" {
		t.Fatalf("untracked pair: %+v", untracked)
	}

	// Commit and delete.
	runGitTest(t, dir, "add", "untracked.txt")
	runGitTest(t, dir, "commit", "-m", "initial")
	if err := os.Remove(filepath.Join(dir, "untracked.txt")); err != nil {
		t.Fatal(err)
	}
	deleted, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "untracked.txt", Mode: GitDiffPairUnstaged})
	if err != nil {
		t.Fatalf("deleted: %v", err)
	}
	if deleted.Status != "deleted" || deleted.Left.State != DiffSideComplete || deleted.Right.State != DiffSideMissing {
		t.Fatalf("deleted pair: %+v", deleted)
	}
}

func TestGitDiffPairBinaryTooLargeAggregateOmittedAndUnmerged(t *testing.T) {
	dir, svc := initGitTestRepo(t)
	ctx := context.Background()

	// Binary file
	if err := os.WriteFile(filepath.Join(dir, "bin.dat"), []byte{0x00, 0x01, 0x02, 0xff}, 0o644); err != nil {
		t.Fatal(err)
	}
	// Large file for per-side and aggregate tests
	if err := os.WriteFile(filepath.Join(dir, "big.txt"), []byte(strings.Repeat("a", 80)), 0o644); err != nil {
		t.Fatal(err)
	}
	// Conflict file
	if err := os.WriteFile(filepath.Join(dir, "conflict.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, dir, "add", ".")
	runGitTest(t, dir, "commit", "-m", "base")

	// Modify bin.dat and big.txt in worktree.
	if err := os.WriteFile(filepath.Join(dir, "bin.dat"), []byte{0x00, 0x09, 0x08}, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "big.txt"), []byte(strings.Repeat("b", 80)), 0o644); err != nil {
		t.Fatal(err)
	}

	binPair, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "bin.dat", Mode: GitDiffPairUnstaged})
	if err != nil {
		t.Fatalf("binary: %v", err)
	}
	if binPair.Left.State != DiffSideBinary || !binPair.Left.Binary || binPair.Left.Content != "" {
		t.Fatalf("binary left: %+v", binPair.Left)
	}
	if binPair.Right.State != DiffSideBinary || !binPair.Right.Binary || binPair.Right.Content != "" {
		t.Fatalf("binary right: %+v", binPair.Right)
	}

	// Per-side limit exceeded -> too_large, NEVER truncated-as-complete.
	tooLarge, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "big.txt", Mode: GitDiffPairUnstaged, MaxSideBytes: 40})
	if err != nil {
		t.Fatalf("too_large: %v", err)
	}
	if tooLarge.Left.State != DiffSideTooLarge || tooLarge.Left.Content != "" || tooLarge.Left.Size != 80 {
		t.Fatalf("tooLarge left: %+v", tooLarge.Left)
	}
	if tooLarge.Right.State != DiffSideTooLarge || tooLarge.Right.Content != "" || tooLarge.Right.Size != 80 {
		t.Fatalf("tooLarge right: %+v", tooLarge.Right)
	}

	// Aggregate limit exceeded (each side 80 <= 100, total 160 > 120) -> omitted, NEVER truncated-as-complete.
	agg, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "big.txt", Mode: GitDiffPairUnstaged, MaxSideBytes: 100, MaxTotalBytes: 120})
	if err != nil {
		t.Fatalf("aggregate: %v", err)
	}
	if agg.Left.State != DiffSideOmitted || agg.Left.OmittedReason != "aggregate_limit_exceeded" || agg.Left.Content != "" {
		t.Fatalf("aggregate left: %+v", agg.Left)
	}
	if agg.Right.State != DiffSideOmitted || agg.Right.OmittedReason != "aggregate_limit_exceeded" || agg.Right.Content != "" {
		t.Fatalf("aggregate right: %+v", agg.Right)
	}

	// Create real merge conflict (unmerged stages 1/2/3).
	runGitTest(t, dir, "checkout", "--", "bin.dat", "big.txt")
	runGitTest(t, dir, "checkout", "-b", "feature")
	if err := os.WriteFile(filepath.Join(dir, "conflict.txt"), []byte("theirs\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, dir, "add", "conflict.txt")
	runGitTest(t, dir, "commit", "-m", "theirs")

	runGitTest(t, dir, "checkout", "main")
	if err := os.WriteFile(filepath.Join(dir, "conflict.txt"), []byte("ours\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, dir, "add", "conflict.txt")
	runGitTest(t, dir, "commit", "-m", "ours")

	cmd := exec.Command("git", "merge", "feature")
	cmd.Dir = dir
	_ = cmd.Run() // expected non-zero exit on merge conflict

	unmergedPair, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "conflict.txt", Mode: GitDiffPairUnstaged})
	if err != nil {
		t.Fatalf("unmerged: %v", err)
	}
	if unmergedPair.Status != "unmerged" || unmergedPair.Left.State != DiffSideUnmerged || unmergedPair.Right.State != DiffSideUnmerged {
		t.Fatalf("unmerged pair must not fabricate normal content: %+v", unmergedPair)
	}
}

func TestGitDiffPairGuardsAndNonGitRepo(t *testing.T) {
	dir, svc := initGitTestRepo(t)
	ctx := context.Background()

	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "escape.txt")); err != nil {
		t.Fatal(err)
	}

	for _, bad := range []string{"../escape.txt", ".git/config", "escape.txt"} {
		if _, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: bad, Mode: GitDiffPairUnstaged}); !errors.Is(err, ErrGitDiffPairForbiddenPath) {
			t.Fatalf("path %q: expected ErrGitDiffPairForbiddenPath, got %v", bad, err)
		}
	}

	// Non-git directory returns ErrNotGitRepository.
	nonGit, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := nonGit.GitDiffPair(ctx, GitDiffPairRequest{Path: "a.txt", Mode: GitDiffPairUnstaged}); !errors.Is(err, ErrNotGitRepository) {
		t.Fatalf("non-git: expected ErrNotGitRepository, got %v", err)
	}
}

func TestGitDiffPairConcurrentMutationRetryAndConflict(t *testing.T) {
	dir, svc := initGitTestRepo(t)
	ctx := context.Background()

	file := filepath.Join(dir, "race.txt")
	if err := os.WriteFile(file, []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, dir, "add", "race.txt")
	runGitTest(t, dir, "commit", "-m", "v1")
	if err := os.WriteFile(file, []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Case 1: Single concurrent mutation on attempt 0 -> retry succeeds consistently on attempt 1.
	var calls atomic.Int32
	SetTestHookBeforeDiffPairVerify(func(attempt int) {
		calls.Add(1)
		if attempt == 0 {
			_ = os.WriteFile(file, []byte("v3-updated\n"), 0o644)
		}
	})
	defer SetTestHookBeforeDiffPairVerify(nil)

	pair, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "race.txt", Mode: GitDiffPairUnstaged})
	if err != nil {
		t.Fatalf("single race retry should succeed: %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected 2 attempts, got %d", calls.Load())
	}
	if pair.Right.Content != "v3-updated\n" {
		t.Fatalf("expected post-retry content v3-updated, got %q", pair.Right.Content)
	}

	// Case 2: Continuous mutation on every attempt -> fails closed with ErrGitSnapshotConflict.
	var n atomic.Int32
	SetTestHookBeforeDiffPairVerify(func(attempt int) {
		k := n.Add(1)
		_ = os.WriteFile(file, []byte(strings.Repeat("x", int(k)+20)+"\n"), 0o644)
	})
	if _, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "race.txt", Mode: GitDiffPairUnstaged}); !errors.Is(err, ErrGitSnapshotConflict) {
		t.Fatalf("continuous mutation must return ErrGitSnapshotConflict, got %v", err)
	}
	if n.Load() != maxDiffPairAttempts {
		t.Fatalf("expected %d bounded attempts, got %d", maxDiffPairAttempts, n.Load())
	}
}
