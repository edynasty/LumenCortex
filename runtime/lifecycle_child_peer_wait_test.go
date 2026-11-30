package runtime

import (
	"context"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/protocol"
)

// The owner stays parked in its fake provider until explicitly cancelled. The
// peer can observe the committed Run, but cannot stop it or infer completion.
func TestPeerWaitObservesCommittedChildWithoutOwningIt(t *testing.T) {
	ctx := context.Background()
	root, _ := taskRepo(t)
	owner, local := openTaskEngine(t, root)
	defer owner.Close()
	defer local.Close()
	reader, peer := openTaskEngine(t, root)
	defer reader.Close()
	defer peer.Close()
	p := &lifecycleProvider{entered: make(chan struct{})}
	parent := newParentSession(t, owner, p)
	c := subagentController{supervisor: local, parentID: parent}
	v, err := c.Spawn(ctx, "observe one running child", "", "")
	if err != nil {
		t.Fatal(err)
	}
	id := v.(SubagentNode).SessionID
	awaitLifecycle(t, p.entered)
	row, err := reader.store.Get(ctx, id)
	if err != nil || row.Status != "running" || row.CurrentRunID == "" || row.RunEpoch != 1 {
		t.Fatalf("fixture did not reach its committed first Run: status=%s epoch=%d err=%v", row.Status, row.RunEpoch, err)
	}
	if peer.Active(id) || peer.Cancel(id) {
		t.Fatal("observer acquired local ownership")
	}
	observe := subagentController{supervisor: peer, parentID: parent}
	active, err := peer.HasActiveSubagents(ctx, parent)
	if err != nil || !active {
		t.Errorf("peer missed running read-only child: active=%v err=%v", active, err)
	}
	nodes, err := peer.SubagentTree(ctx, parent)
	if err != nil || len(nodes) != 1 {
		t.Fatalf("peer tree: %d children err=%v", len(nodes), err)
	}
	if n := nodes[0]; !n.Active || n.RunID != row.CurrentRunID || n.Status != "running" {
		t.Errorf("tree lost committed Run: active=%v idMatches=%v status=%s", n.Active, n.RunID == row.CurrentRunID, n.Status)
	}
	expired := protocol.WithToolDeadline(ctx, time.Now().Add(-time.Second))
	got, err := observe.Wait(expired, id, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if w := got.(SubagentWaitResult); !w.TimedOut || !w.Node.Active || w.Node.Status != "running" || w.Node.RunID != row.CurrentRunID {
		t.Errorf("peer returned from a live wait as if it ended: timeout=%v active=%v status=%s", w.TimedOut, w.Node.Active, w.Node.Status)
	}
	if !local.Cancel(id) {
		t.Fatal("observer disturbed the owner's live Run")
	}
	waitInactive(t, local, id)
	got, err = observe.Wait(ctx, id, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if w := got.(SubagentWaitResult); w.TimedOut || w.Node.Active || w.Node.Status != "interrupted" || p.calls.Load() != 1 {
		t.Fatalf("expected owner-confirmed interruption without replay: timeout=%v active=%v status=%s requests=%d", w.TimedOut, w.Node.Active, w.Node.Status, p.calls.Load())
	}
}
