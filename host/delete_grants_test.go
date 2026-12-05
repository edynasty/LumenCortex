package host

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

func TestHostDeleteGrantLinearization(t *testing.T) {
	for _, admitted := range []bool{false, true} {
		name := "replacement wins"
		if admitted {
			name = "admitted delete drains"
		}
		t.Run(name, func(t *testing.T) {
			f := newLinearFixture(t)
			id := f.session(name)
			ctx, cancel := context.WithTimeout(context.Background(), 2*linearBound)
			defer cancel()
			g, err := f.h.gate.Capture(hostapi.CapSessionsDelete)
			if err != nil {
				t.Fatal(err)
			}
			scope := hostapi.Scope{WorkspaceID: f.h.WorkspaceID(), SessionID: id}
			guard, err := f.env().mutationGuard(context.WithValue(ctx, callGrantKey{}, g), hostapi.CapSessionsDelete, scope, true)
			if err != nil {
				t.Fatal(err)
			}
			remaining := allBut(hostapi.CapSessionsDelete)
			if !admitted {
				f.h.SetGrants(remaining)
				_, err := f.engine.DeleteHostSession(ctx, id, runtime.WorktreeCleanup{}, guard)
				if hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
					t.Fatalf("delete under a replaced grant: %v", err)
				}
				if _, _, err := f.engine.Session(ctx, id); err != nil {
					t.Fatalf("the refused delete changed the session: %v", err)
				}
				return
			}

			entered, enter := f.barrier()
			proceed, release := f.barrier()
			defer release()
			var fenced atomic.Bool
			deleted := make(chan linearOutcome, 1)
			go func() {
				t0 := time.Now()
				_, err := f.engine.DeleteHostSession(ctx, id, runtime.WorktreeCleanup{}, func(c context.Context, effect func() error) error {
					return guard(c, func() error {
						enter()
						<-proceed
						if err := effect(); err != nil {
							return err
						}
						fenced.Store(errors.Is(f.engine.HostSessionAccess(c, id), session.ErrFenced))
						return nil
					})
				})
				deleted <- linearOutcome{err, time.Since(t0)}
			}()
			select {
			case <-entered:
			case result := <-deleted:
				t.Fatalf("delete left before authorization: %v", result.err)
			case <-ctx.Done():
				t.Fatal("delete did not reach its effect guard")
			}

			revoked := make(chan bool, 1)
			go func() {
				f.h.SetGrants(remaining)
				revoked <- fenced.Load()
			}()
			f.until("delete capability replaced", func() bool { current, ok := f.generation(); return ok && current > g })
			select {
			case <-revoked:
				t.Fatal("SetGrants returned before the admitted delete left its effect guard")
			default:
			}
			release()
			if result := f.wait("host delete", deleted); result.err != nil {
				t.Fatal(result.err)
			}
			select {
			case seen := <-revoked:
				if !seen {
					t.Fatal("SetGrants returned before the durable deletion fence")
				}
			case <-ctx.Done():
				t.Fatal("SetGrants did not finish when the admitted delete left")
			}
		})
	}
}
