package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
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

func TestGitDiffPairWP7AggregateBudgetAndSerializedOverhead(t *testing.T) {
	dir, svc := initGitTestRepo(t)
	ctx := context.Background()

	// 1. Large right-side content only (untracked: missing / complete) must obey MaxTotalBytes.
	if err := os.WriteFile(filepath.Join(dir, "right_only.txt"), []byte(strings.Repeat("r", 80)), 0o644); err != nil {
		t.Fatal(err)
	}
	rightOnly, err := svc.GitDiffPair(ctx, GitDiffPairRequest{
		Path:          "right_only.txt",
		Mode:          GitDiffPairHeadToWorktree,
		MaxSideBytes:  100,
		MaxTotalBytes: 40,
	})
	if err != nil {
		t.Fatalf("right_only: %v", err)
	}
	if rightOnly.Left.State != DiffSideMissing {
		t.Fatalf("right_only left must stay missing, got %+v", rightOnly.Left)
	}
	if rightOnly.Right.State != DiffSideOmitted || rightOnly.Right.OmittedReason != "aggregate_limit_exceeded" || rightOnly.Right.Content != "" {
		t.Fatalf("right_only right must be truthfully omitted, got %+v", rightOnly.Right)
	}
	if len(rightOnly.Left.Content)+len(rightOnly.Right.Content) > 40 {
		t.Fatalf("right_only content bytes exceeded budget 40")
	}

	// 2. Large left-side content only (deleted: complete / missing) must obey MaxTotalBytes.
	if err := os.WriteFile(filepath.Join(dir, "left_only.txt"), []byte(strings.Repeat("l", 80)), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, dir, "add", "left_only.txt")
	runGitTest(t, dir, "commit", "-m", "add left_only")
	if err := os.Remove(filepath.Join(dir, "left_only.txt")); err != nil {
		t.Fatal(err)
	}
	leftOnly, err := svc.GitDiffPair(ctx, GitDiffPairRequest{
		Path:          "left_only.txt",
		Mode:          GitDiffPairHeadToWorktree,
		MaxSideBytes:  100,
		MaxTotalBytes: 40,
	})
	if err != nil {
		t.Fatalf("left_only: %v", err)
	}
	if leftOnly.Left.State != DiffSideOmitted || leftOnly.Left.OmittedReason != "aggregate_limit_exceeded" || leftOnly.Left.Content != "" {
		t.Fatalf("left_only left must be truthfully omitted, got %+v", leftOnly.Left)
	}
	if leftOnly.Right.State != DiffSideMissing {
		t.Fatalf("left_only right must stay missing, got %+v", leftOnly.Right)
	}
	if leftOnly.Status != "deleted" {
		t.Fatalf("left_only status = %q, want deleted", leftOnly.Status)
	}

	// 3. Both sides near exact limit: 50+50 <= 100 fits; 50+51 > 100 omits both cleanly.
	if err := os.WriteFile(filepath.Join(dir, "bound.txt"), []byte(strings.Repeat("a", 50)), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, dir, "add", "bound.txt")
	runGitTest(t, dir, "commit", "-m", "add bound")
	if err := os.WriteFile(filepath.Join(dir, "bound.txt"), []byte(strings.Repeat("b", 50)), 0o644); err != nil {
		t.Fatal(err)
	}
	fitPair, err := svc.GitDiffPair(ctx, GitDiffPairRequest{
		Path:          "bound.txt",
		Mode:          GitDiffPairUnstaged,
		MaxSideBytes:  100,
		MaxTotalBytes: 100,
	})
	if err != nil {
		t.Fatalf("fitPair: %v", err)
	}
	if fitPair.Left.State != DiffSideComplete || fitPair.Right.State != DiffSideComplete {
		t.Fatalf("50+50 within budget 100 must both be complete: left=%+v right=%+v", fitPair.Left, fitPair.Right)
	}

	if err := os.WriteFile(filepath.Join(dir, "bound.txt"), []byte(strings.Repeat("b", 51)), 0o644); err != nil {
		t.Fatal(err)
	}
	overPair, err := svc.GitDiffPair(ctx, GitDiffPairRequest{
		Path:          "bound.txt",
		Mode:          GitDiffPairUnstaged,
		MaxSideBytes:  100,
		MaxTotalBytes: 100,
	})
	if err != nil {
		t.Fatalf("overPair: %v", err)
	}
	if overPair.Left.State != DiffSideOmitted || overPair.Left.OmittedReason != "aggregate_limit_exceeded" || overPair.Left.Content != "" {
		t.Fatalf("50+51 over budget 100 must omit left, got %+v", overPair.Left)
	}
	if overPair.Right.State != DiffSideOmitted || overPair.Right.OmittedReason != "aggregate_limit_exceeded" || overPair.Right.Content != "" {
		t.Fatalf("50+51 over budget 100 must omit right, got %+v", overPair.Right)
	}
	if overPair.SnapshotRevision == fitPair.SnapshotRevision {
		t.Fatalf("omitted snapshot revision must differ from complete snapshot revision")
	}

	// 4. Binary left + text right: binary side keeps binary state; text side obeys aggregate budget.
	if err := os.WriteFile(filepath.Join(dir, "mix.dat"), []byte{0x00, 0x01, 0x02, 0xff}, 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, dir, "add", "mix.dat")
	runGitTest(t, dir, "commit", "-m", "add binary mix")
	if err := os.WriteFile(filepath.Join(dir, "mix.dat"), []byte(strings.Repeat("t", 60)), 0o644); err != nil {
		t.Fatal(err)
	}
	binOver, err := svc.GitDiffPair(ctx, GitDiffPairRequest{
		Path:          "mix.dat",
		Mode:          GitDiffPairUnstaged,
		MaxSideBytes:  100,
		MaxTotalBytes: 40,
	})
	if err != nil {
		t.Fatalf("binOver: %v", err)
	}
	if binOver.Left.State != DiffSideBinary || !binOver.Left.Binary {
		t.Fatalf("binary left must remain binary, got %+v", binOver.Left)
	}
	if binOver.Right.State != DiffSideOmitted || binOver.Right.OmittedReason != "aggregate_limit_exceeded" || binOver.Right.Content != "" {
		t.Fatalf("text right exceeding aggregate budget must be omitted, got %+v", binOver.Right)
	}

	binFit, err := svc.GitDiffPair(ctx, GitDiffPairRequest{
		Path:          "mix.dat",
		Mode:          GitDiffPairUnstaged,
		MaxSideBytes:  100,
		MaxTotalBytes: 60,
	})
	if err != nil {
		t.Fatalf("binFit: %v", err)
	}
	if binFit.Left.State != DiffSideBinary || binFit.Right.State != DiffSideComplete || len(binFit.Right.Content) != 60 {
		t.Fatalf("binary left + 60B text right within budget 60 must preserve complete right, got left=%+v right=%+v", binFit.Left, binFit.Right)
	}

	// 5. Serialized JSON overhead accounting: 30 bytes of 0x01 expand to 180 JSON bytes (\u0001).
	if err := os.WriteFile(filepath.Join(dir, "escaped.txt"), []byte(strings.Repeat("\x01", 30)), 0o644); err != nil {
		t.Fatal(err)
	}
	escPair, err := svc.GitDiffPair(ctx, GitDiffPairRequest{
		Path:          "escaped.txt",
		Mode:          GitDiffPairHeadToWorktree,
		MaxSideBytes:  100,
		MaxTotalBytes: 100,
	})
	if err != nil {
		t.Fatalf("escaped: %v", err)
	}
	if escPair.Right.State != DiffSideOmitted || escPair.Right.OmittedReason != "aggregate_limit_exceeded" || escPair.Right.Content != "" {
		t.Fatalf("JSON-escaped expansion (30B -> 180B > 100B) must omit truthfully, got %+v", escPair.Right)
	}
	encoded, err := json.Marshal(escPair)
	if err != nil || len(encoded) > MaxDiffPairEncodedBytes {
		t.Fatalf("encoded pair must fit MaxDiffPairEncodedBytes, len=%d err=%v", len(encoded), err)
	}
}

func TestGitDiffPairWP7ModeOnlyAndMixedChanges(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable bit and symlink mode semantics")
	}
	dir, svc := initGitTestRepo(t)
	ctx := context.Background()

	file := filepath.Join(dir, "script.sh")
	if err := os.WriteFile(file, []byte("#!/bin/sh\necho hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, dir, "add", "script.sh")
	runGitTest(t, dir, "commit", "-m", "base script")

	// 1. Staged mode-only change (100644 -> 100755), content unchanged.
	beforeStaged, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "script.sh", Mode: GitDiffPairStaged})
	if err != nil {
		t.Fatalf("beforeStaged: %v", err)
	}
	if beforeStaged.Status != "unchanged" || beforeStaged.Left.Mode != "100644" || beforeStaged.Right.Mode != "100644" {
		t.Fatalf("unexpected beforeStaged: %+v", beforeStaged)
	}
	runGitTest(t, dir, "update-index", "--chmod=+x", "script.sh")
	afterStaged, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "script.sh", Mode: GitDiffPairStaged})
	if err != nil {
		t.Fatalf("afterStaged: %v", err)
	}
	if afterStaged.Status != "modified" || afterStaged.Left.Mode != "100644" || afterStaged.Right.Mode != "100755" {
		t.Fatalf("staged mode-only change must report modified with 100644->100755, got %+v", afterStaged)
	}
	if afterStaged.SnapshotRevision == beforeStaged.SnapshotRevision {
		t.Fatalf("staged mode-only change must advance SnapshotRevision")
	}
	if afterStaged.Left.Revision != afterStaged.Right.Revision {
		t.Fatalf("byte-CAS side revisions must stay equal on content-unchanged mode flip")
	}

	// 2. Unstaged mode-only change (index 100755 vs worktree 100644, then chmod +x in worktree).
	unstagedDiff, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "script.sh", Mode: GitDiffPairUnstaged})
	if err != nil {
		t.Fatalf("unstagedDiff: %v", err)
	}
	if unstagedDiff.Status != "modified" || unstagedDiff.Left.Mode != "100755" || unstagedDiff.Right.Mode != "100644" {
		t.Fatalf("unstaged mode-only mismatch: %+v", unstagedDiff)
	}
	if err := os.Chmod(file, 0o755); err != nil {
		t.Fatal(err)
	}
	unstagedMatch, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "script.sh", Mode: GitDiffPairUnstaged})
	if err != nil {
		t.Fatalf("unstagedMatch: %v", err)
	}
	if unstagedMatch.Status != "unchanged" || unstagedMatch.SnapshotRevision == unstagedDiff.SnapshotRevision {
		t.Fatalf("after matching worktree mode, status must be unchanged and revision must advance: %+v", unstagedMatch)
	}
	h2wModeOnly, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "script.sh", Mode: GitDiffPairHeadToWorktree})
	if err != nil {
		t.Fatalf("h2wModeOnly: %v", err)
	}
	if h2wModeOnly.Status != "modified" || h2wModeOnly.Left.Mode != "100644" || h2wModeOnly.Right.Mode != "100755" {
		t.Fatalf("head_to_worktree mode-only mismatch: %+v", h2wModeOnly)
	}

	// 3. Content AND mode changed together; flipping mode on an already-modified file still advances SnapshotRevision.
	if err := os.WriteFile(file, []byte("#!/bin/sh\necho changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, 0o644); err != nil {
		t.Fatal(err)
	}
	mixedA, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "script.sh", Mode: GitDiffPairHeadToWorktree})
	if err != nil {
		t.Fatalf("mixedA: %v", err)
	}
	if err := os.Chmod(file, 0o755); err != nil {
		t.Fatal(err)
	}
	mixedB, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "script.sh", Mode: GitDiffPairHeadToWorktree})
	if err != nil {
		t.Fatalf("mixedB: %v", err)
	}
	if mixedB.Status != "modified" || mixedB.Left.Mode != "100644" || mixedB.Right.Mode != "100755" || mixedB.Right.Revision != mixedA.Right.Revision {
		t.Fatalf("mixed mode+content mismatch: A=%+v B=%+v", mixedA, mixedB)
	}
	if mixedB.SnapshotRevision == mixedA.SnapshotRevision {
		t.Fatalf("mode flip on already-modified file must still advance SnapshotRevision")
	}

	// 4. Regular file vs workspace-internal symlink (100644 <-> 120000), including identical blob OID!
	if err := os.WriteFile(filepath.Join(dir, "target.txt"), []byte("target data\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Regular file whose byte content equals the symlink target path ("target.txt") -> identical Git blob OID!
	if err := os.WriteFile(filepath.Join(dir, "entry.txt"), []byte("target.txt"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, dir, "add", "target.txt", "entry.txt")
	runGitTest(t, dir, "commit", "-m", "regular entry")

	beforeLink, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "entry.txt", Mode: GitDiffPairStaged})
	if err != nil {
		t.Fatalf("beforeLink: %v", err)
	}
	if err := os.Remove(filepath.Join(dir, "entry.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("target.txt", filepath.Join(dir, "entry.txt")); err != nil {
		t.Fatal(err)
	}
	// Unstaged regular -> symlink
	unstagedLink, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "entry.txt", Mode: GitDiffPairUnstaged})
	if err != nil {
		t.Fatalf("unstagedLink: %v", err)
	}
	if unstagedLink.Status != "modified" || unstagedLink.Left.Mode != "100644" || unstagedLink.Right.Mode != "120000" {
		t.Fatalf("unstaged regular->symlink mismatch: %+v", unstagedLink)
	}
	// Staged regular -> symlink (identical Git blob OID, only mode differs 100644 -> 120000)
	runGitTest(t, dir, "add", "entry.txt")
	stagedLink, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "entry.txt", Mode: GitDiffPairStaged})
	if err != nil {
		t.Fatalf("stagedLink: %v", err)
	}
	if stagedLink.Left.ObjectOID != stagedLink.Right.ObjectOID {
		t.Fatalf("expected matching blob OID for symlink target fixture")
	}
	if stagedLink.Status != "modified" || stagedLink.Left.Mode != "100644" || stagedLink.Right.Mode != "120000" {
		t.Fatalf("staged regular->symlink must report modified despite matching blob OID, got %+v", stagedLink)
	}
	if stagedLink.SnapshotRevision == beforeLink.SnapshotRevision {
		t.Fatalf("regular->symlink must advance SnapshotRevision")
	}
}

func TestGitDiffPairWP7ExternalHelperIsolation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell marker executable test")
	}
	dir, svc := initGitTestRepo(t)
	ctx := context.Background()

	if err := os.WriteFile(filepath.Join(dir, "app.txt"), []byte("line 1\nline 2\nline 3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "rename_src.txt"), []byte("alpha\nbeta\ngamma\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, dir, "add", "app.txt", "rename_src.txt")
	runGitTest(t, dir, "commit", "-m", "init")

	// Stage a rename before installing hostile repo-local helpers so diff-index -M -C is also exercised.
	runGitTest(t, dir, "mv", "rename_src.txt", "rename_dst.txt")

	markerDir := t.TempDir()
	markerFile := filepath.Join(markerDir, "helper_invoked.log")
	helperPath := filepath.Join(markerDir, "marker.sh")
	script := "#!/bin/sh\nprintf '%s\\n' \"$0 $*\" >> '" + markerFile + "'\ncat >/dev/null 2>&1 || true\nexit 0\n"
	if err := os.WriteFile(helperPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	// Hostile repository-local configuration across every helper vector.
	runGitTest(t, dir, "config", "core.fsmonitor", helperPath)
	runGitTest(t, dir, "config", "core.hooksPath", markerDir)
	runGitTest(t, dir, "config", "diff.external", helperPath)
	runGitTest(t, dir, "config", "diff.evil.command", helperPath)
	runGitTest(t, dir, "config", "diff.evil.textconv", helperPath)
	runGitTest(t, dir, "config", "filter.evil.clean", helperPath)
	runGitTest(t, dir, "config", "filter.evil.smudge", helperPath)
	runGitTest(t, dir, "config", "filter.evil.process", helperPath)
	if err := os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte("*.txt diff=evil filter=evil\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "app.txt"), []byte("line 1\nline 2 modified\nline 3\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Hostile environment-controlled helper configuration.
	t.Setenv("GIT_EXTERNAL_DIFF", helperPath)
	t.Setenv("GIT_CONFIG_PARAMETERS", "'diff.external="+helperPath+"' 'core.fsmonitor="+helperPath+"'")
	t.Setenv("GIT_CONFIG_COUNT", "2")
	t.Setenv("GIT_CONFIG_KEY_0", "diff.external")
	t.Setenv("GIT_CONFIG_VALUE_0", helperPath)
	t.Setenv("GIT_CONFIG_KEY_1", "core.fsmonitor")
	t.Setenv("GIT_CONFIG_VALUE_1", helperPath)

	for _, mode := range []GitDiffPairMode{GitDiffPairStaged, GitDiffPairUnstaged, GitDiffPairHeadToWorktree} {
		pair, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "app.txt", Mode: mode})
		if err != nil {
			t.Fatalf("GitDiffPair(app.txt, %s): %v", mode, err)
		}
		if mode != GitDiffPairStaged && pair.Right.Content != "line 1\nline 2 modified\nline 3\n" {
			t.Fatalf("GitDiffPair(app.txt, %s) right=%q", mode, pair.Right.Content)
		}
	}
	ren, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "rename_dst.txt", Mode: GitDiffPairStaged})
	if err != nil {
		t.Fatalf("GitDiffPair(rename_dst.txt, staged): %v", err)
	}
	if ren.Status != "renamed" || ren.OldPath != "rename_src.txt" || ren.NewPath != "rename_dst.txt" {
		t.Fatalf("staged rename broken under helper isolation: %+v", ren)
	}

	if raw, err := os.ReadFile(markerFile); err == nil {
		t.Fatalf("external git helper was invoked during read-only GitDiffPair:\n%s", string(raw))
	}
}

type testRecordingGuard struct {
	workspace string
	mu        sync.Mutex
	denied    map[string]bool
	checkFn   func(relPath string, callNum int) error
	events    []string
	calls     int
}

func (g *testRecordingGuard) record(ev string) {
	g.mu.Lock()
	g.events = append(g.events, ev)
	g.mu.Unlock()
}

func (g *testRecordingGuard) snapshotEvents() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]string, len(g.events))
	copy(out, g.events)
	return out
}

func (g *testRecordingGuard) CheckPath(relPath string) error {
	g.mu.Lock()
	g.calls++
	callNum := g.calls
	denied := g.denied[relPath]
	fn := g.checkFn
	g.events = append(g.events, "check:"+relPath)
	g.mu.Unlock()
	if denied {
		return fmt.Errorf("%w: denied %s", ErrGitDiffPairForbiddenPath, relPath)
	}
	if fn != nil {
		return fn(relPath, callNum)
	}
	return nil
}

func (g *testRecordingGuard) ReadWorktree(_ context.Context, relPath string, maxBytes int) ([]byte, int64, bool, error) {
	if err := g.CheckPath(relPath); err != nil {
		return nil, 0, false, err
	}
	return readWorktreeFallback(filepath.Join(g.workspace, filepath.FromSlash(relPath)), maxBytes)
}

func TestGitDiffPairWP7ExactPathAuthorizationAndPathspecIsolation(t *testing.T) {
	dir, svc := initGitTestRepo(t)
	ctx := context.Background()

	if err := os.WriteFile(filepath.Join(dir, "secret.txt"), []byte("SECRET-HEAD\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "outside_rename.txt"), []byte("outside-line-1\noutside-line-2\noutside-line-3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "dir", "secret.txt"), []byte("DIR-SECRET-HEAD\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "allowed.txt"), []byte("public-head\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	subDir := filepath.Join(dir, "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "app.txt"), []byte("nested-head\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, dir, "add", "secret.txt", "outside_rename.txt", "dir/secret.txt", "allowed.txt", "sub/app.txt")
	runGitTest(t, dir, "commit", "-m", "init")

	if err := os.WriteFile(filepath.Join(dir, "secret.txt"), []byte("SECRET-INDEX\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "dir", "secret.txt"), []byte("DIR-SECRET-INDEX\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "allowed.txt"), []byte("public-index\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "app.txt"), []byte("nested-index\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, dir, "add", "secret.txt", "dir/secret.txt", "allowed.txt", "sub/app.txt")
	if err := os.WriteFile(filepath.Join(subDir, "app.txt"), []byte("nested-work\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Hostile pathspec env overrides must be neutralized by sanitizedGitEnv + --literal-pathspecs.
	t.Setenv("GIT_GLOB_PATHSPECS", "1")
	t.Setenv("GIT_ICASE_PATHSPECS", "1")
	t.Setenv("GIT_NOGLOB_PATHSPECS", "0")

	guard := &testRecordingGuard{
		workspace: dir,
		denied: map[string]bool{
			"secret.txt":     true,
			"dir/secret.txt": true,
		},
	}

	// 1. Exact authorized path succeeds.
	okPair, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "allowed.txt", Mode: GitDiffPairStaged, Guard: guard})
	if err != nil {
		t.Fatalf("exact authorized path: %v", err)
	}
	if okPair.Left.Content != "public-head\n" || okPair.Right.Content != "public-index\n" {
		t.Fatalf("unexpected exact authorized pair: %+v", okPair)
	}

	// 2. Path aliases and traversal forms are rejected without lossy normalization.
	for _, alias := range []string{"./allowed.txt", "dir//secret.txt", "dir/"} {
		if _, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: alias, Mode: GitDiffPairStaged, Guard: guard}); !errors.Is(err, ErrInvalidGitDiffPairRequest) {
			t.Fatalf("alias %q: expected ErrInvalidGitDiffPairRequest, got %v", alias, err)
		}
	}
	for _, trav := range []string{"dir/../secret.txt", "../secret.txt", "sub/.git/config"} {
		if _, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: trav, Mode: GitDiffPairStaged, Guard: guard}); !errors.Is(err, ErrGitDiffPairForbiddenPath) {
			t.Fatalf("traversal/git %q: expected ErrGitDiffPairForbiddenPath, got %v", trav, err)
		}
	}

	// 3. Glob, magic, icase, and directory-prefix pathspecs must never leak unauthorized blobs.
	var catFileCalls atomic.Int32
	prevHook := testHookDiffPairGitRunner
	testHookDiffPairGitRunner = func(ctx context.Context, runDir string, maxBytes int, args []string, next func() ([]byte, bool, error)) ([]byte, bool, error) {
		if len(args) > 0 && args[0] == "cat-file" {
			catFileCalls.Add(1)
		}
		return next()
	}
	t.Cleanup(func() { testHookDiffPairGitRunner = prevHook })

	for _, attack := range []string{"s*.txt", ":(glob)s*.txt", ":(top)secret.txt", ":(icase)SECRET.TXT", "dir"} {
		for _, mode := range []GitDiffPairMode{GitDiffPairStaged, GitDiffPairUnstaged, GitDiffPairHeadToWorktree} {
			catFileCalls.Store(0)
			pair, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: attack, Mode: mode, Guard: guard})
			if catFileCalls.Load() != 0 {
				t.Fatalf("attack %q mode %s invoked git cat-file %d times", attack, mode, catFileCalls.Load())
			}
			if err != nil {
				continue
			}
			if strings.Contains(pair.Left.Content, "SECRET") || strings.Contains(pair.Right.Content, "SECRET") {
				t.Fatalf("attack %q mode %s leaked secret content: %+v", attack, mode, pair)
			}
			if pair.Left.State == DiffSideComplete || pair.Right.State == DiffSideComplete {
				t.Fatalf("attack %q mode %s unexpectedly returned complete side: %+v", attack, mode, pair)
			}
		}
	}

	// 4. Nested checkout resolves its own exact path and blocks cross-boundary escape/rename.
	subSvc, err := New(subDir)
	if err != nil {
		t.Fatal(err)
	}
	nestedStaged, err := subSvc.GitDiffPair(ctx, GitDiffPairRequest{Path: "app.txt", Mode: GitDiffPairStaged})
	if err != nil {
		t.Fatalf("nested staged: %v", err)
	}
	if nestedStaged.Left.Content != "nested-head\n" || nestedStaged.Right.Content != "nested-index\n" {
		t.Fatalf("nested staged mismatch: %+v", nestedStaged)
	}
	nestedH2W, err := subSvc.GitDiffPair(ctx, GitDiffPairRequest{Path: "app.txt", Mode: GitDiffPairHeadToWorktree})
	if err != nil {
		t.Fatalf("nested h2w: %v", err)
	}
	if nestedH2W.Left.Content != "nested-head\n" || nestedH2W.Right.Content != "nested-work\n" {
		t.Fatalf("nested h2w mismatch: %+v", nestedH2W)
	}

	// Cross-boundary staged rename from repo root outside_rename.txt into sub/moved.txt must be refused.
	runGitTest(t, dir, "mv", "outside_rename.txt", "sub/moved.txt")
	catFileCalls.Store(0)
	if _, err := subSvc.GitDiffPair(ctx, GitDiffPairRequest{Path: "moved.txt", Mode: GitDiffPairStaged}); !errors.Is(err, ErrGitDiffPairForbiddenPath) {
		t.Fatalf("cross-boundary rename must fail with ErrGitDiffPairForbiddenPath, got %v", err)
	}
	if catFileCalls.Load() != 0 {
		t.Fatalf("cross-boundary rename must not invoke cat-file, got %d", catFileCalls.Load())
	}
}

func TestGitDiffPairWP7SideAndRenameIndependentAuthorization(t *testing.T) {
	dir, svc := initGitTestRepo(t)
	ctx := context.Background()

	if err := os.WriteFile(filepath.Join(dir, "left_only.txt"), []byte("line-1\nline-2\nline-3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "right_only.txt"), []byte("alpha\nbeta\ngamma\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ren_auth_to_deny.txt"), []byte("r1\nr2\nr3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ren_deny_to_auth.txt"), []byte("s1\ns2\ns3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ren_both_auth.txt"), []byte("b1\nb2\nb3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, dir, "add", ".")
	runGitTest(t, dir, "commit", "-m", "base")

	runGitTest(t, dir, "mv", "ren_auth_to_deny.txt", "denied_dst.txt")
	runGitTest(t, dir, "mv", "ren_deny_to_auth.txt", "allowed_dst.txt")
	runGitTest(t, dir, "mv", "ren_both_auth.txt", "allowed_both_dst.txt")

	var catFileCalls atomic.Int32
	prevHook := testHookDiffPairGitRunner
	testHookDiffPairGitRunner = func(ctx context.Context, runDir string, maxBytes int, args []string, next func() ([]byte, bool, error)) ([]byte, bool, error) {
		if len(args) > 0 && args[0] == "cat-file" {
			catFileCalls.Add(1)
		}
		return next()
	}
	t.Cleanup(func() { testHookDiffPairGitRunner = prevHook })

	guard := &testRecordingGuard{
		workspace: dir,
		denied: map[string]bool{
			"right_only.txt":       true,
			"denied_dst.txt":       true,
			"ren_deny_to_auth.txt": true,
		},
	}

	deniedCases := []struct {
		name string
		req  GitDiffPairRequest
	}{
		{
			name: "left_authorized_right_denied_explicit",
			req:  GitDiffPairRequest{OldPath: "left_only.txt", Path: "right_only.txt", Mode: GitDiffPairStaged, Guard: guard},
		},
		{
			name: "right_authorized_left_denied_explicit",
			req:  GitDiffPairRequest{OldPath: "right_only.txt", Path: "left_only.txt", Mode: GitDiffPairStaged, Guard: guard},
		},
		{
			name: "rename_old_authorized_new_denied_by_old",
			req:  GitDiffPairRequest{Path: "ren_auth_to_deny.txt", Mode: GitDiffPairStaged, Guard: guard},
		},
		{
			name: "rename_old_authorized_new_denied_by_new",
			req:  GitDiffPairRequest{Path: "denied_dst.txt", Mode: GitDiffPairStaged, Guard: guard},
		},
		{
			name: "rename_new_authorized_old_denied_by_new",
			req:  GitDiffPairRequest{Path: "allowed_dst.txt", Mode: GitDiffPairStaged, Guard: guard},
		},
		{
			name: "rename_new_authorized_old_denied_h2w",
			req:  GitDiffPairRequest{Path: "allowed_dst.txt", Mode: GitDiffPairHeadToWorktree, Guard: guard},
		},
	}
	for _, tc := range deniedCases {
		t.Run(tc.name, func(t *testing.T) {
			catFileCalls.Store(0)
			if _, err := svc.GitDiffPair(ctx, tc.req); !errors.Is(err, ErrGitDiffPairForbiddenPath) {
				t.Fatalf("expected ErrGitDiffPairForbiddenPath, got %v", err)
			}
			if catFileCalls.Load() != 0 {
				t.Fatalf("unauthorized side/rename invoked git cat-file %d times", catFileCalls.Load())
			}
		})
	}

	// Both old and new paths authorized -> rename succeeds.
	ren, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "allowed_both_dst.txt", Mode: GitDiffPairStaged, Guard: guard})
	if err != nil {
		t.Fatalf("authorized rename failed: %v", err)
	}
	if ren.Status != "renamed" || ren.OldPath != "ren_both_auth.txt" || ren.NewPath != "allowed_both_dst.txt" || ren.Left.Content != "b1\nb2\nb3\n" {
		t.Fatalf("unexpected authorized rename: %+v", ren)
	}
}

func TestGitDiffPairWP7UnusualFilenamesSymlinkAndBinary(t *testing.T) {
	dir, svc := initGitTestRepo(t)
	ctx := context.Background()

	files := map[string][2]string{
		"café/数据-α.txt":               {"uni-v1\n", "uni-v2\n"},
		"dir with spaces/my file.txt": {"space-v1\n", "space-v2\n"},
		"brackets/a[1].txt":           {"brack-v1\n", "brack-v2\n"},
	}
	if runtime.GOOS != "windows" {
		files[":literal.txt"] = [2]string{"colon-v1\n", "colon-v2\n"}
		files["a*b.txt"] = [2]string{"glob-literal-v1\n", "glob-literal-v2\n"}
		// Sibling matching glob "a*b.txt" must NEVER be selected when requesting literal "a*b.txt".
		files["axb.txt"] = [2]string{"FORBIDDEN-SIBLING-V1\n", "FORBIDDEN-SIBLING-V2\n"}
	}

	for rel, versions := range files {
		abs := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(versions[0]), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Binary authorized & unauthorized files.
	if err := os.WriteFile(filepath.Join(dir, "ok.bin"), []byte{0x00, 0x01, 0x02, 0xfe}, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "denied.bin"), []byte{0x00, 0xde, 0xad, 0xbe, 0xef}, 0o644); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.WriteFile(filepath.Join(dir, "target.txt"), []byte("target\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("target.txt", filepath.Join(dir, "ok.link")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("target.txt", filepath.Join(dir, "denied.link")); err != nil {
			t.Fatal(err)
		}
	}
	runGitTest(t, dir, "add", ".")
	runGitTest(t, dir, "commit", "-m", "unusual init")

	for rel, versions := range files {
		abs := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.WriteFile(abs, []byte(versions[1]), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runGitTest(t, dir, "add", ".")

	guard := &testRecordingGuard{
		workspace: dir,
		denied: map[string]bool{
			"axb.txt":     true,
			"denied.bin":  true,
			"denied.link": true,
		},
	}

	for rel, versions := range files {
		if rel == "axb.txt" {
			continue
		}
		pair, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: rel, Mode: GitDiffPairStaged, Guard: guard})
		if err != nil {
			t.Fatalf("unusual filename %q failed: %v", rel, err)
		}
		if pair.Left.Content != versions[0] || pair.Right.Content != versions[1] {
			t.Fatalf("unusual filename %q mismatch: got left=%q right=%q", rel, pair.Left.Content, pair.Right.Content)
		}
	}

	// Binary authorized vs unauthorized.
	binPair, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "ok.bin", Mode: GitDiffPairStaged, Guard: guard})
	if err != nil {
		t.Fatalf("ok.bin failed: %v", err)
	}
	if binPair.Left.State != DiffSideBinary || binPair.Right.State != DiffSideBinary || binPair.Left.Content != "" || binPair.Right.Content != "" {
		t.Fatalf("unexpected binary pair: %+v", binPair)
	}
	if _, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "denied.bin", Mode: GitDiffPairStaged, Guard: guard}); !errors.Is(err, ErrGitDiffPairForbiddenPath) {
		t.Fatalf("denied.bin must fail closed, got %v", err)
	}

	if runtime.GOOS != "windows" {
		var catFileCalls atomic.Int32
		prevHook := testHookDiffPairGitRunner
		testHookDiffPairGitRunner = func(ctx context.Context, runDir string, maxBytes int, args []string, next func() ([]byte, bool, error)) ([]byte, bool, error) {
			if len(args) > 0 && args[0] == "cat-file" {
				catFileCalls.Add(1)
			}
			return next()
		}
		t.Cleanup(func() { testHookDiffPairGitRunner = prevHook })

		linkPair, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "ok.link", Mode: GitDiffPairStaged, Guard: guard})
		if err != nil {
			t.Fatalf("ok.link failed: %v", err)
		}
		if linkPair.Left.State != DiffSideOmitted || linkPair.Left.OmittedReason != "symlink" || linkPair.Right.State != DiffSideOmitted || linkPair.Right.OmittedReason != "symlink" {
			t.Fatalf("unexpected ok.link pair: %+v", linkPair)
		}
		if catFileCalls.Load() != 0 {
			t.Fatalf("symlink must not invoke cat-file, got %d", catFileCalls.Load())
		}
		if _, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "denied.link", Mode: GitDiffPairStaged, Guard: guard}); !errors.Is(err, ErrGitDiffPairForbiddenPath) {
			t.Fatalf("denied.link must fail closed, got %v", err)
		}
		if catFileCalls.Load() != 0 {
			t.Fatalf("denied symlink must not invoke cat-file, got %d", catFileCalls.Load())
		}
	}
}

func TestGitDiffPairWP7MalformedMetadataMismatchAndPreCatFileAuthOrder(t *testing.T) {
	dir, svc := initGitTestRepo(t)
	ctx := context.Background()

	if err := os.WriteFile(filepath.Join(dir, "allowed.txt"), []byte("allowed-head\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "other_allowed.txt"), []byte("other-allowed-blob\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "secret.txt"), []byte("SECRET-BLOB\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, dir, "add", "allowed.txt", "other_allowed.txt", "secret.txt")
	runGitTest(t, dir, "commit", "-m", "init")
	if err := os.WriteFile(filepath.Join(dir, "allowed.txt"), []byte("allowed-index\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, dir, "add", "allowed.txt")

	secretOID := runGitTest(t, dir, "rev-parse", "HEAD:secret.txt")
	allowedOID := runGitTest(t, dir, "rev-parse", "HEAD:allowed.txt")
	otherAllowedOID := runGitTest(t, dir, "rev-parse", "HEAD:other_allowed.txt")

	// 1. Prove authorization runs strictly BEFORE every git cat-file call (including post-binding).
	t.Run("authorization_runs_before_cat_file", func(t *testing.T) {
		guard := &testRecordingGuard{workspace: dir, denied: map[string]bool{"secret.txt": true}}
		prevHook := testHookDiffPairGitRunner
		testHookDiffPairGitRunner = func(ctx context.Context, runDir string, maxBytes int, args []string, next func() ([]byte, bool, error)) ([]byte, bool, error) {
			if len(args) > 0 {
				guard.record("git:" + args[0])
			}
			return next()
		}
		t.Cleanup(func() { testHookDiffPairGitRunner = prevHook })

		pair, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "allowed.txt", Mode: GitDiffPairStaged, Guard: guard})
		if err != nil {
			t.Fatalf("staged allowed.txt: %v", err)
		}
		if pair.Left.Content != "allowed-head\n" || pair.Right.Content != "allowed-index\n" {
			t.Fatalf("unexpected pair: %+v", pair)
		}
		events := guard.snapshotEvents()
		seenCatFile := false
		for i, ev := range events {
			if ev == "git:cat-file" {
				seenCatFile = true
				// Every cat-file must be preceded by a check:allowed.txt after the preceding ls-tree/ls-files!
				foundPriorCheck := false
				for j := i - 1; j >= 0; j-- {
					if events[j] == "check:allowed.txt" {
						foundPriorCheck = true
						break
					}
				}
				if !foundPriorCheck {
					t.Fatalf("git:cat-file at index %d had no prior authorization check: %v", i, events)
				}
			}
		}
		if !seenCatFile {
			t.Fatalf("expected at least one git:cat-file event, got %v", events)
		}
	})

	// 2. Dynamic revocation after initial checks and before blob read aborts BEFORE git cat-file.
	t.Run("dynamic_revocation_blocks_before_cat_file", func(t *testing.T) {
		var catFileCalls atomic.Int32
		prevHook := testHookDiffPairGitRunner
		testHookDiffPairGitRunner = func(ctx context.Context, runDir string, maxBytes int, args []string, next func() ([]byte, bool, error)) ([]byte, bool, error) {
			if len(args) > 0 && args[0] == "cat-file" {
				catFileCalls.Add(1)
			}
			return next()
		}
		t.Cleanup(func() { testHookDiffPairGitRunner = prevHook })

		// Call 1 = GitDiffPair initial check, Call 2 = captureDiffPairAttempt check, Call 3 = pre-cat-file check.
		guard := &testRecordingGuard{
			workspace: dir,
			checkFn: func(relPath string, callNum int) error {
				if callNum >= 3 {
					return fmt.Errorf("%w: dynamically revoked before cat-file", ErrGitDiffPairForbiddenPath)
				}
				return nil
			},
		}
		if _, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "allowed.txt", Mode: GitDiffPairStaged, Guard: guard}); !errors.Is(err, ErrGitDiffPairForbiddenPath) {
			t.Fatalf("expected ErrGitDiffPairForbiddenPath on pre-cat-file revocation, got %v", err)
		}
		if catFileCalls.Load() != 0 {
			t.Fatalf("revoked pre-cat-file authorization still called git cat-file %d times", catFileCalls.Load())
		}
	})

	// 3. Mismatched returned paths & malformed Git metadata MUST fail closed BEFORE any git cat-file.
	badResponses := []struct {
		name      string
		intercept string
		payload   []byte
	}{
		{
			name:      "ls_tree_different_returned_path",
			intercept: "ls-tree",
			payload:   []byte("100644 blob " + secretOID + "\tsecret.txt\x00"),
		},
		{
			name:      "ls_tree_different_authorized_path",
			intercept: "ls-tree",
			payload:   []byte("100644 blob " + otherAllowedOID + "\tother_allowed.txt\x00"),
		},
		{
			name:      "ls_tree_multiple_records",
			intercept: "ls-tree",
			payload:   []byte("100644 blob " + allowedOID + "\tallowed.txt\x00100644 blob " + secretOID + "\tsecret.txt\x00"),
		},
		{
			name:      "ls_tree_missing_nul",
			intercept: "ls-tree",
			payload:   []byte("100644 blob " + allowedOID + "\tallowed.txt"),
		},
		{
			name:      "ls_tree_missing_tab",
			intercept: "ls-tree",
			payload:   []byte("100644 blob " + allowedOID + " allowed.txt\x00"),
		},
		{
			name:      "ls_tree_invalid_oid",
			intercept: "ls-tree",
			payload:   []byte("100644 blob not-a-valid-oid\tallowed.txt\x00"),
		},
		{
			name:      "ls_tree_invalid_mode",
			intercept: "ls-tree",
			payload:   []byte("999999 blob " + allowedOID + "\tallowed.txt\x00"),
		},
		{
			name:      "ls_files_different_returned_path",
			intercept: "ls-files",
			payload:   []byte("100644 " + secretOID + " 0\tsecret.txt\x00"),
		},
		{
			name:      "ls_files_different_authorized_path",
			intercept: "ls-files",
			payload:   []byte("100644 " + otherAllowedOID + " 0\tother_allowed.txt\x00"),
		},
		{
			name:      "ls_files_missing_nul",
			intercept: "ls-files",
			payload:   []byte("100644 " + allowedOID + " 0\tallowed.txt"),
		},
		{
			name:      "ls_files_duplicate_stage",
			intercept: "ls-files",
			payload:   []byte("100644 " + allowedOID + " 0\tallowed.txt\x00100644 " + secretOID + " 0\tallowed.txt\x00"),
		},
		{
			name:      "ls_files_mixed_stage0_and_unmerged",
			intercept: "ls-files",
			payload:   []byte("100644 " + allowedOID + " 0\tallowed.txt\x00100644 " + secretOID + " 2\tallowed.txt\x00"),
		},
		{
			name:      "ls_files_invalid_stage",
			intercept: "ls-files",
			payload:   []byte("100644 " + allowedOID + " 9\tallowed.txt\x00"),
		},
		{
			name:      "ls_files_exact_and_child_ambiguous",
			intercept: "ls-files",
			payload:   []byte("100644 " + allowedOID + " 0\tallowed.txt\x00100644 " + secretOID + " 0\tallowed.txt/child\x00"),
		},
		{
			name:      "diff_index_missing_nul",
			intercept: "diff-index",
			payload:   []byte("R100\x00secret.txt\x00allowed.txt"),
		},
		{
			name:      "diff_index_truncated_rename",
			intercept: "diff-index",
			payload:   []byte("R100\x00secret.txt\x00"),
		},
		{
			name:      "diff_index_unknown_status_code",
			intercept: "diff-index",
			payload:   []byte("Z999\x00allowed.txt\x00"),
		},
		{
			name:      "diff_index_ambiguous_duplicate_rename",
			intercept: "diff-index",
			payload:   []byte("R100\x00a.txt\x00allowed.txt\x00R100\x00b.txt\x00allowed.txt\x00"),
		},
	}

	for _, tc := range badResponses {
		t.Run(tc.name, func(t *testing.T) {
			var catFileCalls atomic.Int32
			prevHook := testHookDiffPairGitRunner
			testHookDiffPairGitRunner = func(ctx context.Context, runDir string, maxBytes int, args []string, next func() ([]byte, bool, error)) ([]byte, bool, error) {
				if len(args) > 0 && args[0] == "cat-file" {
					catFileCalls.Add(1)
				}
				if len(args) > 0 && args[0] == tc.intercept {
					return tc.payload, false, nil
				}
				return next()
			}
			t.Cleanup(func() { testHookDiffPairGitRunner = prevHook })

			guard := &testRecordingGuard{workspace: dir, denied: map[string]bool{"secret.txt": true}}
			if _, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "allowed.txt", Mode: GitDiffPairStaged, Guard: guard}); !errors.Is(err, ErrGitDiffPairForbiddenPath) {
				t.Fatalf("case %s: expected ErrGitDiffPairForbiddenPath, got %v", tc.name, err)
			}
			if catFileCalls.Load() != 0 {
				t.Fatalf("case %s invoked git cat-file %d times before rejecting!", tc.name, catFileCalls.Load())
			}
		})
	}
}

func unsetTestEnv(t *testing.T, key string) {
	t.Helper()
	prev, had := os.LookupEnv(key)
	if err := os.Unsetenv(key); err != nil {
		t.Fatalf("unset %s: %v", key, err)
	}
	t.Cleanup(func() {
		if had {
			_ = os.Setenv(key, prev)
		} else {
			_ = os.Unsetenv(key)
		}
	})
}

func TestGitDiffPairWP7ReplacementObjectIntegrity(t *testing.T) {
	ctx := context.Background()

	t.Run("args_and_env_force_no_replace_objects", func(t *testing.T) {
		t.Setenv("GIT_NO_REPLACE_OBJECTS", "0")
		t.Setenv("GIT_REPLACE_REF_BASE", "refs/altreplace/")

		args := diffPairGitArgs("cat-file", "blob", "deadbeef")
		hasFlag := false
		hasConfig := false
		for i := 0; i < len(args); i++ {
			if args[i] == "--no-replace-objects" {
				hasFlag = true
			}
			if args[i] == "-c" && i+1 < len(args) && args[i+1] == "core.useReplaceRefs=false" {
				hasConfig = true
			}
		}
		if !hasFlag || !hasConfig {
			t.Fatalf("diffPairGitArgs missing replacement guard: %v", args)
		}

		for name, env := range map[string][]string{
			"sanitizedGitEnv": sanitizedGitEnv(),
			"noReplaceGitEnv": noReplaceGitEnv("GIT_OPTIONAL_LOCKS=0"),
		} {
			noReplaceCount := 0
			noReplaceVal := ""
			for _, entry := range env {
				k, v, _ := strings.Cut(entry, "=")
				if k == "GIT_REPLACE_REF_BASE" {
					t.Fatalf("%s failed to strip GIT_REPLACE_REF_BASE: %q", name, entry)
				}
				if k == "GIT_NO_REPLACE_OBJECTS" {
					noReplaceCount++
					noReplaceVal = v
				}
			}
			if noReplaceCount != 1 || noReplaceVal != "1" {
				t.Fatalf("%s expected single GIT_NO_REPLACE_OBJECTS=1, got count=%d val=%q", name, noReplaceCount, noReplaceVal)
			}
		}
	})

	t.Run("baseline_without_replace_refs", func(t *testing.T) {
		unsetTestEnv(t, "GIT_NO_REPLACE_OBJECTS")
		unsetTestEnv(t, "GIT_REPLACE_REF_BASE")

		dir, svc := initGitTestRepo(t)
		if err := os.WriteFile(filepath.Join(dir, "plain.txt"), []byte("plain-v1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGitTest(t, dir, "add", "plain.txt")
		runGitTest(t, dir, "commit", "-m", "v1")
		if err := os.WriteFile(filepath.Join(dir, "plain.txt"), []byte("plain-v2\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGitTest(t, dir, "add", "plain.txt")

		pair, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "plain.txt", Mode: GitDiffPairStaged})
		if err != nil {
			t.Fatalf("baseline staged GitDiffPair: %v", err)
		}
		if pair.Left.Content != "plain-v1\n" || pair.Right.Content != "plain-v2\n" || pair.Left.Mode != "100644" || pair.Right.Mode != "100644" {
			t.Fatalf("unexpected baseline pair: %+v", pair)
		}
	})

	t.Run("blob_replacement_content_and_env_overrides", func(t *testing.T) {
		unsetTestEnv(t, "GIT_NO_REPLACE_OBJECTS")
		unsetTestEnv(t, "GIT_REPLACE_REF_BASE")

		dir, svc := initGitTestRepo(t)
		runGitTest(t, dir, "config", "core.useReplaceRefs", "true")

		if err := os.WriteFile(filepath.Join(dir, "allowed.txt"), []byte("ORIGINAL-HEAD-BLOB\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "secret.txt"), []byte("SECRET-REPLACEMENT-PAYLOAD\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGitTest(t, dir, "add", "allowed.txt", "secret.txt")
		runGitTest(t, dir, "commit", "-m", "init")

		if err := os.WriteFile(filepath.Join(dir, "allowed.txt"), []byte("ORIGINAL-INDEX-BLOB\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGitTest(t, dir, "add", "allowed.txt")
		if err := os.WriteFile(filepath.Join(dir, "allowed.txt"), []byte("ORIGINAL-WORKTREE-BLOB\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		headOID := runGitTest(t, dir, "rev-parse", "HEAD:allowed.txt")
		indexOID := runGitTest(t, dir, "rev-parse", ":allowed.txt")
		secretOID := runGitTest(t, dir, "rev-parse", "HEAD:secret.txt")

		runGitTest(t, dir, "replace", "-f", headOID, secretOID)
		runGitTest(t, dir, "replace", "-f", indexOID, secretOID)
		runGitTest(t, dir, "update-ref", "refs/altreplace/"+headOID, secretOID)
		runGitTest(t, dir, "update-ref", "refs/altreplace/"+indexOID, secretOID)

		guard := &testRecordingGuard{
			workspace: dir,
			denied:    map[string]bool{"secret.txt": true},
		}

		envCases := []struct {
			name string
			set  func(t *testing.T)
		}{
			{
				name: "default_refs_replace",
				set: func(t *testing.T) {
					unsetTestEnv(t, "GIT_NO_REPLACE_OBJECTS")
					unsetTestEnv(t, "GIT_REPLACE_REF_BASE")
				},
			},
			{
				name: "custom_git_replace_ref_base",
				set: func(t *testing.T) {
					unsetTestEnv(t, "GIT_NO_REPLACE_OBJECTS")
					t.Setenv("GIT_REPLACE_REF_BASE", "refs/altreplace/")
				},
			},
			{
				name: "env_git_no_replace_objects_zero",
				set: func(t *testing.T) {
					t.Setenv("GIT_NO_REPLACE_OBJECTS", "0")
					t.Setenv("GIT_REPLACE_REF_BASE", "refs/altreplace/")
				},
			},
		}

		for _, tc := range envCases {
			t.Run(tc.name, func(t *testing.T) {
				tc.set(t)

				staged, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "allowed.txt", Mode: GitDiffPairStaged, Guard: guard})
				if err != nil {
					t.Fatalf("staged: %v", err)
				}
				if staged.Left.ObjectOID != headOID || staged.Left.Content != "ORIGINAL-HEAD-BLOB\n" {
					t.Fatalf("staged left mismatch: oid=%s content=%q", staged.Left.ObjectOID, staged.Left.Content)
				}
				if staged.Right.ObjectOID != indexOID || staged.Right.Content != "ORIGINAL-INDEX-BLOB\n" {
					t.Fatalf("staged right mismatch: oid=%s content=%q", staged.Right.ObjectOID, staged.Right.Content)
				}

				unstaged, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "allowed.txt", Mode: GitDiffPairUnstaged, Guard: guard})
				if err != nil {
					t.Fatalf("unstaged: %v", err)
				}
				if unstaged.Left.ObjectOID != indexOID || unstaged.Left.Content != "ORIGINAL-INDEX-BLOB\n" || unstaged.Right.Content != "ORIGINAL-WORKTREE-BLOB\n" {
					t.Fatalf("unstaged mismatch: %+v", unstaged)
				}

				h2w, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "allowed.txt", Mode: GitDiffPairHeadToWorktree, Guard: guard})
				if err != nil {
					t.Fatalf("head_to_worktree: %v", err)
				}
				if h2w.Left.ObjectOID != headOID || h2w.Left.Content != "ORIGINAL-HEAD-BLOB\n" || h2w.Right.Content != "ORIGINAL-WORKTREE-BLOB\n" {
					t.Fatalf("h2w mismatch: %+v", h2w)
				}

				// Unauthorized path remains unreadable directly.
				if _, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "secret.txt", Mode: GitDiffPairStaged, Guard: guard}); !errors.Is(err, ErrGitDiffPairForbiddenPath) {
					t.Fatalf("secret.txt must stay forbidden, got %v", err)
				}

				// Service.GitDiff (staged and unstaged) must also ignore replacement refs.
				stagedDiff, err := svc.GitDiff(ctx, "allowed.txt", true)
				if err != nil {
					t.Fatalf("GitDiff staged: %v", err)
				}
				if strings.Contains(stagedDiff.Content, "SECRET-REPLACEMENT-PAYLOAD") || !strings.Contains(stagedDiff.Content, "-ORIGINAL-HEAD-BLOB") || !strings.Contains(stagedDiff.Content, "+ORIGINAL-INDEX-BLOB") {
					t.Fatalf("GitDiff staged saw replacement: %q", stagedDiff.Content)
				}
				unstagedDiff, err := svc.GitDiff(ctx, "allowed.txt", false)
				if err != nil {
					t.Fatalf("GitDiff unstaged: %v", err)
				}
				if strings.Contains(unstagedDiff.Content, "SECRET-REPLACEMENT-PAYLOAD") || !strings.Contains(unstagedDiff.Content, "-ORIGINAL-INDEX-BLOB") || !strings.Contains(unstagedDiff.Content, "+ORIGINAL-WORKTREE-BLOB") {
					t.Fatalf("GitDiff unstaged saw replacement: %q", unstagedDiff.Content)
				}
			})
		}
	})

	t.Run("tree_mode_and_commit_replacement_refs", func(t *testing.T) {
		unsetTestEnv(t, "GIT_NO_REPLACE_OBJECTS")
		unsetTestEnv(t, "GIT_REPLACE_REF_BASE")

		dir, svc := initGitTestRepo(t)
		runGitTest(t, dir, "config", "core.useReplaceRefs", "true")

		if err := os.WriteFile(filepath.Join(dir, "app.txt"), []byte("base-v1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGitTest(t, dir, "add", "app.txt")
		runGitTest(t, dir, "commit", "-m", "v1")
		c1 := runGitTest(t, dir, "rev-parse", "HEAD")

		if err := os.WriteFile(filepath.Join(dir, "app.txt"), []byte("base-v2\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGitTest(t, dir, "add", "app.txt")
		runGitTest(t, dir, "commit", "-m", "v2")
		origCommit := runGitTest(t, dir, "rev-parse", "HEAD")
		origTree := runGitTest(t, dir, "rev-parse", "HEAD^{tree}")
		origBlob := runGitTest(t, dir, "rev-parse", "HEAD:app.txt")
		originalState, known := svc.WorkspaceState(ctx)
		if !known || !strings.HasPrefix(originalState, "ws:"+origCommit+":sha256:") {
			t.Fatalf("original workspace state: %q, known=%t", originalState, known)
		}

		forgedFile := filepath.Join(dir, ".tmp-forged")
		if err := os.WriteFile(forgedFile, []byte("FORGED-MODE-SECRET\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		forgedBlob := runGitTest(t, dir, "hash-object", "-w", forgedFile)
		_ = os.Remove(forgedFile)

		mktree := exec.Command("git", "mktree")
		mktree.Dir = dir
		mktree.Stdin = strings.NewReader("100755 blob " + forgedBlob + "\tapp.txt\n100644 blob " + forgedBlob + "\textra.txt\n")
		out, err := mktree.CombinedOutput()
		if err != nil {
			t.Fatalf("git mktree: %v: %s", err, out)
		}
		forgedTree := strings.TrimSpace(string(out))
		forgedCommit := runGitTest(t, dir, "commit-tree", forgedTree, "-p", c1, "-m", "forged")

		runGitTest(t, dir, "replace", "-f", origTree, forgedTree)
		runGitTest(t, dir, "replace", "-f", origCommit, forgedCommit)

		pair, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "app.txt", Mode: GitDiffPairStaged})
		if err != nil {
			t.Fatalf("GitDiffPair under tree/commit replace: %v", err)
		}
		if pair.Status != "unchanged" || pair.Left.Mode != "100644" || pair.Left.ObjectOID != origBlob || pair.Left.Content != "base-v2\n" {
			t.Fatalf("tree/commit replacement altered GitDiffPair: %+v", pair)
		}

		// GitStatus, SnapshotWorkspace, and GitChangedFilesBetween must also see original commit/tree only.
		status, err := svc.GitStatus(ctx)
		if err != nil {
			t.Fatalf("GitStatus: %v", err)
		}
		if len(status.Files) != 0 {
			t.Fatalf("GitStatus saw spurious changes from replace ref: %+v", status.Files)
		}
		ws := svc.SnapshotWorkspace(ctx)
		if !ws.OK || ws.Head != origCommit {
			t.Fatalf("SnapshotWorkspace mismatch: %+v", ws)
		}
		wsState, wsOK := svc.WorkspaceState(ctx)
		if !wsOK || wsState != originalState {
			t.Fatalf("WorkspaceState saw spurious replacement diff: ok=%v token=%q", wsOK, wsState)
		}
		changed, err := svc.GitChangedFilesBetween(ctx, c1, origCommit)
		if err != nil {
			t.Fatalf("GitChangedFilesBetween: %v", err)
		}
		if len(changed) != 1 || changed[0] != "app.txt" {
			t.Fatalf("GitChangedFilesBetween saw replacement commit files: %v", changed)
		}
	})

	t.Run("rename_with_replacement_refs_and_authorization", func(t *testing.T) {
		unsetTestEnv(t, "GIT_NO_REPLACE_OBJECTS")
		unsetTestEnv(t, "GIT_REPLACE_REF_BASE")

		dir, svc := initGitTestRepo(t)
		runGitTest(t, dir, "config", "core.useReplaceRefs", "true")

		if err := os.WriteFile(filepath.Join(dir, "old_ok.txt"), []byte("rename-line-1\nrename-line-2\nrename-line-3\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "old_denied.txt"), []byte("denied-1\ndenied-2\ndenied-3\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "secret.txt"), []byte("SECRET-RENAME-SUBSTITUTE\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGitTest(t, dir, "add", ".")
		runGitTest(t, dir, "commit", "-m", "init")

		oldOKBlob := runGitTest(t, dir, "rev-parse", "HEAD:old_ok.txt")
		secretBlob := runGitTest(t, dir, "rev-parse", "HEAD:secret.txt")

		runGitTest(t, dir, "mv", "old_ok.txt", "new_ok.txt")
		if err := os.WriteFile(filepath.Join(dir, "new_ok.txt"), []byte("rename-line-1\nrename-line-2\nrename-line-3-updated\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGitTest(t, dir, "add", "new_ok.txt")
		newOKBlob := runGitTest(t, dir, "rev-parse", ":new_ok.txt")
		runGitTest(t, dir, "mv", "old_denied.txt", "new_from_denied.txt")

		// Replace both old and new blobs with the secret blob.
		runGitTest(t, dir, "replace", "-f", oldOKBlob, secretBlob)
		runGitTest(t, dir, "replace", "-f", newOKBlob, secretBlob)

		guard := &testRecordingGuard{
			workspace: dir,
			denied: map[string]bool{
				"old_denied.txt": true,
				"secret.txt":     true,
			},
		}

		// Authorized rename returns exact original old/new blobs and OIDs.
		pair, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "new_ok.txt", Mode: GitDiffPairStaged, Guard: guard})
		if err != nil {
			t.Fatalf("authorized rename with replace refs: %v", err)
		}
		if pair.Status != "renamed" || pair.OldPath != "old_ok.txt" || pair.NewPath != "new_ok.txt" {
			t.Fatalf("unexpected rename metadata: %+v", pair)
		}
		if pair.Left.ObjectOID != oldOKBlob || pair.Left.Content != "rename-line-1\nrename-line-2\nrename-line-3\n" {
			t.Fatalf("rename left polluted: %+v", pair.Left)
		}
		if pair.Right.ObjectOID != newOKBlob || pair.Right.Content != "rename-line-1\nrename-line-2\nrename-line-3-updated\n" {
			t.Fatalf("rename right polluted: %+v", pair.Right)
		}

		// Rename with unauthorized old path still fails closed before cat-file.
		var catFileCalls atomic.Int32
		prevHook := testHookDiffPairGitRunner
		testHookDiffPairGitRunner = func(ctx context.Context, runDir string, maxBytes int, args []string, next func() ([]byte, bool, error)) ([]byte, bool, error) {
			if len(args) > 0 && args[0] == "cat-file" {
				catFileCalls.Add(1)
			}
			return next()
		}
		t.Cleanup(func() { testHookDiffPairGitRunner = prevHook })

		if _, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "new_from_denied.txt", Mode: GitDiffPairStaged, Guard: guard}); !errors.Is(err, ErrGitDiffPairForbiddenPath) {
			t.Fatalf("rename from denied old path must fail closed, got %v", err)
		}
		if catFileCalls.Load() != 0 {
			t.Fatalf("denied rename invoked cat-file %d times", catFileCalls.Load())
		}
	})

	t.Run("tampered_cat_file_blob_bytes_rejected_by_oid_verification", func(t *testing.T) {
		dir, svc := initGitTestRepo(t)
		if err := os.WriteFile(filepath.Join(dir, "allowed.txt"), []byte("authentic-content\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGitTest(t, dir, "add", "allowed.txt")
		runGitTest(t, dir, "commit", "-m", "init")

		prevHook := testHookDiffPairGitRunner
		testHookDiffPairGitRunner = func(ctx context.Context, runDir string, maxBytes int, args []string, next func() ([]byte, bool, error)) ([]byte, bool, error) {
			if len(args) >= 2 && args[0] == "cat-file" && args[1] == "blob" {
				return []byte("SUBSTITUTED-TAMPERED-BYTES\n"), false, nil
			}
			return next()
		}
		t.Cleanup(func() { testHookDiffPairGitRunner = prevHook })

		if _, err := svc.GitDiffPair(ctx, GitDiffPairRequest{Path: "allowed.txt", Mode: GitDiffPairStaged}); !errors.Is(err, ErrGitDiffPairForbiddenPath) {
			t.Fatalf("expected ErrGitDiffPairForbiddenPath on blob OID mismatch, got %v", err)
		}
	})
}
