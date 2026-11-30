package runtime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

// Wait for the recorded absolute deadline, not for an artificial SQL timestamp.
// The existing interruption is resumable before expiry; denying a new command
// must not rewrite the original terminal cause or create a new generation.
func TestHostResumeExpiredNativeChildSendsNothing(t *testing.T) {
	ctx := context.Background()
	root, _ := taskRepo(t)
	e, runs := openTaskEngine(t, root)
	defer func() { runs.Close(); _ = e.Close() }()
	p := &executionRetryProvider{responses: []protocol.ProviderResponse{toolCallResponse("read", "list_dir", `{"path":"."}`)}}
	parent := newParentSession(t, e, p)
	deadline := time.Now().Add(3 * time.Second).UTC().Truncate(time.Millisecond)
	ctrl := subagentController{supervisor: runs, parentID: parent, parentOpts: AgentOptions{MaxSteps: 1, Deadline: &deadline}}
	child := recoveryReadChild(t, &ctrl, "list the workspace")
	waitInactive(t, runs, child)
	before, err := e.store.Get(ctx, child)
	if err != nil || before.Status != "interrupted" || sessionErrorFields(t, e, child)["kind"] != "max_steps" || p.requests != 1 {
		t.Fatalf("expected a resumable first run, got %s, %s, %d dispatches: %v", before.Status, before.Error, p.requests, err)
	}
	marks, err := e.store.TaskNotifications(ctx, parent)
	if err != nil || len(marks) != 1 {
		t.Fatalf("expected one terminal notice before expiry: %+v, %v", marks, err)
	}
	cmd := ChildRecoveryCommand{CommandID: "expired", Action: ChildResume, ParentID: parent, ChildID: child, RunID: before.CurrentRunID, Epoch: before.RunEpoch}
	runs.Close()
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	e, runs = openTaskEngine(t, root)
	never := &recordingProvider{final: "expired work ran"}
	bindRef(e, "b0", never)
	launch, err := e.store.ChildLaunch(ctx, child)
	if err != nil || launch == nil || launch.Deadline == nil || !launch.Deadline.Equal(deadline) {
		t.Fatalf("absolute deadline changed across reopen: %+v, %v", launch, err)
	}
	expires, cancel := context.WithDeadline(ctx, *launch.Deadline)
	defer cancel()
	<-expires.Done()
	// The caller has not expired. Only the child's immutable contract has.
	got, err := runs.RecoverNativeChild(ctx, cmd)
	if !errors.Is(err, context.DeadlineExceeded) || got != (ChildRecoveryResult{}) {
		t.Fatalf("expired child returned %+v, error %v", got, err)
	}
	after, err := e.store.Get(ctx, child)
	if err != nil || after.CurrentRunID != before.CurrentRunID || after.RunEpoch != before.RunEpoch || after.Status != before.Status || string(after.Error) != string(before.Error) {
		t.Fatalf("expiry replaced the old terminal: %+v, %v", after, err)
	}
	if _, found, err := e.store.ChildCommandResult(ctx, cmd); err != nil || found {
		t.Fatalf("refusal committed a recovery command: found=%t, err=%v", found, err)
	}
	if next, err := e.store.TaskNotifications(ctx, parent); err != nil || !reflect.DeepEqual(next, marks) {
		t.Fatalf("expiry created or changed a notice: %+v, %v", next, err)
	}
	if len(never.requests) != 0 || runs.Active(child) || len(envelopeRows(t, e, child)) != 1 {
		t.Fatal("expired recovery started work or admitted a request")
	}
}

// The Host can change the global budget or use ordinary Start options, but
// neither is a grant to replenish or widen a native child's recovery contract.
func TestHostResumeRetainsDeadlineEvalAndRemainingRequests(t *testing.T) {
	ctx := context.Background()
	useGlobalConfig(t, withExecutionBudget(`{"maxModelRequests":3}`))
	root, _ := taskRepo(t)
	e, runs := openTaskEngine(t, root)
	defer func() { runs.Close(); _ = e.Close() }()
	hold := &lifecycleProvider{entered: make(chan struct{})}
	parent := newParentSession(t, e, hold)
	deadline := time.Now().UTC().Add(time.Minute).Truncate(time.Millisecond)
	ctrl := subagentController{supervisor: runs, parentID: parent, parentOpts: AgentOptions{Deadline: &deadline}}
	child := recoveryReadChild(t, &ctrl, "inspect the workspace")
	awaitLifecycle(t, hold.entered)
	if !runs.Cancel(child) {
		t.Fatal("could not stop the child in its first admitted request")
	}
	waitInactive(t, runs, child)
	launch, err := e.store.ChildLaunch(ctx, child)
	if err != nil || launch == nil || launch.Budget.MaxModelRequests != 3 || launch.EvalEnabled || launch.Deadline == nil || !launch.Deadline.Equal(deadline) {
		t.Fatalf("original execution limits: %+v, %v", launch, err)
	}
	old, err := e.store.Get(ctx, child)
	if err != nil || old.Status != "interrupted" || hold.calls.Load() != 1 || len(envelopeRows(t, e, child)) != 1 {
		t.Fatalf("original run: %s, %v", old.Status, err)
	}
	runs.Close()
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	dir, err := config.GlobalDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, config.FileName), []byte(withExecutionBudget(`{"maxModelRequests":12}`)), 0600); err != nil {
		t.Fatal(err)
	}
	e, runs = openTaskEngine(t, root)
	p := &exitProvider{fn: func(callCtx context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if d, ok := callCtx.Deadline(); !ok || d.After(deadline) {
			t.Errorf("request %d outlives its reserved deadline: %v", n, d)
		}
		for _, spec := range req.Tools {
			if spec.Name == "eval" || strings.HasPrefix(spec.Name, "eval_") {
				t.Errorf("request %d gained %s", n, spec.Name)
			}
		}
		if n > 2 {
			return finalResponse("budget overrun"), nil
		}
		return toolCallResponse(fmt.Sprintf("list-%d", n), "list_dir", `{"path":"."}`), nil
	}}
	bindRef(e, "b0", p)
	later := deadline.Add(time.Hour)
	if _, err := runs.Start(ctx, child, AgentOptions{Deadline: &later, Budget: &config.Budget{MaxModelRequests: 12}, EvalEnabled: true}); !errors.Is(err, ErrChildLaunchContract) || p.n != 0 {
		t.Fatalf("ordinary Host options widened an interrupted child: calls=%d, err=%v", p.n, err)
	}
	caller, cancel := context.WithDeadline(ctx, later)
	defer cancel()
	cmd := ChildRecoveryCommand{CommandID: "bounded", Action: ChildResume, ParentID: parent, ChildID: child, RunID: old.CurrentRunID, Epoch: old.RunEpoch}
	r, err := runs.RecoverNativeChild(caller, cmd)
	if err != nil || r.SessionID != child || r.Epoch != old.RunEpoch+1 || r.FaultDebit {
		t.Fatalf("bounded resume: %+v, %v", r, err)
	}
	waitInactive(t, runs, child)
	state, err := e.store.Get(ctx, child)
	if err != nil || state.Status != "interrupted" || sessionErrorFields(t, e, child)["kind"] != agent.KindBudgetModelRequests || p.n != 2 || len(envelopeRows(t, e, child)) != 3 {
		t.Fatalf("expected only the two remaining dispatches, then a budget interruption: %s, %s, calls=%d, %v", state.Status, state.Error, p.n, err)
	}
	cmd.CommandID, cmd.RunID, cmd.Epoch = "spent", r.RunID, r.Epoch
	if _, err := runs.RecoverNativeChild(caller, cmd); !errors.Is(err, session.ErrRecoveryLimit) || p.n != 2 {
		t.Fatalf("exhausted contract restarted: calls=%d, err=%v", p.n, err)
	}
	if next, err := e.store.ChildLaunch(ctx, child); err != nil || !reflect.DeepEqual(next, launch) {
		t.Fatalf("the Host changed the original launch contract: %+v, %v", next, err)
	}
}
