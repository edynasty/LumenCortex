package hostapi

import (
	"slices"
	"testing"
)

// TestWP8R311WorktreesInspectBaseCapabilities proves worktrees.inspect requires both the
// session and file base reads: its plan/conflict projections enumerate workspace paths.
func TestWP8R311WorktreesInspectBaseCapabilities(t *testing.T) {
	caps := WP8BaseCapabilities(MethodWP8WorktreesInspect, Scope{WorkspaceID: "ws", SessionID: "s"}, "")
	if !slices.Contains(caps, CapSessionsRead) || !slices.Contains(caps, CapFilesRead) {
		t.Fatalf("worktrees.inspect base capabilities = %v, want sessions.read + files.read", caps)
	}
}
