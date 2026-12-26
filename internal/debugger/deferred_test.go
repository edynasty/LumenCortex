package debugger

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
)

func TestDeferredCatalogCancellationAndConcurrentFirstUse(t *testing.T) {
	m := NewDeferred()
	defer m.Close()
	valid := Options{Adapters: []Adapter{{ID: "local", Command: testExecutable(t)}}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		result <- m.Prepare(ctx, func() Options {
			close(started)
			<-ctx.Done()
			return valid
		})
	}()
	<-started
	if got := m.Adapters(); len(got) != 0 {
		t.Fatalf("partially initialized catalog is visible: %+v", got)
	}
	waiter, stop := context.WithCancel(t.Context())
	stop()
	if err := m.Prepare(waiter, func() Options { return valid }); !errors.Is(err, context.Canceled) {
		t.Fatalf("waiting for discovery ignored cancellation: %v", err)
	}
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) || len(m.Adapters()) != 0 {
		t.Fatalf("cancelled catalog published: %v, %+v", err, m.Adapters())
	}
	if err := m.Prepare(t.Context(), func() Options { return Options{Adapters: []Adapter{{ID: "bad", Command: "relative"}}} }); err == nil || len(m.Adapters()) != 0 {
		t.Fatalf("invalid catalog published: %v, %+v", err, m.Adapters())
	}
	var wg sync.WaitGroup
	var prepared atomic.Int32
	for range 6 {
		wg.Go(func() {
			err := m.Prepare(t.Context(), func() Options {
				prepared.Add(1)
				return valid
			})
			if got := m.Adapters(); err != nil || len(got) != 1 || got[0].ID != "local" || !got[0].Available {
				t.Errorf("first trusted use: %v, catalog %+v", err, got)
			}
		})
	}
	wg.Wait()
	if n := prepared.Load(); n != 1 {
		t.Fatalf("%d concurrent discoveries for one workspace", n)
	}
}

func TestDeferredCatalogCloseWinsDiscovery(t *testing.T) {
	m := NewDeferred()
	exe := testExecutable(t)
	err := m.Prepare(t.Context(), func() Options {
		if err := m.Close(); err != nil {
			t.Fatal(err)
		}
		return Options{Adapters: []Adapter{{ID: "local", Command: exe}}}
	})
	if !errors.Is(err, ErrDenied) || len(m.Adapters()) != 0 {
		t.Fatalf("closed manager accepted later discovery: %v", err)
	}
}

func TestDiscoveryPropagatesPromptCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	prober := fakeProber("linux", map[string]string{"dlv": "/probe/dlv"}, nil)
	prober.Run = func(probe context.Context, _ string, _ ...string) ([]byte, error) {
		cancel()
		if !errors.Is(probe.Err(), context.Canceled) {
			t.Fatal("probe outlived the cancelled prompt")
		}
		return nil, probe.Err()
	}
	ProbePresets(ctx, prober)
	if ctx.Err() == nil {
		t.Fatal("discovery skipped the installed adapter")
	}
}
