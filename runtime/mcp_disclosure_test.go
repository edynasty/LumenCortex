package runtime

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/mcp"
	"github.com/edynasty/LumenCortex/protocol"
)

const disclosureNative = "mcp__sky__aurora"

// Only a real call of aurora with the disclosed schema's argument may cross
// the HTTP boundary. Selection is always local.
func disclosureEngine(t *testing.T, direct bool) (*Engine, []mcp.Tool, *atomic.Int32) {
	t.Helper()
	catalog := []mcp.Tool{{
		Name: "aurora", Description: "Read a polar forecast.", Annotations: map[string]any{"readOnlyHint": true},
		InputSchema: map[string]any{
			"type": "object", "required": []any{"station"}, "additionalProperties": false,
			"properties": map[string]any{"station": map[string]any{"type": "string", "enum": []any{"R7", "R8"}}},
		},
	}}
	for i := range 16 {
		catalog = append(catalog, mcp.Tool{Name: fmt.Sprintf("star_%d", i), InputSchema: map[string]any{"type": "object"}})
	}
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg struct {
			ID     json.RawMessage
			Method string
			Params struct {
				Name      string
				Arguments map[string]any
			}
		}
		if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&msg) != nil || len(msg.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result any
		switch msg.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "disclosure")
			result = map[string]any{"protocolVersion": mcp.ProtocolLegacy, "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]string{"name": "sky", "version": "1"}}
		case "tools/list":
			result = map[string]any{"tools": catalog}
		case "tools/call":
			calls.Add(1)
			if msg.Params.Name != "aurora" || msg.Params.Arguments["station"] != "R7" {
				t.Errorf("unexpected MCP dispatch: %+v", msg.Params)
			}
			result = mcp.CallToolResult{Content: []mcp.ToolContent{{Type: "text", Text: "forecast-clear"}}}
		default:
			result = map[string]any{}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": result})
	}))
	t.Cleanup(srv.Close)
	var extra string
	if direct {
		extra = `"features":{"mcpDirect":true}`
	}
	useGlobalConfig(t, strings.Replace(modelConfig(extra), `"test/a"`, `"test/c"`, 1))
	useGlobalMCP(t, map[string]any{"sky": map[string]any{"transport": mcp.TransportHTTP, "url": srv.URL + "/mcp", "protocolMode": mcp.ModeLegacy}})
	e := openTestEngine(t)
	if _, err := e.MCPRefreshTools(t.Context(), "", "sky"); err != nil {
		t.Fatal(err)
	}
	return e, catalog, &calls
}

func TestMCPDisclosurePreviewDispatchAndResume(t *testing.T) {
	e, catalog, calls := disclosureEngine(t, false)
	ctx := t.Context()
	id := newTestSession(t, e, "check the forecast").ID
	preview, err := e.EffectivePrompt(ctx, EffectivePromptRequest{SessionID: id, Policy: "full"})
	if err != nil {
		t.Fatal(err)
	}
	query := CapabilityQuery{SessionID: id}
	caps, err := e.Capabilities(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	cost, err := e.ToolSchemaCost(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	reported := map[string]PromptTool{}
	var included []string
	for _, tool := range preview.Tools {
		reported[tool.Name] = tool
		if tool.Included {
			included = append(included, tool.Name)
		}
	}
	for _, tool := range catalog {
		name := mcp.AgentToolName("sky", tool.Name)
		if entry := reported[name]; entry.Included || entry.Reason != "deferred" || !capabilityByID(t, caps, name).Enabled {
			t.Fatalf("expected available but deferred %s: %+v", name, entry)
		}
	}

	// Interrupt at a settled step boundary, with a selected page and its
	// successful native call in history. Neither counts as a grant on resume.
	p := &scriptedTools{steps: []func(protocol.ProviderRequest) protocol.ProviderResponse{
		func(protocol.ProviderRequest) protocol.ProviderResponse {
			return toolCalls(tc("select", "select_mcp", `{"query":"AURORA"}`), tc("early", disclosureNative, `{"station":"R8"}`))
		},
	}}
	p.call("forecast", disclosureNative, fixed(`{"station":"R7"}`))
	res, err := e.RunAgent(ctx, id, AgentOptions{ModelRef: bindRef(e, "c", p), Policy: "full", MaxSteps: 2})
	if err == nil || res.ExitKind != agent.KindMaxSteps || res.Status != "interrupted" || len(p.requests) != 2 {
		t.Fatalf("expected safe interruption after dispatch: %+v, requests=%d, err=%v", res, len(p.requests), err)
	}
	first, next := p.requests[0], p.requests[1]
	if spec, ok := findToolSpec(first.Tools, "select_mcp"); !ok || spec.Permission != "read" || spec.MutatesWorkspace || !slices.Equal(included, toolNames(first)) {
		t.Fatalf("preview=%v initial=%v selector=%+v", included, toolNames(first), spec)
	}
	if cost.BuiltinTools != len(first.Tools) || cost.BuiltinBytes != specBytes(first.Tools) || cost.TotalBytes != cost.BuiltinBytes || cost.MCPTools["sky"] != 0 || len(cost.UndiscoveredMCP) != 0 {
		t.Fatalf("initial cost=%+v, sent %d tools / %d bytes", cost, len(first.Tools), specBytes(first.Tools))
	}
	if spec, ok := findToolSpec(next.Tools, disclosureNative); !ok || spec.Permission != "read" || !reflect.DeepEqual(spec.Parameters, catalog[0].InputSchema) || !strings.Contains(lastToolResult(next, "select"), disclosureNative) {
		t.Fatalf("disclosed spec=%+v, receipt=%q", spec, lastToolResult(next, "select"))
	}
	for _, tool := range next.Tools {
		if strings.HasPrefix(tool.Name, "mcp__") && tool.Name != disclosureNative {
			t.Fatalf("unrelated tool offered: %s", tool.Name)
		}
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	e = openEngineAt(t, e.workspace)
	resume := (&scriptedTools{}).call("stale", disclosureNative, fixed(`{"station":"R8"}`))
	res, err = e.RunAgent(ctx, id, AgentOptions{ModelRef: bindRef(e, "c", resume), Policy: "full", MaxSteps: 4})
	if err != nil || res.Status != "completed" || len(resume.requests) != 2 || calls.Load() != 1 {
		t.Fatalf("resume=%+v, requests=%d, calls=%d, err=%v", res, len(resume.requests), calls.Load(), err)
	}
	if req := resume.requests[0]; !slices.Equal(toolNames(req), included) || !strings.Contains(lastToolResult(req, "forecast"), "forecast-clear") {
		t.Fatalf("resume tools=%v, previous result=%q", toolNames(req), lastToolResult(req, "forecast"))
	}
	entries := steps(t, e, id)
	envs := envelopeRows(t, e, id)
	if len(entries) != 4 || len(envs) != 4 {
		t.Fatalf("steps=%d, envelopes=%d", len(entries), len(envs))
	}
	verifyTrace(t, entries)
	for i, tools := range [][]protocol.ToolSpec{first.Tools, next.Tools, resume.requests[0].Tools, resume.requests[1].Tools} {
		if entries[i].ModelRef == "" || envs[i].Digest != specsDigest(t, tools) {
			t.Fatalf("step %d: missing replay model or mismatched admitted schema", i+1)
		}
	}
	for i, want := range map[int]string{0: "early", 2: "stale"} {
		var step struct {
			ToolCalls []struct {
				ID, Name string
				Denied   bool
			}
		}
		decodeJSON(t, entries[i].raw, &step)
		if len(step.ToolCalls) == 0 {
			t.Fatalf("step %d has no tool decisions", i+1)
		}
		if last := step.ToolCalls[len(step.ToolCalls)-1]; last.ID != want || last.Name != disclosureNative || !last.Denied {
			t.Fatalf("unoffered %s not denied: %+v", want, last)
		}
	}
	execs, _ := readProvenance(t, e, id)
	if len(execs) != 1 || execs[0].Tool != disclosureNative || execs[0].Request != envs[1].ID || execs[0].Outcome != "completed" {
		t.Fatalf("only the offered native call should have executed: %+v", execs)
	}
}

func TestMCPDisclosureDeniedProvider(t *testing.T) {
	e, _, calls := disclosureEngine(t, false)
	ctx := t.Context()
	q := CapabilityQuery{Denylist: []string{"sky"}}
	caps, err := e.Capabilities(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := capabilityLookup(caps, "select_mcp"); ok {
		t.Fatal("selector for denied provider")
	}
	if c := capabilityByID(t, caps, disclosureNative); c.Enabled || c.DisabledReason != "denylist" {
		t.Fatalf("lost disabled record: %+v", c)
	}
	cost, err := e.ToolSchemaCost(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	without, err := e.ToolSchemaCost(ctx, CapabilityQuery{Denylist: []string{"sky", "select_mcp"}})
	if err != nil || !reflect.DeepEqual(cost, without) || cost.MCPTools["sky"] != 0 || calls.Load() != 0 {
		t.Fatalf("charged a denied server: %+v vs %+v (%v)", cost, without, err)
	}
}

func TestMCPDisclosureDirectConfig(t *testing.T) {
	e, catalog, calls := disclosureEngine(t, true)
	ctx := t.Context()
	id := newTestSession(t, e, "forecast").ID
	deny := []string{mcp.AgentToolName("sky", "star_0")}
	preview, err := e.EffectivePrompt(ctx, EffectivePromptRequest{SessionID: id, Policy: "full", ToolDenylist: deny})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range preview.Tools {
		if tool.Included {
			names = append(names, tool.Name)
		}
	}
	p := (&scriptedTools{}).call("forecast", disclosureNative, fixed(`{"station":"R7"}`))
	res, err := e.RunAgent(ctx, id, AgentOptions{ModelRef: bindRef(e, "c", p), Policy: "full", ToolDenylist: deny, MaxSteps: 2})
	if err != nil || res.Status != "completed" || calls.Load() != 1 || len(p.requests) != 2 || !slices.Equal(names, toolNames(p.requests[0])) || slices.Contains(names, "select_mcp") || slices.Contains(names, deny[0]) {
		t.Fatalf("direct dispatch: %v calls=%d err=%v", names, calls.Load(), err)
	}
	cost, err := e.ToolSchemaCost(ctx, CapabilityQuery{SessionID: id, Denylist: deny})
	if err != nil || cost.MCPTools["sky"] != len(catalog)-1 {
		t.Fatalf("direct cost: %+v %v", cost, err)
	}
}

func TestMCPDisclosureExplicitAllowlist(t *testing.T) {
	e, _, calls := disclosureEngine(t, false)
	id := newTestSession(t, e, "check station R7").ID
	allow := []string{disclosureNative}
	p := (&scriptedTools{}).call("direct", disclosureNative, fixed(`{"station":"R7"}`))
	res, err := e.RunAgent(t.Context(), id, AgentOptions{ModelRef: bindRef(e, "c", p), Policy: "full", ToolAllowlist: allow, MaxSteps: 3})
	if err != nil || res.Status != "completed" || len(p.requests) != 2 || calls.Load() != 1 {
		t.Fatalf("direct run=%+v, requests=%d, calls=%d, err=%v", res, len(p.requests), calls.Load(), err)
	}
	cost, err := e.ToolSchemaCost(t.Context(), CapabilityQuery{SessionID: id, Allowlist: allow})
	if err != nil || !slices.Equal(toolNames(p.requests[0]), allow) || cost.MCPTools["sky"] != 1 || cost.TotalBytes != specBytes(p.requests[0].Tools) {
		t.Fatalf("allowlist tools=%v cost=%+v err=%v", toolNames(p.requests[0]), cost, err)
	}

	// Dropping the host filter restores the large catalog, not the last grant.
	fresh := &scriptedTools{}
	res, err = e.RunAgent(t.Context(), id, AgentOptions{Input: "another forecast", ModelRef: bindRef(e, "c", fresh), Policy: "full", MaxSteps: 2})
	if err != nil || res.Status != "completed" || len(fresh.requests) != 1 {
		t.Fatalf("new turn=%+v, err=%v", res, err)
	}
	if names := toolNames(fresh.requests[0]); !slices.Contains(names, "select_mcp") || slices.Contains(names, disclosureNative) {
		t.Fatalf("new turn inherited an old grant: %v", names)
	}
}
