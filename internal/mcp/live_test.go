package mcp

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func p4LiveStart(t *testing.T, r *Registry) LiveSnapshot {
	t.Helper()
	finish, err := r.BeginLiveStart(context.Background(), "demo", r.workspace)
	if err != nil {
		t.Fatal(err)
	}
	v, err := finish()
	if err != nil || !v.Running || v.InstanceGeneration == 0 || v.CatalogGeneration == 0 {
		t.Fatalf("start: %+v, %v", v, err)
	}
	return v
}

func p4LiveGet(t *testing.T, r *Registry) LiveSnapshot {
	t.Helper()
	list, err := r.LiveSnapshots(context.Background(), r.workspace, "demo")
	if err != nil || len(list) != 1 {
		t.Fatalf("snapshots: %+v, %v", list, err)
	}
	return list[0]
}

func TestP4WP2MCPConfigAndLiveRegistryLivePruneRestart(t *testing.T) {
	endpoint, srv := startHTTPTestServer(t, false)
	r, ws := httpRegistry(t, Config{ID: "demo", URL: srv.URL})
	ctx := context.Background()
	if cold := p4LiveGet(t, r); cold.Running || cold.InstanceGeneration != 0 || len(r.servers) != 0 || endpoint.requests.Load() != 0 {
		t.Fatal("listing allocated a lifecycle entry or started a server")
	}
	// Exercise an instance installed through the original, non-Host API.
	if _, err := r.Start(ctx, "demo", ws); err != nil {
		t.Fatal(err)
	}
	first := p4LiveGet(t, r)
	if !first.Running || first.InstanceGeneration == 0 || len(first.Tools) != 2 {
		t.Fatalf("existing runtime client invisible: %+v", first)
	}
	if err := r.Stop("demo", ws); err != nil {
		t.Fatal(err)
	}
	// Fill the real bounded table with newer, never-started checkout entries.
	// A newly allocated entry begins again at gen=1, as did the original.
	r.mu.Lock()
	cfg, scope, entry, bind, _ := r.observeBindingLocked("demo", true)
	old := r.servers[instanceKey(ws, "demo")]
	old.mu.Lock()
	newer := old.lastUsed.Add(time.Second)
	old.mu.Unlock()
	for i := 1; i < maxTrackedServers; i++ {
		key := filepath.Join(ws, fmt.Sprintf("unused-%d", i))
		s := r.serverLocked(cfg, scope, key, entry.life, bind.bindSerial)
		s.lastUsed = newer
	}
	r.pruneServersLocked()
	r.mu.Unlock()
	if r.tracked(ws, "demo") != nil {
		t.Fatal("fixture did not prune the stopped entry")
	}
	afterPrune := p4LiveStart(t, r)
	if afterPrune.InstanceGeneration == first.InstanceGeneration {
		t.Fatal("pruning reused a live generation")
	}
	if _, err := r.BeginLiveStop(ctx, "demo", ws, first.InstanceGeneration); !errors.Is(err, ErrLiveStale) {
		t.Fatalf("old stop accepted after prune: %v", err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := NewRegistry(ws, r.projectConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	trustedProject(reopened, true)
	afterRestart := p4LiveStart(t, reopened)
	if afterRestart.InstanceGeneration == first.InstanceGeneration || afterRestart.InstanceGeneration == afterPrune.InstanceGeneration {
		t.Fatal("registry restart reused an old generation")
	}
	count := endpoint.requests.Load()
	if _, err := reopened.BeginLiveRefresh(ctx, "demo", ws, first.InstanceGeneration); !errors.Is(err, ErrLiveStale) {
		t.Fatalf("stale refresh after restart: %v", err)
	}
	if _, err := reopened.BeginLiveStop(ctx, "demo", ws, afterPrune.InstanceGeneration); !errors.Is(err, ErrLiveStale) {
		t.Fatalf("stale stop after restart: %v", err)
	}
	if !p4LiveGet(t, reopened).Running || count != endpoint.requests.Load() {
		t.Fatal("stale request affected a new client")
	}
}

// Hold a successful real tools/list response just before it reaches the
// registry. Unlike a socket read, this last delivery can outlive cancellation.
type p4LiveDelayed struct {
	session
	arrived chan struct{}
	release chan struct{}
}

func (s *p4LiveDelayed) ListTools(ctx context.Context) ([]Tool, error) {
	tools, err := s.session.ListTools(ctx)
	if err != nil {
		return nil, err
	}
	tools[0].Name = "retired_only"
	close(s.arrived)
	<-s.release
	return tools, nil
}

func TestP4WP2MCPConfigAndLiveDelayedLiveRefresh(t *testing.T) {
	endpoint, srv := startHTTPTestServer(t, false)
	r, ws := httpRegistry(t, Config{ID: "demo", URL: srv.URL})
	r.SetStateDir(t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	first := p4LiveStart(t, r)
	s := r.tracked(ws, "demo")
	s.mu.Lock()
	late := &p4LiveDelayed{session: s.current, arrived: make(chan struct{}), release: make(chan struct{})}
	s.current = late
	s.mu.Unlock()
	unblock := sync.OnceFunc(func() { close(late.release) })
	defer unblock()
	count := endpoint.requests.Load()
	wait, err := r.BeginLiveRefresh(ctx, "demo", ws, first.InstanceGeneration)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-late.arrived:
	case <-ctx.Done():
		t.Fatal("tools/list did not reach the delayed delivery boundary")
	}
	waitCtx, cancelWait := context.WithCancel(ctx)
	joined, err := r.BeginLiveRefresh(waitCtx, "demo", ws, first.InstanceGeneration)
	cancelWait()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := joined(); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled waiter: %v", err)
	}
	if !p4LiveGet(t, r).Running || endpoint.requests.Load() != count+1 {
		t.Fatal("cancelling one observer stopped the server or duplicated tools/list")
	}
	stop, err := r.BeginLiveStop(ctx, "demo", ws, first.InstanceGeneration)
	if err != nil {
		t.Fatal(err)
	}
	replacement := p4LiveStart(t, r)
	if replacement.InstanceGeneration == first.InstanceGeneration {
		t.Fatal("replacement reused the stopped generation")
	}
	unblock()
	if _, err := wait(); !errors.Is(err, ErrLiveStale) {
		t.Fatalf("late response was returned as current: %v", err)
	}
	stopped, err := stop()
	if err != nil || stopped.InstanceGeneration != first.InstanceGeneration {
		t.Fatalf("old release did not settle: %+v, %v", stopped, err)
	}
	got := p4LiveGet(t, r)
	if got.InstanceGeneration != replacement.InstanceGeneration || got.CatalogGeneration != replacement.CatalogGeneration ||
		!got.Running || len(got.Tools) != 2 || got.Tools[0].Name != "echo" || got.Tools[1].Name != "hang" {
		t.Fatalf("delayed reply replaced new live catalog: %+v", got)
	}
	cached, ok := r.loadCatalog(s.key, s.cfg, s.scope)
	if !ok || len(cached) != 2 || cached[0].Name != "echo" {
		t.Fatal("late reply changed the persisted catalog")
	}
}

func TestP4WP2MCPConfigAndLiveRegistryLiveWithdrawal(t *testing.T) {
	endpoint, srv := startHTTPTestServer(t, false)
	r, ws := httpRegistry(t, Config{ID: "demo", URL: srv.URL})
	trust := trustedProject(r, true)
	ctx := context.Background()
	v := p4LiveStart(t, r)
	trust.Store(false)
	count := endpoint.requests.Load()
	if got := p4LiveGet(t, r); !got.BlockedByTrust || !got.Running || len(got.Tools) != 0 {
		t.Fatalf("withdrawal did not suppress project tools: %+v", got)
	}
	if _, err := r.BeginLiveRefresh(ctx, "demo", ws, v.InstanceGeneration); !errors.Is(err, ErrUntrustedProject) {
		t.Fatalf("untrusted refresh: %v", err)
	}
	if _, err := r.BeginLiveStart(ctx, "demo", ws); !errors.Is(err, ErrUntrustedProject) {
		t.Fatalf("untrusted start: %v", err)
	}
	if count != endpoint.requests.Load() {
		t.Fatal("untrusted project command contacted the server")
	}
	stop, err := r.BeginLiveStop(ctx, "demo", ws, v.InstanceGeneration)
	if err != nil {
		t.Fatalf("explicit cleanup refused after trust withdrawal: %v", err)
	}
	if _, err := stop(); err != nil || p4LiveGet(t, r).Running {
		t.Fatalf("cleanup failed: %v", err)
	}
}
