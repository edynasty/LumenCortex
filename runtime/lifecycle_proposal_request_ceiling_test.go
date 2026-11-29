package runtime

import (
	"context"
	"testing"

	"github.com/edynasty/LumenCortex/config"
)

// Approval later cannot grant a worker more requests than the original hard
// ceiling. This deliberately does not assume how the remaining budget is split.
func TestDeferredWorkerCannotExceedProposingRequestCeiling(t *testing.T) {
	useGlobalConfig(t, catalogWithAgents(delegationAgents))
	root, _ := taskRepo(t)
	e, s := openTaskEngine(t, root)
	parent := newParentSession(t, e, &scriptedParent{call: call("start", "start_task", `{"objective":"CHILD: check the file","agent":"fixer"}`)})
	ctx := context.Background()
	_, err := s.Start(ctx, parent, AgentOptions{
		Input: "propose the check", Interactive: true, Delegation: DelegationPropose,
		MaxSteps: 4, Budget: &config.Budget{MaxModelRequests: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	waitInactive(t, s, parent)
	if tasks := taskStateOf(t, e, parent).Tasks; len(tasks) != 1 || tasks[0].State != "proposed" {
		t.Fatalf("expected a proposal before the parent hit its budget: %v", tasks)
	}
	s.Close()
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, rs := openTaskEngine(t, root)
	defer reopened.Close()
	defer rs.Close()
	worker := &workerFake{}
	bindRef(reopened, "b62", worker)
	task, err := rs.StartProposedTask(ctx, parent, "t1")
	if err != nil {
		t.Fatalf("starting the recorded proposal: %v", err)
	}
	waitInactive(t, rs, task.SessionID)
	worker.mu.Lock()
	defer worker.mu.Unlock()
	if n := len(worker.requests); n > 1 {
		t.Fatalf("approval after reopen exceeded the proposing request ceiling: worker sent %d requests, original ceiling 1", n)
	}
}
