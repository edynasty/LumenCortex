//go:build linux || darwin

package runtime

import (
	"context"
	"errors"
	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/mcp"
	"github.com/edynasty/LumenCortex/internal/safefs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestEngRem03FreshEmptyHistoricalImage(t *testing.T) {
	ctx := context.Background()

	t.Run("ExposureEdit", func(t *testing.T) {
		z := e22setup(t)
		eng := e22open(t, z.ws, true)
		e22start(t, eng)
		if err := eng.MCPStop(ctx, "", "owned"); err != nil {
			t.Fatal(err)
		}
		modified := z.cfg
		modified.Name = "exposure-only-rename"
		if err := eng.MCPUpsertConfigScope(mcp.ScopeGlobal, modified); err != nil {
			t.Fatal(err)
		}
		e22file(t, filepath.Join(z.svc, "offers"), nil)
		st, err := eng.MCPStart(ctx, "", "owned")
		if err != nil {
			t.Fatalf("MCPStart failed unexpectedly: %v", err)
		}
		if st.Tools != 0 {
			t.Fatalf("expected 0 live tools, got %d", st.Tools)
		}
		if _, er := os.Stat(z.image); !errors.Is(er, os.ErrNotExist) {
			t.Fatalf("exact historical image not retired: %v", er)
		}
		states, er := eng.MCPServerStates(ctx, "")
		if er != nil || len(states) != 1 || states[0].LastError != "" {
			t.Fatal(states, er)
		}
		e22close(t, eng)
		eng = e22open(t, z.ws, true)
		defer e22close(t, eng)
		if _, er = os.Stat(z.image); !errors.Is(er, os.ErrNotExist) {
			t.Fatal("restart", er)
		}
	})
	t.Run("GlobalToProjectShadow", func(t *testing.T) {
		z := e22setup(t)
		eng := e22open(t, z.ws, true)
		e22start(t, eng)
		if err := eng.MCPStop(ctx, "", "owned"); err != nil {
			t.Fatal(err)
		}
		ps := filepath.Join(z.base, "proj-empty-svc")
		e22mkdir(t, ps)
		e22file(t, filepath.Join(ps, "offers"), nil)
		e22file(t, filepath.Join(ps, "requests"), nil)
		projCfg := z.cfg
		projCfg.Env = map[string]string{"LC_TEST_CATALOG22_SERVICE": ps}
		if err := eng.MCPUpsertConfigScope(mcp.ScopeProject, projCfg); err != nil {
			t.Fatal(err)
		}
		if _, err := config.Save(z.trust, config.File{TrustedWorkspaces: []string{z.ws}}, config.Digest(e22raw(t, z.trust))); err != nil {
			t.Fatal(err)
		}
		st, err := eng.MCPStart(ctx, "", "owned")
		if err != nil {
			t.Fatalf("MCPStart failed unexpectedly: %v", err)
		}
		if st.Tools != 0 {
			t.Fatalf("expected 0 tools from shadowed empty project server, got %d", st.Tools)
		}
		if _, er := os.Stat(z.image); !errors.Is(er, os.ErrNotExist) {
			t.Fatalf("exact historical image not retired: %v", er)
		}
		states, er := eng.MCPServerStates(ctx, "")
		if er != nil || len(states) != 1 || states[0].LastError != "" {
			t.Fatal(states, er)
		}
		e22close(t, eng)
		eng = e22open(t, z.ws, true)
		defer e22close(t, eng)
		if _, er = os.Stat(z.image); !errors.Is(er, os.ErrNotExist) {
			t.Fatal("restart", er)
		}
	})
}
func TestEngRem04RefreshContendedRoot(t *testing.T) {
	for _, mode := range []string{"transient", "sustained", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			z := e22setup(t)
			eng := e22open(t, z.ws, true)
			defer e22close(t, eng)
			e22start(t, eng)
			fs, e := safefs.Open(z.root)
			if e != nil {
				t.Fatal(e)
			}
			defer fs.Close()
			lease, e := fs.TryCatalogLease("v2/.meta/root.lock", false, false)
			if e != nil {
				t.Fatal(e)
			}
			e22file(t, filepath.Join(z.svc, "offers"), []byte("beta"))
			var cancel context.CancelFunc
			if mode == "cancel" {
				ctx, cancel = context.WithTimeout(ctx, 45*time.Millisecond)
				defer cancel()
			}
			released := make(chan struct{})
			if mode == "transient" {
				go func() { time.Sleep(80 * time.Millisecond); lease.Close(); close(released) }()
			}
			start := time.Now()
			tools, e := eng.MCPRefreshTools(ctx, "", "owned")
			elapsed := time.Since(start)
			if mode == "transient" {
				<-released
				if e != nil || len(tools) != 1 || tools[0].Name != "beta" {
					t.Fatal(tools, e)
				}
			} else {
				lease.Close()
				if mode == "sustained" && (!errors.Is(e, safefs.ErrCatalogContention) || elapsed < 900*time.Millisecond || elapsed > 1500*time.Millisecond) {
					t.Fatal(elapsed, e)
				}
				if mode == "cancel" && (!errors.Is(e, context.DeadlineExceeded) || elapsed > 400*time.Millisecond) {
					t.Fatal(elapsed, e)
				}
			}
		})
	}
}
func TestEngRem07AuxiliaryWorkspaceIsolation(t *testing.T) {
	ctx := context.Background()
	z := e22setup(t)
	eng := e22open(t, z.ws, true)
	e22start(t, eng)

	// Confirm healthy primary state first.
	statesBefore, err := eng.MCPServerStates(ctx, "")
	if err != nil || len(statesBefore) != 1 || statesBefore[0].LastError != "" {
		t.Fatalf("expected clean state before aux worktree start: %+v err=%v", statesBefore, err)
	}

	ws2 := filepath.Join(z.base, "aux-worktree")
	e22mkdir(t, ws2)
	if _, err := eng.mcpRegistry.Start(ctx, "owned", ws2); err != nil {
		t.Fatalf("aux worktree start failed: %v", err)
	}
	statesAfter, err := eng.MCPServerStates(ctx, "")
	if err != nil || len(statesAfter) != 1 {
		t.Fatalf("statesAfter=%+v err=%v", statesAfter, err)
	}
	if statesAfter[0].LastError != "" {
		t.Fatal("primary diagnostic", statesAfter[0].LastError)
	}
	aux, er := eng.mcpRegistry.States(ws2)
	if er != nil || len(aux) != 1 || aux[0].LastError != "" {
		t.Fatal(aux, er)
	}
	// An actual auxiliary transport/list failure remains with that operation,
	// without overwriting the existing primary server state.
	broken := filepath.Join(z.base, "aux-failing")
	e22mkdir(t, broken)
	offers := filepath.Join(z.svc, "offers")
	if er = os.Rename(offers, offers+".saved"); er != nil {
		t.Fatal(er)
	}
	_, failed := eng.mcpRegistry.Start(ctx, "owned", broken)
	er = os.Rename(offers+".saved", offers)
	if er != nil {
		t.Fatal(er)
	}
	bad, er := eng.mcpRegistry.States(broken)
	if er != nil || len(bad) != 1 || (failed == nil && bad[0].LastError == "") {
		t.Fatal("missing auxiliary diagnostic", bad, failed, er)
	}
	primary, er := eng.MCPServerStates(ctx, "")
	if er != nil || len(primary) != 1 || primary[0].LastError != "" {
		t.Fatal(primary, er)
	}
	e22close(t, eng)
}
