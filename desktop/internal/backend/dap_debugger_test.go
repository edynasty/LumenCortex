package backend

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestProgramDebugFrameSourceMapsWorkspaceAndWorktree(t *testing.T) {
	useConfigDir(t)
	r, workspace := worktreeRuntime(t)
	ctx := t.Context()
	local, err := r.CreateSession(ctx, "debug in the workspace")
	if err != nil {
		t.Fatal(err)
	}
	worktree, identity := worktreeSession(t, r, "debug in a separate worktree")
	for _, tc := range []struct {
		name, session, path string
		want                ProgramDebugFrameSource
	}{
		{"worktree frame", worktree.ID, filepath.Join(identity.Path, "src", "main.go"), ProgramDebugFrameSource{Name: "main.go", Path: "src/main.go"}},
		{"project frame", local.ID, filepath.Join(workspace, "src", "main.go"), ProgramDebugFrameSource{Name: "main.go", Path: "src/main.go"}},
		{"another checkout", worktree.ID, filepath.Join(workspace, "src", "main.go"), ProgramDebugFrameSource{Name: "main.go", OutsideCheckout: true}},
		{"sibling with same prefix", local.ID, filepath.Join(workspace+"-other", "main.go"), ProgramDebugFrameSource{Name: "main.go", OutsideCheckout: true}},
		{"not resolved by debugger", local.ID, "src/main.go", ProgramDebugFrameSource{Name: "main.go", OutsideCheckout: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, err := sessionCheckoutRoot(ctx, r.engine, tc.session)
			if err != nil {
				t.Fatal(err)
			}
			if got := debugFrameSource(root, tc.path, tc.path); got != tc.want {
				t.Fatalf("frame source = %+v, want %+v", got, tc.want)
			}
		})
	}
	if runtime.GOOS == "darwin" {
		want := ProgramDebugFrameSource{Name: "main.go", Path: "main.go"}
		if got := debugFrameSource("/private/var/checkout", "main.go", "/var/checkout/main.go"); got != want {
			t.Fatalf("alternate macOS path = %+v, want %+v", got, want)
		}
	}
}

func TestDebugHostConfigurationRejectsAmbiguousInput(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct{ name, body string }{
		{"unknown authority field", `{"adapters":[],"grant":true}`},
		{"concatenated documents", `{"adapters":[]} {"adapters":[]}`},
		{"oversized", strings.Repeat(" ", 65537)},
		{"invalid JSON", `{"adapters":`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, "debug.json")
			if err := os.WriteFile(path, []byte(tc.body), 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("LCX_DEBUG_CONFIG", path)
			if _, err := debugOptions(); err == nil {
				t.Fatal("ambiguous host authority accepted")
			}
		})
	}
	t.Setenv("LCX_DEBUG_CONFIG", "debug.json")
	if _, err := debugOptions(); err == nil {
		t.Fatal("relative host path accepted")
	}
}
func TestDebugHostConfigurationPreservesExplicitCatalog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "debug.json")
	if err := os.WriteFile(path, []byte(`{"adapters":[{"id":"c","language":"C","command":"/host/lldb-dap","launch":{"disableASLR":false}}],"maxSessions":2}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LCX_DEBUG_CONFIG", path)
	options, err := debugOptions()
	if err != nil {
		t.Fatal(err)
	}
	if options.MaxSessions != 2 || len(options.Adapters) != 1 || options.Adapters[0].Command != "/host/lldb-dap" || options.Adapters[0].Launch["disableASLR"] != false {
		t.Fatalf("catalog changed: %+v", options)
	}
}

// TestStopReasonReportsWhatCoreDid pins HB-08: the stop's reason comes from the cleanup Core ran, so
// a detach the adapter did not answer in time reads "killed" rather than the "detached" that was asked.
func TestStopReasonReportsWhatCoreDid(t *testing.T) {
	for _, tc := range []struct {
		cleanup   string
		terminate bool
		want      string
	}{
		{"disconnect", true, "terminated"},
		{"disconnect", false, "detached"},
		{"detach", true, "detached"},
		{"kill", false, "killed"},
		{"kill", true, "killed"},
	} {
		if got := stopReason(tc.cleanup, tc.terminate); got != tc.want {
			t.Errorf("stopReason(%q, %v) = %q, want %q", tc.cleanup, tc.terminate, got, tc.want)
		}
	}
}

// TestProgramDebugHostFollowsTheSettingAtOpen pins module-4-debug DESIGN §3.1: the discovery setting
// takes effect when a project opens (Core builds its debugger then), LCX_DEBUG_CONFIG wins over it,
// and the host reports which of the two the open project used.
func TestProgramDebugHostFollowsTheSettingAtOpen(t *testing.T) {
	writeFile(t, useConfigDir(t), `{"model": "test/a", "providers": {"test": {"models": {"a": {"modelID": "upstream-a"}}}}}`)
	t.Setenv("LCX_DEBUG_CONFIG", "")
	r := New()
	t.Cleanup(func() { r.Close() })
	workspace := t.TempDir()
	open := func() {
		t.Helper()
		if _, err := r.OpenWorkspace(context.Background(), workspace); err != nil {
			t.Fatal(err)
		}
	}
	if host := r.ProgramDebugHost(); host.Source != "" || len(host.Adapters) != 0 || host.Adapters == nil {
		t.Fatalf("no project: %+v", host)
	}
	open()
	if host := r.ProgramDebugHost(); host.Source != "" || host.Discover || len(host.Adapters) != 0 {
		t.Fatalf("setting off: %+v", host)
	}

	r.SetProgramDebugDiscovery(true)
	if host := r.ProgramDebugHost(); !host.Discover || host.Source != "" || len(host.Adapters) != 0 {
		t.Fatalf("setting on, project not reopened: %+v", host)
	}
	open()
	host := r.ProgramDebugHost()
	ids := map[string]bool{}
	for _, adapter := range host.Adapters {
		ids[adapter.ID] = adapter.Preset && (adapter.Available || adapter.Reason != "")
	}
	if host.Source != DebugSourceSetting || host.Environment || !ids["lldb"] || !ids["delve"] || !ids["debugpy"] || !ids["js-debug"] {
		t.Fatalf("setting on, reopened: %+v", host)
	}

	path := filepath.Join(t.TempDir(), "debug.json")
	// Core checks that the adapter's command exists; nothing is launched.
	if err := os.WriteFile(path, []byte(`{"adapters":[{"id":"c","language":"C","command":"/usr/bin/true"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LCX_DEBUG_CONFIG", path)
	open()
	if host := r.ProgramDebugHost(); host.Source != DebugSourceEnvironment || !host.Environment || len(host.Adapters) != 1 || host.Adapters[0].ID != "c" {
		t.Fatalf("environment wins: %+v", host)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if host := r.ProgramDebugHost(); host.Source != "" || len(host.Adapters) != 0 {
		t.Fatalf("closed: %+v", host)
	}
}

// A changed debugger setting is applied by reopening the project only while nothing runs (WS-01 /
// HB-D01 with module-4-debug §3.1): with a run active the reopen keeps the engine, so the run goes on
// and the setting waits; once the run has ended the same reopen rebuilds the engine with it.
func TestReopenAppliesTheDebugSettingOnlyWithoutARun(t *testing.T) {
	t.Setenv("LCX_DEBUG_CONFIG", "")
	workspace := setupGitWorkspace(t)
	block := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(block) }) }
	t.Cleanup(unblock)
	r := openChecksWorkspace(t, workspace, func(w http.ResponseWriter, req *http.Request) {
		select {
		case <-block:
			replyText(w, "done")
		case <-req.Context().Done():
		}
	})
	ctx := context.Background()
	session, err := r.CreateSession(ctx, "running")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.StartAgent(ctx, session.ID, AgentConfig{MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); !r.supervisor.Active(session.ID); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the run never became active")
		}
	}
	generation := r.Generation()
	r.SetProgramDebugDiscovery(true)
	if _, err := r.OpenWorkspace(ctx, workspace); err != nil {
		t.Fatal(err)
	}
	if r.Generation() != generation || !r.supervisor.Active(session.ID) || r.ProgramDebugHost().Source != "" {
		t.Fatalf("a reopen with a run active replaced the engine (generation %d -> %d, active %v, source %q)",
			generation, r.Generation(), r.supervisor.Active(session.ID), r.ProgramDebugHost().Source)
	}
	unblock()
	waitSessionsIdle(t, r, session.ID)
	if _, err := r.OpenWorkspace(ctx, workspace); err != nil {
		t.Fatal(err)
	}
	if r.Generation() == generation || r.ProgramDebugHost().Source != DebugSourceSetting {
		t.Fatalf("the reopen after the run did not apply the setting: generation %d, source %q", r.Generation(), r.ProgramDebugHost().Source)
	}
	if got, err := r.GetSession(ctx, session.ID); err != nil || got.Status != "completed" {
		t.Fatalf("the session after the rebuild: %+v %v", got, err)
	}
}
