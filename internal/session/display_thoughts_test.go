package session

import (
	"errors"
	"maps"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

func TestDisplayThoughtsCommitAndProjection(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	gapSession(t, s, "s", "created", "")
	gapSession(t, s, "source", "created", "")
	sourceThread(t, s, "source")
	start, _, err := s.BeginRun(ctx, "s", RunStart{RunID: "run1", Input: &protocol.Message{Role: "user", Content: "hello"}})
	if err != nil {
		t.Fatal(err)
	}
	owner := RunOwner{SessionID: "s", RunID: "run1", Epoch: start.RunEpoch}
	check := func(first, last int64, want map[int64]string) {
		t.Helper()
		got, err := s.DisplayThoughts(ctx, "s", first, last)
		if err != nil || !maps.Equal(got, want) {
			t.Fatalf("display range [%d,%d] = %v, want %v, err=%v", first, last, got, want, err)
		}
		var slots []HostDisplaySlot
		for seq := last; seq >= first; seq-- {
			slots = append(slots, HostDisplaySlot{Seq: seq, Bytes: 1, Eligible: true})
		}
		host, keep, err := s.HostDisplayThoughts(ctx, "s", slots, 64, 512)
		if err != nil || keep != len(slots) || !maps.Equal(host, want) {
			t.Fatalf("host range [%d,%d] = %v (%d slots), want %v, err=%v", first, last, host, keep, want, err)
		}
	}
	for _, id := range []string{"one", "two", "three"} {
		a := mainAdmission("s", id)
		a.LastSeq = i64(newest(t, s, "s"))
		admit(t, s, a)
		if id == "one" {
			if _, err := s.db.Exec(`CREATE TRIGGER reject_answer BEFORE UPDATE ON request_envelopes
				BEGIN SELECT RAISE(ABORT, 'reject'); END`); err != nil {
				t.Fatal(err)
			}
			if _, err := s.AppendAnsweredForRun(ctx, owner, id, assistant("answer"), "uncommitted", nil); err == nil {
				t.Fatal("ignored envelope write failure")
			}
			check(0, 10, nil)
			if _, err := s.db.Exec(`DROP TRIGGER reject_answer`); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.AppendAnsweredForRun(ctx, owner, id, assistant("answer"), "display-"+id, nil); err != nil {
			t.Fatal(err)
		}
	}
	check(1, 2, map[int64]string{1: "display-one", 2: "display-two"})
	check(3, 3, map[int64]string{3: "display-three"})
	if err := s.EachMessageFrom(ctx, "s", 0, func(m Message) error {
		if strings.Contains(string(m.JSON), "display-") {
			t.Fatal("display text entered transcript JSON")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// The last answer is withdrawn, but no later answer relied on it.
	_, _, err = s.CommitToolResult(ctx, ToolCommit{SessionID: "s", RunID: "run1", Message: protoTool("c"),
		Edges: []DerivedEdge{{Kind: "message", TargetRef: "message:s:3", SourceKind: SourceSession, SourceRef: "source",
			OriginClass: OriginAgentGen, DerivedFrom: "session:source@1", LineageComplete: true}}})
	if err != nil {
		t.Fatal(err)
	}
	admit(t, s, mainAdmission("s", "in-flight"))
	rev, err := s.RevokeSession(ctx, "source", "withdrawn")
	if err != nil {
		t.Fatal(err)
	}
	check(0, 10, nil)
	if _, err := s.AppendAnsweredForRun(ctx, owner, "in-flight", assistant("late"), "late", nil); !errors.Is(err, ErrFenced) {
		t.Fatalf("fenced answer: %v", err)
	}
	if err := s.AcknowledgeProjection(ctx, "s", rev.Epoch); err != nil {
		t.Fatal(err)
	}
	check(0, 10, map[int64]string{1: "display-one", 2: "display-two"})
	if _, err := s.RevokeSession(ctx, "s", "withdrawn"); err != nil {
		t.Fatal(err)
	}
	check(0, 10, nil)
}
