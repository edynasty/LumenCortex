//go:build darwin || linux

package daemon

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

func TestRevocationReleasesOnlyTheRevokedClientsAttachments(t *testing.T) {
	now := time.Unix(100, 0)
	d, base, _ := newTestDaemonWithConfig(t, func(cfg *Config) {
		cfg.IdleTimeout, cfg.IdleSweepInterval = time.Minute, time.Hour
		cfg.Clock = func() time.Time { return now }
	})
	ctx, pool := t.Context(), d.Workspaces()
	client := func(id string) *AuthenticatedClient {
		c, err := d.Clients().Authenticate(registerAdminClient(t, d, id))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	old, other := client("retired"), client("retained")
	shared, alone := makeWorkspaceDir(t, base, "shared"), makeWorkspaceDir(t, base, "alone")
	open := func(c *AuthenticatedClient, path string) <-chan struct{} {
		v, err := pool.Open(ctx, c, path, false)
		if err != nil {
			t.Fatal(err)
		}
		closed, err := pool.CheckAttachment(c.ClientID, v.Workspace.WorkspaceID, v.AttachmentID)
		if err != nil {
			t.Fatal(err)
		}
		return closed
	}
	kept := open(other, shared)
	lost := []<-chan struct{}{open(old, shared), open(old, alone), open(old, alone)}
	if err := d.Clients().Revoke(old.ClientID); err != nil {
		t.Fatal(err)
	}
	for _, ch := range lost {
		select {
		case <-ch:
		default:
			t.Fatal("revoked attachment still pins its workspace")
		}
	}
	// An IPC request that passed admission before revocation can still reach
	// Open after the sweep, including on a workspace another client is using.
	for _, path := range []string{shared, alone} {
		if v, err := pool.Open(ctx, old, path, true); err == nil || v.AttachmentID != "" {
			t.Fatal("late open attached a revoked client")
		}
	}
	now = now.Add(time.Minute)
	if n := pool.SweepIdle(ctx); n != 1 {
		t.Fatalf("reaped %d workspaces, want only the unshared one", n)
	}
	select {
	case <-kept:
		t.Fatal("revocation released another client's attachment")
	default:
	}
}

func TestRevocationDuringWorkspaceOpenLeavesAnIdleEngine(t *testing.T) {
	now := time.Unix(100, 0)
	var revoke func() error
	d, base, _ := newTestDaemonWithConfig(t, func(cfg *Config) {
		cfg.IdleTimeout, cfg.IdleSweepInterval = time.Minute, time.Hour
		cfg.Clock = func() time.Time { return now }
		cfg.OpenEngine = func(ctx context.Context, path string) (*runtime.Engine, error) {
			if err := revoke(); err != nil {
				t.Fatal(err)
			}
			return runtime.OpenContext(ctx, runtime.Options{Workspace: path, ProviderFactory: cfg.ProviderFactory, DeferScheduler: true})
		}
	})
	client, err := d.Clients().Authenticate(registerAdminClient(t, d, "opening"))
	if err != nil {
		t.Fatal(err)
	}
	revoke = func() error { return d.Clients().Revoke(client.ClientID) }
	pool := d.Workspaces()
	if v, err := pool.Open(t.Context(), client, makeWorkspaceDir(t, base, "target"), true); err == nil || v.AttachmentID != "" {
		t.Fatal("an open spanning the revocation attached the retired client")
	}
	now = now.Add(time.Minute)
	if pool.SweepIdle(t.Context()) != 1 {
		t.Fatal("the revoked opener pinned the new engine")
	}
}

func TestEngineReferencePinsExactInstanceAndRestartsIdleClock(t *testing.T) {
	now := time.Unix(100, 0)
	d, base, _ := newTestDaemonWithConfig(t, func(cfg *Config) {
		cfg.IdleTimeout, cfg.IdleSweepInterval = time.Minute, time.Hour
		cfg.Clock = func() time.Time { return now }
	})
	ctx, pool := t.Context(), d.Workspaces()
	client, err := d.Clients().Authenticate(registerAdminClient(t, d, "lease"))
	if err != nil {
		t.Fatal(err)
	}
	path := makeWorkspaceDir(t, base, "project")
	open := func() (string, string, string) {
		v, err := pool.Open(ctx, client, path, false)
		if err != nil {
			t.Fatal(err)
		}
		id := v.Workspace.WorkspaceID
		return id, pool.Engines()[id].StateInfo().DBIncarnation, v.AttachmentID
	}
	id, db, att := open()
	if _, err := pool.acquireReference(client, id, "other", "turn"); hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatal(err)
	}
	ref, err := pool.acquireReference(client, id, db, "turn")
	if err != nil {
		t.Fatal(err)
	}
	defer ref.release()
	if _, err := pool.Release(client, id, att); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Minute)
	if pool.SweepIdle(ctx) != 0 {
		t.Fatal("evicted referenced workspace")
	}
	pool.SetQuiescing(true)
	if pool.canStopIdle(ctx) {
		t.Fatal("reference disappeared from drain inventory")
	}
	if _, err := pool.acquireReference(client, id, db, "late"); hostapi.CodeOf(err) != hostapi.CodeServerDraining {
		t.Fatal(err)
	}
	pool.SetQuiescing(false)
	if _, err := pool.Close(ctx, client, id, true, nil, nil); hostapi.CodeOf(err) != hostapi.CodeLeaseConflict {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(ref.release)
	}
	wg.Wait()
	if pool.SweepIdle(ctx) != 0 {
		t.Fatal("idle interval started before release")
	}
	now = now.Add(time.Minute)
	if pool.SweepIdle(ctx) != 1 {
		t.Fatal("workspace did not return to ordinary idle reclamation")
	}
	_, _, att = open()
	next, err := pool.acquireReference(client, id, db, "next")
	if err != nil {
		t.Fatal(err)
	}
	defer next.release()
	if _, err := pool.Release(client, id, att); err != nil {
		t.Fatal(err)
	}
	ref.release()
	now = now.Add(time.Minute)
	if next.entry == ref.entry || pool.SweepIdle(ctx) != 0 {
		t.Fatal("stale release affected new instance")
	}
}

// Both targets are selected before the first close. Borrow the second after
// selection, while the reaper is unlocked, to exercise its final seal.
func TestEngineReferenceAfterIdleSelection(t *testing.T) {
	now := time.Unix(100, 0)
	d, base, _ := newTestDaemonWithConfig(t, func(c *Config) {
		c.IdleTimeout, c.IdleSweepInterval = time.Minute, time.Hour
		c.Clock = func() time.Time { return now }
	})
	ctx, m := t.Context(), d.Workspaces()
	c, err := d.Clients().Authenticate(registerAdminClient(t, d, "candidate"))
	if err != nil {
		t.Fatal(err)
	}
	var id string
	for _, dir := range []string{"older", "younger"} {
		v, err := m.Open(ctx, c, makeWorkspaceDir(t, base, dir), false)
		if err != nil {
			t.Fatal(err)
		}
		id = v.Workspace.WorkspaceID
		if _, err := m.Release(c, id, v.AttachmentID); err != nil {
			t.Fatal(err)
		}
		now = now.Add(time.Minute)
	}
	inc := m.Engines()[id].StateInfo().DBIncarnation
	var lease *engineReference
	m.observeIdleShutdown = func(closed string, _ runtime.ShutdownResult, _ error) {
		if closed != id {
			lease, err = m.acquireReference(c, id, inc, "late")
		}
	}
	closed := m.SweepIdle(ctx)
	if lease != nil {
		defer lease.release()
	}
	if err != nil || lease == nil || closed != 1 || m.Engines()[id] == nil {
		t.Fatalf("idle sealed after borrow: closed=%d, err=%v", closed, err)
	}
}

func TestEngineReferenceBeatsLateCloseAndJoinsStop(t *testing.T) {
	d, base, _ := newTestDaemonWithConfig(t, nil)
	c, err := d.Clients().Authenticate(registerAdminClient(t, d, "close"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, m := t.Context(), d.Workspaces()
	v, err := m.Open(ctx, c, makeWorkspaceDir(t, base, "target"), false)
	if err != nil {
		t.Fatal(err)
	}
	id := v.Workspace.WorkspaceID
	var ref *engineReference
	var proved bool
	_, err = m.Close(ctx, c, id, true, func(e *runtime.Engine) error {
		var err error
		ref, err = m.acquireReference(c, id, e.StateInfo().DBIncarnation, "owner")
		return err
	}, func(*runtime.Engine) { proved = true })
	if ref != nil {
		defer ref.release()
	}
	if hostapi.CodeOf(err) != hostapi.CodeLeaseConflict || !proved || m.Engines()[id] == nil {
		t.Fatalf("late conflict: %v proven=%v", err, proved)
	}
	stopped := make(chan error, 1)
	go func() { stopped <- d.Shutdown(context.Background()) }()
	select {
	case <-ref.revoked:
	case <-time.After(5 * time.Second):
		t.Fatal("no revoke on drain")
	}
	select {
	case <-stopped:
		t.Fatal("shutdown did not join reference")
	default:
	}
	ref.release()
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("drain stuck after release")
	}
}
