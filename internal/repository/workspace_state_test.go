package repository

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestWorkspaceStateNonGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	s, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(root, "nested", "private")
	dirs := []string{t.TempDir(), filepath.Join(root, "nested", "custom-state"), filepath.Join(root, "cache")}
	s = s.WithInspectionStateDir(state).WithWorkspaceExcludes(dirs, "", nil)
	dirs[1] = "" // The service must own its exclusion list.
	file := filepath.Join(root, "nested", "source")
	write(t, file, "before")
	outside := t.TempDir()
	link := filepath.Join(root, "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	token := func() string {
		t.Helper()
		got, ok := s.WorkspaceState(t.Context())
		if !ok || got == "" {
			t.Fatal("non-Git tree was not observable")
		}
		return got
	}
	before := token()
	if _, err := os.ReadFile(file); err != nil {
		t.Fatal(err)
	}
	if token() != before {
		t.Fatal("read-only access changed workspace state")
	}
	write(t, filepath.Join(root, "cache", "state"), "new")
	for _, dir := range []string{"private", "custom-state", ".lumencortex", ".git", "node_modules", "dist", "build"} {
		write(t, filepath.Join(root, "nested", dir, "ignored"), "new")
	}
	write(t, filepath.Join(outside, "child"), "external")
	if token() != before {
		t.Fatal("private, excluded or symlink target entries affected workspace state")
	}
	changed := func(what string) {
		t.Helper()
		after := token()
		if before == after {
			t.Fatalf("missed %s", what)
		}
		before = after
	}
	write(t, file, "changed")
	changed("file edit")
	if err := os.Rename(file, file+".renamed"); err != nil {
		t.Fatal(err)
	}
	changed("rename")
	if err := os.Remove(file + ".renamed"); err != nil {
		t.Fatal(err)
	}
	changed("delete")
	write(t, filepath.Join(root, ".config"), "dotfile")
	changed("dotfile creation")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	changed("symlink removal")
}

func TestWorkspaceStateWithoutGit(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	root := t.TempDir()
	s, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "source")
	write(t, file, "before")
	before, ok := s.WorkspaceState(t.Context())
	if !ok || before == "" {
		t.Fatal("missing Git prevented a plain tree observation")
	}
	if _, err := os.ReadFile(file); err != nil {
		t.Fatal(err)
	}
	if after, ok := s.WorkspaceState(t.Context()); !ok || after != before {
		t.Fatal("a read changed the plain tree observation")
	}
	write(t, file, "after")
	if after, ok := s.WorkspaceState(t.Context()); !ok || after == before {
		t.Fatal("missed an edit without Git")
	}
}

func TestWorkspaceStateTreeBounds(t *testing.T) {
	root := t.TempDir()
	s, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b", "c"} {
		write(t, filepath.Join(root, name), "content")
	}
	if token, ok := s.workspaceTreeState(t.Context(), 3, time.Second); !ok || token == "" {
		t.Fatal("complete tree at the budget boundary was refused")
	}
	if token, ok := s.workspaceTreeState(t.Context(), 2, time.Second); ok || token != "" {
		t.Fatal("one wide directory produced a partial token")
	}
	if token, ok := s.workspaceTreeState(t.Context(), 3, 0); ok || token != "" {
		t.Fatal("expired walk produced a token")
	}
	write(t, filepath.Join(root, "nested", "file"), "content")
	if token, ok := s.workspaceTreeState(t.Context(), 4, time.Second); ok || token != "" {
		t.Fatal("entry budget was not shared across directories")
	}
}

func TestWorkspaceStateFailsClosed(t *testing.T) {
	unknown := func(t *testing.T, s *Service, ctx context.Context) {
		t.Helper()
		if tok, ok := s.WorkspaceState(ctx); ok || tok != "" {
			t.Fatal("unverifiable workspace returned a known token")
		}
	}
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Run("cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		unknown(t, s, ctx)
	})
	t.Run("private root", func(t *testing.T) {
		unknown(t, s.WithInspectionStateDir(s.workspace), t.Context())
	})
	t.Run("git missing with repository marker", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		root := t.TempDir()
		if err := os.Mkdir(filepath.Join(root, ".git"), 0700); err != nil {
			t.Fatal(err)
		}
		for _, dir := range []string{root, filepath.Join(root, "child")} {
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			repo, err := New(dir)
			if err != nil {
				t.Fatal(err)
			}
			unknown(t, repo, t.Context())
		}
	})
	t.Run("git not executable", func(t *testing.T) {
		bin := t.TempDir()
		if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\n"), 0600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", bin)
		unknown(t, s, t.Context())
	})
	t.Run("git interpreter missing", func(t *testing.T) {
		bin := t.TempDir()
		if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/no/such/interpreter\n"), 0755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", bin)
		unknown(t, s, t.Context())
	})
	t.Run("git error", func(t *testing.T) {
		bin := t.TempDir()
		if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\necho 'fatal: could not read configuration' >&2\nexit 128\n"), 0755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", bin)
		unknown(t, s, t.Context())
	})
	t.Run("broken HEAD", func(t *testing.T) {
		repo, root := blobWorkspace(t)
		write(t, filepath.Join(root, ".git", "HEAD"), "invalid\n")
		unknown(t, repo, t.Context())
	})
	t.Run("status failure", func(t *testing.T) {
		repo, root := blobWorkspace(t)
		runGitTest(t, root, "commit", "--allow-empty", "-m", "initial")
		write(t, filepath.Join(root, ".git", "index"), "corrupt")
		unknown(t, repo, t.Context())
	})
	t.Run("broken git in parent", func(t *testing.T) {
		root := t.TempDir()
		if err := os.Mkdir(filepath.Join(root, ".git"), 0755); err != nil {
			t.Fatal(err)
		}
		sub := filepath.Join(root, "child")
		if err := os.Mkdir(sub, 0755); err != nil {
			t.Fatal(err)
		}
		repo, err := New(sub)
		if err != nil {
			t.Fatal(err)
		}
		unknown(t, repo, t.Context())
	})
}
