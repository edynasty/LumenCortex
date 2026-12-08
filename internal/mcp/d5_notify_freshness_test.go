package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
		case <-refreshDone:
		case <-time.After(5 * time.Second):
			t.Fatal("in-flight refresh did not settle after reg.Close")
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
