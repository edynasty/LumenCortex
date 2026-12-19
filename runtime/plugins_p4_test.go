package runtime

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/pluginapi"
)

type p4ImportProbe struct {
	fakeSource
	entered  chan string
	release  chan struct{}
	returned chan struct{}
	stops    atomic.Int32
}

func (p *p4ImportProbe) ListSessions(context.Context, pluginapi.ImportListRequest) ([]pluginapi.ImportSourceSession, error) {
	p.entered <- "list"
	<-p.release
	p.returned <- struct{}{}
	return nil, nil
}

func (p *p4ImportProbe) LoadSession(context.Context, pluginapi.ImportLoadRequest) (*pluginapi.ImportBundle, error) {
	p.entered <- "load"
	<-p.release
	p.returned <- struct{}{}
	return &pluginapi.ImportBundle{}, nil
}

func (p *p4ImportProbe) Stop(context.Context) error {
	p.stops.Add(1)
	return nil
}

func p4ImportFixture(t *testing.T) (*Engine, *p4ImportProbe, func()) {
	t.Helper()
	p := &p4ImportProbe{
		fakeSource: fakeSource{id: "p4-importer", source: "p4-source"},
		entered:    make(chan string, 2), release: make(chan struct{}), returned: make(chan struct{}, 2),
	}
	e := openImportEngineWithPlugins(t, p)
	release := sync.OnceFunc(func() { close(p.release) })
	t.Cleanup(release)
	return e, p, release
}

func p4PluginRecv[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for plugin lifecycle boundary")
		var zero T
		return zero
	}
}

func p4RuntimePlugin(t *testing.T, e *Engine, id string) PluginRuntimeStatus {
	t.Helper()
	_, rows := e.HostPluginsRuntimeStatus()
	for _, row := range rows {
		if row.PluginID == id {
			return row
		}
	}
	t.Fatal("registered plugin missing")
	return PluginRuntimeStatus{}
}

func p4CurrentDrain(t *testing.T, e *Engine, id string) *pluginDrain {
	t.Helper()
	e.plugins.mu.RLock()
	defer e.plugins.mu.RUnlock()
	d := e.plugins.plugins[id].drain
	if d == nil {
		t.Fatal("disable did not start a drain")
	}
	return d
}

func TestP4WP2PluginLifecycleDeclImportDrain(t *testing.T) {
	e, p, release := p4ImportFixture(t)
	ctx := context.Background()
	gen, ok := e.HostImportGeneration(p.source)
	other, okOther := e.HostImportGeneration("omp")
	if !ok || !okOther || gen == 0 || gen == other || gen != p4RuntimePlugin(t, e, p.id).InstanceGeneration {
		t.Fatal("running source generation does not identify its owner")
	}
	if _, ok := e.HostImportGeneration(p.id); ok {
		t.Fatal("plugin ID was accepted as a source")
	}
	done := make(chan error, 2)
	go func() {
		_, err := e.ListImportSessions(ctx, p.source, ImportListOptions{})
		done <- err
	}()
	go func() {
		_, err := e.PreviewImport(ctx, p.source, "", "entry")
		done <- err
	}()
	if first, second := p4PluginRecv(t, p.entered), p4PluginRecv(t, p.entered); first == second {
		t.Fatal("expected both API1 list and load callbacks")
	}
	if got := p4RuntimePlugin(t, e, p.id); got.State != PluginRunning || got.LeasedHandles != 2 {
		t.Fatalf("in-flight API1 status = %+v", got)
	}
	if err := e.ReconcilePluginsDesired(ctx, map[string]bool{p.id: true}); err != nil {
		t.Fatal(err)
	}
	drain := p4CurrentDrain(t, e, p.id)
	got := p4RuntimePlugin(t, e, p.id)
	if got.Enabled || got.State != PluginDraining || !got.Pending || got.LeasedHandles != 2 || got.InstanceGeneration <= gen || p.stops.Load() != 0 {
		t.Fatalf("withdrawal = %+v, stops=%d", got, p.stops.Load())
	}
	if _, ok := e.HostImportGeneration(p.source); ok {
		t.Fatal("withdrawn source retained its handle")
	}
	if _, err := e.ListImportSessions(ctx, p.source, ImportListOptions{}); !errors.Is(err, ErrImportSourceNotFound) {
		t.Fatalf("new list while draining = %v", err)
	}
	if err := e.plugins.callBounded(ctx, p.id, "list_sessions", func(context.Context) error {
		t.Error("cached source entered a draining plugin")
		return nil
	}); !errors.Is(err, ErrPluginStale) {
		t.Fatalf("cached source while draining = %v", err)
	}
	release()
	for range 2 {
		if err := p4PluginRecv(t, done); !errors.Is(err, ErrPluginStale) {
			t.Fatalf("withdrawn source produced a result: %v", err)
		}
	}
	p4PluginRecv(t, drain.done)
	end := p4RuntimePlugin(t, e, p.id)
	if drain.err != nil || end.State != PluginDisabled || end.LeasedHandles != 0 || end.Pending || p.stops.Load() != 1 {
		t.Fatalf("drain end = %+v, stops=%d, err=%v", end, p.stops.Load(), drain.err)
	}
	if err := e.ReconcilePluginsDesired(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if current, ok := e.HostImportGeneration(p.source); !ok || current <= got.InstanceGeneration {
		t.Fatal("re-enable reused a withdrawn instance")
	}
	if current, ok := e.HostImportGeneration("omp"); !ok || current != other {
		t.Fatal("unrelated API1 source changed generation")
	}
}

func TestP4WP2PluginLifecycleDeclTimeout(t *testing.T) {
	for _, stage := range []string{"call", "drain"} {
		t.Run(stage, func(t *testing.T) {
			e, p, release := p4ImportFixture(t)
			setTimeout := func() {
				e.plugins.mu.Lock()
				e.plugins.lifecycleTimeout = 200 * time.Millisecond
				e.plugins.mu.Unlock()
			}
			if stage == "call" {
				setTimeout()
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				_, err := e.ListImportSessions(ctx, p.source, ImportListOptions{})
				done <- err
			}()
			p4PluginRecv(t, p.entered)
			if stage == "drain" {
				// End the caller, but deliberately leave the worker in plugin code.
				cancel()
				if err := p4PluginRecv(t, done); !errors.Is(err, context.Canceled) {
					t.Fatalf("canceled call = %v", err)
				}
				setTimeout()
				if err := e.ReconcilePluginsDesired(context.Background(), map[string]bool{p.id: true}); err != nil {
					t.Fatal(err)
				}
				d := p4CurrentDrain(t, e, p.id)
				p4PluginRecv(t, d.done)
				if !errors.Is(d.err, context.DeadlineExceeded) {
					t.Fatalf("drain deadline = %v", d.err)
				}
			} else if err := p4PluginRecv(t, done); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("call deadline = %v", err)
			}
			got := p4RuntimePlugin(t, e, p.id)
			if got.State != PluginFailed || got.Failures != 1 || got.LeasedHandles != 0 || !got.Pending || p.stops.Load() != 0 {
				t.Fatalf("timeout status = %+v, stops=%d", got, p.stops.Load())
			}
			if _, ok := e.HostImportGeneration(p.source); ok {
				t.Fatal("failed source still offered")
			}
			if err := e.ReconcilePluginsDesired(context.Background(), nil); !errors.Is(err, ErrPluginBusy) {
				t.Fatalf("uncooperative worker was allowed to race a restart: %v", err)
			}
			release()
			p4PluginRecv(t, p.returned)
			if got := p4RuntimePlugin(t, e, p.id); got.State != PluginFailed || got.LeasedHandles != 0 {
				t.Fatalf("late return changed timeout result: %+v", got)
			}
		})
	}
}
