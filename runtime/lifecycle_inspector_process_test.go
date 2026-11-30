package runtime

import (
	"context"
	"errors"
	"testing"
)

// A completed child stays completed; even this no-op cannot bypass a held Run lock.
func TestSR03InspectorProcesses(t *testing.T) {
	t.Run("SI18 completed child is closed with no model call and no new state", func(t *testing.T) {
		ctx := context.Background()
		root, _ := taskRepo(t)
		e, s := openTaskEngine(t, root)
		defer e.Close()
		defer s.Close()
		p := &recordingProvider{final: "done"}
		parent := newParentSession(t, e, p)
		ctrl := subagentController{supervisor: s, parentID: parent}
		res, err := ctrl.Spawn(ctx, "check the file", "", "")
		if err != nil {
			t.Fatal(err)
		}
		child := res.(SubagentNode).SessionID
		waitInactive(t, s, child)
		row, err := e.store.Get(ctx, child)
		if err != nil || row.Status != "completed" {
			t.Fatalf("child status = %q (%v), want completed", row.Status, err)
		}
		calls := len(p.requests)
		cmd := ChildInspectionCommand{CommandID: "cmd-closed", RunID: row.CurrentRunID, RunEpoch: row.RunEpoch, ExecutionID: "ex-none"}
		got, err := e.InspectNativeChildEffect(ctx, parent, child, cmd)
		if err != nil || got.Decision != "closed" || got.Reason != "child_completed" || got.Observation != "closed" {
			t.Fatalf("completed child = %+v (%v), want a closed no-op", got, err)
		}
		if len(p.requests) != calls {
			t.Fatalf("closing a completed child made %d provider calls", len(p.requests)-calls)
		}
		after, err := e.store.Get(ctx, child)
		if err != nil || after.Status != "completed" || after.CurrentRunID != row.CurrentRunID || after.RunEpoch != row.RunEpoch {
			t.Fatalf("closing a completed child changed it: %+v (%v)", after, err)
		}
	})

	t.Run("closed child still requires a free run lock", func(t *testing.T) {
		ctx := context.Background()
		root, _ := taskRepo(t)
		e, s := openTaskEngine(t, root)
		defer e.Close()
		defer s.Close()
		p := &recordingProvider{final: "done"}
		parent := newParentSession(t, e, p)
		ctrl := subagentController{supervisor: s, parentID: parent}
		res, err := ctrl.Spawn(ctx, "check the file", "", "")
		if err != nil {
			t.Fatal(err)
		}
		child := res.(SubagentNode).SessionID
		waitInactive(t, s, child)
		row, err := e.store.Get(ctx, child)
		if err != nil {
			t.Fatal(err)
		}
		held, err := e.acquireRun(ctx, child)
		if err != nil {
			t.Fatal(err)
		}
		peer := openEngineAt(t, root)
		defer peer.Close()
		cmd := ChildInspectionCommand{CommandID: "cmd-held", RunID: row.CurrentRunID, RunEpoch: row.RunEpoch, ExecutionID: "ex-none"}
		if _, err := peer.InspectNativeChildEffect(ctx, parent, child, cmd); !errors.Is(err, ErrRunHeld) {
			t.Fatalf("a second engine inspected a held child: %v, want ErrRunHeld", err)
		}
		if err := held.Release(); err != nil {
			t.Fatal(err)
		}
		if got, err := peer.InspectNativeChildEffect(ctx, parent, child, cmd); err != nil || got.Decision != "closed" {
			t.Fatalf("after release = %+v (%v), want the closed no-op", got, err)
		}
	})

	t.Run("binding refuses a worktree the child does not own", func(t *testing.T) {
		ctx := context.Background()
		root, _ := taskRepo(t)
		e, s := openTaskEngine(t, root)
		defer e.Close()
		defer s.Close()
		p := &recordingProvider{final: "done"}
		parent := newParentSession(t, e, p)
		ctrl := subagentController{supervisor: s, parentID: parent}
		res, err := ctrl.Spawn(ctx, "check the file", "", "")
		if err != nil {
			t.Fatal(err)
		}
		child := res.(SubagentNode).SessionID
		waitInactive(t, s, child)
		launch, err := e.store.ChildLaunch(ctx, child)
		if err != nil || launch == nil {
			t.Fatalf("launch = %+v (%v)", launch, err)
		}
		forged := *launch
		forged.Workspace.Kind = RuntimeWorktree
		forged.Workspace.Path = e.workspace
		forged.Workspace.Owner = parent
		if _, err := e.inspectionService(ctx, child, &forged); !errors.Is(err, ErrInspectionBinding) {
			t.Fatalf("a non-owned worktree was bound: %v", err)
		}
	})
}
