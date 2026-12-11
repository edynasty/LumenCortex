package mcp

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"
)

// Signal only after the real loopback transport closes. A release still owes a
// separately staged writer at that point; elapsed wall time is not our barrier.
type integrationCloseObserver struct {
	session
	done chan struct{}
	once sync.Once
}

func (p *integrationCloseObserver) Close() error {
	err := p.session.Close()
	p.once.Do(func() { close(p.done) })
	return err
}

type integrationCatalogFixture struct {
	reg    *Registry
	ws     string
	srv    *server
	peer   *d5BarrierHTTPServer
	cfg    Config
	path   string
	closed <-chan struct{}
}

func integrationCatalog(t *testing.T) integrationCatalogFixture {
	t.Helper()
	peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("seed", "initial catalog", true)})
	r, ws := newD5HTTPTestRegistry(t, peer.URL, t.TempDir())
	t.Cleanup(func() { _ = r.Close() })
	s, err := r.server("h", ws)
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ := s.config()
	path := r.catalogPath(s.key, cfg)
	if names, ok := d5AuthDiskTools(path); !ok || len(names) != 1 || names[0] != "seed" {
		t.Fatal("fixture must start with an actual committed seed", names)
	}
	s.mu.Lock()
	if s.current == nil {
		s.mu.Unlock()
		t.Fatal("no live transport")
	}
	w := &integrationCloseObserver{session: s.current, done: make(chan struct{})}
	s.current = w
	s.mu.Unlock()
	return integrationCatalogFixture{r, ws, s, peer, cfg, path, w.done}
}

func integrationWait[T any](t *testing.T, c <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(8 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
	var zero T
	return zero
}

func (x integrationCatalogFixture) stage(t *testing.T, name string) (<-chan error, func()) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	t.Cleanup(cancel)
	paused, resume := d5AuthPauseOnTool(t, x.srv, func(tools []Tool) bool {
		return (name == "" && len(tools) == 0) || (len(tools) == 1 && tools[0].Name == name)
	})
	x.peer.update(func(p *d5BarrierHTTPServer) {
		p.tools = nil
		if name != "" {
			p.tools = []map[string]any{readToolSpec(name, name, true)}
		}
	})
	fin := make(chan error, 1)
	go func() { _, e := x.reg.RefreshTools(ctx, "h", x.ws); fin <- e }()
	integrationWait(t, paused, "catalog commit barrier")
	return fin, resume
}

func (x integrationCatalogFixture) prepare(t *testing.T, command string, keepH bool) func() CleanupResult {
	t.Helper()
	image := map[string]Config{}
	if keepH {
		image["h"] = x.cfg
	}
	finish, err := x.reg.PrepareReloadScopeObservedForCommand(command, ScopeProject, image, nil)
	if err != nil {
		t.Fatal(err)
	}
	return finish
}

func integrationFinish(f func() CleanupResult) <-chan CleanupResult {
	c := make(chan CleanupResult, 1)
	go func() { c <- f() }()
	return c
}

func integrationStillWaiting(t *testing.T, s *server, gen uint64, done <-chan CleanupResult) {
	t.Helper()
	s.mu.Lock()
	writers := s.pendingPersistsLocked(gen)
	s.mu.Unlock()
	if writers == 0 {
		t.Fatal("barrier missed a real in-flight writer")
	}
	select {
	case r := <-done:
		t.Fatalf("cleanup reported before writer resumed: %+v", r)
	default:
	}
}

func TestCore2IntegrationX1CommandReloadJoinsDisplacedCatalogWriter(t *testing.T) {
	x := integrationCatalog(t)
	gen := x.srv.generation()
	writer, resume := x.stage(t, "from_old_lifetime")
	defer resume()
	f := x.prepare(t, "X1/remove", false)
	done := integrationFinish(f)
	integrationWait(t, x.closed, "displaced transport close")
	integrationStillWaiting(t, x.srv, gen, done)
	resume()
	if err := integrationWait(t, writer, "displaced writer"); !errors.Is(err, errCatalogPersist) {
		t.Fatalf("ended lifetime must not commit: %v", err)
	}
	if r := integrationWait(t, done, "command finish"); r.ReleaseErr != nil || r.CatalogErr != nil {
		t.Fatalf("obsolete writer is not an external release failure: %+v", r)
	}
	if _, err := os.Stat(x.path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("obsolete disk catalog recreated", err)
	}
	if len(x.reg.failuresAll()) != 0 {
		t.Fatal("writer result leaked into release history")
	}
}

func TestCore2IntegrationX2CommandIsolationDuringEmptyRetirement(t *testing.T) {
	for _, tc := range []struct {
		name   string
		retain bool
	}{{"same_lifetime", true}, {"ended_lifetime", false}} {
		t.Run(tc.name, func(t *testing.T) {
			x := integrationCatalog(t)
			cause := errors.New("owned sibling transport close failed")
			bad := &fakeReleaseSession{closeErr: cause, entered: make(chan struct{}, 1)}
			attachFakeServer(t, x.reg, x.ws, Config{ID: "other", Command: "/bin/true"}, ScopeProject, bad)
			key := cfgLifeKey{scope: ScopeProject, id: "h"}
			x.reg.mu.Lock()
			original := x.reg.cfgLife[key].life
			x.reg.mu.Unlock()
			if original == 0 {
				t.Fatal("missing initial lifetime")
			}
			gen := x.srv.generation()
			writer, resume := x.stage(t, "")
			defer resume()
			x.reg.catalogAuthMu.Lock()
			record := x.reg.catalogRecs[x.path]
			pending := record != nil && record.retire[ScopeProject] != nil
			x.reg.catalogAuthMu.Unlock()
			if !pending {
				t.Fatal("no pending empty retirement before detach")
			}
			stopped := make(chan error, 1)
			go func() { stopped <- x.reg.Stop("h", x.ws) }()
			integrationWait(t, x.closed, "autonomous detach")
			first := x.prepare(t, "X2/owns-failing-sibling", tc.retain)
			second := x.prepare(t, "X2/unrelated-successor", tc.retain)
			done := integrationFinish(second) // this caller claims the first command's delayed link
			integrationWait(t, bad.entered, "preceding command's close")
			integrationStillWaiting(t, x.srv, gen, done)
			resume()
			if e := integrationWait(t, stopped, "autonomous release"); e != nil {
				t.Fatal(e)
			}
			werr := integrationWait(t, writer, "empty writer")
			if tc.retain && werr != nil || !tc.retain && !errors.Is(werr, errCatalogPersist) {
				t.Fatalf("retain=%t writer=%v", tc.retain, werr)
			}
			if r := integrationWait(t, done, "second command"); r.Err() != nil {
				t.Fatalf("sibling command was poisoned: %+v", r)
			}
			if r := first(); !errors.Is(r.ReleaseErr, cause) || r.CatalogErr != nil {
				t.Fatalf("originating command lost its own proof: %+v", r)
			}
			x.reg.mu.Lock()
			after, present := x.reg.cfgLife[key]
			x.reg.mu.Unlock()
			if present != tc.retain || present && after.life != original {
				t.Fatalf("wrong lifetime after command: retain=%t before=%d after=%+v", tc.retain, original, after)
			}
			if _, e := os.Stat(x.path); !errors.Is(e, os.ErrNotExist) {
				t.Fatal("retired seed remains or returned", e)
			}
			if bad.closeCount() != 1 {
				t.Fatalf("sibling transport closed %d times", bad.closeCount())
			}
		})
	}
}

func TestCore2IntegrationX3CloseRetainsExternalFailureAndJoinsCatalogWriter(t *testing.T) {
	x := integrationCatalog(t)
	cause := errors.New("earlier owned transport did not close")
	bad := &fakeReleaseSession{closeErr: cause}
	attachFakeServer(t, x.reg, x.ws, Config{ID: "other", Command: "/bin/true"}, ScopeProject, bad)
	first := x.prepare(t, "X3/prior-release", true)
	if r := first(); !errors.Is(r.ReleaseErr, cause) || r.CatalogErr != nil {
		t.Fatalf("prior release classification: %+v", r)
	}
	gen := x.srv.generation()
	writer, resume := x.stage(t, "final_snapshot")
	defer resume()
	done := integrationFinish(x.reg.CloseResult)
	integrationWait(t, x.closed, "shutdown transport close")
	integrationStillWaiting(t, x.srv, gen, done)
	resume()
	if e := integrationWait(t, writer, "last catalog writer"); e != nil {
		t.Fatal(e)
	}
	out := integrationWait(t, done, "terminal close")
	if !errors.Is(out.ReleaseErr, cause) || out.CatalogErr != nil || !errors.Is(x.reg.CloseResult().ReleaseErr, cause) {
		t.Fatalf("terminal result: %+v", out)
	}
	if names, ok := d5AuthDiskTools(x.path); !ok || len(names) != 1 || names[0] != "final_snapshot" {
		t.Fatal("writer was not made durable before close", names)
	}
	x.reg.mu.Lock()
	cleared := x.reg.cfgLife == nil && x.reg.effectiveBindings == nil
	x.reg.mu.Unlock()
	x.reg.catalogAuthMu.Lock()
	reclaimed := x.reg.catalogRecs == nil
	x.reg.catalogAuthMu.Unlock()
	if !cleared || !reclaimed || bad.closeCount() != 1 {
		t.Fatal("terminal implementation did not settle its owned resources exactly once")
	}
}
