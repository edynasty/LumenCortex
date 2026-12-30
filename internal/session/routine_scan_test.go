package session

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/pluginapi"
)

func approvedScan(t *testing.T, s *Store, slot time.Time, limit int) Routine {
	t.Helper()
	p := routineSpecForTest()
	p.Mode, p.Discovery, p.MaxItemsPerScan = "watch", true, limit
	p.Trigger = RoutineTrigger{Kind: "runtime_event", Source: "private", EventType: "run.stopped", At: slot.Format(time.RFC3339Nano), Timezone: "UTC", IntervalSeconds: 86400}
	p.Limits.DeadlineMS = slot.Add(14 * 24 * time.Hour).UnixMilli()
	return doRoutine(t, s, routineProposal(t, s, botIntent(t, s), p), "approve")
}

func scanCursor(t *testing.T, s *Store, at time.Time) WatchCursor {
	t.Helper()
	list, err := s.DueWatchScans(t.Context(), at)
	if err != nil || len(list) != 1 {
		t.Fatalf("scans at %s: %+v, %v", at, list, err)
	}
	return list[0]
}

func noScan(t *testing.T, s *Store, at time.Time) {
	t.Helper()
	if list, err := s.DueWatchScans(t.Context(), at); err != nil || len(list) != 0 {
		t.Fatalf("unexpected scan at %s: %+v, %v", at, list, err)
	}
}

func scanPage(t *testing.T, s *Store, w WatchCursor) RuntimeEventPage {
	t.Helper()
	page, err := s.QueryRuntimeEvents(t.Context(), RuntimeEventQuery{SessionID: "private", Type: "run.stopped", After: w.After, Limit: w.Limit})
	if err != nil {
		t.Fatal(err)
	}
	return page
}

func TestRoutineScanEmptySlotReplayAndRestart(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	slot := time.Now().UTC().Truncate(24 * time.Hour).Add(33 * time.Hour) // Tomorrow at 09:00 UTC.
	r := approvedScan(t, s, slot, 10)
	noScan(t, s, slot)
	old, err := s.AppendRuntimeEvent(ctx, pluginapi.Event{SessionID: "private", Type: "run.stopped", ID: "old", RunID: "historical"})
	if err != nil {
		t.Fatal(err)
	}
	r = doRoutine(t, s, r, "enable")
	if got, err := s.WatchDeadline(ctx); err != nil || !got.IsZero() {
		t.Fatal("scheduled source armed ordinary polling", got, err)
	}
	if ws, err := s.WaitingWatches(ctx); err != nil || len(ws) != 0 {
		t.Fatal(ws, err)
	}
	if due, err := s.NextRoutineDue(ctx); err != nil || !due.Equal(slot) {
		t.Fatal(due, err)
	}
	before := slot.Add(-time.Millisecond)
	noScan(t, s, before)
	if err := s.AdvanceRoutines(ctx, slot); err != nil {
		t.Fatal(err)
	}
	w := scanCursor(t, s, slot)
	if w.Pending || w.After != old.Cursor || w.Limit != 10 || w.ID != r.GoalID {
		t.Fatal(w)
	}
	page := scanPage(t, s, w)
	if len(page.Events) != 0 || page.Cursor != w.After {
		t.Fatal(page)
	}
	inc := s.DBIncarnation()
	if err := s.IngestWatchPage(ctx, w, inc, page, before); !errors.Is(err, ErrInvalidTransition) {
		t.Fatal("early empty page consumed a future slot", err)
	}
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- s.IngestWatchPage(ctx, w, inc, page, slot) }()
	}
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	next := slot.Add(24 * time.Hour)
	if due, err := s.NextRoutineDue(ctx); err != nil || !due.Equal(next) {
		t.Fatal("concurrent empty scans did not commit exactly once", due, err)
	}
	r = doRoutine(t, s, r, "pause")
	noScan(t, s, next)
	filtered, err := s.AppendRuntimeEvent(ctx, pluginapi.Event{SessionID: "private", Type: "tool.start", ID: "filtered"})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(s.Path())
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	doRoutine(t, reopened, r, "enable")
	noScan(t, reopened, next.Add(-time.Millisecond))
	// A delayed duplicate must not consume another slot with the same cursor.
	if err := reopened.IngestWatchPage(ctx, w, inc, page, next); err != nil {
		t.Fatal(err)
	}
	w2 := scanCursor(t, reopened, next)
	if w2.After != old.Cursor || w2.ID != w.ID {
		t.Fatal("resume reset cursor or allocated a second goal", w2)
	}
	page = scanPage(t, reopened, w2)
	if len(page.Events) != 0 || page.Cursor != filtered.Cursor {
		t.Fatal(page)
	}
	late := next.Add(49 * time.Hour)
	if err := reopened.IngestWatchPage(ctx, w2, inc, page, late); err != nil {
		t.Fatal(err)
	}
	want := next.Add(72 * time.Hour)
	if due, err := reopened.NextRoutineDue(ctx); err != nil || !due.Equal(want) {
		t.Fatal("missed slots replayed or schedule drifted", due, err)
	}
	if got := scanCursor(t, reopened, want); got.After != filtered.Cursor || got.Pending {
		t.Fatal(got)
	}
	if id, _, err := reopened.NextGoal(ctx); err != nil || id != "" || count(t, reopened, `SELECT count(*) FROM goal_episodes`) != 0 {
		t.Fatal("empty or filtered page produced model work", id, err)
	}
}

func TestRoutineScanBoundedInboxAndRevocation(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	slot := time.Now().UTC().Truncate(time.Millisecond).Add(-time.Minute)
	r := doRoutine(t, s, approvedScan(t, s, slot, 2), "enable")
	for _, e := range []pluginapi.Event{
		{ID: "first", TaskID: "task1", RunID: "runA"}, {ID: "second", RunID: "runB"},
		{ID: "same-task", TaskID: "task1", RunID: "runC"}, {ID: "same-run", RunID: "runB"},
	} {
		e.SessionID, e.Type = "private", "run.stopped"
		if _, err := s.AppendRuntimeEvent(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	w := scanCursor(t, s, slot)
	inc := s.DBIncarnation()
	larger := w
	larger.Limit = 32
	if err := s.IngestWatchPage(ctx, larger, inc, scanPage(t, s, larger), slot); !errors.Is(err, ErrInvalid) {
		t.Fatal("caller widened the approved cap", err)
	}
	page := scanPage(t, s, w)
	if !page.HasMore || len(page.Events) != 2 {
		t.Fatal(page)
	}
	page.Events[1].RunID = "forged"
	if err := s.IngestWatchPage(ctx, w, inc, page, slot); !errors.Is(err, ErrBotAuthority) {
		t.Fatal(err)
	}
	if got := scanCursor(t, s, slot); got != w || count(t, s, `SELECT count(*) FROM routine_work`) != 0 {
		t.Fatal("failed scan partially committed", got)
	}
	page.Events[1].RunID = "runB"
	for range 2 {
		if err := s.IngestWatchPage(ctx, w, inc, page, slot); err != nil {
			t.Fatal(err)
		}
	}
	next := slot.Add(24 * time.Hour)
	for _, want := range []string{"first", "second"} {
		noScan(t, s, next)
		g, err := s.Goal(ctx, r.GoalID)
		if err != nil || g.State != "ready" {
			t.Fatal(g, err)
		}
		if id, _, err := s.GoalEpisodeEvent(ctx, g.EpisodeID); err != nil || id != want {
			t.Fatal(id, err)
		}
		a := campaignRun(t, s, g)
		completedGoalRun(t, s, a, `{"result":"accepted"}`)
		if err := s.SettleGoal(ctx, a.Lease(), ""); err != nil {
			t.Fatal(err)
		}
		if want == "first" {
			if due, err := s.NextRoutineDue(ctx); err != nil || due.IsZero() || due.After(time.Now()) {
				t.Fatal("inbox deferred until next scan", due, err)
			}
			pending := scanCursor(t, s, time.Now())
			if !pending.Pending || pending.After != page.Cursor {
				t.Fatal(pending)
			}
			if err := s.IngestWatchPage(ctx, pending, inc, scanPage(t, s, pending), next); !errors.Is(err, ErrInvalidTransition) {
				t.Fatal("scanned again before draining inbox", err)
			}
			if err := s.IngestWatchPage(ctx, pending, inc, RuntimeEventPage{Cursor: pending.After, HighWatermark: pending.After}, time.Now()); err != nil {
				t.Fatal(err)
			}
		}
	}
	noScan(t, s, next.Add(-time.Millisecond))
	w = scanCursor(t, s, next)
	if w.Pending || w.After != page.Cursor {
		t.Fatal(w)
	}
	if err := s.IngestWatchPage(ctx, w, inc, scanPage(t, s, w), next); err != nil {
		t.Fatal(err)
	}
	if count(t, s, `SELECT count(*) FROM goal_episodes`) != 2 || count(t, s, `SELECT count(*) FROM goal_events WHERE state='consumed'`) != 2 {
		t.Fatal("repeat Task or Run became another episode")
	}
	next = next.Add(24 * time.Hour)
	w = scanCursor(t, s, next)
	doRoutine(t, s, r, "revoke")
	noScan(t, s, next)
	if err := s.IngestWatchPage(ctx, w, inc, RuntimeEventPage{Cursor: w.After, HighWatermark: w.After}, next); !errors.Is(err, ErrInvalidTransition) {
		t.Fatal("in-flight scan survived revocation", err)
	}
	if due, err := s.NextRoutineDue(ctx); err != nil || !due.IsZero() {
		t.Fatal(due, err)
	}
}
