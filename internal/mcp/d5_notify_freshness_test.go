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
