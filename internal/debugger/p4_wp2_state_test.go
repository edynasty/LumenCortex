package debugger

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
)

// Reproduce the failed setup window: Start has published the session and
// released its op slot on failure, but cleanup hasn't removed it yet.
func TestP4WP2ProgramDAPStarting(t *testing.T) {
	root := t.TempDir()
	for _, state := range []string{"starting", "prepared", "closed"} {
		t.Run(state, func(t *testing.T) {
			m, err := New(Options{})
			if err != nil {
				t.Fatal(err)
			}
			life, cancel := context.WithCancel(context.Background())
			defer cancel()
			s := &session{
				opts:     StartOptions{SessionID: "owner", Workspace: root},
				snapshot: Snapshot{ID: "pending", SessionID: "owner", State: state, Owner: "human", Epoch: 1, CheckoutDigest: "checkout"},
				op:       make(chan struct{}, 1), done: make(chan struct{}), life: life, cancel: cancel,
			}
			m.sessions[s.snapshot.ID] = s
			s.op <- struct{}{}
			ctx := context.Background()
			c := Control{SessionID: "owner", DebugID: "pending", Epoch: 1, Actor: "human", Action: "continue"}
			host := c
			host.Host = &HostGuard{ServerInstanceID: "instance", CheckoutDigest: "checkout", StopEpoch: 1}
			calls := map[string]func() error{
				"control":       func() error { _, err := m.Control(ctx, c); return err },
				"wait":          func() error { _, _, err := m.ControlAndWait(ctx, c, WaitOptions{}); return err },
				"threads":       func() error { _, err := m.Inspect(ctx, c, "threads", 0, 0, 0); return err },
				"evaluate":      func() error { _, err := m.Evaluate(ctx, c, 0, "score", false); return err },
				"breakpoints":   func() error { _, err := m.Breakpoints(ctx, c, filepath.Join(root, "."), nil); return err },
				"exception":     func() error { _, err := m.SetExceptionBreakpoints(ctx, c, nil); return err },
				"output":        func() error { return m.CheckOutput(host, 0) },
				"transfer":      func() error { _, err := m.Transfer(ctx, host, "agent"); return err },
				"disconnect":    func() error { _, _, err := m.Disconnect(ctx, host, false); return err },
				"host-evaluate": func() error { _, err := m.Evaluate(ctx, host, 1, "score", true); return err },
			}
			var wg sync.WaitGroup
			for name, call := range calls {
				wg.Add(1)
				go func() {
					defer wg.Done()
					defer func() {
						if cause := recover(); cause != nil {
							t.Errorf("%s panicked in %s: %v", name, state, cause)
						}
					}()
					if err := call(); !errors.Is(err, ErrState) {
						t.Errorf("%s in %s: %v, want ErrState", name, state, err)
					}
				}()
			}
			<-s.op
			wg.Wait()
		})
	}
}
