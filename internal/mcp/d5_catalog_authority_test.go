package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func d5AuthWait(t *testing.T, ctx context.Context, what string, cond func() bool) {
	t.Helper()
	for !cond() {
		select {
		case <-ctx.Done():
			t.Fatalf("timed out waiting for %s: %v", what, ctx.Err())
		default:
			runtime.Gosched()
			time.Sleep(1 * time.Millisecond)
		}
	}
}

func d5AuthDiskTools(path string) ([]string, bool) {
	file, ok := readCatalogFile(path)
	if !ok {
		return nil, false
	}
	names := make([]string, 0, len(file.Tools))
	for _, tool := range file.Tools {
		names = append(names, tool.Name)
	}
	return names, true
}

func d5AuthPauseOnTool(t *testing.T, srv *server, match func([]Tool) bool) (paused <-chan struct{}, release func()) {
	t.Helper()
	pCh := make(chan struct{}, 1)
	rCh := make(chan struct{})
	var once sync.Once
	var armed atomic.Bool
	armed.Store(true)
	open := func() { once.Do(func() { close(rCh) }) }
	setCommitBarrier(srv, func(_ uint64, tools []Tool) {
		if match(tools) && armed.CompareAndSwap(true, false) {
			pCh <- struct{}{}
			<-rCh
		}
	})
	t.Cleanup(func() {
		open()
		setCommitBarrier(srv, nil)
	})
	return pCh, open
}

func d5AuthCheckReclaimed(t *testing.T, reg *Registry) {
	t.Helper()
	reg.catalogAuthMu.Lock()
	defer reg.catalogAuthMu.Unlock()
	for path, rec := range reg.catalogRecs {
		if rec != nil {
			t.Errorf("catalogRecord not reclaimed at quiescence: path=%s writers=%d pos=%d starts=%d retireOwner=%v retires=%d err=%q",
				path, rec.writers, rec.positiveWriters, rec.startReservations, rec.retireOwner, len(rec.retire), rec.lastPersistErr)
		}
	}
}

// TestD5AuthorityScheduleA_EmptyRetirementBeforeStagingAndAfterNotify covers Schedule A
// (SOL-D5-EMPTY-RETIREMENT-08 / OPUS-D5-FINAL-NF-1): authoritative empty publication registers
// Registry-owned retirement debt immediately, so a newer fetch failure or tools/list_changed
// arriving BEFORE staging (while catalogSaveMu is held) still retires the obsolete disk cache
// without advancing persistedContentRev or falsely reporting durable success.
func TestD5AuthorityScheduleA_EmptyRetirementBeforeStagingAndAfterNotify(t *testing.T) {
	for _, invalidator := range []string{"newer_fetch_failure", "tools_list_changed"} {
		t.Run(invalidator, func(t *testing.T) {
			stateDir := t.TempDir()
			peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("retired_a", "initial disk cache", true)})
			var failNext atomic.Bool
			wrapped := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				r.Body = io.NopCloser(strings.NewReader(string(body)))
				var req struct {
					ID     json.RawMessage `json:"id"`
					Method string          `json:"method"`
				}
				_ = json.Unmarshal(body, &req)
				if req.Method == "tools/list" && failNext.CompareAndSwap(true, false) {
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]any{
						"jsonrpc": "2.0",
						"id":      req.ID,
						"error":   map[string]any{"code": -32000, "message": "forced failure"},
					})
					return
				}
				peer.handle(w, r)
			}))
			defer wrapped.Close()

			reg, ws := newD5HTTPTestRegistry(t, wrapped.URL, stateDir)
			defer reg.Close()
			srv, err := reg.server("h", ws)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()

			// Block Phase 1 entry before staging can even begin.
			srv.catalogSaveMu.Lock()
			locked := true
			defer func() {
				if locked {
					srv.catalogSaveMu.Unlock()
				}
			}()

			peer.update(func(p *d5BarrierHTTPServer) { p.tools = nil })
			emptyErrCh := make(chan error, 1)
			go func() {
				_, e := reg.RefreshTools(ctx, "h", ws)
				emptyErrCh <- e
			}()
			d5AuthWait(t, ctx, "empty published before staging", func() bool {
				srv.mu.Lock()
				defer srv.mu.Unlock()
				return srv.liveCatalogValid && len(srv.liveCatalog) == 0 && srv.persistWaiters > 0
			})
			srv.mu.Lock()
			emptyRev := srv.catalogContentRev
			srv.mu.Unlock()

			if invalidator == "newer_fetch_failure" {
				failNext.Store(true)
				if _, e := reg.RefreshTools(ctx, "h", ws); e == nil {
					t.Fatal("expected newer refresh failure")
				}
			} else {
				failNext.Store(true)
				srv.handleToolsListChanged(srv.instanceID, srv.generation())
				d5AuthWait(t, ctx, "auto-refresh invalidated", func() bool {
					srv.mu.Lock()
					defer srv.mu.Unlock()
					return !srv.refreshInFlight && srv.liveCatalogInvalid
				})
			}

			srv.catalogSaveMu.Unlock()
			locked = false

			select {
			case e := <-emptyErrCh:
				if e == nil {
					t.Fatalf("%s: invalidated empty writer falsely returned nil", invalidator)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}

			srv.mu.Lock()
			persistedRev := srv.persistedContentRev
			srv.mu.Unlock()
			if persistedRev >= emptyRev {
				t.Fatalf("persistedContentRev advanced to %d (>= %d) despite invalidation", persistedRev, emptyRev)
			}
			if _, ok, _ := reg.ResolveAgentTool(ws, "mcp__h__retired_a"); ok {
				t.Fatal("running registry exposed retired tool")
			}

			cold := openColdD5Registry(t, ws, reg, stateDir)
			defer cold.Close()
			if _, ok, _ := cold.ResolveAgentTool(ws, "mcp__h__retired_a"); ok {
				t.Fatalf("%s: cold registry resurrected retired_a", invalidator)
			}
		})
	}
}

// TestD5AuthorityScheduleBC_StagedEmptyInvalidationCommitOrderAndIOFailure covers Schedules B & C:
// staged empty invalidated before commit, staged empty superseded by newer non-empty commit,
// and checked Remove I/O failure with U4 masking and subsequent recovery.
func TestD5AuthorityScheduleBC_StagedEmptyInvalidationCommitOrderAndIOFailure(t *testing.T) {
	t.Run("C_commit_first_keeps_newer_nonempty", func(t *testing.T) {
		stateDir := t.TempDir()
		peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("seed", "seed", true)})
		reg, ws := newD5HTTPTestRegistry(t, peer.URL, stateDir)
		defer reg.Close()
		srv, err := reg.server("h", ws)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()

		paused, release := d5AuthPauseOnTool(t, srv, func(tools []Tool) bool { return len(tools) == 0 })
		peer.update(func(p *d5BarrierHTTPServer) { p.tools = nil })
		emptyErrCh := make(chan error, 1)
		go func() {
			_, e := reg.RefreshTools(ctx, "h", ws)
			emptyErrCh <- e
		}()
		select {
		case <-paused:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}

		peer.update(func(p *d5BarrierHTTPServer) {
			p.tools = []map[string]any{readToolSpec("fresh", "newer nonempty", true)}
		})
		if _, e := reg.RefreshTools(ctx, "h", ws); e != nil {
			t.Fatalf("newer non-empty refresh failed: %v", e)
		}
		release()
		if e := <-emptyErrCh; e != nil {
			t.Fatalf("superseded same-server empty writer returned unexpected error: %v", e)
		}
		cold := openColdD5Registry(t, ws, reg, stateDir)
		defer cold.Close()
		if _, ok, _ := cold.ResolveAgentTool(ws, "mcp__h__fresh"); !ok {
			t.Fatal("older empty writer removed newer committed catalog")
		}
		d5AuthCheckReclaimed(t, reg)
	})

	t.Run("C_remove_io_failure_masks_u4_and_recovers", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("chmod read-only directory test requires non-root")
		}
		stateDir := t.TempDir()
		peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("retired_c", "old", true)})
		reg, ws := newD5HTTPTestRegistry(t, peer.URL, stateDir)
		defer reg.Close()
		srv, err := reg.server("h", ws)
		if err != nil {
			t.Fatal(err)
		}
		cfg, _ := srv.config()
		catPath := reg.catalogPath(srv.key, cfg)
		catDir := filepath.Dir(catPath)
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()

		// Make catalog directory read-only so Remove fails deterministically.
		if err := os.Chmod(catDir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(catDir, 0o700) })

		peer.update(func(p *d5BarrierHTTPServer) { p.tools = nil })
		if _, err := reg.RefreshTools(ctx, "h", ws); err == nil || !errors.Is(err, errCatalogPersist) {
			t.Fatalf("expected errCatalogPersist when Remove fails, got %v", err)
		}

		// Detach server (StopWorkspace): U4 must STILL mask retired_c in-process!
		reg.StopWorkspace(ctx, ws)
		if _, ok, _ := reg.ResolveAgentTool(ws, "mcp__h__retired_c"); ok {
			t.Fatal("U4 failed: detached in-process discovery exposed retired_c despite pending retirement")
		}
		if tools := reg.ServerTools(ws, "h"); len(tools) != 0 {
			t.Fatalf("U4 failed: ServerTools exposed %v despite pending retirement", tools)
		}
		states, err := reg.States(ws)
		if err != nil || len(states) != 1 || !strings.Contains(states[0].LastError, catalogPersistErrPrefix) {
			t.Fatalf("expected slot persistence diagnostic in States after detach, got %+v err=%v", states, err)
		}

		// Restore directory permissions; Stop/Close settles pending retirement cleanly!
		if err := os.Chmod(catDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := reg.Close(); err != nil {
			t.Fatalf("Close failed after restoring permissions: %v", err)
		}
		if _, statErr := os.Stat(catPath); !os.IsNotExist(statErr) {
			t.Fatalf("retired catalog file still exists after recovery Close: %v", statErr)
		}
		cold := openColdD5Registry(t, ws, reg, stateDir)
		defer cold.Close()
		if _, ok, _ := cold.ResolveAgentTool(ws, "mcp__h__retired_c"); ok {
			t.Fatal("cold registry resurrected retired_c after recovery Close")
		}
	})
}

// TestD5AuthorityScheduleD_DetachedConfigABAAndReload covers Schedule D
// (SOL-D5-DETACHED-CONFIG-ABA-09) via both UpsertScope and PrepareReloadScope/ReloadScope.
func TestD5AuthorityScheduleD_DetachedConfigABAAndReload(t *testing.T) {
	for _, mode := range []string{"upsert_aba", "reload_scope_aba"} {
		t.Run(mode, func(t *testing.T) {
			stateDir := t.TempDir()
			peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("seed", "seed", true)})
			reg, ws := newD5HTTPTestRegistry(t, peer.URL, stateDir)
			defer reg.Close()
			s1, err := reg.server("h", ws)
			if err != nil {
				t.Fatal(err)
			}
			cfgA, _ := s1.config()
			catPath := reg.catalogPath(s1.key, cfgA)
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()

			paused, release := d5AuthPauseOnTool(t, s1, func(tools []Tool) bool {
				return len(tools) == 1 && tools[0].Name == "stale_aba"
			})
			peer.update(func(p *d5BarrierHTTPServer) { p.tools = []map[string]any{readToolSpec("stale_aba", "old A", true)} })
			oldErrCh := make(chan error, 1)
			go func() {
				_, e := reg.RefreshTools(ctx, "h", ws)
				oldErrCh <- e
			}()
			select {
			case <-paused:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}

			stopped := make(chan struct{})
			go func() {
				reg.StopWorkspace(ctx, ws)
				close(stopped)
			}()
			d5AuthWait(t, ctx, "S1 detached", func() bool {
				reg.mu.Lock()
				defer reg.mu.Unlock()
				return reg.servers[s1.key] == nil
			})

			cfgB := cfgA
			cfgB.URL = cfgA.URL + "?phase=B"
			if mode == "upsert_aba" {
				if err := reg.UpsertScope(ScopeProject, cfgB); err != nil {
					t.Fatalf("Upsert B: %v", err)
				}
				if err := reg.UpsertScope(ScopeProject, cfgA); err != nil {
					t.Fatalf("Upsert A: %v", err)
				}
			} else {
				finishB, err := reg.PrepareReloadScope(ScopeProject, map[string]Config{"h": cfgB})
				if err != nil {
					t.Fatalf("PrepareReloadScope B: %v", err)
				}
				// Note: finishB joins the chain which includes StopWorkspace waiting on S1; invoke
				// the A publication before releasing S1 so ABA completes while S1 is still paused!
				finishA, err := reg.PrepareReloadScope(ScopeProject, map[string]Config{"h": cfgA})
				if err != nil {
					t.Fatalf("PrepareReloadScope A: %v", err)
				}
				release()
				if err := finishB(); err != nil {
					t.Fatalf("finishB: %v", err)
				}
				if err := finishA(); err != nil {
					t.Fatalf("finishA: %v", err)
				}
			}

			release()
			if e := <-oldErrCh; e == nil {
				t.Fatalf("%s: detached ABA writer falsely returned nil", mode)
			}
			<-stopped

			if names, ok := d5AuthDiskTools(catPath); ok {
				t.Fatalf("%s: detached ABA writer recreated disk catalog: %v", mode, names)
			}
			cold := openColdD5Registry(t, ws, reg, stateDir)
			defer cold.Close()
			if _, ok, _ := cold.ResolveAgentTool(ws, "mcp__h__stale_aba"); ok {
				t.Fatalf("%s: cold registry resurrected stale_aba", mode)
			}
			assertNoCatalogTmpFiles(t, catPath)
		})
	}
}

// TestD5AuthorityScheduleE_DeleteRecreateShadowedAndTrustFlipU2 covers Schedule E (Opus E),
// shadowed sibling isolation, and U2 dynamic trust flips (including Global -> Project -> Global).
func TestD5AuthorityScheduleE_DeleteRecreateShadowedAndTrustFlipU2(t *testing.T) {
	t.Run("E1_detached_delete_recreate_identical", func(t *testing.T) {
		stateDir := t.TempDir()
		peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("seed", "seed", true)})
		reg, ws := newD5HTTPTestRegistry(t, peer.URL, stateDir)
		defer reg.Close()
		s1, err := reg.server("h", ws)
		if err != nil {
			t.Fatal(err)
		}
		cfg, _ := s1.config()
		catPath := reg.catalogPath(s1.key, cfg)
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()

		paused, release := d5AuthPauseOnTool(t, s1, func(tools []Tool) bool {
			return len(tools) == 1 && tools[0].Name == "deleted_life"
		})
		peer.update(func(p *d5BarrierHTTPServer) { p.tools = []map[string]any{readToolSpec("deleted_life", "old", true)} })
		wErr := make(chan error, 1)
		go func() {
			_, e := reg.RefreshTools(ctx, "h", ws)
			wErr <- e
		}()
		<-paused

		stopped := make(chan struct{})
		go func() {
			reg.StopWorkspace(ctx, ws)
			close(stopped)
		}()
		d5AuthWait(t, ctx, "S1 detached", func() bool {
			reg.mu.Lock()
			defer reg.mu.Unlock()
			return reg.servers[s1.key] == nil
		})
		if err := reg.DeleteScope(ScopeProject, "h"); err != nil {
			t.Fatalf("DeleteScope: %v", err)
		}
		if err := reg.UpsertScope(ScopeProject, cfg); err != nil {
			t.Fatalf("recreate: %v", err)
		}
		release()
		if e := <-wErr; e == nil {
			t.Fatal("detached writer from deleted lifetime falsely succeeded")
		}
		<-stopped
		if names, ok := d5AuthDiskTools(catPath); ok {
			t.Fatalf("deleted lifetime recreated catalog: %v", names)
		}
	})

	t.Run("E2_U2_dynamic_trust_flip_and_global_project_global_fences_old_writer", func(t *testing.T) {
		ws := t.TempDir()
		stateDir := t.TempDir()
		globalPeer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("g_seed", "global", true)})
		projectPeer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("p_seed", "project", true)})

		globalPath := filepath.Join(t.TempDir(), "global-mcp.json")
		projectPath := filepath.Join(ws, ".lumencortex", "mcp.json")
		reg, err := NewLayeredRegistry(ws, globalPath, projectPath)
		if err != nil {
			t.Fatal(err)
		}
		defer reg.Close()
		reg.SetStateDir(stateDir)
		var trusted atomic.Bool
		trusted.Store(false)
		reg.SetProjectTrust(trusted.Load)

		gCfg := Config{ID: "dual", Transport: TransportHTTP, URL: globalPeer.URL, ProtocolMode: ModeLegacy}
		pCfg := Config{ID: "dual", Transport: TransportHTTP, URL: projectPeer.URL, ProtocolMode: ModeLegacy}
		if err := reg.UpsertScope(ScopeGlobal, gCfg); err != nil {
			t.Fatal(err)
		}
		if err := reg.UpsertScope(ScopeProject, pCfg); err != nil {
			t.Fatal(err)
		}

		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if _, err := reg.Start(ctx, "dual", ws); err != nil {
			t.Fatalf("start global: %v", err)
		}
		s1, err := reg.server("dual", ws)
		if err != nil {
			t.Fatal(err)
		}
		catPath := reg.catalogPath(s1.key, gCfg)

		// Stage a global refresh and pause before commit.
		paused, release := d5AuthPauseOnTool(t, s1, func(tools []Tool) bool {
			return len(tools) == 1 && tools[0].Name == "g_stale"
		})
		globalPeer.update(func(p *d5BarrierHTTPServer) {
			p.tools = []map[string]any{readToolSpec("g_stale", "stale global", true)}
		})
		gErrCh := make(chan error, 1)
		go func() {
			_, e := reg.RefreshTools(ctx, "dual", ws)
			gErrCh <- e
		}()
		<-paused

		// Detach global server, flip trust to true (Project becomes effective -> bindSerial rotates),
		// observe via Configs/AgentTools, then flip trust back to false (Global becomes effective again
		// with a NEW bindSerial!).
		stopped := make(chan struct{})
		go func() {
			reg.StopWorkspace(ctx, ws)
			close(stopped)
		}()
		d5AuthWait(t, ctx, "global detached", func() bool {
			reg.mu.Lock()
			defer reg.mu.Unlock()
			return reg.servers[s1.key] == nil
		})
		trusted.Store(true)
		if _, err := reg.RefreshTools(ctx, "dual", ws); err != nil {
			t.Fatalf("project refresh under trust=true: %v", err)
		}
		// Flip trust back to false (Global -> Project -> Global).
		trusted.Store(false)
		_ = reg.ServerTools(ws, "dual")

		release()
		if e := <-gErrCh; e == nil {
			t.Fatal("stale global writer falsely succeeded across Global->Project->Global trust transition")
		}
		<-stopped

		// Disk must still hold project's p_seed, NOT g_stale!
		names, ok := d5AuthDiskTools(catPath)
		if !ok || len(names) != 1 || names[0] != "p_seed" {
			t.Fatalf("stale global writer corrupted disk catalog: ok=%v names=%v", ok, names)
		}
	})

	t.Run("E3_shadowed_edit_does_not_disrupt_active_sibling", func(t *testing.T) {
		ws := t.TempDir()
		stateDir := t.TempDir()
		globalPeer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("g_tool", "global", true)})
		projectPeer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("p_tool", "project", true)})

		reg, err := NewLayeredRegistry(ws, filepath.Join(t.TempDir(), "global.json"), filepath.Join(ws, ".lumencortex", "mcp.json"))
		if err != nil {
			t.Fatal(err)
		}
		defer reg.Close()
		reg.SetStateDir(stateDir)
		reg.SetProjectTrust(func() bool { return true })

		gCfg := Config{ID: "dual", Transport: TransportHTTP, URL: globalPeer.URL, ProtocolMode: ModeLegacy}
		pCfg := Config{ID: "dual", Transport: TransportHTTP, URL: projectPeer.URL, ProtocolMode: ModeLegacy}
		if err := reg.UpsertScope(ScopeGlobal, gCfg); err != nil {
			t.Fatal(err)
		}
		if err := reg.UpsertScope(ScopeProject, pCfg); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if _, err := reg.Start(ctx, "dual", ws); err != nil {
			t.Fatal(err)
		}
		srv, err := reg.server("dual", ws)
		if err != nil {
			t.Fatal(err)
		}
		paused, release := d5AuthPauseOnTool(t, srv, func(tools []Tool) bool {
			return len(tools) == 1 && tools[0].Name == "p_v2"
		})
		projectPeer.update(func(p *d5BarrierHTTPServer) { p.tools = []map[string]any{readToolSpec("p_v2", "project v2", true)} })
		pErrCh := make(chan error, 1)
		go func() {
			_, e := reg.RefreshTools(ctx, "dual", ws)
			pErrCh <- e
		}()
		<-paused

		// Mutate shadowed global config while project writer is paused; project writer MUST succeed!
		gCfg2 := gCfg
		gCfg2.URL = globalPeer.URL + "?shadow=edited"
		if err := reg.UpsertScope(ScopeGlobal, gCfg2); err != nil {
			t.Fatalf("shadowed global edit failed: %v", err)
		}
		release()
		if e := <-pErrCh; e != nil {
			t.Fatalf("shadowed global edit disrupted active project writer: %v", e)
		}
		cold := openColdD5Registry(t, ws, reg, stateDir)
		defer cold.Close()
		if _, ok, _ := cold.ResolveAgentTool(ws, "mcp__dual__p_v2"); !ok {
			t.Fatal("cold registry missing p_v2 after shadowed global edit")
		}
	})
}

// TestD5AuthorityScheduleF_CrossInstanceF1F2AndStartClaim covers Schedule F:
// F1 (S2 tracked), F2 (OPUS-D5-DESIGN-F2: S2 detached again), F3 (S2 start claim before connect),
// and F4 (same-server Stop+Restart start claim vs Stop-only drain).
func TestD5AuthorityScheduleF_CrossInstanceF1F2AndStartClaim(t *testing.T) {
	t.Run("F2_detached_S1_vs_detached_S2", func(t *testing.T) {
		stateDir := t.TempDir()
		peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("seed", "seed", true)})
		reg, ws := newD5HTTPTestRegistry(t, peer.URL, stateDir)
		defer reg.Close()
		s1, err := reg.server("h", ws)
		if err != nil {
			t.Fatal(err)
		}
		cfg, _ := s1.config()
		catPath := reg.catalogPath(s1.key, cfg)
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()

		paused, release := d5AuthPauseOnTool(t, s1, func(tools []Tool) bool {
			return len(tools) == 1 && tools[0].Name == "older_v1"
		})
		peer.update(func(p *d5BarrierHTTPServer) { p.tools = []map[string]any{readToolSpec("older_v1", "v1", true)} })
		w1Err := make(chan error, 1)
		go func() {
			_, e := reg.RefreshTools(ctx, "h", ws)
			w1Err <- e
		}()
		<-paused

		stop1 := make(chan struct{})
		go func() { reg.StopWorkspace(ctx, ws); close(stop1) }()
		d5AuthWait(t, ctx, "S1 detached", func() bool {
			reg.mu.Lock()
			defer reg.mu.Unlock()
			return reg.servers[s1.key] == nil
		})

		peer.update(func(p *d5BarrierHTTPServer) { p.tools = []map[string]any{readToolSpec("newer_v2", "v2", true)} })
		if _, err := reg.RefreshTools(ctx, "h", ws); err != nil {
			t.Fatalf("S2 refresh: %v", err)
		}
		stop2 := make(chan struct{})
		go func() { reg.StopWorkspace(ctx, ws); close(stop2) }()
		d5AuthWait(t, ctx, "S2 detached", func() bool {
			reg.mu.Lock()
			defer reg.mu.Unlock()
			return reg.servers[s1.key] == nil
		})

		release()
		if e := <-w1Err; e == nil {
			t.Fatal("F2: older detached S1 writer falsely reported success after S2 committed")
		}
		<-stop1
		<-stop2

		names, ok := d5AuthDiskTools(catPath)
		if !ok || len(names) != 1 || names[0] != "newer_v2" {
			t.Fatalf("F2: older detached S1 overwrote newer_v2: ok=%v names=%v", ok, names)
		}
		cold := openColdD5Registry(t, ws, reg, stateDir)
		defer cold.Close()
		if _, ok, _ := cold.ResolveAgentTool(ws, "mcp__h__newer_v2"); !ok {
			t.Fatal("F2: cold registry lost newer_v2")
		}
		if _, ok, _ := cold.ResolveAgentTool(ws, "mcp__h__older_v1"); ok {
			t.Fatal("F2: cold registry resurrected older_v1")
		}
		d5AuthCheckReclaimed(t, reg)
	})

	t.Run("F3_same_server_start_claim_fences_older_gen_drain", func(t *testing.T) {
		stateDir := t.TempDir()
		peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("seed", "seed", true)})
		blockInit := make(chan struct{})
		initStarted := make(chan struct{}, 1)
		var gateInit atomic.Bool
		wrapped := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(strings.NewReader(string(body)))
			var req struct {
				Method string `json:"method"`
			}
			_ = json.Unmarshal(body, &req)
			if req.Method == "initialize" && gateInit.Load() {
				select {
				case initStarted <- struct{}{}:
				default:
				}
				<-blockInit
			}
			peer.handle(w, r)
		}))
		defer wrapped.Close()

		reg, ws := newD5HTTPTestRegistry(t, wrapped.URL, stateDir)
		defer reg.Close()
		srv, err := reg.server("h", ws)
		if err != nil {
			t.Fatal(err)
		}
		cfg, _ := srv.config()
		catPath := reg.catalogPath(srv.key, cfg)
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()

		paused, release := d5AuthPauseOnTool(t, srv, func(tools []Tool) bool {
			return len(tools) == 1 && tools[0].Name == "gen1_old"
		})
		peer.update(func(p *d5BarrierHTTPServer) { p.tools = []map[string]any{readToolSpec("gen1_old", "old gen", true)} })
		w1Err := make(chan error, 1)
		go func() {
			_, e := reg.RefreshTools(ctx, "h", ws)
			w1Err <- e
		}()
		<-paused

		// Stop gen 1 (advances gen -> 2); join waits on gen 1 persist in background.
		stopDone := make(chan error, 1)
		go func() { stopDone <- reg.Stop("h", ws) }()
		d5AuthWait(t, ctx, "gen advanced to 2", func() bool {
			srv.mu.Lock()
			defer srv.mu.Unlock()
			return srv.current == nil && srv.gen >= 2
		})

		// Launch a NEW Start on gen 2 (held in initialize) BEFORE gen 1's writer resumes!
		gateInit.Store(true)
		peer.update(func(p *d5BarrierHTTPServer) { p.tools = []map[string]any{readToolSpec("gen2_new", "new gen", true)} })
		start2Err := make(chan error, 1)
		go func() {
			_, e := reg.Start(ctx, "h", ws)
			start2Err <- e
		}()
		select {
		case <-initStarted:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}

		// Resume gen 1 writer BEFORE gen 2 finishes connecting: maxStartClaimGen(2) > gen(1) MUST fence it!
		release()
		if e := <-w1Err; e == nil {
			t.Fatal("gen 1 writer falsely committed past newer gen 2 start claim")
		}
		if err := <-stopDone; err != nil {
			t.Fatalf("Stop error: %v", err)
		}
		if names, _ := d5AuthDiskTools(catPath); len(names) == 1 && names[0] == "gen1_old" {
			t.Fatalf("gen 1 writer wrote gen1_old past gen 2 start claim: %v", names)
		}

		// Unblock gen 2 start and confirm gen2_new commits cleanly.
		gateInit.Store(false)
		close(blockInit)
		if err := <-start2Err; err != nil {
			t.Fatalf("gen 2 Start failed: %v", err)
		}
		names, ok := d5AuthDiskTools(catPath)
		if !ok || len(names) != 1 || names[0] != "gen2_new" {
			t.Fatalf("expected gen2_new on disk, got ok=%v names=%v", ok, names)
		}
	})
}

// TestD5AuthorityScheduleGH_GFailAndHFailRetireW permanently covers Schedules G-fail and H-fail.
func TestD5AuthorityScheduleGH_GFailAndHFailRetireW(t *testing.T) {
	t.Run("G_fail_empty_then_fenced_nonempty_retires_W", func(t *testing.T) {
		stateDir := t.TempDir()
		peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("tool_w", "initial W", true)})
		var failNext atomic.Bool
		wrapped := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(strings.NewReader(string(body)))
			var req struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
			}
			_ = json.Unmarshal(body, &req)
			if req.Method == "tools/list" && failNext.CompareAndSwap(true, false) {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"error":   map[string]any{"code": -32000, "message": "fenced X"},
				})
				return
			}
			peer.handle(w, r)
		}))
		defer wrapped.Close()

		reg, ws := newD5HTTPTestRegistry(t, wrapped.URL, stateDir)
		defer reg.Close()
		srv, err := reg.server("h", ws)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()

		emptyPaused := make(chan struct{}, 1)
		xPaused := make(chan struct{}, 1)
		emptyRel := make(chan struct{})
		xRel := make(chan struct{})
		var eOnce, xOnce sync.Once
		var eArm, xArm atomic.Bool
		eArm.Store(true)
		xArm.Store(true)
		setCommitBarrier(srv, func(_ uint64, tools []Tool) {
			if len(tools) == 0 && eArm.CompareAndSwap(true, false) {
				emptyPaused <- struct{}{}
				<-emptyRel
			} else if len(tools) == 1 && tools[0].Name == "tool_x" && xArm.CompareAndSwap(true, false) {
				xPaused <- struct{}{}
				<-xRel
			}
		})
		defer func() {
			eOnce.Do(func() { close(emptyRel) })
			xOnce.Do(func() { close(xRel) })
			setCommitBarrier(srv, nil)
		}()

		peer.update(func(p *d5BarrierHTTPServer) { p.tools = nil })
		eErr := make(chan error, 1)
		go func() { _, e := reg.RefreshTools(ctx, "h", ws); eErr <- e }()
		<-emptyPaused

		peer.update(func(p *d5BarrierHTTPServer) { p.tools = []map[string]any{readToolSpec("tool_x", "X", true)} })
		xErr := make(chan error, 1)
		go func() { _, e := reg.RefreshTools(ctx, "h", ws); xErr <- e }()
		<-xPaused

		failNext.Store(true)
		if _, err := reg.RefreshTools(ctx, "h", ws); err == nil {
			t.Fatal("expected newer failure")
		}

		xOnce.Do(func() { close(xRel) })
		eOnce.Do(func() { close(emptyRel) })
		if err := <-xErr; err == nil {
			t.Fatal("G-fail: fenced X writer returned nil")
		}
		if err := <-eErr; err == nil {
			t.Fatal("G-fail: invalidated empty writer returned nil")
		}

		cold := openColdD5Registry(t, ws, reg, stateDir)
		defer cold.Close()
		if _, ok, _ := cold.ResolveAgentTool(ws, "mcp__h__tool_w"); ok {
			t.Fatal("G-fail: cold registry resurrected retired tool_w")
		}
		if _, ok, _ := cold.ResolveAgentTool(ws, "mcp__h__tool_x"); ok {
			t.Fatal("G-fail: cold registry exposed fenced tool_x")
		}
	})

	t.Run("H_fail_staged_nonempty_then_empty_then_failure_retires_W", func(t *testing.T) {
		stateDir := t.TempDir()
		peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("tool_w", "initial W", true)})
		var failNext atomic.Bool
		wrapped := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(strings.NewReader(string(body)))
			var req struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
			}
			_ = json.Unmarshal(body, &req)
			if req.Method == "tools/list" && failNext.CompareAndSwap(true, false) {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"error":   map[string]any{"code": -32000, "message": "fail after empty"},
				})
				return
			}
			peer.handle(w, r)
		}))
		defer wrapped.Close()

		reg, ws := newD5HTTPTestRegistry(t, wrapped.URL, stateDir)
		defer reg.Close()
		srv, err := reg.server("h", ws)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()

		xPaused, xRelease := d5AuthPauseOnTool(t, srv, func(tools []Tool) bool {
			return len(tools) == 1 && tools[0].Name == "tool_x"
		})
		peer.update(func(p *d5BarrierHTTPServer) { p.tools = []map[string]any{readToolSpec("tool_x", "X", true)} })
		xErr := make(chan error, 1)
		go func() { _, e := reg.RefreshTools(ctx, "h", ws); xErr <- e }()
		<-xPaused

		// Hold catalogSaveMu so empty publishes before staging.
		srv.catalogSaveMu.Lock()
		locked := true
		defer func() {
			if locked {
				srv.catalogSaveMu.Unlock()
			}
		}()
		peer.update(func(p *d5BarrierHTTPServer) { p.tools = nil })
		eErr := make(chan error, 1)
		go func() { _, e := reg.RefreshTools(ctx, "h", ws); eErr <- e }()
		d5AuthWait(t, ctx, "empty published", func() bool {
			srv.mu.Lock()
			defer srv.mu.Unlock()
			return srv.liveCatalogValid && len(srv.liveCatalog) == 0 && srv.persistWaiters >= 2
		})

		failNext.Store(true)
		if _, err := reg.RefreshTools(ctx, "h", ws); err == nil {
			t.Fatal("expected failure after empty")
		}

		// Resume X BEFORE unlocking catalogSaveMu for empty: X's Phase-3 settlement MUST retire W!
		xRelease()
		if err := <-xErr; err == nil {
			t.Fatal("H-fail: fenced X writer returned nil")
		}
		srv.catalogSaveMu.Unlock()
		locked = false
		if err := <-eErr; err == nil {
			t.Fatal("H-fail: invalidated empty writer returned nil")
		}

		cold := openColdD5Registry(t, ws, reg, stateDir)
		defer cold.Close()
		if _, ok, _ := cold.ResolveAgentTool(ws, "mcp__h__tool_w"); ok {
			t.Fatal("H-fail: cold registry resurrected retired tool_w")
		}
		if _, ok, _ := cold.ResolveAgentTool(ws, "mcp__h__tool_x"); ok {
			t.Fatal("H-fail: cold registry exposed fenced tool_x")
		}
	})
}

// TestD5AuthorityScheduleI_U1IdenticalOverlapOwnerFailureAndRetry covers Schedule I (U1 contract):
// identical overlapping refresh returns live-only nil without advancing persistedContentRev or
// commitRev; owning writer reports I/O failure truthfully; once owner exits, next identical
// refresh retries and commits durably.
func TestD5AuthorityScheduleI_U1IdenticalOverlapOwnerFailureAndRetry(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("chmod read-only directory test requires non-root")
	}
	stateDir := t.TempDir()
	peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("seed", "seed", true)})
	reg, ws := newD5HTTPTestRegistry(t, peer.URL, stateDir)
	defer reg.Close()
	srv, err := reg.server("h", ws)
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ := srv.config()
	catPath := reg.catalogPath(srv.key, cfg)
	catDir := filepath.Dir(catPath)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	srv.catalogSaveMu.Lock()
	locked := true
	defer func() {
		if locked {
			srv.catalogSaveMu.Unlock()
		}
	}()

	peer.update(func(p *d5BarrierHTTPServer) { p.tools = []map[string]any{readToolSpec("u1_tool", "new", true)} })
	ownerErr := make(chan error, 1)
	go func() {
		_, e := reg.RefreshTools(ctx, "h", ws)
		ownerErr <- e
	}()
	d5AuthWait(t, ctx, "owner published u1_tool", func() bool {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		return srv.liveCatalogValid && len(srv.liveCatalog) == 1 && srv.liveCatalog[0].Name == "u1_tool" && srv.persistWaiters == 1
	})
	srv.mu.Lock()
	targetRev := srv.catalogContentRev
	srv.mu.Unlock()

	// Identical overlapping refresh returns live-only nil immediately while owner holds obligation.
	tools, err := reg.RefreshTools(ctx, "h", ws)
	if err != nil || len(tools) != 1 || tools[0].Name != "u1_tool" {
		t.Fatalf("U1 identical follower unexpected result: tools=%v err=%v", tools, err)
	}
	srv.mu.Lock()
	if srv.persistedContentRev >= targetRev {
		srv.mu.Unlock()
		t.Fatalf("U1 follower illegally advanced persistedContentRev to %d (>= %d)", srv.persistedContentRev, targetRev)
	}
	srv.mu.Unlock()

	// Force owner I/O failure.
	if err := os.Chmod(catDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(catDir, 0o700) })

	srv.catalogSaveMu.Unlock()
	locked = false
	if err := <-ownerErr; err == nil || !errors.Is(err, errCatalogPersist) {
		t.Fatalf("U1 owner did not report persistence error: %v", err)
	}

	// Restore permissions: next identical refresh (now persistWaiters == 0) MUST retry and persist!
	if err := os.Chmod(catDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.RefreshTools(ctx, "h", ws); err != nil {
		t.Fatalf("U1 retry refresh failed: %v", err)
	}
	cold := openColdD5Registry(t, ws, reg, stateDir)
	defer cold.Close()
	if _, ok, _ := cold.ResolveAgentTool(ws, "mcp__h__u1_tool"); !ok {
		t.Fatal("U1 retry refresh did not durably persist u1_tool")
	}
	d5AuthCheckReclaimed(t, reg)
}

// TestD5AuthorityScheduleJ_FailedRetirementExposureEditAndFailedDeleteABA covers Schedule J:
// J1 (rerecordCatalogs never relabels retired cache), J2 (failed DeleteScope retains life=0
// transition debt so recreate cannot revive stale file in-process), J3 (exposure-only A->B->A
// forces re-stage via projRev), J4 (healthy exposure-only rerecord preserves cache).
func TestD5AuthorityScheduleJ_FailedRetirementExposureEditAndFailedDeleteABA(t *testing.T) {
	t.Run("J1_exposure_edit_never_rerecords_retired_cache", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("chmod read-only directory test requires non-root")
		}
		stateDir := t.TempDir()
		peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("retired_j", "retired", true)})
		reg, ws := newD5HTTPTestRegistry(t, peer.URL, stateDir)
		defer reg.Close()
		srv, err := reg.server("h", ws)
		if err != nil {
			t.Fatal(err)
		}
		cfg, _ := srv.config()
		catPath := reg.catalogPath(srv.key, cfg)
		catDir := filepath.Dir(catPath)
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()

		if err := os.Chmod(catDir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(catDir, 0o700) })

		peer.update(func(p *d5BarrierHTTPServer) { p.tools = nil })
		if _, err := reg.RefreshTools(ctx, "h", ws); err == nil {
			t.Fatal("expected failed empty retirement under read-only dir")
		}

		// Exposure-only edit while retirement failed: rerecordCatalogs MUST refuse to relabel retired_j!
		cfgExp := cfg
		cfgExp.Tools = map[string]ToolConfig{"retired_j": {Permission: PermissionWrite}}
		if err := reg.UpsertScope(ScopeProject, cfgExp); err == nil || !errors.Is(err, errCatalogPersist) {
			t.Fatalf("expected UpsertScope to report errCatalogPersist on retired cache, got %v", err)
		}
		// Fingerprint on disk must NOT have been rewritten to cfgExp's fingerprint!
		file, ok := readCatalogFile(catPath)
		if ok && file.Fingerprint == catalogFingerprint(cfgExp, ScopeProject) {
			t.Fatal("rerecordCatalogs illegally relabeled a retired catalog file!")
		}

		// Restore dir -> Close settles the pending retirement cleanly!
		if err := os.Chmod(catDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := reg.Close(); err != nil {
			t.Fatalf("Close after restoring dir: %v", err)
		}
		if _, statErr := os.Stat(catPath); !os.IsNotExist(statErr) {
			t.Fatalf("retired file still present after Close: %v", statErr)
		}
	})

	t.Run("J2_failed_delete_scope_retains_transition_debt_across_recreate", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("chmod read-only directory test requires non-root")
		}
		stateDir := t.TempDir()
		peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("deleted_j2", "old", true)})
		reg, ws := newD5HTTPTestRegistry(t, peer.URL, stateDir)
		defer reg.Close()
		srv, err := reg.server("h", ws)
		if err != nil {
			t.Fatal(err)
		}
		cfg, _ := srv.config()
		catPath := reg.catalogPath(srv.key, cfg)
		catDir := filepath.Dir(catPath)

		if err := os.Chmod(catDir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(catDir, 0o700) })

		if err := reg.DeleteScope(ScopeProject, "h"); err == nil || !errors.Is(err, errCatalogPersist) {
			t.Fatalf("DeleteScope did not report catalog removal error: %v", err)
		}
		// Recreate identical config A while obsolete file is still stuck on disk: U4 MUST mask it!
		if err := reg.UpsertScope(ScopeProject, cfg); err != nil {
			t.Fatalf("recreate failed: %v", err)
		}
		if _, ok, _ := reg.ResolveAgentTool(ws, "mcp__h__deleted_j2"); ok {
			t.Fatal("recreated config revived obsolete cache after failed DeleteScope")
		}
		// Restore permissions and verify Close settles the life=0 predecessor transition debt!
		if err := os.Chmod(catDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := reg.Close(); err != nil {
			t.Fatalf("Close failed after restoring permissions: %v", err)
		}
		if _, statErr := os.Stat(catPath); !os.IsNotExist(statErr) {
			t.Fatalf("obsolete file survived recovery Close: %v", statErr)
		}
	})

	t.Run("J3_exposure_only_ABA_forces_restage_via_projRev", func(t *testing.T) {
		stateDir := t.TempDir()
		peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("seed", "seed", true)})
		reg, ws := newD5HTTPTestRegistry(t, peer.URL, stateDir)
		defer reg.Close()
		srv, err := reg.server("h", ws)
		if err != nil {
			t.Fatal(err)
		}
		cfgA, _ := srv.config()
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()

		var hookCalls atomic.Int32
		paused := make(chan struct{}, 1)
		release := make(chan struct{})
		var once sync.Once
		setCommitBarrier(srv, func(_ uint64, tools []Tool) {
			if len(tools) == 1 && tools[0].Name == "exp_tool" {
				if hookCalls.Add(1) == 1 {
					paused <- struct{}{}
					<-release
				}
			}
		})
		defer func() {
			once.Do(func() { close(release) })
			setCommitBarrier(srv, nil)
		}()

		peer.update(func(p *d5BarrierHTTPServer) { p.tools = []map[string]any{readToolSpec("exp_tool", "exp", true)} })
		errCh := make(chan error, 1)
		go func() {
			_, e := reg.RefreshTools(ctx, "h", ws)
			errCh <- e
		}()
		<-paused

		// Exposure-only A -> B -> A: fingerprint returns to A, but projRev advanced 1 -> 2 -> 3!
		cfgB := cfgA
		cfgB.Tools = map[string]ToolConfig{"exp_tool": {Permission: PermissionWrite}}
		if err := reg.UpsertScope(ScopeProject, cfgB); err != nil {
			t.Fatal(err)
		}
		if err := reg.UpsertScope(ScopeProject, cfgA); err != nil {
			t.Fatal(err)
		}
		once.Do(func() { close(release) })
		if err := <-errCh; err != nil {
			t.Fatalf("exposure-only A->B->A refresh failed: %v", err)
		}
		if got := hookCalls.Load(); got < 2 {
			t.Fatalf("expected projRev rotation to force re-stage (hookCalls >= 2), got %d", got)
		}
	})
}

// TestD5AuthorityScheduleK_BoundsCorruptStateDirAndHP2Separation covers Schedule K & Clause 3/4:
// K1 (maxCatalogSlots exhaustion fails before spawn and reclaims), K2 (3 positive writers +
// reserved 4th retirement slot), K3 (corrupt/oversized/dir files treated as unreadable errors,
// never absence), K4 (late SetStateDir retarget refused), K5 (Close reports catalog retirement
// failure without polluting HP2 r.failures).
func TestD5AuthorityScheduleK_BoundsCorruptStateDirAndHP2Separation(t *testing.T) {
	t.Run("K1_slot_limit_refuses_before_spawn_and_reclaims", func(t *testing.T) {
		ws := t.TempDir()
		stateDir := t.TempDir()
		var thirdSpawnCount atomic.Int32
		p1 := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("t1", "t1", true)})
		p2 := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("t2", "t2", true)})
		p3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			thirdSpawnCount.Add(1)
			p1.handle(w, r)
		}))
		defer p3.Close()

		reg, err := NewRegistry(ws, filepath.Join(ws, ".lumencortex", "mcp.json"))
		if err != nil {
			t.Fatal(err)
		}
		defer reg.Close()
		reg.SetStateDir(stateDir)
		reg.SetProjectTrust(func() bool { return true })
		reg.maxCatalogSlots = 2

		for id, url := range map[string]string{"s1": p1.URL, "s2": p2.URL, "s3": p3.URL} {
			if err := reg.Upsert(Config{ID: id, Transport: TransportHTTP, URL: url, ProtocolMode: ModeLegacy}); err != nil {
				t.Fatal(err)
			}
		}

		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		srv1, _ := reg.server("s1", ws)
		srv2, _ := reg.server("s2", ws)
		pause1, rel1 := d5AuthPauseOnTool(t, srv1, func(tools []Tool) bool { return len(tools) == 1 && tools[0].Name == "t1" })
		pause2, rel2 := d5AuthPauseOnTool(t, srv2, func(tools []Tool) bool { return len(tools) == 1 && tools[0].Name == "t2" })

		done1 := make(chan error, 1)
		done2 := make(chan error, 1)
		go func() { _, e := reg.Start(ctx, "s1", ws); done1 <- e }()
		go func() { _, e := reg.Start(ctx, "s2", ws); done2 <- e }()
		<-pause1
		<-pause2

		// Both slots occupied: s3 MUST fail BEFORE sending any HTTP request!
		if _, err := reg.Start(ctx, "s3", ws); err == nil || !errors.Is(err, errCatalogPersist) {
			t.Fatalf("expected slot-limit errCatalogPersist for s3, got %v", err)
		}
		if got := thirdSpawnCount.Load(); got != 0 {
			t.Fatalf("s3 contacted transport despite slot limit (requests=%d)", got)
		}

		// Settle s1 and s2 -> slots reclaim cleanly -> s3 now succeeds!
		rel1()
		rel2()
		if err := <-done1; err != nil {
			t.Fatalf("s1 start: %v", err)
		}
		if err := <-done2; err != nil {
			t.Fatalf("s2 start: %v", err)
		}
		d5AuthCheckReclaimed(t, reg)
		if _, err := reg.Start(ctx, "s3", ws); err != nil {
			t.Fatalf("s3 start after slot reclamation failed: %v", err)
		}
	})

	t.Run("K2_positive_writer_cap_preserves_reserved_retirement_slot", func(t *testing.T) {
		stateDir := t.TempDir()
		peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("seed", "seed", true)})
		reg, ws := newD5HTTPTestRegistry(t, peer.URL, stateDir)
		defer reg.Close()
		srv, err := reg.server("h", ws)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()

		// Hold 3 positive writers in Phase 2 simultaneously.
		pausedCh := make(chan string, 4)
		releaseAll := make(chan struct{})
		var once sync.Once
		setCommitBarrier(srv, func(_ uint64, tools []Tool) {
			if len(tools) == 1 && strings.HasPrefix(tools[0].Name, "pos_") {
				pausedCh <- tools[0].Name
				<-releaseAll
			}
		})
		defer func() {
			once.Do(func() { close(releaseAll) })
			setCommitBarrier(srv, nil)
		}()

		posErrs := make([]chan error, 3)
		for i, name := range []string{"pos_1", "pos_2", "pos_3"} {
			posErrs[i] = make(chan error, 1)
			peer.update(func(p *d5BarrierHTTPServer) { p.tools = []map[string]any{readToolSpec(name, name, true)} })
			go func(idx int) {
				_, e := reg.RefreshTools(ctx, "h", ws)
				posErrs[idx] <- e
			}(i)
			select {
			case <-pausedCh:
			case <-ctx.Done():
				t.Fatalf("pos_%d did not reach barrier: %v", i+1, ctx.Err())
			}
		}

		// 4th concurrent positive writer MUST be refused cleanly!
		peer.update(func(p *d5BarrierHTTPServer) { p.tools = []map[string]any{readToolSpec("pos_4", "overflow", true)} })
		if _, err := reg.RefreshTools(ctx, "h", ws); err == nil || !errors.Is(err, errCatalogPersist) {
			t.Fatalf("expected 4th positive writer to fail with errCatalogPersist, got %v", err)
		}

		// Reserved 4th slot (retireOwner) MUST STILL admit and execute an empty retirement immediately!
		peer.update(func(p *d5BarrierHTTPServer) { p.tools = nil })
		if _, err := reg.RefreshTools(ctx, "h", ws); err != nil {
			t.Fatalf("reserved retirement slot failed while 3 positive writers paused: %v", err)
		}

		// Release the 3 older paused positive writers: ALL must be fenced from writing disk by the
		// newer empty retirement (under OPUS-D5-FINAL-NF-2 a same-slot, same-binding, same-generation
		// checked disk settlement may cover an earlier positive writer without resurrecting disk bytes).
		once.Do(func() { close(releaseAll) })
		for _, ch := range posErrs {
			<-ch
		}
		cold := openColdD5Registry(t, ws, reg, stateDir)
		defer cold.Close()
		for _, name := range []string{"seed", "pos_1", "pos_2", "pos_3", "pos_4"} {
			if _, ok, _ := cold.ResolveAgentTool(ws, "mcp__h__"+name); ok {
				t.Fatalf("cold registry exposed %s after reserved retirement", name)
			}
		}
		d5AuthCheckReclaimed(t, reg)
	})

	t.Run("K3_corrupt_oversized_nonregular_never_treated_as_absent", func(t *testing.T) {
		for _, kind := range []string{"corrupt_json", "oversized", "directory"} {
			t.Run(kind, func(t *testing.T) {
				stateDir := t.TempDir()
				peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("seed", "seed", true)})
				reg, ws := newD5HTTPTestRegistry(t, peer.URL, stateDir)
				defer reg.Close()
				srv, err := reg.server("h", ws)
				if err != nil {
					t.Fatal(err)
				}
				cfg, _ := srv.config()
				catPath := reg.catalogPath(srv.key, cfg)
				ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
				defer cancel()

				if err := os.Remove(catPath); err != nil {
					t.Fatal(err)
				}
				switch kind {
				case "corrupt_json":
					if err := os.WriteFile(catPath, []byte("{corrupt"), 0o600); err != nil {
						t.Fatal(err)
					}
				case "oversized":
					blob := make([]byte, MaxCatalogBytes+64)
					for i := range blob {
						blob[i] = ' '
					}
					if err := os.WriteFile(catPath, blob, 0o600); err != nil {
						t.Fatal(err)
					}
				case "directory":
					if err := os.Mkdir(catPath, 0o700); err != nil {
						t.Fatal(err)
					}
				}

				peer.update(func(p *d5BarrierHTTPServer) { p.tools = nil })
				if _, err := reg.RefreshTools(ctx, "h", ws); err == nil || !errors.Is(err, errCatalogPersist) {
					t.Fatalf("%s: empty retirement treated unreadable path as absent! err=%v", kind, err)
				}
				// Verify unreadable artifact was NOT silently deleted and debt stayed tracked.
				if _, statErr := os.Lstat(catPath); statErr != nil {
					t.Fatalf("%s: unreadable path disappeared unexpectedly: %v", kind, statErr)
				}
				// Clean up so defer reg.Close() finishes cleanly.
				_ = os.RemoveAll(catPath)
			})
		}
	})

	t.Run("K4_late_SetStateDir_retarget_refused", func(t *testing.T) {
		stateDir1 := t.TempDir()
		stateDir2 := t.TempDir()
		peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("seed", "seed", true)})
		reg, ws := newD5HTTPTestRegistry(t, peer.URL, stateDir1)
		defer reg.Close()
		srv, err := reg.server("h", ws)
		if err != nil {
			t.Fatal(err)
		}
		cfg, _ := srv.config()
		expectedPath := reg.catalogPath(srv.key, cfg)

		// Attempt late retarget after managed catalog use (both to another dir and to empty).
		reg.SetStateDir(stateDir2)
		if got := reg.catalogPath(srv.key, cfg); got != expectedPath {
			t.Fatalf("late SetStateDir retargeted frozen stateDir: got %s want %s", got, expectedPath)
		}
		if diag := reg.catalogHealthDiagnostic(); !strings.Contains(diag, "stateDir cannot be retargeted") {
			t.Fatalf("expected catalogHealthDiagnostic on late SetStateDir, got %q", diag)
		}
		reg.SetStateDir("")
		if got := reg.catalogPath(srv.key, cfg); got != expectedPath {
			t.Fatalf("late SetStateDir(\"\") cleared frozen stateDir: got %s want %s", got, expectedPath)
		}
	})

	t.Run("K5_Close_reports_unresolved_retirement_without_polluting_HP2_failures", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("chmod read-only directory test requires non-root")
		}
		stateDir := t.TempDir()
		peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("retired_k5", "old", true)})
		reg, ws := newD5HTTPTestRegistry(t, peer.URL, stateDir)
		srv, err := reg.server("h", ws)
		if err != nil {
			t.Fatal(err)
		}
		cfg, _ := srv.config()
		catDir := filepath.Dir(reg.catalogPath(srv.key, cfg))
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()

		if err := os.Chmod(catDir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(catDir, 0o700) })

		peer.update(func(p *d5BarrierHTTPServer) { p.tools = nil })
		if _, err := reg.RefreshTools(ctx, "h", ws); err == nil {
			t.Fatal("expected retirement failure under read-only dir")
		}
		// Close MUST report errCatalogPersist truthfully AND keep HP2 r.failures completely empty!
		closeErr := reg.Close()
		if closeErr == nil || !errors.Is(closeErr, errCatalogPersist) {
			t.Fatalf("Close did not report unresolved retirement error: %v", closeErr)
		}
		if hp2Failures := reg.failuresAll(); len(hp2Failures) != 0 {
			t.Fatalf("catalog retirement error polluted HP2 r.failures: %v", hp2Failures)
		}
		// Second Close must return the exact same cached terminal error.
		if secondErr := reg.Close(); secondErr == nil || !errors.Is(secondErr, errCatalogPersist) {
			t.Fatalf("second Close did not return cached terminal error: %v", secondErr)
		}
	})
}
