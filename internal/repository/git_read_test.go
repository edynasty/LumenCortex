package repository

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestWP8GitReadsStayInSelectedCheckout(t *testing.T) {
	main, _ := initGitTestRepo(t)
	write(t, filepath.Join(main, "sub", "note"), "base\n")
	runGitTest(t, main, "add", ".")
	runGitTest(t, main, "commit", "-m", "base")
	linked := filepath.Join(t.TempDir(), "linked")
	runGitTest(t, main, "worktree", "add", "-b", "linked", linked)
	for dir, value := range map[string]string{main: "foreign", linked: "selected"} {
		write(t, filepath.Join(dir, "sub", "note"), value+"-index\n")
		write(t, filepath.Join(dir, "sibling"), "outside-subdir\n")
		runGitTest(t, dir, "add", ".")
		write(t, filepath.Join(dir, "sub", "note"), value+"-working-tree\n")
	}
	write(t, filepath.Join(main, "sub", "private"), "foreign\n")
	gitDir := filepath.Join(main, ".git")
	for _, tc := range []struct {
		name string
		env  map[string]string
	}{
		{"repository", map[string]string{"GIT_DIR": gitDir, "GIT_WORK_TREE": main, "GIT_COMMON_DIR": gitDir}},
		// Both checkouts use the same object store: the foreign index
		// would produce a valid, plausible patch with identical filenames.
		{"index", map[string]string{"GIT_INDEX_FILE": filepath.Join(gitDir, "index")}},
		{"objects", map[string]string{"GIT_OBJECT_DIRECTORY": t.TempDir(), "GIT_CONFIG": os.DevNull}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			sub := filepath.Join(linked, "sub")
			s, err := New(sub)
			if err != nil {
				t.Fatal(err)
			}
			rows, cut, err := s.WP8GitStatus(ctx)
			if err != nil || cut || len(rows) != 1 || rows[0] != (GitFileStatus{Path: "note", Index: "M", Worktree: "M"}) {
				t.Fatalf("scoped status: rows=%+v cut=%v err=%v", rows, cut, err)
			}
			for staged, want := range map[bool]string{true: "+selected-index", false: "+selected-working-tree"} {
				patch, err := s.WP8GitPatch(ctx, "", staged, &testRecordingGuard{workspace: sub})
				if err != nil || patch.Truncated || !strings.Contains(patch.Content, want) || strings.Contains(patch.Content, "foreign") || strings.Contains(patch.Content, "outside-subdir") {
					t.Fatalf("staged=%t: patch=%+v err=%v", staged, patch, err)
				}
			}
		})
	}
}

func TestWP8GitReadsRefuseRedirectedMetadata(t *testing.T) {
	foreign, _ := initGitTestRepo(t)
	write(t, filepath.Join(foreign, "note"), "foreign-index\n")
	runGitTest(t, foreign, "add", "note")
	for _, kind := range []string{"gitfile", "worktree", "index"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			if kind == "gitfile" {
				write(t, filepath.Join(dir, ".git"), "gitdir: "+filepath.Join(foreign, ".git")+"\n")
			} else {
				runGitTest(t, dir, "init")
				if kind == "worktree" {
					runGitTest(t, dir, "config", "core.worktree", foreign)
				} else if err := os.Symlink(filepath.Join(foreign, ".git", "index"), filepath.Join(dir, ".git", "index")); err != nil {
					t.Skipf("symlinks unavailable: %v", err)
				}
			}
			s, err := New(dir)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			if rows, _, err := s.WP8GitStatus(ctx); err == nil || len(rows) != 0 {
				t.Fatalf("redirected status: %+v err=%v", rows, err)
			}
			if patch, err := s.WP8GitPatch(ctx, "", true, &testRecordingGuard{workspace: dir}); err == nil || patch.Content != "" {
				t.Fatalf("redirected patch: %+v err=%v", patch, err)
			}
		})
	}
}

func TestWP8GitReadsRefuseIncompleteFilterProbe(t *testing.T) {
	dir, s := initGitTestRepo(t)
	write(t, filepath.Join(dir, "note"), "base\n")
	runGitTest(t, dir, "add", "note")
	write(t, filepath.Join(dir, "note"), "changed\n")
	write(t, filepath.Join(dir, ".git", "large-config"), "[review]\n"+strings.Repeat("padding = 1\n", 6000)+"[filter \"late\"]\nclean = cat\n")
	runGitTest(t, dir, "config", "include.path", "large-config")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if rows, _, err := s.WP8GitStatus(ctx); err == nil || len(rows) != 0 {
		t.Fatalf("accepted truncated config for status: rows=%+v err=%v", rows, err)
	}
	if patch, err := s.WP8GitPatch(ctx, "", false, &testRecordingGuard{workspace: dir}); err == nil || patch.Content != "" {
		t.Fatalf("accepted truncated config for patch: %+v err=%v", patch, err)
	}
}

func TestGitReadsDoNotRunConfiguredFilters(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell marker")
	}
	for _, driver := range []string{"clean", "process"} {
		t.Run(driver, func(t *testing.T) {
			dir, s := initGitTestRepo(t)
			write(t, filepath.Join(dir, "note"), "base\n")
			write(t, filepath.Join(dir, ".gitattributes"), "note filter=Review.Test\n")
			runGitTest(t, dir, "add", ".")
			runGitTest(t, dir, "commit", "-m", "base")
			write(t, filepath.Join(dir, "note"), "modified worktree content\n")
			marker := filepath.Join(t.TempDir(), "executed")
			t.Setenv("REVIEW_MARKER", marker)
			command := `printf executed > "$REVIEW_MARKER"; cat`
			if driver == "process" {
				command = `printf executed > "$REVIEW_MARKER"; exit 1`
			}
			config := filepath.Join(dir, ".git", "local-filters")
			runGitTest(t, dir, "config", "--file", config, "filter.Review.Test."+driver, command)
			runGitTest(t, dir, "config", "include.path", "local-filters")
			// An inherited GIT_CONFIG must not trick the probe into reading
			// a different config from the subsequent status or diff.
			t.Setenv("GIT_CONFIG", os.DevNull)
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			rows, cut, err := s.WP8GitStatus(ctx)
			if err != nil || cut || len(rows) != 1 || rows[0].Path != "note" || rows[0].Worktree != "M" {
				t.Fatalf("status=%+v cut=%v err=%v", rows, cut, err)
			}
			patch, err := s.WP8GitPatch(ctx, "", false, &testRecordingGuard{workspace: dir})
			if err != nil || !strings.Contains(patch.Content, "+modified worktree content") {
				t.Fatalf("patch=%+v err=%v", patch, err)
			}
			if _, err := s.GitStatus(ctx); err != nil {
				t.Fatal(err)
			}
			if _, err := s.GitDiff(ctx, "note", false); err != nil {
				t.Fatal(err)
			}
			if _, ok := s.WorkspaceState(ctx); !ok || !s.SnapshotWorkspace(ctx).OK {
				t.Fatal("workspace observations unavailable")
			}
			if ids, err := s.FileBlobs(ctx, []string{"note"}); err != nil || ids["note"] == "" {
				t.Fatalf("blob observation: ids=%v err=%v", ids, err)
			}
			if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("Git invoked a %s filter or could not verify marker: %v", driver, err)
			}
		})
	}
}
