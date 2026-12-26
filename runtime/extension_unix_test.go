//go:build unix

package runtime

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/debugger/dapfake"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestHostRunDebuggerOutlivesPreparation(t *testing.T) {
	for _, mode := range []string{"on-demand", "auto"} {
		t.Run(mode, func(t *testing.T) {
			e, id, root := fakeDebugEngine(t, dapfake.Config{})
			useGlobalConfig(t, strings.Replace(boundCatalog("test/b0"), `{`, `{"trustedWorkspaces":[`+quoteJSON(e.workspace)+`],"features":{"dap":"`+mode+`"},`, 1))
			params := `{"adapter_id":"fake","program":` + quoteJSON(filepath.Join(root, "fixture.c")) + `}`
			responses := []protocol.ProviderResponse{toolCallResponse("launch", "debug_start", params)}
			if mode == "auto" {
				if err := e.ReleaseDebugGrant(t.Context(), id); err != nil {
					t.Fatal(err)
				}
				responses = []protocol.ProviderResponse{
					toolCallResponse("describe", "use_extension", `{"action":"describe","extension":"debugger"}`),
					toolCallResponse("launch", "use_extension", `{"action":"call","extension":"debugger","method":"debug_start","params":`+params+`}`),
				}
			}
			run, requests := hostToolRequests(t, e, id, responses...)
			result := lastToolResult(requests[len(requests)-1], "launch")
			var snap DebugSnapshot
			if err := json.Unmarshal([]byte(result), &snap); err != nil || snap.ID == "" || snap.RunID != run.RunID || snap.Owner != "agent" {
				t.Fatalf("launch was not owned by admitted run %s: %s (%v)", run.RunID, result, err)
			}
		})
	}
}

func TestAutoDebuggerNextRunLaunchAndHostRevoke(t *testing.T) {
	ctx := t.Context()
	e, id, root := fakeDebugEngine(t, dapfake.Config{})
	if err := e.ReleaseDebugGrant(ctx, id); err != nil {
		t.Fatal(err)
	}
	cfg := autoDebugConfig(t, e.workspace)
	eff := cfg.Effective()
	always := eff
	always.Features.DAP = "always"
	if err := e.ApplyDebugBinding(ctx, id, &always, nil); err != nil {
		t.Fatal(err)
	}
	if err := e.ApplyDebugBinding(ctx, id, &eff, nil); err != nil {
		t.Fatal(err)
	}
	first := extensionSet(t, e, cfg, id, "initial", toolset.PolicyFull, true)
	call := map[string]any{"extension": "debugger", "action": "call", "method": "debug_start", "params": map[string]any{
		"adapter_id": "fake", "program": filepath.Join(root, "fixture.c"),
	}}
	if r, err := first.Execute(ctx, toolset.ToolUseExtension, call, nil); err != nil || !r.Denied {
		t.Fatalf("launched without activation: %+v, %v", r, err)
	}
	if r, err := first.Execute(ctx, toolset.ToolUseExtension, map[string]any{"action": "describe", "extension": "debugger"}, nil); err != nil || !r.OK {
		t.Fatalf("activate debugger: %+v, %v", r, err)
	}
	next := extensionSet(t, e, cfg, id, "next", toolset.PolicyFull, true)
	if r, err := next.Execute(ctx, toolset.ToolUseExtension, call, nil); err != nil || !r.OK {
		t.Fatalf("launch through the activated gateway: %+v, %v", r, err)
	}
	if live := e.dapManager.List(id); len(live) != 1 || live[0].RunID != "next" || live[0].Owner != "agent" {
		t.Fatalf("debugger not owned by the calling run: %+v", live)
	}
	if err := e.ApplyDebugBinding(ctx, id, &eff, nil); err != nil {
		t.Fatal(err)
	}
	if live := e.dapManager.List(id); len(live) != 1 || live[0].RunID != "next" {
		t.Fatalf("binding interrupted an authorized auto session: %+v", live)
	}
	if err := e.SetDebugGrant(ctx, id, DebugGrant{}); err != nil {
		t.Fatal(err)
	}
	if live := e.dapManager.List(id); len(live) != 0 {
		t.Fatalf("revocation left running adapters: %+v", live)
	}
	if r, err := next.Execute(ctx, toolset.ToolUseExtension, call, nil); err != nil || !r.Denied {
		t.Fatalf("stale gateway launched a process after revocation: %+v, %v", r, err)
	}
}

func TestAutoDebuggerBindingDowngradeClosesAdapter(t *testing.T) {
	ctx := t.Context()
	e, id, root := fakeDebugEngine(t, dapfake.Config{})
	if err := e.ReleaseDebugGrant(ctx, id); err != nil {
		t.Fatal(err)
	}
	cfg := autoDebugConfig(t, e.workspace)
	set := extensionSet(t, e, cfg, id, "initial", toolset.PolicyFull, true)
	if r, err := set.Execute(ctx, toolset.ToolUseExtension, map[string]any{"action": "describe", "extension": "debugger"}, nil); err != nil || !r.OK {
		t.Fatalf("activate debugger: %+v, %v", r, err)
	}
	call := map[string]any{"extension": "debugger", "action": "call", "method": "debug_start", "params": map[string]any{
		"adapter_id": "fake", "program": filepath.Join(root, "fixture.c"),
	}}
	if r, err := set.Execute(ctx, toolset.ToolUseExtension, call, nil); err != nil || !r.OK {
		t.Fatalf("launch: %+v, %v", r, err)
	}
	eff := cfg.Effective()
	eff.DAP.AllowEvaluate = new(bool)
	if err := e.ApplyDebugBinding(ctx, id, &eff, nil); err != nil {
		t.Fatal(err)
	}
	if live := e.dapManager.List(id); len(live) != 0 {
		t.Fatalf("downgrade left running adapters: %+v", live)
	}
	if g, exists, err := e.LookupDebugGrant(ctx, id); err != nil || exists {
		t.Fatalf("downgrade must require a new describe, not veto it: %+v, %v", g, err)
	}
}
