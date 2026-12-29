package session

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestH08InterruptedProbeRecovery(t *testing.T) {
	for _, tc := range []struct {
		tool, args, decision string
		effects              int
	}{
		{"probe", `{"action":"open","goal":"inspect"}`, ChildReconciled, 0},
		{"bash", `{"command":"touch marker"}`, ChildNeedsInspection, 1},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			ctx, s := t.Context(), provStore(t)
			gapSession(t, s, "root", "created", "")
			recoveryStart(t, s, "root", "", "parent-run", 6, false)
			recoverySubject(t, s, "child", "root", config.Budget{}, nil)
			owner := recoveryStart(t, s, "child", "root", "run1", 6, false)
			req := mainAdmission("child", "request")
			req.LastSeq = i64(newest(t, s, "child"))
			admit(t, s, req)
			call := protocol.ToolCall{ID: "call", Name: tc.tool, Arguments: json.RawMessage(tc.args)}
			msg := protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call}}
			if _, err := s.AppendAnsweredForRun(ctx, owner, req.RequestID, msg, "private-display", nil); err != nil {
				t.Fatal(err)
			}
			x := execAdmission("child", "unfinished", req.RequestID)
			x.ToolName, x.ToolCallID, x.PreRef = call.Name, call.ID, ""
			if err := s.AdmitExecution(ctx, x); err != nil {
				t.Fatal(err)
			}
			recSQL(t, s, `UPDATE sessions SET status='completed' WHERE id='root'`)
			report, err := s.ReconcileNativeChild(ctx, "root", "child")
			if err != nil || report.Status != "interrupted" || report.AppendedToolRows != 1 || report.Decision != tc.decision || report.UnknownExecutions != tc.effects {
				t.Fatalf("reconciliation: %+v, %v", report, err)
			}
			if ledger, err := s.Execution(ctx, x.ExecutionID); err != nil || ledger.Outcome != OutcomeUnknown || ledger.LineageComplete {
				t.Fatalf("lost interrupted admission: %+v, %v", ledger, err)
			}
			q := ChildEffectQuery{RunID: owner.RunID, RunEpoch: owner.Epoch, Limit: 1}
			page, err := s.ListNativeChildUnknownEffects(ctx, "root", "child", q)
			if err != nil || len(page.Effects) != tc.effects || page.Next != 0 || tc.effects == 1 && page.Effects[0].ExecutionID != x.ExecutionID {
				t.Fatalf("effect page: %+v, %v", page, err)
			}
			current, err := s.NativeChildEffectsWithCurrent(ctx, "root", "child", q)
			if err != nil || len(current.Effects) != tc.effects || current.Next != 0 || tc.effects == 1 && current.Effects[0].Current.ExecutionID != x.ExecutionID {
				t.Fatalf("inspector page: %+v, %v", current, err)
			}
			conn, err := s.db.Conn(ctx)
			if err != nil {
				t.Fatal(err)
			}
			notice, ok, err := recoveryNotice(ctx, conn, "child", removedRecoveryTools{})
			conn.Close()
			if err != nil || ok != (tc.effects == 1) || strings.Contains(notice.Content, "private-display") || ok && !strings.Contains(notice.Content, x.ExecutionID) {
				t.Fatalf("recovery notice: %+v, %v", notice, err)
			}
			cmd := ChildRecoveryCommand{CommandID: "resume", ParentID: "root", ChildID: "child", RunID: owner.RunID, Epoch: owner.Epoch, Action: ChildResume}
			if tc.effects == 1 {
				if _, err := recoveryBegin(t, s, cmd, "next"); !errors.Is(err, ErrInvalidTransition) {
					t.Fatalf("unreviewed effect did not block recovery: %v", err)
				}
				return
			}
			inspect := ChildInspectionCommand{CommandID: "inspect", RunID: owner.RunID, RunEpoch: owner.Epoch, ExecutionID: x.ExecutionID}
			if _, err := s.InspectChild(ctx, "root", "child", inspect, nil); !errors.Is(err, ErrNotFound) {
				t.Fatalf("direct inspection exposed probe as an effect: %v", err)
			}
			row, err := recoveryBegin(t, s, cmd, "next")
			if err != nil || row.CurrentRunID != "next" || row.RunEpoch != owner.Epoch+1 || row.StartRecoveryNotice {
				t.Fatalf("probe-only child did not resume cleanly: %+v, %v", row, err)
			}
		})
	}
}
