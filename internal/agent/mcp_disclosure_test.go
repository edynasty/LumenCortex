package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

func mcpFixture(server string, n int) []toolset.CatalogTool {
	out := make([]toolset.CatalogTool, n)
	for i := range out {
		out[i] = toolset.CatalogTool{Source: "mcp:" + server, Spec: protocol.ToolSpec{
			Name: fmt.Sprintf("mcp__%s__op_%02d", server, i), Permission: "read", Description: "Look up external records.",
			Parameters: map[string]any{"type": "object", "properties": map[string]any{"id": map[string]any{"type": "string"}}},
		}}
	}
	return out
}

// Match the observed counts and byte totals, not any server's private schema.
// This measures Core JSON and local estimates, not an upstream tokenizer.
func TestMCPDisclosurePrefixCost(t *testing.T) {
	tools := &catalogToolsFake{}
	for _, group := range []struct {
		server       string
		count, bytes int
	}{{"alpha", 45, 58919}, {"beta", 33, 34688}, {"gamma", 30, 34481}} {
		entries := mcpFixture(group.server, group.count)
		raw, err := json.Marshal((&catalogToolsFake{entries: entries}).Specs(nil))
		if err != nil {
			t.Fatal(err)
		}
		padding := group.bytes - len(raw)
		for i := range entries {
			n := padding / (len(entries) - i)
			entries[i].Spec.Description += strings.Repeat("example field constraints ", n/26+1)[:n]
			padding -= n
		}
		tools.entries = append(tools.entries, entries...)
	}
	var sizes []int
	for _, eager := range []bool{true, false} {
		p := &scriptedProvider{responses: []protocol.ProviderResponse{answerOf("done")}}
		m := testModel(testRef, p)
		m.Context, m.Output = 200000, 4096
		store := envStore("prefix")
		l := Loop{Models: map[config.ModelRef]Model{testRef: m}, Store: store, Tools: tools}
		opts := Options{Session: testRef, MaxSteps: 1, Interactive: true}
		tools.direct = eager
		if _, err := l.Run(t.Context(), store.state.ID, opts); err != nil {
			t.Fatal(err)
		}
		var specs []protocol.ToolSpec
		for _, spec := range p.seen[0].Tools {
			if strings.HasPrefix(spec.Name, "mcp__") || spec.Name == toolSelectMCP {
				specs = append(specs, spec)
			}
		}
		if eager && len(specs) != 108 || !eager && (len(specs) != 1 || specs[0].Name != toolSelectMCP || !strings.Contains(specs[0].Description, "gamma")) {
			t.Fatalf("unexpected offered names: %v", specNames(specs))
		}
		raw, err := json.Marshal(specs)
		if err != nil {
			t.Fatal(err)
		}
		b := replayAll(t, store)[0].ContextBudget
		if b == nil || b.Tools != window.Estimate(p.seen[0].Tools) {
			t.Fatal("tool budget was not measured on the actual request")
		}
		t.Logf("eager=%v: MCP-facing tools=%d JSON=%d bytes local=%d units; total tool units=%d", eager, len(specs), len(raw), window.Estimate(specs), b.Tools)
		sizes = append(sizes, b.Tools)
	}
	if sizes[1]*10 >= sizes[0] {
		t.Fatalf("large unused catalog remained in the request: %v", sizes)
	}
}

func TestMCPDisclosurePolicyPagingAndBudget(t *testing.T) {
	tools := &catalogToolsFake{entries: mcpFixture("office", 18)}
	for _, n := range []int{0, 1, 16, 17} {
		visible, deferred := stepOffer(&catalogToolsFake{entries: tools.entries[:n]}, StepToolsInput{}, nil)
		if len(deferred) != n || slices.ContainsFunc(visible, func(s StepTool) bool { return s.Spec.Name == toolSelectMCP }) != (n > 0) || slices.ContainsFunc(visible, func(s StepTool) bool { return s.Spec.Name == tools.entries[0].Spec.Name }) {
			t.Fatalf("wrong initial exposure at %d", n)
		}
	}
	for _, server := range []string{"__office", "north__office"} {
		offer, _ := stepOffer(&catalogToolsFake{entries: mcpFixture(server, 1)}, StepToolsInput{}, nil)
		if !slices.ContainsFunc(offer, func(s StepTool) bool {
			return s.Spec.Name == toolSelectMCP && strings.HasSuffix(s.Spec.Description, "Servers: "+server)
		}) {
			t.Fatalf("lost server alias %q", server)
		}
	}
	if offer, _ := stepOffer(tools, StepToolsInput{Denylist: []string{toolSelectMCP}}, nil); slices.ContainsFunc(offer, func(s StepTool) bool { return s.Spec.Name == toolSelectMCP || strings.HasPrefix(s.Spec.Name, "mcp__") }) {
		t.Fatal("denying selector disclosed native schemas")
	}
	denied := tools.entries[0].Spec.Name
	specs, catalog := stepOffer(tools, StepToolsInput{Denylist: []string{denied}}, nil)
	if len(catalog) != 17 || containsTool(catalog, denied) || !slices.ContainsFunc(specs, func(s StepTool) bool { return s.Spec.Name == toolSelectMCP }) {
		t.Fatal("invalid filtered catalog")
	}
	allowed := func(name string) bool { return name != catalog[0].Name }
	for _, args := range []map[string]any{{}, {"query": true}, {"query": "  "}, {"query": "office", "offset": -1}, {"query": "office", "offset": 1.5}, {"query": "office", "offset": 17}, {"query": "office", "execute": true}, {"query": denied}, {"query": catalog[0].Name}} {
		if result, names, cost := selectMCP(catalog, nil, args, allowed, 9000); result.OK || len(names) > 0 || cost != 0 {
			t.Fatalf("invalid/denied search selected tools: %v", args)
		}
	}
	var seen []string
	for {
		r, names, _ := selectMCP(catalog, nil, map[string]any{"query": "OFFICE records", "offset": float64(len(seen))}, allowed, 9000)
		var page mcpPage
		if !r.OK || json.Unmarshal([]byte(r.Content), &page) != nil || !slices.Equal(page.Selected, names) || len(names) == 0 || len(names) > 6 {
			t.Fatalf("bad page %q", r.Content)
		}
		seen = append(seen, names...)
		if page.NextOffset == 0 {
			break
		}
		if page.NextOffset != len(seen) || page.NextOffset >= len(catalog) {
			t.Fatal("page cursor made no progress")
		}
	}
	if !slices.Equal(seen, specNames(catalog[1:])) {
		t.Fatalf("missing or unauthorized native tools: %v", seen)
	}
	args := map[string]any{"query": catalog[2].Name}
	res, names, cost := selectMCP(catalog, nil, args, nil, 9000)
	if !res.OK || !slices.Equal(names, []string{catalog[2].Name}) || cost != window.Estimate(catalog[2]) {
		t.Fatal("exact selection lost native schema cost")
	}
	limit := cost + window.Estimate(res.Content)
	for _, delta := range []int{-1, 0} {
		got, _, _ := selectMCP(catalog, nil, args, nil, limit+delta)
		if got.OK != (delta == 0) {
			t.Fatalf("schema and receipt share off by one at %d", delta)
		}
	}
	if swapped, _, growth := selectMCP(catalog, catalog[:1], args, nil, window.Estimate(res.Content)); !swapped.OK || growth != 0 {
		t.Fatal("an equal sized replacement was double charged")
	}
	if same, _, _ := selectMCP(catalog, catalog[:1], args, nil, window.Estimate(res.Content)-1); same.OK {
		t.Fatal("schema credit spent on receipt")
	}
	// A restricted workflow without the selector retains its entire direct grant.
	if got := IncludedStepTools(tools, StepToolsInput{Allowlist: specNames(catalog)}); len(got) != len(catalog) {
		t.Fatalf("explicit native grants changed: %d", len(got))
	}
	if got, _ := stepOffer(tools, StepToolsInput{Denylist: names}, names); slices.ContainsFunc(got, func(t StepTool) bool { return t.Spec.Name == names[0] }) {
		t.Fatal("selection bypassed updated policy")
	}
	tools.entries = tools.entries[:1]
	tools.entries[0].Spec.Description = strings.Repeat("large schema ", 2000)
	if _, catalog := stepOffer(tools, StepToolsInput{}, nil); len(catalog) != 1 {
		t.Fatal("one oversized schema was inlined")
	}
}

func TestMCPWorkflowReachability(t *testing.T) {
	const native = "mcp__helper__lookup"
	s := newState("grant")
	s.seed(t, []byte(`{"id":"verify","actions":{"check":{"terminal":true,"completeWhen":{"fact":"done"},
		"outcomes":[{"when":{"tool":"mcp__helper__lookup","ok":true},"set":{"done":true}}]}}}`), nil)
	wf, err := s.ts.RestoreWorkflow()
	if err != nil {
		t.Fatal(err)
	}
	tools := &changingCatalog{}
	_, offer, err := (StepToolsInput{}).ForAction(tools, wf)
	if err != nil || tools.observations != 1 || !containsTool(offer.deferred, native) ||
		!slices.ContainsFunc(offer.included, func(t StepTool) bool { return t.Spec.Name == toolSelectMCP }) ||
		slices.ContainsFunc(offer.included, func(t StepTool) bool { return t.Spec.Name == native }) {
		t.Fatalf("cold offer %+v, reads=%d err=%v", offer, tools.observations, err)
	}
	// A page selected while permitted cannot survive policy revocation.
	if _, _, err := (StepToolsInput{}).ForAction(tools, wf, native); err == nil || tools.observations != 2 {
		t.Fatalf("revoked page kept the workflow reachable: %v", err)
	}
	for name, grant := range map[string]StepToolsInput{
		"selector": {Denylist: []string{toolSelectMCP}},
		"native":   {Denylist: []string{native}},
		"provider": {DenyMCPProvider: func(id string) bool { return id == "helper" }},
		"empty":    {Allowlist: []string{}},
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := grant.ForAction(&changingCatalog{}, wf, native); err == nil {
				t.Fatal("denied evidence remained reachable")
			}
		})
	}
}

func TestMCPSelectionIsNotWorkflowEvidence(t *testing.T) {
	for _, rule := range []string{`{"ok":true}`, `{"tool":"select_mcp","ok":true}`} {
		s := newState("select")
		s.seed(t, []byte(`{"id":"wf","actions":{"verify":{"terminal":true,"outcomes":[{"when":`+rule+`,"set":{"verified":true}}],"completeWhen":{"fact":"verified"}}}}`), nil)
		p := &scriptedProvider{responses: []protocol.ProviderResponse{
			toolStep(call("choose", toolSelectMCP, `{"query":"helper"}`), call("early", "mcp__helper__op_00", `{}`)), answerOf("done"),
		}}
		tools := &catalogToolsFake{entries: mcpFixture("helper", 1), execFn: func(context.Context, string, map[string]any) (protocol.ToolResult, error) {
			t.Fatal("selection granted a native call in the same batch")
			return protocol.ToolResult{}, nil
		}}
		res, _ := (&Loop{Models: testModels(p), Store: s, Tools: tools}).Run(t.Context(), s.state.ID, Options{Session: testRef, MaxSteps: 2})
		if s.ts.Workflow.Facts["verified"] != nil || res.Status == StatusCompleted {
			t.Fatalf("selector proved workflow outcome %s: %+v", rule, res)
		}
		if strings.Contains(rule, "select_mcp") {
			if res.ExitKind != KindConfig || len(p.seen) != 0 {
				t.Fatalf("selector-only outcome admitted: %+v", res)
			}
		} else if len(p.seen) != 2 || !containsTool(p.seen[1].Tools, "mcp__helper__op_00") || len(blockedRows(s)) == 0 {
			t.Fatalf("selection did not succeed or proposal was not blocked: %+v", res)
		}
	}
}

func TestMCPDisclosureReplacementAndFailover(t *testing.T) {
	tools := &catalogToolsFake{entries: mcpFixture("maps", 2)}
	for i := range tools.entries {
		tools.entries[i].Spec.Description = strings.Repeat("word ", 3000)
	}
	a, b := tools.entries[0].Spec.Name, tools.entries[1].Spec.Name
	store := envStore("replacement")
	var fixed []byte
	primary := &funcProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if n == 1 {
			fixed, _ = json.Marshal(req.Tools)
		} else {
			prefix, err := json.Marshal(req.Tools[:len(req.Tools)-1])
			if err != nil || !slices.Equal(prefix, fixed) || req.CacheToolPrefix != len(req.Tools)-1 {
				t.Fatalf("page change rewrote the fixed schema prefix: %v", specNames(req.Tools))
			}
		}
		switch n {
		case 1:
			return toolStep(call("first", toolSelectMCP, `{"query":"op_00"}`)), nil
		case 2:
			if !containsTool(req.Tools, a) || containsTool(req.Tools, b) {
				t.Fatalf("A not selected: %v", specNames(req.Tools))
			}
			return toolStep(call("replace", toolSelectMCP, `{"query":"op_01"}`)), nil
		default:
			if !containsTool(req.Tools, b) || containsTool(req.Tools, a) {
				t.Fatalf("B could not replace A: %v", specNames(req.Tools))
			}
			return protocol.ProviderResponse{}, &protocol.ProviderError{Class: protocol.ClassAvailability, Err: fmt.Errorf("offline")}
		}
	}}
	const fallback config.ModelRef = "test/large"
	other := &scriptedProvider{responses: []protocol.ProviderResponse{answerOf("fallback")}}
	small, large := testModel(testRef, primary), testModel(fallback, other)
	small.Context, small.Output, large.Context, large.Output = 15000, 1500, 64000, 4096
	l := Loop{Store: store, Tools: tools, Models: map[config.ModelRef]Model{testRef: small, fallback: large}}
	res, err := l.Run(t.Context(), store.state.ID, Options{Session: testRef, MaxSteps: 3, Failover: []config.ModelRef{fallback}})
	if err != nil || res.Final != "fallback" || len(other.seen) != 1 || primary.n != 3 {
		t.Fatalf("failover: %s primary=%d err=%v", res.Status, primary.n, err)
	}
	last := other.seen[0].Tools
	if !containsTool(last, b) || containsTool(last, a) || replayAll(t, store)[2].ContextBudget.Tools != window.Estimate(last) {
		t.Fatal("fallback lost selected schema or charged the old page")
	}
}

func TestMCPDisclosureSmallWindowReplacement(t *testing.T) {
	tools := &catalogToolsFake{entries: mcpFixture("maps", 45)}
	store := envStore("map")
	store.messages = append(store.messages, protocol.Message{Role: "assistant", Content: "previous answer"}, protocol.Message{Role: "user", Origin: protocol.OriginTurn, Content: "continue"})
	store.thoughts = map[int64]string{1: "display-only:never-route"}
	p := &scriptedProvider{responses: []protocol.ProviderResponse{
		toolStep(call("first", toolSelectMCP, `{"query":"op_03"}`)),
		toolStep(call("miss", toolSelectMCP, `{"query":"no_such_tool"}`)),
		toolStep(call("replace", toolSelectMCP, `{"query":"op_43"}`)),
		answerOf("done"),
	}}
	m := testModel(testRef, p)
	m.Context, m.Output = 8000, 1024
	l := Loop{Store: store, Tools: tools, Models: map[config.ModelRef]Model{testRef: m}}
	res, err := l.Run(t.Context(), store.state.ID, Options{Session: testRef, MaxSteps: 4, Interactive: true})
	if err != nil || res.Final != "done" || len(p.seen) != 4 {
		t.Fatalf("small model dispatch: %s %v", res.Status, err)
	}
	steps := replayAll(t, store)
	for i, req := range p.seen {
		if !containsTool(req.Tools, toolSelectMCP) || containsTool(req.Tools, tools.entries[3].Spec.Name) != (i == 1 || i == 2) || containsTool(req.Tools, tools.entries[43].Spec.Name) != (i == 3) {
			t.Fatalf("wrong page on step %d: %v", i, specNames(req.Tools))
		}
		if b := steps[i].ContextBudget; b == nil || b.ContextLimit != 8000 || b.Tools != window.Estimate(req.Tools) || b.History+b.System+b.State+b.Tools > b.UsableLimit {
			t.Fatalf("invalid small-window budget: %+v", b)
		}
		if strings.Contains(fmt.Sprint(req.Messages, steps[i]), "display-only:never-route") {
			t.Fatal("display thought entered the request or replay")
		}
	}
}

type disclosureSnapshots struct {
	fakeFiles
	cuts int
}

func (s *disclosureSnapshots) SnapshotWorkspace(context.Context) repository.WorkspaceSnapshot {
	s.cuts++
	return repository.WorkspaceSnapshot{OK: true, Complete: true, Head: "unmodified"}
}

func TestMCPDisclosureNativeImagesTierAndEcho(t *testing.T) {
	tools := &catalogToolsFake{entries: mcpFixture("canvas", 20)}
	tools.entries[1].Spec.Permission = "exec"
	read, exec, unselected := tools.entries[0].Spec.Name, tools.entries[1].Spec.Name, tools.entries[15].Spec.Name
	store := envStore("canvas")
	img := imageInput().Images[0]
	var calls []string
	snap := &disclosureSnapshots{}
	tools.execFn = func(ctx context.Context, name string, args map[string]any) (protocol.ToolResult, error) {
		calls = append(calls, name)
		x := store.executions[len(store.executions)-1]
		if x.admission.ToolName != name || x.post != nil || x.admission.ToolCallID != protocol.ToolCallID(ctx) {
			t.Fatal("native call ran without its own live admission")
		}
		if name == read {
			return protocol.ToolResult{OK: true, Content: "PNG", Images: []protocol.Image{img}}, nil
		}
		if name != exec || snap.cuts != 1 {
			t.Fatalf("missing workspace pre-state for %s", name)
		}
		// Discovery order can change independently of the selected page.
		slices.Reverse(tools.entries)
		return protocol.ToolResult{OK: true, Content: "updated"}, nil
	}
	selectCall := toolStep(call("pick", toolSelectMCP, `{"query":"canvas"}`), call("early", read, `{}`), call("second", toolSelectMCP, `{"query":"op_15"}`))
	selectCall.Echo = protocol.NewEcho("opaque", []byte("before"), 8).BoundToPrefix()
	use := toolStep(call("pixels", read, `{}`), call("run", exec, `{}`))
	use.Echo = protocol.NewEcho("opaque", []byte("after"), 8).BoundToPrefix()
	p := &scriptedProvider{responses: []protocol.ProviderResponse{selectCall, use, answerOf("done")}}
	m := imageModel(testRef, p)
	m.Context, m.Output = 32000, 2048
	l := Loop{Store: store, Tools: tools, Snapshots: snap, Models: map[config.ModelRef]Model{testRef: m}}
	result, err := l.Run(t.Context(), store.state.ID, Options{Session: testRef, RunID: "run", MaxSteps: 3})
	if err != nil || result.Final != "done" || len(p.seen) != 3 || !slices.Equal(calls, []string{read, exec}) || len(store.executions) != 2 || snap.cuts != 2 {
		t.Fatalf("calls=%v cuts=%d result=%s err=%v", calls, snap.cuts, result.Status, err)
	}
	if store.executions[0].admission.PreRef != "" || store.executions[0].admission.PreUnavailable || store.executions[1].admission.PreRef == "" || store.executions[1].post.PostRef == "" {
		t.Fatal("wrong execution tier")
	}
	steps := replayAll(t, store)
	if !steps[0].ToolCalls[0].OK || !steps[0].ToolCalls[1].Denied || steps[0].ToolCalls[2].OK {
		t.Fatal("selection applied retroactively or twice")
	}
	var selectedJSON []byte
	for i, req := range p.seen {
		if containsTool(req.Tools, read) != (i > 0) || containsTool(req.Tools, exec) != (i > 0) || containsTool(req.Tools, unselected) {
			t.Fatal("unexpected MCP working set")
		}
		if i > 0 {
			raw, err := json.Marshal(req.Tools)
			if err != nil || selectedJSON != nil && !slices.Equal(raw, selectedJSON) {
				t.Fatalf("unchanged MCP page changed serialized tools: %v", err)
			}
			selectedJSON = raw
		}
		b := steps[i].ContextBudget
		if b == nil || b.Tools != window.Estimate(req.Tools) || b.UsableLimit != b.ContextLimit-b.OutputReserve-b.EffectiveMargin || b.System+b.State+b.Tools+b.History > b.UsableLimit || steps[i].Projection.ToolsDigest != toolSpecsDigest(req.Tools) {
			t.Fatalf("step %d: schema charge/digest mismatch", i)
		}
		for _, e := range req.Echo {
			if string(e.Data()) == "before" {
				t.Fatal("replayed a signature bound to a different tool set")
			}
		}
	}
	last := p.seen[2]
	if !slices.ContainsFunc(last.Echo, func(e protocol.Echo) bool { return string(e.Data()) == "after" }) {
		t.Fatal("unchanged selection invalidated the warm prefix")
	}
	idx := slices.IndexFunc(last.Messages, func(m protocol.Message) bool { return m.ToolCallID == "pixels" })
	if idx < 0 || !slices.Equal(last.Messages[idx].Images, []protocol.Image{img}) || protocol.ValidateMessageImages(last.Messages, idx) != nil || hasImages(store.messages) {
		t.Fatal("invalid live MCP pairing or durable pixels")
	}
}
