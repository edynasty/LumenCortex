package host_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
)

// scripted is a provider whose every Complete call runs fn. It counts calls, so a test can prove a
// duplicate command did not start a second run.
type scripted struct {
	calls atomic.Int64
	fn    func(ctx context.Context, n int64, req protocol.ProviderRequest) (protocol.ProviderResponse, error)
}

func (p *scripted) Model() string { return "scripted" }

func (p *scripted) Complete(ctx context.Context, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	return p.fn(ctx, p.calls.Add(1), req)
}

func answer(text string) *scripted {
	return &scripted{fn: func(context.Context, int64, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		return protocol.ProviderResponse{Message: protocol.Message{Content: text}, FinishReason: "stop"}, nil
	}}
}

// blocking answers only after release is closed or the run's context ends; started is closed by the
// first call, so a test knows the run is executing.
func blocking() (p *scripted, started, release chan struct{}) {
	started, release = make(chan struct{}), make(chan struct{})
	var once sync.Once
	p = &scripted{fn: func(ctx context.Context, _ int64, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		once.Do(func() { close(started) })
		select {
		case <-release:
			return protocol.ProviderResponse{Message: protocol.Message{Content: "released"}, FinishReason: "stop"}, nil
		case <-ctx.Done():
			return protocol.ProviderResponse{}, ctx.Err()
		}
	}}
	return p, started, release
}

// Isolate both Host test packages before any fixture sets a private OMP root.
func TestMain(m *testing.M) {
	os.Unsetenv("PI_CODING_AGENT_DIR")
	code := m.Run()
	host.CleanupTestArtifacts()
	os.Exit(code)
}

type harness struct {
	t          testing.TB
	workspace  string
	engine     *runtime.Engine
	supervisor *runtime.RunSupervisor
	server     *host.Embedded
	client     *hostclient.Client
	provider   *scripted
}

type harnessOptions struct {
	trusted bool
	git     bool
	checks  string // workspace lumencortex.json "checks" value (needs trusted + git)
	grants  []string
}

// newHarness opens a real Engine on a temporary workspace with a hermetic home and a one-model catalog
// whose provider is p, then serves it through the Embedded adapter and dials it with the v1 client.
func newHarness(t testing.TB, p *scripted, o harnessOptions) *harness {
	t.Helper()
	home := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(home); err == nil {
		home = resolved
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "xdg-state"))
	for _, name := range []string{"LCX_MODEL", "LCX_ENDPOINT", "LCX_BASE_URL", "LCX_API_KEY", "LCX_REASONING_FORMAT"} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	workspace := filepath.Join(home, "ws")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "README.md"), []byte("hello host\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if o.git {
		if _, err := exec.LookPath("git"); err != nil {
			t.Skip("git not installed")
		}
		for _, args := range [][]string{{"init", "-q"}, {"config", "user.email", "t@example.com"}, {"config", "user.name", "T"}, {"add", "README.md"}, {"commit", "-qm", "base"}} {
			cmd := exec.Command("git", args...)
			cmd.Dir = workspace
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v: %s", args, err, out)
			}
		}
	}
	if o.checks != "" {
		if err := os.WriteFile(filepath.Join(workspace, config.FileName), []byte(`{"checks": `+o.checks+`}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	trust := ""
	if o.trusted {
		raw, _ := json.Marshal(workspace)
		trust = `"trustedWorkspaces": [` + string(raw) + `], `
	}
	doc := `{` + trust + `"model": "test/m0", "providers": {"test": {"settings": {"baseURL": "http://127.0.0.1:9/v1"}, "models": {"m0": {"modelID": "m0"}, "no-tools": {"toolCalling": false}}}}}`
	if err := os.MkdirAll(filepath.Join(home, "xdg", "lumencortex"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "xdg", "lumencortex", config.FileName), []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	if p == nil {
		p = answer("done")
	}
	engine, err := runtime.Open(runtime.Options{Workspace: workspace, ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) { return p, nil }})
	if err != nil {
		t.Fatal(err)
	}
	supervisor, err := runtime.NewRunSupervisor(engine)
	if err != nil {
		engine.Close()
		t.Fatal(err)
	}
	server, err := host.NewEmbedded(host.Config{Engine: engine, Supervisor: supervisor, Principal: host.Principal{Name: "desktop-test"}, Grants: o.grants})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		server.Close()
		supervisor.Close()
		engine.Close()
	})
	client, err := hostclient.Dial(context.Background(), server, "host-test", "0")
	if err != nil {
		t.Fatal(err)
	}
	return &harness{t: t, workspace: workspace, engine: engine, supervisor: supervisor, server: server, client: client, provider: p}
}

// newTransport gives a version probe its own logical transport on the same workspace.
func (h *harness) newTransport(t *testing.T) *host.Embedded {
	t.Helper()
	server, err := host.NewEmbedded(host.Config{Engine: h.engine, Supervisor: h.supervisor, Principal: host.Principal{Name: "desktop-test"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	return server
}

func (h *harness) session(goal string) hostapi.SessionView {
	h.t.Helper()
	v, err := h.client.CreateSession(context.Background(), hostapi.CreateSessionRequest{Scope: h.client.Workspace(), Goal: goal})
	if err != nil {
		h.t.Fatal(err)
	}
	return v
}

func (h *harness) start(sessionID, commandID string) (hostapi.CommandReceipt, error) {
	return h.client.StartExecution(context.Background(), hostapi.StartExecutionRequest{
		CommandNamespace: h.client.Handshake().CommandNamespace, CommandID: commandID, Scope: h.client.Session(sessionID),
		Policy: hostapi.PolicyReadOnly,
	})
}

// settle polls the command's receipt until it is settled.
func (h *harness) settle(r hostapi.CommandReceipt) hostapi.CommandReceipt {
	h.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		got, err := h.client.CommandReceipt(context.Background(), hostapi.ReceiptRequest{Scope: h.client.Workspace(), CommandNamespace: r.CommandNamespace, CommandID: r.CommandID})
		if err != nil {
			h.t.Fatal(err)
		}
		if got.Phase == hostapi.PhaseSettled {
			return got
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("receipt never settled: %+v", got)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// raw calls the server with an arbitrary encoded request, bypassing the typed client.
func (h *harness) raw(method, body string) (json.RawMessage, *hostapi.Error) {
	out, err := h.server.Call(context.Background(), method, json.RawMessage(body))
	if err == nil {
		return out, nil
	}
	var e *hostapi.Error
	if !errors.As(err, &e) {
		h.t.Fatalf("%s returned a non-contract error %T: %v", method, err, err)
	}
	return nil, e
}

func codeOf(t *testing.T, err error) hostapi.Code {
	t.Helper()
	if err == nil {
		t.Fatal("expected an error")
	}
	var e *hostapi.Error
	if !errors.As(err, &e) {
		t.Fatalf("error %T is not a contract error: %v", err, err)
	}
	return e.Code
}

func wsScope(h *harness) string {
	raw, _ := json.Marshal(h.client.Workspace())
	return string(raw)
}

func sessScope(h *harness, id string) string {
	raw, _ := json.Marshal(h.client.Session(id))
	return string(raw)
}

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

var _ = fmt.Sprintf
var _ = strings.Contains
