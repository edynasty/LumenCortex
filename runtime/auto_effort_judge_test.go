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
