package runtime

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// The user's later approval is not a new grant of time. A proposal must keep
// the original absolute deadline even if the proposing Engine has been closed.
func TestProposalKeepsAbsoluteDeadlineAcrossReopen(t *testing.T) {
	useGlobalConfig(t, catalogWithAgents(delegationAgents))
	ctx := context.Background()
	root, _ := taskRepo(t)
	engine, supervisor := openTaskEngine(t, root)
	p := &scriptedParent{call: call("start", "start_task", `{"objective":"CHILD: check the file","agent":"fixer"}`)}
	parent := newParentSession(t, engine, p)
	deadline := time.Now().UTC().Add(time.Hour).Truncate(time.Millisecond)
	_, err := supervisor.Start(ctx, parent, AgentOptions{
		Input: "propose the check", Interactive: true, Delegation: DelegationPropose,
		Deadline: &deadline, MaxSteps: 4,
	})
	if err != nil {
		t.Fatal(err)
	}
	waitInactive(t, supervisor, parent)
	supervisor.Close()
	if err := engine.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, rs := openTaskEngine(t, root)
	defer reopened.Close()
	defer rs.Close()
	tasks := taskStateOf(t, reopened, parent).Tasks
	if len(tasks) != 1 || tasks[0].Bounds == nil || tasks[0].SessionID != "" {
		t.Fatalf("expected one unstarted proposal with bounds: %v", tasks)
	}
	raw, err := json.Marshal(tasks[0].Bounds)
	if err != nil {
		t.Fatal(err)
	}
	var recorded struct {
		Deadline *time.Time `json:"deadline"`
	}
	if err := json.Unmarshal(raw, &recorded); err != nil {
		t.Fatal(err)
	}
	if recorded.Deadline == nil || !recorded.Deadline.Equal(deadline) {
		t.Fatalf("proposal lost its original absolute deadline after reopen: got %v, want %v", recorded.Deadline, deadline)
	}
}
