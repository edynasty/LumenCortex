package backend

import (
	"context"
	"testing"

	lcx "github.com/edynasty/LumenCortex/runtime"
)

// SR-09: Desktop must unify child execution entry guards across backend and UI:
//   - ControlHub(retry) and ControlHub(start) on a real child session must be refused up front with
//     code "child_requires_parent" (zero side effects, zero additional model calls).
//   - Parent-initiated StartProposedTask and child CancelSubtree remain fully functional.
func TestSR09_ControlHubRefusesDirectChildRetryAndStart(t *testing.T) {
	workspace := setupGitWorkspace(t)
	provider := &taskProvider{}
	r := openChecksWorkspace(t, workspace, provider.serve)
	trustOpen(t, r)
	ctx := context.Background()

	parent, err := r.CreateSession(ctx, "parent delegates one task")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.ContinueAgent(ctx, parent.ID, "propose a task", AgentConfig{
		Policy: "read-only", MaxSteps: 4, Delegation: "propose",
	}); err != nil {
		t.Fatal(err)
	}
	waitSessionsIdle(t, r, parent.ID)

	info, err := r.TaskState(ctx, parent.ID)
	if err != nil || len(info.State.Tasks) != 1 {
		t.Fatalf("expected 1 proposed task: %+v %v", info.State.Tasks, err)
	}
	// Legitimate parent-initiated proposal start works.
	started, err := r.StartProposedTask(ctx, parent.ID, info.State.Tasks[0].ID)
	if err != nil || started.SessionID == "" {
		t.Fatalf("StartProposedTask: %+v %v", started, err)
	}
	childID := started.SessionID
	waitSessionsIdle(t, r, childID)

	requestsAfterProposal := provider.childRequests.Load()
	if requestsAfterProposal == 0 {
		t.Fatal("child never ran during proposal start")
	}

	for _, tc := range []struct {
		name string
		verb string
	}{
		{"child retry", lcx.HubVerbRetry},
		{"child start", lcx.HubVerbStart},
	} {
		t.Run(tc.name, func(t *testing.T) {
			outcome, err := r.ControlHub(ctx, HubCommand{
				SessionID: childID,
				CommandID: "sr09-" + tc.verb,
				Verb:      tc.verb,
			})
			if err != nil {
				t.Fatalf("ControlHub(%s) returned error: %v", tc.verb, err)
			}
			if outcome.Status != lcx.HubRejected || outcome.Code != "child_requires_parent" {
				t.Fatalf("ControlHub(%s) = %+v, want rejected child_requires_parent", tc.verb, outcome)
			}
		})
	}
	if got := provider.childRequests.Load(); got != requestsAfterProposal {
		t.Fatalf("refused child commands triggered extra model requests: %d -> %d", requestsAfterProposal, got)
	}
}
