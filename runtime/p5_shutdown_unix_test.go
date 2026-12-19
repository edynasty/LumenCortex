//go:build darwin || linux

package runtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/debugger/dapfake"
	"github.com/edynasty/LumenCortex/internal/jobs"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/terminal"
	"github.com/edynasty/LumenCortex/pluginapi"
)

func p5HostedWorkspace(t *testing.T) string {
	t.Helper()
	useGlobalConfig(t, lspConfig(fakeLSPServer(t)))
	helperEnv(t, "")
	useGlobalMCP(t, map[string]any{"helper": mcpTestServerConfig(t, "helper", nil)})
	return lspWorkspace(t)
}

func TestP5IdleShutdownHostedProcesses(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	e := openEngineAt(t, p5HostedWorkspace(t))
	if err := e.ReconcilePluginsDesired(ctx, map[string]bool{"omp-import": true}); err != nil {
		t.Fatal(err)
	}
	if !e.ResourceInventory(ctx).SafeToReplace() || !e.CanShutdownIdle(ctx) {
		t.Fatal("mere configuration started a service or blocked an empty inventory")
	}
	pty, err := e.HostTerminalManager("idle")
	if err != nil {
		t.Fatal(err)
	}
	term, err := pty.Start(terminal.StartRequest{Cwd: e.workspace, Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	p5RequireConfirmation(t, ctx, e)
	if live := pty.List(""); len(live) != 1 || live[0].TerminalID != term.TerminalID || live[0].State != terminal.StateRunning {
		t.Fatalf("terminal lost after refusal: %+v", live)
	}
	pty.Close()
	if live, pending := pty.Snapshot(); live != 0 || pending != 0 {
		t.Fatalf("terminal was not reaped: live=%d pending=%d", live, pending)
	}
	lsp, _, err := e.HostLSPService(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	server, err := lsp.Start(ctx, "go")
	if err != nil {
		t.Fatal(err)
	}
	p5RequireConfirmation(t, ctx, e)
	if stopped, err := lsp.Stop(ctx, "go", server.Generation); err != nil || !stopped {
		t.Fatalf("same language server was not available for explicit stop: %v, %v", stopped, err)
	}
	mcp, err := e.HostMCPLive(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	start, err := mcp.BeginStart(ctx, "helper")
	if err != nil {
		t.Fatal(err)
	}
	// Each admitted transition must be finished even when the assertion fails.
	canClose := e.CanShutdownIdle(ctx) || e.ResourceInventory(ctx).SafeToReplace()
	client, err := start()
	if canClose || err != nil || !client.Running || client.PID <= 0 {
		t.Fatalf("starting MCP: idle=%v, running=%v, err=%v", canClose, client.Running, err)
	}
	p5RequireConfirmation(t, ctx, e)
	stop, err := mcp.BeginStop(ctx, "helper", client.InstanceGeneration)
	if err != nil {
		t.Fatal(err)
	}
	canClose = e.CanShutdownIdle(ctx) || e.ResourceInventory(ctx).SafeToReplace()
	if _, err := stop(); err != nil || canClose {
		t.Fatalf("MCP detached but not reaped: idle=%v, err=%v", canClose, err)
	}
	waitProcessGone(t, client.PID, 5*time.Second)
	if !e.ResourceInventory(ctx).SafeToReplace() {
		t.Fatal("stopped processes still block replacement")
	}
	p5RequireIdle(t, ctx, e)
}

func TestP5IdleShutdownReapsOnDemandLSP(t *testing.T) {
	useGlobalConfig(t, lspConfig(fakeLSPServer(t)))
	e := openEngineAt(t, lspWorkspace(t))
	ctx := context.Background()
	if _, err := e.LSPHover(ctx, "", "main.go", 1, 1); err != nil {
		t.Fatal(err)
	}
	servers, err := e.LSPStatus(ctx, "")
	if err != nil || len(servers) != 1 || servers[0].PID <= 0 {
		t.Fatalf("LSP cache: %+v, %v", servers, err)
	}
	if inv := e.ResourceInventory(ctx); inv.SafeToReplace() || inv.LSPServers != 1 || inv.HostLSPActive != 0 {
		t.Fatalf("cache mistaken for an empty inventory or a pinned service: %+v", inv)
	}
	p5RequireIdle(t, ctx, e)
	waitProcessGone(t, servers[0].PID, 5*time.Second)
}

func TestP5IdleShutdownLiveEval(t *testing.T) {
	e, owner := executionTestEngine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	k, err := e.CreateEvalSession(ctx, owner, executionRuntimeID(t, e, "python"))
	if err != nil {
		t.Fatal(err)
	}
	p5RequireConfirmation(t, ctx, e)
	if got, err := e.HostEvalSession(ctx, owner, k.ID); err != nil || !got.Alive() || got.Generation != k.Generation {
		t.Fatalf("idle worker was not retained: state=%q generation=%d err=%v", got.State, got.Generation, err)
	}
	if err := e.EvalClose(ctx, owner, k.ID); err != nil {
		t.Fatal(err)
	}
	p5RequireIdle(t, ctx, e)
}

// Hold a real job admission before its insert, without tying up the single
// SQLite connection needed by the inventory query.
type p5AdmissionStore struct {
	jobs.Store
	entered, release chan struct{}
}

func (s *p5AdmissionStore) InsertJob(ctx context.Context, job session.Job, queued, active int) error {
	close(s.entered)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.release:
		return s.Store.InsertJob(ctx, job, queued, active)
	}
}

// Install the store boundary before starting the supervisor or scheduler.
func p5HoldJobAdmission(t *testing.T, ctx context.Context, e *Engine) func() JobInfo {
	t.Helper()
	if err := e.jobs.Close(); err != nil {
		t.Fatal(err)
	}
	gate := &p5AdmissionStore{Store: e.store, entered: make(chan struct{}), release: make(chan struct{})}
	manager, err := jobs.New(jobs.Options{Store: gate, StateDir: e.repoDir})
	if err != nil {
		t.Fatal(err)
	}
	e.jobs = manager
	if err := manager.Start(ctx); err != nil {
		t.Fatal(err)
	}
	release := sync.OnceFunc(func() { close(gate.release) })
	t.Cleanup(release)
	type admission struct {
		job JobInfo
		err error
	}
	done := make(chan admission, 1)
	go func() {
		job, err := e.SubmitJob(ctx, JobRequest{Command: "exec sleep 60"})
		done <- admission{job, err}
	}()
	select {
	case <-gate.entered:
	case <-ctx.Done():
		t.Fatal("job never entered admission")
	}
	return func() JobInfo {
		t.Helper()
		release()
		select {
		case got := <-done:
			if got.err != nil {
				t.Fatal(got.err)
			}
			return got.job
		case <-ctx.Done():
			t.Fatal(ctx.Err())
			return JobInfo{}
		}
	}
}

func TestP5IdleShutdownJobAdmission(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	e, err := Open(Options{Workspace: t.TempDir(), DeferScheduler: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close() })
	complete := p5HoldJobAdmission(t, ctx, e)
	if inv := p5RequireConfirmation(t, ctx, e); inv.AdmittingJobs != 1 || len(inv.Jobs) != 0 {
		t.Fatalf("admission before insert: %+v", inv)
	}
	job := complete()
	waitJobState(t, e, job.ID, session.JobRunning, 10*time.Second)
	if inv := p5RequireConfirmation(t, ctx, e); inv.AdmittingJobs != 0 || len(inv.Jobs) != 1 || inv.Jobs[0].ID != job.ID {
		t.Fatalf("committed job: %+v", inv)
	}
	if _, err := e.CancelJob(ctx, job.ID); err != nil {
		t.Fatal(err)
	}
	waitJobState(t, e, job.ID, session.JobCancelled, 10*time.Second)
	p5RequireIdle(t, ctx, e)
}

// INVENTORY-01 is one simultaneous sample, not a sum across Engines or times.
func TestP5Inventory01(t *testing.T) {
	root := p5HostedWorkspace(t)
	cfg, err := dapfake.WriteConfig(root, dapfake.Config{StopDelayMS: 5})
	if err != nil {
		t.Fatal(err)
	}
	exe, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	p := &p4ImportProbe{fakeSource: fakeSource{id: "p5-importer", source: "p5-source"},
		entered: make(chan string, 1), release: make(chan struct{}), returned: make(chan struct{}, 1)}
	e, err := Open(Options{Workspace: root, DeferScheduler: true, Plugins: []pluginapi.Plugin{p},
		Debug: &DebugOptions{Sandbox: testSandbox(t), Adapters: []DebugAdapter{{ID: "fake", Command: exe, Args: dapfake.Args(cfg)}}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	dbg := newTestSession(t, e, "debug target").ID
	if err := e.SetDebugGrant(ctx, dbg, DebugGrant{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	snap, err := e.DebugStart(ctx, DebugStartOptions{SessionID: dbg, AdapterID: "fake", Program: filepath.Join(root, "main.go")})
	if err != nil {
		t.Fatal(err)
	}
	p5RequireConfirmation(t, ctx, e)
	control := DebugControl{SessionID: dbg, DebugID: snap.ID, Epoch: snap.Epoch, Action: "configure"}
	if _, _, err := e.DebugControlAndWait(ctx, control, DebugWaitOptions{Timeout: 10 * time.Second}); err != nil {
		t.Fatal(err)
	}
	p5RequireConfirmation(t, ctx, e)
	complete := p5HoldJobAdmission(t, ctx, e)
	pty, err := e.HostTerminalManager("inventory")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pty.Start(terminal.StartRequest{Cwd: e.workspace, Cols: 80, Rows: 24}); err != nil {
		t.Fatal(err)
	}
	lsp, _, err := e.HostLSPService(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lsp.Start(ctx, "go"); err != nil {
		t.Fatal(err)
	}
	server, err := e.MCPStart(ctx, "", "helper")
	if err != nil || !server.Running {
		t.Fatalf("MCP not started: %v", err)
	}
	sup, err := NewRunSupervisor(e)
	if err != nil {
		t.Fatal(err)
	}
	defer sup.Close()
	id := newTestSession(t, e, "paused agent").ID
	provider := &debuggerProvider{}
	_, runID, err := sup.StartRun(ctx, id, AgentOptions{ModelRef: bindRef(e, "a", provider), Interactive: true, Debug: &AgentDebugOptions{PauseOnStart: true}})
	if err != nil {
		t.Fatal(err)
	}
	watch, err := e.WatchAgentDebug(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	pause := p4AgentPaused(t, ctx, watch, runID, "BeforeModelCall")
	release := sync.OnceFunc(func() { close(p.release) })
	defer release()
	done := make(chan error, 1)
	go func() {
		_, err := e.ListImportSessions(ctx, p.source, ImportListOptions{})
		done <- err
	}()
	p4PluginRecv(t, p.entered)
	if err := e.ReconcilePluginsDesired(ctx, map[string]bool{"omp-import": true, p.id: true}); err != nil {
		t.Fatal(err)
	}
	drain := p4CurrentDrain(t, e, p.id)
	inv := e.ResourceInventory(ctx)
	if inv.incomplete || inv.SafeToReplace() || !slices.Equal(inv.ActiveRunSessions, []string{id}) || inv.AdmittingJobs != 1 || inv.ActiveJobs != 0 ||
		inv.LiveTerminals != 1 || inv.ActiveDebugSessions != 1 || inv.PausedDebugSessions != 1 || inv.ActiveAgentDebugSessions != 1 ||
		inv.HostLSPActive != 1 || inv.LSPServers != 1 || inv.MCPServers != 1 || inv.DisablingPlugins != 1 || inv.RunningPlugins != 0 {
		t.Fatalf("incomplete simultaneous inventory: %+v", inv)
	}
	p5RequireConfirmation(t, ctx, e)
	if after, err := e.dapManager.Snapshot(dbg, snap.ID); err != nil || after.State != "stopped" || provider.calls.Load() != 0 || p.stops.Load() != 0 {
		t.Fatalf("probe disrupted active resources: DAP=%s calls=%d stops=%d err=%v", after.State, provider.calls.Load(), p.stops.Load(), err)
	}
	release()
	if err := p4PluginRecv(t, done); !errors.Is(err, ErrPluginStale) {
		t.Fatalf("draining import: %v", err)
	}
	p4PluginRecv(t, drain.done)
	commandDebug(t, e, id, pause, "cancel")
	waitUntilIdle(t, sup, id, 10*time.Second)
	job := complete()
	if _, err := e.CancelJob(ctx, job.ID); err != nil {
		t.Fatal(err)
	}
	if result, err := e.Shutdown(ctx, ShutdownOptions{Confirm: true}); err != nil || result.State != ShutdownClosed {
		t.Fatalf("confirmed close: %+v, %v", result, err)
	}
	if live, pending := pty.Snapshot(); live != 0 || pending != 0 || e.dapManager.ActiveCount() != 0 || e.mcpRegistry.RunningCount() != 0 || p.stops.Load() != 1 {
		t.Fatal("confirmed teardown left resources owned")
	}
	waitProcessGone(t, server.PID, 5*time.Second)
}
