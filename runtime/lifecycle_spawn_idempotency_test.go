package runtime

import (
	"context"
	"crypto/sha256"
	"fmt"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

// Re-delivering one already admitted child-creation call is not a second
// delegation. A different objective cannot be attached to that identity.
func TestRepeatedAdmittedSpawnDoesNotStartAnotherChild(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	initGitRepo(t, root)
	e, s := openTaskEngine(t, root)
	defer e.Close()
	defer s.Close()
	p := &executionRetryProvider{}
	parent := newParentSession(t, e, p)
	lock, err := e.acquireRun(ctx, parent)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	a, err := e.store.AdmitRun(ctx, parent, "parent-run", session.CognitionInherit, nil)
	if err != nil {
		t.Fatal(err)
	}
	row, _, err := e.store.BeginRun(ctx, parent, session.RunStart{RunID: a.RunID, Admission: &a})
	if err != nil {
		t.Fatal(err)
	}
	var seq int64
	const args = `{"goal":"inspect the README"}`
	call := protocol.ToolCall{ID: "spawn-1", Name: "spawn_subagent", Arguments: []byte(args)}
	if _, err := e.store.AdmitRequest(ctx, session.RequestAdmission{
		RequestID: "request-1", SessionID: parent, RunID: a.RunID, Purpose: session.PurposeMain,
		Step: 1, FirstSeq: &seq, LastSeq: &seq, ProjectionVersion: 2, LineageComplete: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.AppendAnswered(ctx, parent, "request-1", protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call}}); err != nil {
		t.Fatal(err)
	}
	if err := e.store.AdmitExecution(ctx, session.ExecutionAdmission{
		SessionID: parent, RunID: a.RunID, ExecutionID: "dispatch-1", RequestID: "request-1",
		ToolCallID: call.ID, ToolName: call.Name, ArgsDigest: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(args))),
	}); err != nil {
		t.Fatal(err)
	}
	inner := session.WithSpawnRef(ctx, session.SpawnRef{ParentRunID: a.RunID, ParentEpoch: row.RunEpoch, ToolCallID: call.ID, ExecutionID: "dispatch-1"})
	c := subagentController{supervisor: s, parentID: parent, parentOpts: AgentOptions{admission: &a, MaxSteps: 2}}
	one, err := c.Spawn(inner, "inspect the README", "")
	if err != nil {
		t.Fatalf("original launch: %v", err)
	}
	id := one.(SubagentNode).SessionID
	waitInactive(t, s, id)
	requests := func() int {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.requests
	}
	first := requests()
	if first == 0 {
		t.Fatal("original child made no observable request")
	}
	two, err := c.Spawn(inner, "inspect the README", "")
	if err != nil {
		t.Fatalf("identical admitted dispatch: %v", err)
	}
	second := two.(SubagentNode).SessionID
	waitInactive(t, s, second)
	if second != id || requests() != first {
		t.Fatalf("identical admitted dispatch started another child: same ID=%t, requests %d -> %d", second == id, first, requests())
	}
	if _, err := c.Spawn(inner, "a different objective", ""); err == nil {
		t.Fatal("different contract reused the same admitted spawn")
	}
	if edges, err := e.store.AllChildRelations(ctx, parent); err != nil || len(edges) != 1 || requests() != first {
		t.Fatalf("refused change left %d edges or extra requests: %v", len(edges), err)
	}
}
