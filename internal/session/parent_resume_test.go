package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
)

func parentDispatchFixture(t *testing.T) (*Store, ChildRecoveryCommand) {
	t.Helper()
	ctx := context.Background()
	s, c := recoveryTree(t, config.Budget{}, nil)
	owner := recoveryStart(t, s, "root", "", "current-parent", 6, true)
	a := mainAdmission("root", "parent-answer")
	a.RunID = owner.RunID
	admit(t, s, a)
	args := []byte(`{"child_session_id":"child","epoch":1}`)
	call := protocol.ToolCall{ID: "r1", Name: "resume_subagent", Arguments: args}
	if _, err := s.AppendAnswered(ctx, "root", a.RequestID, protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call}}); err != nil {
		t.Fatal(err)
	}
	if err := s.AdmitExecution(ctx, ExecutionAdmission{SessionID: "root", RunID: owner.RunID, ExecutionID: "exe", RequestID: a.RequestID, ToolCallID: call.ID, ToolName: call.Name, ArgsDigest: config.Digest(args)}); err != nil {
		t.Fatal(err)
	}
	return s, NewParentResumeCommand("root", "child", c.RunID, 1, SpawnRef{ParentRunID: owner.RunID, ParentEpoch: owner.Epoch, ToolCallID: "r1", ExecutionID: "exe"})
}
func TestParentResumeRejectsDispatchOrOwnerRaceAtCommit(t *testing.T) {
	ctx := context.Background()
	for _, mutation := range []string{"ended", "replaced_parent", "replaced_child", "settled_dispatch", "lost_edge", "moved_edge", "unreviewed_parent", "source_fence", "abandoned", "user_stopped"} {
		t.Run(mutation, func(t *testing.T) {
			s, c := parentDispatchFixture(t)
			a, _, err := s.AdmitChildRecovery(ctx, c, "next")
			if err != nil {
				t.Fatal(err)
			}
			peer, err := Open(filepath.Dir(s.Path()))
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			switch mutation {
			case "ended":
				recSQL(t, peer, `UPDATE sessions SET status='completed' WHERE id='root'`)
			case "replaced_parent":
				recSQL(t, peer, `UPDATE sessions SET run_epoch=run_epoch+1 WHERE id='root'`)
			case "replaced_child":
				recSQL(t, peer, `UPDATE sessions SET run_epoch=run_epoch+1 WHERE id='child'`)
			case "settled_dispatch":
				recSQL(t, peer, `UPDATE derived_origins SET outcome='completed' WHERE execution_id='exe'`)
			case "lost_edge":
				recSQL(t, peer, `DELETE FROM session_relations WHERE child_session_id='child'`)
			case "moved_edge":
				gapSession(t, peer, "other", "completed", "")
				recSQL(t, peer, `UPDATE session_relations SET parent_session_id='other' WHERE child_session_id='child'`)
			case "unreviewed_parent":
				x := execAdmission("root", "other-execution", "parent-answer")
				x.RunID = c.parentDispatch.ParentRunID
				if err := peer.AdmitExecution(ctx, x); err != nil {
					t.Fatal(err)
				}
				recSQL(t, peer, `UPDATE derived_origins SET outcome='outcome_unknown' WHERE execution_id='other-execution'`)
			case "source_fence":
				addFence(t, peer, "source", SourceScopeRef(SourceSession, "root"))
			case "abandoned":
				recSQL(t, peer, `UPDATE sessions SET status='closed' WHERE id='child'`)
			case "user_stopped":
				recSQL(t, peer, `UPDATE sessions SET error_json='{"kind":"cancelled","endCause":"user_stopped"}' WHERE id='child'`)
			}
			_, _, err = s.BeginRun(ctx, "child", RunStart{RunID: "next", Recovery: &c, Admission: &a})
			if err == nil {
				t.Fatal("stale authority committed")
			}
			if retryInt(t, s, `SELECT count(*) FROM child_recovery_commands`) != 0 || retryInt(t, s, `SELECT count(*) FROM session_checkpoints WHERE session_id='child' AND reason='agent.start'`) != 1 {
				t.Fatal("refusal committed a start/debit")
			}
		})
	}
}
func TestParentResumeCannotRetargetOrSerializeAuthority(t *testing.T) {
	ctx := context.Background()
	s, c := parentDispatchFixture(t)
	recoverySubject(t, s, "sibling", "root", config.Budget{}, nil)
	recoveryStart(t, s, "sibling", "root", "srun", 6, false)
	if _, err := s.ReconcileNativeChild(ctx, "root", "sibling"); err != nil {
		t.Fatal(err)
	}
	bad := c
	bad.ChildID = "sibling"
	bad.RunID = "srun"
	if _, _, err := s.AdmitChildRecovery(ctx, bad, "n"); !errors.Is(err, ErrRunAdmission) {
		t.Fatalf("retargeted: %v", err)
	}
	encoded, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	var decoded ChildRecoveryCommand
	if err = json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.IsParentResume() || !errors.Is(decoded.valid(), ErrRunAdmission) {
		t.Fatal("deserialized command retained authority")
	}
	c.Action = ChildAbandon
	if err := s.AbandonChild(ctx, c); !errors.Is(err, ErrRunAdmission) {
		t.Fatalf("parent abandoned: %v", err)
	}
}
func TestParentRecoveryPlanPagedPrivateAndInert(t *testing.T) {
	ctx := context.Background()
	s, _ := recoveryTree(t, config.Budget{MaxModelRequests: 8}, nil)
	for i := range 17 {
		recoverySubject(t, s, fmt.Sprintf("z%02d", i), "root", config.Budget{}, nil)
	}
	addFence(t, s, "source", SourceScopeRef(SourceSession, "z03"))
	p, err := s.ParentRecoveryPlan(ctx, "root", "")
	if err != nil || len(p) != 16 || p[0].SessionID != "child" || p[0].FaultRemaining == nil || *p[0].FaultRemaining != 5 || p[0].Resources == nil || p[0].Resources.MaxModelRequests != 8 || p[4] != (ParentRecoveryPlanEntry{SessionID: "z03", Withdrawn: true, Reason: "withdrawn"}) {
		t.Fatalf("page %+v %v", p, err)
	}
	q, err := s.ParentRecoveryPlan(ctx, "root", p[len(p)-1].SessionID)
	if err != nil || len(q) != 2 || q[0].SessionID != "z15" || q[1].SessionID != "z16" {
		t.Fatalf("next page %+v %v", q, err)
	}
	if n := retryInt(t, s, `SELECT count(*) FROM child_recovery_commands`); n != 0 {
		t.Fatalf("plan ran %d commands", n)
	}
	if r, err := s.Get(ctx, "root"); err != nil || r.Status != "completed" || r.RunEpoch != 1 {
		t.Fatal("plan woke parent")
	}
	addFence(t, s, "source", SourceScopeRef(SourceSession, "root"))
	if _, err = s.ParentRecoveryPlan(ctx, "root", ""); !errors.Is(err, ErrFenced) {
		t.Fatalf("fenced plan: %v", err)
	}
}
