//go:build darwin || linux

package daemon

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
)

func TestSolP3IdleSweepDoesNotCancelLateAdmittedRun(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	var armed atomic.Bool
	var calls atomic.Int32
	pastInventory, resume := make(chan struct{}), make(chan struct{})
	bp := &blockingProvider{started: make(chan struct{}), release: make(chan struct{})}
	d, base, _ := newTestDaemonWithConfig(t, func(cfg *Config) {
		cfg.IdleTimeout = time.Minute
		cfg.IdleSweepInterval = time.Hour
		cfg.ProviderFactory = func(config.ResolvedModel) (protocol.Provider, error) { return bp, nil }
		cfg.Clock = func() time.Time {
			if !armed.Load() {
				return time.Unix(100, 0)
			}
			if calls.Add(1) == 2 {
				close(pastInventory)
				select {
				case <-resume:
				case <-ctx.Done():
				}
			}
			return time.Unix(220, 0)
		}
	})
	m := d.Workspaces()
	client, err := d.Clients().Authenticate(registerAdminClient(t, d, "sol-idle"))
	if err != nil {
		t.Fatal(err)
	}
	view, err := m.Open(ctx, client, makeWorkspaceDir(t, base, "ws"), false)
	if err != nil {
		t.Fatal(err)
	}
	id := view.Workspace.WorkspaceID
	m.mu.Lock()
	eng, sup := m.byID[id].engine, m.byID[id].supervisor
	m.mu.Unlock()
	s, err := eng.NewSession(ctx, runtime.SessionOptions{Goal: "idle review"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Release(client, id, view.AttachmentID); err != nil {
		t.Fatal(err)
	}
	armed.Store(true)
	result := make(chan int, 1)
	go func() { result <- m.SweepIdle(ctx) }()
	defer close(bp.release)
	resumed := false
	defer func() {
		if !resumed {
			close(resume)
		}
	}()
	select {
	case <-pastInventory:
	case <-ctx.Done():
		t.Fatal("sweep did not finish inventory")
	}
	if _, err := sup.Start(ctx, s.ID, runtime.AgentOptions{Input: "hold", Policy: "read-only"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-bp.started:
	case <-ctx.Done():
		t.Fatal("run did not enter the provider")
	}
	close(resume)
	resumed = true
	select {
	case closed := <-result:
		if closed != 0 {
			t.Fatalf("automatic sweep closed workspace containing a newly admitted live run: closures=%d", closed)
		}
	case <-ctx.Done():
		t.Fatal("sweep did not settle")
	}
	if _, ok := sup.ActiveRun(s.ID); !ok {
		t.Fatal("newly admitted run no longer active")
	}
}
