package repository

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func gitIn(t *testing.T, root string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.email=t@t", "-c", "user.name=t"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}

// A files snapshot names each path once with its blob, records a missing path as absent, leaves out
// a path that is not inside the workspace and says so, and its ref moves only when a blob does.
func TestSnapshotFiles(t *testing.T) {
	s, root := blobWorkspace(t)
	write(t, filepath.Join(root, "a.txt"), "one\n")
	ctx := context.Background()

	snap, err := s.SnapshotFiles(ctx, []string{"a.txt", filepath.Join(root, "a.txt"), "missing.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if !snap.Complete || len(snap.Files) != 2 {
		t.Fatalf("snapshot = %+v, want a.txt and missing.txt, complete", snap)
	}
	if blob, ok := snap.Blob("missing.txt"); !ok || blob != BlobAbsent {
		t.Fatalf("missing.txt = %q %v, want absent", blob, ok)
	}
	first, _ := snap.Blob("a.txt")
	if len(first) != 40 {
		t.Fatalf("a.txt blob = %q", first)
	}

	again, _ := s.SnapshotFiles(ctx, []string{"missing.txt", "a.txt"})
	if again.Ref() != snap.Ref() {
		t.Fatalf("same state, different refs: %s %s", snap.Ref(), again.Ref())
	}
	write(t, filepath.Join(root, "a.txt"), "two\n")
	changed, _ := s.SnapshotFiles(ctx, []string{"a.txt", "missing.txt"})
	if changed.Ref() == snap.Ref() {
		t.Fatal("a changed blob kept the ref")
	}

	outside, _ := s.SnapshotFiles(ctx, []string{"../x", "a.txt"})
	if outside.Complete || len(outside.Files) != 1 {
		t.Fatalf("escaping path: %+v, want it left out and the snapshot incomplete", outside)
	}
	if err := os.MkdirAll(filepath.Join(root, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	dir, _ := s.SnapshotFiles(ctx, []string{"dir"})
	if dir.Complete || len(dir.Files) != 1 || dir.Files[0].Blob != "" {
		t.Fatalf("directory: %+v, want an unknown blob and incomplete", dir)
	}
}

// The workspace snapshot sees a modified tracked file, a new untracked file and a deletion; it does
// not see an ignored file; a commit in between moves HEAD and makes the change list partial.
func TestWorkspaceSnapshotChanges(t *testing.T) {
	s, root := blobWorkspace(t)
	write(t, filepath.Join(root, "tracked.txt"), "v1\n")
	write(t, filepath.Join(root, "gone.txt"), "x\n")
	write(t, filepath.Join(root, ".gitignore"), "ignored.log\n")
	gitIn(t, root, "add", ".")
	gitIn(t, root, "commit", "-q", "-m", "init")
	ctx := context.Background()

	pre := s.SnapshotWorkspace(ctx)
	if !pre.OK || !pre.Complete || pre.Head == "" {
		t.Fatalf("pre = %+v", pre)
	}
	write(t, filepath.Join(root, "tracked.txt"), "v2 longer\n")
	write(t, filepath.Join(root, "new.txt"), "n\n")
	write(t, filepath.Join(root, "ignored.log"), "i\n")
	if err := os.Remove(filepath.Join(root, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	post := s.SnapshotWorkspace(ctx)
	changed, complete := ChangedPaths(pre, post)
	if fmt.Sprint(changed) != "[gone.txt new.txt tracked.txt]" || !complete {
		t.Fatalf("changed = %v complete=%v", changed, complete)
	}
	if pre.Ref() == post.Ref() {
		t.Fatal("refs equal across a change")
	}

	// A second write to an already-dirty file is seen through its size and modification time.
	time.Sleep(10 * time.Millisecond)
	write(t, filepath.Join(root, "tracked.txt"), "v3 even longer\n")
	third := s.SnapshotWorkspace(ctx)
	if changed, _ := ChangedPaths(post, third); fmt.Sprint(changed) != "[tracked.txt]" {
		t.Fatalf("rewrite of a dirty file: %v", changed)
	}

	gitIn(t, root, "add", ".")
	gitIn(t, root, "commit", "-q", "-m", "second")
	committed := s.SnapshotWorkspace(ctx)
	if _, complete := ChangedPaths(third, committed); complete {
		t.Fatal("a moved HEAD must make the change list partial")
	}
}

func TestWorkspaceSnapshotContentChange(t *testing.T) {
	s, root := blobWorkspace(t)
	ctx := t.Context()
	for _, p := range []string{"mode", "tracked", "cached", ".gitignore"} {
		write(t, filepath.Join(root, p), "ignored/\n")
	}
	gitIn(t, root, "config", "core.filemode", "true")
	gitIn(t, root, "add", ".")
	gitIn(t, root, "commit", "-qm", "base")
	for _, p := range []string{"touched", "staged", "rewritten", "removed", "ignored/hidden"} {
		write(t, filepath.Join(root, p), "one\n")
	}
	stamp := time.Unix(123456789, 0)
	setTime := func(name string) {
		t.Helper()
		if err := os.Chtimes(filepath.Join(root, name), stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	setTime("rewritten")
	pre := s.SnapshotWorkspace(ctx)
	setTime("touched")
	write(t, filepath.Join(root, "rewritten"), "two\n")
	setTime("rewritten") // same size and mtime, different bytes
	write(t, filepath.Join(root, "tracked"), "changed\n")
	write(t, filepath.Join(root, "created"), "new\n")
	if err := os.Remove(filepath.Join(root, "removed")); err != nil {
		t.Fatal(err)
	}
	gitIn(t, root, "add", "staged")
	gitIn(t, root, "add", "-f", "ignored/hidden")
	gitIn(t, root, "rm", "--cached", "cached")
	gitIn(t, root, "update-index", "--chmod=+x", "mode")
	post := s.SnapshotWorkspace(ctx)
	paths, whole := ChangedPaths(pre, post)
	files, err := s.SnapshotFiles(ctx, paths)
	if err != nil || !whole || !files.Complete {
		t.Fatalf("incomplete observation: %v %v %v", paths, whole, err)
	}
	want := map[string]bool{"mode": false, "cached": false, "touched": false, "staged": false, "ignored/hidden": false,
		"rewritten": true, "removed": true, "tracked": true, "created": true}
	for _, f := range files.Files {
		digest, changed := pre.ContentChange(post, f)
		if expected, ok := want[f.Path]; !ok || changed != expected || (digest == "") != (f.Path == "ignored/hidden") {
			t.Fatalf("path %q: changed=%t digest=%q", f.Path, changed, digest)
		}
		delete(want, f.Path)
	}
	if len(want) != 0 {
		t.Fatalf("missing mutation edges: %v", want)
	}
}

func TestWorkspaceSnapshotHeadIdentity(t *testing.T) {
	s, root := blobWorkspace(t)
	ctx := t.Context()
	check := func(before, after WorkspaceSnapshot) {
		t.Helper()
		paths, complete := ChangedPaths(before, after)
		if !before.OK || !after.OK || before.Head != after.Head || before.Ref() == after.Ref() || before.Unchanged(after) || complete || len(paths) != 0 {
			t.Fatalf("same-oid HEAD transition: before=%+v after=%+v paths=%v complete=%t", before, after, paths, complete)
		}
	}
	unborn := s.SnapshotWorkspace(ctx)
	gitIn(t, root, "symbolic-ref", "HEAD", "refs/heads/snapshot-unborn")
	other := s.SnapshotWorkspace(ctx)
	check(unborn, other)
	if state, ok := s.WorkspaceState(ctx); !ok || state != other.Ref() || other.Head != "" {
		t.Fatalf("named unborn branch was not observed: %q %t %+v", state, ok, other)
	}
	gitIn(t, root, "commit", "-q", "--allow-empty", "-m", "first")
	branch := s.SnapshotWorkspace(ctx)
	gitIn(t, root, "checkout", "-qb", "snapshot-next")
	next := s.SnapshotWorkspace(ctx)
	check(branch, next)
	gitIn(t, root, "checkout", "-q", "--detach")
	detached := s.SnapshotWorkspace(ctx)
	check(next, detached)
	gitIn(t, root, "checkout", "-qb", "(detached)")
	check(detached, s.SnapshotWorkspace(ctx))
}

func TestWorkspaceSnapshotLinkedCheckoutAndScope(t *testing.T) {
	main, root := blobWorkspace(t)
	write(t, filepath.Join(root, "sub", "file"), "base\n")
	gitIn(t, root, "add", ".")
	gitIn(t, root, "commit", "-qm", "base")
	linked := filepath.Join(t.TempDir(), "linked")
	gitIn(t, root, "worktree", "add", "-q", "--detach", linked)
	s, err := New(filepath.Join(linked, "sub"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	t.Setenv("GIT_DIR", filepath.Join(root, ".git"))
	t.Setenv("GIT_WORK_TREE", root)
	pre := s.SnapshotWorkspace(ctx)
	if !pre.OK || !pre.Complete || !pre.MatchesWorkspace(s) || pre.MatchesWorkspace(main) || pre.Head != main.SnapshotWorkspace(ctx).Head {
		t.Fatalf("linked workspace selected the wrong checkout: %+v", pre)
	}
	write(t, filepath.Join(root, "sub", "file"), "other checkout\n")
	write(t, filepath.Join(linked, "sibling"), "outside workspace\n")
	if !pre.Unchanged(s.SnapshotWorkspace(ctx)) {
		t.Fatal("an unrelated path changed the linked subdirectory snapshot")
	}
	write(t, filepath.Join(linked, "sub", "file"), "new value\n")
	post := s.SnapshotWorkspace(ctx)
	if paths, complete := ChangedPaths(pre, post); !complete || fmt.Sprint(paths) != "[file]" {
		t.Fatalf("linked subdir change: paths=%v complete=%v", paths, complete)
	}
	if paths, complete := ChangedPaths(main.SnapshotWorkspace(ctx), post); complete || len(paths) != 0 {
		t.Fatalf("foreign checkout produced edges %v complete=%v", paths, complete)
	}
}

// Outside a git work tree there is no workspace snapshot, and no change list.
func TestWorkspaceSnapshotOutsideGit(t *testing.T) {
	root := t.TempDir()
	s, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	snap := s.SnapshotWorkspace(context.Background())
	if snap.OK || snap.Ref() != "" {
		t.Fatalf("snapshot = %+v", snap)
	}
	if changed, complete := ChangedPaths(snap, snap); changed != nil || complete {
		t.Fatalf("changed = %v complete=%v", changed, complete)
	}
}

// Snapshots never write the repository: they work while another git command holds index.lock, they
// do not create index.lock, and they leave the index file untouched even when its stat cache is stale.
func TestSnapshotsDoNotTakeTheIndexLock(t *testing.T) {
	s, root := blobWorkspace(t)
	write(t, filepath.Join(root, "a.txt"), "a\n")
	gitIn(t, root, "add", ".")
	gitIn(t, root, "commit", "-q", "-m", "init")
	// Backdate the tracked file without changing it: its stat no longer matches the index, so a plain
	// `git status` would refresh and rewrite the index (checked by hand: it does without
	// GIT_OPTIONAL_LOCKS=0).
	past := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(filepath.Join(root, "a.txt"), past, past); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	index := filepath.Join(root, ".git", "index")
	before, err := os.Stat(index)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	lock := filepath.Join(root, ".git", "index.lock")
	if err := os.WriteFile(lock, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	snap := s.SnapshotWorkspace(ctx)
	files, err := s.SnapshotFiles(ctx, []string{"a.txt"})
	if !snap.OK || err != nil || !files.Complete {
		t.Fatalf("with index.lock held: workspace=%+v files=%+v err=%v", snap, files, err)
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}

	_ = s.SnapshotWorkspace(ctx)
	if _, err := os.Stat(lock); !os.IsNotExist(err) {
		t.Fatalf("snapshot left index.lock: %v", err)
	}
	after, err := os.Stat(index)
	if err != nil {
		t.Fatal(err)
	}
	if !after.ModTime().Equal(before.ModTime()) || after.Size() != before.Size() {
		t.Fatalf("index rewritten: %v/%d -> %v/%d", before.ModTime(), before.Size(), after.ModTime(), after.Size())
	}
}
