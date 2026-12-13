package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
)

func openR3State(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func closeR3State(t *testing.T, s *Store) {
	t.Helper()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

// Q03/Q05: an ordinary local continuation yields a new child generation.
// Neither the old completion nor an extra notice may appear after continuation.
func TestR3ContinuedChildNoticesKeepGeneration(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "state")
	a, b := openR3State(t, dir), openR3State(t, dir)
	defer func() {
		if a != nil {
			_ = a.Close()
		}
		if b != nil {
			_ = b.Close()
		}
	}()
	const parent, child = "r3-parent", "r3-child"
	gapSession(t, a, parent, "created", "")
	recoverySubject(t, a, child, parent, config.Budget{}, nil)
	start := recoveryStart(t, a, child, parent, "r3-first-run", 6, false)
	firstFinal, interrupted := "first fixture output", "interrupted"
	reason := json.RawMessage(`{"kind":"max_steps"}`)
	if err := a.Update(ctx, child, Patch{Status: &interrupted, Final: &firstFinal, Error: &reason, Owner: &start}); err != nil {
		t.Fatal(err)
	}
	one, err := b.TaskNotifications(ctx, parent)
	if err != nil || len(one) != 1 || one[0].NotificationID == "" || one[0].Generation != start.Epoch ||
		one[0].SourceRunID != start.RunID || one[0].SourceID != child || one[0].Status != interrupted {
		t.Fatalf("first notice = %+v (%v)", one, err)
	}
	cmd := ChildRecoveryCommand{CommandID: "r3-user-continuation", ParentID: parent, ChildID: child, RunID: start.RunID, Epoch: start.Epoch, Action: ChildResume}
	next, err := recoveryBegin(t, b, cmd, "r3-second-run")
	if err != nil || next.CurrentRunID != "r3-second-run" || next.RunEpoch != start.Epoch+1 {
		t.Fatalf("continuation = %+v (%v)", next, err)
	}

	completed, stale := "completed", "not the successor's output"
	if err := a.Update(ctx, child, Patch{Status: &completed, Final: &stale, Owner: &start}); !errors.Is(err, ErrRunSuperseded) {
		t.Fatalf("earlier terminal writer returned %v", err)
	}
	afterStale, err := b.TaskNotifications(ctx, parent)
	if err != nil || !reflect.DeepEqual(afterStale, one) {
		t.Fatalf("earlier terminal writer changed the parent inbox: %+v (%v)", afterStale, err)
	}
	second := RunOwner{SessionID: child, RunID: next.CurrentRunID, Epoch: next.RunEpoch}
	secondFinal := "second fixture output"
	if err := b.Update(ctx, child, Patch{Status: &completed, Final: &secondFinal, Owner: &second}); err != nil {
		t.Fatal(err)
	}
	closeR3State(t, a)
	a = nil
	closeR3State(t, b)
	b = nil
	s := openR3State(t, dir)
	defer closeR3State(t, s)

	marks, err := s.TaskNotifications(ctx, parent)
	if err != nil || len(marks) != 2 || !reflect.DeepEqual(marks[0], one[0]) ||
		marks[1].NotificationID == "" || marks[1].NotificationID == marks[0].NotificationID ||
		marks[1].Generation != second.Epoch || marks[1].SourceRunID != second.RunID ||
		marks[1].SourceID != child || marks[1].Status != completed {
		t.Fatalf("reopened parent notices = %+v (%v)", marks, err)
	}
	parentOwner := recoveryStart(t, s, parent, "", "r3-parent-read", 6, false)
	delivered, _, err := s.AppendTaskNotices(ctx, parentOwner)
	if err != nil || len(delivered) != 2 {
		t.Fatalf("delivery to original parent = %+v (%v)", delivered, err)
	}
	for i, want := range []string{firstFinal, secondFinal} {
		m := marks[i]
		row := delivered[i]
		_, body, found := strings.Cut(row.Message.Content, "\n")
		var decoded struct {
			ID         string `json:"notificationId"`
			SourceID   string `json:"sourceId"`
			Generation int64  `json:"generation"`
			Status     string `json:"status"`
		}
		if !found || row.Message.Origin != protocol.OriginRuntimeNotice || json.Unmarshal([]byte(body), &decoded) != nil ||
			decoded.Status != m.Status || decoded.ID != m.NotificationID || decoded.SourceID != child || decoded.Generation != m.Generation {
			t.Fatalf("delivery %d lost identity: %+v", i, row)
		}
		res, err := s.InspectTaskResult(ctx, parent, m.NotificationID)
		if err != nil || res["sessionId"] != child || res["generation"] != m.Generation ||
			res["status"] != m.Status || res["final"] != want {
			t.Fatalf("terminal read %d = %+v (%v), want %q", i, res, err, want)
		}
	}
}

func TestR3CompletedReviewSurvivesOrdinaryCommandEviction(t *testing.T) {
	ctx := context.Background()
	s, child := inspectorFixture(t)
	observations := 0
	if _, err := s.InspectChild(ctx, "p", child, ChildInspectionCommand{CommandID: "r3-inspection", RunID: "run1", RunEpoch: 1, ExecutionID: "witnessed-write"}, fixedObserver(&observations)); err != nil {
		t.Fatal(err)
	}
	review, err := s.ReviewChildInspection(ctx, "p", child, ChildInspectionReview{
		CommandID: "r3-completed-review", RunID: "run1", RunEpoch: 1, InspectionID: "r3-inspection", Disposition: InspectDisposeRepair,
	})
	if err != nil || review.CommandID != "r3-completed-review" || observations != 1 {
		t.Fatalf("fixture review = %+v (%v), observations %d", review, err, observations)
	}
	before, err := s.Execution(ctx, "witnessed-write")
	if err != nil || before.Outcome != OutcomeUnknown {
		t.Fatalf("fixture original effect = %+v (%v)", before, err)
	}
	reviewAt, err := time.Parse(time.RFC3339Nano, review.CreatedAt)
	if err != nil {
		t.Fatal(err)
	}
	begin := reviewAt.Add(time.Second)
	for i := range 1005 {
		id := fmt.Sprintf("r3-command-%04d", i)
		_, inserted, err := s.ReserveHubCommand(ctx, HubCommandRecord{
			CommandID: id, SessionID: child, Verb: "control",
			Result: []byte(`{}`), CreatedAt: begin.Add(time.Duration(i) * time.Second),
		})
		if err != nil || !inserted {
			t.Fatalf("ordinary command %d: inserted=%v err=%v", i, inserted, err)
		}
	}
	var ordinary, oldest, newest int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*), sum(command_id='r3-command-0000'),
		sum(command_id='r3-command-1004') FROM hub_commands WHERE session_id=? AND verb='control'`, child).
		Scan(&ordinary, &oldest, &newest); err != nil || ordinary != 1000 || oldest != 0 || newest != 1 {
		t.Fatalf("ordinary retention was not exercised: %d oldest=%d newest=%d (%v)", ordinary, oldest, newest, err)
	}
	afterReview, err := s.GetChildInspection(ctx, "p", child, "run1", 1, review.CommandID)
	if err != nil || afterReview != review {
		t.Fatalf("review changed after command eviction: %+v (%v), want %+v", afterReview, err, review)
	}
	afterEffect, err := s.Execution(ctx, "witnessed-write")
	if err != nil || afterEffect.Outcome != before.Outcome {
		t.Fatalf("review rewrote original outcome: %+v (%v)", afterEffect, err)
	}
}
