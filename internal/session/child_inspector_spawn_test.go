package session

import (
	"context"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

// Seed the same atomic creation path as a dispatch. No live Run gains permission to delegate.
func inspectionSpawn(t *testing.T, committed bool) (*Store, ChildInspectionCommand) {
	t.Helper()
	ctx := context.Background()
	s, owner := reconcileFixture(t)
	admit(t, s, mainAdmission(owner, "spawn-request"))
	x := execAdmission(owner, "dispatch", "spawn-request")
	x.ToolName, x.ToolCallID, x.PreRef = "spawn_subagent", "original-call", ""
	call := protocol.ToolCall{ID: x.ToolCallID, Name: x.ToolName, Arguments: []byte(`{}`)}
	if _, err := s.AppendAnswered(ctx, owner, x.RequestID, protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call}}); err != nil {
		t.Fatal(err)
	}
	if err := s.AdmitExecution(ctx, x); err != nil {
		t.Fatal(err)
	}
	if committed {
		contract, err := s.ChildLaunch(ctx, owner)
		if err != nil || contract == nil {
			t.Fatalf("fixture contract: %v", err)
		}
		ref := &SpawnRef{ParentRunID: x.RunID, ParentEpoch: 1, ToolCallID: x.ToolCallID, ExecutionID: x.ExecutionID}
		contract.ChildID, contract.ParentID, contract.SpawnRef = "reserved", owner, ref
		r := Relation{ParentSessionID: owner, ChildSessionID: "reserved", Kind: "subagent", SpawnRef: ref, SpawnDigest: testSpawnDigest, Launch: contract}
		child := Session{ID: "reserved", Goal: "fixture", Status: "created", Metadata: []byte(`{"subagent":{"parentSessionId":"c","mode":"read-only"}}`)}
		if err := s.CreateChildWithMessage(ctx, child, protocol.Message{Role: "user", Content: "fixture"}, r); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.ReconcileNativeChild(ctx, "p", owner); err != nil {
		t.Fatal(err)
	}
	return s, ChildInspectionCommand{CommandID: "inspect-dispatch", ExecutionID: x.ExecutionID, RunID: x.RunID, RunEpoch: 1}
}

func TestSR03InspectorSpawn(t *testing.T) {
	ctx := context.Background()
	t.Run("SI09_committed_but_result_missing", func(t *testing.T) {
		s, cmd := inspectionSpawn(t, true)
		for _, phase := range []string{"reserved", "running", "completed"} {
			if phase != "reserved" {
				if _, err := s.db.Exec(`UPDATE sessions SET status=?,current_run_id='child-run',run_epoch=1 WHERE id='reserved'`, phase); err != nil {
					t.Fatal(err)
				}
			}
			cmd.CommandID = "inspect-" + phase
			calls := 0
			r, err := s.InspectChild(ctx, "p", "c", cmd, fixedObserver(&calls))
			if err != nil || calls != 0 || r.ChildID != "reserved" || r.Observation != "child_created" || r.Decision != "needs_inspection" {
				t.Fatalf("committed spawn not proven for %s: %+v, err=%v", phase, r, err)
			}
			if phase == "reserved" && r.Reason != "child_reserved_not_started" || phase != "reserved" && r.ChildStatus != phase {
				t.Fatalf("spawn phase %s reported as %s/%s", phase, r.ChildStatus, r.Reason)
			}
		}
		if got := retryInt(t, s, `SELECT COUNT(*) FROM session_relations WHERE parent_session_id='c'`); got != 1 {
			t.Fatalf("inspection changed number of spawned children: %d", got)
		}
	})
	t.Run("SI10_uncommitted_never_creates", func(t *testing.T) {
		s, cmd := inspectionSpawn(t, false)
		calls := 0
		r, err := s.InspectChild(ctx, "p", "c", cmd, fixedObserver(&calls))
		if err != nil || calls != 0 || r.Observation != "not_created" || r.Decision != "needs_inspection" || r.ChildID != "" {
			t.Fatalf("unclaimed spawn not distinguished: %+v err=%v", r, err)
		}
		if got := retryInt(t, s, `SELECT count(*) FROM session_relations WHERE parent_session_id='c'`); got != 0 {
			t.Fatalf("an inspection created a child: %d", got)
		}
	})
	t.Run("mismatched_call_is_not_a_claim", func(t *testing.T) {
		s, cmd := inspectionSpawn(t, true)
		if _, err := s.db.Exec(`UPDATE derived_origins SET derived_from='call:other' WHERE execution_id='dispatch'`); err != nil {
			t.Fatal(err)
		}
		r, err := s.InspectChild(ctx, "p", "c", cmd, nil)
		if err != nil || r.Observation != "unverifiable" || r.ChildID != "" || r.Decision != "needs_inspection" {
			t.Fatalf("unproven call exposed child: %+v err=%v", r, err)
		}
	})
}
