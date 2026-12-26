package runtime

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/protocol"
)

func extensionSet(t *testing.T, e *Engine, cfg *config.Config, id, run, policy string, trusted bool) *toolset.Set {
	t.Helper()
	set, err := e.assembleTools(t.Context(), toolPlan{cfg: cfg, workspace: e.workspace, sessionID: id, runID: run, policy: policy, trusted: trusted})
	if err != nil {
		t.Fatal(err)
	}
	return set
}

func TestAutoNotebookSessionActivationAndRunAttribution(t *testing.T) {
	e, id := notebookEngine(t)
	cfg, err := config.Load(e.workspace)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	first := extensionSet(t, e, cfg, id, "first", toolset.PolicyReadOnly, false)
	describe := map[string]any{"action": "describe", "extension": "notebook"}
	if r, err := first.Execute(ctx, toolset.ToolUseExtension, describe, nil); err != nil || !r.OK {
		t.Fatalf("activate: %+v, %v", r, err)
	}
	write := map[string]any{"action": "call", "extension": "notebook", "method": "notebook_update", "params": map[string]any{"notebook": "plan", "op": "create", "content": "own note"}}
	second := extensionSet(t, e, cfg, id, "second", toolset.PolicyReadOnly, false)
	if r, err := second.Execute(ctx, toolset.ToolUseExtension, write, nil); err != nil || !r.OK {
		t.Fatalf("next run: %+v, %v", r, err)
	}
	if doc, err := e.Notebook(ctx, id, "plan"); err != nil || doc.Body != "own note" || doc.UpdatedBy != "agent:second" {
		t.Fatalf("write not attributed to the active run: %+v, %v", doc, err)
	}
	other := newTestSession(t, e, "separate session").ID
	unrelated := extensionSet(t, e, cfg, other, "third", toolset.PolicyFull, true)
	if r, err := unrelated.Execute(ctx, toolset.ToolUseExtension, write, nil); err != nil || !r.Denied || !strings.Contains(r.Content, "describe") {
		t.Fatalf("other session inherited activation: %+v, %v", r, err)
	}
}

func TestNotebookIndexHonorsGatewayAndMethodRestrictions(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts AgentOptions
	}{
		{"gateway denied", AgentOptions{ToolDenylist: []string{toolset.ToolUseExtension}}},
		{"method denied", AgentOptions{ToolDenylist: []string{"notebook_list"}}},
		{"gateway only", AgentOptions{ToolAllowlist: []string{toolset.ToolUseExtension}}},
		{"workflow", AgentOptions{Workflow: json.RawMessage(finishableWorkflow)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, id := notebookEngine(t)
			if _, err := e.CreateNotebook(t.Context(), id, "private-index-title", "## hidden heading"); err != nil {
				t.Fatal(err)
			}
			p := &notebookProvider{responses: []protocol.ProviderResponse{finalResponse("done")}}
			tc.opts.Policy, tc.opts.MaxSteps = toolset.PolicyReadOnly, 2
			if _, err := e.runAgentWith(t.Context(), id, p, tc.opts); err != nil {
				t.Fatal(err)
			}
			messages := p.messages()
			if len(messages) == 0 {
				t.Fatal("provider received no request")
			}
			for _, m := range messages {
				if strings.Contains(m.Content, "private-index-title") || strings.Contains(m.Content, "hidden heading") {
					t.Fatalf("withheld notebook leaked into model input: %s", m.Content)
				}
			}
		})
	}
}

func autoDebugConfig(t *testing.T, root string) *config.Config {
	t.Helper()
	useGlobalConfig(t, modelConfig(`"trustedWorkspaces":[`+quoteJSON(root)+`],"features":{"dap":"auto"},"dap":{"discover":false,"allowAttach":false,"allowEvaluate":true}`))
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestAutoDebuggerAdmissionAndRevocation(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := autoDebugConfig(t, root)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	e, err := Open(Options{Workspace: root, Debug: &DebugOptions{Adapters: []DebugAdapter{{ID: "local", Command: exe}}}})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	ctx := t.Context()
	id := newTestSession(t, e, "auto debug").ID
	for _, tc := range []struct {
		policy  string
		trusted bool
	}{{toolset.PolicyReadOnly, true}, {toolset.PolicyWorkspace, true}, {toolset.PolicyFull, false}} {
		set := extensionSet(t, e, cfg, id, "restricted", tc.policy, tc.trusted)
		if _, ok := set.ExtensionSpec("debug_start"); ok {
			t.Fatalf("debugger exposed to %+v", tc)
		}
	}
	eff := cfg.Effective()
	always := eff
	always.Features.DAP = "always"
	always.DAP.AllowAttach = true
	if err := e.ApplyDebugBinding(ctx, id, &always, nil); err != nil {
		t.Fatal(err)
	}
	if g, err := e.DebugGrant(ctx, id); err != nil || !g.Enabled || !g.AllowAttach {
		t.Fatalf("always grant missing: %+v, %v", g, err)
	}
	if err := e.ApplyDebugBinding(ctx, id, &eff, nil); err != nil {
		t.Fatal(err)
	}
	set := extensionSet(t, e, cfg, id, "run", toolset.PolicyFull, true)
	before, err := json.Marshal(set.Specs(nil))
	if err != nil || bytes.Contains(before, []byte("debug_start")) || bytes.Count(before, []byte(`"name":"use_extension"`)) != 1 {
		t.Fatalf("unexpected top-level surface: %s, %v", before, err)
	}
	if g, err := e.DebugGrant(ctx, id); err != nil || g.Enabled {
		t.Fatalf("assembly granted debug authority: %+v, %v", g, err)
	}
	describe := map[string]any{"action": "describe", "extension": "debugger"}
	if r, err := set.Execute(ctx, toolset.ToolUseExtension, describe, nil); err != nil || !r.OK || !strings.Contains(r.Content, `"name":"debug_start"`) || !strings.Contains(r.Content, `"adapters":["local"]`) || strings.Contains(r.Content, exe) {
		t.Fatalf("debug methods and sanitized adapters: %+v, %v", r, err)
	}
	after, _ := json.Marshal(set.Specs(nil))
	if !bytes.Equal(before, after) {
		t.Fatal("debugger activation changed the prefix")
	}
	if g, err := e.DebugGrant(ctx, id); err != nil || !g.Enabled || g.AllowAttach || !g.AllowEvaluate {
		t.Fatalf("activation does not match host policy: %+v, %v", g, err)
	}
	forged := map[string]any{"action": "call", "extension": "debugger", "method": "debug_start", "params": map[string]any{"adapter_id": "local", "program": "fixture", "allow_attach": true}}
	if _, err := set.Execute(ctx, toolset.ToolUseExtension, forged, nil); err == nil || !strings.Contains(err.Error(), "allow_attach") {
		t.Fatalf("forged debugger grant escaped schema validation: %v", err)
	}
	manual := DebugGrant{Enabled: true}
	if err := e.SetDebugGrant(ctx, id, manual); err != nil {
		t.Fatal(err)
	}
	for _, binding := range []*config.Effective{&always, &eff, nil} {
		if err := e.ApplyDebugBinding(ctx, id, binding, nil); err != nil {
			t.Fatal(err)
		}
		if g, err := e.DebugGrant(ctx, id); err != nil || g != manual {
			t.Fatalf("binding replaced host authority: %+v, %v", g, err)
		}
	}
	if r, err := set.Execute(ctx, toolset.ToolUseExtension, describe, nil); err != nil || !r.OK {
		t.Fatalf("describe with manual grant: %+v, %v", r, err)
	}
	if g, err := e.DebugGrant(ctx, id); err != nil || g != manual {
		t.Fatalf("describe widened a manual grant: %+v, %v", g, err)
	}
	if err := e.SetDebugGrant(ctx, id, DebugGrant{}); err != nil {
		t.Fatal(err)
	}
	on := true
	if err := e.ApplyDebugBinding(ctx, id, &always, &on); err != nil {
		t.Fatal(err)
	}
	if r, err := set.Execute(ctx, toolset.ToolUseExtension, describe, nil); err != nil || !r.Denied {
		t.Fatalf("stale describe undid revocation: %+v, %v", r, err)
	}
	next := extensionSet(t, e, cfg, id, "next", toolset.PolicyFull, true)
	if slices.Contains(next.ExtensionMethods(), "debug_start") || !slices.Contains(next.ExtensionMethods(), "notebook_read") {
		t.Fatalf("revocation lost or affected notebooks: %v", next.ExtensionMethods())
	}
}

func TestAutoDebuggerRequiresAvailableAdapter(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := autoDebugConfig(t, root)
	e, err := Open(Options{Workspace: root, Debug: ConfiguredDebug(cfg.Effective())})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	id := newTestSession(t, e, "no adapters").ID
	set := extensionSet(t, e, cfg, id, "run", toolset.PolicyFull, true)
	if _, ok := set.ExtensionSpec("debug_start"); ok {
		t.Fatal("auto debugger offered with no available adapter")
	}
}
