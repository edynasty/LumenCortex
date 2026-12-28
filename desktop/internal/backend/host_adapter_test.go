package backend

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// DT-04b/DT-08: the migrated bindings reach Core through the Host adapter over the managed lcx
// daemon. These tests drive the real backend.Runtime (the object every Wails binding delegates to).

func TestDaemonExecutableFromPath(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "lcx")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(self, bin); err != nil {
		t.Fatal(err)
	}
	t.Setenv(DaemonBinaryEnv, "")
	t.Setenv("PATH", dir)
	if got, err := daemonExecutable(); err != nil || got != bin {
		t.Fatalf("daemon executable = %q, %v; want %q", got, err, bin)
	}
}

func openHostRuntime(t *testing.T) (*Runtime, string) {
	t.Helper()
	root := t.TempDir()
	r := newTestRuntime(t)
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

// One owner: a session the Host created is read back unchanged by GetSession and ListSessions, and
// the Host's view carries every field a new session has.
func TestHostCreateSessionIsTheEnginesSession(t *testing.T) {
	r, _ := openHostRuntime(t)
	ctx := context.Background()
	created, err := r.CreateSession(ctx, "write the release notes")
	if err != nil {
		t.Fatal(err)
	}
	stored, err := r.GetSession(ctx, created.ID)
	if err != nil {
		t.Fatalf("the Host's session could not be read back: %v", err)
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
	// In the daemon session, switching projects releases Desktop's attachment but keeps the previous
	// workspace open in the daemon (LIFE-01/02); only Close drops Desktop's client.
	if _, err := old.client.CreateSession(ctx, hostapi.CreateSessionRequest{Scope: oldWorkspace, Goal: "late"}); err != nil {
		t.Fatalf("expected daemon workspace to remain open after attachment release: err=%v", err)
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
