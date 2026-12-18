package hostclient

import (
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

// TestWP8R311WorktreesInspectGrantNames documents the client-side grant conjunction;
// the wire-level missing-grant denial is covered in the daemon matrix.
func TestWP8R311WorktreesInspectGrantNames(t *testing.T) {
	caps := hostapi.WP8BaseCapabilities(hostapi.MethodWP8WorktreesInspect, hostapi.Scope{}, "")
	if len(caps) != 2 {
		t.Fatalf("base capabilities = %v, want exactly two", caps)
	}
}
