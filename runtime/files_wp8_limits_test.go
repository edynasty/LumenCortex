package runtime

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/repository"
)

func TestWP8GitStatusCutIsNotClean(t *testing.T) {
	e, root := worktreeEngine(t)
	ctx := context.Background()
	c, err := e.WP8OpenCheckout(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	// A real Git status exceeds the native bounded observation. Name lengths
	// remain below the filesystem component cap.
	dir := filepath.Join(root, strings.Repeat("d", 180))
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < repository.MaxStatusBytes/380+3; i++ {
		name := fmt.Sprintf("%06d%s", i, strings.Repeat("n", 197))
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0644); err != nil {
			t.Fatal(err)
		}
	}
	rows, complete, err := c.Status(ctx)
	if err != nil || complete || len(rows) == 0 {
		t.Fatalf("partial status complete=%v rows=%d err=%v", complete, len(rows), err)
	}
	for _, row := range rows {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(row.Path))); err != nil {
			t.Fatalf("partial record %q", row.Path)
		}
	}
}

func TestWP8EditHistoryEvictedIsNotGitDiff(t *testing.T) {
	e, _ := worktreeEngine(t)
	ctx := context.Background()
	var rev, evicted string
	for i := 0; i < 12; i++ {
		written, err := e.WriteWorkspaceFileCAS(ctx, WriteWorkspaceFileRequest{
			Principal: "operator", Path: "notes.txt", Content: fmt.Sprintf("line %d\n", i), CreateIfMissing: i == 0, ExpectedRevision: rev,
		})
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			evicted = written.Revision
		}
		rev = written.Revision
	}
	if _, patch, err := e.WP8EditDiff(ctx, "notes.txt", evicted, rev); !WP8UnknownRevision(err) || patch != "" {
		t.Fatalf("evicted endpoint patch=%q err=%v", patch, err)
	}
	if resolved, patch, err := e.WP8EditDiff(ctx, "notes.txt", rev, ""); err != nil || resolved != rev || patch != "" {
		t.Fatalf("held disk endpoint rev=%q patch=%q err=%v", resolved, patch, err)
	}
}

func TestWP8EditDiffLiveDiskExternalChangeAndUntrackedRefusal(t *testing.T) {
	e, root := worktreeEngine(t)
	ctx := context.Background()

	// Git-tracked file never edited via editing.Engine must refuse unknown_rev, never approximate via git diff.
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("git-only edit\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, patch, err := e.WP8EditDiff(ctx, "README.md", "", ""); !WP8UnknownRevision(err) || patch != "" {
		t.Fatalf("untracked editing history fell back to git diff: patch=%q err=%v", patch, err)
	}

	written, err := e.WriteWorkspaceFileCAS(ctx, WriteWorkspaceFileRequest{
		Principal: "operator", Path: "live.txt", Content: "committed v1\n", CreateIfMissing: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	// External modification on disk not in editing revisionHistory: empty afterRev must resolve atomically from disk.
	if err := os.WriteFile(filepath.Join(root, "live.txt"), []byte("external disk v2\n"), 0644); err != nil {
		t.Fatal(err)
	}
	diskRev, err := e.FileRevision(ctx, "live.txt")
	if err != nil || diskRev == "" || diskRev == written.Revision {
		t.Fatalf("expected distinct live disk revision: disk=%q committed=%q err=%v", diskRev, written.Revision, err)
	}
	resolved, patch, err := e.WP8EditDiff(ctx, "live.txt", written.Revision, "")
	if err != nil || resolved != diskRev || !strings.Contains(patch, "-committed v1") || !strings.Contains(patch, "+external disk v2") {
		t.Fatalf("live disk edit diff failed: resolved=%q want=%q patch=%q err=%v", resolved, diskRev, patch, err)
	}
	// External deletion on disk: empty afterRev resolves to "" with deletion patch.
	if err := os.Remove(filepath.Join(root, "live.txt")); err != nil {
		t.Fatal(err)
	}
	resolved, patch, err = e.WP8EditDiff(ctx, "live.txt", written.Revision, "")
	if err != nil || resolved != "" || !strings.Contains(patch, "-committed v1") {
		t.Fatalf("deleted live disk edit diff failed: resolved=%q patch=%q err=%v", resolved, patch, err)
	}
}
