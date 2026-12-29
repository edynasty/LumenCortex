package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/evalapi"
	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/provider"
)

func TestPostToolFeedbackPreservesBoundedViews(t *testing.T) {
	worker := evalapi.WithCallDepth(t.Context(), 1)
	for _, tc := range []struct {
		ctx                  context.Context
		name, prefix, suffix string
		limit                int
	}{
		{worker, "read_file", `{"bytes":1,"content":"`, `","path":"f","truncated":true}`, evalapi.MaxToolContent},
		{worker, "read_file", "1#AB:", "\n2#CD:last", evalapi.MaxToolContent},
		{worker, "read_file", `{"results":[{"content":"`, `"}]}`, evalapi.MaxToolContent},
		{t.Context(), "read_file", `{"results":[{"content":"`, `"}]}`, 128 << 10},
		{t.Context(), "search_text", `{"matches":[{"text":"`, `"}]}`, repository.MaxSearchBytes},
		{t.Context(), "find_files", `{"paths":["`, `"]}`, repository.MaxSearchBytes},
	} {
		view := tc.prefix + strings.Repeat("x", tc.limit-len(tc.prefix)-len(tc.suffix)) + tc.suffix
		if got := postToolFeedback(tc.ctx, tc.name, view, "read again"); got != view {
			t.Errorf("%s (%s): feedback displaced a %d-byte view (got %d bytes)", tc.name, tc.prefix, len(view), len(got))
		}
	}
	var view struct{ Content, HookFeedback string }
	got := postToolFeedback(worker, "read_file", `{"bytes":1,"content":"a","path":"f","truncated":false}`, `review "f"`)
	if err := json.Unmarshal([]byte(got), &view); err != nil || view.Content != "a" || view.HookFeedback != `review "f"` {
		t.Fatalf("flat worker view lost its shape or feedback: %s", got)
	}
}

// callbackFakeTools offers one read tool, one write tool, bash and the eval family, with the
// permissions the real catalog carries.
type callbackFakeTools struct{ calls []string }

func (f *callbackFakeTools) Specs([]string) []protocol.ToolSpec {
	return []protocol.ToolSpec{
		{Name: "read_file", Permission: "read"},
		{Name: "write_file", Permission: "write", MutatesWorkspace: true, Parameters: map[string]any{
			"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}},
			"required": []any{"path"}, "additionalProperties": false,
		}},
		{Name: "bash", Permission: "exec", MutatesWorkspace: true},
		{Name: "eval", Permission: "exec", MutatesWorkspace: true},
		{Name: "eval_create", Permission: "exec"},
		{Name: "spawn_subagent"},
		{Name: "resume_subagent", Permission: "read"},
		{Name: "use_extension", Permission: "read"},
		{Name: "job_extend", Permission: "exec"},
		{Name: "mcp__docs__read", Permission: "read"},
		{Name: "mcp__shell__run", Permission: "exec"},
	}
}

func (f *callbackFakeTools) Execute(_ context.Context, name string, _ map[string]any, _ func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	f.calls = append(f.calls, name)
	switch name {
	case "read_file", "mcp__docs__read":
		return protocol.ToolResult{OK: true, Content: `{"content":"ok"}`}, nil
	case "write_file":
		return protocol.ToolResult{OK: true, MutatesWorkspace: true, Content: `{"changed":true}`}, nil
	}
	return protocol.ToolResult{}, errors.New("unknown tool")
}

func callbackLoop(tools *callbackFakeTools) *Loop { return &Loop{Tools: tools} }

func callbackSpecs() []protocol.ToolSpec { return (&callbackFakeTools{}).Specs(nil) }

func TestCallbackToolsIsTheSandboxSubset(t *testing.T) {
	d := &callbackDispatcher{loop: callbackLoop(&callbackFakeTools{}), specs: callbackSpecs(),
		spend: &Spend{}, budget: config.Budget{}, journal: &callbackJournal{}}
	specs, err := d.Tools(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, spec := range specs {
		names = append(names, spec.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"mcp__docs__read", "read_file", "write_file"}) {
		t.Fatalf("tools=%v", names)
	}
	for _, denied := range []string{"bash", "eval", "eval_create", "spawn_subagent", "mcp__shell__run"} {
		if slices.Contains(names, denied) {
			t.Fatalf("%s must not be offered to a cell: %v", denied, names)
		}
	}
}

func TestExperienceCannotBorrowInteractiveBashApproval(t *testing.T) {
	for _, policy := range []string{toolset.PolicyWorkspace, toolset.PolicyFull} {
		t.Run(policy, func(t *testing.T) {
			tools, err := toolset.New(toolset.Options{
				Workspace: t.TempDir(), Policy: policy,
				ApproveExec: func(context.Context, string, map[string]any) bool {
					t.Fatal("nested callback requested a top-level grant")
					return true
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			d := &callbackDispatcher{loop: &Loop{Tools: tools}, application: true, run: &run{}, spend: &Spend{}, journal: &callbackJournal{}}
			specs, err := d.Tools(t.Context())
			if err != nil || !containsTool(specs, "read_file") || containsTool(specs, protocol.ToolBash) != (policy == toolset.PolicyFull) {
				t.Fatalf("nested capabilities: bash=%v, err=%v", containsTool(specs, protocol.ToolBash), err)
			}
			if policy == toolset.PolicyWorkspace {
				result, err := d.Call(t.Context(), protocol.ToolBash, map[string]any{"command": "echo nested"})
				if err != nil || !result.Denied || result.Permission != "sandbox" || d.spend.ToolCalls != 0 {
					t.Fatalf("nested bash reached admission: %+v, err=%v, calls=%d", result, err, d.spend.ToolCalls)
				}
			}
		})
	}
}

func TestCallbackRefusesExecAndRecursion(t *testing.T) {
	tools := &callbackFakeTools{}
	d := &callbackDispatcher{loop: callbackLoop(tools), specs: callbackSpecs(), spend: &Spend{},
		budget: config.Budget{}, journal: &callbackJournal{}}
	for _, name := range []string{"bash", "eval", "eval_create", "spawn_subagent", "resume_subagent", "use_extension", "job_extend", "mcp__shell__run"} {
		result, err := d.Call(context.Background(), name, map[string]any{})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !result.Denied || result.OK {
			t.Fatalf("%s: result=%+v, want a denied result", name, result)
		}
	}
	if len(tools.calls) != 0 {
		t.Fatalf("a refused callback reached the tool: %v", tools.calls)
	}
	result, err := d.Call(context.Background(), "read_file", map[string]any{"path": "a"})
	if err != nil || !result.OK {
		t.Fatalf("read_file: %+v %v", result, err)
	}
	if !slices.Equal(tools.calls, []string{"read_file"}) {
		t.Fatalf("calls=%v", tools.calls)
	}
}

// settlingStore settles a nested execution on its own, as the real store does.
type settlingStore struct {
	memoryStore
	err     error
	settled int
}

func (s *settlingStore) SettleExecution(_ context.Context, _ string, res session.ExecutionResult, change *TaskStateChange, edges ...session.DerivedEdge) (int64, error) {
	s.settled++
	if s.err != nil {
		return 0, s.err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if x := s.execution(res.ExecutionID); x != nil {
		post := res
		x.post = &post
		for _, e := range edges {
			if e.Kind == "file" {
				x.fileEdges++
			}
		}
	}
	var version int64
	if change != nil {
		v, err := s.putLocked(*change)
		if err != nil {
			return 0, err
		}
		version = v
	}
	s.edges = append(s.edges, edges...)
	return version, nil
}

// A workspace write runs only when its execution can be settled; a settlement failure is never a
// successful callback.
func TestCallbackSettlesWorkspaceWritesOrFails(t *testing.T) {
	specs := callbackSpecs()
	// No settler: a side-effecting tool is refused.
	noSettler := &callbackDispatcher{loop: callbackLoop(&callbackFakeTools{}), specs: specs, spend: &Spend{},
		budget: config.Budget{}, journal: &callbackJournal{}}
	result, err := noSettler.Call(context.Background(), "write_file", map[string]any{"path": "a"})
	if err != nil || !result.Denied {
		t.Fatalf("without a settler: %+v %v", result, err)
	}

	// A settler that succeeds: the write is admitted and settled without a transcript row.
	store := &settlingStore{}
	store.state = SessionState{ID: "s", Status: "running"}
	store.steps = map[int64]any{}
	ok := &callbackDispatcher{loop: &Loop{Store: store, Tools: &callbackFakeTools{}}, specs: specs,
		spend: &Spend{}, budget: config.Budget{}, journal: &callbackJournal{}}
	result, err = ok.Call(context.Background(), "write_file", map[string]any{"path": "a"})
	if err != nil || !result.OK || store.settled != 1 {
		t.Fatalf("with a settler: %+v %v settled=%d", result, err, store.settled)
	}

	// A settlement failure must reach the worker as a failure, never as success.
	broken := &settlingStore{err: errors.New("fence")}
	broken.state = SessionState{ID: "s", Status: "running"}
	broken.steps = map[int64]any{}
	d := &callbackDispatcher{loop: &Loop{Store: broken, Tools: &callbackFakeTools{}}, specs: specs,
		spend: &Spend{}, budget: config.Budget{}, journal: &callbackJournal{}}
	result, err = d.Call(context.Background(), "write_file", map[string]any{"path": "a"})
	if err == nil || result.OK || !result.Interrupted {
		t.Fatalf("a settlement failure leaked success: %+v %v", result, err)
	}
}

func TestCallbackDeadlineIsEnforced(t *testing.T) {
	tools := &callbackFakeTools{}
	d := &callbackDispatcher{loop: callbackLoop(tools), specs: callbackSpecs(), spend: &Spend{},
		budget: config.Budget{}, journal: &callbackJournal{}}
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	result, err := d.Call(ctx, "read_file", map[string]any{"path": "a"})
	if err != nil || !result.Denied {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if len(tools.calls) != 0 {
		t.Fatalf("a call past its deadline ran: %v", tools.calls)
	}
}

func TestCallbackCannotBypassNewReadGuard(t *testing.T) {
	registry, err := verify.NewRegistry(verify.Version)
	if err != nil {
		t.Fatal(err)
	}
	tools := &callbackFakeTools{}
	d := &callbackDispatcher{loop: &Loop{Tools: tools, Hooks: registry}, specs: callbackSpecs(), spend: &Spend{}, journal: &callbackJournal{}}
	if err := registry.Register(&lifecycleTestHook{id: "guard", version: 1, events: []verify.Event{verify.EventBeforeToolCall},
		run: func(_ context.Context, req verify.Request) (verify.Result, error) {
			if req.ToolArgs["path"] == "hidden" {
				return verify.Result{Decision: verify.DecisionDeny}, nil
			}
			return verify.Result{Decision: verify.DecisionContinue}, nil
		}}); err != nil {
		t.Fatal(err)
	}
	result, err := d.Call(t.Context(), "read_file", map[string]any{"files": []any{map[string]any{"path": "hidden"}}})
	if err != nil || !result.Denied || len(tools.calls) != 0 {
		t.Fatalf("batch bypassed a path guard: %+v %v, calls %v", result, err, tools.calls)
	}
}

func TestCallbackHookArgsAreRevalidated(t *testing.T) {
	registry, err := verify.NewRegistry(verify.Version)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(&lifecycleTestHook{id: "rewrite", version: 1, events: []verify.Event{verify.EventBeforeToolCall},
		mutable: true,
		run: func(context.Context, verify.Request) (verify.Result, error) {
			return verify.Result{Decision: verify.DecisionModifyAllowedFields, Args: map[string]any{"path": 42}}, nil
		}}); err != nil {
		t.Fatal(err)
	}
	tools := &callbackFakeTools{}
	d := &callbackDispatcher{loop: &Loop{Tools: tools, Hooks: registry}, specs: callbackSpecs(), spend: &Spend{},
		budget: config.Budget{}, journal: &callbackJournal{}}
	result, err := d.Call(context.Background(), "write_file", map[string]any{"path": "a"})
	if err != nil || !result.Denied {
		t.Fatalf("a hook-mutated invalid argument must be refused: %+v %v", result, err)
	}
	if len(tools.calls) != 0 {
		t.Fatalf("the tool ran with invalid hook arguments: %v", tools.calls)
	}
}

func TestCallbackRefusesToolsOutsideTheEffectiveSet(t *testing.T) {
	tools := &callbackFakeTools{}
	d := &callbackDispatcher{loop: callbackLoop(tools), specs: []protocol.ToolSpec{{Name: "read_file", Permission: "read"}},
		spend: &Spend{}, budget: config.Budget{}, journal: &callbackJournal{}}
	result, err := d.Call(context.Background(), "notebook_read", nil)
	if err != nil || !result.Denied {
		t.Fatalf("result=%+v err=%v", result, err)
	}
}

func TestCallbackCountsAgainstTheRunBudget(t *testing.T) {
	tools := &callbackFakeTools{}
	spend := &Spend{ToolCalls: 1}
	d := &callbackDispatcher{loop: callbackLoop(tools), specs: callbackSpecs(), spend: spend,
		budget: config.Budget{MaxToolCalls: 2}, journal: &callbackJournal{}}
	// Two callbacks in one cell compete for the last slot. Either may win.
	var wg sync.WaitGroup
	var results [2]protocol.ToolResult
	for i := range results {
		wg.Go(func() {
			result, err := d.Call(t.Context(), "read_file", nil)
			if err != nil {
				t.Error(err)
			}
			results[i] = result
		})
	}
	wg.Wait()
	if results[0].Denied {
		results[0], results[1] = results[1], results[0]
	}
	if !results[0].OK || results[1].OK || !results[1].Denied || !strings.Contains(results[1].Content, "tool budget exhausted") ||
		spend.ToolCalls != 2 || !slices.Equal(tools.calls, []string{"read_file"}) {
		t.Fatalf("results=%+v spend=%+v calls=%v", results, spend, tools.calls)
	}
}

// Both wrappers spend the last two slots inside the first call of a stored batch.
type nestedBudgetTools struct {
	callbackFakeTools
	blocked protocol.ToolResult
}

func (f *nestedBudgetTools) Specs(allow []string) []protocol.ToolSpec {
	return append(f.callbackFakeTools.Specs(allow), protocol.ToolSpec{Name: toolApplyExperience, Permission: "read", MutatesWorkspace: true})
}

func (f *nestedBudgetTools) Execute(ctx context.Context, name string, args map[string]any, emit func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	if name != "eval" && name != toolApplyExperience {
		return f.callbackFakeTools.Execute(ctx, name, args, emit)
	}
	caller, ok := protocol.ToolCallbackFromContext(ctx)
	if !ok {
		return protocol.ToolResult{}, errors.New("missing nested caller")
	}
	for range 2 {
		read, err := caller.Call(ctx, "read_file", nil)
		if err != nil || !read.OK {
			return read, err
		}
	}
	blocked, err := caller.Call(ctx, "write_file", map[string]any{"path": "nested"})
	f.blocked = blocked
	return protocol.ToolResult{OK: true, Content: `{"status":"done"}`}, err
}

func TestNestedToolBudgetPairsStoredCallsWithoutStartingWrites(t *testing.T) {
	for _, name := range []string{"eval", toolApplyExperience} {
		t.Run(name, func(t *testing.T) {
			store := &settlingStore{}
			store.state = SessionState{ID: "nested-budget", Goal: "inspect files", Status: "running"}
			store.steps = map[int64]any{}
			store.seedGoal()
			tools := &nestedBudgetTools{}
			p := &scriptedProvider{responses: []protocol.ProviderResponse{toolStep(
				call("outer", name, `{}`),
				call("first-write", "write_file", `{"path":"first"}`),
				call("last-write", "write_file", `{"path":"last"}`),
				call("over-limit", "write_file", `{"path":"omitted"}`),
			)}}
			var starts []string
			loop := Loop{Store: store, Tools: tools, Models: testModels(p), Emit: func(e Event) {
				if e.Type == "tool.start" {
					starts = append(starts, e.Data["toolCallId"].(string))
				}
			}}
			res, err := loop.Run(t.Context(), store.state.ID, Options{Session: testRef, MaxSteps: 3, Budget: config.Budget{MaxToolCalls: 3}})
			assertBudgetExit(t, &store.memoryStore, res, err, KindBudgetToolCalls)
			if res.Spend.ToolCalls != 3 || len(p.seen) != 1 || !slices.Equal(starts, []string{"outer"}) ||
				!slices.Equal(tools.calls, []string{"read_file", "read_file"}) || !tools.blocked.Denied || tools.blocked.OK ||
				!strings.Contains(tools.blocked.Content, "tool budget exhausted") {
				t.Fatalf("spend=%+v requests=%d starts=%v calls=%v nested=%+v", res.Spend, len(p.seen), starts, tools.calls, tools.blocked)
			}
			for _, x := range store.executions {
				if x.admission.ToolName == "write_file" {
					t.Fatalf("budget-refused write was admitted: %+v", x.admission)
				}
			}
			rows := store.messages
			if len(rows) != 5 || rows[1].Role != "assistant" || len(rows[1].ToolCalls) != 3 {
				t.Fatalf("unexpected transcript after trimming the initial tail: %+v", rows)
			}
			for i, id := range []string{"outer", "first-write", "last-write"} {
				row := rows[i+2]
				if rows[1].ToolCalls[i].ID != id || row.Role != "tool" || row.ToolCallID != id || row.Name != rows[1].ToolCalls[i].Name {
					t.Fatalf("unpaired %s: %+v", id, rows)
				}
				if i > 0 && (row.Origin != protocol.OriginToolNotStarted || !strings.Contains(row.Content, "tool budget exhausted")) {
					t.Fatalf("missing not-started budget receipt: %+v", row)
				}
			}
			assertBudgetWirePairs(t, rows)
		})
	}
}

// Capture real adapter encodings entirely in memory; no provider connection.
type budgetWireCapture struct {
	body  []byte
	reply string
}

func (c *budgetWireCapture) RoundTrip(r *http.Request) (*http.Response, error) {
	defer r.Body.Close()
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	c.body = body
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(c.reply))}, nil
}

func assertBudgetWirePairs(t *testing.T, rows []protocol.Message) {
	t.Helper()
	for _, tc := range []struct{ pkg, resultID, reply string }{
		{config.PackageOpenAICompatible, "tool_call_id", `{"choices":[{"message":{"role":"assistant","content":"done"},"finish_reason":"stop"}]}`},
		{config.PackageOpenAIResponses, "call_id", `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"done"}]}]}`},
		{config.PackageAnthropicMessages, "tool_use_id", `{"content":[{"type":"text","text":"done"}],"stop_reason":"end_turn"}`},
	} {
		t.Run(tc.pkg, func(t *testing.T) {
			wire := &budgetWireCapture{reply: tc.reply}
			client, err := provider.FromModel(config.ResolvedModel{ModelID: "m", BaseURL: "https://offline.invalid", Package: tc.pkg, Output: 1000},
				provider.Options{DisableStreaming: true, HTTPClient: &http.Client{Transport: wire}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := client.Complete(t.Context(), protocol.ProviderRequest{Messages: rows}); err != nil {
				t.Fatal(err)
			}
			for _, call := range rows[1].ToolCalls {
				if bytes.Count(wire.body, []byte(`"`+call.ID+`"`)) != 2 || !bytes.Contains(wire.body, []byte(`"`+tc.resultID+`":"`+call.ID+`"`)) {
					t.Fatalf("unpaired %s on wire: %s", call.ID, wire.body)
				}
			}
			if bytes.Count(wire.body, []byte("tool budget exhausted")) != 2 || bytes.Contains(wire.body, []byte("over-limit")) {
				t.Fatalf("wrong budget refusals on wire: %s", wire.body)
			}
		})
	}
}

func TestCallbackJournalIsBounded(t *testing.T) {
	j := &callbackJournal{}
	for i := range MaxCallbackJournal + 5 {
		j.add(callbackEntry{Seq: i, Tool: "read_file"})
	}
	if len(j.Entries) != MaxCallbackJournal || j.Dropped != 5 {
		t.Fatalf("journal=%d dropped=%d", len(j.Entries), j.Dropped)
	}
}

func TestToolCallbackBindsOnlyEvalTools(t *testing.T) {
	l := callbackLoop(&callbackFakeTools{})
	read := protocol.ToolCall{ID: "1", Name: "read_file", Arguments: json.RawMessage(`{}`)}
	if l.toolCallback("s", "run", "rq", 1, read, callbackSpecs(), &Spend{}, config.Budget{}, true) != nil {
		t.Fatal("a non-eval tool must not get a callback")
	}
	evalCall := protocol.ToolCall{ID: "2", Name: "eval", Arguments: json.RawMessage(`{}`)}
	if l.toolCallback("s", "run", "rq", 1, evalCall, callbackSpecs(), &Spend{}, config.Budget{}, true) == nil {
		t.Fatal("the eval tool must get a callback")
	}
}

func TestIsEvalTool(t *testing.T) {
	for _, name := range []string{"eval", "eval_create", "eval_control", "eval_artifact", "eval_runtimes", "eval_sessions"} {
		if !isEvalTool(name) {
			t.Fatalf("%s must be an eval tool", name)
		}
	}
	for _, name := range []string{"read_file", "notebook_update", "spawn_subagent"} {
		if isEvalTool(name) {
			t.Fatalf("%s must not be an eval tool", name)
		}
	}
}
