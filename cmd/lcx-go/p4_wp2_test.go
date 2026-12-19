package main

import (
	"slices"
	"testing"
)

// TestP4WP2ContractAllGrants proves the implicit "all" grant set never opts a client into any of
// the eighteen 1.6 explicit capabilities (thirteen added plus five promoted placeholders); each
// one is grantable only by its exact name.
func TestP4WP2ContractAllGrants(t *testing.T) {
	explicit := []string{
		"terminal.start.v1", "terminal.control.v1", "lsp.manage.v1",
		"debug.dap.control.v1", "debug.dap.evaluate.v1", "debug.dap.admin.v1",
		"debug.agent.read.v1", "debug.agent.control.v1", "debug.agent.start.v1",
		"mcp.live.read.v1", "mcp.live.manage.v1",
		"sessions.import.read.v1", "sessions.import.write.v1",
		"terminal.attach.v1", "lsp.v1", "debug.dap.v1", "plugins.manage.v1", "plugins.declarative.v1",
	}
	if len(explicit) != 18 {
		t.Fatalf("the 1.6 explicit set must pin 18 literals, got %d", len(explicit))
	}
	all := parseGrantsFlag("all")
	for _, name := range explicit {
		if slices.Contains(all, name) {
			t.Errorf("parseGrantsFlag(all) must not implicitly grant %s", name)
		}
		if got := parseGrantsFlag(name); !slices.Equal(got, []string{name}) {
			t.Errorf("parseGrantsFlag(%s) = %v, want exact singleton", name, got)
		}
	}
}
