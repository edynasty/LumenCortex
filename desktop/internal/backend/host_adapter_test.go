package backend

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// DT-04b: the migrated bindings reach Core through the Host adapter, which serves the Runtime's own
// Engine and RunSupervisor. These tests drive the real backend.Runtime (the object every Wails
// binding delegates to) over a real Engine, SQLite store and workspace.

func openHostRuntime(t *testing.T) (*Runtime, string) {
	t.Helper()
	root := t.TempDir()
	r := New()
	t.Cleanup(func() { _ = r.Close() })
	if _, err := r.OpenWorkspace(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	return r, root
}

func hostCode(err error) hostapi.Code {
	var e *hostapi.Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// One owner: a session the Host created is the Engine's own row, read back unchanged by the
// not yet migrated direct read, and the Host's view carries every field a new session has.
func TestHostCreateSessionIsTheEnginesSession(t *testing.T) {
	r, _ := openHostRuntime(t)
	ctx := context.Background()
	created, err := r.CreateSession(ctx, "write the release notes")
	if err != nil {
		t.Fatal(err)
	}
	_, stored, err := r.engine.Session(ctx, created.ID)
	if err != nil {
		t.Fatalf("the Host's session is not in the Runtime's Engine: %v", err)
	}
	if created.ID != stored.ID || created.Goal != stored.Goal || created.Status != stored.Status ||
		!created.CreatedAt.Equal(stored.CreatedAt) || !created.UpdatedAt.Equal(stored.UpdatedAt) ||
		created.ModelRef != stored.ModelRef || created.Agent != stored.Agent || created.Final != nil {
		t.Fatalf("created=%+v stored=%+v", created, stored)
	}
	// The created row is read back through session.rows.get: a new thread records the local runtime,
	// no delegation, no cause and no usage (not a zero usage).
	if created.Kind != "thread" || created.Runtime == nil || created.Runtime.Kind != RuntimeLocal || created.Delegation != "none" ||
		created.Cause != nil || created.Usage != nil || created.Provider != "" || created.Model != "" {
		t.Fatalf("a new session row: %+v", created)
	}
	list, err := r.ListSessions(ctx, 10, "")
	if err != nil || len(list.Sessions) != 1 || list.Sessions[0].ID != created.ID || list.NextPageToken != "" {
		t.Fatalf("list=%+v err=%v", list, err)
	}
	if _, err := r.CreateSession(ctx, "  "); hostCode(err) != hostapi.CodeInvalidArgument {
		t.Fatalf("an empty goal: err=%v, want INVALID_ARGUMENT", err)
	}
}

// Zero fallback: with the grants withdrawn the Host refuses, the binding returns that refusal, and
// nothing reaches the Engine by another path. Restoring the grants restores the binding.
func TestHostRevokedGrantRefusesWithoutFallback(t *testing.T) {
	r, root := openHostRuntime(t)
	ctx := context.Background()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.host.embedded.SetGrants([]string{})

	if _, err := r.CreateSession(ctx, "must not exist"); hostCode(err) != hostapi.CodePermissionDenied {
		t.Fatalf("create with no grant: err=%v, want PERMISSION_DENIED", err)
	}
	if list, err := r.engine.ListSessions(ctx, 10, 0); err != nil || len(list) != 0 {
		t.Fatalf("a refused create wrote a session: %+v err=%v", list, err)
	}
	// The read is refused with the same generic answer as a protected path (DT04-CR-06): the adapter
	// does not ask the Host again to guess why, and the page never sees the file.
	read, err := r.ReadWorkspaceFile(ctx, "a.txt")
	if err != nil || read.File != nil || read.Problem != FileRefused {
		t.Fatalf("read with no grant: %+v err=%v; want problem %q and no content", read, err, FileRefused)
	}

	r.host.embedded.SetGrants(nil)
	if read, err := r.ReadWorkspaceFile(ctx, "a.txt"); err != nil || read.File == nil || read.File.Content != "a\n" {
		t.Fatalf("read after the grants return: %+v err=%v", read, err)
	}
	if _, err := r.CreateSession(ctx, "now allowed"); err != nil {
		t.Fatal(err)
	}
}

// A capability the embedded server does not implement is refused before any call.
func TestHostUnsupportedCapabilityIsRefused(t *testing.T) {
	r, _ := openHostRuntime(t)
	if err := r.host.supported(hostapi.CapDaemonDetach); hostCode(err) != hostapi.CodeNotSupported {
		t.Fatalf("daemon detach: err=%v, want NOT_SUPPORTED", err)
	}
	if err := r.host.supported(hostapi.CapFilesRead); err != nil {
		t.Fatalf("files.read: %v", err)
	}
}

// The adapter lives and dies with the workspace's Engine: switching projects closes the old Host
// before its supervisor and Engine, and closing the Runtime leaves no Host behind.
func TestHostAdapterFollowsTheWorkspace(t *testing.T) {
	r, _ := openHostRuntime(t)
	ctx := context.Background()
	old := r.host
	oldWorkspace := old.client.Workspace()
	if _, err := r.OpenWorkspace(ctx, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if r.host == old || r.host.client.Workspace() == oldWorkspace {
		t.Fatal("a new project must get its own Host over its own Engine")
	}
	if _, err := old.client.CreateSession(ctx, hostapi.CreateSessionRequest{Scope: oldWorkspace, Goal: "late"}); hostCode(err) != hostapi.CodeServerDraining {
		t.Fatalf("the previous project's Host still admits: err=%v", err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if r.host != nil {
		t.Fatal("Close left a Host")
	}
	if _, err := r.CreateSession(ctx, "after close"); err != ErrNoWorkspace {
		t.Fatalf("err=%v, want ErrNoWorkspace", err)
	}
}

// The file binding keeps Core's revision token and confinement through the Host: equal bytes read
// as the same revision, changed bytes as another, and a symlink is followed only inside the checkout.
func TestHostReadFileRevisionAndSymlinks(t *testing.T) {
	r, root := openHostRuntime(t)
	ctx := context.Background()
	outside := filepath.Join(t.TempDir(), "secret.txt")
	for path, data := range map[string]string{filepath.Join(root, "a.txt"): "one\n", outside: "secret\n"} {
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	first, err := r.ReadWorkspaceFile(ctx, "a.txt")
	if err != nil || first.File == nil {
		t.Fatalf("%+v err=%v", first, err)
	}
	again, _ := r.ReadWorkspaceFile(ctx, "a.txt")
	if again.File == nil || again.File.Revision != first.File.Revision {
		t.Fatalf("equal bytes must keep the revision: %+v vs %+v", again.File, first.File)
	}
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	changed, _ := r.ReadWorkspaceFile(ctx, "a.txt")
	if changed.File == nil || changed.File.Revision == first.File.Revision || changed.File.Content != "two\n" {
		t.Fatalf("changed bytes must change the revision: %+v", changed.File)
	}

	if err := os.Symlink("a.txt", filepath.Join(root, "inside-link.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "outside-link.txt")); err != nil {
		t.Fatal(err)
	}
	if inside, err := r.ReadWorkspaceFile(ctx, "inside-link.txt"); err != nil || inside.File == nil || inside.File.Content != "two\n" {
		t.Fatalf("a link inside the checkout: %+v err=%v", inside, err)
	}
	escaped, err := r.ReadWorkspaceFile(ctx, "outside-link.txt")
	if err != nil || escaped.File != nil || escaped.Problem != FileRefused {
		t.Fatalf("a link out of the checkout: %+v err=%v, want problem %q and no content", escaped, err, FileRefused)
	}
}

// DT-04c: Stop is the Host's preview and exact stop. A withheld stop grant refuses it, nothing falls
// back to the supervisor's own cancel, and the run keeps running; with the grant Stop names the run.
func TestHostStopWithoutGrantLeavesTheRunRunning(t *testing.T) {
	var asked atomic.Int32
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		asked.Add(1)
		select {
		case <-req.Context().Done():
		case <-release:
		}
	}))
	defer server.Close()
	// A handler still holding a request must not block the server's Close at the end of the test.
	defer close(release)
	writeTestCatalog(t, useConfigDir(t), server.URL+"/v1", "test/a")
	r := openRuntime(t, canonicalDir(t))
	ctx := context.Background()
	session, err := r.CreateSession(ctx, "a run the user stops")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.StartAgent(ctx, session.ID, AgentConfig{Policy: "read-only", MaxSteps: 1}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the run to ask the model", func() bool { return asked.Load() > 0 })

	r.host.embedded.SetGrants([]string{hostapi.CapSessionsRead})
	if cancelled, err := r.CancelSubtree(ctx, session.ID); hostCode(err) != hostapi.CodePermissionDenied || cancelled.Requested != nil {
		t.Fatalf("Stop without the grant = %v, %v; want PERMISSION_DENIED", cancelled, err)
	}
	if !r.supervisor.Active(session.ID) {
		t.Fatal("a refused Stop stopped the run")
	}

	r.host.embedded.SetGrants(nil)
	if cancelled, err := r.CancelSubtree(ctx, session.ID); err != nil || !slices.Equal(cancelled.Requested, []string{session.ID}) || cancelled.Truncated {
		t.Fatalf("Stop = %v, %v; want the session", cancelled, err)
	}
	waitIdle(t, r, ctx)
	// A session Core does not know is the Host's NOT_FOUND (the direct cancel answered an empty list).
	if cancelled, err := r.CancelSubtree(ctx, "session_missing"); hostCode(err) != hostapi.CodeNotFound || cancelled.Requested != nil {
		t.Fatalf("Stop of an unknown session = %v, %v; want NOT_FOUND", cancelled, err)
	}
}

// DT-04c: a run held elsewhere reaches the page as Core's own text, which it localizes; a Host code that
// stands for several Core errors stays the Host's answer.
func TestHostRunHeldReachesThePageAsCoresText(t *testing.T) {
	if err := pageError(hostapi.NewError(hostapi.CodeRunHeld, "")); !errors.Is(err, lcx.ErrRunHeld) {
		t.Fatalf("RUN_HELD reached the page as %v", err)
	}
	stale := hostapi.NewError(hostapi.CodePreconditionFailed, "")
	if err := pageError(stale); err != stale {
		t.Fatalf("PRECONDITION_FAILED reached the page as %v", err)
	}
}

// DT-04: Delete is the Host's session.delete. A withheld delete grant refuses it before any effect and
// nothing falls back to the Engine's own deletion; a running session is RUN_HELD (refusal runHeld) and
// keeps running; a session Core does not know stays the Host's NOT_FOUND; with the grant an idle
// worktree session is deleted with its worktree, and the result is Core's.
func TestHostDeleteRefusesWithoutGrantAndNeverFallsBack(t *testing.T) {
	var asked atomic.Int32
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		asked.Add(1)
		select {
		case <-req.Context().Done():
		case <-release:
		}
	}))
	defer server.Close()
	defer close(release)
	writeTestCatalog(t, useConfigDir(t), server.URL+"/v1", "test/a")
	r, root := worktreeRuntime(t)
	ctx := context.Background()
	session, identity := worktreeSession(t, r, "a session the user deletes")

	r.host.embedded.SetGrants([]string{hostapi.CapSessionsRead})
	outcome, err := r.DeleteSession(ctx, session.ID, WorktreeCleanup{})
	if hostCode(err) != hostapi.CodePermissionDenied || outcome.Result != nil || outcome.Refusal != nil {
		t.Fatalf("Delete without the grant = %+v, %v; want PERMISSION_DENIED", outcome, err)
	}
	if _, err := r.GetSession(ctx, session.ID); err != nil || !exists(identity.Path) {
		t.Fatalf("a refused Delete removed something: session err=%v, worktree exists=%v", err, exists(identity.Path))
	}
	r.host.embedded.SetGrants(nil)

	running, err := r.CreateSession(ctx, "a running session")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.StartAgent(ctx, running.ID, AgentConfig{Policy: "read-only", MaxSteps: 1}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the run to ask the model", func() bool { return asked.Load() > 0 })
	outcome, err = r.DeleteSession(ctx, running.ID, WorktreeCleanup{})
	if err != nil || outcome.Refusal == nil || outcome.Refusal.Code != WorktreeRefusalRunHeld {
		t.Fatalf("Delete of a running session = %+v, %v; want refusal runHeld", outcome, err)
	}
	if !r.supervisor.Active(running.ID) {
		t.Fatal("a refused Delete stopped the run")
	}

	if outcome, err := r.DeleteSession(ctx, "session_missing", WorktreeCleanup{}); hostCode(err) != hostapi.CodeNotFound || outcome.Result != nil {
		t.Fatalf("Delete of an unknown session = %+v, %v; want NOT_FOUND", outcome, err)
	}

	resolveFixtureCheckout(t, root, identity.Path)
	outcome, err = r.DeleteSession(ctx, session.ID, WorktreeCleanup{})
	if err != nil || outcome.Result == nil || outcome.Result.SessionID != session.ID || outcome.Result.Worktree.DirectoryRemoved {
		t.Fatalf("Delete = %+v, %v; want the session deleted after local resolution", outcome, err)
	}
	if _, err := r.GetSession(ctx, session.ID); err == nil || exists(identity.Path) {
		t.Fatalf("after Delete: session err=%v, worktree exists=%v", err, exists(identity.Path))
	}
}
