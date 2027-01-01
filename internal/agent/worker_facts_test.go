package agent

import (
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestWorkerFactBlindPushAndSelectiveBudget(t *testing.T) {
	ctx := t.Context()
	s, err := session.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, id := range []string{"root", "writer", "reader"} {
		row := session.Session{ID: id, Goal: "test"}
		if id == "reader" {
			row.AgentID = "reviewer"
		}
		if err = s.Create(ctx, row); err != nil {
			t.Fatal(err)
		}
		if id != "root" {
			if err = s.AddRelation(ctx, session.Relation{ParentSessionID: "root", ChildSessionID: id, Kind: "subagent"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err = s.SendWorkerMessage(ctx, session.WorkerMessage{RootID: "root", RecipientID: "reader", SenderID: "writer", ID: "private", Body: "secret"}); err != nil {
		t.Fatal(err)
	}
	var seq int64
	if _, err = s.AdmitRequest(ctx, session.RequestAdmission{RequestID: "answered", SessionID: "root", RunID: "run", Purpose: session.PurposeMain, FirstSeq: &seq, LastSeq: &seq, LineageComplete: true}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AppendAnswered(ctx, "root", "answered", protocol.Message{Role: "assistant", Content: "facts"}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"large", "small"} {
		body := "visible"
		if name == "large" {
			body = strings.Repeat("large!", 320)
		}
		if err = s.SendWorkerFact(ctx, "root", "root", "answered", name, []string{"reader"}, "fact_finding", name, "rev", body); err != nil {
			t.Fatal(err)
		}
	}
	store := struct {
		realSQLiteAgentStore
		WorkerMessageStore
	}{realSQLiteAgentStore{s: s}, s}
	l := Loop{Store: store}
	r := &run{}
	r.view.tokens = ViewCap(0) - 170
	if ok, err := l.applyWorkerMessages(ctx, "reader", Options{WorkerRoot: "root", RunID: "test"}, r); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if len(r.transcript) != 1 || r.factUnits <= 0 || r.factUnits > 170 {
		t.Fatal("unbounded injection", len(r.transcript), r.factUnits)
	}
	text := r.transcript[0].Msg.Content
	if !strings.Contains(text, "visible") || strings.Contains(text, "writer") || strings.Contains(text, "secret") || strings.Contains(text, "large") || strings.Contains(text, "factmsg_") {
		t.Fatal("unfiltered push", text)
	}
	rest, err := s.PendingWorkerMessages(ctx, "root", "reader", "test", 4)
	if err != nil || len(rest) != 1 || !strings.Contains(rest[0].Body, "large!") {
		t.Fatal("omitted fact acknowledged", len(rest), err)
	}
}
