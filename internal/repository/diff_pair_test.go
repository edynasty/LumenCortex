package repository

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
