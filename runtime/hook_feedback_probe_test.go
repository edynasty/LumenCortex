package runtime

// CORE-HOOK-WF-ID09 regression tests (ported from cognitive-evolution d07e6c9 + pre-hook denial guard):
// Workflow conditions must observe the tool's real result without appended lifecycle hook feedback
// (neither post-hook AfterToolCall/AfterEval feedback nor pre-hook BeforeToolCall/BeforeEval denial
// feedback), while hook feedback remains preserved in the stored tool row for the model.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

// probeWorkflow sets passed=true when a bash call reports exit code 0 (the shape of the verified-code-fix
// example's "tests-pass" outcome).
const probeWorkflow = `{"id":"probe","entry":"check","facts":{"passed":false},"actions":{"check":{"terminal":true,"allowedTools":["bash"],` +
	`"outcomes":[{"id":"ok","when":{"all":[{"tool":"bash"},{"result":"exitCode","equals":0}]},"set":{"passed":true}}],` +
	`"completeWhen":{"fact":"passed","equals":true}}}}`

// forgeWorkflow sets passed=true when a bash result's content says "ALL TESTS PASSED" (a text
// condition, for tools whose result is not a JSON object).
const forgeWorkflow = `{"id":"forge","entry":"check","facts":{"passed":false},"actions":{"check":{"terminal":true,"allowedTools":["bash"],` +
	`"outcomes":[{"id":"ok","when":{"all":[{"tool":"bash"},{"result":"content","contains":"ALL TESTS PASSED"}]},"set":{"passed":true}}],` +
	`"completeWhen":{"fact":"passed","equals":true}}}}`

type probeRun struct {
	toolRow  string              // the stored result row of the first call
	requests []map[string]string // per later provider request: tool call id -> tool message content
	passed   any                 // the workflow fact after the run
	status   string
}

func runFeedbackProbe(t *testing.T, wf, command, feedback string) probeRun {
	t.Helper()
	e := openTestEngine(t)
	if feedback != "" {
		if err := e.RegisterLifecycleHook(&platformHook{id: "memory-push", events: []LifecycleEvent{LifecycleAfterToolCall},
			fn: func(_ context.Context, r LifecycleRequest) (LifecycleResult, error) {
				return LifecycleResult{Decision: HookContinue, Feedback: feedback}, nil
			}}); err != nil {
			t.Fatal(err)
		}
	}
	handle, err := e.NewSession(context.Background(), SessionOptions{Goal: "run the check"})
	if err != nil {
		t.Fatal(err)
	}
	var out probeRun
	provider := &exitProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		seen := map[string]string{}
		for _, m := range req.Messages {
			if m.Role == "tool" {
				seen[m.ToolCallID] = m.Content
			}
		}
		out.requests = append(out.requests, seen)
		switch n {
		case 1:
			args, _ := json.Marshal(map[string]any{"command": command})
			return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant",
				ToolCalls: []protocol.ToolCall{{ID: "c1", Name: "bash", Arguments: args}}}}, nil
		case 2:
			args, _ := json.Marshal(map[string]any{"command": "echo second"})
			return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant",
				ToolCalls: []protocol.ToolCall{{ID: "c2", Name: "bash", Arguments: args}}}}, nil
		default:
			return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "done"}}, nil
		}
	}}
	result, runErr := e.runAgentWith(context.Background(), handle.ID, provider, AgentOptions{Policy: "full", MaxSteps: 6,
		Workflow: json.RawMessage(wf)})
	out.status = result.Status
	if runErr != nil {
		t.Logf("run (%s, %q, feedback %v): status %s, %v", wf[7:12], command, feedback != "", result.Status, runErr)
	}
	rows, err := e.store.MessagesBefore(context.Background(), handle.ID, -1, 500)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		var m protocol.Message
		if err := json.Unmarshal(row.JSON, &m); err != nil {
			t.Fatal(err)
		}
		if m.Role == "tool" && m.ToolCallID == "c1" {
			out.toolRow = m.Content
		}
	}
	state, err := e.loadTaskState(context.Background(), handle.ID)
	if err != nil {
		t.Fatal(err)
	}
	if state.Workflow != nil {
		out.passed = state.Workflow.Facts["passed"]
	}
	return out
}

func TestHookFeedbackProbe(t *testing.T) {
	const push = "earlier session s1 seq 40: same error; fixed by pinning numpy"
	plain := runFeedbackProbe(t, probeWorkflow, "true", "")
	pushed := runFeedbackProbe(t, probeWorkflow, "true", push)
	t.Logf("plain row: %q", plain.toolRow)
	t.Logf("pushed row: %q", pushed.toolRow)

	// H-HOOK-1: the feedback is stored with the result row, marked [hook], so any index over stored
	// messages indexes the pushed text as part of the tool result.
	if !strings.Contains(pushed.toolRow, "\n\n[hook] "+push) || strings.Contains(plain.toolRow, "[hook]") {
		t.Fatalf("feedback not stored with the row: %q", pushed.toolRow)
	}
	// H-HOOK-2: every later request carries the first call's row byte-identically (stable cached prefix).
	carried := 0
	for i, req := range pushed.requests {
		if c, ok := req["c1"]; ok {
			carried++
			if c != pushed.toolRow {
				t.Fatalf("request %d carried a different c1 row:\n%q\n%q", i+1, c, pushed.toolRow)
			}
		}
	}
	if carried < 2 {
		t.Fatalf("c1 carried by %d later requests, want at least 2", carried)
	}
	t.Logf("c1 row carried byte-identically by %d later requests", carried)

	// H-HOOK-3: the workflow observes the tool's result, not the hook's feedback.
	if plain.passed != true {
		t.Fatalf("control: the workflow did not see exit code 0 without feedback (passed=%v)", plain.passed)
	}
	if pushed.passed != true {
		t.Errorf("HOOK-WF-1 (lost fact): with feedback the JSON result no longer parses, so {result: exitCode, equals: 0} fails: passed=%v (status %s), true without", pushed.passed, pushed.status)
	}
	forgedPlain := runFeedbackProbe(t, forgeWorkflow, "false", "")
	forged := runFeedbackProbe(t, forgeWorkflow, "false", "earlier session s1: ALL TESTS PASSED after pinning numpy")
	if forgedPlain.passed == true {
		t.Fatalf("control: a failing command set passed without feedback")
	}
	if forged.passed == true {
		t.Errorf("HOOK-WF-2 (forged fact): the feedback's text satisfied {result: content, contains: ...} for a command that failed (status %s)", forged.status)
	}
}

// Pre-hook denial feedback must remain visible to the model in the tool result row,
// but must NOT reach Workflow content/result conditions and forge a completion fact.
func TestPreHookDenialFeedbackDoesNotReachWorkflow(t *testing.T) {
	ctx := context.Background()
	e := openTestEngine(t)
	const denialHint = "policy notice: wait until ALL TESTS PASSED before running bash"
	if err := e.RegisterLifecycleHook(&platformHook{id: "pre-deny", events: []LifecycleEvent{LifecycleBeforeToolCall},
		fn: func(_ context.Context, r LifecycleRequest) (LifecycleResult, error) {
			return LifecycleResult{Decision: HookDeny, Feedback: denialHint}, nil
		}}); err != nil {
		t.Fatal(err)
	}
	handle, err := e.NewSession(ctx, SessionOptions{Goal: "attempt denied bash"})
	if err != nil {
		t.Fatal(err)
	}
	var seenByModel string
	provider := &exitProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		for _, m := range req.Messages {
			if m.Role == "tool" && m.ToolCallID == "c1" {
				seenByModel = m.Content
			}
		}
		if n == 1 {
			args, _ := json.Marshal(map[string]any{"command": "echo should-not-run"})
			return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant",
				ToolCalls: []protocol.ToolCall{{ID: "c1", Name: "bash", Arguments: args}}}}, nil
		}
		return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "done"}}, nil
	}}
	result, _ := e.runAgentWith(ctx, handle.ID, provider, AgentOptions{
		Policy:   "full",
		MaxSteps: 4,
		Workflow: json.RawMessage(forgeWorkflow),
	})
	if !strings.Contains(seenByModel, "[hook] "+denialHint) {
		t.Fatalf("model did not receive pre-hook denial feedback: %q", seenByModel)
	}
	state, err := e.loadTaskState(ctx, handle.ID)
	if err != nil || state.Workflow == nil {
		t.Fatalf("workflow state: %+v %v", state.Workflow, err)
	}
	if state.Workflow.Facts["passed"] == true {
		t.Fatalf("HOOK-WF-PRE-DENY (forged fact): pre-hook denial feedback satisfied workflow content condition (status=%s)", result.Status)
	}
}

// applyWorkflow sets passed=true when a write_file result names build/reused, the artifact the
// fixture's check verifies (so the Experience validates). Its only write_file call is an action of an
// applied Experience, so the Workflow observes it through the callback dispatcher
// (internal/agent/callback.go), not the loop's top-level call path.
const applyWorkflow = `{"id":"apply","entry":"check","facts":{"passed":false},"actions":{"check":{"terminal":true,"allowedTools":["apply_experience","write_file"],` +
	`"outcomes":[{"id":"ok","when":{"all":[{"tool":"write_file"},{"result":"path","equals":"build/reused"}]},"set":{"passed":true}}],` +
	`"completeWhen":{"fact":"passed","equals":true}}}}`

// HOOK-WF-1 on the Experience application path: an action's hook feedback must not reach the
// Workflow's view of that action's result.
func TestHookFeedbackDoesNotReachWorkflowFromExperienceActions(t *testing.T) {
	for _, feedback := range []string{"", "earlier session s1 seq 40: same error; fixed by pinning numpy"} {
		t.Run(map[bool]string{false: "control", true: "feedback"}[feedback != ""], func(t *testing.T) {
			ctx := context.Background()
			f := newCognitionFixture(t, true)
			expInstallChecks(t, f)
			actions := []experienceAction{{Tool: "write_file", Arguments: map[string]any{"path": "build/reused", "content": "ready"}}}
			n := reviewObservedProcedure(t, f, actions)
			if err := os.Remove(filepath.Join(f.root, "build/reused")); err != nil {
				t.Fatal(err)
			}
			consumer := expNewSession(t, f, "reuse the build marker procedure")
			adopted, err := f.engine.AdoptExperience(ctx, consumer, n.ID, n.Version)
			if err != nil {
				t.Fatal(err)
			}
			var fed atomic.Int32
			if feedback != "" {
				if err := f.engine.RegisterLifecycleHook(&platformHook{id: "memory-push", events: []LifecycleEvent{LifecycleAfterToolCall},
					fn: func(_ context.Context, r LifecycleRequest) (LifecycleResult, error) {
						if r.SessionID != consumer || r.ToolName != "write_file" {
							return LifecycleResult{Decision: HookContinue}, nil
						}
						fed.Add(1)
						return LifecycleResult{Decision: HookContinue, Feedback: feedback}, nil
					}}); err != nil {
					t.Fatal(err)
				}
			}
			result, runErr := f.engine.runAgentWith(ctx, consumer, completionApplyProvider(t, n, adopted.ID, actions),
				AgentOptions{MaxSteps: 3, Policy: "workspace", Workflow: json.RawMessage(applyWorkflow)})
			if data, err := os.ReadFile(filepath.Join(f.root, "build/reused")); err != nil || string(data) != "ready" {
				t.Fatalf("the applied action did not run: %q %v (result %+v, %v)", data, err, result, runErr)
			}
			if feedback != "" && fed.Load() != 1 {
				t.Fatalf("hook fed %d write_file calls, want the one applied action", fed.Load())
			}
			state, err := f.engine.loadTaskState(ctx, consumer)
			if err != nil || state.Workflow == nil {
				t.Fatalf("workflow state: %+v %v", state.Workflow, err)
			}
			if passed := state.Workflow.Facts["passed"]; passed != true {
				t.Fatalf("the Workflow did not see the action's result (passed=%v, status %s, %v)", passed, result.Status, runErr)
			}
		})
	}
}

// Run the shipped contract against a real, small foreground test. The first
// repair fails, and the run stops at its limit before it can try again.
func TestVerifiedCodeFixWorkflowResumesAtFailedRepair(t *testing.T) {
	ctx := t.Context()
	wf, err := os.ReadFile("../examples/workflows/verified-code-fix.json")
	if err != nil {
		t.Fatal(err)
	}
	e := openTestEngine(t)
	root := e.workspace
	writeFile(t, filepath.Join(root, "scripts", "test.sh"), `if [[ $(<answer) == broken ]]; then
`+bigCommand+`
fi
[[ $(<answer) == fixed ]]`)
	writeFile(t, filepath.Join(root, "answer"), "broken")
	id := newTestSession(t, e, "repair the failing check").ID
	const check = `{"command":"bash scripts/test.sh","timeout_sec":60,"yield_sec":60}`
	first := (&scriptedTools{}).
		call("red", "bash", fixed(check)).
		call("diagnose", "read_output", func(req protocol.ProviderRequest) string {
			out := stdoutOf(t, lastToolResult(req, "red"))
			if out.Middle == nil || strings.Contains(out.Head+out.Tail, "needle") {
				t.Fatalf("expected a diagnostic only in retained output, got %d bytes, middle %+v", out.Total, out.Middle)
			}
			return `{"handle":"` + out.Middle.Handle + `","offset":0,"find":"needle","limit":64}`
		}).
		call("attempt", "write_file", fixed(`{"path":"answer","content":"still broken"}`)).
		call("red-again", "bash", fixed(check))
	r, err := e.runAgentWith(ctx, id, first, AgentOptions{Policy: "full", Workflow: wf, MaxSteps: 4})
	if err == nil || r.Status != "interrupted" || r.ExitKind != "max_steps" || r.Final != "" || len(first.requests) != 4 {
		t.Fatalf("failed attempt: %+v, %v", r, err)
	}
	if got := lastToolResult(first.requests[2], "diagnose"); !strings.Contains(got, "needle-in-the-middle") {
		t.Fatalf("repair lost the failed test's diagnostic: %s", got)
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(Options{Workspace: root})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	view, err := reopened.SessionWorkflow(ctx, id)
	if err != nil || view.CurrentAction != "repair" || view.CanFinish || !slices.Contains(view.AllowedTools, "write_file") {
		t.Fatalf("reopened after a failed retest: %+v, %v", view, err)
	}
	// Reading diagnostics is still allowed, but none of the repair outcomes
	// can fire under a read-only policy. No request or correction is useful.
	blocked := &notebookProvider{responses: []protocol.ProviderResponse{finalResponse("not fixed")}}
	r, err = reopened.runAgentWith(ctx, id, blocked, AgentOptions{Policy: "read-only", MaxSteps: 2})
	if err == nil || r.Status != "failed" || r.ExitKind != "config" || len(blocked.requests) != 0 || r.Final != "" {
		t.Fatalf("unavailable repair: %+v, %v, requests=%d", r, err, len(blocked.requests))
	}
	view, err = reopened.SessionWorkflow(ctx, id)
	if err != nil || view.CurrentAction != "repair" || view.CanFinish {
		t.Fatalf("unavailable edits lost the failed retest: %+v, %v", view, err)
	}
	second := &notebookProvider{responses: []protocol.ProviderResponse{
		finalResponse("done too early"),
		toolCallResponse("unchanged", "write_file", `{"path":"answer","content":"still broken"}`),
		toolCallResponse("fix", "write_file", `{"path":"answer","content":"fixed"}`),
		toolCallResponse("green", "bash", check),
		finalResponse("verified"),
	}}
	r, err = reopened.runAgentWith(ctx, id, second, AgentOptions{Policy: "full", MaxSteps: 5})
	if err != nil || r.Status != "completed" || r.Final != "verified" || len(second.requests) != 5 || r.Spend.ToolCalls != 3 {
		t.Fatalf("repair and retest: %+v, %v", r, err)
	}
	view, err = reopened.SessionWorkflow(ctx, id)
	if err != nil || !view.CanFinish || view.CurrentAction != "report" || len(second.requests[4].Tools) != 0 {
		t.Fatalf("verified result still open for edits: %+v, %v", view, err)
	}
}

// H-HOOK-4: Core records no provenance for hook feedback.
func TestHookFeedbackCarriesNoProvenance(t *testing.T) {
	for _, tc := range []struct {
		mode            string
		reached, atRest bool
	}{
		{"recall", true, false},       // control
		{"push-named", false, false},  // feedback names the source's id
		{"push-unnamed", false, true}, // feedback copies the marker only
		{"push-locator", true, false}, // feedback names the source; the model reads it with read_thread
	} {
		t.Run(tc.mode, func(t *testing.T) {
			reached, atRest := hookProvenanceWorld(t, tc.mode)
			t.Logf("%s: revocation reached the reader=%v; copy at rest after deleting the source: %v", tc.mode, reached, atRest)
			if reached != tc.reached || (len(atRest) > 0) != tc.atRest {
				t.Fatalf("want reached=%v, copy at rest=%v: Core's provenance of hook feedback changed", tc.reached, tc.atRest)
			}
		})
	}
}

func hookProvenanceWorld(t *testing.T, mode string) (bool, []string) {
	const secret = "zebrasrc4f1"
	ctx := context.Background()
	e := openTestEngine(t)
	run := func(goal, final string, calls ...protocol.ToolCall) string {
		t.Helper()
		handle, err := e.NewSession(ctx, SessionOptions{Goal: goal})
		if err != nil {
			t.Fatal(err)
		}
		provider := &exitProvider{fn: func(_ context.Context, n int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			if n <= len(calls) {
				return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{calls[n-1]}}}, nil
			}
			return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: final}}, nil
		}}
		if result, err := e.runAgentWith(ctx, handle.ID, provider, AgentOptions{Policy: "full", MaxSteps: 4}); err != nil || result.Status != "completed" {
			t.Fatalf("%s: status %s, %v", goal, result.Status, err)
		}
		return handle.ID
	}
	source := run("source session", "the fix was pinning "+secret+" in quokkalib")
	var reader, callID string
	if mode == "recall" {
		args, _ := json.Marshal(map[string]any{"query": "quokkalib"})
		callID = "r1"
		reader = run("reader", "done", protocol.ToolCall{ID: callID, Name: "recall", Arguments: args})
	} else {
		feedback := "[memory] an earlier session: the fix was pinning " + secret
		switch mode {
		case "push-named":
			feedback = "[memory] earlier session " + source + ": the fix was pinning " + secret
		case "push-locator":
			feedback = "[memory] earlier session " + source + " failed the same way and resolved it; open it with read_thread(\"" + source + "\")"
		}
		if err := e.RegisterLifecycleHook(&platformHook{id: "memory-push", events: []LifecycleEvent{LifecycleAfterToolCall},
			fn: func(_ context.Context, r LifecycleRequest) (LifecycleResult, error) {
				return LifecycleResult{Decision: HookContinue, Feedback: feedback}, nil
			}}); err != nil {
			t.Fatal(err)
		}
		args, _ := json.Marshal(map[string]any{"command": "false"})
		calls := []protocol.ToolCall{{ID: "b1", Name: "bash", Arguments: args}}
		callID = "b1"
		if mode == "push-locator" {
			read, _ := json.Marshal(map[string]any{"id": source})
			calls = append(calls, protocol.ToolCall{ID: "t1", Name: "read_thread", Arguments: read})
			callID = "t1"
		}
		reader = run("reader", "done", calls...)
	}
	msgs, err := e.store.MessagesBefore(ctx, reader, -1, 500)
	if err != nil {
		t.Fatal(err)
	}
	copied := false
	for _, row := range msgs {
		var m protocol.Message
		if err := json.Unmarshal(row.JSON, &m); err != nil {
			t.Fatal(err)
		}
		copied = copied || (m.Role == "tool" && m.ToolCallID == callID && strings.Contains(m.Content, secret))
	}
	if !copied {
		t.Fatalf("fixture: the reader's %s row does not hold the source's marker", mode)
	}
	rev, err := e.RevokeSource(ctx, SourceSession, source, "probe_withdrawal")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.store.Projection(ctx, reader)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("reader: fenced=%v withheld=%v isolated=%q", slices.Contains(rev.Sessions, reader), p.Withheld, p.Isolated)
	reached := slices.Contains(rev.Sessions, reader) || len(p.Withheld) > 0 || p.Isolated != ""
	if _, err := e.DeleteSession(ctx, source, WorktreeCleanup{}); err != nil {
		t.Fatal(err)
	}
	return reached, textAtRest(t, e.store.Path(), secret)
}
