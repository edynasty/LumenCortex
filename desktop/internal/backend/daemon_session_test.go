package backend

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	_ "github.com/mattn/go-sqlite3"
)

// The daemon session keeps one attachment per project and only releases it on Close (LIFE-01/02).
func TestDaemonSessionLifecycle(t *testing.T) {
	f := newDaemonFixture(t)
	ctx := context.Background()
	state := f.open(t)
	if state.WorkspaceGeneration != 1 || state.Workspace == "" {
		t.Fatalf("state %+v", state)
	}
	f.r.mu.RLock()
	first := f.r.attachment
	f.r.mu.RUnlock()
	if first.AttachmentID == "" || first.WorkspaceID == "" || first.ServerInstanceID == "" {
		t.Fatalf("attachment=%+v", first)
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
	t.Setenv(DaemonBinaryEnv, "")
	t.Setenv("PATH", t.TempDir())
	r := newTestRuntime(t)
	if r.daemonInitErr == nil {
		t.Fatalf("expected daemonInitErr without executable")
	}
	if _, err := r.OpenWorkspace(context.Background(), t.TempDir()); err == nil {
		t.Fatal("opened a workspace without the daemon")
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.host != nil {
		t.Fatal("host adapter was initialized without the daemon")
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
	if _, err := f.r.DrainDaemon(ctx, "restart", false, "w3-no-upgrade"); !isHostCode(err, hostapi.CodeInvalidArgument) {
		t.Fatalf("restarted an unmanaged instance with no pending upgrade: %v", err)
	}
	if _, err := f.r.DrainDaemon(ctx, "invalid", false, "w3-bad"); !isHostCode(err, hostapi.CodeInvalidArgument) {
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

func TestDaemonBuildMismatch(t *testing.T) {
	for _, tc := range []struct {
		name, version, commit, date, reason, blocked string
	}{
		{"same revision", "0.10.0-preview", "current", "", "", ""},
		{"old product", "0.9.0", "old", "", "stale", ""},
		{"old commit", "0.10.0-preview", "old", "2025-01-01T00:00:00Z", "stale", ""},
		{"legacy", "0.10.0-preview", "", "", "stale", ""},
		{"stable release", "0.10.0", "new", "", "stale", "newer"},
		{"new commit", "0.10.0-preview", "new", "2027-01-01T00:00:00Z", "stale", "newer"},
		{"unknown", "development", "", "", "stale", "unverified"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &daemonConn{verified: true, endpoint: daemonEndpoint{Commit: tc.commit, CommitTime: tc.date},
				companion: daemonBuild{Version: "0.10.0-preview", Commit: "current", CommitTime: "2026-01-01T00:00:00Z"}}
			if reason, blocked := d.buildMismatch(tc.version); reason != tc.reason || blocked != tc.blocked {
				t.Fatalf("reason=%q blocked=%q", reason, blocked)
			}
		})
	}
}

func TestDaemonUpgradeRequiresCompleteIdleInventory(t *testing.T) {
	health := hostapi.DaemonHealthView{State: hostapi.DaemonStateReady, WorkspaceCount: 1}
	if !daemonBusy(health, nil) {
		t.Fatal("an invisible workspace was treated as idle")
	}
	for _, inv := range []hostapi.HostResourceInventoryView{
		{ActiveRunSessions: []string{"session"}}, {ActiveJobs: 1}, {AdmittingJobs: 1},
		{ActiveDebugSessions: 1}, {LSPServers: 1}, {MCPServers: 1},
	} {
		if !daemonBusy(health, []hostapi.ManagedWorkspaceView{{State: hostapi.WorkspaceStateReady, Inventory: inv}}) {
			t.Fatalf("active resource should not enter drain: %+v", inv)
		}
	}
}

// Keep the real fixture process, IPC, credentials, drain and replacement. Only model the
// discovery metadata that a bundled executable would see on an isolated default profile.
func (f *daemonFixture) reconnectBundled(t *testing.T, stale bool) string {
	t.Helper()
	old := f.control(t).Handshake().ServerInstanceID
	if err := f.r.Close(); err != nil {
		t.Fatal(err)
	}
	f.r = New()
	d := f.r.daemon
	if d.managed {
		t.Fatal("a runtime/state/binary override must disable automatic management")
	}
	d.managed = true
	run := d.run
	d.run = func(ctx context.Context, args ...string) ([]byte, error) {
		raw, err := run(ctx, args...)
		if err != nil || args[0] != "daemon" || (args[1] != "ensure" && args[1] != "status") {
			return raw, err
		}
		var discovery daemonDiscovery
		if err := json.Unmarshal(raw, &discovery); err != nil {
			return nil, err
		}
		discovery.VerifiedDefault = true
		discovery.Companion.Commit, discovery.Endpoint.Commit = "fixture-current", "fixture-current"
		if stale && discovery.Endpoint.ServerInstanceID == old {
			discovery.Endpoint.Commit = "fixture-old"
		}
		return json.Marshal(discovery)
	}
	return old
}

func TestDaemonBundledUpgradeSerializesFirstConnection(t *testing.T) {
	f := newDaemonFixture(t)
	old := f.reconnectBundled(t, true)
	type result struct {
		id  string
		err error
	}
	got := make(chan result, 2)
	for range 2 {
		go func() {
			_, ep, err := f.r.daemon.client(t.Context())
			got <- result{ep.ServerInstanceID, err}
		}()
	}
	a, b := <-got, <-got
	if a.err != nil || b.err != nil || a.id == old || a.id == "" || a.id != b.id {
		t.Fatalf("concurrent connection returned %v / %v, original=%q", a, b, old)
	}
	st, err := f.r.DaemonStatus(t.Context())
	if err != nil || !st.Connected || st.RestartRequired || st.Health.ServerInstanceID != a.id || st.DaemonCommit != "fixture-current" {
		t.Fatalf("status after replacement: %+v, %v", st, err)
	}
}

func TestDaemonBundledUpgradeRejectsChangedPeer(t *testing.T) {
	f := newDaemonFixture(t)
	old := f.reconnectBundled(t, true)
	d := f.r.daemon
	run := d.run
	d.run = func(ctx context.Context, args ...string) ([]byte, error) {
		raw, err := run(ctx, args...)
		if err != nil || args[1] != "status" {
			return raw, err
		}
		var live daemonDiscovery
		if err := json.Unmarshal(raw, &live); err != nil {
			return nil, err
		}
		live.Endpoint.PID++
		return json.Marshal(live)
	}
	if _, _, err := d.client(t.Context()); !isHostCode(err, hostapi.CodePreconditionFailed) {
		t.Fatalf("changed peer: %v", err)
	}
	st, err := f.r.DaemonStatus(t.Context())
	if err != nil || !st.RestartRequired || st.RestartBlocked != "unverified" || st.Error == "" || st.Health == nil || st.Health.ServerInstanceID != old {
		t.Fatalf("failed connection must report the original live daemon: %+v, %v", st, err)
	}
}

func TestDaemonBundledUpgradeRejectsChangedCompanionBeforeDrain(t *testing.T) {
	f := newDaemonFixture(t)
	old := f.reconnectBundled(t, true)
	d := f.r.daemon
	run := d.run
	d.run = func(ctx context.Context, args ...string) ([]byte, error) {
		raw, err := run(ctx, args...)
		if err != nil || args[1] != "status" {
			return raw, err
		}
		var live daemonDiscovery
		if err := json.Unmarshal(raw, &live); err != nil {
			return nil, err
		}
		live.Companion.Commit = "replacement-from-older-app"
		return json.Marshal(live)
	}
	if _, _, err := d.client(t.Context()); !isHostCode(err, hostapi.CodePreconditionFailed) {
		t.Fatalf("changed companion: %v", err)
	}
	st, err := f.r.DaemonStatus(t.Context())
	if err != nil || st.Health == nil || st.Health.ServerInstanceID != old || st.Health.State != hostapi.DaemonStateReady {
		t.Fatalf("original daemon should still be ready: %+v, %v", st, err)
	}
}

func TestDaemonBundledUpgradePreservesTerminalUntilIdle(t *testing.T) {
	f := newDaemonFixture(t)
	f.open(t)
	f.trust(t)
	ctx := t.Context()
	term, err := f.r.StartManagedTerminal(ctx, f.r.Generation(), "", 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	old := f.reconnectBundled(t, true)
	f.control(t) // no project is open in this window
	st, err := f.r.DaemonStatus(ctx)
	if err != nil || !st.RestartRequired || st.RestartReason != "stale" || st.RestartBlocked != "busy" || st.Health == nil ||
		st.Health.ServerInstanceID != old || st.Health.State != hostapi.DaemonStateReady {
		t.Fatalf("busy terminal should leave the original host ready: %+v, %v", st, err)
	}
	if _, err := f.r.DrainDaemon(ctx, "restart", true, "unsafe-restart"); !isHostCode(err, hostapi.CodeInvalidArgument) {
		t.Fatalf("forced restart: %v", err)
	}
	if res, err := f.r.DrainDaemon(ctx, "restart", false, "still-busy"); err != nil || !res.Unconfirmed || res.State != hostapi.DaemonStateReady {
		t.Fatalf("busy retry: %+v, %v", res, err)
	}
	// A terminal is not a turn in the wire inventory. Only Core's non-forcing
	// stop can decide it prevents installation. The observer below must survive.
	if err := f.r.DrainForUpdate(ctx, nil); !isHostCode(err, hostapi.CodePreconditionFailed) {
		t.Fatalf("installer ignored the live terminal: %v", err)
	}
	st, err = f.r.DaemonStatus(ctx)
	if err != nil || st.Health == nil || st.Health.State != hostapi.DaemonStateReady || st.Health.ServerInstanceID != old {
		t.Fatalf("refused install left the daemon stopped or quiesced: %+v, %v", st, err)
	}
	f.open(t)
	live, err := f.r.ObserveManagedTerminal(ctx, f.r.Generation(), term.ID, "0")
	if err != nil {
		t.Fatal(err)
	}
	if err := live.Close(ctx); err != nil {
		t.Fatal(err)
	}
	live.Release()
	if res, err := f.r.DrainDaemon(ctx, "restart", false, "now-idle"); err != nil || res.Unconfirmed || res.State != hostapi.DaemonStateReady {
		t.Fatalf("idle retry: %+v, %v", res, err)
	}
	st, err = f.r.DaemonStatus(ctx)
	if err != nil || st.RestartRequired || st.Health == nil || st.Health.ServerInstanceID == old || len(st.Workspaces) != 1 || st.Workspaces[0].Attachments != 1 {
		t.Fatalf("project did not reattach to replacement: %+v, %v", st, err)
	}
}

func TestDaemonUpdateCountsDetachedWork(t *testing.T) {
	workspaces := []hostapi.ManagedWorkspaceView{
		{Inventory: hostapi.HostResourceInventoryView{ActiveRunSessions: []string{"a", "b"}, ActiveJobs: 2}},
		{Inventory: hostapi.HostResourceInventoryView{AdmittingJobs: 1, RunningPlugins: 1}},
	}
	if got := turnCount(workspaces); got != 5 {
		t.Fatalf("active and admitting work across both workspaces = %d", got)
	}
}

func TestDaemonUpdateWithoutResidentDoesNotEnsure(t *testing.T) {
	f := newDaemonFixture(t)
	f.r.daemon.managed = true
	ctx := t.Context()
	if n, err := f.r.UpdateActivity(ctx); n != 0 || err != nil {
		t.Fatalf("activity without resident: %d, %v", n, err)
	}
	if err := f.r.DrainForUpdate(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.r.daemon.client(ctx); !isHostCode(err, hostapi.CodePreconditionFailed) {
		t.Fatalf("background client ensured the daemon during installation: %v", err)
	}
	f.r.ResumeAfterUpdateFailure()
	if _, err := os.Lstat(filepath.Join(f.root, "run", "daemon.sock")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("update started an unused daemon: %v", err)
	}
}

func TestDaemonUpdateAfterExplicitStop(t *testing.T) {
	f := newDaemonFixture(t)
	f.reconnectBundled(t, false)
	f.open(t)
	ctx := t.Context()
	d := f.r.daemon
	socket := d.endpoint.SocketPath
	// A missing rendezvous lock is not a stop if our control client still answers.
	run := d.run
	d.run = func(ctx context.Context, args ...string) ([]byte, error) {
		if args[1] == "status" {
			running := false
			return json.Marshal(daemonDiscovery{Running: &running, RuntimeDir: filepath.Dir(socket)})
		}
		return run(ctx, args...)
	}
	if err := f.r.DrainForUpdate(ctx, nil); !isHostCode(err, hostapi.CodePreconditionFailed) {
		t.Fatalf("ignored a live resident hidden from discovery: %v", err)
	}
	d.run = run
	stop, err := f.r.DrainDaemon(ctx, hostapi.DrainActionStop, false, "settings-stop-before-update")
	if err != nil || stop.Unconfirmed || stop.State != hostapi.DaemonStateStopping {
		t.Fatalf("Settings stop: %+v, %v", stop, err)
	}
	if n, err := f.r.UpdateActivity(ctx); n != 0 || err != nil {
		t.Fatalf("activity after Settings stop: %d, %v", n, err)
	}
	if err := f.r.DrainForUpdate(ctx, nil); err != nil {
		t.Fatal(err)
	}
	f.r.ResumeAfterUpdateFailure()
	if _, err := f.r.Project(f.ws).CancelSubtree(ctx, "ended"); !isHostCode(err, hostapi.CodeUnavailable) {
		t.Fatalf("late cancellation after stop: %v", err)
	}
	if _, err := os.Lstat(socket); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("restarted the explicitly stopped daemon: %v", err)
	}
}

func (f *daemonFixture) blockUpdateProvider(t *testing.T) (<-chan struct{}, func()) {
	t.Helper()
	entered, finish := make(chan struct{}, 1), make(chan struct{})
	release := sync.OnceFunc(func() { close(finish) })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		select {
		case entered <- struct{}{}:
		default:
		}
		select {
		case <-finish:
			replyText(w, "finished before update")
		case <-req.Context().Done():
		}
	}))
	t.Cleanup(server.Close)
	t.Cleanup(release)
	writeTestCatalog(t, filepath.Join(f.root, "config", "lumencortex", "lumencortex.json"), server.URL+"/v1", "test/a")
	return entered, release
}

func TestDaemonUpdateStopsListedTurn(t *testing.T) {
	f := newDaemonFixture(t)
	entered, _ := f.blockUpdateProvider(t)
	f.reconnectBundled(t, false)
	f.open(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	s, err := f.r.CreateSession(ctx, "stop from the sidebar")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.r.StartAgent(ctx, s.ID, AgentConfig{Policy: "read-only"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	case <-entered:
	}
	if _, err := f.r.OpenWorkspace(ctx, f.folder(t, "foreground")); err != nil {
		t.Fatal(err)
	}
	project := f.r.Project(f.ws)
	defer project.Release()
	// The provider stays blocked: only a successful sidebar stop can finish the drain.
	var requested bool
	err = f.r.DrainForUpdate(ctx, func(active int) {
		if active == 0 || requested {
			return
		}
		if _, err := f.r.CreateSession(ctx, "blocked"); !isHostCode(err, hostapi.CodePreconditionFailed) {
			t.Fatalf("admitted new work while quiescing: %v", err)
		}
		out, err := project.CancelSubtree(ctx, s.ID)
		if err != nil || !containsString(out.Requested, s.ID) {
			t.Fatalf("listed project stop: %+v, %v", out, err)
		}
		requested = true
	})
	if err != nil || !requested {
		t.Fatalf("drain with sidebar stop: requested=%t, %v", requested, err)
	}
}

func TestDaemonUpdateWaitsForTurnAndResumes(t *testing.T) {
	f := newDaemonFixture(t)
	entered, release := f.blockUpdateProvider(t)
	old := f.reconnectBundled(t, false)
	before := f.open(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	s, err := f.r.CreateSession(ctx, "wait for reply")
	if err != nil {
		t.Fatal(err)
	}
	cfg := AgentConfig{Policy: "read-only"}
	if _, err := f.r.StartAgent(ctx, s.ID, cfg); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ctx.Done():
		t.Fatal("turn never reached the test provider")
	case <-entered:
	}
	c := f.control(t)
	if n, err := f.r.UpdateActivity(ctx); err != nil || n != 1 {
		t.Fatalf("active turns = %d, %v", n, err)
	}
	if health, err := c.DaemonHealth(ctx); err != nil || health.State != hostapi.DaemonStateReady {
		t.Fatalf("activity probe changed daemon: %+v, %v", health, err)
	}
	begin := func(ctx context.Context) <-chan error {
		t.Helper()
		done := make(chan error, 1)
		go func() { done <- f.r.DrainForUpdate(ctx, nil) }()
		for {
			if health, err := c.DaemonHealth(ctx); err == nil && health.State == hostapi.DaemonStateQuiescing {
				return done
			}
			select {
			case err := <-done:
				t.Fatalf("drain ended with a turn still running: %v", err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
	first, abort := context.WithCancel(ctx)
	defer abort()
	done := begin(first)
	if _, err := f.r.ContinueAgent(ctx, s.ID, "new input", cfg); !isHostCode(err, hostapi.CodePreconditionFailed) {
		t.Fatalf("continuation not fenced: %v", err)
	}
	if _, err := f.r.DrainDaemon(ctx, hostapi.DrainActionCancelQuiesce, false, "competing-drain"); !isHostCode(err, hostapi.CodePreconditionFailed) {
		t.Fatalf("competing drain not fenced: %v", err)
	}
	abort()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel drain: %v", err)
	}
	if health, err := c.DaemonHealth(ctx); err != nil || health.State != hostapi.DaemonStateReady || health.ServerInstanceID != old {
		t.Fatalf("cancel did not restore the original daemon: %+v, %v", health, err)
	}
	if _, err := f.r.CreateSession(ctx, "admissions resumed"); err != nil {
		t.Fatal(err)
	}
	socket := f.r.daemon.endpoint.SocketPath
	done = begin(ctx)
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.r.daemon.client(ctx); !isHostCode(err, hostapi.CodePreconditionFailed) {
		t.Fatalf("ensure was not fenced after stop: %v", err)
	}
	if _, err := f.r.OpenWorkspace(ctx, f.ws); !isHostCode(err, hostapi.CodePreconditionFailed) {
		t.Fatalf("workspace reopened during installation: %v", err)
	}
	if _, err := os.Lstat(socket); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("daemon socket still present after drain: %v", err)
	}
	f.r.ResumeAfterUpdateFailure()
	state, err := f.r.State(ctx)
	if err != nil || state.Workspace != before.Workspace || state.WorkspaceGeneration <= before.WorkspaceGeneration || f.control(t).Handshake().ServerInstanceID == old {
		t.Fatalf("workspace did not reattach after failed handoff: %+v, %v", state, err)
	}
	for _, row := range state.Sessions {
		if row.ID == s.ID && row.Status == "completed" {
			return
		}
	}
	t.Fatalf("drain lost or interrupted the completed turn: %+v", state.Sessions)
}

func TestDaemonUpdateNeverStopsExternalOrUnverifiedPeer(t *testing.T) {
	f := newDaemonFixture(t)
	ctx := t.Context()
	f.open(t)
	c := f.control(t)
	if err := f.r.DrainForUpdate(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := f.r.CreateSession(ctx, "blocked"); !isHostCode(err, hostapi.CodePreconditionFailed) {
		t.Fatalf("local admission was not fenced for external peer: %v", err)
	}
	if health, err := c.DaemonHealth(ctx); err != nil || health.State != hostapi.DaemonStateReady {
		t.Fatalf("external daemon was changed: %+v, %v", health, err)
	}
	f.r.ResumeAfterUpdateFailure()
	if _, err := f.r.CreateSession(ctx, "resumed"); err != nil {
		t.Fatal(err)
	}
	old := f.reconnectBundled(t, false)
	f.open(t)
	d := f.r.daemon
	if _, err := f.r.DrainDaemon(ctx, hostapi.DrainActionQuiesce, false, "other-owner"); err != nil {
		t.Fatal(err)
	}
	if err := f.r.DrainForUpdate(ctx, nil); !isHostCode(err, hostapi.CodePreconditionFailed) {
		t.Fatalf("took over another drain: %v", err)
	}
	if health, err := f.control(t).DaemonHealth(ctx); err != nil || health.State != hostapi.DaemonStateQuiescing {
		t.Fatalf("resumed another owner's quiesce: %+v, %v", health, err)
	}
	if _, err := f.r.DrainDaemon(ctx, hostapi.DrainActionCancelQuiesce, false, "other-resume"); err != nil {
		t.Fatal(err)
	}
	d.verified = false
	if err := f.r.DrainForUpdate(ctx, nil); !isHostCode(err, hostapi.CodePreconditionFailed) {
		t.Fatalf("retired an unverified peer: %v", err)
	}
	d.verified, d.restartBlocked = true, "unconfirmed"
	if err := f.r.DrainForUpdate(ctx, nil); !isHostCode(err, hostapi.CodeOutcomeUnknown) {
		t.Fatalf("replayed a stop with unknown outcome: %v", err)
	}
	if health, err := f.control(t).DaemonHealth(ctx); err != nil || health.ServerInstanceID != old || health.State != hostapi.DaemonStateReady {
		t.Fatalf("original peer did not survive: %+v, %v", health, err)
	}
}

func TestDaemonSchemaRecoveryReplacesResidentOnlyOnce(t *testing.T) {
	f := newDaemonFixture(t)
	f.open(t)
	ctx := t.Context()
	c := f.control(t)
	ws := f.r.attachment.WorkspaceID
	if err := f.r.Close(); err != nil {
		t.Fatal(err)
	}
	if res, err := c.WorkspaceClose(ctx, hostapi.WorkspaceCloseRequest{Scope: hostapi.Scope{WorkspaceID: ws}}); err != nil || !res.Closed {
		t.Fatalf("prepare closed fixture database: %+v, %v", res, err)
	}
	paths, err := filepath.Glob(filepath.Join(f.root, "user-state", "lumencortex", "workspaces", "*", "lumencortex.db"))
	if err != nil || len(paths) != 1 {
		t.Fatalf("fixture database: %v, %v", paths, err)
	}
	db, err := sql.Open("sqlite3", "file:"+paths[0]+"?mode=rw")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "PRAGMA user_version=999"); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	old := f.reconnectBundled(t, false)
	// A stays open when B really has a future schema, but its original attachment cannot survive.
	before, err := f.r.OpenWorkspace(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var replacement string
	var reattached uint64
	for range 2 {
		if _, err := f.r.OpenWorkspace(ctx, f.ws); !isHostCode(err, hostapi.CodeSchemaTooNew) {
			t.Fatalf("expected the genuine future-schema refusal, got %v", err)
		}
		st, err := f.r.DaemonStatus(ctx)
		blocked := 0
		for _, ws := range st.Workspaces {
			if ws.State == hostapi.WorkspaceStateBlockedSchema && ws.Attachments == 0 {
				blocked++
			}
		}
		if err != nil || st.Health == nil || st.Health.ServerInstanceID == old || replacement != "" && st.Health.ServerInstanceID != replacement || len(st.Workspaces) != 2 || blocked != 1 {
			t.Fatalf("unexpected replacement or opened future database: %+v, %v", st, err)
		}
		state, err := f.r.State(ctx)
		if err != nil || state.Workspace != before.Workspace || state.WorkspaceGeneration <= before.WorkspaceGeneration || reattached != 0 && state.WorkspaceGeneration != reattached {
			t.Fatalf("previous workspace should have one new live attachment: %+v, %v", state, err)
		}
		reattached = state.WorkspaceGeneration
		replacement = st.Health.ServerInstanceID
	}
}
