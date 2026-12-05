package runtime

import (
	"context"
	"testing"
	"time"
)

func TestHostSubtreeStopsSelectedChildOfIdleParent(t *testing.T) {
	useGlobalConfig(t, withConcurrency(4, 3))
	e, err := Open(Options{Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	sup, err := NewRunSupervisor(e)
	if err != nil {
		t.Fatal(err)
	}
	defer sup.Close()
	started := make(chan struct{})
	root := newParentSession(t, e, &multiBlockingProvider{started: started})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	controller := &subagentController{supervisor: sup, parentID: root}
	first, err := controller.Spawn(ctx, "first child", "", "")
	if err != nil {
		t.Fatal(err)
	}
	second, err := controller.Spawn(ctx, "second child", "", "")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	rows, more, err := sup.PreviewHostSubtree(ctx, root, 10)
	if err != nil || more || len(rows) != 2 || sup.Active(root) {
		t.Fatalf("idle-parent preview %+v, more=%v err=%v", rows, more, err)
	}
	var target HostStopTarget
	for _, row := range rows {
		if row.State != HostStopLocal || row.Epoch < 1 || row.RunID == "" {
			t.Fatalf("preview row %+v", row)
		}
		if row.SessionID == first.(SubagentNode).SessionID {
			target = row.HostStopTarget
		}
	}
	wrong := target
	wrong.Epoch++
	stale := sup.ApplyHostSubtree(rows, []HostStopTarget{wrong})
	for _, row := range stale {
		if row.State == HostStopRequested {
			t.Fatalf("stale epoch stopped %+v", row)
		}
	}
	out := sup.ApplyHostSubtree(rows, []HostStopTarget{target})
	states := make(map[string]string, len(out))
	for _, row := range out {
		states[row.SessionID] = row.State
	}
	other := second.(SubagentNode).SessionID
	if states[target.SessionID] != HostStopRequested || states[other] != HostStopUnlisted || !sup.Active(other) {
		t.Fatalf("selected=%+v, outcome=%+v", target, out)
	}
}

// HP1C-ACC-OBS-02 (HP1-F03): a child whose generation changed between the preview and the apply is
// reported stale and its successor keeps running, while an unchanged target of the same apply is still
// stopped. ApplyHostSubtree compares each selected target with the generation the supervisor holds now,
// under its lock; the preview alone is not proof of what is running.
func TestHostSubtreeApplyRefusesAGenerationChangedAfterPreview(t *testing.T) {
	e, err := Open(Options{Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	sup, err := NewRunSupervisor(e)
	if err != nil {
		t.Fatal(err)
	}
	defer sup.Close()

	var successorStopped, sameStopped bool
	successor := &managedRun{runID: "run-successor", epoch: 2, done: make(chan struct{}),
		stop: func(error) { successorStopped = true }}
	same := &managedRun{runID: "run-same", epoch: 5, done: make(chan struct{}),
		stop: func(error) { sameStopped = true }}
	// The preview observed generation 1 of child-changed; the supervisor now holds its successor.
	preview := []HostStopView{
		{HostStopTarget{"child-changed", "run-previewed", 1}, HostStopLocal},
		{HostStopTarget{"child-same", "run-same", 5}, HostStopLocal},
	}
	sup.mu.Lock()
	sup.runs["child-changed"] = successor
	sup.runs["child-same"] = same
	sup.mu.Unlock()
	defer func() {
		sup.mu.Lock()
		delete(sup.runs, "child-changed")
		delete(sup.runs, "child-same")
		sup.mu.Unlock()
	}()

	out := sup.ApplyHostSubtree(preview, []HostStopTarget{
		{"child-changed", "run-previewed", 1},
		{"child-same", "run-same", 5},
	})
	got := map[string]string{}
	for _, v := range out {
		got[v.SessionID] = v.State
	}
	if got["child-changed"] != HostStopStale || successorStopped {
		t.Errorf("changed generation: state=%q successorStopped=%v; want %q and not stopped", got["child-changed"], successorStopped, HostStopStale)
	}
	sup.mu.Lock()
	successorRequested := successor.cancelRequested || successor.hostCancelled
	sup.mu.Unlock()
	if successorRequested {
		t.Error("the successor was marked for cancellation")
	}
	if got["child-same"] != HostStopRequested || !sameStopped {
		t.Errorf("unchanged generation: state=%q stopped=%v; want %q and stopped", got["child-same"], sameStopped, HostStopRequested)
	}
}
