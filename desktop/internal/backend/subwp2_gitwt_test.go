package backend

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestHostGitStatusMapsTerminalPageCompleteness(t *testing.T) {
	for _, complete := range []bool{true, false} {
		var got GitStatus
		appendGitStatusPage(&got, hostapi.WP8GitStatusResponse{
			Files: []hostapi.WP8StatusItem{{Path: "a.txt", Index: " ", Worktree: "M"}}, HasMore: true,
		})
		if !got.Incomplete {
			t.Fatal("a nonterminal page cannot imply a complete status")
		}
		appendGitStatusPage(&got, hostapi.WP8GitStatusResponse{Complete: complete})
		if got.Incomplete == complete || len(got.Files) != 1 || got.Files[0].Path != "a.txt" {
			t.Fatalf("terminal complete:%v produced %+v", complete, got)
		}
	}
	var empty GitStatus
	appendGitStatusPage(&empty, hostapi.WP8GitStatusResponse{Complete: false})
	if !empty.Incomplete {
		t.Fatal("Host's empty incomplete status was treated as clean")
	}
}

func TestHostGitWorktreeReadsAndRevokedGrants(t *testing.T) {
	useConfigDir(t)
	r, root := worktreeRuntime(t)
	ctx := t.Context()
	session, worktree := worktreeSession(t, r, "WP8 worktree reads")
	commitFile(t, worktree.Path, "feature.txt", "unapplied commit\n")
	writeFile(t, filepath.Join(root, "README.md"), "from the project\n")
	writeFile(t, filepath.Join(worktree.Path, "README.md"), "from the worktree\n")
	gitIn(t, worktree.Path, "add", "README.md")

	checks := []struct {
		name string
		run  func() error
	}{
		{"project status", func() error {
			v, err := r.GitStatus(ctx)
			if err == nil && (v.Incomplete || len(v.Files) != 1 || v.Files[0].Path != "README.md" || v.Files[0].Worktree != "M") {
				t.Fatalf("project status: %+v", v)
			}
			return err
		}},
		{"session status", func() error {
			v, err := r.SessionGitStatus(ctx, session.ID)
			if err == nil && (v.Incomplete || len(v.Files) != 1 || v.Files[0].Path != "README.md" || v.Files[0].Index != "M") {
				t.Fatalf("session status: %+v", v)
			}
			return err
		}},
		{"project patch", func() error {
			v, err := r.GitDiff(ctx, "README.md", false)
			if err == nil && (v.Path != "README.md" || v.Staged || !strings.Contains(v.Content, "+from the project")) {
				t.Fatalf("project patch: %+v", v)
			}
			return err
		}},
		{"session staged patch", func() error {
			v, err := r.SessionGitDiff(ctx, session.ID, "README.md", true)
			if err == nil && (v.Path != "README.md" || !v.Staged || !strings.Contains(v.Content, "+from the worktree")) {
				t.Fatalf("staged patch: %+v", v)
			}
			return err
		}},
		{"runtime", func() error {
			v, err := r.SessionRuntime(ctx, session.ID)
			if err == nil && (v.Kind != RuntimeWorktree || v.Branch != worktree.Branch || v.Path != "") {
				t.Fatalf("runtime: %+v", v)
			}
			return err
		}},
		{"inspection", func() error {
			v, err := r.InspectSessionWorktree(ctx, session.ID)
			if err == nil && (!v.Exists || v.Incomplete || v.Path != "" || !regexp.MustCompile(`^sha256:[0-9a-f]{64}$`).MatchString(v.CheckoutIdentity)) {
				t.Fatalf("inspection: %+v", v)
			}
			return err
		}},
		{"conflicts", func() error {
			v, err := r.WorktreeConflicts(ctx)
			if err == nil && (!v.Incomplete || len(v.Conflicts) != 1 || v.Conflicts[0].Path != "README.md" || len(v.Conflicts[0].Owners) != 2 || v.Conflicts[0].Owners[0].Path != "" || v.Conflicts[0].Owners[1].Path != "") {
				t.Fatalf("conflicts: %+v", v)
			}
			return err
		}},
		{"plan", func() error {
			v, err := r.WorktreeHandoffPlan(ctx, session.ID)
			if err == nil && (v.SessionID != session.ID || v.Runtime.Path != "" || v.Runtime.Branch != worktree.Branch || len(v.Commits) != 1 || v.CanApply || !v.SourceDirty) {
				t.Fatalf("plan: %+v", v)
			}
			return err
		}},
	}
	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			if err := check.run(); err != nil {
				t.Fatal(err)
			}
			r.host.embedded.SetGrants([]string{hostapi.CapSessionsRead})
			t.Cleanup(func() { r.host.embedded.SetGrants(nil) })
			if err := check.run(); hostCode(err) != hostapi.CodePermissionDenied {
				t.Fatalf("revoked grant: got %v, want PERMISSION_DENIED without a local answer", err)
			}
		})
	}
}

func TestHostGitDiffSurfacesTruncation(t *testing.T) {
	useConfigDir(t)
	r, root := worktreeRuntime(t)
	writeFile(t, filepath.Join(root, "README.md"), strings.Repeat("long but ordinary Git patch line\n", 24_000))
	got, err := r.GitDiff(t.Context(), "README.md", false)
	if err != nil || !got.Truncated || got.Path != "README.md" {
		t.Fatalf("expected bounded Host patch, got truncated=%v path=%q err=%v", got.Truncated, got.Path, err)
	}
}

func TestHostGitStatusAndWorktreeConflictsPaginate(t *testing.T) {
	useConfigDir(t)
	r, root := worktreeRuntime(t)
	_, checkout := worktreeSession(t, r, "paged conflicts")
	const count = gitWorktreePageSize + 1
	for i := range count {
		name := fmt.Sprintf("change-%03d.txt", i)
		writeFile(t, filepath.Join(root, name), "pending in project\n")
		writeFile(t, filepath.Join(checkout.Path, name), "pending in worktree\n")
	}
	got, err := r.GitStatus(t.Context())
	if err != nil || len(got.Files) != count || got.Incomplete || got.Files[count-1].Path != "change-200.txt" {
		t.Fatalf("paged status: files=%d incomplete=%v err=%v", len(got.Files), got.Incomplete, err)
	}
	report, err := r.WorktreeConflicts(t.Context())
	if err != nil || !report.Incomplete || len(report.Conflicts) != count || report.Conflicts[count-1].Path != "change-200.txt" {
		t.Fatalf("paged conflicts: files=%d incomplete=%v err=%v", len(report.Conflicts), report.Incomplete, err)
	}
}

func TestHostWorktreeCleanupRejectsSamePathReplacementBeforeDispatch(t *testing.T) {
	for _, operation := range []string{"delete", "remove"} {
		t.Run(operation, func(t *testing.T) {
			useConfigDir(t)
			r, root := worktreeRuntime(t)
			ctx := t.Context()
			session, tree := worktreeSession(t, r, "checkout identity CAS")
			inspect := func() WorktreeInspection {
				t.Helper()
				v, err := r.InspectSessionWorktree(ctx, session.ID)
				if err != nil || !v.Exists || v.CheckoutIdentity == "" {
					t.Fatalf("inspection: %+v, %v", v, err)
				}
				return v
			}
			invoke := func(cleanup WorktreeCleanup) (*WorktreeRefusal, error) {
				if operation == "delete" {
					out, err := r.DeleteSessionBound(ctx, session.ID, cleanup)
					return out.Refusal, err
				}
				out, err := r.RemoveSessionWorktreeBound(ctx, session.ID, cleanup)
				return out.Refusal, err
			}
			dispatched := newDispatchCounter(r)
			original := inspect()
			inspect() // unchanged dialog reread, required for DeleteSession
			grants := desktopEmbeddedGrants()
			for i, capability := range grants {
				if capability == hostapi.CapWP8WorktreesInspect {
					grants = append(grants[:i], grants[i+1:]...)
					break
				}
			}
			r.host.embedded.SetGrants(grants)
			if refusal, err := invoke(boundCleanupFromInspection(original, operation)); hostCode(err) != hostapi.CodePermissionDenied || refusal != nil || dispatched.Load() != 0 {
				t.Fatalf("inspection refused before %s: refusal=%+v err=%v dispatch=%d", operation, refusal, err, dispatched.Load())
			}
			r.host.embedded.SetGrants(nil)
			if refusal, err := invoke(boundCleanupFromInspection(original, operation)); err != nil || refusal == nil || refusal.Code != WorktreeRefusalAutoMoveUnsupported || dispatched.Load() != 1 {
				t.Fatalf("unchanged checkout should reach Core once: refusal=%+v err=%v dispatch=%d", refusal, err, dispatched.Load())
			}
			original = inspect()
			inspect() // approve the reread *before* replacing the directory
			if err := os.Rename(tree.Path, filepath.Join(t.TempDir(), "preserved")); err != nil {
				t.Fatal(err)
			}
			gitIn(t, root, "worktree", "remove", "--force", tree.Path)
			gitIn(t, root, "worktree", "add", tree.Path, tree.Branch)
			// Read via the Host without touching Desktop's token cache. Only the fresh
			// pre-dispatch read may catch the directory replacement.
			replacement, err := r.host.worktreeInspection(ctx, session.ID)
			// Core's status digest also includes the root inode; HEAD, branch and
			// clean/ignored listings must otherwise be unchanged.
			if err != nil || replacement.CheckoutIdentity == "" || replacement.CheckoutIdentity == original.CheckoutIdentity || replacement.Head != original.Head || replacement.Branch != original.Branch || len(replacement.DirtyFiles)+len(replacement.IgnoredFiles) != 0 {
				t.Fatalf("replacement must be clean on the same branch/HEAD with a new identity: old=%+v new=%+v err=%v", original, replacement, err)
			}
			if refusal, err := invoke(boundCleanupFromInspection(original, operation)); err != nil || refusal == nil || refusal.Code != WorktreeRefusalStale || !strings.Contains(refusal.Message, "identity changed") || dispatched.Load() != 1 {
				t.Fatalf("replaced checkout must not dispatch: refusal=%+v err=%v dispatch=%d", refusal, err, dispatched.Load())
			}
			if _, err := r.GetSession(ctx, session.ID); err != nil || !exists(tree.Path) {
				t.Fatalf("refused cleanup mutated the target: %v", err)
			}
		})
	}
}

func TestHostSessionRevealRefusalNeverOpensFinder(t *testing.T) {
	useConfigDir(t)
	r, root := openHostRuntime(t)
	ctx := t.Context()
	session, err := r.CreateSession(ctx, "reveal")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "target.txt"), "show\n")
	previous := finderOpenHook
	t.Cleanup(func() { finderOpenHook = previous })
	calls := 0
	wantPath := filepath.Join(r.WorkspacePath(), "target.txt")
	finderOpenHook = func(_ context.Context, path string, reveal bool) error {
		calls++
		if path != wantPath || !reveal {
			t.Fatalf("Finder invoked for %q (reveal=%v)", path, reveal)
		}
		return nil
	}
	if err := r.SessionRevealInFinder(ctx, session.ID, "target.txt"); err != nil || calls != 1 {
		t.Fatalf("authorized reveal called Finder %d times: %v", calls, err)
	}
	r.host.embedded.SetGrants([]string{hostapi.CapSessionsRead})
	t.Cleanup(func() { r.host.embedded.SetGrants(nil) })
	if err := r.SessionRevealInFinder(ctx, session.ID, "target.txt"); hostCode(err) != hostapi.CodePermissionDenied || calls != 1 {
		t.Fatalf("refused reveal called Finder %d times: %v", calls, err)
	}
}
