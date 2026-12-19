package daemon

import (
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

// TestP4WP1AuthNormalizeGrants proves the daemon client registry accepts all five explicit 1.6
// capabilities as grants (they are daemon-grantable, not embedded-only).
func TestP4WP1AuthNormalizeGrants(t *testing.T) {
	all := []string{
		hostapi.CapTerminalStart, hostapi.CapTerminalControl, hostapi.CapTerminalAttach,
		hostapi.CapLSP, hostapi.CapLSPManage,
	}
	out, err := normalizeGrants(all)
	if err != nil {
		t.Fatalf("normalizeGrants refused explicit 1.6 capabilities: %v", err)
	}
	if len(out) != 5 {
		t.Fatalf("normalizeGrants dropped capabilities: %v", out)
	}
}
