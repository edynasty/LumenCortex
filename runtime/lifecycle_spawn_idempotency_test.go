package runtime

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

// Re-delivering one already admitted child-creation call is not a second
// delegation. A different objective cannot be attached to that identity.
func TestRepeatedAdmittedSpawnDoesNotStartAnotherChild(t *testing.T) {
	checkRepeatedAdmittedSpawn(t, false)
}

func TestRepeatedRefusedSpawnHasNoStartedRun(t *testing.T) {
	checkRepeatedAdmittedSpawn(t, true)
}

func checkRepeatedAdmittedSpawn(t *testing.T, refuseFirst bool) {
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
		Effort: &session.RequestEffort{Source: "default"},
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
	if refuseFirst {
		faultSQL(t, e, `CREATE TRIGGER reject_first_read_only_run BEFORE UPDATE OF run_epoch ON sessions
			WHEN NEW.run_epoch > OLD.run_epoch AND json_extract(OLD.metadata_json,'$.subagent.mode')='read-only'
			BEGIN SELECT RAISE(ABORT,'fixture rejected first read-only Run'); END`)
		if _, err := c.Spawn(inner, "inspect the README", "", ""); err == nil || !strings.Contains(err.Error(), "fixture rejected first read-only Run") {
			t.Fatalf("first launch did not reach the injected failure: %v", err)
		}
		edges, err := e.store.AllChildRelations(ctx, parent)
		if err != nil || len(edges) != 1 {
			t.Fatalf("after failed admission: edges=%d err=%v", len(edges), err)
		}
		row, err := e.store.Get(ctx, edges[0].ChildSessionID)
		if err != nil || row.Status != "interrupted" || row.RunEpoch != 0 || row.CurrentRunID != "" {
			t.Fatalf("fixture did not retain an unstarted child: status=%s epoch=%d err=%v", row.Status, row.RunEpoch, err)
		}
		faultSQL(t, e, `DROP TRIGGER reject_first_read_only_run`)
		_, err = c.Spawn(inner, "inspect the README", "", "")
		edges2, readErr := e.store.AllChildRelations(ctx, parent)
		if readErr != nil || len(edges2) != 1 || edges2[0].ChildSessionID != row.ID || p.requests != 0 {
			t.Fatalf("duplicate changed durable result: edges=%d requests=%d err=%v", len(edges2), p.requests, readErr)
		}
		if !errors.Is(err, ErrChildLaunchContract) {
			t.Fatalf("replayed native spawn reported success without a committed Run: err=%v, status=%s, epoch=%d, requests=%d", err, row.Status, row.RunEpoch, p.requests)
		}
		return
	}
	one, err := c.Spawn(inner, "inspect the README", "", "")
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
	two, err := c.Spawn(inner, "inspect the README", "", "")
	if err != nil {
		t.Fatalf("identical admitted dispatch: %v", err)
	}
	second := two.(SubagentNode).SessionID
	waitInactive(t, s, second)
	if second != id || requests() != first {
		t.Fatalf("identical admitted dispatch started another child: same ID=%t, requests %d -> %d", second == id, first, requests())
	}
	if _, err := c.Spawn(inner, "a different objective", "", ""); err == nil {
		t.Fatal("different contract reused the same admitted spawn")
	}
	if edges, err := e.store.AllChildRelations(ctx, parent); err != nil || len(edges) != 1 || requests() != first {
		t.Fatalf("refused change left %d edges or extra requests: %v", len(edges), err)
	}
}
