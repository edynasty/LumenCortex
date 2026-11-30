//go:build darwin || linux

package repository

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestWorktreeWitnessCoversIndexAndSameSizeDirtyFiles(t *testing.T) {
	dir, s := inspectorRepo(t)
	ctx := context.Background()
	branch, err := s.GitCurrentBranch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sample := func() string {
		t.Helper()
		v, err := s.WorktreeWitnessDigest(ctx, branch)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	seen := map[string]bool{sample(): true}
	changed := func() {
		t.Helper()
		v := sample()
		if seen[v] {
			t.Fatal("workspace change reused digest")
		}
		seen[v] = true
	}
	for _, rel := range []string{".gitignore", "new.txt", "ignored.log"} {
		path := filepath.Join(dir, rel)
		if err := os.WriteFile(path, []byte("*.log\nA"), 0600); err != nil {
			t.Fatal(err)
		}
		changed()
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("*.log\nB"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
			t.Fatal(err)
		}
		changed()
	}
	if b, err := exec.Command("git", "-C", dir, "add", "new.txt").CombinedOutput(); err != nil {
		t.Fatalf("stage: %s %v", b, err)
	}
	changed()
}
