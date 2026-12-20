package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

func v17GitRun(t *testing.T, root string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("Git fixture %s failed: %v", args[0], err)
	}
	return strings.TrimSpace(string(out))
}

func v17GitFixture(t *testing.T) *p4Fixture {
	t.Helper()
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "GIT_") {
			t.Setenv(key, "")
			if err := os.Unsetenv(key); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	t.Setenv("GIT_OPTIONAL_LOCKS", "0")
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
	f := newP4Fixture(t, true)
	v17GitRun(t, f.ws, "init", "-q", "-b", "main")
	v17GitRun(t, f.ws, "config", "--local", "user.name", "Git Fixture")
	v17GitRun(t, f.ws, "config", "--local", "user.email", "fixture@example.invalid")
	v17GitRun(t, f.ws, "config", "--local", "push.default", "current")
	v17GitRun(t, f.ws, "add", "--", "main.go")
	v17GitRun(t, f.ws, "commit", "-qm", "base")
	return f
}

func v17GitAssertPrivate(t *testing.T, f *p4Fixture, cmd string, raw []byte, callErr error, markers ...string) session.HostCommandReceipt {
	t.Helper()
	rec, err := f.engine.GetHostReceipt(context.Background(), f.ns, cmd, "p4client", f.scope().WorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw) + fmt.Sprint(callErr) + string(p4MustJSON(t, rec))
	for _, marker := range append(markers, f.ws) {
		if strings.Contains(text, marker) {
			t.Fatal("Git response, error or durable receipt disclosed repository data")
		}
	}
	return rec
}

func TestV17GitWorkspaceAndSessionMutations(t *testing.T) {
	for _, scoped := range []bool{false, true} {
		t.Run(fmt.Sprintf("session=%t", scoped), func(t *testing.T) {
			f := v17GitFixture(t)
			root, scope := f.ws, f.scope()
			base := v17GitRun(t, root, "rev-parse", "HEAD")
			if scoped {
				ctx := context.Background()
				s, err := f.engine.NewSession(ctx, runtime.SessionOptions{Goal: "isolated git"})
				if err != nil {
					t.Fatal(err)
				}
				binding, err := f.engine.AttachWorktree(ctx, s.ID, "HEAD")
				if err != nil {
					t.Fatal(err)
				}
				root, scope.SessionID = binding.Path, s.ID
			}
			remote := t.TempDir()
			v17GitRun(t, remote, "init", "--bare", "-q")
			v17GitRun(t, root, "remote", "add", "origin", remote)
			branch := v17GitRun(t, root, "symbolic-ref", "HEAD")
			const message = "--amend private-subject-marker"
			call := func(method, cmd string, req any) {
				t.Helper()
				raw, err := v17Call(t, f, method, cmd, req)
				if err != nil {
					t.Fatalf("%s: %v", method, err)
				}
				var view hostapi.GitActionView
				if err := json.Unmarshal(raw, &view); err != nil || !view.Completed {
					t.Fatalf("%s: missing completion", method)
				}
				v17GitAssertPrivate(t, f, cmd, raw, nil, "private-subject-marker", root, remote, "main.go")
			}
			path := filepath.Join(root, "main.go")
			write := func(content string) {
				t.Helper()
				if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			stage := hostapi.GitStageRequest{Scope: scope, AttachmentID: f.attachment, Path: "main.go"}
			write("first")
			call(hostapi.MethodGitStage, "git-stage", stage)
			if v17GitRun(t, root, "show", ":main.go") != "first" {
				t.Fatal("stage missed the checkout index")
			}
			call(hostapi.MethodGitUnstage, "git-unstage", hostapi.GitUnstageRequest{Scope: scope, AttachmentID: f.attachment, Path: stage.Path})
			if v17GitRun(t, root, "diff", "--cached", "--name-only") != "" {
				t.Fatal("unstage retained changes")
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != "first" {
				t.Fatal("unstage changed working bytes")
			}
			call(hostapi.MethodGitRevert, "git-revert", hostapi.GitRevertRequest{Scope: scope, AttachmentID: f.attachment, Path: stage.Path})
			if v17GitRun(t, root, "diff", "--name-only") != "" {
				t.Fatal("revert did not restore working bytes")
			}
			write("second")
			call(hostapi.MethodGitStage, "git-stage-two", stage)
			commit := hostapi.GitCommitRequest{Scope: scope, AttachmentID: f.attachment, Message: message}
			call(hostapi.MethodGitCommit, "git-commit", commit)
			if v17GitRun(t, root, "log", "-1", "--format=%s") != message || v17GitRun(t, root, "rev-parse", "HEAD^") != base {
				t.Fatal("message was not committed as literal data")
			}
			head := v17GitRun(t, root, "rev-parse", "HEAD")
			call(hostapi.MethodGitPush, "git-push", hostapi.GitPushRequest{Scope: scope, AttachmentID: f.attachment})
			if v17GitRun(t, remote, "rev-parse", branch) != head || v17GitRun(t, remote, "show", branch+":main.go") != "second" {
				t.Fatal("default push missed checkout commit")
			}
			write("third")
			call(hostapi.MethodGitStage, "git-stage-three", stage)
			call(hostapi.MethodGitCommit, "git-commit", commit)
			if v17GitRun(t, root, "rev-parse", "HEAD") != head || v17GitRun(t, root, "show", ":main.go") != "third" {
				t.Fatal("commit replay executed again")
			}
			if scoped && (v17GitRun(t, f.ws, "rev-parse", "HEAD") != base || v17GitRun(t, f.ws, "diff", "HEAD", "--name-only") != "") {
				t.Fatal("session mutation escaped to main checkout")
			}
		})
	}
}

func TestV17GitCommitDrainsLongSummary(t *testing.T) {
	f := v17GitFixture(t)
	// Tree entries need not exist in the working tree. Use long, distinct
	// names to exceed the Git output cap without creating thousands of files.
	blob := v17GitRun(t, f.ws, "rev-parse", "HEAD:main.go")
	prefix := strings.Repeat(strings.Repeat("x", 180)+"/", 4)
	var entries strings.Builder
	for i := range 750 {
		fmt.Fprintf(&entries, "100644 %s\t%sprivate-long-name-%d\n", blob, prefix, i)
	}
	cmd := exec.Command("git", "update-index", "--index-info")
	cmd.Dir, cmd.Stdin = f.ws, strings.NewReader(entries.String())
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	raw, err := v17Call(t, f, hostapi.MethodGitCommit, "long-summary", hostapi.GitCommitRequest{Scope: f.scope(), AttachmentID: f.attachment, Message: "large-summary-marker"})
	if err != nil || v17GitRun(t, f.ws, "rev-parse", "HEAD:"+prefix+"private-long-name-749") != blob {
		t.Fatal("long Git output prevented completion")
	}
	v17GitAssertPrivate(t, f, "long-summary", raw, nil, "private-long-name", "large-summary-marker")
}

func TestV17GitRejectsUnsafeInputs(t *testing.T) {
	f := v17GitFixture(t)
	scope := f.scope()
	for i, path := range []string{"", ".", "..", "../file", "a/../main.go", "/main.go", `C:\file`, "--all", ":/", ":(top,glob)**", "*.go", "foo?", "[ab]", "main.go\x00", "dir//file", ".Git/config", "dir/.lumencortex/state", "main.go\n", strings.Repeat("a", 4097)} {
		_, err := v17Call(t, f, hostapi.MethodGitStage, fmt.Sprintf("bad-path-%d", i), hostapi.GitStageRequest{Scope: scope, AttachmentID: f.attachment, Path: path})
		if hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
			t.Fatalf("path %d: %v", i, err)
		}
	}
	for i, message := range []string{" \n", "bad\x00message", strings.Repeat("m", (64<<10)+1)} {
		_, err := v17Call(t, f, hostapi.MethodGitCommit, fmt.Sprintf("bad-message-%d", i), hostapi.GitCommitRequest{Scope: scope, AttachmentID: f.attachment, Message: message})
		if hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
			t.Fatalf("message %d: %v", i, err)
		}
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "victim"), []byte("untouched"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(f.ws, "escape")); err != nil {
		t.Fatal(err)
	}
	_, err := v17Call(t, f, hostapi.MethodGitRevert, "escape-revert", hostapi.GitRevertRequest{Scope: scope, AttachmentID: f.attachment, Path: "escape/victim"})
	if hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Fatalf("symlink escape: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(outside, "victim")); err != nil || string(data) != "untouched" {
		t.Fatal("revert escaped checkout")
	}
	if err := os.Mkdir(filepath.Join(f.ws, "dir"), 0o700); err != nil {
		t.Fatal(err)
	}
	child := filepath.Join(f.ws, "dir", "child")
	if err := os.WriteFile(child, []byte("file"), 0o600); err != nil {
		t.Fatal(err)
	}
	v17GitRun(t, f.ws, "add", "--", "dir/child")
	v17GitRun(t, f.ws, "commit", "-qm", "nested")
	if err := os.Remove(child); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Dir(child)); err != nil {
		t.Fatal(err)
	}
	_, err = v17Call(t, f, hostapi.MethodGitStage, "deleted-directory", hostapi.GitStageRequest{Scope: scope, AttachmentID: f.attachment, Path: "dir"})
	if hostapi.CodeOf(err) != hostapi.CodePermissionDenied || v17GitRun(t, f.ws, "diff", "--cached", "--name-only") != "" {
		t.Fatal("deleted directory expanded to a recursive pathspec")
	}
}

func TestV17GitRejectsInheritedIndex(t *testing.T) {
	f := v17GitFixture(t)
	index := filepath.Join(t.TempDir(), "foreign-index")
	t.Setenv("GIT_INDEX_FILE", index)
	_, err := v17Call(t, f, hostapi.MethodGitStage, "index-override", hostapi.GitStageRequest{Scope: f.scope(), AttachmentID: f.attachment, Path: "main.go"})
	if hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("foreign index: %v", err)
	}
	if _, err := os.Stat(index); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("Git wrote an out-of-checkout index")
	}
}

func TestV17GitRejectsRedirectedCheckout(t *testing.T) {
	f := v17GitFixture(t)
	ctx := context.Background()
	s, err := f.engine.NewSession(ctx, runtime.SessionOptions{Goal: "ownership"})
	if err != nil {
		t.Fatal(err)
	}
	binding, err := f.engine.AttachWorktree(ctx, s.ID, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	// The main registration remains intact even if the checkout points back
	// to the main index. A registration-only check would stage into main.
	if err := os.WriteFile(filepath.Join(binding.Path, ".git"), []byte("gitdir: "+filepath.Join(f.ws, ".git")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binding.Path, "main.go"), []byte("isolated"), 0o600); err != nil {
		t.Fatal(err)
	}
	scope := f.scope()
	scope.SessionID = s.ID
	_, err = v17Call(t, f, hostapi.MethodGitStage, "redirected", hostapi.GitStageRequest{Scope: scope, AttachmentID: f.attachment, Path: "main.go"})
	if hostapi.CodeOf(err) != hostapi.CodeNotFound || v17GitRun(t, f.ws, "diff", "--cached", "--name-only") != "" {
		t.Fatal("session with redirected Git metadata was allowed to write")
	}
}

func TestV17GitUntrackedRevertAndFailedPush(t *testing.T) {
	f := v17GitFixture(t)
	path := filepath.Join(f.ws, "discard.txt")
	if err := os.WriteFile(path, []byte("untracked"), 0o600); err != nil {
		t.Fatal(err)
	}
	req := hostapi.GitRevertRequest{Scope: f.scope(), AttachmentID: f.attachment, Path: "discard.txt"}
	if _, err := v17Call(t, f, hostapi.MethodGitRevert, "remove-one", req); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("untracked file not removed")
	}
	// A non-fast-forward rejection from a local bare repository includes its
	// credential-like name and absolute path in Git diagnostics.
	remote := filepath.Join(t.TempDir(), "user:private-remote-marker@invalid.git")
	v17GitRun(t, f.ws, "init", "--bare", "-q", remote)
	v17GitRun(t, f.ws, "remote", "add", "origin", remote)
	newer := v17GitRun(t, f.ws, "commit-tree", "HEAD^{tree}", "-p", "HEAD", "-m", "remote only")
	v17GitRun(t, f.ws, "push", "origin", newer+":refs/heads/main")
	raw, err := v17Call(t, f, hostapi.MethodGitPush, "failed-push", hostapi.GitPushRequest{Scope: f.scope(), AttachmentID: f.attachment})
	if hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown {
		t.Fatalf("failed push: %v", err)
	}
	rec := v17GitAssertPrivate(t, f, "failed-push", raw, err, "private-remote-marker", remote)
	if rec.Phase != session.HostReceiptSettled || rec.Disposition != session.HostDispositionOutcomeUnknown {
		t.Fatal("push may have changed a remote; retry must not repeat it")
	}
}
