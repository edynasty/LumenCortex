package runtime

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWP8FilesAndGitOrdinary(t *testing.T) {
	ctx := context.Background()
	e, root := worktreeEngine(t)
	c, err := e.WP8OpenCheckout(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	file, err := e.WP8ReadScoped(ctx, c, "README.md")
	if err != nil || file.Content != "base\n" || file.Revision == "" {
		t.Fatalf("read %+v %v", file, err)
	}
	if _, err := e.WP8ReadScoped(ctx, c, "missing"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing file error %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("next 文\n"), 0644); err != nil {
		t.Fatal(err)
	}
	v, ok, err := c.Status(ctx)
	if err != nil || !ok || len(v) != 1 || v[0].Path != "README.md" || v[0].Worktree != "M" {
		t.Fatalf("status %+v %v %v", v, ok, err)
	}
	patch, err := c.Patch(ctx, "", false)
	if err != nil || patch.Truncated || !strings.Contains(patch.Content, "+next 文\n") {
		t.Fatalf("patch %+v %v", patch, err)
	}
	gitIn(t, root, "add", "--", "README.md")
	patch, err = c.Patch(ctx, "README.md", true)
	if err != nil || !patch.Staged || !strings.Contains(patch.Content, "+next 文\n") {
		t.Fatalf("staged patch %+v %v", patch, err)
	}
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte{0, 1, 2}, 0644); err != nil {
		t.Fatal(err)
	}
	if p, err := c.Patch(ctx, "README.md", false); err == nil || p.Content != "" {
		t.Fatalf("binary patch %+v %v", p, err)
	}
}
func TestWP8BoundCheckoutAndInventory(t *testing.T) {
	ctx := context.Background()
	e, root := worktreeEngine(t)
	session, identity := attachedSession(t, e, "fixture checkout")
	c, err := e.WP8OpenCheckout(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	main, err := e.WP8OpenCheckout(ctx, "")
	if err != nil || main.Identity() == c.Identity() {
		t.Fatalf("worktree did not retain distinct identity: %v", err)
	}
	if err := os.WriteFile(filepath.Join(identity.Path, "README.md"), []byte("one [字]\n"), 0644); err != nil {
		t.Fatal(err)
	}
	r, _, engine, err := c.Inventory(ctx, "searchText", "", "[字]")
	if err != nil || engine != "go" || len(r) != 1 || r[0].Path != "README.md" || r[0].Line != 1 || r[0].Text != "one [字]" {
		t.Fatalf("scoped inventory %+v %s %v", r, engine, err)
	}
	if d, err := os.ReadFile(filepath.Join(root, "README.md")); err != nil || string(d) != "base\n" {
		t.Fatal("main checkout changed")
	}
	if err := os.Rename(identity.Path, identity.Path+"-moved"); err != nil {
		t.Fatal(err)
	}
	_, err = e.WP8OpenCheckout(ctx, session.ID)
	var missing *WorktreeMissingError
	if !errors.As(err, &missing) {
		t.Fatalf("deleted checkout lost typed witness: %v", err)
	}
}
