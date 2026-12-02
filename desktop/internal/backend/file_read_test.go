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
	r := New()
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
		".lumencortex/runs/data.txt": FileProtected,
	} {
		read, err := r.ReadWorkspaceFile(ctx, path)
		if err != nil || read.Problem != want || read.File != nil {
			t.Errorf("%s: %+v err=%v, want problem %q", path, read, err, want)
		}
	}
	// Core names the size of a file too large to read only in its error text; the page gets the size
	// Core lists for the file instead.
	if read, _ := r.ReadWorkspaceFile(ctx, "big.txt"); read.Size != 4<<20+1 {
		t.Errorf("too large: size %d, want %d", read.Size, 4<<20+1)
	}
	// Leaving the checkout is refused by Core like a protected path: the Host answers both with
	// PERMISSION_DENIED and does not say which (DT-04b), so the page explains both with one sentence.
	if read, err := r.ReadWorkspaceFile(ctx, "../outside.txt"); err != nil || read.Problem != FileProtected {
		t.Fatalf("a path out of the checkout: %+v err=%v, want problem %q", read, err, FileProtected)
	}
}

func TestSessionReadWorkspaceFileReadsTheSessionsCheckout(t *testing.T) {
	root := setupGitWorkspace(t)
	r := New()
	defer r.Close()
	ctx := context.Background()
	if _, err := r.OpenWorkspace(ctx, root); err != nil {
		t.Fatal(err)
	}
	isolated, err := r.CreateSessionWithRuntime(ctx, "isolated task", nil, RuntimeWorktree, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	identity, err := r.SessionRuntime(ctx, isolated.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(identity.Path, "README.md"), []byte("worktree copy\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	worktree, err := r.SessionReadWorkspaceFile(ctx, isolated.ID, "README.md")
	if err != nil || worktree.File == nil || worktree.File.Content != "worktree copy\n" {
		t.Fatalf("worktree read: %+v err=%v", worktree, err)
	}
	project, err := r.ReadWorkspaceFile(ctx, "README.md")
	if err != nil || project.File == nil || project.File.Content == "worktree copy\n" || project.File.Revision == worktree.File.Revision {
		t.Fatalf("the project checkout must keep its own README: %+v err=%v", project, err)
	}

	if err := os.RemoveAll(identity.Path); err != nil {
		t.Fatal(err)
	}
	if gone, err := r.SessionReadWorkspaceFile(ctx, isolated.ID, "README.md"); err != nil || gone.Problem != FileWorktreeMissing {
		t.Fatalf("removed worktree: %+v err=%v, want problem %q", gone, err, FileWorktreeMissing)
	}
}

func TestReadWorkspaceFileWithoutAWorkspace(t *testing.T) {
	r := New()
	if _, err := r.ReadWorkspaceFile(context.Background(), "a.txt"); err != ErrNoWorkspace {
		t.Fatalf("err=%v", err)
	}
	if _, err := r.SessionReadWorkspaceFile(context.Background(), "s1", "a.txt"); err != ErrNoWorkspace {
		t.Fatalf("err=%v", err)
	}
}
