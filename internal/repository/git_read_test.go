package repository

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestWP8GitHistoryAndDetail(t *testing.T) {
	dir, s := initGitTestRepo(t)
	ctx := t.Context()
	if v, err := s.WP8GitHistory(ctx, "", "", 20); err != nil || len(v.Commits) != 0 || v.Truncated {
		t.Fatalf("unborn: %+v, %v", v, err)
	}
	write(t, filepath.Join(dir, "doc", "a b.txt"), "original\n")
	write(t, filepath.Join(dir, ".hidden", "private"), "not public\n")
	runGitTest(t, dir, "add", ".")
	runGitTest(t, dir, "commit", "-m", "first", "-m", "more\ninformation")
	first := runGitTest(t, dir, "rev-parse", "HEAD")
	runGitTest(t, dir, "update-ref", "refs/remotes/origin/main", first)
	runGitTest(t, dir, "checkout", "-b", "origin/main")
	write(t, filepath.Join(dir, "other"), "second\n")
	runGitTest(t, dir, "add", "other")
	runGitTest(t, dir, "commit", "-m", "second")
	second := runGitTest(t, dir, "rev-parse", "HEAD")
	runGitTest(t, dir, "checkout", "main")
	runGitTest(t, dir, "merge", "--no-ff", "-m", "merge", second)
	merge := runGitTest(t, dir, "rev-parse", "HEAD")
	runGitTest(t, dir, "config", "log.showSignature", "true")
	runGitTest(t, dir, "config", "log.showStats", "true")
	runGitTest(t, dir, "config", "log.decorate", "full")
	runGitTest(t, dir, "notes", "add", "-m", "private note", first)
	t.Setenv("GIT_DIR", t.TempDir())
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "core.worktree")
	t.Setenv("GIT_CONFIG_VALUE_0", t.TempDir())
	got, err := s.WP8GitHistory(ctx, "", "", 2)
	if err != nil || !got.Truncated || len(got.Commits) != 2 || len(got.Branches) != 3 || got.Commits[0].Hash != merge || got.Commits[0].Subject != "merge" || got.Commits[0].Author != "Test" || got.Commits[0].Timestamp < 1_000_000_000_000 || strings.Join(got.Commits[0].Parents, " ") != first+" "+second {
		t.Fatalf("graph: %+v, %v", got, err)
	}
	for ref, want := range map[string]string{"refs/heads/origin/main": second, "refs/remotes/origin/main": first} {
		v, err := s.WP8GitHistory(ctx, "", ref, 10)
		if err != nil || v.Truncated || len(v.Commits) == 0 || v.Commits[0].Hash != want || v.Commits[len(v.Commits)-1].Parents == nil {
			t.Fatalf("%s: %+v, %v", ref, v, err)
		}
	}
	guard := &testRecordingGuard{workspace: dir}
	for _, tc := range []struct {
		hash, path, body string
		cut              bool
	}{{first, "doc/a b.txt", "more\ninformation", true}, {merge, "other", "", false}} {
		v, err := s.WP8GitCommitDetail(ctx, "", tc.hash, guard)
		if err != nil || v.Hash != tc.hash || v.Body != tc.body || v.Truncated != tc.cut || len(v.Files) != 1 || v.Files[0] != (CommitFile{Path: tc.path, Status: "A"}) {
			t.Fatalf("detail: %+v, %v", v, err)
		}
	}
}

func TestWP8GitHistoryReftableHEAD(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.Command("git", "init", "--ref-format=reftable", "-b", "main")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	if out, err := cmd.CombinedOutput(); err != nil {
		if strings.Contains(string(out), "unknown option") && strings.Contains(string(out), "ref-format") {
			t.Skip("Git predates reftable support")
		}
		t.Fatalf("init reftable: %v: %s", err, out)
	}
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if v, err := s.WP8GitHistory(ctx, "main", "", 1); err != nil || len(v.Commits) != 0 || v.Truncated {
		t.Fatalf("unborn reftable: %+v, %v", v, err)
	}
	runGitTest(t, dir, "commit", "--allow-empty", "-m", "base")
	const branch = "lumencortex/session"
	runGitTest(t, dir, "checkout", "-b", branch)
	runGitTest(t, dir, "commit", "--allow-empty", "-m", "session tip")
	tip := runGitTest(t, dir, "rev-parse", "HEAD")
	v, err := s.WP8GitHistory(ctx, branch, "", 2)
	if err != nil || len(v.Commits) != 2 || v.Commits[0].Hash != tip || len(v.Branches) != 2 || !v.Branches[0].Current || v.Branches[0].Name != branch {
		t.Fatalf("managed reftable: %+v, %v", v, err)
	}
	for _, bound := range []string{"", "lumencortex/other"} {
		if v, err := s.WP8GitHistory(ctx, bound, "", 2); !errors.Is(err, ErrGitDiffPairForbiddenPath) || len(v.Commits) != 0 {
			t.Fatalf("managed checkout with binding %q: %+v, %v", bound, v, err)
		}
	}
	runGitTest(t, dir, "checkout", "--detach")
	runGitTest(t, dir, "commit", "--allow-empty", "-m", "detached tip")
	detached := runGitTest(t, dir, "rev-parse", "HEAD")
	v, err = s.WP8GitHistory(ctx, "", "", 3)
	if err != nil || len(v.Commits) != 3 || v.Commits[0].Hash != detached || len(v.Branches) != 1 || v.Branches[0].Current {
		t.Fatalf("detached reftable: %+v, %v", v, err)
	}
	if v, err := s.WP8GitHistory(ctx, branch, "", 3); !errors.Is(err, ErrGitDiffPairForbiddenPath) || len(v.Commits) != 0 {
		t.Fatalf("detached checkout with binding: %+v, %v", v, err)
	}
}

func TestWP8GitHistoryTruncatesBeforeRefFiltering(t *testing.T) {
	dir, s := initGitTestRepo(t)
	runGitTest(t, dir, "commit", "--allow-empty", "-m", "base")
	runGitTest(t, dir, "branch", "lumencortex/other")
	runGitTest(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/b0")
	var refs strings.Builder
	for i := range maxHistoryRows - 1 {
		refs.WriteString("create refs/remotes/origin/b" + strconv.Itoa(i) + " HEAD\n")
	}
	cmd := exec.Command("git", "update-ref", "--stdin")
	cmd.Dir, cmd.Stdin = dir, strings.NewReader(refs.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("create remote refs: %v: %s", err, out)
	}
	v, err := s.WP8GitHistory(t.Context(), "", "", 1)
	if err != nil || !v.Truncated || len(v.Branches) != maxHistoryRows-2 || !v.Branches[0].Current || len(v.Commits) != 1 {
		t.Fatalf("filtered inventory: branches=%d commits=%d truncated=%t err=%v", len(v.Branches), len(v.Commits), v.Truncated, err)
	}
}

func TestWP8GitHistoryScopeAndReachability(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "child")
	write(t, filepath.Join(dir, "sub", "a"), "origin\n")
	runGitTest(t, dir, "init", "-b", "main")
	runGitTest(t, dir, "add", ".")
	runGitTest(t, dir, "commit", "-m", "public")
	for path, want := range map[string]error{root: ErrNotGitRepository, filepath.Join(dir, "sub"): ErrGitDiffPairForbiddenPath} {
		s, err := New(path)
		if err != nil {
			t.Fatal(err)
		}
		if v, err := s.WP8GitHistory(t.Context(), "", "", 1); !errors.Is(err, want) || len(v.Commits) != 0 {
			t.Fatalf("%s: %+v, %v", path, v, err)
		}
	}
	branch := "lumencortex/other"
	tree := filepath.Join(t.TempDir(), "session")
	runGitTest(t, dir, "worktree", "add", "-b", branch, tree)
	runGitTest(t, tree, "commit", "--allow-empty", "-m", "other session")
	private := runGitTest(t, tree, "rev-parse", "HEAD")
	archive := runGitTest(t, dir, "commit-tree", "HEAD^{tree}", "-m", "archived")
	runGitTest(t, dir, "update-ref", "refs/archive/private", archive)
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"--all", "HEAD~1", "refs/archive/private", "refs/heads/" + branch} {
		if v, err := s.WP8GitHistory(t.Context(), "", ref, 1); !errors.Is(err, ErrGitRevisionUnavailable) || len(v.Commits) != 0 {
			t.Fatalf("accepted ref %q: %+v, %v", ref, v, err)
		}
	}
	for _, hash := range []string{archive, private, "HEAD", "--all", private[:12]} {
		if v, err := s.WP8GitCommitDetail(t.Context(), "", hash, &testRecordingGuard{workspace: dir}); !errors.Is(err, ErrGitRevisionUnavailable) || v.Hash != "" {
			t.Fatalf("disclosed hidden commit: %+v, %v", v, err)
		}
	}
	session, err := New(tree)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := session.WP8GitHistory(t.Context(), branch, "", 2); err != nil || len(v.Commits) != 2 || v.Commits[0].Hash != private {
		t.Fatalf("session history: %+v, %v", v, err)
	}
	runGitTest(t, dir, "symbolic-ref", "HEAD", "refs/archive/private")
	if v, err := s.WP8GitHistory(t.Context(), "", "", 1); !errors.Is(err, ErrGitDiffPairForbiddenPath) || len(v.Commits) != 0 {
		t.Fatalf("non-branch HEAD: %+v, %v", v, err)
	}
}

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
