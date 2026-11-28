package backend

import (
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
