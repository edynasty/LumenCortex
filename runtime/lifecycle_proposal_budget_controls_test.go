package runtime

import (
	"context"
	"math"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/agent"
)

// withExecutionBudget is the proposal catalog with a global execution budget, which bounds every run of the process.
func withExecutionBudget(budget string) string {
	return `{"execution":{"budget":` + budget + `},` + strings.TrimPrefix(catalogWithAgents(delegationAgents), "{")
}

// A current, tighter child budget wins over the proposal's recorded ceiling: the deferred worker sends exactly one request
// and its refusal is persisted as a budget interruption.
func TestDeferredBudgetHonorsTighterCurrentChildLimit(t *testing.T) {
	useGlobalConfig(t, catalogWithAgents(delegationAgents))
	ctx := context.Background()
	root, _ := taskRepo(t)
	e, s := openTaskEngine(t, root)
	parent := newParentSession(t, e, &scriptedParent{call: call("start", "start_task", `{"objective":"CHILD: check the file","agent":"fixer"}`)})
	if _, err := s.Start(ctx, parent, AgentOptions{
		Input: "propose the check", Interactive: true, Delegation: DelegationPropose,
		MaxSteps: 4, Budget: &config.Budget{MaxModelRequests: 3},
	}); err != nil {
		t.Fatal(err)
	}
	waitInactive(t, s, parent)
	s.Close()
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, rs := openTaskEngine(t, root)
	defer reopened.Close()
	defer rs.Close()
	useGlobalConfig(t, withExecutionBudget(`{"maxModelRequests":1}`))
	worker := &workerFake{}
	bindRef(reopened, "b62", worker)
	task, err := rs.StartProposedTask(ctx, parent, "t1")
	if err != nil {
		t.Fatalf("starting the recorded proposal: %v", err)
	}
	waitInactive(t, rs, task.SessionID)
	worker.mu.Lock()
	sent := len(worker.requests)
	worker.mu.Unlock()
	if sent != 1 {
		t.Fatalf("worker sent %d requests, the tighter current limit allows 1", sent)
	}
	row, err := reopened.store.Get(ctx, task.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != "interrupted" || !strings.Contains(string(row.Error), agent.KindBudgetModelRequests) {
		t.Fatalf("child after the budget refusal: status %q error %s, want interrupted by %s", row.Status, row.Error, agent.KindBudgetModelRequests)
	}
}

// A recorded ceiling intersects with the current budget field by field: the tighter positive limit wins, zero is no
// limit, and neither input is changed.
func TestProposalBudgetIntersectsLimits(t *testing.T) {
	ceiling := config.Budget{MaxModelRequests: 1, MaxToolCalls: 8, TokenBudget: 3000, CostLimitUSD: 1.25}
	current := config.Budget{MaxModelRequests: 3, MaxToolCalls: 2, CostWarningUSD: 0.5}
	ceilingBefore, currentBefore := ceiling, current
	want := config.Budget{MaxModelRequests: 1, MaxToolCalls: 2, TokenBudget: 3000, CostWarningUSD: 0.5, CostLimitUSD: 1.25}
	if got := intersectProposalBudget(current, ceiling); got != want {
		t.Fatalf("intersection = %+v, want %+v", got, want)
	}
	if ceiling != ceilingBefore || current != currentBefore {
		t.Fatal("the intersection changed one of its inputs")
	}
	if got := intersectProposalBudget(config.Budget{}, config.Budget{}); got != (config.Budget{}) {
		t.Fatalf("no limits on either side = %+v, want no limits", got)
	}
	if validProposalBudget(config.Budget{MaxToolCalls: -1}) || validProposalBudget(config.Budget{CostLimitUSD: math.NaN()}) || validProposalBudget(config.Budget{CostWarningUSD: math.Inf(1)}) {
		t.Fatal("a malformed recorded budget was accepted")
	}
}
