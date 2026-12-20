package backend

import (
	"context"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

// The daemon session opens no in-process Engine or supervisor, refuses Engine-only bindings with
// NOT_SUPPORTED, keeps one attachment per project and only releases it on Close (LIFE-01/02).
func TestDaemonSessionLifecycle(t *testing.T) {
	f := newDaemonFixture(t)
	ctx := context.Background()
	state := f.open(t)
	if state.WorkspaceGeneration != 1 || state.Workspace == "" {
		t.Fatalf("state %+v", state)
	}
	f.r.mu.RLock()
	engine, supervisor, first := f.r.engine, f.r.supervisor, f.r.attachment
	f.r.mu.RUnlock()
	if engine != nil || supervisor != nil || first.AttachmentID == "" || first.WorkspaceID == "" || first.ServerInstanceID == "" {
		t.Fatalf("engine=%v supervisor=%v attachment=%+v", engine, supervisor, first)
	}
	if _, err := f.r.GitCommit(ctx, "x"); !isHostCode(err, hostapi.CodeNotSupported) {
		t.Fatalf("GitCommit in the daemon session: %v", err)
	}
	if _, err := f.r.RunShell(ctx, "s", "true"); !isHostCode(err, hostapi.CodeNotSupported) {
		t.Fatalf("RunShell in the daemon session: %v", err)
	}
	again, err := f.r.OpenWorkspace(ctx, f.ws)
	if err != nil || again.WorkspaceGeneration != 1 {
		t.Fatalf("same project reopen: %+v %v", again, err)
	}
	f.r.mu.RLock()
	same := f.r.attachment
	f.r.mu.RUnlock()
	if same != first {
		t.Fatalf("same project re-attached: %+v -> %+v", first, same)
	}
	if list := f.workspaces(t); len(list) != 1 || list[0].Attachments != 1 {
		t.Fatalf("managed workspaces %+v", list)
	}
	if err := f.r.Close(); err != nil {
		t.Fatal(err)
	}
	list := f.workspaces(t)
	if len(list) != 1 || list[0].Attachments != 0 || list[0].Workspace.WorkspaceID != first.WorkspaceID {
		t.Fatalf("after Close the workspace must stay open with no attachment: %+v", list)
	}
	// A new Desktop process attaches to the same managed workspace again.
	f.r = New()
	f.open(t)
	f.r.mu.RLock()
	next := f.r.attachment
	f.r.mu.RUnlock()
	if next.WorkspaceID != first.WorkspaceID || next.AttachmentID == first.AttachmentID || next.ServerInstanceID != first.ServerInstanceID {
		t.Fatalf("reattach %+v after %+v", next, first)
	}
}

// Without an executable the daemon session opens nothing instead of falling back to Embedded.
func TestDaemonSessionWithoutExecutableRefuses(t *testing.T) {
	t.Setenv(DesktopHostEnv, "daemon")
	t.Setenv(DaemonBinaryEnv, "")
	t.Setenv("PATH", t.TempDir())
	r := New()
	if !r.InDaemonSession() || r.daemonInitErr == nil {
		t.Fatalf("session=%v err=%v", r.InDaemonSession(), r.daemonInitErr)
	}
	if _, err := r.OpenWorkspace(context.Background(), t.TempDir()); err == nil {
		t.Fatal("opened a workspace without the daemon")
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.engine != nil || r.host != nil {
		t.Fatal("fell back to an in-process Engine")
	}
}

// Settings → About reads the daemon and sends only the explicit drain the user asked for: quiesce
// and cancel_quiesce are reversible, and a stop of an idle daemon is the daemon's own decision.
func TestDaemonStatusAndExplicitDrain(t *testing.T) {
	f := newDaemonFixture(t)
	ctx := context.Background()
	f.open(t)
	st, err := f.r.DaemonStatus(ctx)
	if err != nil || st.Mode != "daemon" || !st.Connected || st.Error != "" || st.Health == nil || st.Health.State != hostapi.DaemonStateReady || len(st.Workspaces) != 1 {
		t.Fatalf("status %+v %v", st, err)
	}
	if _, err := f.r.DrainDaemon(ctx, "quiesce", false, ""); !isHostCode(err, hostapi.CodeInvalidArgument) {
		t.Fatalf("drain without a command id: %v", err)
	}
	if _, err := f.r.DrainDaemon(ctx, "restart", false, "w3-bad"); !isHostCode(err, hostapi.CodeInvalidArgument) {
		t.Fatalf("unknown action: %v", err)
	}
	q, err := f.r.DrainDaemon(ctx, hostapi.DrainActionQuiesce, false, "w3-quiesce-1")
	if err != nil || q.State != hostapi.DaemonStateQuiescing {
		t.Fatalf("quiesce %+v %v", q, err)
	}
	back, err := f.r.DrainDaemon(ctx, hostapi.DrainActionCancelQuiesce, false, "w3-cancel-1")
	if err != nil || back.State != hostapi.DaemonStateReady {
		t.Fatalf("cancel_quiesce %+v %v", back, err)
	}
	// The same command id is the same command: the daemon answers the first outcome, it is not run again.
	again, err := f.r.DrainDaemon(ctx, hostapi.DrainActionQuiesce, false, "w3-quiesce-1")
	if err == nil && again.State == hostapi.DaemonStateQuiescing {
		if st, _ := f.r.DaemonStatus(ctx); st.Health != nil && st.Health.State != hostapi.DaemonStateReady {
			t.Fatalf("a replayed command id quiesced the daemon again: %+v", st.Health)
		}
	}
	// Closing Desktop releases the attachment and never drains the daemon.
	if err := f.r.Close(); err != nil {
		t.Fatal(err)
	}
	f.r = New()
	// A fresh window reads no status before it connects, and reading does not start or touch the daemon.
	st, err = f.r.DaemonStatus(ctx)
	if err != nil || st.Connected || st.Health != nil {
		t.Fatalf("status before connecting: %+v %v", st, err)
	}
	if _, err := f.r.DrainDaemon(ctx, hostapi.DrainActionStop, true, "w3-stop-unconnected"); !isHostCode(err, hostapi.CodeUnavailable) {
		t.Fatalf("drain without a connection: %v", err)
	}
	if list := f.workspaces(t); len(list) != 1 || list[0].Attachments != 0 {
		t.Fatalf("the daemon must keep the released workspace: %+v", list)
	}
	f.open(t)
	st, err = f.r.DaemonStatus(ctx)
	if err != nil || !st.Connected || st.Health == nil || st.Health.State != hostapi.DaemonStateReady || len(st.Workspaces) != 1 {
		t.Fatalf("after reattach: %+v %v", st, err)
	}
}

// Without the daemon session the section has nothing to drain.
func TestDaemonStatusEmbedded(t *testing.T) {
	t.Setenv(DesktopHostEnv, "")
	r := New()
	st, err := r.DaemonStatus(context.Background())
	if err != nil || st.Mode != "embedded" || st.Health != nil {
		t.Fatalf("%+v %v", st, err)
	}
	if _, err := r.DrainDaemon(context.Background(), hostapi.DrainActionStop, true, "w3-stop"); !isHostCode(err, hostapi.CodeNotSupported) {
		t.Fatalf("drain in Embedded: %v", err)
	}
}
