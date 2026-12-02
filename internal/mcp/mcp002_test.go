package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestMCP002_DeleteGlobalPreservesShadowedProjectCatalog verifies MCP-002 part 1:
// deleting a global MCP entry shadowed by a trusted project entry with the same ID must remove
// only the global entry's fingerprinted catalog and preserve the project entry's catalog.
func TestMCP002_DeleteGlobalPreservesShadowedProjectCatalog(t *testing.T) {
	ws := t.TempDir()
	globalPath := filepath.Join(t.TempDir(), "global-mcp.json")
	projectPath := filepath.Join(ws, ".lumencortex", "mcp.json")
	stateDir := filepath.Join(t.TempDir(), "mcp-catalog")

	reg, err := NewLayeredRegistry(ws, globalPath, projectPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reg.Close() })
	reg.SetStateDir(stateDir)
	reg.SetProjectTrust(func() bool { return true })

	globalCfg := Config{ID: "shared", Transport: TransportHTTP, URL: "http://127.0.0.1:1/global", ProtocolMode: ModeLegacy}
	projectCfg := Config{ID: "shared", Transport: TransportHTTP, URL: "http://127.0.0.1:2/project", ProtocolMode: ModeLegacy}
	if err := reg.UpsertScope(ScopeGlobal, globalCfg); err != nil {
		t.Fatal(err)
	}
	if err := reg.UpsertScope(ScopeProject, projectCfg); err != nil {
		t.Fatal(err)
	}

	// Seed a recorded catalog fingerprinted for the trusted project definition.
	key := instanceKey(ws, "shared")
	reg.saveCatalog(key, projectCfg, ScopeProject, []Tool{{Name: "project_tool", Description: "from project"}})
	catPath := reg.catalogPath(key, projectCfg)
	if _, err := os.Stat(catPath); err != nil {
		t.Fatalf("expected project catalog at %s: %v", catPath, err)
	}

	// Delete the shadowed global entry: project catalog MUST survive because fingerprints differ!
	if err := reg.DeleteScope(ScopeGlobal, "shared"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(catPath); err != nil {
		t.Fatalf("deleting shadowed global entry wiped project catalog: %v", err)
	}

	// Deleting the project entry removes its own fingerprinted catalog.
	if err := reg.DeleteScope(ScopeProject, "shared"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(catPath); !os.IsNotExist(err) {
		t.Fatalf("expected project catalog removed after deleting project entry, stat err=%v", err)
	}
}

// TestMCP002_DeleteDuringInFlightStartDropsClientAndSkipsCatalog verifies MCP-002 part 2:
// when a server is deleted while its initial Start()/ensure() handshake is in flight, the late
// client is closed immediately, never installed into a detached server, and never persists a stale
// catalog file to disk.
func TestMCP002_DeleteDuringInFlightStartDropsClientAndSkipsCatalog(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var rpc struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&rpc)
		w.Header().Set("Content-Type", "application/json")
		switch rpc.Method {
		case "initialize":
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      rpc.ID,
				"result": map[string]any{
					"protocolVersion": ProtocolLegacy,
					"serverInfo":      map[string]any{"name": "slow"},
					"capabilities":    map[string]any{"tools": map[string]any{}},
				},
			})
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      rpc.ID,
				"result": map[string]any{
					"tools": []map[string]any{{"name": "ghost_tool", "inputSchema": map[string]any{"type": "object"}}},
				},
			})
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()

	ws := t.TempDir()
	globalPath := filepath.Join(t.TempDir(), "global-mcp.json")
	projectPath := filepath.Join(ws, ".lumencortex", "mcp.json")
	stateDir := filepath.Join(t.TempDir(), "mcp-catalog")

	reg, err := NewLayeredRegistry(ws, globalPath, projectPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reg.Close() })
	reg.SetStateDir(stateDir)
	reg.SetProjectTrust(func() bool { return true })

	cfg := Config{ID: "slowhttp", Transport: TransportHTTP, URL: srv.URL, ProtocolMode: ModeLegacy}
	if err := reg.UpsertScope(ScopeProject, cfg); err != nil {
		t.Fatal(err)
	}

	startErrCh := make(chan error, 1)
	go func() {
		_, err := reg.Start(context.Background(), "slowhttp", ws)
		startErrCh <- err
	}()

	select {
	case <-started:
	case err := <-startErrCh:
		t.Fatalf("Start exited before initialize arrived: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for in-flight initialize")
	}

	// Delete the server WHILE initialize is blocked!
	if err := reg.DeleteScope(ScopeProject, "slowhttp"); err != nil {
		t.Fatal(err)
	}
	close(release)

	select {
	case err := <-startErrCh:
		if err == nil {
			t.Fatal("in-flight Start succeeded after DeleteScope; want ErrNotConnected")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("in-flight Start did not exit")
	}

	// Stale catalog MUST NOT have been written to disk after DeleteScope!
	catPath := reg.catalogPath(instanceKey(ws, "slowhttp"), cfg)
	if _, err := os.Stat(catPath); !os.IsNotExist(err) {
		t.Fatalf("stale catalog written after in-flight delete at %s (err=%v)", catPath, err)
	}
}
