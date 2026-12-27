package session

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

func TestH04FoldSourceFenceAtFreezeReplayAndAdmission(t *testing.T) {
	for _, ref := range []string{
		"execution:exec-reader-call1", "file:one.go@exec", "request:middle",
		"message:reader:4", "message:reader:5", "file:new@post", "file:new@head", "file:gone@removed",
	} {
		for _, phase := range []string{"freeze", "replay"} {
			t.Run(ref+"/"+phase, func(t *testing.T) {
				ctx, s := t.Context(), provStore(t)
				owner := contextRun(t, s, "reader")
				open := prepareMark(t, s, owner, "open", "goal")
				open.Edges = append(open.Edges, DerivedEdge{Kind: "file", TargetRef: "one.go@exec", SourceKind: SourceRequest,
					SourceRef: "reader-call1", OriginClass: OriginAgentGen, LineageComplete: true})
				markCommit(t, s, open)
				// A tierNone exchange with no derived edge or execution row.
				if _, err := answer(t, s, "reader", "middle", 0, protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{
					{ID: "read", Name: "read_file", Arguments: json.RawMessage(`{}`)},
				}}); err != nil {
					t.Fatal(err)
				}
				markCommit(t, s, ToolCommit{SessionID: "reader", RunID: owner.RunID,
					Message: protocol.Message{Role: "tool", Name: "read_file", ToolCallID: "read", Content: "receipt"}})
				close := prepareMark(t, s, owner, "close", "refuted")
				cert := certificate(close, "private anchor")
				cert.WitnessJSON = json.RawMessage(`{"residueAtClose":{"files":[{"path":"new","blob":"post","headBlob":"head"},{"path":"gone","blob":"","headBlob":"removed"}]}}`)
				close.Context.Marks = append(close.Context.Marks, cert)
				if phase == "freeze" {
					addFence(t, s, "source", ref)
					got := markCommit(t, s, close)
					if len(got.Open)+len(got.Folds) != 0 || count(t, s, `SELECT count(*) FROM session_context_marks WHERE kind='fold'`) != 0 {
						t.Fatal("unsafe close created a frozen certificate or failed to close")
					}
					return
				}
				before := markCommit(t, s, close)
				if len(before.Folds) != 1 || before.Folds[0].Anchor != cert.Anchor {
					t.Fatal("expected a live certificate before revocation")
				}
				addFence(t, s, "source", ref)
				after := markState(t, s, "reader")
				if len(after.Folds) != 1 || after.Folds[0].Kind != "withdrawn" || after.Folds[0].Anchor != "" || len(after.Folds[0].WitnessJSON) != 0 {
					t.Error("reloaded fold exposed fenced evidence")
				}
				a := mainAdmission("reader", "stale")
				a.LastSeq, a.FoldRevisions = i64(newest(t, s, "reader")), []int64{before.Folds[0].Revision}
				if env, err := s.AdmitRequest(ctx, a); !errors.Is(err, ErrFenced) || env.State != RequestFailed || env.Reason != ReasonFenced {
					t.Fatalf("stale revision admitted: state=%s reason=%q err=%v", env.State, env.Reason, err)
				}
			})
		}
	}
}

func TestH04FoldInputClosureIncludesUnindexedMessages(t *testing.T) {
	s := provStore(t)
	owner := contextRun(t, s, "reader")
	gapSession(t, s, "source", "created", "")
	sourceThread(t, s, "source")
	readSource(t, s, "reader", "read", "c", "source")
	markCommit(t, s, prepareMark(t, s, owner, "open", "goal"))
	close := prepareMark(t, s, owner, "close", "confirmed")
	close.Context.Marks = append(close.Context.Marks, certificate(close, "source evidence"))
	if len(markCommit(t, s, close).Pending) != 1 {
		t.Fatal("certificate missing before fence")
	}
	addFence(t, s, "source", "message:source:0")
	if len(markState(t, s, "reader").Pending) != 0 {
		t.Fatal("closure failed to withdraw a pending certificate")
	}
}
