package session

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/pluginapi"
)

func newTestWatch(t *testing.T) (*Store, Goal) {
	t.Helper()
	ctx := t.Context()
	s, p := goalFixture(t)
	source, err := s.CreateGoal(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	p.Mode, p.Source, p.Incarnation, p.EventType = "watch", source.ControlSessionID, s.DBIncarnation(), "run.stopped"
	if _, err := s.AppendRuntimeEvent(ctx, pluginapi.Event{SessionID: p.Source, ID: "old", Type: p.EventType}); err != nil {
		t.Fatal(err)
	}
	return s, readyGoal(t, s, p)
}
func watchOne(t *testing.T, s *Store) WatchCursor {
	t.Helper()
	ws, err := s.WaitingWatches(t.Context())
	if err != nil || len(ws) != 1 {
		t.Fatal(ws, err)
	}
	return ws[0]
}
func TestGoalWatchDedupCursorAndIsolation(t *testing.T) {
	ctx := t.Context()
	s, g := newTestWatch(t)
	w := watchOne(t, s)
	if w.After == 0 || w.Pending || g.EpisodeID != "" {
		t.Fatal(w, g)
	}
	if _, err := s.ClaimGoal(ctx, g.ID, g.Revision, "worker"); !errors.Is(err, ErrInvalidTransition) {
		t.Fatal(err)
	}
	for _, id := range []string{"first", "first", "first", "second", "not-watched"} {
		typ := g.EventType
		if id == "not-watched" {
			typ = "tool.start"
		}
		if _, err := s.AppendRuntimeEvent(ctx, pluginapi.Event{SessionID: g.Source, Type: typ, ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	page, err := s.QueryRuntimeEvents(ctx, RuntimeEventQuery{SessionID: g.Source, After: w.After, Type: g.EventType})
	if err != nil || len(page.Events) != 2 || page.Cursor <= page.Events[1].Cursor {
		t.Fatal(page, err)
	}
	for range 3 {
		if err := s.IngestWatchPage(ctx, w, g.Incarnation, page, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	g, err = s.Goal(ctx, g.ID)
	if err != nil || g.State != "ready" {
		t.Fatal(g, err)
	}
	a := campaignRun(t, s, g)
	id, _, err := s.GoalEpisodeEvent(ctx, a.EpisodeID)
	if err != nil || id != "first" {
		t.Fatal(id, err)
	}
	if n := count(t, s, `SELECT count(*) FROM goal_events WHERE state='consumed'`); n != 0 {
		t.Fatal("consumed at admission")
	}
	completedGoalRun(t, s, a, `{"result":"one"}`)
	if err := s.SettleGoal(ctx, a.Lease(), ""); err != nil {
		t.Fatal(err)
	}
	w = watchOne(t, s)
	if w.After != page.Cursor || !w.Pending {
		t.Fatal(w)
	}
	if err := s.IngestWatchPage(ctx, w, g.Incarnation, RuntimeEventPage{Cursor: w.After, HighWatermark: w.After}, time.Now()); err != nil {
		t.Fatal(err)
	}
	g, err = s.Goal(ctx, g.ID)
	if err != nil || g.EpisodeID == a.EpisodeID || g.Budget.Attempts != 1 {
		t.Fatal(g, err)
	}
	a2 := campaignRun(t, s, g)
	if a2.SessionID == a.SessionID || a2.Ordinal != 1 || a2.Fence <= a.Fence {
		t.Fatal(a2)
	}
	id, _, err = s.GoalEpisodeEvent(ctx, a2.EpisodeID)
	if err != nil || id != "second" {
		t.Fatal(id, err)
	}
	completedGoalRun(t, s, a2, `{"result":"two"}`)
	if err := s.SettleGoal(ctx, a2.Lease(), ""); err != nil {
		t.Fatal(err)
	}
	g, err = s.Goal(ctx, g.ID)
	if err != nil || g.State != "waiting_event" || g.EpisodeID != "" || g.Budget.Attempts != 2 || count(t, s, `SELECT count(*) FROM goal_events WHERE state='consumed'`) != 2 {
		t.Fatal(g, err)
	}
}
func watchEventForTest(t *testing.T, s *Store, g Goal) (WatchCursor, RuntimeEventPage) {
	t.Helper()
	w := watchOne(t, s)
	if _, err := s.AppendRuntimeEvent(t.Context(), pluginapi.Event{ID: "review", SessionID: g.Source, Type: g.EventType, RunID: "job"}); err != nil {
		t.Fatal(err)
	}
	page, err := s.QueryRuntimeEvents(t.Context(), RuntimeEventQuery{SessionID: g.Source, After: w.After, Type: g.EventType})
	if err != nil || len(page.Events) != 1 {
		t.Fatal(page, err)
	}
	return w, page
}

func TestGoalWatchRevalidatesSourceBeforeResumeAndClaim(t *testing.T) {
	for _, action := range []string{"resume", "claim"} {
		t.Run(action, func(t *testing.T) {
			ctx := t.Context()
			s, g := newTestWatch(t)
			if action == "resume" {
				g = controlGoal(t, s, g, "pause")
			} else {
				w, page := watchEventForTest(t, s, g)
				if err := s.IngestWatchPage(ctx, w, g.Incarnation, page, time.Now()); err != nil {
					t.Fatal(err)
				}
				var err error
				g, err = s.Goal(ctx, g.ID)
				if err != nil {
					t.Fatal(err)
				}
			}
			// Simulate a previously redacted source without relying on a new
			// source_fences insert to invalidate the watch for us.
			if _, err := s.db.ExecContext(ctx, `UPDATE goals SET objective='' WHERE control_session_id=?`, g.Source); err != nil {
				t.Fatal(err)
			}
			var err error
			if action == "resume" {
				_, err = s.GoalControl(ctx, g.ID, g.Revision, "resume")
			} else {
				_, err = s.ClaimGoal(ctx, g.ID, g.Revision, "worker")
			}
			if !errors.Is(err, ErrBotAuthority) {
				t.Fatalf("invalid source admitted: %v", err)
			}
			if after, err := s.Goal(ctx, g.ID); err != nil || after.Revision != g.Revision || after.Budget.Attempts != 0 || count(t, s, `SELECT count(*) FROM goal_attempts`) != 0 {
				t.Fatal("failed admission changed the campaign", after, err)
			}
		})
	}
}

func TestGoalWatchControlRetractionFencesEveryAdmission(t *testing.T) {
	for _, phase := range []string{"before_assignment", "after_assignment", "after_begin"} {
		t.Run(phase, func(t *testing.T) {
			ctx := t.Context()
			s, g := newTestWatch(t)
			w, page := watchEventForTest(t, s, g)
			var a GoalAttempt
			if phase != "before_assignment" {
				if err := s.IngestWatchPage(ctx, w, g.Incarnation, page, time.Now()); err != nil {
					t.Fatal(err)
				}
				var err error
				g, err = s.Goal(ctx, g.ID)
				if err != nil {
					t.Fatal(err)
				}
				if phase == "after_begin" {
					a = campaignRun(t, s, g)
				}
			}
			rev, err := s.RevokeSession(ctx, g.ControlSessionID, "withdrawn")
			if err != nil {
				t.Fatal(err)
			}
			if phase == "before_assignment" {
				if err := s.IngestWatchPage(ctx, w, g.Incarnation, page, time.Now()); !errors.Is(err, ErrInvalidTransition) {
					t.Fatal("assigned after withdrawal", err)
				}
				if count(t, s, `SELECT count(*) FROM goal_episodes`) != 0 {
					t.Fatal("created a private session")
				}
			} else if phase == "after_begin" {
				if !slices.Contains(rev.Sessions, a.SessionID) {
					t.Fatal("missing control → episode edge", rev)
				}
				if _, err := s.AdmitRequest(WithGoalLease(ctx, a.Lease()), mainAdmission(a.SessionID, "late")); err == nil {
					t.Fatal("sent withdrawn objective")
				}
				if err := s.AdmitGoalTool(ctx, a.Lease()); err == nil {
					t.Fatal("charged a tool after withdrawal")
				}
				if count(t, s, `SELECT count(*) FROM campaign_ledger`) != 0 || count(t, s, `SELECT count(*) FROM request_envelopes WHERE state IN ('admitted','answered')`) != 0 {
					t.Fatal("retraction allowed new work")
				}
				// Terminal cleanup is still owed, but a withdrawn source may
				// no longer certify even a superficially successful final answer.
				owner := RunOwner{SessionID: a.SessionID, RunID: a.RunID, Epoch: a.Epoch}
				status, final := "completed", `{"result":"late"}`
				if err := s.Update(ctx, a.SessionID, Patch{Owner: &owner, Status: &status, Final: &final}); err != nil {
					t.Fatal(err)
				}
				if _, err := s.RecordRunOutcome(ctx, owner, status, verify.Report{}, "", true, -1); !errors.Is(err, ErrFenced) {
					t.Fatal("accepted withdrawn evidence", err)
				}
				if err := s.SettleGoal(ctx, a.Lease(), ""); err != nil {
					t.Fatal(err)
				}
			}
			blocked, err := s.Goal(ctx, g.ID)
			if err != nil || blocked.State != "blocked" || blocked.Reason != "session_fenced" || blocked.ActiveAttempt != "" {
				t.Fatal(blocked, err)
			}
			if _, err := s.ClaimGoal(ctx, g.ID, blocked.Revision, "worker"); !errors.Is(err, ErrInvalidTransition) {
				t.Fatal("revived withdrawn watch", err)
			}
		})
	}
}

func TestGoalPrivacyPurgesOwnedCopiesOnly(t *testing.T) {
	for _, mode := range []string{"watch", "routine", "routine_watch"} {
		t.Run(mode, func(t *testing.T) {
			const marker = "private-objective-6fbaa351"
			ctx, s := t.Context(), provStore(t)
			turn := botIntent(t, s)
			p := routineSpecForTest()
			independent := readyGoal(t, s, GoalSpec{BotID: turn.BotID, AuthorityRevision: turn.AuthorityRevision, Mode: "continuous", Objective: "unrelated report", Limits: p.Limits, Acceptance: p.Acceptance})
			keep := campaignRun(t, s, independent)
			completedGoalRun(t, s, keep, `{"result":"retain"}`)
			if err := s.SettleGoal(ctx, keep.Lease(), ""); err != nil {
				t.Fatal(err)
			}
			p.Objective = marker
			var g Goal
			var root string
			if mode == "watch" {
				g = readyGoal(t, s, GoalSpec{BotID: turn.BotID, AuthorityRevision: turn.AuthorityRevision, Mode: "watch", Objective: marker, Limits: p.Limits, Acceptance: p.Acceptance, Source: keep.SessionID, Incarnation: s.DBIncarnation(), EventType: "run.stopped"})
				root = g.ControlSessionID
			} else {
				if mode == "routine_watch" {
					p.Mode = "watch"
					p.Trigger = RoutineTrigger{Kind: "runtime_event", Source: keep.SessionID, EventType: "run.stopped"}
				}
				r := doRoutine(t, s, doRoutine(t, s, routineProposal(t, s, turn, p), "approve"), "enable")
				g = quotaGoal(t, s, r)
				root = r.SessionID
			}
			if g.Mode == "watch" {
				w, page := watchEventForTest(t, s, g)
				if err := s.IngestWatchPage(ctx, w, g.Incarnation, page, time.Now()); err != nil {
					t.Fatal(err)
				}
				var err error
				g, err = s.Goal(ctx, g.ID)
				if err != nil {
					t.Fatal(err)
				}
			}
			a := campaignRun(t, s, g)
			completedGoalRun(t, s, a, `{"result":"`+marker+`"}`)
			if err := s.SettleGoal(ctx, a.Lease(), ""); err != nil {
				t.Fatal(err)
			}
			ids := []string{root}
			before := count(t, s, `SELECT count(*) FROM session_messages WHERE session_id IN (?,?)`, root, a.SessionID)
			preview, err := s.DeletionPreview(ctx, ids)
			if err != nil || before == 0 || preview.Rows["session_messages"] != int64(before) || !slices.Contains(preview.Readers, a.SessionID) {
				t.Fatal(preview, before, err)
			}
			d, _, err := s.BeginPrivacyDeletion(ctx, ids)
			if err != nil || !slices.Contains(d.Derived, a.SessionID) || slices.Contains(d.Derived, keep.SessionID) {
				t.Fatal(d, err)
			}
			dir := filepath.Dir(s.Path())
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			s, err = Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			pending, err := s.PendingPrivacyDeletion(ctx, root)
			if err != nil || pending == nil {
				t.Fatal(pending, err)
			}
			for i := 0; ; i++ {
				done, err := s.PurgeStep(ctx, *pending)
				if err != nil || i > 50 {
					t.Fatal(i, err)
				}
				if done {
					break
				}
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			db, err := Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if count(t, db, `SELECT count(*) FROM session_messages WHERE session_id=?`, a.SessionID) != 0 || count(t, db, `SELECT count(*) FROM sessions WHERE id=? AND final IS NULL`, a.SessionID) != 1 || count(t, db, `SELECT count(*) FROM goal_decisions WHERE attempt_id=?`, a.ID) != 1 {
				t.Fatal("surviving body or lost receipt")
			}
			if count(t, db, `SELECT count(*) FROM session_messages WHERE session_id=? AND instr(json,'unrelated report')>0`, keep.SessionID) != 1 {
				t.Fatal("unrelated objective lost")
			}
			for _, path := range []string{db.Path(), db.Path() + "-wal"} {
				raw, err := os.ReadFile(path)
				if err != nil && !errors.Is(err, os.ErrNotExist) {
					t.Fatal(err)
				}
				if strings.Contains(string(raw), marker) {
					t.Fatalf("objective remained in %s", path)
				}
			}
		})
	}
}

func TestGoalWatchNoImplicitReset(t *testing.T) {
	for _, reason := range []string{"budget_deadline", "event_cursor_expired", "event_source_changed"} {
		t.Run(reason, func(t *testing.T) {
			ctx := t.Context()
			s, g := newTestWatch(t)
			w := watchOne(t, s)
			at := time.Now()
			inc := g.Incarnation
			page := RuntimeEventPage{Cursor: w.After, HighWatermark: w.After}
			g = controlGoal(t, s, g, "pause")
			g = controlGoal(t, s, g, "resume")
			if g.State != "waiting_event" || watchOne(t, s) != w {
				t.Fatal(g)
			}
			switch reason {
			case "budget_deadline":
				at = time.UnixMilli(g.Limits.DeadlineMS)
			case "event_cursor_expired":
				page.PrunedThrough = w.After + 1
				page.Cursor++
				page.HighWatermark++
			case "event_source_changed":
				inc = "another"
			}
			if err := s.IngestWatchPage(ctx, w, inc, page, at); err != nil {
				t.Fatal(err)
			}
			out, err := s.Goal(ctx, g.ID)
			if err != nil || out.Reason != reason || out.EpisodeID != "" || out.Budget.Attempts != 0 {
				t.Fatal(out, err)
			}
		})
	}
}
