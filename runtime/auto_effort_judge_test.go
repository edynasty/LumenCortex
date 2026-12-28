package runtime

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/protocol"
)

// countingJudge answers "low" and counts the requests it receives. With a planned output it also reports the
// output its effort needs, as a legacy budget provider does.
type countingJudge struct {
	calls atomic.Int32
}

func (j *countingJudge) Model() string { return "judge" }

func (j *countingJudge) Complete(context.Context, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	j.calls.Add(1)
	return protocol.ProviderResponse{Message: protocol.Message{Content: `{"level":"low"}`}, FinishReason: "stop"}, nil
}

type plannedJudge struct {
	countingJudge
	planned int
}

func (j *plannedJudge) MinimumOutputForEffort(string) (int, bool) { return j.planned, true }

// resolveJudgeFor resolves one auto effort with judge and returns its decision, the judge's calls, and the
// judge envelopes the session stored.
func resolveJudgeFor(t *testing.T, judge protocol.Provider, model config.ResolvedModel, budget config.Budget) (agent.Decision, int32, int) {
	t.Helper()
	e := openTestEngine(t)
	handle := newTestSession(t, e, "explain the transaction path")
	e.providerFactory = func(config.ResolvedModel) (protocol.Provider, error) { return judge, nil }
	model.Ref = "p/judge"
	plan := &autoPlan{max: config.EffortHigh, timeout: time.Second, judge: model}
	resolved, err := e.resolveAutoEffort(context.Background(), handle.ID, "run-judge", "explain the transaction path", plan, budget, false)
	if err != nil {
		t.Fatal(err)
	}
	return resolved.decision, judgeCalls(judge), len(storedEnvelopes(t, e, handle.ID))
}

func judgeCalls(p protocol.Provider) int32 {
	switch j := p.(type) {
	case *countingJudge:
		return j.calls.Load()
	case *plannedJudge:
		return j.calls.Load()
	}
	return 0
}

// A run with a numeric budget is not metered against a judge request, so no judge request is sent and the
// heuristic decides with the reason recorded.
func TestAutoEffortJudgeSkippedUnderRunBudget(t *testing.T) {
	for name, budget := range map[string]config.Budget{
		"model requests": {MaxModelRequests: 4},
		"tokens":         {TokenBudget: 50000},
		"cost":           {CostLimitUSD: 1},
	} {
		t.Run(name, func(t *testing.T) {
			judge := &countingJudge{}
			decision, calls, envelopes := resolveJudgeFor(t, judge, config.ResolvedModel{}, budget)
			if calls != 0 || envelopes != 0 {
				t.Fatalf("the judge was called %d times with %d envelopes under a run budget", calls, envelopes)
			}
			if !strings.Contains(string(decision.Output)+string(decision.Inputs), agent.AutoFallbackRunBudget) {
				t.Fatalf("decision does not record %s: %s", agent.AutoFallbackRunBudget, decision.Output)
			}
		})
	}
}

// Without a numeric run budget the judge is called once, as before.
func TestAutoEffortJudgeUnchangedWithoutRunBudget(t *testing.T) {
	judge := &countingJudge{}
	_, calls, envelopes := resolveJudgeFor(t, judge, config.ResolvedModel{}, config.Budget{MaxToolCalls: 3})
	if calls != 1 || envelopes != 1 {
		t.Fatalf("the judge was called %d times with %d envelopes, want 1 and 1", calls, envelopes)
	}
}

func TestAutoEffortWorkUnitAdmission(t *testing.T) {
	const units = `[{"id":"fix","goal":"verify rollback"}]`
	wrapper := func(allow, when string) AgentOptions {
		return AgentOptions{Cognition: CognitionEnabled, Policy: "full", Workflow: []byte(`{"id":"wf","actions":{"verify":{
			"terminal":true,"allowedTools":` + allow + `,"outcomes":[{"when":` + when + `,"set":{"ok":true}}],"completeWhen":{"fact":"ok"}}}}`)}
	}
	for _, start := range []string{"ordinary", "host"} {
		for _, tc := range []struct {
			name         string
			opts         AgentOptions
			status, kind string
			calls        int32
		}{
			{"denied", AgentOptions{WorkUnits: []byte(units), ToolDenylist: []string{"work_unit_update"}}, agent.StatusFailed, agent.KindConfig, 0},
			{"terminal", AgentOptions{WorkUnits: []byte(units), Workflow: []byte(`{"id":"wf","actions":{"work":{"terminal":true,"allowedTools":[],"completeWhen":false}}}`)}, agent.StatusFailed, agent.KindConfig, 0},
			{"conversation", AgentOptions{WorkUnits: []byte(units), Interactive: true, ToolDenylist: []string{"work_unit_update"}}, agent.StatusCompleted, "", 1},
			{"approval without units", AgentOptions{Workflow: []byte(humanGateWorkflow)}, agent.StatusWaitingGate, agent.KindWorkflowGate, 0},
			{"approval before verification", AgentOptions{Workflow: []byte(humanGateWorkflow), Verification: &VerificationOptions{RequireIndependent: true}}, agent.StatusWaitingGate, agent.KindWorkflowGate, 0},
			{"no semantic source", AgentOptions{Verification: &VerificationOptions{RequireSemantic: true}}, agent.StatusFailed, agent.KindConfig, 0},
			{"no independent source", AgentOptions{Verification: &VerificationOptions{RequireIndependent: true, Review: true}, Review: &ReviewOptions{Enabled: false}}, agent.StatusFailed, agent.KindConfig, 0},
			{"unavailable evidence", AgentOptions{Policy: "read-only", Workflow: []byte(strings.Replace(probeWorkflow, `["bash"]`, `["read_file","bash"]`, 1))}, agent.StatusFailed, agent.KindConfig, 0},
			{"unrelated evidence", AgentOptions{Policy: "read-only", Workflow: []byte(`{"id":"wf","actions":{"verify":{"terminal":true,
				"outcomes":[{"when":{"tool":"read_file"},"set":{"inspected":true}},{"when":{"tool":"bash","ok":true},"set":{"passed":true}}],
				"completeWhen":{"fact":"passed"}}}}`)}, agent.StatusFailed, agent.KindConfig, 0},
			{"gateway without methods", wrapper(`["use_extension","read_file"]`, `{"tool":"use_extension","ok":true}`), agent.StatusFailed, agent.KindConfig, 0},
			{"only gateway", wrapper(`["use_extension"]`, `{"ok":true}`), agent.StatusFailed, agent.KindConfig, 0},
			{"replay wrapper", wrapper(`["apply_experience","read_file"]`, `{"tool":"apply_experience","ok":true}`), agent.StatusFailed, agent.KindConfig, 0},
			{"only replay", wrapper(`["apply_experience"]`, `{"ok":true}`), agent.StatusFailed, agent.KindConfig, 0},
			{"report only", AgentOptions{Workflow: []byte(`{"id":"wf","actions":{"report":{"terminal":true,"allowedTools":[]}}}`)}, agent.StatusCompleted, "", 1},
		} {
			t.Run(start+"/"+tc.name, func(t *testing.T) {
				e := openTestEngine(t)
				main, judge := &answering{final: "noted"}, &countingJudge{}
				bindRef(e, "b0", main)
				bindRef(e, "b1", judge)
				useGlobalConfig(t, autoConfig("test/b0", "test/b1", "high", ""))
				opts := tc.opts
				if opts.Cognition == CognitionEnabled {
					if err := e.EnableCognition(t.Context()); err != nil {
						t.Fatal(err)
					}
				}
				id := newTestSession(t, e, "explain the rollback path").ID
				opts.Effort, opts.MaxSteps = config.EffortAuto, 2
				var got HostRunSettlement
				if start == "host" {
					sup, err := NewRunSupervisor(e)
					if err != nil {
						t.Fatal(err)
					}
					defer sup.Close()
					settled := make(chan HostRunSettlement, 1)
					if _, err := sup.StartHostRun(t.Context(), id, opts, nil, nil, func(s HostRunSettlement) { settled <- s }); err != nil {
						t.Fatal(err)
					}
					select {
					case got = <-settled:
					case <-time.After(10 * time.Second):
						t.Fatal("host run did not settle")
					}
				} else {
					r, err := e.RunAgent(t.Context(), id, opts)
					if r.Status == "" || (err != nil) != (tc.status == agent.StatusFailed) {
						t.Fatalf("result=%+v err=%v", r, err)
					}
					got = HostRunSettlement{Status: r.Status, Kind: r.ExitKind}
				}
				if got.Status != tc.status || got.Kind != tc.kind || main.calls.Load() != tc.calls || judge.calls.Load() != tc.calls {
					t.Fatalf("settled=%+v main=%d judge=%d", got, main.calls.Load(), judge.calls.Load())
				}
				if tc.calls == 0 && len(storedEnvelopes(t, e, id)) != 0 {
					t.Fatal("blocked run admitted a model request")
				}
			})
		}
	}
}

// A judge whose model cannot take the judge's output is skipped before any request, with its reason recorded.
func TestAutoEffortJudgeSkippedWhenOutputCannotFit(t *testing.T) {
	t.Run("configured limit below the judge output", func(t *testing.T) {
		judge := &countingJudge{}
		decision, calls, envelopes := resolveJudgeFor(t, judge, config.ResolvedModel{OutputSet: true, Output: 32}, config.Budget{})
		if calls != 0 || envelopes != 0 || !strings.Contains(string(decision.Output)+string(decision.Inputs), agent.AutoFallbackOutputLimit) {
			t.Fatalf("calls=%d envelopes=%d decision=%s", calls, envelopes, decision.Output)
		}
	})
	t.Run("legacy effort needing more output than the judge", func(t *testing.T) {
		judge := &plannedJudge{planned: 9216}
		decision, calls, envelopes := resolveJudgeFor(t, judge, config.ResolvedModel{}, config.Budget{})
		if calls != 0 || envelopes != 0 || !strings.Contains(string(decision.Output)+string(decision.Inputs), agent.AutoFallbackOutputLimit) {
			t.Fatalf("calls=%d envelopes=%d decision=%s", calls, envelopes, decision.Output)
		}
	})
}
