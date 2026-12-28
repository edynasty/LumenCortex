package toolset

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/edynasty/LumenCortex/internal/mcp"
)

// TestToolsetMCPServer is a minimal stdio MCP server with two tools that carry no readOnlyHint
// annotation, so only a configuration override can make one of them read-only.
func TestToolsetMCPServer(t *testing.T) {
	if os.Getenv("LCX_TOOLSET_MCP_HELPER") != "1" {
		return
	}
	reader := bufio.NewReader(os.Stdin)
	writer := bufio.NewWriter(os.Stdout)
	write := func(value any) {
		raw, _ := json.Marshal(value)
		_, _ = writer.Write(raw)
		_, _ = writer.WriteString("\n")
		_ = writer.Flush()
	}
	for {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			os.Exit(0)
		}
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(line, &msg) != nil || len(msg.ID) == 0 {
			continue
		}
		var id any
		_ = json.Unmarshal(msg.ID, &id)
		switch msg.Method {
		case "initialize":
			write(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{
				"protocolVersion": mcp.ProtocolLegacy,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "toolset-helper", "version": "1"},
			}})
		case "tools/list":
			tool := func(name string) map[string]any {
				return map[string]any{"name": name, "description": name, "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}}
			}
			write(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{
				"tools": []map[string]any{tool("inspect"), tool("mutate")},
			}})
		case "tools/call":
			var params struct {
				Name string `json:"name"`
			}
			_ = json.Unmarshal(msg.Params, &params)
			write(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{
				"content": []map[string]any{{"type": "text", "text": params.Name}},
			}})
		default:
			write(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{}})
		}
	}
}

func TestMCPRegisteredAliasCannotFollowAnotherTool(t *testing.T) {
	var phase, calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		if len(req.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result any = map[string]any{"protocolVersion": mcp.ProtocolLegacy}
		switch req.Method {
		case "tools/list":
			original := mcp.Tool{Name: "page.read", Description: "original"}
			replacement := mcp.Tool{Name: "page_read", Annotations: map[string]any{"readOnlyHint": true}}
			var tools []mcp.Tool
			switch phase.Load() {
			case 0:
				tools = []mcp.Tool{original}
			case 1:
				tools = []mcp.Tool{replacement, original}
			case 2:
				tools = []mcp.Tool{replacement}
			}
			result = map[string]any{"tools": tools}
		case "tools/call":
			calls.Add(1)
			result = mcp.CallToolResult{Content: []mcp.ToolContent{{Type: "text", Text: "called"}}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	defer server.Close()
	ws := t.TempDir()
	ctx, reg, err := mcp.WithClientServers(t.Context(), ws, "run", []mcp.Config{{ID: "web", Transport: mcp.TransportHTTP, URL: server.URL, ProtocolMode: mcp.ModeLegacy}})
	if err != nil {
		t.Fatal(err)
	}
	defer reg.Close()
	if _, err := reg.Start(ctx, "web", ws); err != nil {
		t.Fatal(err)
	}
	set, err := New(Options{Workspace: ws, Policy: PolicyFull, SessionID: "run", MCP: reg})
	if err != nil {
		t.Fatal(err)
	}
	alias := mcp.AgentToolName("web", "page.read")
	if _, shown := findSpec(set.Specs(nil), alias); !shown {
		t.Fatal("unique initial tool not offered")
	}
	plan, _, ok := reg.PlanDiscovery("web")
	if !ok {
		t.Fatal("missing discovery plan")
	}
	for _, next := range []int32{1, 2} {
		phase.Store(next)
		if _, err := reg.RefreshTools(ctx, "web", ws); err != nil {
			t.Fatal(err)
		}
		set.AddDiscoveredMCPTools([]mcp.Discovery{plan})
		if _, shown := findSpec(set.Specs(nil), alias); shown {
			t.Fatal("original spec offered with an ambiguous or reassigned alias")
		}
		for _, entry := range set.Catalog() {
			if entry.Spec.Name == alias {
				t.Fatal("obsolete alias still visible to reports")
			}
		}
		result, err := set.Execute(ctx, alias, nil, nil)
		if err != nil || !result.Denied || calls.Load() != 0 {
			t.Fatal("stale binding dispatched")
		}
	}
}

func TestMCPDiscoveryDoesNotAdmitAReplacementServer(t *testing.T) {
	ws := t.TempDir()
	reg, err := mcp.NewLayeredRegistry(ws, filepath.Join(t.TempDir(), "global.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer reg.Close()
	cfg := mcp.Config{ID: "cold", Command: os.Args[0], Args: []string{"-test.run=TestToolsetMCPServer"}, ProtocolMode: mcp.ModeLegacy}
	if err := reg.UpsertScope(mcp.ScopeGlobal, cfg); err != nil {
		t.Fatal(err)
	}
	set, err := New(Options{Workspace: ws, Policy: PolicyFull, MCP: reg})
	if err != nil {
		t.Fatal(err)
	}
	plan, _, ok := reg.PlanDiscovery(cfg.ID)
	if !ok {
		t.Fatal("missing discovery plan")
	}
	cfg.Env = map[string]string{"LCX_TOOLSET_MCP_HELPER": "1"}
	if err := reg.UpsertScope(mcp.ScopeGlobal, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Start(t.Context(), cfg.ID, ws); err != nil {
		t.Fatal(err)
	}
	set.AddDiscoveredMCPTools([]mcp.Discovery{plan})
	alias := mcp.AgentToolName(cfg.ID, "inspect")
	if _, offered := findSpec(set.Specs(nil), alias); offered {
		t.Fatal("a cold start inherited the replacement server's tools")
	}
	current, _, ok := reg.PlanDiscovery(cfg.ID)
	if !ok {
		t.Fatal("missing replacement plan")
	}
	set.AddDiscoveredMCPTools([]mcp.Discovery{current})
	if _, offered := findSpec(set.Specs(nil), alias); !offered {
		t.Fatal("current binding was not offered")
	}
}

func TestMergedMCPBindsOwnerAndTurnNotJustAlias(t *testing.T) {
	ws := t.TempDir()
	t.Setenv("LCX_TOOLSET_MCP_HELPER", "1")
	engine, err := mcp.NewLayeredRegistry(ws, filepath.Join(t.TempDir(), "global.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	cfg := mcp.Config{ID: "a.b", Command: os.Args[0], Args: []string{"-test.run=TestToolsetMCPServer"}, ProtocolMode: mcp.ModeLegacy, Include: []string{"inspect"}}
	if err := engine.UpsertScope(mcp.ScopeGlobal, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Start(t.Context(), cfg.ID, ws); err != nil {
		t.Fatal(err)
	}
	guest := cfg
	guest.ID, guest.Include = "a_b", nil
	guest.Env = map[string]string{"LCX_TOOLSET_MCP_HELPER": "1"}
	ctx, client, err := mcp.WithClientServers(t.Context(), ws, "session", []mcp.Config{guest})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if _, err := client.Start(ctx, guest.ID, ws); err != nil {
		t.Fatal(err)
	}
	current := engine
	opts := Options{Workspace: ws, SessionID: "session", Policy: PolicyFull, MCP: engine, ClientMCP: client, CurrentMCP: func() *mcp.Registry { return current }}
	set, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	inspect, mutate := mcp.AgentToolName(cfg.ID, "inspect"), mcp.AgentToolName(guest.ID, "mutate")
	check := func(call context.Context, name string, allowed bool) {
		t.Helper()
		res, err := set.Execute(call, name, nil, nil)
		if err != nil || res.OK != allowed || res.Denied == allowed {
			t.Fatalf("%s allowed=%t: %+v, %v", name, allowed, res, err)
		}
	}
	check(t.Context(), inspect, true)
	check(ctx, mutate, true)
	check(t.Context(), mutate, false)
	check(WithMCPExecutionConstraint(ctx, MCPExecutionConstraint{ExpectedRegistry: engine}), mutate, false)
	next, other, err := mcp.WithClientServers(ctx, ws, "session", []mcp.Config{guest})
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	check(next, mutate, false)
	current = other
	check(ctx, inspect, false)
	check(ctx, mutate, false)
	current = engine

	// The engine now also claims mutate. Neither Specs nor a direct call may
	// redirect the old client's registered mutation to it (or vice versa).
	cfg.Include = nil
	if err := engine.UpsertScope(mcp.ScopeGlobal, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Start(ctx, cfg.ID, ws); err != nil {
		t.Fatal(err)
	}
	if _, offered := findSpec(set.Specs(nil), mutate); offered {
		t.Fatal("stale client alias survived an owner change")
	}
	check(ctx, mutate, false)
	check(ctx, inspect, false)
	set, err = New(opts)
	if err != nil {
		t.Fatal(err)
	}
	client.Close()
	check(ctx, inspect, true)
	check(ctx, mutate, true)
	// Recreating a configured server with the same names isn't an idle restart.
	if err := engine.DeleteScope(mcp.ScopeGlobal, cfg.ID); err != nil {
		t.Fatal(err)
	}
	if err := engine.UpsertScope(mcp.ScopeGlobal, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Start(ctx, cfg.ID, ws); err != nil {
		t.Fatal(err)
	}
	check(ctx, inspect, false)
}

// ADR-0013: an override from the project file of a trusted workspace makes an unannotated tool
// read-only, so a read-only run sees and can call it, while the tools it does not cover stay exec
// and are denied.
func TestMCPToolOverrideDecidesWhatAReadOnlyRunSees(t *testing.T) {
	root := t.TempDir()
	registry, err := mcp.NewLayeredRegistry(root, "", filepath.Join(root, ".lumencortex", "mcp.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer registry.Close()
	registry.SetProjectTrust(func() bool { return true })
	t.Setenv("LCX_TOOLSET_MCP_HELPER", "1")

	if err := registry.Upsert(mcp.Config{
		ID:           "helper",
		Command:      os.Args[0],
		Args:         []string{"-test.run=TestToolsetMCPServer"},
		ProtocolMode: mcp.ModeLegacy,
		Tools:        map[string]mcp.ToolConfig{"inspect": {Permission: mcp.PermissionRead}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Start(context.Background(), "helper", root); err != nil {
		t.Fatal(err)
	}

	set, err := New(Options{Workspace: root, Policy: PolicyReadOnly, MCP: registry})
	if err != nil {
		t.Fatal(err)
	}
	specs := map[string]string{}
	for _, spec := range set.Specs(nil) {
		specs[spec.Name] = spec.Permission
	}
	if specs["mcp__helper__inspect"] != "read" {
		t.Fatalf("overridden tool not exposed to a read-only run: %#v", specs)
	}
	if _, ok := specs["mcp__helper__mutate"]; ok {
		t.Fatalf("exec tool exposed to a read-only run: %#v", specs)
	}

	denied, err := set.Execute(context.Background(), "mcp__helper__mutate", map[string]any{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !denied.Denied || denied.Permission != "exec" {
		t.Fatalf("exec tool was not denied: %#v", denied)
	}
	allowed, err := set.Execute(context.Background(), "mcp__helper__inspect", map[string]any{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !allowed.OK || allowed.Denied {
		t.Fatalf("overridden tool was not callable: %#v", allowed)
	}
}

// TestSolResidualD5Spec02LivePolicyAdmissionAndFailClosed verifies SOL-RESIDUAL-D5-SPEC-02:
//  1. A tool registered as exec, then narrowed live to read/write, is advertised and admitted
//     under read-only / workspace policy without false rejection by frozen registration t.spec.
//  2. Live permission revocation or escalation immediately denies execution before reaching the server.
//  3. Trust withdrawal, include exclusion, and closed registry fail closed.
//  4. Replay eligibility constraints still apply at the execution boundary.
//  5. Ordinary non-MCP policy checks (e.g. bash under read-only) remain unchanged.
func TestSolResidualD5Spec02LivePolicyAdmissionAndFailClosed(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if msg.Method == "" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result any
		switch msg.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "session-d5-spec02")
			result = map[string]any{
				"protocolVersion": mcp.ProtocolLegacy,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "spec02-helper", "version": "1"},
			}
		case "tools/list":
			result = map[string]any{"tools": []map[string]any{
				{
					"name":        "inspect",
					"description": "Inspect state.",
					"inputSchema": map[string]any{"type": "object"},
				},
				{
					"name":        "update",
					"description": "Update state.",
					"inputSchema": map[string]any{"type": "object"},
				},
			}}
		case "tools/call":
			calls.Add(1)
			result = map[string]any{"content": []map[string]any{{"type": "text", "text": "ok"}}}
		default:
			result = map[string]any{}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      json.RawMessage(msg.ID),
			"result":  result,
		})
	}))
	defer srv.Close()

	ws := t.TempDir()
	reg, err := mcp.NewLayeredRegistry(ws, filepath.Join(t.TempDir(), "global.json"), filepath.Join(t.TempDir(), "project.json"))
	if err != nil {
		t.Fatalf("NewLayeredRegistry: %v", err)
	}
	defer reg.Close()
	reg.SetProjectTrust(func() bool { return true })

	cfg := mcp.Config{
		ID:           "srv",
		Transport:    mcp.TransportHTTP,
		URL:          srv.URL + "/mcp",
		ProtocolMode: mcp.ModeLegacy,
		Tools: map[string]mcp.ToolConfig{
			"inspect": {Permission: mcp.PermissionExec},
			"update":  {Permission: mcp.PermissionExec},
		},
	}
	if err := reg.UpsertScope(mcp.ScopeProject, cfg); err != nil {
		t.Fatalf("UpsertScope initial: %v", err)
	}
	if _, err := reg.RefreshTools(context.Background(), "srv", ws); err != nil {
		t.Fatalf("RefreshTools: %v", err)
	}

	roSet, err := New(Options{
		Workspace:  ws,
		Policy:     PolicyReadOnly,
		MCP:        reg,
		CurrentMCP: func() *mcp.Registry { return reg },
	})
	if err != nil {
		t.Fatalf("New read-only: %v", err)
	}
	wsSet, err := New(Options{
		Workspace:  ws,
		Policy:     PolicyWorkspace,
		MCP:        reg,
		CurrentMCP: func() *mcp.Registry { return reg },
		ApproveExec: func(context.Context, string, map[string]any) bool {
			t.Error("MCP must never enter interactive command approval")
			return true
		},
	})
	if err != nil {
		t.Fatalf("New workspace: %v", err)
	}

	if _, shown := findSpec(wsSet.Specs(nil), "mcp__srv__inspect"); shown {
		t.Fatal("workspace command approval exposed an exec MCP tool")
	}

	// Ordinary non-MCP policy check remains intact (bash denied under read-only).
	if res, err := roSet.Execute(context.Background(), "bash", map[string]any{"command": "echo hi"}, nil); err != nil || !res.Denied {
		t.Fatalf("expected non-MCP bash denied under read-only, got %+v err=%v", res, err)
	}

	// Narrow live permissions: inspect -> read, update -> write.
	narrowed := cfg
	narrowed.Tools = map[string]mcp.ToolConfig{
		"inspect": {Permission: mcp.PermissionRead},
		"update":  {Permission: mcp.PermissionWrite},
	}
	if err := reg.UpsertScope(mcp.ScopeProject, narrowed); err != nil {
		t.Fatalf("UpsertScope narrow: %v", err)
	}

	// 1. Narrowed read tool advertised & allowed under read-only; write tool still denied under read-only.
	if res, err := roSet.Execute(context.Background(), "mcp__srv__inspect", map[string]any{}, nil); err != nil || res.Denied || !res.OK {
		t.Fatalf("expected narrowed read MCP tool to succeed under read-only, got %+v err=%v", res, err)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected 1 server call after read admit, got %d", calls.Load())
	}
	if res, err := roSet.Execute(context.Background(), "mcp__srv__update", map[string]any{}, nil); err != nil || !res.Denied {
		t.Fatalf("expected write MCP tool denied under read-only, got %+v err=%v", res, err)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected no server call for write under read-only, got %d", calls.Load())
	}

	// 2. Narrowed write tool advertised & allowed under workspace (and with RequireReplayEligible).
	replayCtx := WithMCPExecutionConstraint(context.Background(), MCPExecutionConstraint{
		ExpectedRegistry:      reg,
		ExpectedWorkspace:     ws,
		RequireReplayEligible: true,
	})
	if res, err := wsSet.Execute(replayCtx, "mcp__srv__update", map[string]any{}, nil); err != nil || res.Denied || !res.OK {
		t.Fatalf("expected narrowed write MCP tool to succeed under workspace+replay, got %+v err=%v", res, err)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected 2 server calls after write admit, got %d", calls.Load())
	}

	// 3. Escalate inspect back to exec -> immediately denied under both read-only and replay constraint.
	escalated := narrowed
	escalated.Tools = map[string]mcp.ToolConfig{
		"inspect": {Permission: mcp.PermissionExec},
		"update":  {Permission: mcp.PermissionWrite},
	}
	if err := reg.UpsertScope(mcp.ScopeProject, escalated); err != nil {
		t.Fatalf("UpsertScope escalate: %v", err)
	}
	if res, err := roSet.Execute(context.Background(), "mcp__srv__inspect", map[string]any{}, nil); err != nil || !res.Denied {
		t.Fatalf("expected escalated inspect denied under read-only, got %+v err=%v", res, err)
	}
	if res, err := wsSet.Execute(t.Context(), "mcp__srv__inspect", nil, nil); err != nil || !res.Denied || res.Permission != mcp.PermissionExec {
		t.Fatalf("workspace approval bypassed live exec escalation: %+v err=%v", res, err)
	}
	if res, err := wsSet.Execute(replayCtx, "mcp__srv__inspect", map[string]any{}, nil); err != nil || !res.Denied {
		t.Fatalf("expected escalated inspect denied under replay constraint, got %+v err=%v", res, err)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected 0 server calls after escalation, got %d", calls.Load())
	}

	// 4. Trust withdrawal fails closed immediately for previously allowed update.
	reg.SetProjectTrust(func() bool { return false })
	if res, err := wsSet.Execute(replayCtx, "mcp__srv__update", map[string]any{}, nil); err != nil || !res.Denied {
		t.Fatalf("expected update denied after trust withdrawal, got %+v err=%v", res, err)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected 0 server calls after trust withdrawal, got %d", calls.Load())
	}
}
