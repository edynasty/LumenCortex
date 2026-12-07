package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeReleaseSession is a deterministic in-process client whose close can be held open, failed, or
// counted, so the release lifecycle (reload, stop, Close) is exercised without spawning a process.
type fakeReleaseSession struct {
	mu       sync.Mutex
	tools    []Tool
	closeErr error

	closeCalls int
	entered    chan struct{}
	unblock    chan struct{}

	stopToolErr error
	calls       []string
}

func (f *fakeReleaseSession) Request(context.Context, string, map[string]any, any) error {
	return nil
}
func (f *fakeReleaseSession) Notify(string, map[string]any) error { return nil }
func (f *fakeReleaseSession) ListTools(context.Context) ([]Tool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.tools, nil
}
func (f *fakeReleaseSession) CallTool(_ context.Context, name string, _ map[string]any) (CallToolResult, error) {
	f.mu.Lock()
	f.calls = append(f.calls, name)
	err := f.stopToolErr
	f.mu.Unlock()
	return CallToolResult{}, err
}
func (f *fakeReleaseSession) Tools() []Tool  { return nil }
func (f *fakeReleaseSession) Status() Status { return Status{} }
func (f *fakeReleaseSession) Close() error {
	f.mu.Lock()
	f.closeCalls++
	entered, unblock, err := f.entered, f.unblock, f.closeErr
	f.mu.Unlock()
	if entered != nil {
		select {
		case entered <- struct{}{}:
		default:
		}
	}
	if unblock != nil {
		<-unblock
	}
	return err
}

func (f *fakeReleaseSession) closeCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closeCalls
}

// attachFakeServer installs a configured, running fake client for one lifecycle entry, so a reload,
// stop or Close detaches a real release without starting anything.
func attachFakeServer(t *testing.T, registry *Registry, workspace string, cfg Config, scope string, client session, bound ...string) *server {
	t.Helper()
	registry.mu.Lock()
	if scope == ScopeGlobal {
		registry.globalConfigs[cfg.ID] = cfg
	} else {
		registry.projectConfigs[cfg.ID] = cfg
	}
	srv := newServer(registry, instanceKey(workspace, cfg.ID), workspace, cfg, scope)
	srv.current = client
	srv.boundSessions = append([]string(nil), bound...)
	registry.servers[srv.key] = srv
	registry.mu.Unlock()
	return srv
}

// blockingClient returns a fake client whose close waits for the returned release, and a cleanup that
// unblocks it even when the test fails early, so a stuck release cannot hang the registry's Close.
func blockingClient(t *testing.T) (*fakeReleaseSession, func()) {
	t.Helper()
	client := &fakeReleaseSession{entered: make(chan struct{}, 1), unblock: make(chan struct{})}
	unblock := sync.OnceFunc(func() { close(client.unblock) })
	t.Cleanup(unblock)
	return client, unblock
}

func newTestLayeredRegistry(t *testing.T) (*Registry, string) {
	t.Helper()
	dir := t.TempDir()
	registry, err := NewLayeredRegistry(dir, filepath.Join(dir, "global-mcp.json"), filepath.Join(dir, "project-mcp.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	return registry, dir
}

// A reload reports the release it detached instead of discarding the error: a transport that did not
// close is unverified cleanup for that reload, an unrelated subsequent reload in the same scope is
// not poisoned by the earlier detached instance/generation (HP2-OBS02), Close remains authoritative
// across all retained failures, and no path closes the client twice.
func TestWorkpackBReloadPropagatesAndJoinsReleaseFailure(t *testing.T) {
	registry, dir := newTestLayeredRegistry(t)
	client := &fakeReleaseSession{closeErr: errors.New("transport did not close")}
	attachFakeServer(t, registry, dir, Config{ID: "server", Command: "/bin/true"}, ScopeGlobal, client)

	err := registry.ReloadScope(ScopeGlobal, map[string]Config{})
	if err == nil || !strings.Contains(err.Error(), "transport did not close") {
		t.Fatalf("reload error = %v, want the failed release", err)
	}
	if got := client.closeCount(); got != 1 {
		t.Fatalf("client closed %d times, want 1", got)
	}

	if err := registry.ReloadScope(ScopeGlobal, map[string]Config{}); err != nil {
		t.Fatalf("unrelated later reload was poisoned by earlier detached server failure: %v", err)
	}
	if got := client.closeCount(); got != 1 {
		t.Fatalf("a later reload closed the client again: %d closes", got)
	}

	if err := registry.Close(); err == nil || !strings.Contains(err.Error(), "transport did not close") {
		t.Fatalf("Close = %v, want the retained release failure", err)
	}
	if got := client.closeCount(); got != 1 {
		t.Fatalf("Close closed the client again: %d closes", got)
	}
}

// Close joins a release a reload detached even when the reload's caller has not reached finish yet:
// shutdown must not report while a client it inherited is still closing, and the delayed finish is
// idempotent (one close, same outcome).
func TestWorkpackBCloseJoinsDelayedReloadFinish(t *testing.T) {
	registry, dir := newTestLayeredRegistry(t)
	client, unblock := blockingClient(t)
	attachFakeServer(t, registry, dir, Config{ID: "server", Command: "/bin/true"}, ScopeGlobal, client)

	finish, err := registry.PrepareReloadScope(ScopeGlobal, map[string]Config{})
	if err != nil {
		t.Fatal(err)
	}
	finishDone := make(chan error, 1)
	go func() { finishDone <- finish() }()
	select {
	case <-client.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("the reload never started closing the detached client")
	}

	closeDone := make(chan error, 1)
	go func() { closeDone <- registry.Close() }()
	select {
	case err := <-closeDone:
		t.Fatalf("Close returned %v while the detached client was still closing", err)
	case <-time.After(100 * time.Millisecond):
	}

	unblock()
	if err := <-finishDone; err != nil {
		t.Fatalf("late finish = %v, want the joined clean result", err)
	}
	if err := <-closeDone; err != nil {
		t.Fatalf("Close = %v", err)
	}
	if got := client.closeCount(); got != 1 {
		t.Fatalf("client closed %d times, want 1", got)
	}
	// finish is idempotent after Close claimed the same link.
	if err := finish(); err != nil {
		t.Fatalf("second finish = %v", err)
	}
}

// A reload that returns must have joined an earlier detached release in this registry, even one
// detached by a different scope: otherwise a later configuration update would report the engine's
// cleanup verified while an earlier client is still alive.
func TestWorkpackBReloadJoinsEarlierScopeCleanup(t *testing.T) {
	registry, dir := newTestLayeredRegistry(t)
	client, unblock := blockingClient(t)
	attachFakeServer(t, registry, dir, Config{ID: "server", Command: "/bin/true"}, ScopeGlobal, client)

	globalFinish, err := registry.PrepareReloadScope(ScopeGlobal, map[string]Config{})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = globalFinish() }()
	select {
	case <-client.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("the global reload never started closing the detached client")
	}

	projectFinish, err := registry.PrepareReloadScope(ScopeProject, map[string]Config{})
	if err != nil {
		t.Fatal(err)
	}
	projectDone := make(chan error, 1)
	go func() { projectDone <- projectFinish() }()
	select {
	case err := <-projectDone:
		t.Fatalf("a later reload returned %v while an earlier detached cleanup was unresolved", err)
	case <-time.After(100 * time.Millisecond):
	}

	unblock()
	if err := <-projectDone; err != nil {
		t.Fatalf("project finish = %v", err)
	}
}

// Close is terminal: a start, call or reload afterwards is refused before any process exists, and a
// scope with no global layer still reports ErrScopeUnavailable (nil-equivalent) even when another
// scope retains a release failure.
func TestWorkpackBCloseIsTerminal(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "spawned")
	registry, err := NewRegistry(dir, filepath.Join(dir, "mcp.json"))
	if err != nil {
		t.Fatal(err)
	}
	trustedProject(registry, true)
	if err := registry.Upsert(Config{
		ID:           "probe",
		Command:      "/bin/sh",
		Args:         []string{"-c", "touch " + marker},
		ProtocolMode: ModeLegacy,
	}); err != nil {
		t.Fatal(err)
	}
	if err := registry.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Start(context.Background(), "probe", dir); !errors.Is(err, ErrRegistryClosed) {
		t.Fatalf("start after Close = %v, want ErrRegistryClosed", err)
	}
	if _, err := registry.CallTool(context.Background(), dir, "probe", "echo", nil); !errors.Is(err, ErrRegistryClosed) {
		t.Fatalf("call after Close = %v, want ErrRegistryClosed", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("a server was spawned after Close: %v", err)
	}
	if err := registry.ReloadScope(ScopeProject, nil); !errors.Is(err, ErrRegistryClosed) {
		t.Fatalf("reload after Close = %v, want ErrRegistryClosed", err)
	}

	// A registry with no global layer keeps its nil-equivalent answer; an unrelated retained project
	// failure must not turn it into a failure the daemon could not treat as verified.
	other, err := NewRegistry(t.TempDir(), filepath.Join(t.TempDir(), "mcp.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	client := &fakeReleaseSession{closeErr: errors.New("bound session stayed open")}
	attachFakeServer(t, other, other.workspace, Config{ID: "server", Command: "/bin/true"}, ScopeProject, client)
	if err := other.ReloadScope(ScopeProject, nil); err == nil {
		t.Fatal("the project reload reported completion after a failed release")
	}
	if err := other.ReloadScope(ScopeGlobal, nil); !errors.Is(err, ErrScopeUnavailable) {
		t.Fatalf("unavailable global scope = %v, want ErrScopeUnavailable", err)
	}
}

// A bound session the stop tool refuses to close is unverified cleanup: the release reports it and the
// reload does not claim the engine verified.
func TestWorkpackBBoundSessionStopFailureIsReported(t *testing.T) {
	registry, dir := newTestLayeredRegistry(t)
	cfg := Config{
		ID: "computer", Command: "/bin/true",
		Include: []string{"computer_start", "computer_stop"},
		Session: &SessionBinding{
			Argument: "session_id", StartTool: "computer_start", SessionIDField: "computer_session_id",
			StopTool: "computer_stop", StopArgument: "computer_session_id",
		},
	}
	client := &fakeReleaseSession{stopToolErr: errors.New("stop rejected")}
	attachFakeServer(t, registry, dir, cfg, ScopeGlobal, client, "cmp_1")

	err := registry.ReloadScope(ScopeGlobal, map[string]Config{})
	if err == nil || !strings.Contains(err.Error(), "stop rejected") || !strings.Contains(err.Error(), "cmp_1") {
		t.Fatalf("reload error = %v, want the bound session that could not be closed", err)
	}
	if len(client.calls) != 1 || client.calls[0] != "computer_stop" {
		t.Fatalf("stop tool calls = %v", client.calls)
	}
}

// Close joins a start that was in flight when shutdown began: it cannot report closed while the
// handshake is still running, and the client the start can no longer attach is closed.
func TestWorkpackBCloseJoinsInFlightStart(t *testing.T) {
	entered := make(chan struct{})
	unblock := make(chan struct{})
	var once sync.Once
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&msg)
		result := map[string]any{}
		if msg.Method == "initialize" {
			once.Do(func() { close(entered) })
			<-unblock
			result = map[string]any{
				"protocolVersion": ProtocolLegacy,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "slow", "version": "1"},
			}
		}
		w.Header().Set("Content-Type", "application/json")
		payload, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(msg.ID), "result": result})
		_, _ = w.Write(payload)
	})
	endpoint := httptest.NewServer(handler)
	defer endpoint.Close()

	dir := t.TempDir()
	registry, err := NewRegistry(dir, filepath.Join(dir, "mcp.json"))
	if err != nil {
		t.Fatal(err)
	}
	trustedProject(registry, true)
	if err := registry.Upsert(Config{ID: "slow", Transport: TransportHTTP, URL: endpoint.URL, ProtocolMode: ModeLegacy}); err != nil {
		t.Fatal(err)
	}

	startDone := make(chan error, 1)
	go func() {
		_, err := registry.Start(context.Background(), "slow", dir)
		startDone <- err
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("the start never reached the handshake")
	}

	closeDone := make(chan error, 1)
	go func() { closeDone <- registry.Close() }()
	select {
	case err := <-closeDone:
		t.Fatalf("Close returned %v while a start was in flight", err)
	case <-time.After(100 * time.Millisecond):
	}

	close(unblock)
	if err := <-startDone; !errors.Is(err, ErrNotConnected) {
		t.Fatalf("start that raced shutdown = %v, want ErrNotConnected", err)
	}
	if err := <-closeDone; err != nil {
		t.Fatalf("Close = %v", err)
	}
}

type blockedBindingStart struct {
	fakeReleaseSession
	started, reply chan struct{}
}

func (b *blockedBindingStart) CallTool(ctx context.Context, name string, args map[string]any) (CallToolResult, error) {
	if name != "computer_start" {
		return b.fakeReleaseSession.CallTool(ctx, name, args)
	}
	close(b.started)
	<-b.reply
	return CallToolResult{StructuredContent: map[string]any{"id": "created"}}, nil
}

func TestWorkpackBInFlightBindingIsNotVerifiedAtDetach(t *testing.T) {
	r, dir := newTestLayeredRegistry(t)
	b := &blockedBindingStart{started: make(chan struct{}), reply: make(chan struct{})}
	unblock := sync.OnceFunc(func() { close(b.reply) })
	defer unblock()
	cfg := Config{ID: "binding", Command: "/bin/true", Session: &SessionBinding{StartTool: "computer_start", StopTool: "computer_stop", SessionIDField: "id", StopArgument: "id"}}
	s := attachFakeServer(t, r, dir, cfg, ScopeGlobal, b)
	done := make(chan error, 1)
	go func() { _, err := s.callTool(context.Background(), "computer_start", "", nil); done <- err }()
	select {
	case <-b.started:
	case <-time.After(2 * time.Second):
		t.Fatal("binding call was not admitted")
	}
	if err := r.ReloadScope(ScopeGlobal, nil); err == nil || !strings.Contains(err.Error(), "creation could not be verified") {
		t.Fatalf("reload verified an outstanding binding: %v", err)
	}
	if err := r.Close(); err == nil || !strings.Contains(err.Error(), "creation could not be verified") {
		t.Fatalf("close lost binding uncertainty: %v", err)
	}
	unblock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestHP2OBS02PerServerInstanceGenerationAttribution(t *testing.T) {
	t.Run("partial_failure_isolates_sibling_and_replacement_while_close_keeps_authority", func(t *testing.T) {
		registry, dir := newTestLayeredRegistry(t)
		cfgA := Config{ID: "serverA", Command: "/bin/true", Args: []string{"a1"}}
		cfgB := Config{ID: "serverB", Command: "/bin/true", Args: []string{"b1"}}
		cfgB2 := Config{ID: "serverB", Command: "/bin/true", Args: []string{"b2"}}
		clientA := &fakeReleaseSession{closeErr: errors.New("serverA gen0 close failed")}
		clientB := &fakeReleaseSession{}
		attachFakeServer(t, registry, dir, cfgA, ScopeGlobal, clientA)
		attachFakeServer(t, registry, dir, cfgB, ScopeGlobal, clientB)

		// cmd1 removes serverA (fails) and reconfigures serverB (succeeds): partial failure must fail cmd1.
		f1, err := registry.PrepareReloadScopeForCommand("ns\x00cmd1", ScopeGlobal, map[string]Config{"serverB": cfgB2})
		if err != nil {
			t.Fatal(err)
		}
		if err := f1(); err == nil || !strings.Contains(err.Error(), "serverA gen0 close failed") {
			t.Fatalf("cmd1 = %v, want serverA partial failure", err)
		}

		// Attach fresh client on serverB (gen1) and re-add a new instance of serverA.
		registry.mu.Lock()
		registry.servers[instanceKey(dir, "serverB")].current = &fakeReleaseSession{}
		registry.mu.Unlock()

		// cmd2 removes serverB only: must succeed cleanly despite serverA's retained failure.
		f2, err := registry.PrepareReloadScopeForCommand("ns\x00cmd2", ScopeGlobal, map[string]Config{})
		if err != nil {
			t.Fatal(err)
		}
		if err := f2(); err != nil {
			t.Fatalf("cmd2 on sibling serverB = %v, want nil", err)
		}

		// Re-add serverA as a brand new *server instance and remove it cleanly via cmd3.
		attachFakeServer(t, registry, dir, cfgA, ScopeGlobal, &fakeReleaseSession{})
		f3, err := registry.PrepareReloadScopeForCommand("ns\x00cmd3", ScopeGlobal, map[string]Config{})
		if err != nil {
			t.Fatal(err)
		}
		if err := f3(); err != nil {
			t.Fatalf("cmd3 on replaced serverA instance = %v, want nil", err)
		}

		// Close remains authoritative over the retained gen0 failure of original serverA.
		if err := registry.Close(); err == nil || !strings.Contains(err.Error(), "serverA gen0 close failed") {
			t.Fatalf("Close = %v, want retained serverA gen0 failure", err)
		}
		if got := clientA.closeCount(); got != 1 {
			t.Fatalf("clientA closed %d times, want 1", got)
		}
	})

	t.Run("same_server_unchanged_in_changedIDs_and_next_generation_isolated", func(t *testing.T) {
		registry, dir := newTestLayeredRegistry(t)
		cfg1 := Config{ID: "srv", Command: "/bin/true", Args: []string{"v1"}}
		cfg2 := Config{ID: "srv", Command: "/bin/true", Args: []string{"v2"}}
		cfgOther := Config{ID: "other", Command: "/bin/true", Args: []string{"o1"}}
		clientGen0 := &fakeReleaseSession{closeErr: errors.New("srv gen0 failed")}
		srv := attachFakeServer(t, registry, dir, cfg1, ScopeGlobal, clientGen0)

		// cmd1 reconfigures srv in place (gen0 -> gen1), failing to close gen0.
		f1, err := registry.PrepareReloadScopeForCommand("ns\x00cmd1", ScopeGlobal, map[string]Config{"srv": cfg2})
		if err != nil {
			t.Fatal(err)
		}
		if err := f1(); err == nil || !strings.Contains(err.Error(), "srv gen0 failed") {
			t.Fatalf("cmd1 = %v, want srv gen0 failure", err)
		}

		// cmd2 adds an unrelated server while keeping srv unchanged (srv is in changedIDs union).
		f2, err := registry.PrepareReloadScopeForCommand("ns\x00cmd2", ScopeGlobal, map[string]Config{
			"srv":   cfg2,
			"other": cfgOther,
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := f2(); err != nil {
			t.Fatalf("cmd2 keeping srv unchanged = %v, want nil", err)
		}

		// Attach a healthy client at gen1 on the same *server instance, then remove srv cleanly.
		srv.mu.Lock()
		srv.current = &fakeReleaseSession{}
		srv.mu.Unlock()
		f3, err := registry.PrepareReloadScopeForCommand("ns\x00cmd3", ScopeGlobal, map[string]Config{"other": cfgOther})
		if err != nil {
			t.Fatal(err)
		}
		if err := f3(); err != nil {
			t.Fatalf("cmd3 detaching srv@gen1 cleanly = %v, want nil", err)
		}

		if err := registry.Close(); err == nil || !strings.Contains(err.Error(), "srv gen0 failed") {
			t.Fatalf("Close = %v, want retained srv gen0 failure", err)
		}
	})

	t.Run("concurrent_reloads_and_close_join_chain_without_cross_poisoning", func(t *testing.T) {
		registry, dir := newTestLayeredRegistry(t)
		cfgA := Config{ID: "serverA", Command: "/bin/true"}
		cfgB := Config{ID: "serverB", Command: "/bin/true"}
		clientA, unblockA := blockingClient(t)
		clientA.closeErr = errors.New("blocking serverA close error")
		clientB := &fakeReleaseSession{}
		attachFakeServer(t, registry, dir, cfgA, ScopeGlobal, clientA)
		attachFakeServer(t, registry, dir, cfgB, ScopeGlobal, clientB)

		f1, err := registry.PrepareReloadScopeForCommand("ns\x00cmd1", ScopeGlobal, map[string]Config{"serverB": cfgB})
		if err != nil {
			t.Fatal(err)
		}
		f1Done := make(chan error, 1)
		go func() { f1Done <- f1() }()
		select {
		case <-clientA.entered:
		case <-time.After(2 * time.Second):
			t.Fatal("cmd1 did not start closing serverA")
		}

		// cmd2 removes serverB while cmd1 is still closing serverA.
		// cmd2 must wait for the earlier link (SOL-P2-FL-03), then succeed because serverB closed cleanly.
		f2, err := registry.PrepareReloadScopeForCommand("ns\x00cmd2", ScopeGlobal, map[string]Config{})
		if err != nil {
			t.Fatal(err)
		}
		f2Done := make(chan error, 1)
		go func() { f2Done <- f2() }()
		select {
		case err := <-f2Done:
			t.Fatalf("cmd2 returned %v before earlier chain release settled", err)
		case <-time.After(80 * time.Millisecond):
		}

		closeDone := make(chan error, 1)
		go func() { closeDone <- registry.Close() }()
		select {
		case err := <-closeDone:
			t.Fatalf("Close returned %v before earlier chain release settled", err)
		case <-time.After(80 * time.Millisecond):
		}

		unblockA()
		if err := <-f1Done; err == nil || !strings.Contains(err.Error(), "blocking serverA close error") {
			t.Fatalf("cmd1 = %v, want blocking serverA close error", err)
		}
		if err := <-f2Done; err != nil {
			t.Fatalf("cmd2 = %v, want nil (serverB closed cleanly)", err)
		}
		if err := <-closeDone; err == nil || !strings.Contains(err.Error(), "blocking serverA close error") {
			t.Fatalf("Close = %v, want retained blocking serverA close error", err)
		}
		if got := clientA.closeCount(); got != 1 {
			t.Fatalf("clientA closed %d times, want 1", got)
		}
		if got := clientB.closeCount(); got != 1 {
			t.Fatalf("clientB closed %d times, want 1", got)
		}
	})

	t.Run("inflight_autonomous_detach_attributed_to_same_server_reload_only", func(t *testing.T) {
		registry, dir := newTestLayeredRegistry(t)
		cfgA := Config{ID: "serverA", Command: "/bin/true", Args: []string{"a1"}}
		cfgA2 := Config{ID: "serverA", Command: "/bin/true", Args: []string{"a2"}}
		cfgB := Config{ID: "serverB", Command: "/bin/true"}
		clientA, unblockA := blockingClient(t)
		clientA.closeErr = errors.New("autonomous idle stop failed")
		clientB := &fakeReleaseSession{}
		srvA := attachFakeServer(t, registry, dir, cfgA, ScopeGlobal, clientA)
		attachFakeServer(t, registry, dir, cfgB, ScopeGlobal, clientB)

		// Simulate an in-flight autonomous stopIdle/dropClient link (commandID == "") on srvA@gen0.
		registry.mu.Lock()
		srvA.mu.Lock()
		taken := srvA.takeLocked()
		srvA.mu.Unlock()
		autoLink := registry.linkLocked(ScopeGlobal, []release{taken})
		registry.mu.Unlock()

		autoDone := make(chan error, 1)
		go func() { autoDone <- registry.claim(autoLink) }()
		select {
		case <-clientA.entered:
		case <-time.After(2 * time.Second):
			t.Fatal("autonomous detach did not enter close")
		}

		// cmd1 reconfigures serverA while autonomous detach of serverA@gen0 is still in flight.
		f1, err := registry.PrepareReloadScopeForCommand("ns\x00cmd1", ScopeGlobal, map[string]Config{
			"serverA": cfgA2,
			"serverB": cfgB,
		})
		if err != nil {
			t.Fatal(err)
		}
		f1Done := make(chan error, 1)
		go func() { f1Done <- f1() }()

		unblockA()
		if err := <-autoDone; err == nil {
			t.Fatal("autonomous detach unexpectedly succeeded")
		}
		if err := <-f1Done; err == nil || !strings.Contains(err.Error(), "autonomous idle stop failed") {
			t.Fatalf("cmd1 reconfiguring serverA = %v, want in-flight autonomous detach failure", err)
		}

		// Unrelated cmd2 removing serverB must not be poisoned by serverA's autonomous detach failure.
		f2, err := registry.PrepareReloadScopeForCommand("ns\x00cmd2", ScopeGlobal, map[string]Config{"serverA": cfgA2})
		if err != nil {
			t.Fatal(err)
		}
		if err := f2(); err != nil {
			t.Fatalf("cmd2 on unrelated serverB = %v, want nil", err)
		}
		if err := registry.Close(); err == nil || !strings.Contains(err.Error(), "autonomous idle stop failed") {
			t.Fatalf("Close = %v, want retained autonomous detach failure", err)
		}
	})

	t.Run("unattributed_start_race_failure_stays_fail_closed", func(t *testing.T) {
		registry, _ := newTestLayeredRegistry(t)
		registry.recordFailure("", errors.New("unattributed start race cleanup error"))
		if err := registry.ReloadScope(ScopeGlobal, map[string]Config{}); err == nil || !strings.Contains(err.Error(), "unattributed start race cleanup error") {
			t.Fatalf("reload = %v, want fail-closed unattributed error", err)
		}
		if err := registry.Close(); err == nil || !strings.Contains(err.Error(), "unattributed start race cleanup error") {
			t.Fatalf("Close = %v, want unattributed error", err)
		}
	})
}

// TestHP2OBS02CapDecouplesAuthorityFromDiagnosticHistory verifies SOL-BATCH-OBS02-CAP-01:
// saturating the 64-entry bounded diagnostic failure history (r.failures) must never drop
// authoritative release failures for a reload's own link or any in-flight link it inherits,
// must keep memory bounded, must not poison unrelated instances or new generations, and must
// keep full Close fail-closed.
func TestHP2OBS02CapDecouplesAuthorityFromDiagnosticHistory(t *testing.T) {
	saturateFailures := func(t *testing.T, registry *Registry, dir string, count int) {
		t.Helper()
		for i := 0; i < count; i++ {
			id := fmt.Sprintf("filler-%03d", i)
			cfg := Config{ID: id, Command: "/bin/true"}
			client := &fakeReleaseSession{closeErr: fmt.Errorf("filler %03d close failed", i)}
			attachFakeServer(t, registry, dir, cfg, ScopeGlobal, client)
			if err := registry.ReloadScope(ScopeGlobal, map[string]Config{}); err == nil {
				t.Fatalf("filler %03d reload unexpectedly succeeded", i)
			}
		}
	}

	t.Run("at_cap_and_above_cap_current_reload_and_inherited_release_bounded_memory", func(t *testing.T) {
		registry, dir := newTestLayeredRegistry(t)
		// Reach exact cap (64), then exceed cap well beyond 64 to prove eviction/drop keeps
		// r.failures strictly bounded while current & inherited reload outcomes stay lossless.
		saturateFailures(t, registry, dir, maxReleaseFailures)
		registry.mu.Lock()
		if len(registry.failures) != maxReleaseFailures || registry.failuresOverflow {
			registry.mu.Unlock()
			t.Fatalf("at exact cap: len=%d overflow=%v, want len=%d overflow=false", len(registry.failures), registry.failuresOverflow, maxReleaseFailures)
		}
		registry.mu.Unlock()

		// Push well past cap (64 more failures -> 128 total): r.failures must stay capped at 64.
		saturateFailures(t, registry, dir, maxReleaseFailures)
		registry.mu.Lock()
		if len(registry.failures) != maxReleaseFailures || !registry.failuresOverflow || registry.unattributedOverflow {
			registry.mu.Unlock()
			t.Fatalf("above cap: len=%d overflow=%v unattributed=%v", len(registry.failures), registry.failuresOverflow, registry.unattributedOverflow)
		}
		registry.mu.Unlock()

		// 1) Current reload's own release fails above cap -> must return its exact error.
		cfgOwn := Config{ID: "ownFail", Command: "/bin/true"}
		ownClient := &fakeReleaseSession{closeErr: errors.New("own reload release failed above cap")}
		attachFakeServer(t, registry, dir, cfgOwn, ScopeGlobal, ownClient)
		fOwn, err := registry.PrepareReloadScopeForCommand("ns\x00cmd-own-above-cap", ScopeGlobal, map[string]Config{})
		if err != nil {
			t.Fatal(err)
		}
		if err := fOwn(); err == nil || !strings.Contains(err.Error(), "own reload release failed above cap") {
			t.Fatalf("own reload above cap = %v, want own failure", err)
		}

		// 2) Inherited in-flight command-less release on serverA fails above cap while reload's
		//    own link succeeds -> must still return the inherited failure.
		cfgA1 := Config{ID: "serverA", Command: "/bin/true", Args: []string{"v1"}}
		cfgA2 := Config{ID: "serverA", Command: "/bin/true", Args: []string{"v2"}}
		clientA, unblockA := blockingClient(t)
		clientA.closeErr = errors.New("inherited autonomous close failed above cap")
		attachFakeServer(t, registry, dir, cfgA1, ScopeGlobal, clientA)

		autoDone := make(chan error, 1)
		go func() { autoDone <- registry.Stop("serverA", dir) }()
		select {
		case <-clientA.entered:
		case <-time.After(2 * time.Second):
			t.Fatal("autonomous Stop did not enter close")
		}

		fInherited, err := registry.PrepareReloadScopeForCommand("ns\x00cmd-inherited-above-cap", ScopeGlobal, map[string]Config{
			"serverA": cfgA2,
		})
		if err != nil {
			t.Fatal(err)
		}
		inhDone := make(chan error, 1)
		go func() { inhDone <- fInherited() }()

		unblockA()
		if err := <-autoDone; err == nil {
			t.Fatal("autonomous Stop unexpectedly succeeded")
		}
		if err := <-inhDone; err == nil || !strings.Contains(err.Error(), "inherited autonomous close failed above cap") {
			t.Fatalf("inherited reload above cap = %v, want inherited autonomous failure", err)
		}

		// Verify diagnostic history remains strictly bounded and completed links were pruned from chain.
		registry.mu.Lock()
		histLen := len(registry.failures)
		chainTail := registry.chain
		registry.mu.Unlock()
		if histLen != maxReleaseFailures {
			t.Fatalf("diagnostic history grew past bound: len=%d want=%d", histLen, maxReleaseFailures)
		}
		if chainTail != nil {
			t.Fatalf("completed release chain was not pruned: tail=%p", chainTail)
		}
		if err := registry.Close(); !errors.Is(err, errReleaseFailuresOverflow) {
			t.Fatalf("Close = %v, want errReleaseFailuresOverflow", err)
		}
	})

	t.Run("old_failure_coexists_with_new_instance_and_new_generation_above_cap", func(t *testing.T) {
		registry, dir := newTestLayeredRegistry(t)
		saturateFailures(t, registry, dir, maxReleaseFailures+5)

		// Fail gen0 on srv, then attach clean gen1 on the same *server and detach cleanly -> nil.
		cfg1 := Config{ID: "reuse", Command: "/bin/true", Args: []string{"v1"}}
		cfg2 := Config{ID: "reuse", Command: "/bin/true", Args: []string{"v2"}}
		srv := attachFakeServer(t, registry, dir, cfg1, ScopeGlobal, &fakeReleaseSession{closeErr: errors.New("reuse gen0 failed")})
		f1, err := registry.PrepareReloadScopeForCommand("ns\x00cmd-gen0", ScopeGlobal, map[string]Config{"reuse": cfg2})
		if err != nil {
			t.Fatal(err)
		}
		if err := f1(); err == nil || !strings.Contains(err.Error(), "reuse gen0 failed") {
			t.Fatalf("cmd-gen0 = %v, want reuse gen0 failed", err)
		}

		srv.mu.Lock()
		srv.current = &fakeReleaseSession{}
		srv.mu.Unlock()
		f2, err := registry.PrepareReloadScopeForCommand("ns\x00cmd-gen1", ScopeGlobal, map[string]Config{})
		if err != nil {
			t.Fatal(err)
		}
		if err := f2(); err != nil {
			t.Fatalf("cmd-gen1 clean detach on same *server above cap = %v, want nil", err)
		}

		// Install brand-new *server instance with the same ID "reuse" and remove cleanly -> nil.
		attachFakeServer(t, registry, dir, cfg2, ScopeGlobal, &fakeReleaseSession{})
		f3, err := registry.PrepareReloadScopeForCommand("ns\x00cmd-new-inst", ScopeGlobal, map[string]Config{})
		if err != nil {
			t.Fatal(err)
		}
		if err := f3(); err != nil {
			t.Fatalf("cmd-new-inst clean detach of new instance above cap = %v, want nil", err)
		}
		if err := registry.Close(); !errors.Is(err, errReleaseFailuresOverflow) {
			t.Fatalf("Close = %v, want fail-closed overflow error", err)
		}
	})

	t.Run("multi_instance_partial_release_success_above_cap", func(t *testing.T) {
		registry, dir := newTestLayeredRegistry(t)
		saturateFailures(t, registry, dir, maxReleaseFailures+2)

		cfgA1 := Config{ID: "serverA", Command: "/bin/true", Args: []string{"a1"}}
		cfgA2 := Config{ID: "serverA", Command: "/bin/true", Args: []string{"a2"}}
		cfgB1 := Config{ID: "serverB", Command: "/bin/true", Args: []string{"b1"}}
		cfgB2 := Config{ID: "serverB", Command: "/bin/true", Args: []string{"b2"}}
		clientA, unblockA := blockingClient(t)
		clientA.closeErr = errors.New("partial link serverA failed above cap")
		clientB := &fakeReleaseSession{} // succeeds cleanly
		srvA := attachFakeServer(t, registry, dir, cfgA1, ScopeGlobal, clientA)
		srvB := attachFakeServer(t, registry, dir, cfgB1, ScopeGlobal, clientB)

		// Single command-less link detaching both srvA (fails) and srvB (succeeds) while cap is full.
		registry.mu.Lock()
		srvA.mu.Lock()
		relA := srvA.takeLocked()
		srvA.mu.Unlock()
		srvB.mu.Lock()
		relB := srvB.takeLocked()
		srvB.mu.Unlock()
		sharedAuto := registry.linkLocked(ScopeGlobal, []release{relA, relB})
		registry.mu.Unlock()

		autoDone := make(chan error, 1)
		go func() { autoDone <- registry.claim(sharedAuto) }()
		select {
		case <-clientA.entered:
		case <-time.After(2 * time.Second):
			t.Fatal("shared autonomous link did not enter close")
		}

		// cmdB touches ONLY serverB (which succeeded in sharedAuto) -> must settle cleanly!
		fB, err := registry.PrepareReloadScopeForCommand("ns\x00cmd-only-B", ScopeGlobal, map[string]Config{
			"serverA": cfgA1,
			"serverB": cfgB2,
		})
		if err != nil {
			t.Fatal(err)
		}
		// cmdA touches serverA (which failed in sharedAuto) -> must fail with serverA's error!
		fA, err := registry.PrepareReloadScopeForCommand("ns\x00cmd-only-A", ScopeGlobal, map[string]Config{
			"serverA": cfgA2,
			"serverB": cfgB2,
		})
		if err != nil {
			t.Fatal(err)
		}

		bDone := make(chan error, 1)
		aDone := make(chan error, 1)
		go func() { bDone <- fB() }()
		go func() { aDone <- fA() }()

		unblockA()
		if err := <-autoDone; err == nil {
			t.Fatal("sharedAuto unexpectedly succeeded")
		}
		if err := <-bDone; err != nil {
			t.Fatalf("cmd-only-B was poisoned by serverA in shared link: %v", err)
		}
		if err := <-aDone; err == nil || !strings.Contains(err.Error(), "partial link serverA failed above cap") {
			t.Fatalf("cmd-only-A = %v, want serverA partial failure", err)
		}
		if err := registry.Close(); !errors.Is(err, errReleaseFailuresOverflow) {
			t.Fatalf("Close = %v, want errReleaseFailuresOverflow", err)
		}
	})

	t.Run("concurrent_reload_and_close_above_cap", func(t *testing.T) {
		registry, dir := newTestLayeredRegistry(t)
		saturateFailures(t, registry, dir, maxReleaseFailures+3)

		cfgA := Config{ID: "serverA", Command: "/bin/true", Args: []string{"a1"}}
		cfgA2 := Config{ID: "serverA", Command: "/bin/true", Args: []string{"a2"}}
		cfgB := Config{ID: "serverB", Command: "/bin/true"}
		clientA, unblockA := blockingClient(t)
		clientA.closeErr = errors.New("concurrent serverA failed above cap")
		clientB := &fakeReleaseSession{}
		attachFakeServer(t, registry, dir, cfgA, ScopeGlobal, clientA)
		attachFakeServer(t, registry, dir, cfgB, ScopeGlobal, clientB)

		autoDone := make(chan error, 1)
		go func() { autoDone <- registry.Stop("serverA", dir) }()
		select {
		case <-clientA.entered:
		case <-time.After(2 * time.Second):
			t.Fatal("autonomous Stop did not enter close")
		}

		fA, err := registry.PrepareReloadScopeForCommand("ns\x00cmd-A", ScopeGlobal, map[string]Config{
			"serverA": cfgA2,
			"serverB": cfgB,
		})
		if err != nil {
			t.Fatal(err)
		}
		fB, err := registry.PrepareReloadScopeForCommand("ns\x00cmd-B", ScopeGlobal, map[string]Config{
			"serverA": cfgA2,
		})
		if err != nil {
			t.Fatal(err)
		}

		aDone := make(chan error, 1)
		bDone := make(chan error, 1)
		closeDone := make(chan error, 1)
		go func() { aDone <- fA() }()
		go func() { bDone <- fB() }()
		go func() { closeDone <- registry.Close() }()

		// None of fA, fB, or Close may settle while clientA is still closing.
		select {
		case err := <-aDone:
			t.Fatalf("fA settled early: %v", err)
		case err := <-bDone:
			t.Fatalf("fB settled early: %v", err)
		case err := <-closeDone:
			t.Fatalf("Close settled early: %v", err)
		case <-time.After(80 * time.Millisecond):
		}

		unblockA()
		if err := <-autoDone; err == nil {
			t.Fatal("autoDone unexpectedly succeeded")
		}
		if err := <-aDone; err == nil || !strings.Contains(err.Error(), "concurrent serverA failed above cap") {
			t.Fatalf("fA = %v, want concurrent serverA failure", err)
		}
		if err := <-bDone; err != nil {
			t.Fatalf("fB (unrelated serverB) = %v, want nil", err)
		}
		if err := <-closeDone; !errors.Is(err, errReleaseFailuresOverflow) {
			t.Fatalf("Close = %v, want errReleaseFailuresOverflow", err)
		}
		if got := clientA.closeCount(); got != 1 {
			t.Fatalf("clientA closed %d times, want 1", got)
		}
		if got := clientB.closeCount(); got != 1 {
			t.Fatalf("clientB closed %d times, want 1", got)
		}
	})

	t.Run("same_command_inflight_link_inherited_above_cap", func(t *testing.T) {
		registry, dir := newTestLayeredRegistry(t)
		saturateFailures(t, registry, dir, maxReleaseFailures+1)

		cfgA := Config{ID: "serverA", Command: "/bin/true"}
		clientA, unblockA := blockingClient(t)
		clientA.closeErr = errors.New("same-command predecessor failed above cap")
		attachFakeServer(t, registry, dir, cfgA, ScopeGlobal, clientA)

		f1, err := registry.PrepareReloadScopeForCommand("ns\x00shared-cmd", ScopeGlobal, map[string]Config{})
		if err != nil {
			t.Fatal(err)
		}
		f1Done := make(chan error, 1)
		go func() { f1Done <- f1() }()
		select {
		case <-clientA.entered:
		case <-time.After(2 * time.Second):
			t.Fatal("f1 did not enter close")
		}

		// Second reload carrying the same commandID+scope while f1 is still in flight inherits f1.
		f2, err := registry.PrepareReloadScopeForCommand("ns\x00shared-cmd", ScopeGlobal, map[string]Config{})
		if err != nil {
			t.Fatal(err)
		}
		f2Done := make(chan error, 1)
		go func() { f2Done <- f2() }()

		unblockA()
		if err := <-f1Done; err == nil || !strings.Contains(err.Error(), "same-command predecessor failed above cap") {
			t.Fatalf("f1 = %v, want same-command error", err)
		}
		if err := <-f2Done; err == nil || !strings.Contains(err.Error(), "same-command predecessor failed above cap") {
			t.Fatalf("f2 = %v, want inherited same-command error above cap", err)
		}
	})
}
