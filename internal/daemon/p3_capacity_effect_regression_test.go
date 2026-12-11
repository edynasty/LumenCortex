//go:build darwin || linux

package daemon

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestSolP3OpenDoesNotClaimPreEffectAfterEviction(t *testing.T) {
	ctx := context.Background()
	var heap atomic.Uint64
	d, base, _ := newTestDaemonWithConfig(t, func(cfg *Config) {
		cfg.MaxMemoryBytes = 100
		cfg.PerWorkspaceMemoryBytes = 10
		cfg.MemoryUsage = heap.Load
	})
	m := d.Workspaces()
	c, err := d.Clients().Authenticate(registerAdminClient(t, d, "sol-capacity"))
	if err != nil {
		t.Fatal(err)
	}
	view, err := m.Open(ctx, c, makeWorkspaceDir(t, base, "evicted"), false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Release(c, view.Workspace.WorkspaceID, view.AttachmentID); err != nil {
		t.Fatal(err)
	}
	heap.Store(100)
	if _, err = m.Open(ctx, c, makeWorkspaceDir(t, base, "refused"), false); err == nil {
		t.Fatal("expected an explicit admission result for exhausted budget")
	}
	_, _, lookupErr := m.ResolveWorkspace(view.Workspace.WorkspaceID)
	var pre *preEffectError
	if hostapi.CodeOf(lookupErr) == hostapi.CodeNotFound && errors.As(err, &pre) {
		t.Fatalf("Open was classified pre-effect after closing another workspace: %v", err)
	}
}
