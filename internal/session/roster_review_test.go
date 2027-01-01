package session

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/dispatch"
)

func TestBlindReviewVisibility(t *testing.T) {
	for _, role := range []string{"reviewer", "security-reviewer"} {
		t.Run(role, func(t *testing.T) {
			s := provStore(t)
			ctx := t.Context()
			for _, id := range []string{"pm", "author", "reader"} {
				v := Session{ID: id, Goal: "review"}
				if id == "reader" {
					v.AgentID = role
				}
				if err := s.Create(ctx, v); err != nil {
					t.Fatal(err)
				}
				if id != "pm" {
					if err := s.AddRelation(ctx, Relation{ParentSessionID: "pm", ChildSessionID: id, Kind: "subagent"}); err != nil {
						t.Fatal(err)
					}
				}
			}
			send := func(sender, id, body string) WorkerMessage {
				m, err := s.SendWorkerMessage(ctx, WorkerMessage{RootID: "pm", SenderID: sender, RecipientID: "reader", ID: id, Body: body})
				if err != nil {
					t.Fatal(err)
				}
				return m
			}
			hidden := send("author", "private_id", "forbidden")
			if yes, err := s.HasPendingWorkerMessage(ctx, "pm", "reader", "run"); err != nil || yes {
				t.Error("sibling wake observable", yes, err)
			}
			send("pm", "parent_msg", "scope")
			send("author", "forbidden_again", "secret")
			p, err := s.ReadWorkerMessages(ctx, "pm", "reader", 0, 1, true)
			body, _ := json.Marshal(p)
			if err != nil || len(p.Messages) != 1 || p.Messages[0].Body != "scope" || p.Cursor != 1 || p.HasMore || strings.Contains(string(body), "author") || strings.Contains(string(body), "private_id") || strings.Contains(string(body), "forbidden") || !p.Messages[0].CreatedAt.IsZero() {
				t.Errorf("blind projection %s %v", body, err)
			}
			if n, err := s.AckWorkerMessages(ctx, "pm", "reader", hidden.Seq); err != nil || n != 0 {
				t.Fatal("hidden ACK", n, err)
			}
			if count(t, s, `SELECT count(*) FROM worker_messages WHERE sender_id='author' AND (received_at<>'' OR delivery_state<>'queued')`) != 0 {
				t.Fatal("hidden receipt mutated")
			}
			if page, err := s.PendingWorkerMessages(ctx, "pm", "reader", "again", 4); err != nil || len(page) != 0 {
				t.Fatal("hidden push", err)
			}
			for i, text := range []string{"**Verdict**: maybe", map[string]string{"reviewer": "- **Verdict**: `correct`\n- **Explanation**: safe\n- **Confidence**: 0.9", "security-reviewer": "**Reviewed paths**: x\n**Deferred**: none\n**Coverage summary**: one"}[role]} {
				id := []string{"invalid", "valid"}[i]
				a := mainAdmission("reader", id)
				a.Step += i
				admit(t, s, a)
				if _, err := s.AppendAnswered(ctx, "reader", id, assistant(text)); err != nil {
					t.Fatal(err)
				}
				page, err := s.PendingWorkerMessages(ctx, "pm", "reader", "run", 4)
				if err != nil || len(page) != i*2 {
					t.Fatal("verdict gate", i, len(page), err)
				}
				if i == 1 {
					if err = s.MarkWorkerMessagesDelivered(ctx, "pm", "reader", "run", []DeliveredWorkerMessage{{Seq: page[1].Seq, TranscriptSeq: 3}}); err != nil {
						t.Fatal(err)
					}
					if n, err := s.AckWorkerMessages(ctx, "pm", "reader", page[1].Seq); err != nil || n != 1 {
						t.Fatal("selective", n, err)
					}
					if count(t, s, `SELECT count(*) FROM worker_messages WHERE seq=? AND delivery_state='queued'`, hidden.Seq) != 1 {
						t.Fatal("cumulative ack")
					}
				}
			}
		})
	}
}
func TestSeatOrderScopeAndCognition(t *testing.T) {
	s, g, cmd := signedEnvelopeFixture(t, true, 2)
	p := cmd.Spec
	p.MaxCognitionMode = "read_only"
	p.AllowSeatManagement = true
	if !p.Valid(time.Now().UnixMilli()) {
		t.Fatal("read-only seat ceiling refused")
	}
	if _, err := s.EnvelopeCommand(t.Context(), cmd); err != nil {
		t.Fatal(err)
	}
	env, err := s.ActiveEnvelope(t.Context(), g.ID)
	if err != nil {
		t.Fatal(err)
	}
	var d dispatch.Derivation
	if err = json.Unmarshal([]byte(`{"seatId":"restricted","seatRevision":1,"cognitionMode":"read_propose","paths":["src"],"harness":"lcx","objective":"change"}`), &d); err != nil {
		t.Fatal(err)
	}
	d.EnvelopeID, d.Revision = env.ID, env.Revision
	if _, err = env.Derive(d, "order", "unit", env.Candidate.BaseOID, time.Now().UnixMilli()); err == nil {
		t.Fatal("expanded disabled grant")
	}
}
func TestVisionNoUnprovedRefs(t *testing.T) {
	s := provStore(t)
	ctx := t.Context()
	if err := s.Create(ctx, Session{ID: "src", Goal: "picture"}); err != nil {
		t.Fatal(err)
	}
	for i, p := range []string{"att:", "caption:"} {
		a := mainAdmission("src", []string{"a", "c"}[i])
		a.Refs = []string{p + strings.Repeat("f", 64)}
		if _, err := s.AdmitRequest(ctx, a); !errors.Is(err, ErrInvalid) && !errors.Is(err, ErrFenced) && !errors.Is(err, ErrRunAdmission) {
			t.Errorf("unproved %s admitted: %v", p, err)
		}
	}
}

func TestSeatDispatchPauseAndPublication(t *testing.T) {
	ctx := t.Context()
	seats := make([]dispatch.SeatReceipt, 2)
	s, g, a := stageWithSeats(t, 2, seats)
	endBatch(t, s, a, true)
	j, k := batchClaim(t, s, "one"), batchClaim(t, s, "two")
	if k.Order.SeatID == "" || k.Order.SeatID == j.Order.SeatID || k.Order.Cognition() != "read_only" {
		t.Fatal("seat collapsed or mask lost")
	}
	if err := s.FinishDispatch(ctx, j.Lease, deliveryEvidence(j, false), true); err != nil {
		t.Fatal(err)
	}
	m, err := s.ClaimMerge(ctx, "publish", 60000)
	if err != nil {
		t.Fatal(err)
	}
	err = s.writeTx(ctx, func(c *sql.Conn) error { return checkSeatCapacity(ctx, c, j.Order, "") })
	if !errors.Is(err, ErrGoalBudget) {
		t.Fatal("seat spend forgotten", err)
	}
	v, err := s.Seat(ctx, k.Order.SeatID)
	if err != nil {
		t.Fatal(err)
	}
	c := dispatch.SeatCommand{BotID: g.BotID, AuthorityRevision: g.AuthorityRevision, Actor: k.Order.Issuer, IntentDigest: "hmac-" + sha("b"), ID: v.ID, Revision: 1, OperationID: "pause", Spec: v.SeatSpec, Action: "bot.roster.archive"}
	if _, err = s.SeatCommand(ctx, c); !errors.Is(err, ErrBotBusy) {
		t.Fatal("archived live seat", err)
	}
	c.Action, c.State = "bot.roster.update", "paused"
	receipt, err := s.SeatCommand(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if r, err := s.SeatCommand(ctx, c); err != nil || r != receipt || r.Revision != 2 {
		t.Fatal("retry", r, err)
	}
	if s.CheckDispatch(ctx, k.Lease) == nil || count(t, s, `SELECT count(*) FROM bot_dispatch_outbox WHERE kind='cancel'`) != 1 || count(t, s, `SELECT count(*) FROM bot_dispatch_merges WHERE merge_id=? AND state='verifying'`, m.ID) != 1 {
		t.Fatal("pause escaped its seat")
	}
	recSQL(t, s, `INSERT INTO source_fences(scope_kind,scope_ref,epoch,reason,state,created_at,updated_at) VALUES('privacy',?,1,'owner_revoke','active',?,?)`, g.ControlSessionID, now(), now())
	if count(t, s, `SELECT count(*) FROM bot_roster_seats WHERE state='paused' AND paths_json='[]' AND display_name=''`) != 2 {
		t.Fatal("seat privacy")
	}
}

func TestWorkerFactRootCapacityAndCoalescing(t *testing.T) {
	ctx := t.Context()
	s := provStore(t)
	for _, id := range []string{"root", "a", "b", "one", "two"} {
		if err := s.Create(ctx, Session{ID: id, Goal: "work"}); err != nil {
			t.Fatal(err)
		}
		if id != "root" {
			if err := s.AddRelation(ctx, Relation{ParentSessionID: "root", ChildSessionID: id, Kind: "subagent"}); err != nil {
				t.Fatal(err)
			}
		}
		admit(t, s, mainAdmission(id, id))
		if _, err := s.AppendAnswered(ctx, id, id, assistant("answer")); err != nil {
			t.Fatal(err)
		}
	}
	send := func(id, call, path string) error {
		return s.SendWorkerFact(ctx, "root", id, id, call, []string{"one", "two"}, "fact_finding", path, call, "body")
	}
	done := make(chan error, 2)
	for _, id := range []string{"a", "b"} {
		go func() { done <- send(id, "first", "main.go") }()
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if err := send("a", "first", "main.go"); err != nil {
		t.Fatal(err)
	}
	if count(t, s, `SELECT count(DISTINCT message_id) FROM worker_messages WHERE message_id GLOB 'factmsg_*'`) != 2 {
		t.Fatal("non-atomic folding or unstable replay")
	}
	recSQL(t, s, `WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<?) INSERT INTO worker_messages(session_id,sender_id,recipient_id,message_id,body,created_at) SELECT 'root','a','root','m'||i,'text','now' FROM n`, MaxWorkerMessages-directReserve-3)
	if err := send("b", "second", "other.go"); err == nil || count(t, s, `SELECT count(*) FROM worker_messages WHERE anchor_path='other.go'`) != 0 {
		t.Fatal("partial fan-out")
	}
	if err := send("a", "third", "main.go"); err != nil {
		t.Fatal("coalescing must precede capacity", err)
	}
	if _, err := s.SendWorkerMessage(ctx, WorkerMessage{RootID: "root", SenderID: "one", RecipientID: "root", ID: "urgent", Body: "stop"}); err != nil {
		t.Fatal("direct reserve", err)
	}
}

func TestSeatSlotHint(t *testing.T) {
	if slotHint(nil, nil) != 1 || slotHint([]int64{100}, []int64{0}) != 1 || slotHint([]int64{200, 1, 500, 100}, []int64{40, 10, 120, 40}) != 3 || slotHint([]int64{1000}, []int64{1}) != 8 {
		t.Fatal("median ratio or bounds")
	}
}
