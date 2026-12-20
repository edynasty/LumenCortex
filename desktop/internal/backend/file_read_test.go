package backend

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

// The IDE's editor reads a file through Core and is told, as a word, why Core would not read one
// (module-3-ide/DESIGN.md §2.5): the page never matches error text.
func TestReadWorkspaceFileReturnsTheFileOrCoresReason(t *testing.T) {
	root := t.TempDir()
	write := func(rel string, data []byte) {
		t.Helper()
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("src/main.go", []byte("\uFEFFpackage main\r\n"))
	write("logo.bin", []byte{0x89, 'P', 'N', 'G', 0})
	write("big.txt", bytes.Repeat([]byte("a"), 4<<20+1))
	r := newTestRuntime(t)
	defer r.Close()
	ctx := context.Background()
	if _, err := r.OpenWorkspace(ctx, root); err != nil {
		t.Fatal(err)
	}
	// A state directory Core protects by name inside the workspace's .lumencortex (ADR-0016 D5).
	write(".lumencortex/runs/data.txt", []byte("state"))

	got, err := r.ReadWorkspaceFile(ctx, "src/main.go")
	if err != nil || got.Problem != "" || got.File == nil {
		t.Fatalf("text file: %+v err=%v", got, err)
	}
	if f := got.File; f.Path != "src/main.go" || f.Content != "package main\r\n" || !f.BOM || f.EOL != "crlf" || f.Binary || f.Revision == "" || f.Size != int64(len("\uFEFFpackage main\r\n")) {
		t.Fatalf("text file=%+v", *f)
	}
	if binary, err := r.ReadWorkspaceFile(ctx, "logo.bin"); err != nil || binary.File == nil || !binary.File.Binary || binary.File.Content != "" {
		t.Fatalf("binary file: %+v err=%v", binary, err)
	}

	for path, want := range map[string]string{
		"gone.go":                    FileNotFound,
		"src":                        FileNotRegular,
		"big.txt":                    FileTooLarge,
		".lumencortex/runs/data.txt": FileRefused,
	} {
		read, err := r.ReadWorkspaceFile(ctx, path)
		if err != nil || read.Problem != want || read.File != nil {
			t.Errorf("%s: %+v err=%v, want problem %q", path, read, err, want)
		}
	}
	// The Host's PAYLOAD_TOO_LARGE carries no size and the adapter does not list the checkout after the
	// Host answered (DT04-CR-07): the page says "too large" without a size.
	if read, _ := r.ReadWorkspaceFile(ctx, "big.txt"); read.Size != 0 {
		t.Errorf("too large through the Host: size %d, want 0 (unknown)", read.Size)
	}
	// Leaving the checkout is refused like a protected path: the Host answers both with
	// PERMISSION_DENIED and the page explains both with one generic sentence (DT04-CR-06).
	if read, err := r.ReadWorkspaceFile(ctx, "../outside.txt"); err != nil || read.Problem != FileRefused {
		t.Fatalf("a path out of the checkout: %+v err=%v, want problem %q", read, err, FileRefused)
	}
}

func TestSessionReadWorkspaceFileReadsTheSessionsCheckout(t *testing.T) {
	root := setupGitWorkspace(t)
	r := newTestRuntime(t)
	defer r.Close()
	ctx := context.Background()
	if _, err := r.OpenWorkspace(ctx, root); err != nil {
		t.Fatal(err)
	}
	trustOpen(t, r)
	isolated, identity := worktreeSession(t, r, "isolated task")
	if err := os.WriteFile(filepath.Join(identity.Path, "README.md"), []byte("worktree copy\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	worktree, err := r.SessionReadWorkspaceFile(ctx, isolated.ID, "README.md")
	if err != nil || worktree.File == nil || worktree.File.Content != "worktree copy\n" {
		t.Fatalf("worktree read: %+v err=%v", worktree, err)
	}
	// The Host does not provide a size for a refused read; do not list to fill it in.
	if err := os.WriteFile(filepath.Join(identity.Path, "big.txt"), bytes.Repeat([]byte("a"), 4<<20+1), 0o644); err != nil {
		t.Fatal(err)
	}
	if big, err := r.SessionReadWorkspaceFile(ctx, isolated.ID, "big.txt"); err != nil || big.Problem != FileTooLarge || big.Size != 0 || big.File != nil {
		t.Fatalf("too large in the worktree: %+v err=%v, want problem %q without size or content", big, err, FileTooLarge)
	}
	if absent, err := r.SessionReadWorkspaceFile(ctx, isolated.ID, "absent.txt"); err != nil || absent.Problem != FileNotFound || absent.File != nil {
		t.Fatalf("absent file in live worktree: %+v err=%v", absent, err)
	}
	project, err := r.ReadWorkspaceFile(ctx, "README.md")
	if err != nil || project.File == nil || project.File.Content == "worktree copy\n" || project.File.Revision == worktree.File.Revision {
		t.Fatalf("the project checkout must keep its own README: %+v err=%v", project, err)
	}

	if err := os.RemoveAll(identity.Path); err != nil {
		t.Fatal(err)
	}
	if gone, err := r.SessionReadWorkspaceFile(ctx, isolated.ID, "README.md"); err != nil || gone.Problem != FileWorktreeMissing || gone.File != nil || gone.Size != 0 {
		t.Fatalf("removed worktree: %+v err=%v, want problem %q", gone, err, FileWorktreeMissing)
	}
}

func TestReadWorkspaceFileWithoutAWorkspace(t *testing.T) {
	r := newTestRuntime(t)
	if _, err := r.ReadWorkspaceFile(context.Background(), "a.txt"); err != ErrNoWorkspace {
		t.Fatalf("err=%v", err)
	}
	if _, err := r.SessionReadWorkspaceFile(context.Background(), "s1", "a.txt"); err != ErrNoWorkspace {
		t.Fatalf("err=%v", err)
	}
}
