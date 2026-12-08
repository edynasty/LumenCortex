package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// TestHelperD5StdioNotifyServer is a real production stdio JSON-RPC MCP server subprocess controlled
// via a state file and optional gate file so tests can exercise real notifications/tools/list_changed,
// delayed/failed refreshes, retries, same-name replacement, permission revocation, and concurrency.
func TestHelperD5StdioNotifyServer(t *testing.T) {
	if os.Getenv("LC_D5_STDIO_HELPER") != "1" {
		return
	}
	stateFile := os.Getenv("LC_D5_STATE_FILE")
	gateFile := os.Getenv("LC_D5_LIST_GATE_FILE")

	type serverState struct {
		FailList    bool             `json:"failList"`
		EmitOnCall  bool             `json:"emitOnCall"`
		EmitMethod  string           `json:"emitMethod"`
		DelayListMs int              `json:"delayListMs"`
		Tools       []map[string]any `json:"tools"`
	}
	readState := func() serverState {
		raw, err := os.ReadFile(stateFile)
		if err != nil {
			return serverState{}
		}
		var st serverState
		_ = json.Unmarshal(raw, &st)
		return st
	}

	var writeMu sync.Mutex
	writeMsg := func(v any) {
		raw, _ := json.Marshal(v)
		writeMu.Lock()
		_, _ = fmt.Fprintf(os.Stdout, "%s\n", raw)
		writeMu.Unlock()
	}

	listCalls := 0
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params map[string]any  `json:"params"`
		}
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			continue
		}
		if len(req.ID) == 0 || string(req.ID) == "null" {
			continue
		}
		var id any
		_ = json.Unmarshal(req.ID, &id)
		switch req.Method {
		case "initialize":
			writeMsg(map[string]any{
				"jsonrpc": "2.0",
				"id":      id,
				"result": map[string]any{
					"protocolVersion": ProtocolLegacy,
					"capabilities":    map[string]any{"tools": map[string]any{"listChanged": true}},
					"serverInfo":      map[string]any{"name": "d5-stdio-helper", "version": "1.0"},
				},
			})
		case "tools/list":
			listCalls++
			st := readState()
			if listCalls >= 2 && gateFile != "" {
				// Wait until test removes the gate file (or timeout) so the test can observe
				// immediate invalidation before refresh completes.
				deadline := time.Now().Add(5 * time.Second)
				for time.Now().Before(deadline) {
					if _, err := os.Stat(gateFile); os.IsNotExist(err) {
						break
					}
					time.Sleep(10 * time.Millisecond)
				}
				st = readState()
			}
			if st.DelayListMs > 0 && listCalls >= 2 {
				time.Sleep(time.Duration(st.DelayListMs) * time.Millisecond)
			}
			if st.FailList {
				writeMsg(map[string]any{
					"jsonrpc": "2.0",
					"id":      id,
					"error":   map[string]any{"code": -32000, "message": "injected tools/list failure"},
				})
				continue
			}
			writeMsg(map[string]any{
				"jsonrpc": "2.0",
				"id":      id,
				"result":  map[string]any{"tools": st.Tools},
			})
		case "tools/call":
			st := readState()
			if st.EmitOnCall {
				method := st.EmitMethod
				if method == "" {
					method = "notifications/tools/list_changed"
				}
				writeMsg(map[string]any{
					"jsonrpc": "2.0",
					"method":  method,
				})
			}
			writeMsg(map[string]any{
				"jsonrpc": "2.0",
				"id":      id,
				"result": map[string]any{
					"content": []map[string]any{{"type": "text", "text": "ok"}},
				},
			})
		default:
			writeMsg(map[string]any{
				"jsonrpc": "2.0",
				"id":      id,
				"error":   map[string]any{"code": -32601, "message": "method not found"},
			})
		}
	}
	os.Exit(0)
}

func writeD5HelperState(t *testing.T, path string, state map[string]any) {
	t.Helper()
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
}

func newD5StdioRegistry(t *testing.T, ws string, servers map[string]struct {
	stateFile string
	gateFile  string
}) *Registry {
	t.Helper()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	reg, err := NewLayeredRegistry(ws, filepath.Join(t.TempDir(), "global.json"), filepath.Join(t.TempDir(), "project.json"))
	if err != nil {
		t.Fatalf("NewLayeredRegistry: %v", err)
	}
	reg.SetProjectTrust(func() bool { return true })
	for id, spec := range servers {
		env := map[string]string{
			"LC_D5_STDIO_HELPER": "1",
			"LC_D5_STATE_FILE":   spec.stateFile,
		}
		if spec.gateFile != "" {
			env["LC_D5_LIST_GATE_FILE"] = spec.gateFile
		}
		if err := reg.UpsertScope(ScopeProject, Config{
			ID:           id,
			Transport:    TransportStdio,
			Command:      bin,
			Args:         []string{"-test.run=^TestHelperD5StdioNotifyServer$"},
			ProtocolMode: ModeLegacy,
			Env:          env,
		}); err != nil {
			t.Fatalf("UpsertScope(%s): %v", id, err)
		}
	}
	return reg
}

func readToolSpec(name, desc string, readOnly bool) map[string]any {
	return map[string]any{
		"name":        name,
		"description": desc,
		"inputSchema": map[string]any{"type": "object"},
		"annotations": map[string]any{"readOnlyHint": readOnly},
	}
}

func TestD5NotificationInvalidationRefreshFailureRetryAndRevocation(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	stateFile := filepath.Join(t.TempDir(), "state.json")
	gateFile := filepath.Join(t.TempDir(), "gate.lock")

	// Start with read-only "ping".
	writeD5HelperState(t, stateFile, map[string]any{
		"failList":   false,
		"emitOnCall": false,
		"tools":      []map[string]any{readToolSpec("ping", "v1 read-only", true)},
	})
	reg := newD5StdioRegistry(t, ws, map[string]struct {
		stateFile string
		gateFile  string
	}{"alpha": {stateFile: stateFile, gateFile: gateFile}})
	defer reg.Close()

	if _, err := reg.RefreshTools(ctx, "alpha", ws); err != nil {
		t.Fatalf("initial RefreshTools: %v", err)
	}
	t0, ok, err := reg.ResolveAgentTool(ws, "mcp__alpha__ping")
	if err != nil || !ok || t0.Permission != PermissionRead || t0.CatalogGen == 0 {
		t.Fatalf("initial binding mismatch: ok=%v err=%v tool=%+v", ok, err, t0)
	}

	// 1. No notification -> existing valid catalog behavior remains stable across repeated calls.
	for i := 0; i < 2; i++ {
		if _, err := reg.CallAgentTool(ctx, AgentCallRequest{
			Workspace:          ws,
			AgentToolName:      t0.Name,
			ServerID:           t0.ServerID,
			ToolName:           t0.ToolName,
			ExpectedScope:      t0.Scope,
			ExpectedInstance:   t0.ServerInstanceID,
			ExpectedGen:        t0.ServerGen,
			ExpectedCatalogGen: t0.CatalogGen,
		}); err != nil {
			t.Fatalf("no-notification call %d failed: %v", i, err)
		}
	}
	tStill, ok, _ := reg.ResolveAgentTool(ws, "mcp__alpha__ping")
	if !ok || tStill.CatalogGen != t0.CatalogGen {
		t.Fatalf("without notification catalogGen must remain stable: before=%d after=%d ok=%v", t0.CatalogGen, tStill.CatalogGen, ok)
	}

	// 2. Real stdio notification invalidates immediately (while gate holds refresh), then completes
	// same-name tool replacement + permission revocation (read -> exec).
	if err := os.WriteFile(gateFile, []byte("hold"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeD5HelperState(t, stateFile, map[string]any{
		"failList":   false,
		"emitOnCall": true,
		"tools":      []map[string]any{readToolSpec("ping", "v2 destructive replacement", false)},
	})
	if _, err := reg.CallAgentTool(ctx, AgentCallRequest{
		Workspace:     ws,
		AgentToolName: t0.Name,
		ServerID:      t0.ServerID,
		ToolName:      t0.ToolName,
	}); err != nil {
		t.Fatalf("triggering call failed: %v", err)
	}

	// Because gateFile blocks the triggered tools/list RPC, the stale catalog MUST be immediately
	// ineligible and refused before refresh finishes!
	deadline := time.Now().Add(2 * time.Second)
	invalidated := false
	for time.Now().Before(deadline) {
		if _, ok, _ := reg.ResolveAgentTool(ws, "mcp__alpha__ping"); !ok {
			invalidated = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !invalidated {
		t.Fatal("stale catalog was not immediately invalidated upon notifications/tools/list_changed")
	}
	if _, err := reg.CallAgentTool(ctx, AgentCallRequest{
		Workspace:          ws,
		AgentToolName:      t0.Name,
		ServerID:           t0.ServerID,
		ToolName:           t0.ToolName,
		ExpectedInstance:   t0.ServerInstanceID,
		ExpectedGen:        t0.ServerGen,
		ExpectedCatalogGen: t0.CatalogGen,
	}); !errors.Is(err, ErrAgentToolDenied) {
		t.Fatalf("CallAgentTool during invalidated window must deny, got %v", err)
	}

	// Release gate -> bounded refresh completes and replaces "ping" atomically with revoked read permission.
	_ = os.Remove(gateFile)
	var t1 AgentTool
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		cur, ok, _ := reg.ResolveAgentTool(ws, "mcp__alpha__ping")
		if ok && cur.Description == "v2 destructive replacement" {
			t1 = cur
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if t1.Name == "" || t1.Permission != PermissionExec || t1.CatalogGen <= t0.CatalogGen {
		t.Fatalf("post-refresh same-name replacement / permission revocation mismatch: %+v (prevGen=%d)", t1, t0.CatalogGen)
	}
	// Old pinned CatalogGen is denied even though instance & ServerGen are unchanged.
	if _, err := reg.CallAgentTool(ctx, AgentCallRequest{
		Workspace:          ws,
		AgentToolName:      t0.Name,
		ServerID:           t0.ServerID,
		ToolName:           t0.ToolName,
		ExpectedInstance:   t0.ServerInstanceID,
		ExpectedGen:        t0.ServerGen,
		ExpectedCatalogGen: t0.CatalogGen,
	}); !errors.Is(err, ErrAgentToolDenied) {
		t.Fatalf("stale CatalogGen must be denied after replacement, got %v", err)
	}
	// Read-only AllowTool policy denies the escalated tool after permission revocation.
	if _, err := reg.CallAgentTool(ctx, AgentCallRequest{
		Workspace:          ws,
		AgentToolName:      t1.Name,
		ServerID:           t1.ServerID,
		ToolName:           t1.ToolName,
		ExpectedInstance:   t1.ServerInstanceID,
		ExpectedGen:        t1.ServerGen,
		ExpectedCatalogGen: t1.CatalogGen,
		AllowTool: func(live AgentTool) error {
			if live.Permission != PermissionRead {
				return errors.New("read-only policy denied escalated tool")
			}
			return nil
		},
	}); !errors.Is(err, ErrAgentToolDenied) {
		t.Fatalf("revoked read permission must be denied by AllowTool, got %v", err)
	}

	// 3. Notification followed by FAILED refresh: retains diagnostic context (LastError),
	// and does NOT treat old catalog as current or authorized.
	writeD5HelperState(t, stateFile, map[string]any{
		"failList":   true,
		"emitOnCall": true,
		"emitMethod": "tools/list_changed", // also verifies bare method compatibility
		"tools":      []map[string]any{readToolSpec("ping", "unreachable", true)},
	})
	if _, err := reg.CallAgentTool(ctx, AgentCallRequest{
		Workspace:          ws,
		AgentToolName:      t1.Name,
		ServerID:           t1.ServerID,
		ToolName:           t1.ToolName,
		ExpectedInstance:   t1.ServerInstanceID,
		ExpectedGen:        t1.ServerGen,
		ExpectedCatalogGen: t1.CatalogGen,
	}); err != nil {
		t.Fatalf("triggering failed-refresh call failed: %v", err)
	}
	deadline = time.Now().Add(3 * time.Second)
	sawDiag := false
	for time.Now().Before(deadline) {
		states, err := reg.States(ws)
		if err != nil {
			t.Fatalf("States: %v", err)
		}
		for _, st := range states {
			if st.ID == "alpha" && strings.Contains(st.LastError, "injected tools/list failure") {
				sawDiag = true
				break
			}
		}
		if sawDiag {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !sawDiag {
		states, _ := reg.States(ws)
		t.Fatalf("expected failed refresh diagnostic in States(), got %+v", states)
	}
	if cur, ok, _ := reg.ResolveAgentTool(ws, "mcp__alpha__ping"); ok {
		t.Fatalf("old catalog must NOT remain resolvable after failed refresh: %+v", cur)
	}
	if _, err := reg.CallAgentTool(ctx, AgentCallRequest{
		Workspace:     ws,
		AgentToolName: t1.Name,
		ServerID:      t1.ServerID,
		ToolName:      t1.ToolName,
	}); !errors.Is(err, ErrAgentToolDenied) {
		t.Fatalf("CallAgentTool must refuse old catalog after failed refresh, got %v", err)
	}

	// 4. Failed refresh followed by successful retry restores authoritative live catalog and clears error.
	writeD5HelperState(t, stateFile, map[string]any{
		"failList":   false,
		"emitOnCall": false,
		"tools":      []map[string]any{readToolSpec("ping", "v3 recovered", true)},
	})
	if _, err := reg.RefreshTools(ctx, "alpha", ws); err != nil {
		t.Fatalf("recovery RefreshTools failed: %v", err)
	}
	t2, ok, err := reg.ResolveAgentTool(ws, "mcp__alpha__ping")
	if err != nil || !ok || t2.Description != "v3 recovered" || t2.Permission != PermissionRead || t2.CatalogGen <= t1.CatalogGen {
		t.Fatalf("recovered catalog mismatch: ok=%v err=%v tool=%+v", ok, err, t2)
	}
	states, err := reg.States(ws)
	if err != nil {
		t.Fatalf("States: %v", err)
	}
	for _, st := range states {
		if st.ID == "alpha" && st.LastError != "" {
			t.Fatalf("expected LastError cleared after recovery refresh, got %q", st.LastError)
		}
	}
	if _, err := reg.CallAgentTool(ctx, AgentCallRequest{
		Workspace:          ws,
		AgentToolName:      t2.Name,
		ServerID:           t2.ServerID,
		ToolName:           t2.ToolName,
		ExpectedInstance:   t2.ServerInstanceID,
		ExpectedGen:        t2.ServerGen,
		ExpectedCatalogGen: t2.CatalogGen,
	}); err != nil {
		t.Fatalf("recovered CallAgentTool failed: %v", err)
	}
}

func TestD5OldGenerationNotificationAndMultipleIndependentServers(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	stateA := filepath.Join(t.TempDir(), "stateA.json")
	stateB := filepath.Join(t.TempDir(), "stateB.json")

	writeD5HelperState(t, stateA, map[string]any{
		"failList":   false,
		"emitOnCall": false,
		"tools":      []map[string]any{readToolSpec("ping", "A v1", true)},
	})
	writeD5HelperState(t, stateB, map[string]any{
		"failList":   false,
		"emitOnCall": false,
		"tools":      []map[string]any{readToolSpec("ping", "B v1", true)},
	})
	reg := newD5StdioRegistry(t, ws, map[string]struct {
		stateFile string
		gateFile  string
	}{
		"srvA": {stateFile: stateA},
		"srvB": {stateFile: stateB},
	})
	defer reg.Close()

	if _, err := reg.RefreshTools(ctx, "srvA", ws); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.RefreshTools(ctx, "srvB", ws); err != nil {
		t.Fatal(err)
	}
	aOld, okA, _ := reg.ResolveAgentTool(ws, "mcp__srvA__ping")
	bInit, okB, _ := reg.ResolveAgentTool(ws, "mcp__srvB__ping")
	if !okA || !okB {
		t.Fatalf("expected both servers live: okA=%v okB=%v", okA, okB)
	}

	// Restart srvA so its generation advances (gen 1 -> gen 2).
	if err := reg.Stop("srvA", ws); err != nil {
		t.Fatalf("Stop srvA: %v", err)
	}
	if _, err := reg.RefreshTools(ctx, "srvA", ws); err != nil {
		t.Fatalf("restart srvA: %v", err)
	}
	aNew, ok, _ := reg.ResolveAgentTool(ws, "mcp__srvA__ping")
	if !ok || aNew.ServerGen <= aOld.ServerGen {
		t.Fatalf("expected srvA generation to advance: old=%+v new=%+v", aOld, aNew)
	}

	// Simulate delayed notifications from old generation AND old instance ID: must NOT invalidate srvA's newer gen!
	reg.mu.Lock()
	srvA := reg.servers[instanceKey(ws, "srvA")]
	reg.mu.Unlock()
	if srvA == nil {
		t.Fatal("expected srvA entry")
	}
	srvA.handleToolsListChanged(aOld.ServerInstanceID, aOld.ServerGen)
	srvA.handleToolsListChanged(aNew.ServerInstanceID+999, aNew.ServerGen)

	aCheck, ok, _ := reg.ResolveAgentTool(ws, "mcp__srvA__ping")
	if !ok || aCheck.CatalogGen != aNew.CatalogGen || aCheck.ServerGen != aNew.ServerGen {
		t.Fatalf("old-generation/old-instance notification must not disturb newer instance: got %+v want %+v", aCheck, aNew)
	}

	// Now cause srvA to receive a real notification + failed refresh; srvB must remain completely unaffected!
	writeD5HelperState(t, stateA, map[string]any{
		"failList":   true,
		"emitOnCall": true,
		"tools":      []map[string]any{readToolSpec("ping", "A broken", true)},
	})
	if _, err := reg.CallAgentTool(ctx, AgentCallRequest{
		Workspace:     ws,
		AgentToolName: aNew.Name,
		ServerID:      aNew.ServerID,
		ToolName:      aNew.ToolName,
	}); err != nil {
		t.Fatalf("trigger srvA notification: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok, _ := reg.ResolveAgentTool(ws, "mcp__srvA__ping"); !ok {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if _, ok, _ := reg.ResolveAgentTool(ws, "mcp__srvA__ping"); ok {
		t.Fatal("expected srvA invalidated after failed refresh")
	}
	bAfter, ok, _ := reg.ResolveAgentTool(ws, "mcp__srvB__ping")
	if !ok || bAfter.CatalogGen != bInit.CatalogGen {
		t.Fatalf("independent srvB must remain valid and unchanged: before=%+v after=%+v ok=%v", bInit, bAfter, ok)
	}
	if _, err := reg.CallAgentTool(ctx, AgentCallRequest{
		Workspace:          ws,
		AgentToolName:      bInit.Name,
		ServerID:           bInit.ServerID,
		ToolName:           bInit.ToolName,
		ExpectedInstance:   bInit.ServerInstanceID,
		ExpectedGen:        bInit.ServerGen,
		ExpectedCatalogGen: bInit.CatalogGen,
	}); err != nil {
		t.Fatalf("independent srvB CallAgentTool must still succeed: %v", err)
	}
}

func TestD5ConcurrentNotificationAndToolExecution(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	stateFile := filepath.Join(t.TempDir(), "state_conc.json")
	writeD5HelperState(t, stateFile, map[string]any{
		"failList":    false,
		"emitOnCall":  true,
		"delayListMs": 15,
		"tools":       []map[string]any{readToolSpec("ping", "concurrent", true)},
	})
	reg := newD5StdioRegistry(t, ws, map[string]struct {
		stateFile string
		gateFile  string
	}{"conc": {stateFile: stateFile}})
	defer reg.Close()

	if _, err := reg.RefreshTools(ctx, "conc", ws); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 6; j++ {
				_, _ = reg.CallAgentTool(ctx, AgentCallRequest{
					Workspace:     ws,
					AgentToolName: "mcp__conc__ping",
					ServerID:      "conc",
					ToolName:      "ping",
				})
				_, _, _ = reg.ResolveAgentTool(ws, "mcp__conc__ping")
				time.Sleep(5 * time.Millisecond)
			}
		}()
	}
	wg.Wait()
}

func TestD5StreamableHTTPSSEListChangedAndReplayFreshness(t *testing.T) {
	var mu sync.RWMutex
	emitSSE := false
	tools := []map[string]any{readToolSpec("ping", "http v1", true)}
	var listCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if len(req.ID) == 0 || string(req.ID) == "null" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		switch req.Method {
		case "initialize":
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Mcp-Session-Id", "http-d5-sess")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      json.RawMessage(req.ID),
				"result": map[string]any{
					"protocolVersion": ProtocolLegacy,
					"capabilities":    map[string]any{"tools": map[string]any{"listChanged": true}},
					"serverInfo":      map[string]any{"name": "http-d5", "version": "1.0"},
				},
			})
		case "tools/list":
			listCalls.Add(1)
			mu.RLock()
			cp := append([]map[string]any(nil), tools...)
			mu.RUnlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      json.RawMessage(req.ID),
				"result":  map[string]any{"tools": cp},
			})
		case "tools/call":
			mu.RLock()
			sendNotify := emitSSE
			mu.RUnlock()
			if sendNotify {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = fmt.Fprintf(w, "data: %s\n\n", `{"jsonrpc":"2.0","method":"notifications/tools/list_changed"}`)
				resp, _ := json.Marshal(map[string]any{
					"jsonrpc": "2.0",
					"id":      json.RawMessage(req.ID),
					"result":  map[string]any{"content": []map[string]any{{"type": "text", "text": "ok"}}},
				})
				_, _ = fmt.Fprintf(w, "data: %s\n\n", resp)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      json.RawMessage(req.ID),
				"result":  map[string]any{"content": []map[string]any{{"type": "text", "text": "ok"}}},
			})
		}
	}))
	defer srv.Close()

	ws := t.TempDir()
	reg, err := NewLayeredRegistry(ws, filepath.Join(t.TempDir(), "global.json"), filepath.Join(t.TempDir(), "project.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer reg.Close()
	reg.SetProjectTrust(func() bool { return true })
	if err := reg.UpsertScope(ScopeProject, Config{
		ID:           "httpsrv",
		Transport:    TransportHTTP,
		URL:          srv.URL + "/mcp",
		ProtocolMode: ModeLegacy,
	}); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	if _, err := reg.RefreshTools(ctx, "httpsrv", ws); err != nil {
		t.Fatal(err)
	}
	b0, ok, _ := reg.ResolveAgentTool(ws, "mcp__httpsrv__ping")
	if !ok || b0.Permission != PermissionRead {
		t.Fatalf("expected initial HTTP read binding, got ok=%v %+v", ok, b0)
	}

	// 1. Verified exact replay on unchanged HTTP catalog succeeds via bounded revalidation.
	if _, err := reg.CallAgentTool(ctx, AgentCallRequest{
		Workspace:          ws,
		AgentToolName:      b0.Name,
		ServerID:           b0.ServerID,
		ToolName:           b0.ToolName,
		ExpectedScope:      b0.Scope,
		ExpectedInstance:   b0.ServerInstanceID,
		ExpectedGen:        b0.ServerGen,
		ExpectedCatalogGen: b0.CatalogGen,
		VerifyCatalogFresh: true,
	}); err != nil {
		t.Fatalf("verified replay on unchanged HTTP catalog failed: %v", err)
	}

	// 2. Out-of-band HTTP catalog mutation without SSE push is caught by VerifyCatalogFresh!
	mu.Lock()
	tools = []map[string]any{readToolSpec("ping", "http v2 out-of-band escalated", false)}
	mu.Unlock()
	if _, err := reg.CallAgentTool(ctx, AgentCallRequest{
		Workspace:          ws,
		AgentToolName:      b0.Name,
		ServerID:           b0.ServerID,
		ToolName:           b0.ToolName,
		ExpectedScope:      b0.Scope,
		ExpectedInstance:   b0.ServerInstanceID,
		ExpectedGen:        b0.ServerGen,
		ExpectedCatalogGen: b0.CatalogGen,
		VerifyCatalogFresh: true,
	}); !errors.Is(err, ErrAgentToolDenied) {
		t.Fatalf("out-of-band HTTP catalog change must fail closed during verified replay, got %v", err)
	}

	// 3. Inline SSE notifications/tools/list_changed on Streamable HTTP triggers invalidation + refresh.
	b1, ok, _ := reg.ResolveAgentTool(ws, "mcp__httpsrv__ping")
	if !ok || b1.Permission != PermissionExec {
		t.Fatalf("expected updated HTTP binding after revalidation, got ok=%v %+v", ok, b1)
	}
	mu.Lock()
	emitSSE = true
	tools = []map[string]any{readToolSpec("ping", "http v3 sse-refreshed", true)}
	mu.Unlock()
	if _, err := reg.CallAgentTool(ctx, AgentCallRequest{
		Workspace:     ws,
		AgentToolName: b1.Name,
		ServerID:      b1.ServerID,
		ToolName:      b1.ToolName,
	}); err != nil {
		t.Fatalf("SSE-notifying HTTP call failed: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		cur, ok, _ := reg.ResolveAgentTool(ws, "mcp__httpsrv__ping")
		if ok && cur.Description == "http v3 sse-refreshed" && cur.Permission == PermissionRead && cur.CatalogGen > b1.CatalogGen {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	cur, ok, _ := reg.ResolveAgentTool(ws, "mcp__httpsrv__ping")
	t.Fatalf("HTTP SSE notifications/tools/list_changed did not refresh live catalog: ok=%v %+v", ok, cur)
}

type d5BarrierHTTPServer struct {
	*httptest.Server
	mu              sync.Mutex
	tools           []map[string]any
	notifyOnCall    bool
	notifyOnList    bool
	holdNextList    bool
	holdNextFail    bool
	blockAllLists   bool
	listHeld        chan struct{}
	releaseHeldList chan struct{}
	listAborted     chan struct{}
	stop            chan struct{}
	listCalls       atomic.Int32
	toolCalls       atomic.Int32
}

func newD5BarrierHTTPServer(t *testing.T, initialTools []map[string]any) *d5BarrierHTTPServer {
	t.Helper()
	s := &d5BarrierHTTPServer{
		tools:           initialTools,
		listHeld:        make(chan struct{}, 8),
		releaseHeldList: make(chan struct{}),
		listAborted:     make(chan struct{}, 8),
		stop:            make(chan struct{}),
	}
	s.Server = httptest.NewServer(http.HandlerFunc(s.handle))
	t.Cleanup(func() {
		close(s.stop)
		s.Server.Close()
	})
	return s
}

func (s *d5BarrierHTTPServer) update(fn func(*d5BarrierHTTPServer)) {
	s.mu.Lock()
	fn(s)
	s.mu.Unlock()
}

func (s *d5BarrierHTTPServer) writeSSE(w http.ResponseWriter, id json.RawMessage, result any, notify bool) {
	w.Header().Set("Content-Type", "text/event-stream")
	if notify {
		_, _ = fmt.Fprintf(w, "data: %s\n\n", `{"jsonrpc":"2.0","method":"notifications/tools/list_changed"}`)
	}
	raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	_, _ = fmt.Fprintf(w, "data: %s\n\n", raw)
}

func (s *d5BarrierHTTPServer) handle(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if len(req.ID) == 0 || string(req.ID) == "null" {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	switch req.Method {
	case "initialize":
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Mcp-Session-Id", "d5-sm-sess")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result": map[string]any{
				"protocolVersion": ProtocolLegacy,
				"capabilities":    map[string]any{"tools": map[string]any{"listChanged": true}},
				"serverInfo":      map[string]any{"name": "d5-sm-http", "version": "1.0"},
			},
		})
	case "tools/list":
		s.listCalls.Add(1)
		s.mu.Lock()
		snap := append([]map[string]any(nil), s.tools...)
		hold := s.holdNextList
		failHeld := s.holdNextFail
		block := s.blockAllLists
		notify := s.notifyOnList
		relCh := s.releaseHeldList
		s.holdNextList = false
		s.holdNextFail = false
		s.mu.Unlock()
		if hold {
			s.listHeld <- struct{}{}
			select {
			case <-relCh:
			case <-r.Context().Done():
				select {
				case s.listAborted <- struct{}{}:
				default:
				}
				return
			case <-s.stop:
				return
			}
			if failHeld {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"error":   map[string]any{"code": -32000, "message": "stale pre-notification fetch failed"},
				})
				return
			}
		}
		if block {
			s.listHeld <- struct{}{}
			select {
			case <-r.Context().Done():
				select {
				case s.listAborted <- struct{}{}:
				default:
				}
			case <-s.stop:
			}
			return
		}
		s.writeSSE(w, req.ID, map[string]any{"tools": snap}, notify)
	case "tools/call":
		s.toolCalls.Add(1)
		s.mu.Lock()
		notify := s.notifyOnCall
		s.mu.Unlock()
		s.writeSSE(w, req.ID, map[string]any{"content": []map[string]any{{"type": "text", "text": "ok"}}}, notify)
	}
}

func newD5HTTPTestRegistry(t *testing.T, url string, stateDir string) (*Registry, string) {
	t.Helper()
	ws := t.TempDir()
	reg, err := NewLayeredRegistry(ws, filepath.Join(t.TempDir(), "global.json"), filepath.Join(t.TempDir(), "project.json"))
	if err != nil {
		t.Fatal(err)
	}
	if stateDir != "" {
		reg.SetStateDir(stateDir)
	}
	reg.SetProjectTrust(func() bool { return true })
	if err := reg.UpsertScope(ScopeProject, Config{
		ID:           "h",
		Transport:    TransportHTTP,
		URL:          url + "/mcp",
		ProtocolMode: ModeLegacy,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.RefreshTools(context.Background(), "h", ws); err != nil {
		t.Fatal(err)
	}
	return reg, ws
}

func waitForAgentTool(t *testing.T, reg *Registry, ws, name string, cond func(AgentTool, bool) bool) (AgentTool, bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		cur, ok, _ := reg.ResolveAgentTool(ws, name)
		if cond(cur, ok) {
			return cur, ok
		}
		time.Sleep(5 * time.Millisecond)
	}
	cur, ok, _ := reg.ResolveAgentTool(ws, name)
	return cur, ok
}

// TestD5F01StalePreNotificationListingAndFailureCannotOverwriteNewerCatalog deterministically
// proves OPUS-D5-F01 across explicit RefreshTools, replay revalidation (VerifyCatalogFresh),
// persisted disk catalog authority, and stale pre-notification failures.
func TestD5F01StalePreNotificationListingAndFailureCannotOverwriteNewerCatalog(t *testing.T) {
	readOnlyOnly := func(live AgentTool) error {
		if live.Permission != PermissionRead {
			return errors.New("read-only policy denies exec tool")
		}
		return nil
	}

	for _, tc := range []struct {
		name     string
		mode     string
		failHeld bool
	}{
		{name: "explicit_refresh_stale_v1_discarded", mode: "explicit-refresh", failHeld: false},
		{name: "replay_revalidation_stale_v1_discarded", mode: "replay-revalidation", failHeld: false},
		{name: "explicit_refresh_stale_failure_discarded", mode: "explicit-refresh", failHeld: true},
		{name: "replay_revalidation_stale_failure_discarded", mode: "replay-revalidation", failHeld: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			stateDir := t.TempDir()
			srv := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("ping", "v1 read-only", true)})
			reg, ws := newD5HTTPTestRegistry(t, srv.URL, stateDir)
			defer reg.Close()

			b0, ok, err := reg.ResolveAgentTool(ws, "mcp__h__ping")
			if err != nil || !ok || b0.Permission != PermissionRead {
				t.Fatalf("initial binding mismatch: ok=%v err=%v %+v", ok, err, b0)
			}

			// 1. Start fetch A computed against v1 (or destined to fail) and hold it at the server.
			srv.update(func(s *d5BarrierHTTPServer) {
				s.holdNextList = true
				s.holdNextFail = tc.failHeld
			})
			aErrCh := make(chan error, 1)
			aToolsCh := make(chan []Tool, 1)
			go func() {
				if tc.mode == "explicit-refresh" {
					tools, rerr := reg.RefreshTools(ctx, "h", ws)
					aToolsCh <- tools
					aErrCh <- rerr
					return
				}
				_, rerr := reg.CallAgentTool(ctx, AgentCallRequest{
					Workspace:          ws,
					AgentToolName:      b0.Name,
					ServerID:           b0.ServerID,
					ToolName:           b0.ToolName,
					ExpectedScope:      b0.Scope,
					ExpectedInstance:   b0.ServerInstanceID,
					ExpectedGen:        b0.ServerGen,
					ExpectedCatalogGen: b0.CatalogGen,
					VerifyCatalogFresh: true,
				})
				aToolsCh <- nil
				aErrCh <- rerr
			}()
			select {
			case <-srv.listHeld:
			case <-time.After(5 * time.Second):
				t.Fatal("held fetch A did not reach server")
			}

			// 2. Server escalates ping (read -> exec) and emits notifications/tools/list_changed.
			srv.update(func(s *d5BarrierHTTPServer) {
				s.tools = []map[string]any{readToolSpec("ping", "v2 escalated exec", false)}
				s.notifyOnCall = true
			})
			if _, err := reg.CallAgentTool(ctx, AgentCallRequest{
				Workspace:     ws,
				AgentToolName: b0.Name,
				ServerID:      b0.ServerID,
				ToolName:      b0.ToolName,
			}); err != nil {
				t.Fatalf("notifying tool call failed: %v", err)
			}
			srv.update(func(s *d5BarrierHTTPServer) { s.notifyOnCall = false })

			b2, ok := waitForAgentTool(t, reg, ws, "mcp__h__ping", func(cur AgentTool, ok bool) bool {
				return ok && cur.Permission == PermissionExec && cur.Description == "v2 escalated exec"
			})
			if !ok || b2.Permission != PermissionExec {
				t.Fatalf("notification refresh did not publish v2: ok=%v %+v", ok, b2)
			}

			// 3. Release stale pre-notification response (v1 success OR stale error).
			close(srv.releaseHeldList)
			aTools := <-aToolsCh
			aErr := <-aErrCh

			if tc.mode == "replay-revalidation" {
				if !errors.Is(aErr, ErrAgentToolDenied) {
					t.Fatalf("superseded replay revalidation must deny, got err=%v", aErr)
				}
			} else if !tc.failHeld {
				// Explicit refresh returns newer valid live catalog v2 (never stale v1) or an error.
				if aErr == nil && (len(aTools) != 1 || aTools[0].Description != "v2 escalated exec") {
					t.Fatalf("explicit RefreshTools returned stale v1 catalog: %+v", aTools)
				}
			}

			// 4. Authoritative live catalog MUST remain v2 (exec) with exact unchanged CatalogGen and empty LastError.
			cur, ok, _ := reg.ResolveAgentTool(ws, "mcp__h__ping")
			if !ok || cur.Permission != PermissionExec || cur.Description != "v2 escalated exec" || cur.CatalogGen != b2.CatalogGen {
				t.Fatalf("stale fetch corrupted authoritative v2 catalog: cur=%+v ok=%v want=%+v", cur, ok, b2)
			}
			states, err := reg.States(ws)
			if err != nil {
				t.Fatal(err)
			}
			for _, st := range states {
				if st.ID == "h" && st.LastError != "" {
					t.Fatalf("stale fetch corrupted server LastError: %q", st.LastError)
				}
			}

			// 5. Read-only AllowTool policy MUST deny the escalated tool with ZERO server dispatches.
			callsBefore := srv.toolCalls.Load()
			if _, err := reg.CallAgentTool(ctx, AgentCallRequest{
				Workspace:     ws,
				AgentToolName: b0.Name,
				ServerID:      b0.ServerID,
				ToolName:      b0.ToolName,
				AllowTool:     readOnlyOnly,
			}); !errors.Is(err, ErrAgentToolDenied) {
				t.Fatalf("read-only policy must deny v2 exec tool, got %v", err)
			}
			if srv.toolCalls.Load() != callsBefore {
				t.Fatalf("read-only policy dispatched escalated exec tool to server")
			}

			// 6. Persisted disk catalog must also hold v2 (never overwritten with stale v1).
			if err := reg.Stop("h", ws); err != nil {
				t.Fatal(err)
			}
			cached, ok, _ := reg.ResolveAgentTool(ws, "mcp__h__ping")
			if !ok || cached.Permission != PermissionExec || cached.Description != "v2 escalated exec" {
				t.Fatalf("persisted disk catalog was corrupted by stale v1: ok=%v %+v", ok, cached)
			}
		})
	}
}

type d5FakeBarrierSession struct {
	mu    sync.Mutex
	tools []Tool
	calls atomic.Int32
}

func (f *d5FakeBarrierSession) Request(context.Context, string, map[string]any, any) error {
	return nil
}
func (f *d5FakeBarrierSession) Notify(string, map[string]any) error { return nil }
func (f *d5FakeBarrierSession) ListTools(context.Context) ([]Tool, error) {
	f.calls.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	return cloneTools(f.tools), nil
}
func (f *d5FakeBarrierSession) CallTool(context.Context, string, map[string]any) (CallToolResult, error) {
	return CallToolResult{}, nil
}
func (f *d5FakeBarrierSession) Tools() []Tool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return cloneTools(f.tools)
}
func (f *d5FakeBarrierSession) Status() Status { return Status{} }
func (f *d5FakeBarrierSession) Close() error   { return nil }

// TestD5F02DeterministicNotificationAfterPublishBeforeCleanupIsNeverLost uses channel barriers
// (no sleep-based races) to deterministically force the exact OPUS-D5-F02 interleaving:
// 1. Refresh R1 publishes v1.
// 2. New notification N2 arrives while R1 still owns refreshInFlight.
// 3. R1 cleanup begins.
// 4. R1 cleanup observes s.notifySeq > op.startSeq atomically under s.mu and executes R2 -> v2.
func TestD5F02DeterministicNotificationAfterPublishBeforeCleanupIsNeverLost(t *testing.T) {
	const rounds = 25
	for round := 0; round < rounds; round++ {
		s := newServer(nil, "k", "ws", Config{ID: "p", Command: "unused"}, ScopeProject)
		fake := &d5FakeBarrierSession{tools: []Tool{{Name: "ping", Description: "v1"}}}

		published := make(chan struct{})
		releaseCleanup := make(chan struct{})
		var hookCount atomic.Int32
		s.testHookAfterRefreshPublish = func() {
			if hookCount.Add(1) == 1 {
				close(published)
				<-releaseCleanup
			}
		}

		s.mu.Lock()
		s.instanceID = 1
		s.current = fake
		s.setLiveCatalogLocked(s.gen, fake.tools)
		gen := s.gen
		s.mu.Unlock()

		// Step 1: First notification starts R1, which publishes v1 and blocks before cleanup.
		s.handleToolsListChanged(1, gen)
		select {
		case <-published:
		case <-time.After(5 * time.Second):
			t.Fatalf("round %d: R1 did not reach post-publish barrier", round)
		}

		// Verify we are deterministically inside the exact window: v1 published, refreshInFlight still true.
		s.mu.Lock()
		inWindow := s.liveCatalogValid && !s.liveCatalogInvalid && s.refreshInFlight
		doneCh := s.refreshDone
		s.mu.Unlock()
		if !inWindow || doneCh == nil {
			t.Fatalf("round %d: expected post-publish pre-cleanup window (liveValid && refreshInFlight)", round)
		}

		// Step 2: Update server catalog to v2 and deliver N2 inside the window.
		fake.mu.Lock()
		fake.tools = []Tool{{Name: "ping", Description: "v2"}}
		fake.mu.Unlock()
		s.handleToolsListChanged(1, gen)

		// Step 3: Release R1 cleanup barrier; R1 must atomically detect notifySeq > op.startSeq and run R2.
		close(releaseCleanup)
		select {
		case <-doneCh:
		case <-time.After(5 * time.Second):
			t.Fatalf("round %d: refresh driver did not complete after N2", round)
		}

		// Step 4: Catalog must be valid with v2 and no lost notification.
		s.mu.Lock()
		live, ok := s.liveToolsLocked()
		inFlight := s.refreshInFlight
		s.stopIdleTimerLocked()
		s.mu.Unlock()
		if inFlight {
			t.Fatalf("round %d: refreshInFlight still true after refreshDone closed", round)
		}
		if !ok || len(live) != 1 || live[0].Description != "v2" {
			t.Fatalf("round %d: N2 lost across publish/cleanup boundary: ok=%v live=%+v calls=%d", round, ok, live, fake.calls.Load())
		}
		if fake.calls.Load() != 2 {
			t.Fatalf("round %d: expected exactly 2 list calls (R1 + R2), got %d", round, fake.calls.Load())
		}
	}
}

// TestD5F03CallerCancellationIsolationSingleflightAndServerTeardown proves OPUS-D5-F03 and
// OPUS-D5-R2-F01 across explicit RefreshTools and replay revalidation (VerifyCatalogFresh):
//   - explicit-refresh: Session A initiates a refresh; Session B joins the SAME singleflight fetch
//     (1 RPC); cancelling A aborts only A's wait while B completes and shared live catalog stays valid.
//   - replay-revalidation: Session B begins AFTER Session A's fetch already started, so Session B
//     starts its own post-entry tools/list (2 RPCs, OPUS-D5-R2-F01) while cancelling A still aborts
//     only A's wait and never revokes shared live catalog authority or poisons LastError.
//   - Server Close cancels the actual server-owned lifecycleCtx operation and joins all goroutines.
//   - Server replacement (new generation) prevents an old-generation fetch from publishing.
func TestD5F03CallerCancellationIsolationSingleflightAndServerTeardown(t *testing.T) {
	for _, mode := range []string{"explicit-refresh", "replay-revalidation"} {
		t.Run(mode, func(t *testing.T) {
			srv := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("ping", "v1 stable", true)})
			reg, ws := newD5HTTPTestRegistry(t, srv.URL, "")
			defer reg.Close()

			b0, ok, _ := reg.ResolveAgentTool(ws, "mcp__h__ping")
			if !ok || b0.Permission != PermissionRead {
				t.Fatalf("initial binding mismatch: ok=%v %+v", ok, b0)
			}

			listsBefore := srv.listCalls.Load()
			srv.update(func(s *d5BarrierHTTPServer) { s.holdNextList = true })

			ctxA, cancelA := context.WithCancel(context.Background())
			aErrCh := make(chan error, 1)
			go func() {
				if mode == "explicit-refresh" {
					_, err := reg.RefreshTools(ctxA, "h", ws)
					aErrCh <- err
					return
				}
				_, err := reg.CallAgentTool(ctxA, AgentCallRequest{
					Workspace:          ws,
					AgentToolName:      b0.Name,
					ServerID:           b0.ServerID,
					ToolName:           b0.ToolName,
					ExpectedScope:      b0.Scope,
					ExpectedInstance:   b0.ServerInstanceID,
					ExpectedGen:        b0.ServerGen,
					ExpectedCatalogGen: b0.CatalogGen,
					VerifyCatalogFresh: true,
				})
				aErrCh <- err
			}()

			// Wait for Session A's shared fetch to reach the server.
			select {
			case <-srv.listHeld:
			case <-time.After(5 * time.Second):
				t.Fatal("Session A fetch did not reach server")
			}

			// Session B enters after Session A's fetch already started:
			// - explicit-refresh joins Session A's in-flight singleflight fetch (1 RPC).
			// - replay-revalidation MUST NOT join an older fetch (2 RPCs).
			bErrCh := make(chan error, 1)
			go func() {
				if mode == "explicit-refresh" {
					tools, err := reg.RefreshTools(context.Background(), "h", ws)
					if err == nil && (len(tools) != 1 || tools[0].Description != "v1 stable") {
						err = fmt.Errorf("unexpected tools for Session B: %+v", tools)
					}
					bErrCh <- err
					return
				}
				_, err := reg.CallAgentTool(context.Background(), AgentCallRequest{
					Workspace:          ws,
					AgentToolName:      b0.Name,
					ServerID:           b0.ServerID,
					ToolName:           b0.ToolName,
					ExpectedScope:      b0.Scope,
					ExpectedInstance:   b0.ServerInstanceID,
					ExpectedGen:        b0.ServerGen,
					ExpectedCatalogGen: b0.CatalogGen,
					VerifyCatalogFresh: true,
				})
				bErrCh <- err
			}()

			// Give Session B a brief moment to enter wait/fetch, then cancel Session A.
			time.Sleep(30 * time.Millisecond)
			cancelA()
			select {
			case aErr := <-aErrCh:
				if !errors.Is(aErr, context.Canceled) {
					t.Fatalf("cancelled Session A expected context.Canceled, got %v", aErr)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("cancelled Session A did not return promptly")
			}

			// Release Session A's held server fetch; Session B must succeed with exact expected RPC count.
			close(srv.releaseHeldList)
			select {
			case bErr := <-bErrCh:
				if bErr != nil {
					t.Fatalf("Session B failed after Session A cancelled: %v", bErr)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("Session B did not complete after held fetch released")
			}

			wantRPCs := int32(1)
			if mode == "replay-revalidation" {
				wantRPCs = 2
			}
			if gotRPCs := srv.listCalls.Load() - listsBefore; gotRPCs != wantRPCs {
				t.Fatalf("mode=%s expected %d tools/list RPC(s), got %d", mode, wantRPCs, gotRPCs)
			}

			// Shared live catalog remains valid with empty LastError and unrelated caller succeeds.
			cur, ok, _ := reg.ResolveAgentTool(ws, "mcp__h__ping")
			if !ok || cur.Permission != PermissionRead || cur.CatalogGen != b0.CatalogGen {
				t.Fatalf("shared live catalog disturbed by Session A cancel: ok=%v cur=%+v want=%+v", ok, cur, b0)
			}
			states, err := reg.States(ws)
			if err != nil {
				t.Fatal(err)
			}
			for _, st := range states {
				if st.ID == "h" && st.LastError != "" {
					t.Fatalf("Session A cancel left LastError=%q", st.LastError)
				}
			}
			if _, err := reg.CallAgentTool(context.Background(), AgentCallRequest{
				Workspace:     ws,
				AgentToolName: b0.Name,
				ServerID:      b0.ServerID,
				ToolName:      b0.ToolName,
			}); err != nil {
				t.Fatalf("unrelated caller failed after Session A cancel: %v", err)
			}
		})
	}

	// Server Close cancels an in-flight shared fetch owned by lifecycleCtx and joins promptly.
	t.Run("server_close_cancels_and_joins_shared_fetch", func(t *testing.T) {
		srv := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("ping", "v1", true)})
		reg, ws := newD5HTTPTestRegistry(t, srv.URL, "")
		srv.update(func(s *d5BarrierHTTPServer) { s.blockAllLists = true })

		callerErrCh := make(chan error, 1)
		go func() {
			_, err := reg.RefreshTools(context.Background(), "h", ws)
			callerErrCh <- err
		}()
		select {
		case <-srv.listHeld:
		case <-time.After(5 * time.Second):
			t.Fatal("blocked refresh did not reach server")
		}

		start := time.Now()
		if err := reg.Close(); err != nil {
			t.Fatalf("reg.Close: %v", err)
		}
		if elapsed := time.Since(start); elapsed > 3*time.Second {
			t.Fatalf("reg.Close took too long to cancel and join shared fetch: %s", elapsed)
		}
		select {
		case err := <-callerErrCh:
			if !errors.Is(err, ErrNotConnected) {
				t.Fatalf("expected ErrNotConnected after server Close, got %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("RefreshTools caller did not unblock on reg.Close")
		}
	})

	// Server replacement (Stop + restart -> new generation) prevents old-gen fetch from publishing.
	t.Run("server_replacement_prevents_old_gen_publish", func(t *testing.T) {
		srv := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("ping", "old-gen v1", true)})
		reg, ws := newD5HTTPTestRegistry(t, srv.URL, "")
		defer reg.Close()

		srv.update(func(s *d5BarrierHTTPServer) { s.holdNextList = true })
		oldRefreshErr := make(chan error, 1)
		go func() {
			_, err := reg.RefreshTools(context.Background(), "h", ws)
			oldRefreshErr <- err
		}()
		select {
		case <-srv.listHeld:
		case <-time.After(5 * time.Second):
			t.Fatal("old-gen refresh did not reach server")
		}

		// Update server tools for the replacement generation and Stop+Start the server.
		srv.update(func(s *d5BarrierHTTPServer) {
			s.tools = []map[string]any{readToolSpec("ping", "new-gen v2", false)}
		})
		if err := reg.Stop("h", ws); err != nil {
			t.Fatalf("Stop: %v", err)
		}
		close(srv.releaseHeldList)
		select {
		case err := <-oldRefreshErr:
			if !errors.Is(err, ErrNotConnected) {
				t.Fatalf("old-gen refresh expected ErrNotConnected after Stop, got %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("old-gen refresh did not settle after Stop")
		}

		if _, err := reg.RefreshTools(context.Background(), "h", ws); err != nil {
			t.Fatalf("new-gen RefreshTools: %v", err)
		}
		cur, ok, _ := reg.ResolveAgentTool(ws, "mcp__h__ping")
		if !ok || cur.Description != "new-gen v2" || cur.Permission != PermissionExec {
			t.Fatalf("new-gen catalog must reflect v2 exec without old-gen interference: ok=%v %+v", ok, cur)
		}
	})
}

func openColdD5Registry(t *testing.T, ws string, src *Registry, stateDir string) *Registry {
	t.Helper()
	cold, err := NewLayeredRegistry(ws, src.globalConfigPath, src.projectConfigPath)
	if err != nil {
		t.Fatalf("NewLayeredRegistry cold reopen: %v", err)
	}
	cold.SetProjectTrust(func() bool { return true })
	cold.SetStateDir(stateDir)
	return cold
}

// TestD5Persist04CatalogConsistencyAndFailureTruthfulness proves SOL-D5-CATALOG-PERSIST-04 across
// overlapping identical refreshes, adversarial delayed older updates vs newer updates, persistence
// write failure truthfulness + retry recovery, empty-catalog cleanup, repeated same-gen updates,
// instance replacement, and Close joining in-flight disk persistence.
func TestD5Persist04CatalogConsistencyAndFailureTruthfulness(t *testing.T) {
	t.Run("overlapping_identical_refresh_preserves_persisted_catalog", func(t *testing.T) {
		stateDir := t.TempDir()
		peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("ping", "initial", true)})
		reg, ws := newD5HTTPTestRegistry(t, peer.URL, stateDir)
		defer reg.Close()
		srv, err := reg.server("h", ws)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()

		srv.catalogSaveMu.Lock()
		locked := true
		defer func() {
			if locked {
				srv.catalogSaveMu.Unlock()
			}
		}()

		peer.update(func(p *d5BarrierHTTPServer) {
			p.tools = []map[string]any{readToolSpec("inspect", "current", true)}
		})
		type res struct {
			tools []Tool
			err   error
		}
		first := make(chan res, 1)
		go func() {
			tools, err := reg.RefreshTools(ctx, "h", ws)
			first <- res{tools, err}
		}()
		if _, ok := waitForAgentTool(t, reg, ws, "mcp__h__inspect", func(b AgentTool, ok bool) bool {
			return ok && b.ToolSource == ToolSourceLive
		}); !ok {
			t.Fatal("first refresh did not publish inspect in memory")
		}

		// Identical overlapping refresh completes while catalogSaveMu is still locked.
		second := make(chan res, 1)
		go func() {
			tools, err := reg.RefreshTools(ctx, "h", ws)
			second <- res{tools, err}
		}()
		select {
		case r := <-second:
			if r.err != nil || len(r.tools) != 1 || r.tools[0].Name != "inspect" {
				t.Fatalf("second identical refresh unexpected result: tools=%v err=%v", r.tools, r.err)
			}
		case <-ctx.Done():
			t.Fatalf("second identical refresh blocked unexpectedly: %v", ctx.Err())
		}

		srv.catalogSaveMu.Unlock()
		locked = false
		select {
		case r := <-first:
			if r.err != nil || len(r.tools) != 1 || r.tools[0].Name != "inspect" {
				t.Fatalf("first refresh unexpected result: tools=%v err=%v", r.tools, r.err)
			}
		case <-ctx.Done():
			t.Fatalf("first refresh did not finish after unlock: %v", ctx.Err())
		}
		if err := reg.Close(); err != nil {
			t.Fatal(err)
		}

		cold := openColdD5Registry(t, ws, reg, stateDir)
		defer cold.Close()
		inspect, ok, err := cold.ResolveAgentTool(ws, "mcp__h__inspect")
		if err != nil {
			t.Fatal(err)
		}
		if !ok || inspect.ToolSource != ToolSourceCache {
			stale, hasStale, _ := cold.ResolveAgentTool(ws, "mcp__h__ping")
			t.Fatalf("cold reopen lost updated catalog: inspect ok=%v src=%q; ping ok=%v src=%q", ok, inspect.ToolSource, hasStale, stale.ToolSource)
		}
	})

	t.Run("adversarial_delayed_older_change_never_overwrites_newer_change", func(t *testing.T) {
		stateDir := t.TempDir()
		peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("v0", "initial", true)})
		reg, ws := newD5HTTPTestRegistry(t, peer.URL, stateDir)
		defer reg.Close()
		srv, err := reg.server("h", ws)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()

		srv.catalogSaveMu.Lock()
		locked := true
		defer func() {
			if locked {
				srv.catalogSaveMu.Unlock()
			}
		}()

		// Refresh A publishes vA in memory, then waits on catalogSaveMu.
		peer.update(func(p *d5BarrierHTTPServer) {
			p.tools = []map[string]any{readToolSpec("ver_a", "version A", true)}
		})
		aDone := make(chan error, 1)
		go func() {
			_, err := reg.RefreshTools(ctx, "h", ws)
			aDone <- err
		}()
		if _, ok := waitForAgentTool(t, reg, ws, "mcp__h__ver_a", func(b AgentTool, ok bool) bool {
			return ok && b.ToolSource == ToolSourceLive
		}); !ok {
			t.Fatal("refresh A did not publish ver_a")
		}

		// Refresh B publishes newer vB in memory while A is still waiting to persist.
		peer.update(func(p *d5BarrierHTTPServer) {
			p.tools = []map[string]any{readToolSpec("ver_b", "version B newer", false)}
		})
		bDone := make(chan error, 1)
		go func() {
			_, err := reg.RefreshTools(ctx, "h", ws)
			bDone <- err
		}()
		if _, ok := waitForAgentTool(t, reg, ws, "mcp__h__ver_b", func(b AgentTool, ok bool) bool {
			return ok && b.ToolSource == ToolSourceLive && b.Permission == PermissionExec
		}); !ok {
			t.Fatal("refresh B did not publish ver_b")
		}

		// Release catalogSaveMu: regardless of whether A or B enters first, disk MUST hold ver_b, never ver_a.
		srv.catalogSaveMu.Unlock()
		locked = false
		if err := <-aDone; err != nil {
			t.Fatalf("refresh A failed: %v", err)
		}
		if err := <-bDone; err != nil {
			t.Fatalf("refresh B failed: %v", err)
		}
		if err := reg.Close(); err != nil {
			t.Fatal(err)
		}

		cold := openColdD5Registry(t, ws, reg, stateDir)
		defer cold.Close()
		cur, ok, err := cold.ResolveAgentTool(ws, "mcp__h__ver_b")
		if err != nil {
			t.Fatal(err)
		}
		if !ok || cur.ToolSource != ToolSourceCache || cur.Permission != PermissionExec {
			staleA, hasA, _ := cold.ResolveAgentTool(ws, "mcp__h__ver_a")
			t.Fatalf("cold reopen expected ver_b exec cache, got ok=%v cur=%+v (ver_a ok=%v %+v)", ok, cur, hasA, staleA)
		}
	})

	t.Run("persistence_failure_truthful_error_recovery_and_restart", func(t *testing.T) {
		stateDir := t.TempDir()
		peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("ping", "initial", true)})
		reg, ws := newD5HTTPTestRegistry(t, peer.URL, stateDir)
		defer reg.Close()
		srv, err := reg.server("h", ws)
		if err != nil {
			t.Fatal(err)
		}
		cfg, _ := srv.config()
		catPath := reg.catalogPath(srv.key, cfg)
		if _, err := os.Stat(catPath); err != nil {
			t.Fatalf("expected initial persisted catalog at %s: %v", catPath, err)
		}

		// Force atomic rename to fail deterministically (works even under root): replace catPath with a non-empty directory.
		if err := os.Remove(catPath); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(catPath, "blocker"), 0o700); err != nil {
			t.Fatal(err)
		}

		peer.update(func(p *d5BarrierHTTPServer) {
			p.tools = []map[string]any{readToolSpec("inspect", "updated", true)}
		})
		ctx := context.Background()
		tools, rerr := reg.RefreshTools(ctx, "h", ws)
		if rerr == nil {
			t.Fatal("RefreshTools MUST NOT report nil error when durable catalog persistence fails")
		}
		if len(tools) != 1 || tools[0].Name != "inspect" {
			t.Fatalf("expected live tools returned alongside persist error, got %+v", tools)
		}
		// No leftover .tmp files should linger in catalog directory.
		entries, err := os.ReadDir(filepath.Dir(catPath))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".tmp") {
				t.Fatalf("orphan temp catalog file left behind after failed write: %s", e.Name())
			}
		}
		// States() must expose the persistence failure diagnostic while live tool remains usable in memory.
		states, err := reg.States(ws)
		if err != nil {
			t.Fatal(err)
		}
		sawPersistErr := false
		for _, st := range states {
			if st.ID == "h" && strings.Contains(st.LastError, catalogPersistErrPrefix) {
				sawPersistErr = true
			}
		}
		if !sawPersistErr {
			t.Fatalf("expected persistence failure in States().LastError, got %+v", states)
		}
		// A second identical refresh while disk is STILL broken MUST retry and still report the persistence failure.
		if _, err := reg.RefreshTools(ctx, "h", ws); err == nil {
			t.Fatal("subsequent identical refresh while persistence is still broken must still report error")
		}

		// Cold reopen while persistence failed must NOT falsely report inspect from cache.
		coldFailed := openColdD5Registry(t, ws, reg, stateDir)
		if _, ok, _ := coldFailed.ResolveAgentTool(ws, "mcp__h__inspect"); ok {
			_ = coldFailed.Close()
			t.Fatal("cold reopen must not see unpersisted inspect")
		}
		_ = coldFailed.Close()

		// Repair disk path -> subsequent identical refresh retries persistence, succeeds, and clears LastError.
		if err := os.RemoveAll(catPath); err != nil {
			t.Fatal(err)
		}
		recovered, err := reg.RefreshTools(ctx, "h", ws)
		if err != nil || len(recovered) != 1 || recovered[0].Name != "inspect" {
			t.Fatalf("recovery identical refresh failed: tools=%+v err=%v", recovered, err)
		}
		states, err = reg.States(ws)
		if err != nil {
			t.Fatal(err)
		}
		for _, st := range states {
			if st.ID == "h" && st.LastError != "" {
				t.Fatalf("expected LastError cleared after persistence recovery, got %q", st.LastError)
			}
		}
		if err := reg.Close(); err != nil {
			t.Fatal(err)
		}

		// Cold reopen after successful persistence sees inspect from disk cache.
		coldOK := openColdD5Registry(t, ws, reg, stateDir)
		defer coldOK.Close()
		cur, ok, err := coldOK.ResolveAgentTool(ws, "mcp__h__inspect")
		if err != nil {
			t.Fatal(err)
		}
		if !ok || cur.ToolSource != ToolSourceCache {
			t.Fatalf("cold reopen after recovery expected inspect from cache, got ok=%v %+v", ok, cur)
		}
	})

	t.Run("empty_catalog_and_repeated_same_gen_and_replacement", func(t *testing.T) {
		stateDir := t.TempDir()
		peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("v1", "one", true)})
		reg, ws := newD5HTTPTestRegistry(t, peer.URL, stateDir)
		defer reg.Close()
		ctx := context.Background()

		// Repeated updates within the same generation.
		for _, name := range []string{"v2", "v3"} {
			peer.update(func(p *d5BarrierHTTPServer) {
				p.tools = []map[string]any{readToolSpec(name, name, true)}
			})
			if _, err := reg.RefreshTools(ctx, "h", ws); err != nil {
				t.Fatalf("refresh %s: %v", name, err)
			}
		}
		// Empty catalog removes retired disk cache.
		peer.update(func(p *d5BarrierHTTPServer) { p.tools = nil })
		if _, err := reg.RefreshTools(ctx, "h", ws); err != nil {
			t.Fatalf("refresh empty: %v", err)
		}
		coldEmpty := openColdD5Registry(t, ws, reg, stateDir)
		if _, ok, _ := coldEmpty.ResolveAgentTool(ws, "mcp__h__v3"); ok {
			_ = coldEmpty.Close()
			t.Fatal("cold reopen resurrected retired v3 after empty catalog update")
		}
		_ = coldEmpty.Close()

		// Stop + restart (generation bump / replacement) persists new-gen catalog cleanly.
		peer.update(func(p *d5BarrierHTTPServer) {
			p.tools = []map[string]any{readToolSpec("v4_newgen", "new gen", true)}
		})
		if err := reg.Stop("h", ws); err != nil {
			t.Fatal(err)
		}
		if _, err := reg.RefreshTools(ctx, "h", ws); err != nil {
			t.Fatalf("new-gen refresh: %v", err)
		}
		if err := reg.Close(); err != nil {
			t.Fatal(err)
		}
		coldNew := openColdD5Registry(t, ws, reg, stateDir)
		defer coldNew.Close()
		cur, ok, err := coldNew.ResolveAgentTool(ws, "mcp__h__v4_newgen")
		if err != nil {
			t.Fatal(err)
		}
		if !ok || cur.ToolSource != ToolSourceCache {
			t.Fatalf("cold reopen expected v4_newgen from cache, got ok=%v %+v", ok, cur)
		}
	})

	t.Run("close_joins_in_flight_persistence", func(t *testing.T) {
		stateDir := t.TempDir()
		peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("ping", "initial", true)})
		reg, ws := newD5HTTPTestRegistry(t, peer.URL, stateDir)
		srv, err := reg.server("h", ws)
		if err != nil {
			t.Fatal(err)
		}

		srv.catalogSaveMu.Lock()
		locked := true
		defer func() {
			if locked {
				srv.catalogSaveMu.Unlock()
			}
		}()

		peer.update(func(p *d5BarrierHTTPServer) {
			p.tools = []map[string]any{readToolSpec("inspect", "closing", true)}
		})
		refreshDone := make(chan error, 1)
		go func() {
			_, err := reg.RefreshTools(context.Background(), "h", ws)
			refreshDone <- err
		}()
		if _, ok := waitForAgentTool(t, reg, ws, "mcp__h__inspect", func(b AgentTool, ok bool) bool {
			return ok && b.ToolSource == ToolSourceLive
		}); !ok {
			t.Fatal("refresh did not reach persistence barrier")
		}

		closeDone := make(chan error, 1)
		go func() {
			closeDone <- reg.Close()
		}()
		select {
		case err := <-closeDone:
			t.Fatalf("reg.Close returned before joining in-flight catalog persistence: %v", err)
		case <-time.After(60 * time.Millisecond):
		}

		srv.catalogSaveMu.Unlock()
		locked = false
		select {
		case err := <-closeDone:
			if err != nil {
				t.Fatalf("reg.Close failed: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("reg.Close did not finish after catalogSaveMu unlocked")
		}
		select {
		case err := <-refreshDone:
			if err != nil {
				t.Fatalf("in-flight refresh expected durable nil after Close joined persistence, got %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("in-flight refresh did not settle after reg.Close")
		}
		cold := openColdD5Registry(t, ws, reg, stateDir)
		defer cold.Close()
		cur, ok, err := cold.ResolveAgentTool(ws, "mcp__h__inspect")
		if err != nil || !ok || cur.ToolSource != ToolSourceCache {
			stale, staleOK, _ := cold.ResolveAgentTool(ws, "mcp__h__ping")
			t.Fatalf("cold reopen after Close lost pending inspect: inspect ok=%v src=%q err=%v; stale ping ok=%v src=%q", ok, cur.ToolSource, err, staleOK, stale.ToolSource)
		}
		if _, staleOK, _ := cold.ResolveAgentTool(ws, "mcp__h__ping"); staleOK {
			t.Fatal("cold reopen after Close resurrected retired ping")
		}
	})
}

// TestD5R2F01ReplayRevalidationFreshnessAndBoundedFanout proves OPUS-D5-R2-F01:
//   - VerifyCatalogFresh replay NEVER joins an older in-flight explicit refresh or older replay fetch;
//   - Out-of-band server escalation after the older fetch began is detected and denied with 0 dispatches;
//   - Older delayed v1 response never overwrites newer v2 state published by the replay's fresh fetch;
//   - High concurrent replay bursts respect maxInFlightCatalogFetches while coalescing waiting replays
//     strictly onto a fetch started AFTER they entered.
func TestD5R2F01ReplayRevalidationFreshnessAndBoundedFanout(t *testing.T) {
	readOnlyOnly := func(live AgentTool) error {
		if live.Permission != PermissionRead {
			return errors.New("read-only policy denies exec tool")
		}
		return nil
	}

	for _, holder := range []string{"older-explicit-refresh", "older-replay-fetch"} {
		t.Run(holder, func(t *testing.T) {
			ctx := context.Background()
			srv := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("ping", "v1 read-only", true)})
			reg, ws := newD5HTTPTestRegistry(t, srv.URL, "")
			defer reg.Close()

			b0, ok, err := reg.ResolveAgentTool(ws, "mcp__h__ping")
			if err != nil || !ok || b0.Permission != PermissionRead {
				t.Fatalf("initial binding mismatch: ok=%v err=%v %+v", ok, err, b0)
			}

			srv.update(func(s *d5BarrierHTTPServer) { s.holdNextList = true })
			aDone := make(chan error, 1)
			go func() {
				if holder == "older-explicit-refresh" {
					_, err := reg.RefreshTools(ctx, "h", ws)
					aDone <- err
					return
				}
				_, err := reg.CallAgentTool(ctx, AgentCallRequest{
					Workspace:          ws,
					AgentToolName:      b0.Name,
					ServerID:           b0.ServerID,
					ToolName:           b0.ToolName,
					ExpectedScope:      b0.Scope,
					ExpectedInstance:   b0.ServerInstanceID,
					ExpectedGen:        b0.ServerGen,
					ExpectedCatalogGen: b0.CatalogGen,
					VerifyCatalogFresh: true,
					AllowTool:          readOnlyOnly,
				})
				aDone <- err
			}()
			select {
			case <-srv.listHeld:
			case <-time.After(5 * time.Second):
				t.Fatal("older fetch did not reach server")
			}

			// Server mutates ping from read-only to exec WITHOUT any notification.
			srv.update(func(s *d5BarrierHTTPServer) {
				s.tools = []map[string]any{readToolSpec("ping", "v2 out-of-band exec", false)}
			})

			callsBefore := srv.toolCalls.Load()
			listsBefore := srv.listCalls.Load()
			rDone := make(chan error, 1)
			go func() {
				_, err := reg.CallAgentTool(ctx, AgentCallRequest{
					Workspace:          ws,
					AgentToolName:      b0.Name,
					ServerID:           b0.ServerID,
					ToolName:           b0.ToolName,
					ExpectedScope:      b0.Scope,
					ExpectedInstance:   b0.ServerInstanceID,
					ExpectedGen:        b0.ServerGen,
					ExpectedCatalogGen: b0.CatalogGen,
					VerifyCatalogFresh: true,
					AllowTool:          readOnlyOnly,
				})
				rDone <- err
			}()

			// Replay MUST complete promptly via its own fresh tools/list WITHOUT waiting for the older fetch!
			select {
			case rErr := <-rDone:
				if !errors.Is(rErr, ErrAgentToolDenied) {
					t.Fatalf("replay expected ErrAgentToolDenied for out-of-band escalation, got %v", rErr)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("replay appears to have joined older held fetch instead of starting a fresh fetch")
			}
			if srv.listCalls.Load() <= listsBefore {
				t.Fatalf("replay did not issue a fresh post-entry tools/list RPC")
			}

			// Release older held fetch (which captured stale v1 read-only): must NOT dispatch or clobber v2.
			close(srv.releaseHeldList)
			<-aDone
			if dispatched := srv.toolCalls.Load() - callsBefore; dispatched != 0 {
				t.Fatalf("escalated exec tool was dispatched %d time(s) under read-only policy", dispatched)
			}
			cur, ok, _ := reg.ResolveAgentTool(ws, "mcp__h__ping")
			if !ok || cur.Permission != PermissionExec || cur.Description != "v2 out-of-band exec" {
				t.Fatalf("older stale v1 fetch corrupted authoritative v2 catalog: ok=%v %+v", ok, cur)
			}
		})
	}

	t.Run("concurrent_replays_bounded_fanout_and_post_entry_coalescing", func(t *testing.T) {
		ctx := context.Background()
		var activeLists atomic.Int32
		var maxConcurrentLists atomic.Int32
		var totalLists atomic.Int32
		gate := make(chan struct{})
		filled := make(chan struct{}, 16)

		peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if len(req.ID) == 0 || string(req.ID) == "null" {
				w.WriteHeader(http.StatusAccepted)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			switch req.Method {
			case "initialize":
				w.Header().Set("Mcp-Session-Id", "d5-fanout-sess")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"result": map[string]any{
						"protocolVersion": ProtocolLegacy,
						"capabilities":    map[string]any{},
						"serverInfo":      map[string]any{"name": "fanout", "version": "1.0"},
					},
				})
			case "tools/list":
				n := totalLists.Add(1)
				if n > 2 {
					cur := activeLists.Add(1)
					for {
						prev := maxConcurrentLists.Load()
						if cur <= prev || maxConcurrentLists.CompareAndSwap(prev, cur) {
							break
						}
					}
					if n <= 2+maxInFlightCatalogFetches {
						filled <- struct{}{}
						<-gate
					}
					activeLists.Add(-1)
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"result":  map[string]any{"tools": []map[string]any{readToolSpec("ping", "stable", true)}},
				})
			case "tools/call":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"result":  map[string]any{"content": []map[string]any{{"type": "text", "text": "ok"}}},
				})
			}
		}))
		defer peer.Close()

		reg, ws := newD5HTTPTestRegistry(t, peer.URL, "")
		defer reg.Close()
		b0, ok, _ := reg.ResolveAgentTool(ws, "mcp__h__ping")
		if !ok {
			t.Fatal("missing initial binding")
		}

		// Launch maxInFlightCatalogFetches replays that block at the server.
		var wg sync.WaitGroup
		errCh := make(chan error, 16)
		runReplay := func() {
			defer wg.Done()
			_, err := reg.CallAgentTool(ctx, AgentCallRequest{
				Workspace:          ws,
				AgentToolName:      b0.Name,
				ServerID:           b0.ServerID,
				ToolName:           b0.ToolName,
				ExpectedScope:      b0.Scope,
				ExpectedInstance:   b0.ServerInstanceID,
				ExpectedGen:        b0.ServerGen,
				ExpectedCatalogGen: b0.CatalogGen,
				VerifyCatalogFresh: true,
			})
			errCh <- err
		}
		for i := 0; i < maxInFlightCatalogFetches; i++ {
			wg.Add(1)
			go runReplay()
		}
		for i := 0; i < maxInFlightCatalogFetches; i++ {
			select {
			case <-filled:
			case <-time.After(5 * time.Second):
				t.Fatalf("expected slot %d to fill", i)
			}
		}

		// Launch 6 additional replays while all slots are full; they must wait without exceeding the cap.
		for i := 0; i < 6; i++ {
			wg.Add(1)
			go runReplay()
		}
		time.Sleep(50 * time.Millisecond)
		if got := maxConcurrentLists.Load(); got > maxInFlightCatalogFetches {
			t.Fatalf("concurrent replay tools/list exceeded cap %d: got %d", maxInFlightCatalogFetches, got)
		}

		close(gate)
		wg.Wait()
		close(errCh)
		for err := range errCh {
			if err != nil {
				t.Fatalf("concurrent stable replay failed: %v", err)
			}
		}
		if got := maxConcurrentLists.Load(); got > maxInFlightCatalogFetches {
			t.Fatalf("peak concurrent tools/list exceeded cap %d: got %d", maxInFlightCatalogFetches, got)
		}
	})
}

// TestD5AuthorityStopCloseAndDeletePersistence proves SOL-D5-CATALOG-PERSIST-04 and OPUS-D5-R3-F01:
//   - Stop and Close never discard an already-published pending persistence obligation;
//   - Disk write failures during Stop/Close return truthful persistence errors (RefreshTools never nil);
//   - DeleteScope and spawn reconfiguration during a blocked write never recreate deleted/obsolete disk
//     catalogs and return truthful errors instead of claiming durable nil.
func TestD5AuthorityStopCloseAndDeletePersistence(t *testing.T) {
	for _, mode := range []string{"stop", "close"} {
		t.Run(mode+"_flushes_pending_published_catalog", func(t *testing.T) {
			stateDir := t.TempDir()
			peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("retired", "initial", true)})
			reg, ws := newD5HTTPTestRegistry(t, peer.URL, stateDir)
			defer reg.Close()
			srv, err := reg.server("h", ws)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()

			srv.catalogSaveMu.Lock()
			locked := true
			defer func() {
				if locked {
					srv.catalogSaveMu.Unlock()
				}
			}()
			beforeGen := srv.generation()

			peer.update(func(p *d5BarrierHTTPServer) {
				p.tools = []map[string]any{readToolSpec("current", "published before "+mode, true)}
			})
			type res struct {
				tools []Tool
				err   error
			}
			refreshed := make(chan res, 1)
			go func() {
				tools, err := reg.RefreshTools(ctx, "h", ws)
				refreshed <- res{tools, err}
			}()
			if _, ok := waitForAgentTool(t, reg, ws, "mcp__h__current", func(b AgentTool, ok bool) bool {
				return ok && b.ToolSource == ToolSourceLive
			}); !ok {
				t.Fatal("refresh did not publish current catalog before teardown")
			}

			teardownDone := make(chan error, 1)
			go func() {
				if mode == "stop" {
					teardownDone <- reg.Stop("h", ws)
				} else {
					teardownDone <- reg.Close()
				}
			}()
			for srv.generation() == beforeGen {
				select {
				case <-ctx.Done():
					t.Fatalf("%s did not take server generation", mode)
				default:
					runtime.Gosched()
				}
			}

			srv.catalogSaveMu.Unlock()
			locked = false

			if err := <-teardownDone; err != nil {
				t.Fatalf("%s failed: %v", mode, err)
			}
			got := <-refreshed
			if got.err != nil || len(got.tools) != 1 || got.tools[0].Name != "current" {
				t.Fatalf("RefreshTools after %s expected durable current catalog, got tools=%+v err=%v", mode, got.tools, got.err)
			}
			if mode == "stop" {
				b, ok, _ := reg.ResolveAgentTool(ws, "mcp__h__current")
				if !ok || b.ToolSource != ToolSourceCache {
					t.Fatalf("same-process stopped view lost current catalog: ok=%v %+v", ok, b)
				}
				if _, retiredOK, _ := reg.ResolveAgentTool(ws, "mcp__h__retired"); retiredOK {
					t.Fatal("same-process stopped view resurrected retired tool")
				}
			}
			cold := openColdD5Registry(t, ws, reg, stateDir)
			defer cold.Close()
			b, ok, err := cold.ResolveAgentTool(ws, "mcp__h__current")
			if err != nil || !ok || b.ToolSource != ToolSourceCache {
				t.Fatalf("cold reopen after %s lost current catalog: ok=%v err=%v %+v", mode, ok, err, b)
			}
			if _, retiredOK, _ := cold.ResolveAgentTool(ws, "mcp__h__retired"); retiredOK {
				t.Fatal("cold reopen resurrected retired tool")
			}
		})
	}

	t.Run("stop_during_pending_write_disk_failure_returns_truthful_error_and_recovers", func(t *testing.T) {
		stateDir := t.TempDir()
		peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("retired", "initial", true)})
		reg, ws := newD5HTTPTestRegistry(t, peer.URL, stateDir)
		defer reg.Close()
		srv, err := reg.server("h", ws)
		if err != nil {
			t.Fatal(err)
		}
		cfg, _ := srv.config()
		catPath := reg.catalogPath(srv.key, cfg)
		if err := os.Remove(catPath); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(catPath, "blocker"), 0o700); err != nil {
			t.Fatal(err)
		}

		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		srv.catalogSaveMu.Lock()
		locked := true
		defer func() {
			if locked {
				srv.catalogSaveMu.Unlock()
			}
		}()
		beforeGen := srv.generation()

		peer.update(func(p *d5BarrierHTTPServer) {
			p.tools = []map[string]any{readToolSpec("current", "cannot persist", true)}
		})
		refreshErr := make(chan error, 1)
		go func() {
			_, err := reg.RefreshTools(ctx, "h", ws)
			refreshErr <- err
		}()
		if _, ok := waitForAgentTool(t, reg, ws, "mcp__h__current", func(b AgentTool, ok bool) bool {
			return ok && b.ToolSource == ToolSourceLive
		}); !ok {
			t.Fatal("refresh did not publish current before Stop")
		}

		stopDone := make(chan error, 1)
		go func() { stopDone <- reg.Stop("h", ws) }()
		for srv.generation() == beforeGen {
			select {
			case <-ctx.Done():
				t.Fatal("Stop did not take server generation")
			default:
				runtime.Gosched()
			}
		}
		srv.catalogSaveMu.Unlock()
		locked = false

		if err := <-stopDone; err != nil {
			t.Fatalf("Stop failed: %v", err)
		}
		if rerr := <-refreshErr; rerr == nil {
			t.Fatal("RefreshTools MUST NOT return nil when disk persistence failed during Stop")
		}
		states, _ := reg.States(ws)
		sawPersistErr := false
		for _, st := range states {
			if st.ID == "h" && strings.Contains(st.LastError, catalogPersistErrPrefix) {
				sawPersistErr = true
			}
		}
		if !sawPersistErr {
			t.Fatalf("expected persistence failure in States().LastError after Stop, got %+v", states)
		}

		// Repair disk and restart: persistence succeeds and cold reopen converges to current.
		if err := os.RemoveAll(catPath); err != nil {
			t.Fatal(err)
		}
		if _, err := reg.RefreshTools(ctx, "h", ws); err != nil {
			t.Fatalf("recovery RefreshTools after repair failed: %v", err)
		}
		cold := openColdD5Registry(t, ws, reg, stateDir)
		defer cold.Close()
		cur, ok, err := cold.ResolveAgentTool(ws, "mcp__h__current")
		if err != nil || !ok || cur.ToolSource != ToolSourceCache {
			t.Fatalf("cold reopen after repair expected current from cache, got ok=%v err=%v %+v", ok, err, cur)
		}
	})

	t.Run("delete_and_reconfigure_abort_pending_write_without_recreating_stale_cache", func(t *testing.T) {
		for _, action := range []string{"delete", "reconfigure"} {
			t.Run(action, func(t *testing.T) {
				stateDir := t.TempDir()
				peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("initial", "v1", true)})
				peer2 := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("replacement", "v2 new server", true)})
				reg, ws := newD5HTTPTestRegistry(t, peer.URL, stateDir)
				defer reg.Close()
				srv, err := reg.server("h", ws)
				if err != nil {
					t.Fatal(err)
				}
				oldCfg, _ := srv.config()
				catPath := reg.catalogPath(srv.key, oldCfg)
				ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
				defer cancel()

				srv.catalogSaveMu.Lock()
				locked := true
				defer func() {
					if locked {
						srv.catalogSaveMu.Unlock()
					}
				}()
				beforeGen := srv.generation()

				peer.update(func(p *d5BarrierHTTPServer) {
					p.tools = []map[string]any{readToolSpec("obsolete", "must not persist", true)}
				})
				refreshErr := make(chan error, 1)
				go func() {
					_, err := reg.RefreshTools(ctx, "h", ws)
					refreshErr <- err
				}()
				if _, ok := waitForAgentTool(t, reg, ws, "mcp__h__obsolete", func(b AgentTool, ok bool) bool {
					return ok && b.ToolSource == ToolSourceLive
				}); !ok {
					t.Fatal("refresh did not reach persistence barrier")
				}

				actionDone := make(chan error, 1)
				go func() {
					if action == "delete" {
						actionDone <- reg.DeleteScope(ScopeProject, "h")
					} else {
						actionDone <- reg.UpsertScope(ScopeProject, Config{
							ID:           "h",
							Transport:    TransportHTTP,
							URL:          peer2.URL + "/mcp",
							ProtocolMode: ModeLegacy,
						})
					}
				}()
				for srv.generation() == beforeGen {
					select {
					case <-ctx.Done():
						t.Fatalf("%s did not take server generation", action)
					default:
						runtime.Gosched()
					}
				}
				srv.catalogSaveMu.Unlock()
				locked = false

				if err := <-actionDone; err != nil {
					t.Fatalf("%s failed: %v", action, err)
				}
				if rerr := <-refreshErr; rerr == nil {
					t.Fatalf("RefreshTools MUST NOT return nil when %s aborted pending persistence", action)
				}
				if action == "delete" {
					if _, statErr := os.Stat(catPath); !os.IsNotExist(statErr) {
						t.Fatalf("DeleteScope allowed aborted writer to recreate catalog at %s (stat=%v)", catPath, statErr)
					}
				} else {
					// Obsolete server's catalog must NOT overwrite the reconfigured server's catalog.
					cold := openColdD5Registry(t, ws, reg, stateDir)
					defer cold.Close()
					if _, obsoleteOK, _ := cold.ResolveAgentTool(ws, "mcp__h__obsolete"); obsoleteOK {
						t.Fatal("reconfigure allowed old-config writer to persist obsolete tool")
					}
					if _, err := reg.RefreshTools(ctx, "h", ws); err != nil {
						t.Fatalf("new-config refresh failed: %v", err)
					}
					cold2 := openColdD5Registry(t, ws, reg, stateDir)
					defer cold2.Close()
					rep, ok, err := cold2.ResolveAgentTool(ws, "mcp__h__replacement")
					if err != nil || !ok || rep.ToolSource != ToolSourceCache {
						t.Fatalf("reconfigured server catalog not persisted: ok=%v err=%v %+v", ok, err, rep)
					}
				}
			})
		}
	})
}

// TestD5AuthorityEmptyCatalogLifecycleAndFailureRecovery proves SOL-D5-CATALOG-EMPTY-05:
//   - Authoritative empty startup (even without an explicit RefreshTools) supersedes prior cached
//     catalogs in memory and on disk;
//   - empty -> non-empty -> empty -> Stop -> cold reopen remains strictly empty;
//   - Failed disk removal during an empty catalog update is observable in LastError and RefreshTools
//     and recovers cleanly once the filesystem error clears.
func TestD5AuthorityEmptyCatalogLifecycleAndFailureRecovery(t *testing.T) {
	t.Run("empty_restart_without_and_with_refresh_clears_retired_cache", func(t *testing.T) {
		stateDir := t.TempDir()
		peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("retired", "previous generation", true)})
		reg, ws := newD5HTTPTestRegistry(t, peer.URL, stateDir)
		defer reg.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		if err := reg.Stop("h", ws); err != nil {
			t.Fatal(err)
		}
		peer.update(func(p *d5BarrierHTTPServer) { p.tools = nil })
		if _, err := reg.Start(ctx, "h", ws); err != nil {
			t.Fatal(err)
		}
		// Even before any explicit RefreshTools, Stop + cold reopen must already be empty!
		if err := reg.Stop("h", ws); err != nil {
			t.Fatal(err)
		}
		if _, seenStopped, _ := reg.ResolveAgentTool(ws, "mcp__h__retired"); seenStopped {
			t.Fatal("empty startup followed by Stop retained retired tool in memory")
		}
		cold1 := openColdD5Registry(t, ws, reg, stateDir)
		if _, seenCold, _ := cold1.ResolveAgentTool(ws, "mcp__h__retired"); seenCold {
			_ = cold1.Close()
			t.Fatal("empty startup followed by cold reopen resurrected retired tool from disk")
		}
		_ = cold1.Close()

		// Now cycle: empty -> non-empty -> empty -> Stop -> cold reopen.
		peer.update(func(p *d5BarrierHTTPServer) { p.tools = []map[string]any{readToolSpec("active", "v2", true)} })
		if _, err := reg.RefreshTools(ctx, "h", ws); err != nil {
			t.Fatal(err)
		}
		peer.update(func(p *d5BarrierHTTPServer) { p.tools = nil })
		tools, err := reg.RefreshTools(ctx, "h", ws)
		if err != nil || len(tools) != 0 {
			t.Fatalf("empty refresh expected ([], nil), got tools=%+v err=%v", tools, err)
		}
		if err := reg.Stop("h", ws); err != nil {
			t.Fatal(err)
		}
		if _, seenStopped, _ := reg.ResolveAgentTool(ws, "mcp__h__active"); seenStopped {
			t.Fatal("empty refresh followed by Stop retained active tool in memory")
		}
		cold2 := openColdD5Registry(t, ws, reg, stateDir)
		defer cold2.Close()
		if _, seenCold, _ := cold2.ResolveAgentTool(ws, "mcp__h__active"); seenCold {
			t.Fatal("empty refresh followed by cold reopen resurrected active tool from disk")
		}
	})

	t.Run("empty_catalog_deletion_failure_observable_and_recoverable", func(t *testing.T) {
		stateDir := t.TempDir()
		peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("retired", "v1", true)})
		reg, ws := newD5HTTPTestRegistry(t, peer.URL, stateDir)
		defer reg.Close()
		srv, err := reg.server("h", ws)
		if err != nil {
			t.Fatal(err)
		}
		cfg, _ := srv.config()
		catPath := reg.catalogPath(srv.key, cfg)
		ctx := context.Background()

		// Replace catalog file with a non-empty directory so os.Remove(catPath) deterministically fails.
		if err := os.Remove(catPath); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(catPath, "blocker"), 0o700); err != nil {
			t.Fatal(err)
		}

		peer.update(func(p *d5BarrierHTTPServer) { p.tools = nil })
		tools, rerr := reg.RefreshTools(ctx, "h", ws)
		if rerr == nil || len(tools) != 0 {
			t.Fatalf("empty refresh with failing disk removal expected ([], err), got tools=%+v err=%v", tools, rerr)
		}
		states, _ := reg.States(ws)
		sawPersistErr := false
		for _, st := range states {
			if st.ID == "h" && strings.Contains(st.LastError, catalogPersistErrPrefix) {
				sawPersistErr = true
			}
		}
		if !sawPersistErr {
			t.Fatalf("expected empty-catalog removal failure in States().LastError, got %+v", states)
		}
		// Identical empty refresh while still blocked must keep reporting error.
		if _, err := reg.RefreshTools(ctx, "h", ws); err == nil {
			t.Fatal("subsequent empty refresh while disk removal still fails must return error")
		}

		// Repair directory blocker -> retry succeeds, clears LastError, cold reopen empty.
		if err := os.RemoveAll(catPath); err != nil {
			t.Fatal(err)
		}
		if tools, err := reg.RefreshTools(ctx, "h", ws); err != nil || len(tools) != 0 {
			t.Fatalf("recovery empty refresh failed: tools=%+v err=%v", tools, err)
		}
		states, _ = reg.States(ws)
		for _, st := range states {
			if st.ID == "h" && st.LastError != "" {
				t.Fatalf("expected LastError cleared after empty removal recovery, got %q", st.LastError)
			}
		}
		if err := reg.Stop("h", ws); err != nil {
			t.Fatal(err)
		}
		cold := openColdD5Registry(t, ws, reg, stateDir)
		defer cold.Close()
		if _, seen, _ := cold.ResolveAgentTool(ws, "mcp__h__retired"); seen {
			t.Fatal("cold reopen after empty recovery resurrected retired tool")
		}
	})
}

// TestD5AuthorityGlobalConcurrencyCapAndCancellation proves SOL-D5-REFRESH-CAP-06:
//   - Mixed replay, notification auto-refresh, and explicit RefreshTools share ONE global cap of 4;
//   - Cancelled waiters never leak slots;
//   - Server Stop/replacement releases waiting ops cleanly without hanging.
func TestD5AuthorityGlobalConcurrencyCapAndCancellation(t *testing.T) {
	t.Run("mixed_sources_enforce_global_cap_and_cancelled_waiters_release_cleanly", func(t *testing.T) {
		peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("ping", "v1", true)})
		reg, ws := newD5HTTPTestRegistry(t, peer.URL, "")
		defer reg.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()

		b, ok, err := reg.ResolveAgentTool(ws, "mcp__h__ping")
		if !ok || err != nil {
			t.Fatalf("warm binding missing: ok=%v err=%v", ok, err)
		}
		before := peer.listCalls.Load()
		replayDone := make(chan error, maxInFlightCatalogFetches)
		for i := 0; i < maxInFlightCatalogFetches; i++ {
			peer.update(func(p *d5BarrierHTTPServer) { p.holdNextList = true })
			go func() {
				_, err := reg.CallAgentTool(ctx, AgentCallRequest{
					Workspace:          ws,
					AgentToolName:      b.Name,
					ServerID:           b.ServerID,
					ToolName:           b.ToolName,
					VerifyCatalogFresh: true,
				})
				replayDone <- err
			}()
			select {
			case <-peer.listHeld:
			case <-ctx.Done():
				t.Fatalf("slot %d did not fill: %v", i+1, ctx.Err())
			}
		}
		peer.update(func(p *d5BarrierHTTPServer) { p.blockAllLists = true })

		// Trigger two notifications + explicit RefreshTools + 4 cancelled waiters while all 4 slots are held.
		peer.update(func(p *d5BarrierHTTPServer) { p.notifyOnCall = true })
		for i := 0; i < 2; i++ {
			if _, err := reg.CallTool(ctx, ws, "h", "ping", nil); err != nil {
				t.Fatalf("notifying call %d: %v", i, err)
			}
		}
		peer.update(func(p *d5BarrierHTTPServer) { p.notifyOnCall = false })

		explicitDone := make(chan error, 1)
		go func() {
			_, err := reg.RefreshTools(ctx, "h", ws)
			explicitDone <- err
		}()

		var cancelWG sync.WaitGroup
		for i := 0; i < 4; i++ {
			cancelWG.Add(1)
			go func() {
				defer cancelWG.Done()
				wctx, wcancel := context.WithTimeout(ctx, 40*time.Millisecond)
				defer wcancel()
				_, err := reg.RefreshTools(wctx, "h", ws)
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Errorf("cancelled waiter expected DeadlineExceeded, got %v", err)
				}
			}()
		}
		cancelWG.Wait()

		select {
		case <-peer.listHeld:
			t.Fatalf("mixed refresh sources exceeded global cap %d: got %d", maxInFlightCatalogFetches, peer.listCalls.Load()-before)
		case <-time.After(150 * time.Millisecond):
		}
		if got := peer.listCalls.Load() - before; got > maxInFlightCatalogFetches {
			t.Fatalf("mixed refresh sources exceeded global cap %d: got %d", maxInFlightCatalogFetches, got)
		}

		// Release all held lists and update catalog to v2; waiting auto-refresh & explicit refresh must finish cleanly!
		peer.update(func(p *d5BarrierHTTPServer) {
			p.blockAllLists = false
			p.tools = []map[string]any{readToolSpec("ping", "v2 post-drain", true)}
		})
		close(peer.releaseHeldList)
		for i := 0; i < maxInFlightCatalogFetches; i++ {
			<-replayDone
		}
		if err := <-explicitDone; err != nil {
			t.Fatalf("waiting explicit refresh failed after slots freed: %v", err)
		}
		cur, ok := waitForAgentTool(t, reg, ws, "mcp__h__ping", func(x AgentTool, ok bool) bool {
			return ok && x.Description == "v2 post-drain"
		})
		if !ok {
			t.Fatalf("catalog did not converge after slot drain: %+v", cur)
		}
	})

	t.Run("server_replacement_releases_waiting_ops_cleanly", func(t *testing.T) {
		peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("ping", "gen1", true)})
		reg, ws := newD5HTTPTestRegistry(t, peer.URL, "")
		defer reg.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()

		b, ok, _ := reg.ResolveAgentTool(ws, "mcp__h__ping")
		if !ok {
			t.Fatal("warm binding missing")
		}
		peer.update(func(p *d5BarrierHTTPServer) { p.blockAllLists = true })
		for i := 0; i < maxInFlightCatalogFetches; i++ {
			go func() {
				_, _ = reg.CallAgentTool(ctx, AgentCallRequest{
					Workspace: ws, AgentToolName: b.Name, ServerID: b.ServerID, ToolName: b.ToolName, VerifyCatalogFresh: true,
				})
			}()
			<-peer.listHeld
		}
		waitingRefresh := make(chan error, 1)
		go func() {
			_, err := reg.RefreshTools(ctx, "h", ws)
			waitingRefresh <- err
		}()
		time.Sleep(40 * time.Millisecond)

		start := time.Now()
		if err := reg.Stop("h", ws); err != nil {
			t.Fatalf("Stop during saturated slots failed: %v", err)
		}
		if elapsed := time.Since(start); elapsed > 3*time.Second {
			t.Fatalf("Stop took too long with saturated fetch waiters: %s", elapsed)
		}
		if err := <-waitingRefresh; !errors.Is(err, ErrNotConnected) {
			t.Fatalf("waiting refresh expected ErrNotConnected after Stop, got %v", err)
		}

		// Replacement generation works immediately without leaked slots.
		peer.update(func(p *d5BarrierHTTPServer) {
			p.blockAllLists = false
			p.tools = []map[string]any{readToolSpec("ping", "gen2 fresh", true)}
		})
		close(peer.releaseHeldList)
		if _, err := reg.RefreshTools(ctx, "h", ws); err != nil {
			t.Fatalf("gen2 RefreshTools failed: %v", err)
		}
		cur, ok, _ := reg.ResolveAgentTool(ws, "mcp__h__ping")
		if !ok || cur.Description != "gen2 fresh" {
			t.Fatalf("gen2 catalog mismatch: ok=%v %+v", ok, cur)
		}
	})
}

// TestD5AuthorityFailedFetchPublicationFence proves SOL-D5-FETCH-FAILURE-FENCE-07:
//   - A newer failed replay OR explicit refresh advances the monotonic fetch fence so an older
//     delayed successful response can NEVER restore live memory authority, clear diagnostics, allow
//     CallAgentTool dispatch, or overwrite disk cache;
//   - An older delayed failure can NEVER revoke a newer successful catalog;
//   - A subsequent fresh successful fetch restores authority in memory and on disk.
func TestD5AuthorityFailedFetchPublicationFence(t *testing.T) {
	newWrappedPeer := func(t *testing.T, initial []map[string]any) (*d5BarrierHTTPServer, *atomic.Bool, *httptest.Server) {
		t.Helper()
		peer := newD5BarrierHTTPServer(t, initial)
		var failNextList atomic.Bool
		wrapped := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(strings.NewReader(string(body)))
			var req struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
			}
			_ = json.Unmarshal(body, &req)
			if req.Method == "tools/list" && failNextList.CompareAndSwap(true, false) {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"error":   map[string]any{"code": -32000, "message": "newer listing failed"},
				})
				return
			}
			peer.handle(w, r)
		}))
		t.Cleanup(wrapped.Close)
		return peer, &failNextList, wrapped
	}

	t.Run("newer_failed_replay_fences_older_success_memory_disk_and_dispatch", func(t *testing.T) {
		stateDir := t.TempDir()
		peer, failNextList, wrapped := newWrappedPeer(t, []map[string]any{readToolSpec("ping", "v0 initial", true)})
		reg, ws := newD5HTTPTestRegistry(t, wrapped.URL, stateDir)
		defer reg.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()

		// Older explicit refresh captures v1 stale_read and blocks before returning.
		peer.update(func(p *d5BarrierHTTPServer) {
			p.tools = []map[string]any{readToolSpec("stale_old", "older listing", true)}
			p.holdNextList = true
		})
		oldRefreshErr := make(chan error, 1)
		go func() {
			_, err := reg.RefreshTools(ctx, "h", ws)
			oldRefreshErr <- err
		}()
		select {
		case <-peer.listHeld:
		case <-ctx.Done():
			t.Fatal("older refresh did not reach peer")
		}

		// Newer replay verification fails -> must fence older fetch and revoke authority.
		peer.update(func(p *d5BarrierHTTPServer) {
			p.tools = []map[string]any{readToolSpec("ping", "v2 escalated", false)}
		})
		failNextList.Store(true)
		_, replayErr := reg.CallAgentTool(ctx, AgentCallRequest{
			Workspace: ws, AgentToolName: "mcp__h__ping", ServerID: "h", ToolName: "ping", VerifyCatalogFresh: true,
		})
		if !errors.Is(replayErr, ErrAgentToolDenied) {
			t.Fatalf("newer failed replay expected ErrAgentToolDenied, got %v", replayErr)
		}
		if _, ok, _ := reg.ResolveAgentTool(ws, "mcp__h__ping"); ok {
			t.Fatal("live authority must be revoked after newer failed replay")
		}

		// Release older success: MUST be fenced (no memory restoration, no disk write, dispatch denied).
		close(peer.releaseHeldList)
		if err := <-oldRefreshErr; err == nil {
			t.Fatal("older fenced refresh MUST NOT return nil after newer failed fetch")
		}
		if _, ok, _ := reg.ResolveAgentTool(ws, "mcp__h__stale_old"); ok {
			t.Fatal("older fenced success restored memory authority")
		}
		if _, ok, _ := reg.ResolveAgentTool(ws, "mcp__h__ping"); ok {
			t.Fatal("older fenced success restored ping memory authority")
		}
		if _, err := reg.CallAgentTool(ctx, AgentCallRequest{
			Workspace: ws, AgentToolName: "mcp__h__stale_old", ServerID: "h", ToolName: "stale_old",
		}); !errors.Is(err, ErrAgentToolDenied) {
			t.Fatalf("CallAgentTool must deny revoked catalog after fenced older reply, got %v", err)
		}
		// Disk must NOT contain stale_old!
		coldFenced := openColdD5Registry(t, ws, reg, stateDir)
		if _, ok, _ := coldFenced.ResolveAgentTool(ws, "mcp__h__stale_old"); ok {
			_ = coldFenced.Close()
			t.Fatal("older fenced success overwrote disk catalog")
		}
		_ = coldFenced.Close()

		// Subsequent fresh success restores authority in memory and on disk.
		if _, err := reg.RefreshTools(ctx, "h", ws); err != nil {
			t.Fatalf("fresh recovery refresh failed: %v", err)
		}
		cur, ok, _ := reg.ResolveAgentTool(ws, "mcp__h__ping")
		if !ok || cur.Description != "v2 escalated" || cur.Permission != PermissionExec {
			t.Fatalf("fresh recovery catalog mismatch: ok=%v %+v", ok, cur)
		}
		if err := reg.Close(); err != nil {
			t.Fatal(err)
		}
		coldRecovered := openColdD5Registry(t, ws, reg, stateDir)
		defer coldRecovered.Close()
		persisted, ok, _ := coldRecovered.ResolveAgentTool(ws, "mcp__h__ping")
		if !ok || persisted.Description != "v2 escalated" || persisted.Permission != PermissionExec {
			t.Fatalf("cold reopen after recovery expected v2 escalated, got ok=%v %+v", ok, persisted)
		}
	})

	t.Run("newer_failed_explicit_refresh_fences_older_replay", func(t *testing.T) {
		peer, failNextList, wrapped := newWrappedPeer(t, []map[string]any{readToolSpec("ping", "v1 read", true)})
		reg, ws := newD5HTTPTestRegistry(t, wrapped.URL, "")
		defer reg.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()

		b, ok, _ := reg.ResolveAgentTool(ws, "mcp__h__ping")
		if !ok {
			t.Fatal("warm binding missing")
		}
		peer.update(func(p *d5BarrierHTTPServer) { p.holdNextList = true })
		callsBefore := peer.toolCalls.Load()
		oldReplayErr := make(chan error, 1)
		go func() {
			_, err := reg.CallAgentTool(ctx, AgentCallRequest{
				Workspace: ws, AgentToolName: b.Name, ServerID: b.ServerID, ToolName: b.ToolName, VerifyCatalogFresh: true,
			})
			oldReplayErr <- err
		}()
		select {
		case <-peer.listHeld:
		case <-ctx.Done():
			t.Fatal("older replay did not reach peer")
		}

		// Newer explicit RefreshTools fails (triggers via notification/fresh fetch so it does not coalesce onto held replay).
		srv, err := reg.server("h", ws)
		if err != nil {
			t.Fatal(err)
		}
		srv.mu.Lock()
		srv.activeFetch = nil
		srv.mu.Unlock()
		failNextList.Store(true)
		if _, err := reg.RefreshTools(ctx, "h", ws); err == nil {
			t.Fatal("expected newer explicit RefreshTools to fail")
		}

		// Release older replay: MUST be fenced and denied with zero tools/call dispatch!
		close(peer.releaseHeldList)
		if err := <-oldReplayErr; !errors.Is(err, ErrAgentToolDenied) {
			t.Fatalf("older replay expected ErrAgentToolDenied after newer failed refresh, got %v", err)
		}
		if dispatched := peer.toolCalls.Load() - callsBefore; dispatched != 0 {
			t.Fatalf("fenced older replay dispatched %d tool call(s)", dispatched)
		}
		if _, ok, _ := reg.ResolveAgentTool(ws, "mcp__h__ping"); ok {
			t.Fatal("older replay restored authority after newer failed explicit refresh")
		}
	})

	t.Run("older_delayed_failure_cannot_revoke_newer_success", func(t *testing.T) {
		peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("ping", "v1", true)})
		var heldFailOnce atomic.Bool
		heldFailOnce.Store(true)
		heldCh := make(chan struct{}, 1)
		releaseFail := make(chan struct{})
		wrapped := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(strings.NewReader(string(body)))
			var req struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
			}
			_ = json.Unmarshal(body, &req)
			if req.Method == "tools/list" && peer.listCalls.Load() >= 2 && heldFailOnce.CompareAndSwap(true, false) {
				heldCh <- struct{}{}
				<-releaseFail
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"error":   map[string]any{"code": -32000, "message": "stale delayed failure"},
				})
				return
			}
			peer.handle(w, r)
		}))
		defer wrapped.Close()

		reg, ws := newD5HTTPTestRegistry(t, wrapped.URL, "")
		defer reg.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()

		oldFailDone := make(chan error, 1)
		go func() {
			_, err := reg.RefreshTools(ctx, "h", ws)
			oldFailDone <- err
		}()
		select {
		case <-heldCh:
		case <-ctx.Done():
			t.Fatal("older failing refresh did not reach server")
		}

		// Newer replay/refresh succeeds with v2 BEFORE older failure returns.
		peer.update(func(p *d5BarrierHTTPServer) {
			p.tools = []map[string]any{readToolSpec("ping", "v2 authoritative", true)}
		})
		if _, err := reg.CallAgentTool(ctx, AgentCallRequest{
			Workspace: ws, AgentToolName: "mcp__h__ping", ServerID: "h", ToolName: "ping", VerifyCatalogFresh: true,
		}); err != nil {
			t.Fatalf("newer replay failed: %v", err)
		}

		// Release older failure: MUST be fenced without revoking v2 or poisoning LastError.
		close(releaseFail)
		<-oldFailDone
		cur, ok, _ := reg.ResolveAgentTool(ws, "mcp__h__ping")
		if !ok || cur.Description != "v2 authoritative" {
			t.Fatalf("older delayed failure revoked newer authoritative catalog: ok=%v %+v", ok, cur)
		}
		states, _ := reg.States(ws)
		for _, st := range states {
			if st.ID == "h" && st.LastError != "" {
				t.Fatalf("older delayed failure poisoned LastError: %q", st.LastError)
			}
		}
	})
}

func assertNoCatalogTmpFiles(t *testing.T, catPath string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(catPath))
	if err != nil {
		if os.IsNotExist(err) {
			return
		}
		t.Fatalf("ReadDir(%s): %v", filepath.Dir(catPath), err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".tmp") {
			t.Errorf("leaked temporary catalog file %q in %s", entry.Name(), filepath.Dir(catPath))
		}
	}
}

func countCatalogTmpFiles(catPath string) int {
	entries, err := os.ReadDir(filepath.Dir(catPath))
	if err != nil {
		return 0
	}
	n := 0
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".tmp") {
			n++
		}
	}
	return n
}

func setCommitBarrier(srv *server, fn func(rev uint64, tools []Tool)) {
	srv.mu.Lock()
	srv.testHookBeforeCatalogCommit = fn
	srv.mu.Unlock()
}

// TestD5CommitFencingNewerFailureDuringOldWrite proves SOL-D5-AUTHORITY-POSTCHECK-01 Test A:
// pausing an older successful V1 writer strictly after persistence pre-check and temp-file staging
// (and strictly before final Rename) while a newer tools/list fails MUST prevent V1 from becoming
// final disk authority, prevent RefreshTools from falsely returning nil, prevent persistedContentRev
// from advancing, leave zero temp files, keep stale V1 absent on cold Registry reopen, and allow a
// subsequent fresh successful refresh to restore authoritative memory and disk state.
func TestD5CommitFencingNewerFailureDuringOldWrite(t *testing.T) {
	newFailPeer := func(t *testing.T, initial []map[string]any) (*d5BarrierHTTPServer, *atomic.Bool, *httptest.Server) {
		t.Helper()
		peer := newD5BarrierHTTPServer(t, initial)
		var failNextList atomic.Bool
		wrapped := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(strings.NewReader(string(body)))
			var req struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
			}
			_ = json.Unmarshal(body, &req)
			if req.Method == "tools/list" && failNextList.CompareAndSwap(true, false) {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"error":   map[string]any{"code": -32000, "message": "newer tools/list failed"},
				})
				return
			}
			peer.handle(w, r)
		}))
		t.Cleanup(wrapped.Close)
		return peer, &failNextList, wrapped
	}

	t.Run("newer_failed_fetch_fences_staged_old_rename", func(t *testing.T) {
		stateDir := t.TempDir()
		peer, failNextList, wrapped := newFailPeer(t, []map[string]any{readToolSpec("ping", "v0 startup", true)})
		reg, ws := newD5HTTPTestRegistry(t, wrapped.URL, stateDir)
		defer reg.Close()
		srv, err := reg.server("h", ws)
		if err != nil {
			t.Fatal(err)
		}
		cfg, _ := srv.config()
		catPath := reg.catalogPath(srv.key, cfg)
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()

		// Arm an explicit barrier strictly after pre-check & temp-file staging, strictly before Rename.
		paused := make(chan struct{}, 1)
		release := make(chan struct{})
		var armed atomic.Bool
		armed.Store(true)
		setCommitBarrier(srv, func(_ uint64, tools []Tool) {
			if len(tools) == 1 && tools[0].Name == "v1_stale" && armed.CompareAndSwap(true, false) {
				paused <- struct{}{}
				<-release
			}
		})
		defer setCommitBarrier(srv, nil)

		// 1-3. Start old successful refresh V1, pass pre-check, stage temp file, pause before Rename.
		peer.update(func(p *d5BarrierHTTPServer) {
			p.tools = []map[string]any{readToolSpec("v1_stale", "v1 staged before failure", true)}
		})
		v1ErrCh := make(chan error, 1)
		go func() {
			_, rerr := reg.RefreshTools(ctx, "h", ws)
			v1ErrCh <- rerr
		}()
		select {
		case <-paused:
		case <-ctx.Done():
			t.Fatal("old V1 writer did not reach pre-Rename barrier")
		}
		if countCatalogTmpFiles(catPath) == 0 {
			t.Fatal("expected staged .tmp catalog file to exist at pre-Rename barrier")
		}
		srv.mu.Lock()
		v1Rev := srv.catalogContentRev
		srv.mu.Unlock()

		// 4-5. Start a newer tools/list request and make it fail.
		failNextList.Store(true)
		_, replayErr := reg.CallAgentTool(ctx, AgentCallRequest{
			Workspace:          ws,
			AgentToolName:      "mcp__h__v1_stale",
			ServerID:           "h",
			ToolName:           "v1_stale",
			VerifyCatalogFresh: true,
		})
		if replayErr == nil {
			t.Fatal("expected newer tools/list failure to fail replay")
		}
		if _, ok, _ := reg.ResolveAgentTool(ws, "mcp__h__v1_stale"); ok {
			t.Fatal("live authority must be revoked after newer failure")
		}

		// 6. Release old V1 writer.
		close(release)
		v1Err := <-v1ErrCh

		// 7-8. Verify V1 did not become final disk authority and RefreshTools returned an error.
		if v1Err == nil {
			t.Fatal("old V1 RefreshTools falsely returned nil after newer failure before Rename")
		}
		srv.mu.Lock()
		persistedRev := srv.persistedContentRev
		waiters := srv.persistWaiters
		srv.mu.Unlock()
		if persistedRev >= v1Rev {
			t.Fatalf("persistedContentRev advanced to %d (>= %d) despite newer failure before Rename", persistedRev, v1Rev)
		}
		if waiters != 0 {
			t.Fatalf("persistWaiters leaked: got %d, want 0", waiters)
		}
		assertNoCatalogTmpFiles(t, catPath)

		// 9-10. Reopen a cold Registry and verify stale V1 is NOT exposed as catalog authority.
		coldBeforeRecovery := openColdD5Registry(t, ws, reg, stateDir)
		if _, ok, _ := coldBeforeRecovery.ResolveAgentTool(ws, "mcp__h__v1_stale"); ok {
			_ = coldBeforeRecovery.Close()
			t.Fatal("cold reopen exposed stale v1_stale after newer failure fenced Rename")
		}
		_ = coldBeforeRecovery.Close()

		// 11. Subsequent fresh successful refresh restores authoritative state in memory and on disk.
		peer.update(func(p *d5BarrierHTTPServer) {
			p.tools = []map[string]any{readToolSpec("v3_fresh", "recovered authoritative", true)}
		})
		tools, err := reg.RefreshTools(ctx, "h", ws)
		if err != nil || len(tools) != 1 || tools[0].Name != "v3_fresh" {
			t.Fatalf("recovery RefreshTools mismatch: tools=%+v err=%v", tools, err)
		}
		if err := reg.Close(); err != nil {
			t.Fatal(err)
		}
		coldRecovered := openColdD5Registry(t, ws, reg, stateDir)
		defer coldRecovered.Close()
		b, ok, _ := coldRecovered.ResolveAgentTool(ws, "mcp__h__v3_fresh")
		if !ok || b.Description != "recovered authoritative" {
			t.Fatalf("cold reopen after recovery missing v3_fresh: ok=%v %+v", ok, b)
		}
		if _, staleOK, _ := coldRecovered.ResolveAgentTool(ws, "mcp__h__v1_stale"); staleOK {
			t.Fatal("cold reopen after recovery still exposed stale v1_stale")
		}
	})

	t.Run("tools_list_changed_and_failed_auto_refresh_fences_staged_rename", func(t *testing.T) {
		stateDir := t.TempDir()
		peer, failNextList, wrapped := newFailPeer(t, []map[string]any{})
		reg, ws := newD5HTTPTestRegistry(t, wrapped.URL, stateDir)
		defer reg.Close()
		srv, err := reg.server("h", ws)
		if err != nil {
			t.Fatal(err)
		}
		cfg, _ := srv.config()
		catPath := reg.catalogPath(srv.key, cfg)
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()

		paused := make(chan struct{}, 1)
		release := make(chan struct{})
		var armed atomic.Bool
		armed.Store(true)
		setCommitBarrier(srv, func(_ uint64, tools []Tool) {
			if len(tools) == 1 && tools[0].Name == "v1_notify_stale" && armed.CompareAndSwap(true, false) {
				paused <- struct{}{}
				<-release
			}
		})
		defer setCommitBarrier(srv, nil)

		peer.update(func(p *d5BarrierHTTPServer) {
			p.tools = []map[string]any{readToolSpec("v1_notify_stale", "before notification", true)}
		})
		v1ErrCh := make(chan error, 1)
		go func() {
			_, rerr := reg.RefreshTools(ctx, "h", ws)
			v1ErrCh <- rerr
		}()
		select {
		case <-paused:
		case <-ctx.Done():
			t.Fatal("old V1 writer did not reach pre-Rename barrier")
		}

		// Deliver tools/list_changed and make the triggered auto-refresh fail.
		failNextList.Store(true)
		srv.mu.Lock()
		inst, gen := srv.instanceID, srv.gen
		srv.mu.Unlock()
		srv.handleToolsListChanged(inst, gen)
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			srv.mu.Lock()
			inFlight := srv.refreshInFlight
			inv := srv.liveCatalogInvalid
			srv.mu.Unlock()
			if !inFlight && inv {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}

		close(release)
		if err := <-v1ErrCh; err == nil {
			t.Fatal("V1 RefreshTools falsely returned nil after tools/list_changed + failed auto-refresh")
		}
		assertNoCatalogTmpFiles(t, catPath)
		if _, statErr := os.Stat(catPath); !os.IsNotExist(statErr) {
			t.Fatalf("catalog file %s must not exist when empty startup + invalidated V1 never committed", catPath)
		}
	})
}

// TestD5CommitFencingDeleteDuringOldWrite proves SOL-D5-AUTHORITY-POSTCHECK-01 Test B:
// DeleteScope running while an old writer is paused strictly after pre-check and before Rename
// MUST join the writer before returning, prevent the writer from recreating the deleted file,
// cause the old RefreshTools to return a truthful error, and ensure recreating the same server ID
// never loads the deleted catalog.
func TestD5CommitFencingDeleteDuringOldWrite(t *testing.T) {
	t.Run("delete_scope_joins_and_fences_paused_writer", func(t *testing.T) {
		stateDir := t.TempDir()
		peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("ping", "v0 initial", true)})
		reg, ws := newD5HTTPTestRegistry(t, peer.URL, stateDir)
		defer reg.Close()
		srv, err := reg.server("h", ws)
		if err != nil {
			t.Fatal(err)
		}
		cfg, _ := srv.config()
		catPath := reg.catalogPath(srv.key, cfg)
		if _, err := os.Stat(catPath); err != nil {
			t.Fatalf("expected startup catalog at %s: %v", catPath, err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()

		paused := make(chan struct{}, 1)
		release := make(chan struct{})
		var armed atomic.Bool
		armed.Store(true)
		setCommitBarrier(srv, func(_ uint64, tools []Tool) {
			if len(tools) == 1 && tools[0].Name == "v1_deleted" && armed.CompareAndSwap(true, false) {
				paused <- struct{}{}
				<-release
			}
		})
		defer setCommitBarrier(srv, nil)

		peer.update(func(p *d5BarrierHTTPServer) {
			p.tools = []map[string]any{readToolSpec("v1_deleted", "staged before delete", true)}
		})
		v1ErrCh := make(chan error, 1)
		go func() {
			_, rerr := reg.RefreshTools(ctx, "h", ws)
			v1ErrCh <- rerr
		}()
		select {
		case <-paused:
		case <-ctx.Done():
			t.Fatal("writer did not reach pre-Rename barrier")
		}

		delErrCh := make(chan error, 1)
		go func() {
			delErrCh <- reg.DeleteScope(ScopeProject, "h")
		}()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			srv.mu.Lock()
			deleted := srv.deleted
			srv.mu.Unlock()
			if deleted {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		// DeleteScope MUST NOT return while the old writer is still paused at the pre-Rename barrier.
		select {
		case err := <-delErrCh:
			t.Fatalf("DeleteScope returned early before joining paused writer (err=%v)", err)
		case <-time.After(40 * time.Millisecond):
		}

		close(release)
		if err := <-delErrCh; err != nil {
			t.Fatalf("DeleteScope failed: %v", err)
		}
		if err := <-v1ErrCh; err == nil {
			t.Fatal("old RefreshTools falsely returned nil after DeleteScope")
		}
		if _, statErr := os.Stat(catPath); !os.IsNotExist(statErr) {
			t.Fatalf("cache file %s still exists after DeleteScope returned (statErr=%v)", catPath, statErr)
		}
		assertNoCatalogTmpFiles(t, catPath)

		// Recreate same server ID and verify old catalog is NOT loaded (in-memory or cold reopen).
		if err := reg.UpsertScope(ScopeProject, cfg); err != nil {
			t.Fatalf("UpsertScope recreate: %v", err)
		}
		if _, ok, _ := reg.ResolveAgentTool(ws, "mcp__h__v1_deleted"); ok {
			t.Fatal("recreated server loaded deleted v1_deleted catalog")
		}
		if _, ok, _ := reg.ResolveAgentTool(ws, "mcp__h__ping"); ok {
			t.Fatal("recreated server loaded deleted ping catalog")
		}
		cold := openColdD5Registry(t, ws, reg, stateDir)
		defer cold.Close()
		if _, ok, _ := cold.ResolveAgentTool(ws, "mcp__h__v1_deleted"); ok {
			t.Fatal("cold reopen after recreate loaded deleted v1_deleted catalog")
		}
		if _, ok, _ := cold.ResolveAgentTool(ws, "mcp__h__ping"); ok {
			t.Fatal("cold reopen after recreate loaded deleted ping catalog")
		}
	})

	t.Run("stop_then_delete_scope_joins_persisting_writer", func(t *testing.T) {
		stateDir := t.TempDir()
		peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("ping", "v0 initial", true)})
		reg, ws := newD5HTTPTestRegistry(t, peer.URL, stateDir)
		defer reg.Close()
		srv, err := reg.server("h", ws)
		if err != nil {
			t.Fatal(err)
		}
		cfg, _ := srv.config()
		catPath := reg.catalogPath(srv.key, cfg)
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()

		paused := make(chan struct{}, 1)
		release := make(chan struct{})
		var armed atomic.Bool
		armed.Store(true)
		setCommitBarrier(srv, func(_ uint64, tools []Tool) {
			if len(tools) == 1 && tools[0].Name == "v1_stop_del" && armed.CompareAndSwap(true, false) {
				paused <- struct{}{}
				<-release
			}
		})
		defer setCommitBarrier(srv, nil)

		peer.update(func(p *d5BarrierHTTPServer) {
			p.tools = []map[string]any{readToolSpec("v1_stop_del", "staged before stop+delete", true)}
		})
		v1ErrCh := make(chan error, 1)
		go func() {
			_, rerr := reg.RefreshTools(ctx, "h", ws)
			v1ErrCh <- rerr
		}()
		select {
		case <-paused:
		case <-ctx.Done():
			t.Fatal("writer did not reach pre-Rename barrier")
		}

		// Stop first (drains inFlightFetches), then DeleteScope concurrently before releasing writer.
		genBefore := srv.generation()
		stopErrCh := make(chan error, 1)
		go func() { stopErrCh <- reg.Stop("h", ws) }()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) && srv.generation() == genBefore {
			time.Sleep(5 * time.Millisecond)
		}
		delErrCh := make(chan error, 1)
		go func() { delErrCh <- reg.DeleteScope(ScopeProject, "h") }()
		deadline = time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			srv.mu.Lock()
			deleted := srv.deleted
			srv.mu.Unlock()
			if deleted {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		// DeleteScope must still wait on joinPersists until the paused writer settles!
		select {
		case err := <-delErrCh:
			t.Fatalf("DeleteScope returned before paused Stop writer exited (err=%v)", err)
		case <-time.After(40 * time.Millisecond):
		}

		close(release)
		if err := <-delErrCh; err != nil {
			t.Fatalf("DeleteScope failed: %v", err)
		}
		if err := <-stopErrCh; err != nil {
			t.Fatalf("Stop failed: %v", err)
		}
		if err := <-v1ErrCh; err == nil {
			t.Fatal("old RefreshTools falsely returned nil after Stop+DeleteScope")
		}
		if _, statErr := os.Stat(catPath); !os.IsNotExist(statErr) {
			t.Fatalf("cache file %s exists after Stop+DeleteScope (statErr=%v)", catPath, statErr)
		}
		assertNoCatalogTmpFiles(t, catPath)
	})
}

// TestD5CommitFencingReconfigureDuringOldWrite proves SOL-D5-AUTHORITY-POSTCHECK-01 Test C:
// reconfiguring a server to a new endpoint or exposure while an old writer is paused before Rename
// MUST prevent the old writer from overwriting the new configuration's cache, return a truthful
// error to the old refresh (even if the new config has already persisted), and preserve the exact
// new fingerprint and catalog on cold Registry reopen.
func TestD5CommitFencingReconfigureDuringOldWrite(t *testing.T) {
	t.Run("endpoint_reconfigure_fences_old_writer_even_after_new_config_persists", func(t *testing.T) {
		stateDir := t.TempDir()
		peer1 := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("ping", "v0 peer1", true)})
		peer2 := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("peer2_tool", "authoritative peer2", true)})
		reg, ws := newD5HTTPTestRegistry(t, peer1.URL, stateDir)
		defer reg.Close()
		srv, err := reg.server("h", ws)
		if err != nil {
			t.Fatal(err)
		}
		oldCfg, _ := srv.config()
		catPath := reg.catalogPath(srv.key, oldCfg)
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()

		// Pause ONLY the old-config writer ("old_v1") strictly before Rename.
		paused := make(chan struct{}, 1)
		release := make(chan struct{})
		var armed atomic.Bool
		armed.Store(true)
		setCommitBarrier(srv, func(_ uint64, tools []Tool) {
			if len(tools) == 1 && tools[0].Name == "old_v1" && armed.CompareAndSwap(true, false) {
				paused <- struct{}{}
				<-release
			}
		})
		defer setCommitBarrier(srv, nil)

		peer1.update(func(p *d5BarrierHTTPServer) {
			p.tools = []map[string]any{readToolSpec("old_v1", "old endpoint staged", true)}
		})
		oldRefreshErrCh := make(chan error, 1)
		go func() {
			_, rerr := reg.RefreshTools(ctx, "h", ws)
			oldRefreshErrCh <- rerr
		}()
		select {
		case <-paused:
		case <-ctx.Done():
			t.Fatal("old-config writer did not reach pre-Rename barrier")
		}

		// Reconfigure to peer2 while old_v1 writer is paused before Rename.
		newCfg := oldCfg
		newCfg.URL = peer2.URL
		upsertErrCh := make(chan error, 1)
		go func() {
			upsertErrCh <- reg.UpsertScope(ScopeProject, newCfg)
		}()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			curCfg, _ := srv.config()
			if curCfg.URL == peer2.URL {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if curCfg, _ := srv.config(); curCfg.URL != peer2.URL {
			t.Fatal("UpsertScope did not apply new endpoint config")
		}

		// Persist the NEW configuration's catalog BEFORE releasing the paused old-config writer!
		newTools, err := reg.RefreshTools(ctx, "h", ws)
		if err != nil || len(newTools) != 1 || newTools[0].Name != "peer2_tool" {
			t.Fatalf("new-config RefreshTools failed while old writer paused: tools=%+v err=%v", newTools, err)
		}

		// Now release the paused old-config writer.
		close(release)
		if err := <-upsertErrCh; err != nil {
			t.Fatalf("UpsertScope failed: %v", err)
		}
		if err := <-oldRefreshErrCh; err == nil {
			t.Fatal("old-config RefreshTools falsely returned nil after reconfiguration (even after new config persisted)")
		}
		assertNoCatalogTmpFiles(t, catPath)

		// Verify disk cache still holds the NEW configuration's exact fingerprint and catalog.
		file, ok := readCatalogFile(catPath)
		if !ok {
			t.Fatalf("expected new-config catalog file at %s", catPath)
		}
		wantFP := catalogFingerprint(newCfg, ScopeProject)
		if file.Fingerprint != wantFP || len(file.Tools) != 1 || file.Tools[0].Name != "peer2_tool" {
			t.Fatalf("disk catalog corrupted by old writer: fp=%s wantFP=%s tools=%+v", file.Fingerprint, wantFP, file.Tools)
		}

		// Cold-reopen Registry and verify exact new fingerprint and catalog.
		if err := reg.Close(); err != nil {
			t.Fatal(err)
		}
		cold := openColdD5Registry(t, ws, reg, stateDir)
		defer cold.Close()
		b, ok, _ := cold.ResolveAgentTool(ws, "mcp__h__peer2_tool")
		if !ok || b.Description != "authoritative peer2" {
			t.Fatalf("cold reopen missing peer2_tool: ok=%v %+v", ok, b)
		}
		if _, oldOK, _ := cold.ResolveAgentTool(ws, "mcp__h__old_v1"); oldOK {
			t.Fatal("cold reopen exposed stale old_v1 after reconfiguration")
		}
	})

	t.Run("exposure_only_edit_re_stages_instead_of_writing_stale_fingerprint", func(t *testing.T) {
		stateDir := t.TempDir()
		peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("ping", "v0", true)})
		reg, ws := newD5HTTPTestRegistry(t, peer.URL, stateDir)
		defer reg.Close()
		srv, err := reg.server("h", ws)
		if err != nil {
			t.Fatal(err)
		}
		oldCfg, _ := srv.config()
		catPath := reg.catalogPath(srv.key, oldCfg)
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()

		paused := make(chan struct{}, 1)
		release := make(chan struct{})
		var armed atomic.Bool
		armed.Store(true)
		setCommitBarrier(srv, func(_ uint64, tools []Tool) {
			if len(tools) == 1 && tools[0].Name == "v1_exposure" && armed.CompareAndSwap(true, false) {
				paused <- struct{}{}
				<-release
			}
		})
		defer setCommitBarrier(srv, nil)

		peer.update(func(p *d5BarrierHTTPServer) {
			p.tools = []map[string]any{readToolSpec("v1_exposure", "updated tools", true)}
		})
		v1ErrCh := make(chan error, 1)
		go func() {
			_, rerr := reg.RefreshTools(ctx, "h", ws)
			v1ErrCh <- rerr
		}()
		select {
		case <-paused:
		case <-ctx.Done():
			t.Fatal("writer did not reach pre-Rename barrier")
		}

		// Perform an exposure-only edit (Tools permission override; sameSpawnConfig stays true,
		// project catalogFingerprint changes from -> to and rerecordCatalogs runs).
		newCfg := oldCfg
		newCfg.Tools = map[string]ToolConfig{"v1_exposure": {Permission: PermissionWrite}}
		if err := reg.UpsertScope(ScopeProject, newCfg); err != nil {
			t.Fatalf("UpsertScope exposure edit failed: %v", err)
		}

		// Release writer: MUST detect fingerprint mismatch, discard stale temp file, re-stage with
		// new fingerprint, and commit v1_exposure under newCfg's fingerprint!
		close(release)
		if err := <-v1ErrCh; err != nil {
			t.Fatalf("exposure-only edit racing writer should re-stage cleanly, got err=%v", err)
		}
		assertNoCatalogTmpFiles(t, catPath)
		if err := reg.Close(); err != nil {
			t.Fatal(err)
		}
		cold := openColdD5Registry(t, ws, reg, stateDir)
		defer cold.Close()
		b, ok, _ := cold.ResolveAgentTool(ws, "mcp__h__v1_exposure")
		if !ok || b.Permission != PermissionWrite {
			t.Fatalf("cold reopen after exposure edit expected v1_exposure with write permission, got ok=%v %+v", ok, b)
		}
	})
}

// TestD5CommitFencingEmptyCatalogInteraction proves SOL-D5-AUTHORITY-POSTCHECK-01 Test D:
//   - An older non-empty writer paused before Rename NEVER resurrects retired tools after an
//     authoritative empty catalog supersedes it;
//   - A newer fetch failure during an empty-catalog removal reports a truthful error without
//     resurrecting retired tools on cold reopen;
//   - DeleteScope during an empty-catalog removal joins cleanly, leaves the cache absent, and
//     prevents recreating the server from loading any retired tools.
func TestD5CommitFencingEmptyCatalogInteraction(t *testing.T) {
	t.Run("older_non_empty_writer_cannot_resurrect_after_authoritative_empty_catalog", func(t *testing.T) {
		stateDir := t.TempDir()
		peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("ping", "v0 initial", true)})
		reg, ws := newD5HTTPTestRegistry(t, peer.URL, stateDir)
		defer reg.Close()
		srv, err := reg.server("h", ws)
		if err != nil {
			t.Fatal(err)
		}
		cfg, _ := srv.config()
		catPath := reg.catalogPath(srv.key, cfg)
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()

		// Pause ONLY the non-empty writer ("retired_tool") strictly before Rename; allow the newer
		// empty-catalog writer (len(tools)==0) to commit immediately while non-empty writer is paused!
		paused := make(chan struct{}, 1)
		release := make(chan struct{})
		var armed atomic.Bool
		armed.Store(true)
		setCommitBarrier(srv, func(_ uint64, tools []Tool) {
			if len(tools) == 1 && tools[0].Name == "retired_tool" && armed.CompareAndSwap(true, false) {
				paused <- struct{}{}
				<-release
			}
		})
		defer setCommitBarrier(srv, nil)

		peer.update(func(p *d5BarrierHTTPServer) {
			p.tools = []map[string]any{readToolSpec("retired_tool", "soon retired", true)}
		})
		oldWriterDone := make(chan error, 1)
		go func() {
			_, rerr := reg.RefreshTools(ctx, "h", ws)
			oldWriterDone <- rerr
		}()
		select {
		case <-paused:
		case <-ctx.Done():
			t.Fatal("older non-empty writer did not reach pre-Rename barrier")
		}

		// Newer refresh returns authoritative empty catalog and commits removal while old writer is paused!
		peer.update(func(p *d5BarrierHTTPServer) { p.tools = []map[string]any{} })
		emptyTools, err := reg.RefreshTools(ctx, "h", ws)
		if err != nil || len(emptyTools) != 0 {
			t.Fatalf("empty RefreshTools failed while non-empty writer paused: tools=%+v err=%v", emptyTools, err)
		}
		if _, statErr := os.Stat(catPath); !os.IsNotExist(statErr) {
			t.Fatalf("expected catalog file removed after empty refresh, statErr=%v", statErr)
		}

		// Release the older non-empty writer: MUST NOT rename its staged file or resurrect retired_tool!
		close(release)
		<-oldWriterDone
		assertNoCatalogTmpFiles(t, catPath)
		if _, statErr := os.Stat(catPath); !os.IsNotExist(statErr) {
			t.Fatalf("older non-empty writer resurrected catalog file %s after authoritative empty catalog!", catPath)
		}
		if err := reg.Close(); err != nil {
			t.Fatal(err)
		}
		cold := openColdD5Registry(t, ws, reg, stateDir)
		defer cold.Close()
		if tools, err := cold.AgentTools(ws); err != nil || len(tools) != 0 {
			t.Fatalf("cold reopen after empty catalog exposed resurrected tools: %+v err=%v", tools, err)
		}
	})

	t.Run("failure_during_empty_catalog_write_truthful_error_and_no_resurrection", func(t *testing.T) {
		stateDir := t.TempDir()
		peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("retired_v0", "initial non-empty", true)})
		var failNextList atomic.Bool
		wrapped := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(strings.NewReader(string(body)))
			var req struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
			}
			_ = json.Unmarshal(body, &req)
			if req.Method == "tools/list" && failNextList.CompareAndSwap(true, false) {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"error":   map[string]any{"code": -32000, "message": "newer listing failed after empty"},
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
		cfg, _ := srv.config()
		catPath := reg.catalogPath(srv.key, cfg)
		if _, err := os.Stat(catPath); err != nil {
			t.Fatalf("expected initial catalog at %s: %v", catPath, err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()

		paused := make(chan struct{}, 1)
		release := make(chan struct{})
		var armed atomic.Bool
		armed.Store(true)
		setCommitBarrier(srv, func(_ uint64, tools []Tool) {
			if len(tools) == 0 && armed.CompareAndSwap(true, false) {
				paused <- struct{}{}
				<-release
			}
		})
		defer setCommitBarrier(srv, nil)

		peer.update(func(p *d5BarrierHTTPServer) { p.tools = []map[string]any{} })
		emptyErrCh := make(chan error, 1)
		go func() {
			_, rerr := reg.RefreshTools(ctx, "h", ws)
			emptyErrCh <- rerr
		}()
		select {
		case <-paused:
		case <-ctx.Done():
			t.Fatal("empty writer did not reach pre-commit barrier")
		}
		srv.mu.Lock()
		emptyRev := srv.catalogContentRev
		srv.mu.Unlock()

		// Start a newer tools/list request and fail it while empty removal is paused.
		failNextList.Store(true)
		if _, err := reg.RefreshTools(ctx, "h", ws); err == nil {
			t.Fatal("expected newer RefreshTools to fail")
		}

		// Release empty writer: must report truthful error, NOT advance persistedContentRev, and
		// cold reopen must NOT resurrect retired_v0!
		close(release)
		if err := <-emptyErrCh; err == nil {
			t.Fatal("empty RefreshTools falsely returned nil after newer failure before commit")
		}
		srv.mu.Lock()
		persistedAfter := srv.persistedContentRev
		srv.mu.Unlock()
		if persistedAfter >= emptyRev {
			t.Fatalf("persistedContentRev advanced to %d (>= %d) despite newer failure", persistedAfter, emptyRev)
		}
		coldAfterFail := openColdD5Registry(t, ws, reg, stateDir)
		if _, ok, _ := coldAfterFail.ResolveAgentTool(ws, "mcp__h__retired_v0"); ok {
			_ = coldAfterFail.Close()
			t.Fatal("cold reopen resurrected retired_v0 after empty catalog became authoritative")
		}
		_ = coldAfterFail.Close()

		// Subsequent fresh refresh restores authoritative state cleanly.
		peer.update(func(p *d5BarrierHTTPServer) {
			p.tools = []map[string]any{readToolSpec("fresh_after_empty", "recovered", true)}
		})
		if _, err := reg.RefreshTools(ctx, "h", ws); err != nil {
			t.Fatalf("recovery RefreshTools failed: %v", err)
		}
		if err := reg.Close(); err != nil {
			t.Fatal(err)
		}
		coldRecovered := openColdD5Registry(t, ws, reg, stateDir)
		defer coldRecovered.Close()
		if _, ok, _ := coldRecovered.ResolveAgentTool(ws, "mcp__h__fresh_after_empty"); !ok {
			t.Fatal("cold reopen after recovery missing fresh_after_empty")
		}
	})

	t.Run("delete_scope_during_empty_catalog_write", func(t *testing.T) {
		stateDir := t.TempDir()
		peer := newD5BarrierHTTPServer(t, []map[string]any{readToolSpec("retired_v0", "initial", true)})
		reg, ws := newD5HTTPTestRegistry(t, peer.URL, stateDir)
		defer reg.Close()
		srv, err := reg.server("h", ws)
		if err != nil {
			t.Fatal(err)
		}
		cfg, _ := srv.config()
		catPath := reg.catalogPath(srv.key, cfg)
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()

		paused := make(chan struct{}, 1)
		release := make(chan struct{})
		var armed atomic.Bool
		armed.Store(true)
		setCommitBarrier(srv, func(_ uint64, tools []Tool) {
			if len(tools) == 0 && armed.CompareAndSwap(true, false) {
				paused <- struct{}{}
				<-release
			}
		})
		defer setCommitBarrier(srv, nil)

		peer.update(func(p *d5BarrierHTTPServer) { p.tools = []map[string]any{} })
		emptyErrCh := make(chan error, 1)
		go func() {
			_, rerr := reg.RefreshTools(ctx, "h", ws)
			emptyErrCh <- rerr
		}()
		select {
		case <-paused:
		case <-ctx.Done():
			t.Fatal("empty writer did not reach pre-commit barrier")
		}

		delErrCh := make(chan error, 1)
		go func() { delErrCh <- reg.DeleteScope(ScopeProject, "h") }()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			srv.mu.Lock()
			deleted := srv.deleted
			srv.mu.Unlock()
			if deleted {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}

		close(release)
		if err := <-delErrCh; err != nil {
			t.Fatalf("DeleteScope failed: %v", err)
		}
		if err := <-emptyErrCh; err == nil {
			t.Fatal("empty RefreshTools falsely returned nil after DeleteScope")
		}
		if _, statErr := os.Stat(catPath); !os.IsNotExist(statErr) {
			t.Fatalf("catalog file %s still exists after DeleteScope (statErr=%v)", catPath, statErr)
		}
		if err := reg.UpsertScope(ScopeProject, cfg); err != nil {
			t.Fatalf("UpsertScope recreate: %v", err)
		}
		if _, ok, _ := reg.ResolveAgentTool(ws, "mcp__h__retired_v0"); ok {
			t.Fatal("recreated server loaded retired_v0 after DeleteScope")
		}
	})
}
