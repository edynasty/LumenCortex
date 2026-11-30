package runtime

import (
	"context"
	"errors"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
)

// The Host entry points refuse a session that is not a native child of the named parent, before any read of the workspace.
func TestSR03InspectorEngineRefusesBeforeObservation(t *testing.T) {
	ctx := context.Background()
	root, _ := taskRepo(t)
	e, s := openTaskEngine(t, root)
	defer e.Close()
	defer s.Close()
	parent := newParentSession(t, e, &scriptedParent{})
	cmd := ChildInspectionCommand{CommandID: "cmd-sdk", RunID: "run1", RunEpoch: 1, ExecutionID: "ex-1"}
	if _, err := e.InspectNativeChildEffect(ctx, parent, "missing-child", cmd); err == nil {
		t.Fatal("an absent child was inspected")
	}
	if _, err := e.ReviewNativeChildEffect(ctx, parent, "missing-child", ChildInspectionReview{CommandID: "rev-sdk", RunID: "run1", RunEpoch: 1, InspectionID: "cmd-sdk", Disposition: InspectDisposeAck}); err == nil {
		t.Fatal("a review of an absent child was recorded")
	}
	if _, err := e.GetNativeChildInspection(ctx, parent, "missing-child", "run1", 1, "cmd-sdk"); !errors.Is(err, session.ErrNotFound) && !errors.Is(err, session.ErrChildLaunchContract) {
		t.Fatalf("get of an absent child: %v", err)
	}
	page, err := e.ListNativeChildInspections(ctx, parent, "missing-child", ChildInspectionQuery{RunID: "run1", RunEpoch: 1})
	if err == nil || len(page.Inspections) != 0 {
		t.Fatalf("list of an absent child = %+v (%v), want a refusal and no receipts", page, err)
	}
}
