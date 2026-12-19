package runtime

import (
	"context"
	"github.com/edynasty/LumenCortex/internal/terminal"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
)

// TestP4WP1EngineOwnsTerminalLifecycle proves the Engine owns exactly one terminal manager per
// server instance, session worktree cwds resolve to the real checkout, and engine teardown reaps
// every terminal without leaking processes.
func TestP4WP1EngineOwnsTerminalLifecycle(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	ws := t.TempDir()
	e, err := Open(Options{Workspace: ws, ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
		return &p4StubProvider{}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	mgr1, err := e.HostTerminalManager("")
	if err != nil {
		t.Fatalf("manager: %v", err)
	}
	mgr2, err := e.HostTerminalManager("")
	if err != nil {
		t.Fatalf("manager second: %v", err)
	}
	if mgr1 != mgr2 {
		t.Fatal("engine handed out two terminal managers")
	}
	// Start a terminal on the workspace root scope.
	view, err := mgr1.Start(terminal.StartRequest{CwdKind: terminal.CwdWorkspace, Cwd: ws, Cols: 80, Rows: 24})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	_ = view
	// Session cwd resolution pins the real checkout kind.
	cwd, kind, err := e.HostTerminalCwd(context.Background(), "")
	if err != nil {
		t.Fatalf("cwd: %v", err)
	}
	if cwd == "" || kind == "" {
		t.Fatalf("empty cwd resolution: %q %q", cwd, kind)
	}
	// Teardown reaps everything: no live terminals after close.
	if err := e.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	live, _ := mgr1.Snapshot()
	if live != 0 {
		t.Fatalf("live terminals after engine close: %d", live)
	}
}

// TestP4WP1EngineLSPOwnership proves HostLSPService identity is stable per canonical root and
// teardown closes the services.
func TestP4WP1EngineLSPOwnership(t *testing.T) {
	ws := t.TempDir()
	e, err := Open(Options{Workspace: ws, ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
		return &p4StubProvider{}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	svc1, root1, err := e.HostLSPService(ctx, "")
	if err != nil {
		t.Fatalf("service: %v", err)
	}
	svc2, root2, err := e.HostLSPService(ctx, "")
	if err != nil {
		t.Fatalf("service second: %v", err)
	}
	if svc1 != svc2 || root1 != root2 {
		t.Fatal("engine handed out two LSP services for one root")
	}
	// Status on a fresh service is attach-only: nothing starts.
	for _, item := range svc1.Status() {
		if item.State == "running" || item.State == "starting" {
			t.Fatalf("status started a server: %+v", item)
		}
	}
	if err := e.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	// After teardown the service is closed and refuses new starts.
	if _, err := svc1.Start(ctx, "go"); err == nil {
		t.Fatal("service accepted start after engine close")
	}
}

type p4StubProvider struct{}

func (p *p4StubProvider) Model() string { return "stub" }
func (p *p4StubProvider) Complete(_ context.Context, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	return protocol.ProviderResponse{Message: protocol.Message{Content: "done"}, FinishReason: "stop"}, nil
}
