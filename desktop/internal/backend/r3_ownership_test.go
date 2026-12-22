package backend

import (
	"context"
	"testing"
)

// Workpack A3 (Part 1 — Cross-project pre-cancelled open):
// A workspace switch whose context is already cancelled MUST fail without switching workspaces.
func TestR3A3_PreCancelledSwitchDoesNotRunCandidateScheduler(t *testing.T) {
	wsA := canonicalDir(t)
	wsB := canonicalDir(t)
	r := openRuntime(t, wsA)
	ctx := context.Background()
	cancelledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := r.OpenWorkspace(cancelledCtx, wsB); err == nil {
		t.Fatal("pre-cancelled OpenWorkspace(wsB) succeeded, want error")
	}
	if r.WorkspacePath() != wsA {
		t.Fatalf("workspace switched to %q despite cancelled context", r.WorkspacePath())
	}
}
