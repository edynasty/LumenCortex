package main

import (
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

// TestP4WP1AllGrantsExcludeV16 proves the 'all' grants shortcut never hands a client the explicit
// 1.6 terminal/LSP capabilities: they must be granted deliberately by exact name.
func TestP4WP1AllGrantsExcludeV16(t *testing.T) {
	grants := parseGrantsFlag("all")
	for _, explicit := range []string{
		hostapi.CapTerminalAttach, hostapi.CapTerminalStart, hostapi.CapTerminalControl,
		hostapi.CapLSP, hostapi.CapLSPManage,
	} {
		for _, g := range grants {
			if g == explicit {
				t.Fatalf("'all' grants include explicit 1.6 capability %s", explicit)
			}
		}
	}
	// Explicitly named capabilities still parse through.
	named := parseGrantsFlag("terminal.start.v1,lsp.manage.v1")
	if len(named) != 2 || named[0] != "terminal.start.v1" || named[1] != "lsp.manage.v1" {
		t.Fatalf("explicit naming broken: %v", named)
	}
}
