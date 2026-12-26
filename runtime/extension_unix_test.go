//go:build unix

package runtime

import (
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/internal/debugger/dapfake"
	"github.com/edynasty/LumenCortex/internal/toolset"
)

func TestAutoDebuggerNextRunLaunchAndHostRevoke(t *testing.T) {
	ctx := t.Context()
	e, id, root := fakeDebugEngine(t, dapfake.Config{})
	if err := e.ReleaseDebugGrant(ctx, id); err != nil {
		t.Fatal(err)
	}
	cfg := autoDebugConfig(t, e.workspace)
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
