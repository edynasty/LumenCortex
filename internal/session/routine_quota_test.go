package session

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/migrate"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestRoutineWindowBounds(t *testing.T) {
	for _, tc := range []struct{ period, at, start, next string }{
		{"daily", "2028-03-01T04:59:59.999+05:00", "2028-02-29", "2028-03-01"},
		{"weekly", "2023-01-01T23:59:59.999Z", "2022-12-26", "2023-01-02"},
		{"monthly", "2028-02-29T23:59:59.999Z", "2028-02-01", "2028-03-01"},
		{"monthly", "2027-01-31T12:30:00Z", "2027-01-01", "2027-02-01"},
		{"monthly", "2027-12-31T23:59:59.999Z", "2027-12-01", "2028-01-01"},
	} {
		at, err := time.Parse(time.RFC3339Nano, tc.at)
		if err != nil {
			t.Fatal(err)
		}
		start, next, err := routineWindowBounds(tc.period, at.UnixMilli())
		if err != nil || time.UnixMilli(start).UTC().Format(time.RFC3339Nano) != tc.start+"T00:00:00Z" || time.UnixMilli(next).UTC().Format(time.RFC3339Nano) != tc.next+"T00:00:00Z" {
			t.Fatal(tc, start, next, err)
		}
		if got, _, err := routineWindowBounds(tc.period, next); err != nil || got != next {
			t.Fatal("exclusive boundary", tc, got, err)
		}
	}
}

func quotaGoal(t *testing.T, s *Store, r Routine) Goal {
	t.Helper()
	g, err := s.Goal(t.Context(), r.GoalID)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func quotaWatch(t *testing.T, s *Store, p RoutineSpec) (Routine, time.Time) {
	t.Helper()
	slot := time.Now().UTC().Truncate(time.Millisecond).Add(-3 * time.Minute)
	p.Mode = "watch"
	p.Trigger = RoutineTrigger{Kind: "interval", At: slot.Format(time.RFC3339Nano), IntervalSeconds: 60}
	r := doRoutine(t, s, doRoutine(t, s, routineProposal(t, s, botIntent(t, s), p), "approve"), "enable")
	if err := s.AdvanceRoutines(t.Context(), slot); err != nil {
		t.Fatal(err)
	}
	return r, slot
}

func TestRoutineQuotaWindowMaxEpisodes(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	p := routineSpecForTest()
	p.Limits.DeadlineMS = time.Now().Add(8 * 24 * time.Hour).UnixMilli()
	p.Window = &RoutineWindow{Period: "weekly", MaxEpisodes: 1, Limits: RoutineQuota{Attempts: 2, Requests: 2, ActiveMS: 20000}}
	r, slot := quotaWatch(t, s, p)
	a := campaignRun(t, s, quotaGoal(t, s, r))
	completedGoalRun(t, s, a, `{"result":"done"}`)
	if err := s.SettleGoal(ctx, a.Lease(), ""); err != nil {
		t.Fatal(err)
	}
	if err := s.AdvanceRoutines(ctx, slot.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	g := quotaGoal(t, s, r)
	if g.EpisodeID == "" || g.EpisodeID == a.EpisodeID {
		t.Fatal("expected next distinct Episode", g)
	}
	_, due, err := routineWindowBounds("weekly", a.StartedMS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.claimGoal(ctx, g.ID, g.Revision, "worker", func() time.Time { return time.UnixMilli(a.StartedMS) }); !errors.Is(err, ErrGoalBudget) {
		t.Fatal(err)
	}
	deferred := quotaGoal(t, s, r)
	if deferred.State != "ready" || deferred.Reason != "budget_window" || deferred.DueMS != due || deferred.EpisodeID != g.EpisodeID || deferred.Budget != g.Budget || deferred.Fence != g.Fence {
		t.Fatal(deferred)
	}
	if id, wake, err := s.NextGoal(ctx); err != nil || id != g.ID || wake.UnixMilli() != due {
		t.Fatal(id, wake, err)
	}
	if _, err := s.claimGoal(ctx, g.ID, deferred.Revision, "worker", func() time.Time { return time.UnixMilli(due - 1) }); !errors.Is(err, ErrInvalidTransition) {
		t.Fatal("premature claim", err)
	}
	next, err := s.claimGoal(ctx, g.ID, deferred.Revision, "worker", func() time.Time { return time.UnixMilli(due) })
	if err != nil || next.Ordinal != 1 || next.EpisodeID != g.EpisodeID || next.Fence != a.Fence+1 {
		t.Fatal(next, err)
	}
	if err := s.RecoverGoals(ctx, g.BotID); err != nil || quotaGoal(t, s, r).Budget != g.Budget {
		t.Fatal("unadmitted reservation changed lifetime usage", err)
	}
}

func TestRoutineQuotaWindowRequestDeadlineAndRollback(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	p := routineSpecForTest()
	p.Window = &RoutineWindow{Period: "daily", MaxEpisodes: 2, Limits: RoutineQuota{Attempts: 2, Requests: 1, ActiveMS: 60000}}
	r, slot := quotaWatch(t, s, p)
	g := quotaGoal(t, s, r)
	a := campaignRun(t, s, g)
	leased := WithGoalLease(ctx, a.Lease())
	if _, err := s.AdmitRequest(leased, mainAdmission(a.SessionID, "last")); err != nil {
		t.Fatal(err)
	}
	owner := RunOwner{SessionID: a.SessionID, RunID: a.RunID, Epoch: a.Epoch}
	if _, err := s.AppendAnsweredForRun(ctx, owner, "last", assistant("report"), "", nil); err != nil {
		t.Fatal(err)
	}
	completedGoalRun(t, s, a, `{"result":"done"}`)
	recSQL(t, s, `CREATE TRIGGER refuse_usage BEFORE UPDATE ON routine_usage BEGIN SELECT RAISE(ABORT,'refused'); END`)
	if err := s.SettleGoal(ctx, a.Lease(), ""); err == nil {
		t.Fatal("committed without the window charge")
	}
	if live := quotaGoal(t, s, r); live.ActiveAttempt != a.ID || live.Budget != g.Budget {
		t.Fatal("partial settlement", live)
	}
	recSQL(t, s, `DROP TRIGGER refuse_usage`)
	if err := s.SettleGoal(ctx, a.Lease(), ""); err != nil {
		t.Fatal(err)
	}
	if err := s.AdvanceRoutines(ctx, slot.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	g = quotaGoal(t, s, r)
	if _, err := s.claimGoal(ctx, g.ID, g.Revision, "worker", func() time.Time { return time.UnixMilli(a.StartedMS) }); !errors.Is(err, ErrGoalBudget) {
		t.Fatal("spent window request retried", err)
	}
	deferred := quotaGoal(t, s, r)
	nextDay := time.UnixMilli(a.StartedMS).UTC().Truncate(24 * time.Hour).Add(24 * time.Hour).UnixMilli()
	if deferred.State != "ready" || deferred.DueMS != min(nextDay, p.Limits.DeadlineMS) || deferred.Budget.Requests != 1 || deferred.Budget.Attempts != 1 || deferred.Fence != a.Fence {
		t.Fatal(deferred)
	}
}

func TestRoutineQuotaPauseAndMonthRollover(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	// Claim just before a future UTC boundary and recover the exact terminal
	// timestamps. No sleeping or editing the consumed ledger to simulate time.
	future := time.Now().UTC().AddDate(0, 0, 2)
	boundary := time.Date(future.Year(), future.Month()+1, 1, 0, 0, 0, 0, time.UTC)
	p := routineSpecForTest()
	p.Limits.Tools, p.Limits.DeadlineMS = 3, boundary.Add(time.Hour).UnixMilli()
	p.RequestedTools = []string{"show_card"}
	p.Window = &RoutineWindow{Period: "monthly", MaxEpisodes: 1, Limits: RoutineQuota{Attempts: 2, Requests: 2, Tools: 2, ActiveMS: 50000}}
	p.EpisodeLimits = &RoutineQuota{Attempts: 2, Requests: 3, Tools: 1, ActiveMS: 40000}
	r, _ := quotaWatch(t, s, p)
	g := quotaGoal(t, s, r)
	claim := func(at time.Time) GoalAttempt {
		t.Helper()
		g = quotaGoal(t, s, r)
		a, err := s.claimGoal(ctx, g.ID, g.Revision, "worker", func() time.Time { return at })
		if err != nil {
			t.Fatal(err)
		}
		lease := a.Lease()
		start := RunStart{RunID: "run2", GoalLease: &lease}
		if a.Ordinal == 1 {
			start.RunID = "run1"
			start.Input = &protocol.Message{Role: "user", Content: g.Objective}
		}
		if _, _, err := s.BeginRun(ctx, a.SessionID, start); err != nil {
			t.Fatal(err)
		}
		a, err = s.GoalAttempt(ctx, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	settle := func(a GoalAttempt, end time.Time) {
		t.Helper()
		completedGoalRun(t, s, a, "incomplete")
		recSQL(t, s, `UPDATE sessions SET updated_at=? WHERE id=?`, end.Format(time.RFC3339Nano), a.SessionID)
		if err := s.RecoverGoals(ctx, g.BotID); err != nil {
			t.Fatal(err)
		}
		if err := s.SettleGoal(ctx, a.Lease(), ""); err != nil {
			t.Fatal(err)
		}
	}
	a := claim(boundary.Add(-time.Second))
	if a.RequestLimit != 2 || a.ToolLimit != 1 || a.DeadlineMS-a.StartedMS != 40000 {
		t.Fatal(a)
	}
	leased := WithGoalLease(ctx, a.Lease())
	if _, err := s.AdmitRequest(leased, mainAdmission(a.SessionID, "unsent")); err != nil {
		t.Fatal(err)
	}
	if err := s.SettleRequest(ctx, "unsent", Settlement{To: RequestFailed, Reason: "pre_send"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AdmitRequest(leased, mainAdmission(a.SessionID, "sent")); err != nil {
		t.Fatal(err)
	}
	owner := RunOwner{SessionID: a.SessionID, RunID: a.RunID, Epoch: a.Epoch}
	if _, err := s.AppendAnsweredForRun(ctx, owner, "sent", assistant("report"), "display only", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.AdmitGoalTool(ctx, a.Lease()); err != nil {
		t.Fatal(err)
	}
	paused := doRoutine(t, s, r, "pause")
	if _, err := s.AdmitRequest(leased, mainAdmission(a.SessionID, "paused")); !errors.Is(err, ErrBotConflict) {
		t.Fatal("admitted during pause", err)
	}
	settle(a, time.UnixMilli(a.StartedMS+37).UTC())
	r = doRoutine(t, s, paused, "enable")
	b := claim(boundary.Add(-500 * time.Millisecond))
	if b.Ordinal != 2 || b.RequestLimit != 1 || b.ToolLimit != 0 || b.DeadlineMS-b.StartedMS != 40000-37 {
		t.Fatal("same Episode charged twice, refunded, or assigned a new slot", b)
	}
	if err := s.AdmitGoalTool(ctx, b.Lease()); !errors.Is(err, ErrGoalBudget) {
		t.Fatal("spent last Episode tool", err)
	}
	settle(b, boundary.Add(time.Second))
	g = quotaGoal(t, s, r)
	if g.Budget != (CampaignBudget{Limits: p.Limits, Attempts: 2, Requests: 1, Tools: 1, ActiveMS: 1537}) {
		t.Fatal(g.Budget)
	}
	if count(t, s, `SELECT count(*) FROM routine_usage WHERE grant_id=? AND episode_id=? AND window_ms=? AND attempts=1`, r.GrantID, a.EpisodeID, boundary.AddDate(0, -1, 0).UnixMilli()) != 2 {
		t.Fatal("settlement moved the reservation into another month")
	}
	if _, err := s.claimGoal(ctx, g.ID, g.Revision, "worker", func() time.Time { return boundary.Add(time.Minute) }); !errors.Is(err, ErrGoalBudget) {
		t.Fatal("monthly rollover renewed Episode", err)
	}
	got := quotaGoal(t, s, r)
	if got.State != "blocked" || got.Reason != "budget_episode" || got.Fence != b.Fence || got.Budget != g.Budget || count(t, s, `SELECT count(*) FROM goal_attempts`) != 2 {
		t.Fatal(got)
	}
}

func TestRoutineQuotaDowngradeBeforeFirstClaim(t *testing.T) {
	s := provStore(t)
	p := routineSpecForTest()
	p.EpisodeLimits = &RoutineQuota{Attempts: 1, Requests: 1, ActiveMS: 30000}
	r := routineProposal(t, s, botIntent(t, s), p)
	// Exercise 0045 with a pre-0056 proposal. The fixture stages its sentinel
	// without a model request; leave no newer epoch for 0056 to protect.
	recSQL(t, s, `UPDATE sessions SET context_base_seq=NULL WHERE id='private'
		AND NOT EXISTS (SELECT 1 FROM request_envelopes WHERE session_id=sessions.id)`)
	dir := filepath.Dir(s.Path())
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	set, err := migrate.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	if from, to, err := migrate.Downgrade(t.Context(), dir, set, 44); err == nil || !strings.Contains(err.Error(), "0045_routine_usage") || from != to {
		t.Fatal("unguarded proposal downgrade", from, to, err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if got, err := reopened.Routine(t.Context(), r.ID); err != nil || got.Spec.EpisodeLimits == nil || *got.Spec.EpisodeLimits != *p.EpisodeLimits || got.Digest != r.Digest {
		t.Fatal(got, err)
	}
}

func TestRoutineQuotaRecovery(t *testing.T) {
	for _, phase := range []string{"reserved", "unknown", "revoked"} {
		t.Run(phase, func(t *testing.T) {
			ctx, s := t.Context(), provStore(t)
			p := routineSpecForTest()
			p.Limits.Tools = 1
			p.EpisodeLimits = &RoutineQuota{Attempts: 1, Requests: 2, ActiveMS: 30000}
			r := doRoutine(t, s, doRoutine(t, s, routineProposal(t, s, botIntent(t, s), p), "approve"), "enable")
			g := quotaGoal(t, s, r)
			var a GoalAttempt
			var err error
			if phase == "reserved" {
				a, err = s.ClaimGoal(ctx, g.ID, g.Revision, "worker")
				if err != nil {
					t.Fatal(err)
				}
			} else {
				a = campaignRun(t, s, g)
				if err := s.AdmitGoalTool(ctx, a.Lease()); !errors.Is(err, ErrGoalBudget) {
					t.Fatal("zero Episode tools became unlimited", err)
				}
				if phase == "unknown" {
					leased := WithGoalLease(ctx, a.Lease())
					if _, err := s.AdmitRequest(leased, mainAdmission(a.SessionID, "inflight")); err != nil {
						t.Fatal(err)
					}
					if _, err := s.AdmitRequest(leased, mainAdmission(a.SessionID, "retry")); !errors.Is(err, ErrGoalBudget) {
						t.Fatal("admitted around pending envelope", err)
					}
				} else {
					doRoutine(t, s, r, "revoke")
					finish(t, s, a.SessionID, "failed")
					recSQL(t, s, `UPDATE sessions SET updated_at=? WHERE id=?`, time.UnixMilli(a.StartedMS+51).UTC().Format(time.RFC3339Nano), a.SessionID)
				}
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
			if _, err := reopened.Reconcile(ctx, a.SessionID); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := reopened.RecoverGoals(ctx, r.BotID); err != nil {
					t.Fatal(err)
				}
			}
			got := quotaGoal(t, reopened, r)
			want := CampaignBudget{Limits: p.Limits}
			switch phase {
			case "reserved":
				if got.State != "ready" {
					t.Fatal(got)
				}
				if _, err := reopened.claimGoal(ctx, g.ID, got.Revision, "retry", func() time.Time { return time.UnixMilli(got.DueMS) }); err != nil {
					t.Fatal("unadmitted reservation charged the Episode", err)
				}
			case "unknown":
				want.Attempts, want.UnknownRequests, want.UnknownMS = 1, 1, 30000
				if got.State != "blocked" || got.Reason != "budget_unknown" {
					t.Fatal(got)
				}
				if _, err := reopened.ClaimGoal(ctx, g.ID, got.Revision, "retry"); !errors.Is(err, ErrInvalidTransition) {
					t.Fatal("admission after unknown settlement", err)
				}
			case "revoked":
				want.Attempts, want.ActiveMS = 1, 51
				if got.State != "cancelled" {
					t.Fatal(got)
				}
			}
			usage := CampaignBudget{Limits: p.Limits}
			err = reopened.db.QueryRow(`SELECT attempts,requests,tools,active_ms,unknown_requests,unknown_ms FROM routine_usage WHERE attempt_id=? AND grant_id=? AND episode_id=? AND window_ms IS NULL`, a.ID, r.GrantID, a.EpisodeID).
				Scan(&usage.Attempts, &usage.Requests, &usage.Tools, &usage.ActiveMS, &usage.UnknownRequests, &usage.UnknownMS)
			if err != nil || usage != want || got.Budget != want {
				t.Fatal(usage, got.Budget, want, err)
			}
		})
	}
}
