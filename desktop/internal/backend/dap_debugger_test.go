package backend

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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
