package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/session"
)

func TestWP8R301ProtectedGitSymlinkRejects(t *testing.T) {
	ctx := context.Background()
	e, root := worktreeEngine(t)
	c, err := e.WP8OpenCheckout(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(".git", "config"), filepath.Join(root, "git-config-link")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"git-config-link", ".git/config", "nested/../git-config-link"} {
		if _, err := e.WP8ReadScoped(ctx, c, path); !errors.Is(err, ErrProtectedPath) {
			t.Fatalf("readScoped(%q) = %v, want ErrProtectedPath", path, err)
		}
	}
	if rows, _, _, err := c.Inventory(ctx, "list", "", ""); err != nil {
		t.Fatal(err)
	} else {
		for _, row := range rows {
			if row.Path == "git-config-link" {
				t.Fatalf("protected symlink was inventoried: %+v", row)
			}
		}
	}

	handle, identity := attachedSession(t, e, "linked worktree")
	_ = handle
	wc, err := e.WP8OpenCheckout(ctx, handle.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(".git", filepath.Join(identity.Path, "leak")); err != nil {
		t.Fatal(err)
	}
	_, err = e.WP8ReadScoped(ctx, wc, "leak")
	if !errors.Is(err, ErrProtectedPath) {
		t.Fatalf("linked-worktree .git indirection = %v, want ErrProtectedPath", err)
	}
	if err != nil && strings.Contains(err.Error(), identity.Path) {
		t.Fatalf("error disclosed physical checkout path: %v", err)
	}
}

func TestWP8R302SubdirGitScopeAndNonRepo(t *testing.T) {
	ctx := context.Background()
	base := physical(t, t.TempDir())
	initGitRepo(t, base)
	sub := filepath.Join(base, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "sibling-secret.txt"), []byte("SIBLING_SENTINEL\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "in-scope.txt"), []byte("in scope\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, base, "add", "sibling-secret.txt", "sub/in-scope.txt")
	if err := os.WriteFile(filepath.Join(base, "sibling-secret.txt"), []byte("SIBLING_SENTINEL_CHANGED\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "in-scope.txt"), []byte("in scope changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e, err := Open(Options{Workspace: sub})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	c, err := e.WP8OpenCheckout(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	rows, _, err := c.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	inScope := false
	for _, row := range rows {
		if strings.Contains(row.Path, "sibling-secret") || strings.HasPrefix(row.Path, "../") || strings.HasPrefix(row.Path, "sub/") {
			t.Fatalf("status escaped checkout or used repo-relative path: %+v", row)
		}
		if row.Path == "in-scope.txt" {
			inScope = true
		}
	}
	if !inScope {
		t.Fatalf("in-scope tracked edit missing from status: %+v", rows)
	}
	patch, err := c.Patch(ctx, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(patch.Content, "SIBLING_SENTINEL") || strings.Contains(patch.Content, "sibling-secret") {
		t.Fatalf("patch leaked sibling checkout content: %q", patch.Content)
	}
	if !strings.Contains(patch.Content, "in scope changed") {
		t.Fatalf("patch missed in-scope edit: %q", patch.Content)
	}
	gitIn(t, base, "add", "sub/in-scope.txt", "sibling-secret.txt")
	staged, err := c.Patch(ctx, "", true)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(staged.Content, "SIBLING_SENTINEL") || strings.Contains(staged.Content, "sibling-secret") || !strings.Contains(staged.Content, "in scope changed") {
		t.Fatalf("staged patch not confined to checkout: %q", staged.Content)
	}

	plain := physical(t, t.TempDir())
	pe, err := Open(Options{Workspace: plain})
	if err != nil {
		t.Fatal(err)
	}
	defer pe.Close()
	pc, err := pe.WP8OpenCheckout(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := pc.Status(ctx); !errors.Is(err, repository.ErrNotGitRepository) {
		t.Fatalf("non-git status = %v, want ErrNotGitRepository", err)
	}
	if _, err := pc.Patch(ctx, "", false); !errors.Is(err, repository.ErrNotGitRepository) {
		t.Fatalf("non-git patch = %v, want ErrNotGitRepository", err)
	}
}

func TestWP8R308DirectoryRevisionRejects(t *testing.T) {
	ctx := context.Background()
	e, root := worktreeEngine(t)
	if err := os.Mkdir(filepath.Join(root, "plain-dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	c, err := e.WP8OpenCheckout(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.WP8Revision(ctx, "plain-dir"); !errors.Is(err, ErrNotRegularFile) {
		t.Fatalf("directory revision = %v, want ErrNotRegularFile", err)
	}
}

func TestWP8R309CheckoutIntegrityMissingImpostorAndFencedOwner(t *testing.T) {
	ctx := context.Background()
	e, _ := worktreeEngine(t)
	owner, identity := attachedSession(t, e, "owner")
	if err := os.RemoveAll(identity.Path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(identity.Path, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := e.WP8OpenCheckout(ctx, owner.ID); !errors.Is(err, ErrWP8CheckoutUnavailable) {
		t.Fatalf("impostor unregistered checkout = %v, want ErrWP8CheckoutUnavailable", err)
	}

	owner2, identity2 := attachedSession(t, e, "owner-missing")
	checkout, err := e.WP8OpenCheckout(ctx, owner2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(identity2.Path, identity2.Path+"-aside"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.WP8ReadScoped(ctx, checkout, "README.md"); !errors.Is(err, ErrWorktreeMissing) {
		t.Fatalf("mid-read missing checkout = %v, want ErrWorktreeMissing", err)
	}
	if err := os.Rename(identity2.Path+"-aside", identity2.Path); err != nil {
		t.Fatal(err)
	}

	invalid := newTestSession(t, e, "invalid-binding")
	bad, err := json.Marshal(SessionRuntime{Kind: RuntimeWorktree, Path: filepath.Join(physical(t, t.TempDir()), "outside"), Branch: "lumencortex/outside", Owner: invalid.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.store.SetCoreMetadataKey(ctx, invalid.ID, session.MetadataKeyRuntime, bad); err != nil {
		t.Fatal(err)
	}
	if _, err := e.WP8OpenCheckout(ctx, invalid.ID); !errors.Is(err, ErrWP8CheckoutUnavailable) {
		t.Fatalf("invalid binding = %v, want ErrWP8CheckoutUnavailable", err)
	}

	owner3, identity3 := attachedSession(t, e, "fenced-owner")
	borrower := newTestSession(t, e, "borrower")
	raw, err := json.Marshal(identity3)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.store.SetCoreMetadataKey(ctx, borrower.ID, session.MetadataKeyRuntime, raw); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.RevokeSession(ctx, owner3.ID, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.WP8OpenCheckout(ctx, borrower.ID); !errors.Is(err, session.ErrFenced) {
		t.Fatalf("borrower of fenced owner = %v, want ErrFenced", err)
	}
}

func TestWP8R310UnmergedPatchTypedRefusal(t *testing.T) {
	ctx := context.Background()
	e, root := worktreeEngine(t)
	// Build a real unmerged index entry without committing a merge.
	baseBlob := gitInStdin(t, root, "base\n", "hash-object", "-w", "--stdin")
	oursBlob := gitInStdin(t, root, "ours\n", "hash-object", "-w", "--stdin")
	theirsBlob := gitInStdin(t, root, "theirs\n", "hash-object", "-w", "--stdin")
	input := fmt.Sprintf("100644 %s 1\tconflict.txt\n100644 %s 2\tconflict.txt\n100644 %s 3\tconflict.txt\n", baseBlob, oursBlob, theirsBlob)
	gitInStdin(t, root, input, "update-index", "--index-info")
	markers := "<<<<<<<\nours\n=======\ntheirs\n>>>>>>>\n"
	if err := os.WriteFile(filepath.Join(root, "conflict.txt"), []byte(markers), 0o644); err != nil {
		t.Fatal(err)
	}
	unmerged := gitIn(t, root, "ls-files", "-u", "--", "conflict.txt")
	if len(strings.Split(strings.TrimSpace(unmerged), "\n")) != 3 {
		t.Fatalf("ls-files -u did not show 3 unmerged stages: %q", unmerged)
	}
	raw, err := os.ReadFile(filepath.Join(root, "conflict.txt"))
	if err != nil || !strings.Contains(string(raw), "<<<<<<<") {
		t.Fatalf("conflict marker file not in place: %q err=%v", raw, err)
	}
	c, err := e.WP8OpenCheckout(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Patch(ctx, "", false); !errors.Is(err, repository.ErrGitDiffPairForbiddenPath) {
		t.Fatalf("unmerged unstaged patch = %v, want typed ErrGitDiffPairForbiddenPath", err)
	}
	if _, err := c.Patch(ctx, "", true); !errors.Is(err, repository.ErrGitDiffPairForbiddenPath) {
		t.Fatalf("unmerged staged patch = %v, want typed ErrGitDiffPairForbiddenPath", err)
	}
}

func gitInStdin(t *testing.T, dir, input string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s: %v: %s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestWP8R302MissingFileStillNotExist(t *testing.T) {
	e, _ := worktreeEngine(t)
	c, err := e.WP8OpenCheckout(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.WP8ReadScoped(context.Background(), c, "missing.txt"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("ordinary missing file changed contract: %v", err)
	}
}

func TestWP8R318InventoryReasonPriority(t *testing.T) {
	e, root := worktreeEngine(t)
	if err := os.WriteFile(filepath.Join(root, "a-big"), []byte(strings.Repeat("b", 200<<10)), 0o644); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(outside, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "z-escape")); err != nil {
		t.Fatal(err)
	}
	c, err := e.WP8OpenCheckout(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	// The oversized file (source_cap) sorts before the escaping symlink
	// (entries_withheld); the higher-priority source_cap reason must survive.
	_, reason, _, err := c.Inventory(context.Background(), "search", "", "nomatch-r3")
	if err != nil {
		t.Fatal(err)
	}
	if reason != "source_cap" {
		t.Fatalf("reason priority overwritten: got %q want source_cap", reason)
	}
}
