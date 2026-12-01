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
