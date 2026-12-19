package runtime

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/evalapi"
	"github.com/edynasty/LumenCortex/evalruntime"
	"github.com/edynasty/LumenCortex/internal/ipynb"
)

func TestP4WP3InventoryReplacementPolicy(t *testing.T) {
	if !(HostResourceInventory{}).SafeToReplace() {
		t.Fatal("empty inventory must be replaceable")
	}
	for _, tc := range []struct {
		inv     HostResourceInventory
		confirm bool
	}{
		{HostResourceInventory{ActiveRunSessions: []string{"active"}}, true},
		{HostResourceInventory{ActiveJobs: 1}, true},
		{HostResourceInventory{AdmittingJobs: 1}, true},
		{HostResourceInventory{LiveTerminals: 1}, true},
		{HostResourceInventory{PendingTerminals: 1}, true},
		{HostResourceInventory{HostLSPActive: 1}, true},
		{HostResourceInventory{LSPServers: 1}, false},
		{HostResourceInventory{MCPServers: 1}, false},
		{HostResourceInventory{RunningPlugins: 1}, false},
		{HostResourceInventory{DisablingPlugins: 1}, false},
		{HostResourceInventory{ActiveDebugSessions: 1}, false},
		{HostResourceInventory{PausedDebugSessions: 1}, false},
		{HostResourceInventory{ActiveAgentDebugSessions: 1}, false},
		{HostResourceInventory{ActiveEvalKernels: 1}, false},
		{HostResourceInventory{ActiveNotebookRuns: 1}, false},
	} {
		if tc.inv.SafeToReplace() || tc.inv.HasActiveExecutionWork() != tc.confirm {
			t.Errorf("replacement or previous confirmation policy violated: %+v", tc.inv)
		}
	}
}

func TestP4WP3InventoryPluginDrain(t *testing.T) {
	e, p, release := p4ImportFixture(t)
	ctx := context.Background()
	if err := e.ReconcilePluginsDesired(ctx, map[string]bool{"omp-import": true}); err != nil {
		t.Fatal(err)
	}
	if got := e.ResourceInventory(ctx); got.RunningPlugins != 1 || got.DisablingPlugins != 0 || got.SafeToReplace() || got.HasActiveExecutionWork() {
		t.Fatalf("one enabled plugin: %+v", got)
	}
	done := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := e.ListImportSessions(ctx, p.source, ImportListOptions{})
			done <- err
		}()
	}
	for range 2 {
		p4PluginRecv(t, p.entered)
	}
	if err := e.ReconcilePluginsDesired(ctx, map[string]bool{"omp-import": true, p.id: true}); err != nil {
		t.Fatal(err)
	}
	drain := p4CurrentDrain(t, e, p.id)
	if got := e.ResourceInventory(ctx); got.RunningPlugins != 0 || got.DisablingPlugins != 1 || got.SafeToReplace() || got.HasActiveExecutionWork() {
		t.Fatalf("two leases draining on one instance: %+v", got)
	}
	if p.stops.Load() != 0 || p4RuntimePlugin(t, e, p.id).LeasedHandles != 2 {
		t.Fatal("inventory interfered with the leased instance")
	}
	release()
	for range 2 {
		if err := p4PluginRecv(t, done); !errors.Is(err, ErrPluginStale) {
			t.Fatalf("withdrawn call: %v", err)
		}
	}
	p4PluginRecv(t, drain.done)
	if got := e.ResourceInventory(ctx); !got.SafeToReplace() || got.DisablingPlugins != 0 || got.ActiveRunSessions == nil || p.stops.Load() != 1 {
		t.Fatalf("drained engine: %+v", got)
	}
	if e.evalManager != nil || e.terminals != nil || len(e.lspManagers) != 0 {
		t.Fatal("read-only inventory initialized optional services")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if got := e.ResourceInventory(cancelled); got.SafeToReplace() {
		t.Fatalf("failed job read treated as quiescence: %+v", got)
	}
}

func TestP4WP3InventoryAgentDebug(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	e := openTestEngine(t)
	sup, err := NewRunSupervisor(e)
	if err != nil {
		t.Fatal(err)
	}
	defer sup.Close()
	entered := make(chan struct{})
	id := newParentSession(t, e, &multiBlockingProvider{started: entered})
	_, runID, err := sup.StartRun(ctx, id, AgentOptions{Interactive: true, Debug: &AgentDebugOptions{PauseOnStart: true}})
	if err != nil {
		t.Fatal(err)
	}
	watch, err := e.WatchAgentDebug(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	s := p4AgentPaused(t, ctx, watch, runID, "BeforeModelCall")
	checkLive := func() {
		t.Helper()
		if got := e.ResourceInventory(ctx); got.ActiveAgentDebugSessions != 1 || !slices.Equal(got.ActiveRunSessions, []string{id}) || got.SafeToReplace() || !got.HasActiveExecutionWork() {
			t.Fatalf("agent debug and run must both be visible: %+v", got)
		}
	}
	checkLive()
	commandDebug(t, e, id, s, "continue")
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	checkLive()
	running, err := e.AgentDebugSnapshot(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	commandDebug(t, e, id, running, "cancel")
	waitUntilIdle(t, sup, id, 10*time.Second)
	if got := e.ResourceInventory(ctx); got.ActiveAgentDebugSessions != 0 || len(got.ActiveRunSessions) != 0 {
		t.Fatalf("finished agent: %+v", got)
	}
}

func TestP4WP3InventoryNotebookRun(t *testing.T) {
	e, id, _, exec, h := executionNotebookHostForTest(t)
	other := openTestEngine(t)
	ctx := context.Background()
	nb, err := h.create(ctx, id, "Inventory", "python")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.addCell(ctx, id, nb.ID, ipynb.Cell{ID: "cell", CellType: ipynb.CellCode, Source: "slow"}, 0, nb.Version); err != nil {
		t.Fatal(err)
	}
	exec.block = make(chan struct{})
	release := sync.OnceFunc(func() { close(exec.block) })
	defer release()
	done := make(chan error, 1)
	go func() {
		_, err := h.run(ctx, id, nb.ID, "cell", false)
		done <- err
	}()
	waitUntil(t, "the cell to enter its executor", func() bool {
		exec.mu.Lock()
		defer exec.mu.Unlock()
		return len(exec.executed) == 1
	})
	if got := e.ResourceInventory(ctx); got.ActiveNotebookRuns != 1 || got.SafeToReplace() || got.ActiveEvalKernels != 0 {
		t.Fatalf("running cell: %+v", got)
	}
	if got := other.ResourceInventory(ctx); got.ActiveNotebookRuns != 0 {
		t.Fatalf("unrelated engine saw a run: %+v", got)
	}
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := e.ResourceInventory(ctx); got.ActiveNotebookRuns != 0 {
		t.Fatalf("finished notebook: %+v", got)
	}
}

// Like the broker, this host only lists kernels visible to a named owner.
// Unexpected calls such as Discover, Create or Health fail the test.
type p4InventoryRemote struct {
	evalruntime.Host
	kernels []evalapi.Session
	err     error
}

func (h *p4InventoryRemote) Sessions(_ context.Context, owner string) ([]evalapi.Session, error) {
	if owner == "" {
		return nil, errors.New("owner is required")
	}
	return h.kernels, h.err
}

func TestP4WP3InventoryBrokerListings(t *testing.T) {
	e := openTestEngine(t)
	ctx := context.Background()
	first, second := newTestSession(t, e, "owner"), newTestSession(t, e, "observer")
	if err := e.ReconcilePluginsDesired(ctx, map[string]bool{"omp-import": true}); err != nil {
		t.Fatal(err)
	}
	remote := &p4InventoryRemote{kernels: []evalapi.Session{
		{OwnerID: first.ID, ID: "shared", State: evalapi.StateIdle},
		{OwnerID: second.ID, ID: "executing", State: evalapi.StateBusy},
		{OwnerID: second.ID, ID: "closed", State: evalapi.StateStopped},
		{OwnerID: first.ID, ID: "lost", State: evalapi.StateFailed},
	}}
	e.evalMu.Lock()
	e.evalManager = remote
	e.evalMu.Unlock()
	defer func() { e.evalMu.Lock(); e.evalManager = nil; e.evalMu.Unlock() }()
	if got := e.ResourceInventory(ctx); got.ActiveEvalKernels != 2 || got.SafeToReplace() || got.HasActiveExecutionWork() {
		t.Fatalf("idle and busy kernels must each count once: %+v", got)
	}
	remote.kernels = nil
	if got := e.ResourceInventory(ctx); !got.SafeToReplace() {
		t.Fatalf("empty broker: %+v", got)
	}
	remote.err = context.DeadlineExceeded
	if got := e.ResourceInventory(ctx); got.SafeToReplace() {
		t.Fatalf("unavailable broker treated as empty: %+v", got)
	}
}

func TestP4WP3InventoryManagedMCP(t *testing.T) {
	helperEnv(t, "")
	useGlobalMCP(t, map[string]any{"helper": mcpTestServerConfig(t, "helper", nil)})
	e := openTestEngine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if got := e.ResourceInventory(ctx); got.MCPServers != 0 {
		t.Fatalf("configuration is not a running instance: %+v", got)
	}
	svc, err := e.HostMCPLive(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	start, err := svc.BeginStart(ctx, "helper")
	if err != nil {
		t.Fatal(err)
	}
	running, err := start()
	if err != nil || !running.Running {
		t.Fatalf("start: %+v, %v", running, err)
	}
	// The default checkout's status list cannot see this second instance.
	checkout := t.TempDir()
	start, err = e.mcpRegistry.BeginLiveStart(ctx, "helper", checkout)
	if err != nil {
		t.Fatal(err)
	}
	second, err := start()
	if err != nil || !second.Running {
		t.Fatalf("second start: %+v, %v", second, err)
	}
	if got := e.ResourceInventory(ctx); got.MCPServers != 2 || got.HasActiveExecutionWork() || got.SafeToReplace() {
		t.Fatalf("two managed clients: %+v", got)
	}
	stop, err := svc.BeginStop(ctx, "helper", running.InstanceGeneration)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = stop(); err != nil {
		t.Fatal(err)
	}
	if got := e.ResourceInventory(ctx); got.MCPServers != 1 {
		t.Fatalf("non-default checkout: %+v", got)
	}
	stop, err = e.mcpRegistry.BeginLiveStop(ctx, "helper", checkout, second.InstanceGeneration)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = stop(); err != nil {
		t.Fatal(err)
	}
	if got := e.ResourceInventory(ctx); got.MCPServers != 0 {
		t.Fatalf("after stop: %+v", got)
	}
}
