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
