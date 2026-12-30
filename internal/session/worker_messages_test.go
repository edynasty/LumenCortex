package session

import (
	"context"
	"errors"
	"testing"
)

func TestWorkerMessageWakeEligibility(t *testing.T) {
	ctx := t.Context()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, id := range []string{"root", "a", "b"} {
		if err := s.Create(ctx, Session{ID: id, Goal: "coordinate"}); err != nil {
			t.Fatal(err)
		}
		if id != "root" {
			if err := s.AddRelation(ctx, Relation{ParentSessionID: "root", ChildSessionID: id, Kind: "subagent"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	send := func(sender, recipient, id string) int64 {
		t.Helper()
		m, err := s.SendWorkerMessage(ctx, WorkerMessage{RootID: "root", SenderID: sender, RecipientID: recipient, ID: id, Body: "status"})
		if err != nil {
			t.Fatal(err)
		}
		return m.Seq
	}
	check := func(run string, want bool) {
		t.Helper()
		if got, err := s.HasPendingWorkerMessage(ctx, "root", "root", run); err != nil || got != want {
			t.Fatalf("pending for %q: got %t, want %t (%v)", run, got, want, err)
		}
	}
	send("a", "b", "sibling")
	check("r1", false)
	seq := send("a", "root", "unacked")
	for i, run := range []string{"r1", "r2", "r3"} {
		check(run, true)
		if err := s.MarkWorkerMessagesDelivered(ctx, "root", "root", run, []DeliveredWorkerMessage{{Seq: seq, TranscriptSeq: int64(i + 1)}}); err != nil {
			t.Fatal(err)
		}
		check(run, false)
		check("", false)
	}
	check("r4", false)
	for _, id := range []string{"withdraw1", "withdraw2", "withdraw3", "withdraw4", "withdraw5", "withdraw6", "withdraw7", "withdraw8"} {
		send("a", "root", id)
	}
	if _, err := s.RevokeSession(ctx, "a", "owner_revoke"); err != nil {
		t.Fatal(err)
	}
	check("r4", false)
	// A withdrawn head must not obscure a later readable message.
	seq = send("b", "root", "new")
	check("r4", true)
	for _, limit := range []int{1, 4} {
		page, err := s.PendingWorkerMessages(ctx, "root", "root", "r4", limit)
		if err != nil || len(page) != limit || page[limit-1].Seq != seq || page[limit-1].Body != "status" {
			t.Fatalf("withdrawn backlog hid the readable message: %+v %v", page, err)
		}
		for _, m := range page[:limit-1] {
			if !m.Withdrawn || m.Body != "" {
				t.Fatal("withdrawn content escaped into the push window")
			}
		}
	}
	if _, err := s.AckWorkerMessages(ctx, "root", "root", seq); err != nil {
		t.Fatal(err)
	}
	check("r4", false)
}

func TestWorkerMessagesReopenFencesAndPrivacy(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"root", "a", "b", "foreign"} {
		if err = s.Create(ctx, Session{ID: id, Goal: "messages"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"a", "b"} {
		if err = s.AddRelation(ctx, Relation{ParentSessionID: "root", ChildSessionID: id, Kind: "execution"}); err != nil {
			t.Fatal(err)
		}
	}
	message, err := s.SendWorkerMessage(ctx, WorkerMessage{RootID: "root", SenderID: "a", RecipientID: "b", ID: "one", Body: "private-source-71"})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	page, err := s.ReadWorkerMessages(ctx, "root", "b", 0, 1, true)
	if err != nil || len(page.Messages) != 1 || page.Messages[0].Seq != message.Seq || page.Messages[0].Body != "private-source-71" || page.Messages[0].ReceivedAt == nil {
		t.Fatalf("reopen %+v %v", page, err)
	}
	page, err = s.ReadWorkerMessages(ctx, "root", "b", page.Cursor, 1, true)
	if err != nil || len(page.Messages) != 0 {
		t.Fatalf("cursor repeated %+v %v", page, err)
	}
	if _, err = s.ReadWorkerMessages(ctx, "root", "foreign", 0, 10, false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign %v", err)
	}
	if _, err = s.RevokeSession(ctx, "a", "owner_revoke"); err != nil {
		t.Fatal(err)
	}
	page, err = s.ReadWorkerMessages(ctx, "root", "b", 0, 10, false)
	if err != nil || len(page.Messages) != 1 || page.Messages[0].Body != "" || !page.Messages[0].Withdrawn {
		t.Fatalf("fence %+v %v", page, err)
	}
	if _, err = s.SendWorkerMessage(ctx, WorkerMessage{RootID: "root", SenderID: "a", RecipientID: "b", ID: "two", Body: "forbidden"}); !errors.Is(err, ErrFenced) {
		t.Fatalf("revoked sender %v", err)
	}
	deletion, _, err := s.BeginPrivacyDeletion(ctx, []string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	done := false
	for i := 0; i < 30 && !done; i++ {
		done, err = s.PurgeStep(ctx, deletion)
		if err != nil {
			t.Fatal(err)
		}
	}
	if !done {
		t.Fatal("privacy cleanup did not finish")
	}
	var count int
	if err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM worker_messages`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("message content survived source deletion %d %v", count, err)
	}
}
