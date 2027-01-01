package daemon

import (
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

func TestDispatchBatchCapacityReservesForeground(t *testing.T) {
	ctx := t.Context()
	f := dispatchHome(t, &goalProvider{}, "managed")
	pool := f.d.workspaces
	client, err := f.d.clients.Authenticate(f.token)
	if err != nil {
		t.Fatal(err)
	}
	binding, err := f.bot.binding(ctx, client, f.start.BindingID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Close(ctx, client, f.workspace, true, func(*runtime.Engine) error { return nil }, func(*runtime.Engine) {}); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Open(ctx, client, t.TempDir(), true); err != nil {
		t.Fatal(err)
	}
	pool.mu.Lock()
	pool.maxWorkspaces = pool.activeWorkspacesLocked() + 2
	pool.mu.Unlock()
	if h, err := pool.dispatchTarget(ctx, client, binding, "cold", true); hostapi.CodeOf(err) != hostapi.CodeCapacityExceeded {
		if h != nil {
			h.release()
		}
		t.Fatal("capacity reserve bypassed", err)
	}
	if _, err = pool.Open(ctx, client, binding.CanonicalPath, true); err != nil || pool.Engines()[f.workspace] == nil {
		t.Fatal("reserved foreground admission failed", err)
	}
}
