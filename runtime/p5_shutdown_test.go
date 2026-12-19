package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/evalapi"
	"github.com/edynasty/LumenCortex/evalruntime"
	"github.com/edynasty/LumenCortex/internal/ipynb"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/pluginapi"
)

// Exercise the observation and both irreversible entry points on the same
// owner. A refusal must leave the Engine usable, not just return a label.
func p5RequireConfirmation(t *testing.T, ctx context.Context, e *Engine) ShutdownInventory {
	t.Helper()
	if e.CanShutdownIdle(ctx) || e.ResourceInventory(ctx).SafeToReplace() {
		t.Fatal("owned work was reported idle or replaceable")
	}
	idle, err := e.ShutdownIdle(ctx)
	if err != nil || idle.State != ShutdownConfirmationRequired {
		t.Fatalf("idle eviction: %+v, %v", idle, err)
	}
	explicit, err := e.Shutdown(ctx, ShutdownOptions{})
	if err != nil || explicit.State != ShutdownConfirmationRequired {
		t.Fatalf("unconfirmed shutdown: %+v, %v", explicit, err)
	}
	if _, err := e.ListSessions(ctx, 1, 0); err != nil {
		t.Fatalf("inventory refusal detached the store: %v", err)
	}
	return explicit.Inventory
}

func p5RequireIdle(t *testing.T, ctx context.Context, e *Engine) {
	t.Helper()
	if !e.CanShutdownIdle(ctx) {
		t.Fatalf("idle barrier did not clear: %+v", e.ResourceInventory(ctx))
	}
	if result, err := e.ShutdownIdle(ctx); err != nil || result.State != ShutdownClosed {
		t.Fatalf("idle shutdown: %+v, %v", result, err)
	}
	if e.CanShutdownIdle(ctx) {
		t.Fatal("a closed Engine may be joined but is not an idle candidate")
	}
}

// These partial observations must be conservative even when an associated
// count is unavailable (for example a paused target without a total).
func TestP5IdleShutdownPartialInventory(t *testing.T) {
	for _, inv := range []HostResourceInventory{
		{PendingTerminals: 1}, {PausedDebugSessions: 1}, {ActiveAgentDebugSessions: 1},
		{ActiveNotebookRuns: 1}, {incomplete: true},
	} {
		if inv.canShutdownIdle() || inv.SafeToReplace() {
			t.Errorf("partial inventory authorized shutdown: %+v", inv)
		}
	}
}

func TestP5IdleShutdownBuiltinLease(t *testing.T) {
	e := openTestEngine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if got := e.ResourceInventory(ctx); got.SafeToReplace() || got.RunningPlugins != 1 || !e.CanShutdownIdle(ctx) {
		t.Fatalf("the passive importer must prevent replacement, not idle close: %+v", got)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	defer resume()
	done := make(chan error, 1)
	go func() {
		done <- e.plugins.callBounded(ctx, "omp-import", "list_sessions", func(ctx context.Context) error {
			close(entered)
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	p4PluginRecv(t, entered)
	p5RequireConfirmation(t, ctx, e)
	resume()
	if err := p4PluginRecv(t, done); err != nil {
		t.Fatalf("inventory disrupted the leased importer: %v", err)
	}
	p5RequireIdle(t, ctx, e)
}

func TestP5IdleShutdownPluginOwnership(t *testing.T) {
	for _, name := range []string{"draining", "failed_with_worker", "confirmed_with_failed_worker"} {
		t.Run(name, func(t *testing.T) {
			failure := name != "draining"
			e, p, release := p4ImportFixture(t)
			ctx := context.Background()
			disabled := map[string]bool{"omp-import": true}
			if err := e.ReconcilePluginsDesired(ctx, disabled); err != nil {
				t.Fatal(err)
			}
			p5RequireConfirmation(t, ctx, e) // A host-supplied plugin is not a passive built-in.
			callCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			done := make(chan error, 1)
			go func() {
				_, err := e.ListImportSessions(callCtx, p.source, ImportListOptions{})
				done <- err
			}()
			p4PluginRecv(t, p.entered)
			if failure {
				// Lose the caller's lease, but keep the uncooperative worker in
				// plugin code through a real drain timeout.
				cancel()
				if err := p4PluginRecv(t, done); !errors.Is(err, context.Canceled) {
					t.Fatalf("canceled list: %v", err)
				}
				e.plugins.mu.Lock()
				e.plugins.lifecycleTimeout = 100 * time.Millisecond
				e.plugins.mu.Unlock()
			}
			disabled[p.id] = true
			if err := e.ReconcilePluginsDesired(ctx, disabled); err != nil {
				t.Fatal(err)
			}
			if failure {
				waitUntil(t, "failed plugin with a worker but no drain or lease", func() bool {
					e.plugins.mu.RLock()
					defer e.plugins.mu.RUnlock()
					entry := e.plugins.plugins[p.id]
					return entry.state == PluginFailed && entry.drain == nil && entry.leasedHandles == 0 && entry.workers == 1
				})
			}
			if got := e.ResourceInventory(ctx); got.RunningPlugins != 0 || got.DisablingPlugins != 1 {
				t.Fatalf("withdrawn worker: %+v", got)
			}
			p5RequireConfirmation(t, ctx, e)
			if p.stops.Load() != 0 {
				t.Fatal("shutdown stopped an occupied plugin")
			}
			if name == "confirmed_with_failed_worker" {
				result, err := e.Shutdown(ctx, ShutdownOptions{Confirm: true})
				if result.State != ShutdownUnconfirmed || !errors.Is(err, ErrPluginBusy) {
					t.Fatalf("confirmed stop certified a live worker: %+v, %v", result, err)
				}
				release()
				p4PluginRecv(t, p.returned)
				if joined, err := e.ShutdownIdle(ctx); joined.State != ShutdownUnconfirmed || !errors.Is(err, ErrPluginBusy) {
					t.Fatalf("later join replaced the original cleanup result: %+v, %v", joined, err)
				}
				return
			}
			release()
			p4PluginRecv(t, p.returned)
			if !failure {
				if err := p4PluginRecv(t, done); !errors.Is(err, ErrPluginStale) {
					t.Fatalf("withdrawn result: %v", err)
				}
			}
			waitUntil(t, "plugin ownership to end", func() bool { return e.ResourceInventory(ctx).SafeToReplace() })
			p5RequireIdle(t, ctx, e)
		})
	}
}

func TestP5IdleShutdownCancelledImportHook(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	defer resume()
	p := &pluginProbe{manifest: probeManifest("p5-hook", pluginapi.CapabilityBeforeSessionImport), start: func(_ context.Context, host pluginapi.Host) error {
		return host.RegisterBeforeSessionImportHook(pluginapi.BeforeSessionImportHook{
			Policy: pluginapi.HookFailClosed, Timeout: pluginapi.MaxHookTimeout,
			Handle: func(context.Context, pluginapi.BeforeSessionImportRequest) error {
				close(entered)
				<-release
				return nil
			},
		})
	}}
	e := openImportEngineWithPlugins(t, p)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := e.ImportSession(ctx, "omp", "", "")
		done <- err
	}()
	p4PluginRecv(t, entered)
	cancel()
	if err := p4PluginRecv(t, done); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := e.ReconcilePluginsDesired(context.Background(), map[string]bool{"p5-hook": true}); err != nil {
		t.Fatal(err)
	}
	if inv := e.ResourceInventory(context.Background()); inv.DisablingPlugins != 1 {
		t.Fatalf("canceled hook disappeared before its worker returned: %+v", inv)
	}
	drain := p4CurrentDrain(t, e, "p5-hook")
	p5RequireConfirmation(t, context.Background(), e)
	resume()
	p4PluginRecv(t, drain.done)
	p5RequireIdle(t, context.Background(), e)
}

func TestP5IdleShutdownNotebook(t *testing.T) {
	e, owner, _, executor, h := executionNotebookHostForTest(t)
	ctx := context.Background()
	nb, err := h.create(ctx, owner, "shutdown", "python")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.addCell(ctx, owner, nb.ID, ipynb.Cell{ID: "cell", CellType: ipynb.CellCode, Source: "42"}, 0, nb.Version); err != nil {
		t.Fatal(err)
	}
	executor.block = make(chan struct{})
	release := sync.OnceFunc(func() { close(executor.block) })
	defer release()
	done := make(chan error, 1)
	go func() {
		_, err := h.run(ctx, owner, nb.ID, "cell", false)
		done <- err
	}()
	waitUntil(t, "cell execution", func() bool {
		executor.mu.Lock()
		defer executor.mu.Unlock()
		return len(executor.executed) == 1
	})
	if got := e.ResourceInventory(ctx); got.ActiveNotebookRuns != 1 || got.ActiveEvalKernels != 0 || len(got.ActiveRunSessions) != 0 {
		t.Fatalf("notebook must be visible independently of Eval and Run: %+v", got)
	}
	p5RequireConfirmation(t, ctx, e)
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	stored, err := e.ExecutionNotebook(ctx, owner, nb.ID)
	if err != nil || cellText(t, stored, "cell") != "ran 42" {
		t.Fatalf("cell result did not settle after refused shutdown: %v", err)
	}
	p5RequireIdle(t, ctx, e)
}

func TestP5IdleShutdownAgentDebug(t *testing.T) {
	e := openTestEngine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	sup, err := NewRunSupervisor(e)
	if err != nil {
		t.Fatal(err)
	}
	defer sup.Close()
	p := &debuggerProvider{}
	id := newParentSession(t, e, p)
	_, runID, err := sup.StartRun(ctx, id, AgentOptions{Interactive: true, Debug: &AgentDebugOptions{PauseOnStart: true}})
	if err != nil {
		t.Fatal(err)
	}
	watch, err := e.WatchAgentDebug(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	paused := p4AgentPaused(t, ctx, watch, runID, "BeforeModelCall")
	if inv := p5RequireConfirmation(t, ctx, e); !slices.Equal(inv.SessionIDs, []string{id}) {
		t.Fatalf("paused run missing from receipt: %+v", inv)
	}
	observed, err := e.AgentDebugSnapshot(ctx, id)
	if err != nil || observed.State != "paused" || observed.Revision != paused.Revision || p.calls.Load() != 0 || e.ResourceInventory(ctx).ActiveAgentDebugSessions != 1 {
		t.Fatalf("probe altered the pause: state=%q revision=%d calls=%d err=%v", observed.State, observed.Revision, p.calls.Load(), err)
	}
	commandDebug(t, e, id, paused, "cancel")
	waitUntilIdle(t, sup, id, 10*time.Second)
	p5RequireIdle(t, ctx, e)
}

func TestP5IdleShutdownPrivacyAndEffects(t *testing.T) {
	e := openTestEngine(t)
	ctx := context.Background()
	if err := e.ReconcilePluginsDesired(ctx, map[string]bool{"omp-import": true}); err != nil {
		t.Fatal(err)
	}
	owner := newTestSession(t, e, "pending cleanup")
	release, ok := e.beginWorkspaceEffect()
	if !ok {
		t.Fatal("workspace effect refused on an open Engine")
	}
	p5RequireConfirmation(t, ctx, e)
	if _, _, err := e.store.BeginPrivacyDeletion(ctx, []string{owner.ID}); err != nil {
		t.Fatal(err)
	}
	release()
	if e.CanShutdownIdle(ctx) || e.ResourceInventory(ctx).SafeToReplace() {
		t.Fatal("a pending durable cleanup looked idle after its caller left")
	}
	if result, err := e.Shutdown(ctx, ShutdownOptions{}); err == nil || result.State != "" {
		t.Fatalf("pending cleanup: %+v, %v", result, err)
	}
	if pending, err := e.store.PendingPrivacyDeletions(ctx); err != nil || len(pending) != 1 {
		t.Fatalf("pending deletion was lost: %v, %v", pending, err)
	}
	if _, err := e.DeleteSession(ctx, owner.ID, WorktreeCleanup{}); err != nil {
		t.Fatal(err)
	}
	if !e.ResourceInventory(ctx).SafeToReplace() {
		t.Fatal("settled cleanup still prevents replacement")
	}
	p5RequireIdle(t, ctx, e)
}

// Only inventory and disposal are supported. A premature disposal is
// observable even if the caller misreports the outcome.
type p5InventoryBroker struct {
	evalruntime.Host
	list     func(context.Context, string) ([]evalapi.Session, error)
	disposed chan struct{}
}

func (b *p5InventoryBroker) Sessions(ctx context.Context, owner string) ([]evalapi.Session, error) {
	return b.list(ctx, owner)
}

func (b *p5InventoryBroker) Dispose(context.Context) error {
	close(b.disposed)
	return nil
}

func p5InstallBroker(t *testing.T, e *Engine, list func(context.Context, string) ([]evalapi.Session, error)) *p5InventoryBroker {
	t.Helper()
	if err := e.ReconcilePluginsDesired(context.Background(), map[string]bool{"omp-import": true}); err != nil {
		t.Fatal(err)
	}
	b := &p5InventoryBroker{list: list, disposed: make(chan struct{})}
	e.evalMu.Lock()
	e.evalManager = b
	e.evalMu.Unlock()
	return b
}

func TestP5IdleShutdownUnknownInventory(t *testing.T) {
	ctx := context.Background()
	e := openTestEngine(t)
	id := newTestSession(t, e, "broker owner").ID
	var state string
	b := p5InstallBroker(t, e, func(context.Context, string) ([]evalapi.Session, error) {
		if state == "" {
			return nil, context.DeadlineExceeded
		}
		return []evalapi.Session{{OwnerID: id, ID: "kernel", State: state}}, nil
	})
	for _, observed := range []string{"", "unrecognized"} {
		state = observed
		if e.CanShutdownIdle(ctx) || e.ResourceInventory(ctx).SafeToReplace() {
			t.Fatalf("unknown broker inventory reported empty: %q", state)
		}
		if result, err := e.ShutdownIdle(ctx); err == nil || result.State != "" {
			t.Fatalf("unknown inventory: %+v, %v", result, err)
		}
		if result, err := e.Shutdown(ctx, ShutdownOptions{}); err == nil || result.State != "" {
			t.Fatalf("explicit close with unknown inventory: %+v, %v", result, err)
		}
	}
	state = evalapi.StateIdle
	p5RequireConfirmation(t, ctx, e)
	select {
	case <-b.disposed:
		t.Fatal("an unconfirmed probe disposed the broker")
	default:
	}
	state = "" // Confirmation still joins the normal teardown without a broker read.
	if result, err := e.Shutdown(ctx, ShutdownOptions{Confirm: true}); err != nil || result.State != ShutdownClosed {
		t.Fatalf("confirmed shutdown: %+v, %v", result, err)
	}
	select {
	case <-b.disposed:
	default:
		t.Fatal("confirmed shutdown returned before broker disposal")
	}
}

func TestP5IdleShutdownRevalidatesEvalExit(t *testing.T) {
	for _, action := range []string{"inventory", "probe", "shutdown"} {
		t.Run(action, func(t *testing.T) {
			e := openTestEngine(t)
			ctx := context.Background()
			id := newTestSession(t, e, "remote execution").ID
			// The first listing finishes with an old result. In between, an
			// Eval request both enters and exits, leaving its kernel behind.
			listed := false
			p5InstallBroker(t, e, func(ctx context.Context, owner string) ([]evalapi.Session, error) {
				if !listed {
					listed = true
					_, finish, err := e.trackEval(ctx, id)
					if err != nil {
						return nil, err
					}
					finish()
					return nil, nil
				}
				return []evalapi.Session{{ID: "new", OwnerID: owner, State: evalapi.StateReady}}, nil
			})
			switch action {
			case "inventory":
				if e.ResourceInventory(ctx).SafeToReplace() {
					t.Fatal("a stale observation authorized replacement")
				}
			case "probe":
				if e.CanShutdownIdle(ctx) {
					t.Fatal("a stale observation authorized idle shutdown")
				}
			case "shutdown":
				if result, err := e.ShutdownIdle(ctx); err != nil || result.State != ShutdownConfirmationRequired {
					t.Fatalf("new kernel missed at the irreversible point: %+v, %v", result, err)
				}
			}
			if inv := e.ResourceInventory(ctx); inv.ActiveEvalKernels != 1 || len(inv.ActiveRunSessions) != 0 {
				t.Fatalf("kernel not retained after the transient request: %+v", inv)
			}
		})
	}
}

func TestP5IdleShutdownMissingJobs(t *testing.T) {
	e, err := Open(Options{Workspace: t.TempDir(), DeferScheduler: true})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	ctx := context.Background()
	if err := e.ReconcilePluginsDesired(ctx, map[string]bool{"omp-import": true}); err != nil {
		t.Fatal(err)
	}
	manager := e.jobs
	e.jobs = nil
	defer func() { e.jobs = manager }()
	if e.CanShutdownIdle(ctx) || e.ResourceInventory(ctx).SafeToReplace() {
		t.Fatal("unavailable job manager was taken for an empty queue")
	}
	if result, err := e.ShutdownIdle(ctx); !errors.Is(err, ErrJobsUnavailable) || result.State != "" {
		t.Fatalf("missing inventory: %+v, %v", result, err)
	}
}

func TestP5IdleShutdownCancelled(t *testing.T) {
	e := openTestEngine(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if e.CanShutdownIdle(ctx) || e.ResourceInventory(ctx).SafeToReplace() {
		t.Fatal("canceled inspection reported idle")
	}
	if result, err := e.ShutdownIdle(ctx); !errors.Is(err, context.Canceled) || result.State != "" {
		t.Fatalf("canceled eviction: %+v, %v", result, err)
	}
	newTestSession(t, e, "cancel during inventory")
	checking, stop := context.WithCancel(context.Background())
	defer stop()
	p5InstallBroker(t, e, func(context.Context, string) ([]evalapi.Session, error) {
		stop()
		return nil, nil
	})
	if e.CanShutdownIdle(checking) || checking.Err() == nil {
		t.Fatal("probe allowed teardown after its caller canceled")
	}
	p5RequireIdle(t, context.Background(), e)
}

func TestP5SchedulerQuiesce(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	e, err := Open(Options{Workspace: t.TempDir(), RepoDir: t.TempDir(), DeferScheduler: true})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	sup, err := NewRunSupervisor(e)
	if err != nil {
		t.Fatal(err)
	}
	defer sup.Close()
	entered := make(chan struct{})
	id := newParentSession(t, e, &multiBlockingProvider{started: entered})
	at := time.Now().UTC().Add(-5 * time.Minute)
	row := session.ScheduledTask{ID: "sched_p5", Name: "quiescence", Kind: session.ScheduleKindAgent, SessionID: id,
		Payload: json.RawMessage(`{"prompt":"check", "policy":"read-only"}`), TriggerKind: session.ScheduleOnce,
		Enabled: true, MissedPolicy: session.ScheduleRunOnce, RunAt: &at, NextRunAt: &at}
	if err := e.store.CreateSchedule(ctx, row); err != nil {
		t.Fatal(err)
	}
	e.SetSchedulerQuiescing(true)
	if err := e.StartScheduler(ctx); err != nil {
		t.Fatal(err)
	}
	if got, err := e.Schedule(ctx, row.ID); err != nil || got.FireCount != 0 || got.LastRef != "" || got.NextRunAt == nil || !got.NextRunAt.Equal(at) {
		t.Fatalf("quiescent scheduler claimed or consumed an occurrence: %+v, %v", got, err)
	}
	if !e.CanShutdownIdle(ctx) {
		t.Fatal("a future, unclaimed occurrence is not an active execution")
	}
	e.SetSchedulerQuiescing(false)
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("reopened gate did not dispatch the due Run")
	}
	e.SetSchedulerQuiescing(true)
	p5RequireConfirmation(t, ctx, e)
	waitUntil(t, "the admitted occurrence to settle while quiescing", func() bool {
		got, err := e.Schedule(ctx, row.ID)
		return err == nil && got.FireCount == 1 && got.LastStatus == session.ScheduleStatusFired && got.LastRef != ""
	})
	if !sup.Active(id) || !sup.Cancel(id) {
		t.Fatal("quiescence stopped the pre-admitted Run")
	}
	waitUntilIdle(t, sup, id, 10*time.Second)
	p5RequireIdle(t, ctx, e)
}
