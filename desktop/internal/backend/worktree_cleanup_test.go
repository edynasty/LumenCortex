package backend

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// The Desktop adapter over Core's worktree cleanup (ADR-0005): refusals arrive as
// structured outcomes with Core's fresh inspection, successes as Core's results.

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s: %v: %s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

func commitFile(t *testing.T, dir, name, content string) {
	t.Helper()
	writeFile(t, filepath.Join(dir, name), content)
	gitIn(t, dir, "add", name)
	gitIn(t, dir, "commit", "-m", "add "+name)
}

func hasBranch(root, branch string) bool {
	cmd := exec.Command("git", "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
	cmd.Dir = root
	return cmd.Run() == nil
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func (r *Runtime) isActive(t *testing.T, sessionID string) bool {
	t.Helper()
	state, err := r.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, run := range state.ActiveRuns {
		if run.SessionID == sessionID {
			return true
		}
	}
	return false
}

func worktreeRuntime(t *testing.T) (*Runtime, string) {
	t.Helper()
	root := setupGitWorkspace(t)
	commitFile(t, root, ".gitignore", ".env\nnode_modules/\n")
	r := newTestRuntime(t)
	t.Cleanup(func() { _ = r.Close() })
	if _, err := r.OpenWorkspace(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	// The daemon attaches a session worktree only in a trusted workspace.
	trustOpen(t, r)
	return r, root
}

func sessionWorktreePath(t *testing.T, r *Runtime, sessionID string) string {
	t.Helper()
	h, att, err := r.daemonHost()
	if err != nil {
		t.Fatal(err)
	}
	view, err := h.client.FilesLocalTarget(context.Background(), hostapi.FilesLocalTargetRequest{
		Scope: h.client.Session(sessionID), AttachmentID: att.AttachmentID, Path: "",
	})
	if err != nil {
		t.Fatal(err)
	}
	return view.Path
}

func worktreeSession(t *testing.T, r *Runtime, goal string) (Session, SessionRuntime) {
	t.Helper()
	session, err := r.CreateSessionWithRuntime(context.Background(), goal, nil, RuntimeWorktree, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if session.WorktreeError != "" {
		t.Fatalf("worktree session %s: %s", session.ID, session.WorktreeError)
	}
	identity, err := r.SessionRuntime(context.Background(), session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if identity.Kind != RuntimeWorktree {
		t.Fatalf("session %s runs %q, want a worktree", session.ID, identity.Kind)
	}
	identity.Path = sessionWorktreePath(t, r, session.ID)
	return session, identity
}

func inspected(t *testing.T, r *Runtime, sessionID string) WorktreeCleanup {
	t.Helper()
	in, err := r.InspectSessionWorktree(context.Background(), sessionID)
	if err != nil {
		t.Fatal(err)
	}
	return WorktreeCleanup{Discard: &WorktreeDiscard{ExpectHead: in.Head, ExpectStatusDigest: in.StatusDigest}}
}

// Resolve only the temporary fixture's own registration after preserving the checkout.
func resolveFixtureCheckout(t *testing.T, root, path string) {
	t.Helper()
	if err := os.Rename(path, filepath.Join(t.TempDir(), "preserved-checkout")); err != nil {
		t.Fatal(err)
	}
	gitIn(t, root, "worktree", "remove", "--force", path)
}

func refuseInspectedDiscard(t *testing.T, r *Runtime, sessionID string) {
	t.Helper()
	outcome, err := r.RemoveSessionWorktree(context.Background(), sessionID, inspected(t, r, sessionID))
	refused(t, outcome, err, WorktreeRefusalAutoMoveUnsupported)
}

func refused(t *testing.T, outcome WorktreeCleanupOutcome, err error, code string) *WorktreeRefusal {
	t.Helper()
	if err != nil || outcome.Result != nil || outcome.Refusal == nil || outcome.Refusal.Code != code {
		t.Fatalf("outcome=%+v err=%v, want refusal %q", outcome, err, code)
	}
	return outcome.Refusal
}

func TestWorktreeCleanupOutcomes(t *testing.T) {
	ctx := context.Background()
	// The provider is never contacted: the only Start below fails on the missing worktree.
	writeTestCatalog(t, useConfigDir(t), "http://127.0.0.1:1/v1", "test/a")
	r, root := worktreeRuntime(t)

	t.Run("clean worktree requires local resolution", func(t *testing.T) {
		session, identity := worktreeSession(t, r, "clean")
		blocked, err := r.RemoveSessionWorktree(ctx, session.ID, WorktreeCleanup{})
		refused(t, blocked, err, WorktreeRefusalAutoMoveUnsupported)
		resolveFixtureCheckout(t, root, identity.Path)
		outcome, err := r.RemoveSessionWorktree(ctx, session.ID, WorktreeCleanup{})
		if err != nil || outcome.Result == nil || outcome.Result.Action != "removed" || !outcome.Result.BranchDeleted {
			t.Fatalf("outcome=%+v err=%v", outcome, err)
		}
		if exists(identity.Path) || hasBranch(root, identity.Branch) {
			t.Fatal("the clean worktree was not removed")
		}
		if after, _ := r.SessionRuntime(ctx, session.ID); after.Kind != RuntimeLocal {
			t.Fatalf("the session is still bound: %+v", after)
		}
	})

	t.Run("dirty refuses both default and inspected discard", func(t *testing.T) {
		session, identity := worktreeSession(t, r, "dirty")
		writeFile(t, filepath.Join(identity.Path, "draft.txt"), "unsaved\n")
		outcome, err := r.RemoveSessionWorktree(ctx, session.ID, WorktreeCleanup{})
		refusal := refused(t, outcome, err, WorktreeRefusalDirty)
		if refusal.Inspection == nil || !slices.Equal(refusal.Inspection.DirtyFiles, []string{"draft.txt"}) {
			t.Fatalf("refusal inspection=%+v", refusal.Inspection)
		}
		outcome, err = r.RemoveSessionWorktree(ctx, session.ID, WorktreeCleanup{KeepBranch: true})
		refused(t, outcome, err, WorktreeRefusalDirty)
		if !exists(filepath.Join(identity.Path, "draft.txt")) {
			t.Fatal("a refusal deleted the unsaved file")
		}
		refuseInspectedDiscard(t, r, session.ID)
		if !exists(filepath.Join(identity.Path, "draft.txt")) {
			t.Fatal("confirmed discard removed an existing checkout")
		}
	})

	t.Run("a discard of changed work is stale", func(t *testing.T) {
		session, identity := worktreeSession(t, r, "stale")
		writeFile(t, filepath.Join(identity.Path, "draft.txt"), "first\n")
		confirmed := inspected(t, r, session.ID)
		writeFile(t, filepath.Join(identity.Path, "draft.txt"), "first, then more work\n")
		outcome, err := r.RemoveSessionWorktree(ctx, session.ID, confirmed)
		refusal := refused(t, outcome, err, WorktreeRefusalStale)
		if refusal.Inspection == nil || refusal.Inspection.StatusDigest == confirmed.Discard.ExpectStatusDigest {
			t.Fatalf("a stale refusal must carry the fresh state: %+v", refusal.Inspection)
		}
		if body := readFile(t, filepath.Join(identity.Path, "draft.txt")); body != "first, then more work\n" {
			t.Fatal("a stale discard destroyed the newer edit")
		}
		refuseInspectedDiscard(t, r, session.ID)
	})

	t.Run("unapplied commits refuse; keep branch keeps them", func(t *testing.T) {
		session, identity := worktreeSession(t, r, "commits")
		commitFile(t, identity.Path, "feature.txt", "feature\n")
		outcome, err := r.RemoveSessionWorktree(ctx, session.ID, WorktreeCleanup{})
		refusal := refused(t, outcome, err, WorktreeRefusalUnapplied)
		if refusal.Inspection == nil || len(refusal.Inspection.UnappliedCommits) != 1 {
			t.Fatalf("refusal inspection=%+v", refusal.Inspection)
		}
		outcome, err = r.RemoveSessionWorktree(ctx, session.ID, WorktreeCleanup{KeepBranch: true})
		refused(t, outcome, err, WorktreeRefusalAutoMoveUnsupported)
		resolveFixtureCheckout(t, root, identity.Path)
		outcome, err = r.RemoveSessionWorktree(ctx, session.ID, WorktreeCleanup{KeepBranch: true})
		if err != nil || outcome.Result == nil || !outcome.Result.BranchKept || outcome.Result.DirectoryRemoved {
			t.Fatalf("keep branch: outcome=%+v err=%v", outcome, err)
		}
		if exists(identity.Path) || !hasBranch(root, identity.Branch) {
			t.Fatal("KeepBranch must remove the directory and keep the branch")
		}
	})

	t.Run("ignored local files refuse the default", func(t *testing.T) {
		session, identity := worktreeSession(t, r, "ignored")
		writeFile(t, filepath.Join(identity.Path, ".env"), "TOKEN=local\n")
		outcome, err := r.RemoveSessionWorktree(ctx, session.ID, WorktreeCleanup{})
		refusal := refused(t, outcome, err, WorktreeRefusalIgnored)
		if refusal.Inspection == nil || !slices.Equal(refusal.Inspection.IgnoredFiles, []string{".env"}) {
			t.Fatalf("refusal inspection=%+v", refusal.Inspection)
		}
		if !exists(filepath.Join(identity.Path, ".env")) {
			t.Fatal("the default deleted an ignored .env")
		}
		refuseInspectedDiscard(t, r, session.ID)
		if !exists(filepath.Join(identity.Path, ".env")) {
			t.Fatal("confirmed discard removed an ignored file")
		}
	})

	t.Run("uncertain ownership is refused pre-dispatch by Host", func(t *testing.T) {
		session, identity := worktreeSession(t, r, "switched")
		confirmed := inspected(t, r, session.ID)
		gitIn(t, identity.Path, "checkout", "-q", "-b", "elsewhere")
		if _, err := r.InspectSessionWorktree(ctx, session.ID); hostCode(err) != hostapi.CodePreconditionFailed {
			t.Fatalf("an unprovable checkout must be refused by the Host: %v", err)
		}
		// Core 1.7 worktrees.inspect fails closed with PRECONDITION_FAILED when the checkout cannot
		// be proven (host/handlers_p3c_wp8_v15.go:213), so RemoveSessionWorktree stops before dispatch.
		if _, err := r.RemoveSessionWorktree(ctx, session.ID, confirmed); hostCode(err) != hostapi.CodePreconditionFailed {
			t.Fatalf("remove with switched branch: err=%v, want PRECONDITION_FAILED", err)
		}
		if _, err := r.RemoveSessionWorktree(ctx, session.ID, WorktreeCleanup{KeepBranch: true}); hostCode(err) != hostapi.CodePreconditionFailed {
			t.Fatalf("retain with switched branch: err=%v, want PRECONDITION_FAILED", err)
		}
		if !exists(identity.Path) {
			t.Fatal("refused cleanup deleted the switched checkout")
		}
	})

	t.Run("missing directory is diagnosed and detachable", func(t *testing.T) {
		session, identity := worktreeSession(t, r, "missing")
		if err := os.RemoveAll(identity.Path); err != nil {
			t.Fatal(err)
		}
		in, err := r.InspectSessionWorktree(ctx, session.ID)
		if err != nil || in.Exists || !in.BranchExists {
			t.Fatalf("inspection=%+v err=%v", in, err)
		}
		// Host API 1.5 classifies a missing worktree as NOT_FOUND (DT04-CR-05); the page's diagnosis
		// still comes from InspectSessionWorktree above.
		_, err = r.StartAgent(ctx, session.ID, AgentConfig{Policy: "read-only", MaxSteps: 1})
		if hostCode(err) != hostapi.CodeNotFound {
			t.Fatalf("Start on a missing worktree: err=%v, want NOT_FOUND", err)
		}
		outcome, err := r.RemoveSessionWorktree(ctx, session.ID, WorktreeCleanup{})
		refused(t, outcome, err, WorktreeRefusalRegistrationPending)
		gitIn(t, root, "worktree", "remove", "--force", identity.Path)
		outcome, err = r.RemoveSessionWorktree(ctx, session.ID, WorktreeCleanup{})
		if err != nil || outcome.Result == nil || outcome.Result.Action != "removed" {
			t.Fatalf("detach: outcome=%+v err=%v", outcome, err)
		}
		if hasBranch(root, identity.Branch) {
			t.Fatal("the branch of a fully applied missing worktree was kept")
		}
	})

	t.Run("delete session is a different operation", func(t *testing.T) {
		session, identity := worktreeSession(t, r, "delete me")
		writeFile(t, filepath.Join(identity.Path, "draft.txt"), "unsaved\n")
		// Through the Host a dirty worktree is the generic refusal (DT04-CR-11): no reason, no inspection.
		outcome, err := r.DeleteSession(ctx, session.ID, WorktreeCleanup{})
		if err != nil || outcome.Refusal == nil || outcome.Refusal.Code != WorktreeRefusalRefused || outcome.Refusal.Inspection != nil {
			t.Fatalf("delete of a dirty session: outcome=%+v err=%v", outcome, err)
		}
		if !exists(filepath.Join(identity.Path, "draft.txt")) {
			t.Fatal("a refused deletion touched the worktree")
		}
		if _, err := r.GetSession(ctx, session.ID); err != nil {
			t.Fatalf("a refused deletion removed the session: %v", err)
		}
		outcome, err = r.DeleteSession(ctx, session.ID, inspected(t, r, session.ID))
		if err != nil || outcome.Result != nil || outcome.Refusal == nil || outcome.Refusal.Code != WorktreeRefusalAutoMoveUnsupported || !exists(filepath.Join(identity.Path, "draft.txt")) {
			t.Fatalf("confirmed delete must preserve checkout: %+v %v", outcome, err)
		}
		resolveFixtureCheckout(t, root, identity.Path)
		outcome, err = r.DeleteSession(ctx, session.ID, WorktreeCleanup{})
		if err != nil || outcome.Result == nil || outcome.Result.Worktree.DirectoryRemoved {
			t.Fatalf("delete: outcome=%+v err=%v", outcome, err)
		}
		state, err := r.State(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range state.Sessions {
			if s.ID == session.ID {
				t.Fatal("the deleted session is still listed")
			}
		}
	})
}

// A worktree session spawns a read-only borrower. Parent completion cancels that owned invocation.
// Core 1ef291d (HB-RC3-05) refuses to start the child again through the host: a child runs only
// under its original launch authority and limits, so Desktop's Start fails closed and changes
// nothing. The ended borrower still names the owner's worktree, refuses its own removal and is
// deleted with its owner. (The running-borrower lease against the owner is Core's regression,
// runtime/child_worktree_test.go; Desktop can no longer start a borrower on its own.)
func TestBorrowerAndDependentsThroughDesktop(t *testing.T) {
	parentWaiting := make(chan struct{})
	releaseParent := make(chan struct{})
	releaseChild := make(chan struct{})
	childStarted := make(chan struct{})
	var parentOnce, childOnce = make(chan struct{}, 1), make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		switch {
		case strings.Contains(string(body), "read-only LumenCortex subagent"):
			select {
			case childOnce <- struct{}{}:
				close(childStarted)
			default:
			}
			select {
			case <-releaseChild:
			case <-req.Context().Done():
				return
			}
			replyText(w, "child finding")
		case strings.Contains(string(body), `"role":"tool"`):
			select {
			case parentOnce <- struct{}{}:
				close(parentWaiting)
			default:
			}
			select {
			case <-releaseParent:
			case <-req.Context().Done():
				return
			}
			replyText(w, "parent answered")
		default:
			replyToolCall(w, "spawn-1", "spawn_subagent", `{"goal":"look around"}`)
		}
	}))
	defer server.Close()
	writeTestCatalog(t, useConfigDir(t), server.URL+"/v1", "test/a")

	ctx := context.Background()
	r, root := worktreeRuntime(t)
	parent, identity := worktreeSession(t, r, "parent")
	if _, err := r.StartAgent(ctx, parent.ID, AgentConfig{Policy: "full", MaxSteps: 4}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, parentWaiting, "the parent's second model call")
	waitFor(t, childStarted, "the child's first model call")

	outcome, err := r.RemoveSessionWorktree(ctx, parent.ID, WorktreeCleanup{})
	refused(t, outcome, err, WorktreeRefusalRunHeld)

	close(releaseParent)
	waitUntil(t, "the parent's run to end", func() bool { return !r.isActive(t, parent.ID) })

	tree, err := r.SubagentTree(ctx, parent.ID)
	if err != nil || len(tree.Nodes) != 1 {
		t.Fatalf("subagent tree=%+v err=%v", tree, err)
	}
	child := tree.Nodes[0].SessionID
	if r.isActive(t, child) {
		t.Fatal("owned child survived parent completion")
	}
	before, err := recentRows(ctx, r, child, 50)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.StartAgent(ctx, child, AgentConfig{MaxSteps: 4}); hostCode(err) != hostapi.CodePermissionDenied {
		t.Fatalf("direct start of an owned child: err=%v, want PERMISSION_DENIED", err)
	}
	if r.isActive(t, child) {
		t.Fatal("a refused child start left a run")
	}
	if after, err := recentRows(ctx, r, child, 50); err != nil || len(after) != len(before) {
		t.Fatalf("a refused child start wrote to the transcript: %d -> %d rows, err=%v", len(before), len(after), err)
	}
	childRuntime, err := r.InspectSessionWorktree(ctx, child)
	if err != nil || childRuntime.Role != lcx.WorktreeBorrower || childRuntime.Owner != parent.ID || childRuntime.Path != "" || !childRuntime.Incomplete {
		t.Fatalf("child inspection=%+v err=%v", childRuntime, err)
	}

	close(releaseChild)
	// Core 1.7 allows a borrower to unbind without affecting the owner's checkout
	// (host/v17_worktrees.go:65 v17ValidCleanup, docs/adr/0005-session-worktree-ownership-and-deletion.md:32).
	// Borrower discard is rejected by Core's wire validator before dispatch, and Apply is refused as borrowed.
	outcome, err = r.RemoveSessionWorktree(ctx, child, WorktreeCleanup{})
	if err != nil || outcome.Result == nil || outcome.Result.DirectoryRemoved {
		t.Fatalf("borrower unbind: outcome=%+v err=%v", outcome, err)
	}
	if !exists(identity.Path) {
		t.Fatal("borrower unbind removed the owner's checkout")
	}

	resolveFixtureCheckout(t, root, identity.Path)
	deleted, err := r.DeleteSession(ctx, parent.ID, WorktreeCleanup{})
	if err != nil || deleted.Result == nil || !slices.Equal(deleted.Result.DeletedChildren, []string{child}) || deleted.Result.Worktree.DirectoryRemoved {
		t.Fatalf("delete after the child ended: outcome=%+v err=%v", deleted, err)
	}
	for _, id := range []string{parent.ID, child} {
		if _, err := r.GetSession(ctx, id); !isHostCode(err, hostapi.CodeNotFound) && !isHostCode(err, hostapi.CodePermissionDenied) {
			t.Fatalf("deleted session row %s: %v", id, err)
		}
		if messages, err := recentRows(ctx, r, id, 50); len(messages) != 0 {
			t.Fatalf("deleted transcript still readable: %d rows, err=%v", len(messages), err)
		}
		if history, err := r.EventsHistory(ctx, id, "", 50); len(history.Events) != 0 {
			t.Fatalf("deleted session history still readable: %d events, err=%v", len(history.Events), err)
		}
	}
}

func waitFor(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(15 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func waitUntil(t *testing.T, what string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
