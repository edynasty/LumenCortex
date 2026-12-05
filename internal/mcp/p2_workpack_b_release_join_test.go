package mcp

import (
	"context"
	"encoding/json"
	"errors"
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
// close is unverified cleanup, a later reload of the scope cannot claim completion, Close joins the
// same client once, and no path closes it twice.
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

	if err := registry.ReloadScope(ScopeGlobal, map[string]Config{}); err == nil {
		t.Fatal("a later reload of the scope reported verified completion after a failed release")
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
