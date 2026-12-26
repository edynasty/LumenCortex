package runtime

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/lsp"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/shell"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestToolFeaturesPruneSupervisedRunAndReports(t *testing.T) {
	ctx := t.Context()
	workspace := lspWorkspace(t)
	useGlobalConfig(t, strings.ReplaceAll(lspConfig("go", `"trustedWorkspaces":[`+quoteJSON(workspace)+`]`,
		`"features":{"lsp":false,"subagents":false,"notebooks":false,"workUnits":false}`), `"context": 8000`, `"context": 64000`))
	e := openEngineAt(t, workspace)
	supervisor, err := NewRunSupervisor(e)
	if err != nil {
		t.Fatal(err)
	}
	defer supervisor.Close()
	id := newTestSession(t, e, "explain this project").ID
	if _, err := e.CreateNotebook(ctx, id, "withheld-notebook-title", "# Persistent body\n"); err != nil {
		t.Fatal(err)
	}
	p := &recordingProvider{final: "answered"}
	bindRef(e, "a", p)
	if _, err := supervisor.Start(ctx, id, AgentOptions{Policy: "full", Interactive: true, Delegation: "isolated", MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}
	waitUntilIdle(t, supervisor, id, 5*time.Second)
	if len(p.requests) != 1 {
		t.Fatalf("requests = %d", len(p.requests))
	}
	sent := p.requests[0]
	for _, m := range sent.Messages {
		if strings.Contains(m.Content, "withheld-notebook-title") {
			t.Fatal("the disabled notebook index reached the provider")
		}
	}
	check := func(source, name string) {
		t.Helper()
		if strings.HasPrefix(name, "lsp_") || strings.HasPrefix(name, "notebook_") || strings.HasPrefix(name, "work_unit_") ||
			strings.Contains(name, "subagent") || name == "start_task" {
			t.Errorf("%s offered disabled %s", source, name)
		}
	}
	for _, spec := range sent.Tools {
		check("provider", spec.Name)
	}
	for _, name := range []string{"read_file", "note_write", "reference_suggest", "bash"} {
		if !slices.ContainsFunc(sent.Tools, func(s protocol.ToolSpec) bool { return s.Name == name }) {
			t.Errorf("unrelated tool %s missing", name)
		}
	}
	report, err := e.EffectivePrompt(ctx, EffectivePromptRequest{SessionID: id, Policy: "full", Interactive: true, Delegation: "isolated", Subagents: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range report.Tools {
		if tool.Included {
			check("prompt", tool.Name)
		}
	}
	query := CapabilityQuery{SessionID: id}
	caps, err := e.Capabilities(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range caps {
		check("capabilities", c.ToolID)
	}
	cost, err := e.ToolSchemaCost(ctx, query)
	if err != nil || cost.LSPTools != 0 || cost.LSPBytes != 0 || cost.BuiltinBytes != specBytes(sent.Tools) || cost.BuiltinTools != len(sent.Tools) {
		t.Fatalf("schema cost %+v, sent %d tools / %d bytes, error %v", cost, len(sent.Tools), specBytes(sent.Tools), err)
	}
	// A previous child's durable delivery path must survive withdrawal of spawn authority.
	child := newTestSession(t, e, "previous research")
	if err := e.store.AddRelation(ctx, session.Relation{ParentSessionID: id, ChildSessionID: child.ID, Kind: "subagent", Metadata: json.RawMessage(`{}`)}); err != nil {
		t.Fatal(err)
	}
	withChild, err := e.EffectivePrompt(ctx, EffectivePromptRequest{SessionID: id, Subagents: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"task_inspect", "worker_inbox"} {
		if !slices.ContainsFunc(withChild.Tools, func(tool PromptTool) bool { return tool.Included && tool.Name == name }) {
			t.Errorf("previous child lost %s", name)
		}
	}
	if servers, err := e.LSPStatus(ctx, id); err != nil || len(servers) != 0 {
		t.Fatalf("disabled LSP status: %+v, %v", servers, err)
	}
	if _, err := e.LSPHover(ctx, id, "main.go", 1, 1); !errors.Is(err, lsp.ErrUnavailable) {
		t.Fatalf("disabled LSP hover: %v", err)
	}
	if _, err := e.LSPStart(ctx, id, LSPConfig{Command: "unused", LanguageID: "go"}); !errors.Is(err, lsp.ErrUnavailable) {
		t.Fatalf("disabled LSP start: %v", err)
	}
	e.lspMu.Lock()
	defer e.lspMu.Unlock()
	if len(e.lspManagers) != 0 {
		t.Fatal("disabled LSP still opened a workspace catalog")
	}
}

func TestToolFeaturesKeepHostWorkUnitObligations(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts AgentOptions
	}{
		{"units", AgentOptions{Interactive: true, WorkUnits: json.RawMessage(`{"workUnits":[{"id":"u","goal":"check storage"}]}`)}},
		{"workflow", AgentOptions{Workflow: json.RawMessage(`{"id":"wf","facts":{"ready":true},"actions":{"work":{"terminal":true,"completeWhen":{"fact":"ready","equals":true},"allowedTools":["work_unit_list","work_unit_create","work_unit_update"]}}}`)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			useGlobalConfig(t, modelConfig(`"features":{"workUnits":false}`))
			e := openEngineAt(t, t.TempDir())
			id := newTestSession(t, e, "host work").ID
			p := &recordingProvider{final: "answered"}
			tc.opts.ModelRef = bindRef(e, "c", p)
			tc.opts.MaxSteps = 2
			if result, err := e.RunAgent(ctx, id, tc.opts); err != nil || result.Status != "completed" || len(p.requests) != 1 {
				t.Fatalf("run: %s, calls=%d, err=%v", result.Status, len(p.requests), err)
			}
			for _, name := range []string{"work_unit_list", "work_unit_update", "work_unit_create"} {
				if !slices.ContainsFunc(p.requests[0].Tools, func(s protocol.ToolSpec) bool { return s.Name == name }) {
					t.Errorf("host contract missing %s", name)
				}
			}
			if tc.opts.WorkUnits == nil {
				return
			}
			if result, err := e.RunAgent(ctx, id, AgentOptions{Interactive: true, Input: "continue", MaxSteps: 2}); err != nil || result.Status != "completed" || len(p.requests) != 2 {
				t.Fatalf("continue: %s, calls=%d, err=%v", result.Status, len(p.requests), err)
			}
			if !slices.ContainsFunc(p.requests[1].Tools, func(s protocol.ToolSpec) bool { return s.Name == "work_unit_update" }) {
				t.Fatal("a subsequent turn cannot update its unfinished host unit")
			}
			state, err := e.TaskState(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if open := state.State.Units().Incomplete(); len(open) != 1 || open[0].ID != "u" {
				t.Fatalf("lost unfinished host unit: %+v", open)
			}
			report, err := e.EffectivePrompt(ctx, EffectivePromptRequest{SessionID: id, Interactive: true})
			if err != nil || !slices.ContainsFunc(report.Tools, func(s PromptTool) bool { return s.Included && s.Name == "work_unit_update" }) {
				t.Fatalf("host unit missing in prompt: %v", err)
			}
			caps, err := e.Capabilities(ctx, CapabilityQuery{SessionID: id})
			if err != nil || !slices.ContainsFunc(caps, func(c Capability) bool { return c.Enabled && c.ToolID == "work_unit_update" }) {
				t.Fatalf("host unit missing in capabilities: %v", err)
			}
		})
	}
}

func TestToolFeaturesDisableBashPipeProbe(t *testing.T) {
	if shell.Bash().Name != "bash" {
		t.Skip("bash unavailable")
	}
	t.Setenv("BASH_ENV", "")
	useGlobalConfig(t, modelConfig(`"features":{"bashPipeProbe":false}`))
	e := openEngineAt(t, t.TempDir())
	ctx := t.Context()
	handle := newTestSession(t, e, "inspect pipeline behavior")
	p := &notebookProvider{responses: []protocol.ProviderResponse{
		toolCallResponse("pipeline", "bash", `{"command":"trap -p EXIT; false | true"}`),
		finalResponse("inspected"),
	}}
	opts := AgentOptions{ModelRef: bindRef(e, "c", p), Policy: "full", MaxSteps: 3}
	if result, err := e.RunAgent(ctx, handle.ID, opts); err != nil || result.Status != "completed" {
		t.Fatalf("pipeline: %s, %v", result.Status, err)
	}
	for _, m := range transcript(t, handle) {
		if m.Role != "tool" || m.ToolCallID != "pipeline" {
			continue
		}
		var receipt struct {
			ExitCode *int            `json:"exitCode"`
			Pipe     json.RawMessage `json:"pipe"`
			Stdout   struct {
				Head string `json:"head"`
			} `json:"stdout"`
		}
		decodeJSON(t, []byte(m.Content), &receipt)
		if receipt.ExitCode == nil || *receipt.ExitCode != 0 || receipt.Pipe != nil || receipt.Stdout.Head != "" {
			t.Fatalf("disabled probe changed the shell or receipt: %s", m.Content)
		}
		return
	}
	t.Fatal("missing pipeline receipt")
}
