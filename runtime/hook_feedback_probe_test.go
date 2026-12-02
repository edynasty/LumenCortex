package runtime

// Cognitive Evolution hook probe (06 §3, experiments/HOOK-PROBE): what an AfterToolCall feedback does
// to the rest of the run. An attention push rides on this seam (04 §4.1), so each consequence is pinned
// against the real Engine, Agent Loop and Session Store with a scripted provider. HOOK-WF-1/2 were found
// by this probe (red output in HOOK-PROBE/red.txt) and are regressions here.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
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

	// H-HOOK-3: the workflow observes the tool's result, not the hook's feedback. Recorded as findings,
	// not hidden: the probe reports what the Engine does today.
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
