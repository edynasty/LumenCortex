package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

// Compare the public, read-only projections with a real standalone provider request.
func standaloneGrant(t *testing.T, e *Engine, id string) []string {
	t.Helper()
	ctx := t.Context()
	preview, err := e.EffectivePrompt(ctx, EffectivePromptRequest{SessionID: id, Policy: "full"})
	if err != nil {
		t.Fatal(err)
	}
	var promptNames, capabilityNames []string
	for _, tool := range preview.Tools {
		if tool.Included {
			promptNames = append(promptNames, tool.Name)
		}
	}
	query := CapabilityQuery{SessionID: id}
	caps, err := e.Capabilities(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	for _, cap := range caps {
		if cap.Enabled && cap.Source == SourceBuiltin {
			capabilityNames = append(capabilityNames, cap.ToolID)
		}
	}
	slices.Sort(promptNames)
	slices.Sort(capabilityNames)
	cost, err := e.ToolSchemaCost(ctx, query)
	if err != nil || !slices.Equal(promptNames, capabilityNames) || cost.BuiltinTools != len(promptNames) {
		t.Fatalf("prompt %v, capabilities %v, cost %+v: %v", promptNames, capabilityNames, cost, err)
	}
	return promptNames
}

func TestStandaloneToolGrantFrozenAcrossHistoryAndPolicyChanges(t *testing.T) {
	e := openEngineAt(t, t.TempDir())
	h := newTestSession(t, e, "inspect workspace")
	writeFile(t, filepath.Join(e.workspace, "a"), "first\nsecond\n")
	initial := standaloneGrant(t, e, h.ID)
	for _, name := range []string{"recall", "reference_suggest", "wakeup_cancel", "wakeup_schedule", "worker_inbox", "worker_send_message", "task_inspect"} {
		if slices.Contains(initial, name) {
			t.Fatalf("offered %q without a source, host or peer", name)
		}
	}
	var source *SessionHandle
	p := &scriptedTools{steps: []func(protocol.ProviderRequest) protocol.ProviderResponse{func(protocol.ProviderRequest) protocol.ProviderResponse {
		source = newTestSession(t, e, "unrelated searchable question")
		return toolCalls(tc("batch", "read_file", `{"files":[{"path":"a","end_line":1},{"path":"a","start_line":2,"anchors":true}]}`),
			tc("history", "recall", `{"query":"searchable"}`))
	}}}
	runTools(t, e, h.ID, p, AgentOptions{})
	first, second := p.requests[0], p.requests[1]
	before, _ := json.Marshal(first.Tools)
	after, _ := json.Marshal(second.Tools)
	if !slices.Equal(toolNames(first), initial) || !bytes.Equal(before, after) {
		t.Fatalf("admission changed: %v -> %v, preview %v", toolNames(first), toolNames(second), initial)
	}
	for _, spec := range first.Tools {
		if spec.Parameters["oneOf"] != nil || spec.Parameters["anyOf"] != nil {
			t.Fatalf("provider-incompatible top-level schema: %s", spec.Name)
		}
	}
	var result struct {
		Results []struct {
			Content, Rev string
			OK           bool
			Index        int
		}
	}
	if err := json.Unmarshal([]byte(lastToolResult(second, "batch")), &result); err != nil || len(result.Results) != 2 {
		t.Fatalf("batch: %v %s", err, lastToolResult(second, "batch"))
	}
	for i, row := range result.Results {
		if !row.OK || row.Rev == "" || row.Index != i || !strings.Contains(row.Content, []string{"first", "second"}[i]) {
			t.Fatalf("row %d: %+v", i, row)
		}
	}
	if got := lastToolResult(second, "history"); !strings.Contains(got, "not allowed") {
		t.Fatalf("history appeared mid-run: %q", got)
	}
	assertPaired(t, transcript(t, h))
	if !slices.Contains(standaloneGrant(t, e, h.ID), "recall") {
		t.Fatal("a new run could not use the new source")
	}
	if _, err := e.RevokeSource(t.Context(), "session", source.ID, "user_revoked"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.UpdateToolPolicy(t.Context(), 0, []string{"bash"}); err != nil {
		t.Fatal(err)
	}
	next := standaloneGrant(t, e, h.ID)
	q := &scriptedTools{}
	runTools(t, e, h.ID, q, AgentOptions{})
	if !slices.Equal(toolNames(q.requests[0]), next) || slices.Contains(next, "recall") || slices.Contains(next, "read_output") || slices.Contains(next, "bash") {
		t.Fatalf("next grant ignored fence or dependency: %v, wire %v", next, toolNames(q.requests[0]))
	}
}

func TestStandaloneToolGrantPreservesExistingWorkerFamily(t *testing.T) {
	e := openEngineAt(t, t.TempDir())
	parent := newTestSession(t, e, "parent")
	child := newTestSession(t, e, "child")
	if err := e.store.AddRelation(t.Context(), session.Relation{ParentSessionID: parent.ID, ChildSessionID: child.ID, Kind: RelationSubagent}); err != nil {
		t.Fatal(err)
	}
	names := standaloneGrant(t, e, parent.ID)
	for _, name := range []string{"worker_inbox", "worker_send_message", "task_inspect"} {
		if !slices.Contains(names, name) {
			t.Fatalf("lost %s with existing child: %v", name, names)
		}
	}
	if slices.Contains(names, "recall") {
		t.Fatal("a descendant is not a recall source")
	}
}

func installPathGuard(t *testing.T, e *Engine) {
	t.Helper()
	err := e.RegisterLifecycleHook(&platformHook{id: "file-guard", events: []LifecycleEvent{LifecycleBeforeToolCall}, fn: func(_ context.Context, r LifecycleRequest) (LifecycleResult, error) {
		if r.ToolArgs["path"] == "hidden" {
			return LifecycleResult{Decision: HookDeny, Reason: "protected by path"}, nil
		}
		return LifecycleResult{Decision: HookContinue}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
}

func TestBatchCannotBypassFlatPathGuard(t *testing.T) {
	e := openEngineAt(t, t.TempDir())
	installPathGuard(t, e)
	writeFile(t, filepath.Join(e.workspace, "hidden"), "private row")
	h := newTestSession(t, e, "read")
	p := (&scriptedTools{}).call("batch", "read_file", fixed(`{"files":[{"path":"hidden"}]}`))
	runTools(t, e, h.ID, p, AgentOptions{})
	for _, spec := range p.requests[0].Tools {
		if spec.Name == "read_file" && spec.Parameters["properties"].(map[string]any)["files"] != nil {
			t.Fatal("advertised a batch a path guard cannot inspect")
		}
	}
	if got := lastToolResult(p.requests[1], "batch"); got == "" || strings.Contains(got, "private row") {
		t.Fatalf("batch bypassed guard: %q", got)
	}
}

func TestReadBatchPreservesRowsWithPostHookAdvice(t *testing.T) {
	e := openEngineAt(t, t.TempDir())
	if err := e.RegisterLifecycleHook(&platformHook{id: "advice", events: []LifecycleEvent{LifecycleAfterToolCall}, fn: func(context.Context, LifecycleRequest) (LifecycleResult, error) {
		return LifecycleResult{Decision: HookContinue, Feedback: `check "next"`}, nil
	}}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(e.workspace, "p"), "visible")
	h := newTestSession(t, e, "read")
	p := (&scriptedTools{}).call("batch", "read_file", fixed(`{"files":[{"path":"p"}]}`))
	runTools(t, e, h.ID, p, AgentOptions{})
	got := lastToolResult(p.requests[1], "batch")
	var body struct {
		Results      []struct{ Content string }
		HookFeedback string
	}
	if err := json.Unmarshal([]byte(got), &body); err != nil || len(body.Results) != 1 || body.Results[0].Content != "visible" || body.HookFeedback != `check "next"` {
		t.Fatalf("lost advice or broke batch: %s (%v)", got, err)
	}
}

func TestLiveReadGuardDoesNotRewriteTheProviderPrefix(t *testing.T) {
	e := openEngineAt(t, t.TempDir())
	if err := e.RegisterLifecycleHook(&platformHook{id: "existing", events: []LifecycleEvent{LifecycleSessionStart}, fn: func(context.Context, LifecycleRequest) (LifecycleResult, error) {
		return LifecycleResult{Decision: HookContinue}, nil
	}}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(e.workspace, "hidden"), "private row")
	h := newTestSession(t, e, "read")
	p := (&scriptedTools{}).call("batch", "read_file", func(protocol.ProviderRequest) string {
		installPathGuard(t, e)
		return `{"files":[{"path":"hidden"}]}`
	})
	runTools(t, e, h.ID, p, AgentOptions{})
	first, _ := json.Marshal(p.requests[0].Tools)
	second, _ := json.Marshal(p.requests[1].Tools)
	if !bytes.Equal(first, second) || !bytes.Contains(first, []byte(`"files":`)) {
		t.Fatal("late guard changed the admitted batch schema")
	}
	if got := lastToolResult(p.requests[1], "batch"); !strings.Contains(got, "denied") || strings.Contains(got, "private row") {
		t.Fatalf("late guard missed a batch: %q", got)
	}
}

func TestJobWaitOutputUsesEffectiveGrant(t *testing.T) {
	skipWithoutSh(t)
	for _, sample := range []struct {
		name          string
		denied        []string
		guard, output bool
	}{
		{"output", []string{"job_status"}, false, true}, {"status", []string{"job_output"}, false, true},
		{"metadata", []string{"job_output", "job_status"}, false, false}, {"guard", nil, true, false},
	} {
		t.Run(sample.name, func(t *testing.T) {
			e := openEngineAt(t, t.TempDir())
			if sample.guard {
				installPathGuard(t, e)
			}
			h := newTestSession(t, e, "check completion")
			var id string
			p := (&scriptedTools{}).call("start", "bash", fixed(`{"command":"printf completed-output","mode":"background"}`)).call("wait", "job_wait", func(req protocol.ProviderRequest) string {
				var submit struct{ JobID string }
				if err := json.Unmarshal([]byte(lastToolResult(req, "start")), &submit); err != nil || submit.JobID == "" {
					t.Fatalf("submit %s: %v", lastToolResult(req, "start"), err)
				}
				id = submit.JobID
				return fmt.Sprintf(`{"job_ids":[%q],"timeout_sec":10}`, id)
			})
			runTools(t, e, h.ID, p, AgentOptions{ToolDenylist: sample.denied})
			got := lastToolResult(p.requests[2], "wait")
			var result struct {
				Finished, State string
				Stdout          *cutStream
			}
			if err := json.Unmarshal([]byte(got), &result); err != nil || result.Finished != id || result.State != session.JobCompleted || (result.Stdout != nil) != sample.output || sample.output && result.Stdout.Head != "completed-output" {
				t.Fatalf("wait %q %v", got, err)
			}
		})
	}
}
