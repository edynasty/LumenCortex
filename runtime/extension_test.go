package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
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

// Delay every tool request until StartHostRun has returned and its preparation
// context and the transport have both been cancelled.
type admittedToolProvider struct {
	notebookProvider
	admitted <-chan struct{}
}

func (p *admittedToolProvider) Complete(ctx context.Context, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	select {
	case <-ctx.Done():
		return protocol.ProviderResponse{}, ctx.Err()
	case <-p.admitted:
		return p.notebookProvider.Complete(ctx, req)
	}
}

func hostToolRequests(t *testing.T, e *Engine, id string, responses ...protocol.ProviderResponse) (HostRunAdmission, []protocol.ProviderRequest) {
	t.Helper()
	sup, err := NewRunSupervisor(e)
	if err != nil {
		t.Fatal(err)
	}
	defer sup.Close()
	admitted := make(chan struct{})
	provider := &admittedToolProvider{notebookProvider: notebookProvider{responses: responses}, admitted: admitted}
	opts := AgentOptions{ModelRef: bind(e, provider), Policy: toolset.PolicyFull, MaxSteps: len(responses) + 2, MaxToolCallsPerStep: 8}
	settled := make(chan HostRunSettlement, 1)
	transport, cancel := context.WithCancel(t.Context())
	run, err := sup.StartHostRun(transport, id, opts, nil, nil, func(s HostRunSettlement) { settled <- s })
	cancel()
	close(admitted)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case s := <-settled:
		if s.Status != "completed" || len(provider.requests) != len(responses)+1 {
			t.Fatalf("host settlement: %+v, requests=%d", s, len(provider.requests))
		}
	case <-time.After(10 * time.Second):
		t.Fatal("host run did not settle")
	}
	return run, provider.requests
}

func TestHostRunExtensionAndInboxOutlivePreparation(t *testing.T) {
	e, id := notebookEngine(t)
	run, requests := hostToolRequests(t, e, id, describeNotebooks(),
		toolCalls(tc("write", "use_extension", `{"action":"call","extension":"notebook","method":"notebook_update","params":{"op":"create","notebook":"plan","content":"owner"}}`),
			tc("list", "use_extension", `{"action":"call","extension":"notebook","method":"notebook_list"}`),
			tc("inbox", "worker_inbox", `{}`)),
		toolCalls(tc("schema", "use_extension", `{"action":"call","extension":"notebook","method":"notebook_update"}`),
			tc("semantic", "use_extension", `{"action":"call","extension":"notebook","method":"notebook_update","params":{"op":"replace","notebook":"plan","content":"bad"}}`),
			tc("extend", "job_extend", `{"job_id":"missing","seconds":-1}`),
			tc("missing", "job_extend", `{"job_id":"missing"}`)))
	last := requests[len(requests)-1]
	for call, want := range map[string]string{"describe": "notebook_update", "list": `"title":"plan"`, "inbox": `"cursor":0`, "schema": "required", "semantic": "expected_version", "extend": "seconds", "missing": "renewable lease"} {
		if got := lastToolResult(last, call); !json.Valid([]byte(got)) || !strings.Contains(got, want) {
			t.Errorf("%s: expected %q in %q", call, want, got)
		}
	}
	if doc, err := e.Notebook(t.Context(), id, "plan"); err != nil || doc.Body != "owner" || doc.UpdatedBy != "agent:"+run.RunID || doc.Version != 1 {
		t.Fatalf("host notebook attribution: %+v, %v", doc, err)
	}
	rows, err := e.store.ListAnsweredExecutions(t.Context(), id, 0)
	if err != nil || len(rows) != 5 {
		t.Fatalf("execution records: %+v, %v", rows, err)
	}
	for i, call := range []string{"write", "schema", "semantic", "extend", "missing"} {
		name, outcome := "notebook_update", session.OutcomeFailed
		if i == 0 {
			outcome = session.OutcomeComplete
		} else if i >= 3 {
			name = "job_extend"
		}
		if row := rows[i]; row.ToolCallID != call || row.ToolName != name || row.Outcome != outcome {
			t.Errorf("execution %s: %+v", call, row)
		}
	}
}

func TestPreviewAndCancelledRunCannotActivateNotebook(t *testing.T) {
	e, id := notebookEngine(t)
	cfg, err := config.Load(e.workspace)
	if err != nil {
		t.Fatal(err)
	}
	describe := map[string]any{"action": "describe", "extension": "notebook"}
	preview := extensionSet(t, e, cfg, id, "", toolset.PolicyReadOnly, false)
	if r, err := preview.Execute(t.Context(), toolset.ToolUseExtension, describe, nil); err != nil || !r.Denied {
		t.Fatalf("preview activated a notebook: %+v, %v", r, err)
	}
	owner, cancel := context.WithCancel(t.Context())
	cancel()
	set, err := e.assembleTools(t.Context(), toolPlan{cfg: cfg, workspace: e.workspace, sessionID: id, runID: "expired", policy: toolset.PolicyReadOnly, life: owner})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := set.Execute(t.Context(), toolset.ToolUseExtension, describe, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("owner cancellation lost: %v", err)
	}
	if _, active := e.notebookActive.Load(id); active {
		t.Fatal("preview or cancelled run activated notebook")
	}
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
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openEngineAt(t, e.workspace)
	resumed := extensionSet(t, reopened, cfg, id, "resumed", toolset.PolicyReadOnly, false)
	list := map[string]any{"action": "call", "extension": "notebook", "method": "notebook_list"}
	r, err := resumed.Execute(ctx, toolset.ToolUseExtension, list, nil)
	var refusal struct{ Error string }
	if err != nil || !r.Denied || json.Unmarshal([]byte(r.Content), &refusal) != nil || !strings.Contains(refusal.Error, `use_extension({"action":"describe","extension":"notebook"})`) {
		t.Fatalf("restart must require fresh discovery and show how to recover: %+v, %v", r, err)
	}
	if r, err := resumed.Execute(ctx, toolset.ToolUseExtension, describe, nil); err != nil || !r.OK {
		t.Fatalf("restart discovery: %+v, %v", r, err)
	}
	if r, err := resumed.Execute(ctx, toolset.ToolUseExtension, list, nil); err != nil || !r.OK || !strings.Contains(r.Content, `"title":"plan"`) {
		t.Fatalf("restart lost the notebook: %+v, %v", r, err)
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
	if r, err := set.Execute(ctx, toolset.ToolUseExtension, forged, nil); err != nil || r.OK || !r.Denied || !strings.Contains(r.Content, "allow_attach") {
		t.Fatalf("forged debugger grant escaped schema validation: %+v, %v", r, err)
	}
	forged["params"] = map[string]any{"adapter_id": "local", "program": strings.Repeat("x", 64<<10)}
	if r, err := set.Execute(ctx, toolset.ToolUseExtension, forged, nil); err != nil || r.OK || !r.Denied || !strings.Contains(r.Content, "too large") {
		t.Fatalf("oversized debugger arguments were not refused: %+v, %v", r, err)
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
