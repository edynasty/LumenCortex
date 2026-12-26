//go:build unix

package acp

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/debugger/dapfake"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

func TestFakeDAPAdapterHelper(t *testing.T) {
	served, err := dapfake.ServeIfSelected()
	if err != nil {
		t.Fatal(err)
	}
	if !served {
		t.Skip("only runs as a DAP child")
	}
	os.Exit(0)
}

func TestRebindRetainsRunningDebuggerUntilTrustIsLost(t *testing.T) {
	isolatedHome(t)
	if runtime.GOOS == "linux" {
		path := os.Getenv("LC_TEST_SANDBOX_BWRAP")
		if path == "" {
			t.Skip("Linux DAP tests require a caller-isolated bubblewrap")
		}
		t.Setenv("LCX_EVAL_BUBBLEWRAP", path)
		t.Setenv("LCX_EVAL_REQUIRE_CALLER_ISOLATION", "true")
	}
	ctx := t.Context()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path, err := dapfake.WriteConfig(root, dapfake.Config{})
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	args, err := json.Marshal(dapfake.Args(path))
	if err != nil {
		t.Fatal(err)
	}
	setConfig(t, fmt.Sprintf(`{"model":"local/m","providers":{"local":{"models":{"m":{}}}},"features":{"dap":"on-demand"},"trustedWorkspaces":[%q],"dap":{"discover":false,"adapters":[{"id":"fixture","command":%q,"args":%s}]}}`, root, exe, args))
	s := &server{connection: &connection{out: make(chan map[string]any, 32)}, sessions: make(map[string]*binding), workspaces: make(map[string]*workspace), diagnostics: io.Discard}
	t.Cleanup(func() {
		if err := s.close(); err != nil {
			t.Error(err)
		}
	})
	w, problem := s.workspace(root)
	if problem != nil {
		t.Fatal(problem)
	}
	e, problem := w.open(ctx, nil)
	if problem != nil {
		t.Fatal(problem)
	}
	session, err := e.NewSession(ctx, lcx.SessionOptions{Goal: "debug"})
	if err != nil {
		t.Fatal(err)
	}
	bind := func(method string) {
		t.Helper()
		if problem := s.bind(ctx, frame{Method: method}, params{Cwd: root, ID: session.ID}); problem != nil {
			t.Fatal(problem)
		}
	}
	bind("session/resume")
	if len(e.DebugAdapters()) != 0 {
		t.Fatal("resume alone initialized a debugger")
	}
	if problem := s.debugCommand(ctx, s.sessions[session.ID], "on", &strings.Builder{}); problem != nil {
		t.Fatal(problem)
	}
	snap, err := e.DebugStart(ctx, lcx.DebugStartOptions{SessionID: session.ID, AdapterID: "fixture", Program: path})
	if err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"session/load", "session/resume"} {
		bind(method)
		if live, err := e.DebugSessions(ctx, session.ID); err != nil || len(live) != 1 || live[0].ID != snap.ID {
			t.Fatalf("%s dropped or replaced the live adapter: %+v %v", method, live, err)
		}
	}
	setConfig(t, `{"model":"local/m","providers":{"local":{"models":{"m":{}}}},"features":{"dap":"on-demand"}}`)
	bind("session/load")
	if _, err := e.DebugSessions(ctx, session.ID); !errors.Is(err, lcx.ErrDebugDisabled) {
		t.Fatalf("untrusted rebind retained debugging access: %v", err)
	}
}
