package session

import (
	"database/sql"
	"errors"
	"testing"
	"time"
)

func topupFor(g Goal, r Routine) BudgetUpdate {
	b := BudgetLimits{CampaignLimits: g.Limits, MaxExtDispatches: g.Budget.MaxExtDispatches, MaxExtWallMS: g.Budget.MaxExtWallMS}
	u := BudgetUpdate{BotID: g.BotID, GoalID: g.ID, Digest: g.Digest, Revision: g.Revision, RoutineID: r.ID, RoutineDigest: r.Digest, RoutineRevision: r.Revision, GrantID: r.GrantID, GrantRevision: r.GrantRevision, Before: b, After: b}
	u.After.Requests++
	return u
}

func TestBudgetUpdateWatchPreservesApproval(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	p := routineSpecForTest()
	p.Limits.Requests = 1
	r, slot := quotaWatch(t, s, p)
	g := quotaGoal(t, s, r)
	a := campaignRun(t, s, g)
	if _, err := s.AdmitRequest(WithGoalLease(ctx, a.Lease()), mainAdmission(a.SessionID, "request")); err != nil {
		t.Fatal(err)
	}
	owner := RunOwner{SessionID: a.SessionID, RunID: a.RunID, Epoch: a.Epoch}
	if _, err := s.AppendAnsweredForRun(ctx, owner, "request", assistant("done"), "private display", nil); err != nil {
		t.Fatal(err)
	}
	completedGoalRun(t, s, a, `{"result":"done"}`)
	if err := s.SettleGoal(ctx, a.Lease(), ""); err != nil {
		t.Fatal(err)
	}
	g = quotaGoal(t, s, r)
	original := r
	r, err := s.GoalRoutine(ctx, g.ID)
	if err != nil || r.State != "blocked" || r.Reason != "budget_requests" || g.State != "budget_exhausted" || g.EpisodeID != "" {
		t.Fatalf("missing concrete exhaustion: %+v %+v %v", r, g, err)
	}
	u := topupFor(g, r)
	intent := "hmac-" + sha("b")
	wrong := u
	wrong.GrantID = "other"
	if _, err := s.UpdateGoalBudgetV2(ctx, wrong, "bad", "owner", intent); err == nil {
		t.Fatal("accepted unrelated grant")
	}
	out, err := s.UpdateGoalBudgetV2(ctx, u, "topup", "owner", intent)
	if err != nil || out.State != "waiting_event" {
		t.Fatal(out, err)
	}
	updated := quotaGoal(t, s, r)
	active, err := s.GoalRoutine(ctx, g.ID)
	if err != nil || active.State != "enabled" || active.GrantID != original.GrantID || active.Digest != original.Digest || active.Spec.Limits != p.Limits || updated.Digest != g.Digest || updated.Budget.Requests != 1 || updated.EpisodeID != "" || updated.Limits.Requests != 2 {
		t.Fatal(active, updated, err)
	}
	if err := s.AdvanceRoutines(ctx, slot.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	next := quotaGoal(t, s, r)
	if next.State != "ready" || next.EpisodeID == "" || next.EpisodeID == a.EpisodeID {
		t.Fatal(next)
	}
	b, err := s.ClaimGoal(ctx, g.ID, next.Revision, "worker")
	if err != nil || b.RequestLimit != 1 {
		t.Fatal(b, err)
	}
	if rec, err := s.GoalBudgetUpdate(ctx, "topup", "owner", intent); err != nil || rec != out {
		t.Fatal("replay inferred from mutable goal", rec, err)
	}
	if rec, err := s.UpdateGoalBudgetV2(ctx, u, "topup", "owner", intent); err != nil || rec != out {
		t.Fatal("lost idempotency", rec, err)
	}
	if _, err := s.GoalBudgetUpdate(ctx, "topup", "other", intent); !errors.Is(err, ErrBotConflict) {
		t.Fatal("cross-actor replay", err)
	}
	recSQL(t, s, `UPDATE campaign_budgets SET max_requests=max_requests+1 WHERE goal_id=?`, g.ID)
	if err := s.writeTx(ctx, func(c *sql.Conn) error {
		modified, err := readGoal(ctx, c, g.ID)
		if err != nil {
			return err
		}
		_, err = admittedRoutine(ctx, c, modified, b.StartedMS)
		return err
	}); !errors.Is(err, ErrBotAuthority) {
		t.Fatal("unapproved widening accepted", err)
	}
}

func TestBudgetUpdateNoRevival(t *testing.T) {
	for _, which := range []string{"revoked", "stall_no_progress", "expired", "disabled"} {
		t.Run(which, func(t *testing.T) {
			ctx, s := t.Context(), provStore(t)
			r, _ := quotaWatch(t, s, routineSpecForTest())
			g := quotaGoal(t, s, r)
			recSQL(t, s, `UPDATE campaign_budgets SET requests=max_requests WHERE goal_id=?`, g.ID)
			recSQL(t, s, `UPDATE goals SET state='budget_exhausted',reason='budget_requests',due_ms=NULL,revision=revision+1 WHERE goal_id=?`, g.ID)
			switch which {
			case "revoked":
				recSQL(t, s, `UPDATE routine_grants SET state='revoked',revision=revision+1 WHERE grant_id=?`, r.GrantID)
			case "stall_no_progress":
				recSQL(t, s, `UPDATE routines SET reason='stall_no_progress' WHERE routine_id=?`, r.ID)
			case "expired":
				recSQL(t, s, `UPDATE routines SET state='expired' WHERE routine_id=?`, r.ID)
			case "disabled":
				recSQL(t, s, `UPDATE session_goal_policy SET enabled=0 WHERE session_id=?`, g.ControlSessionID)
			}
			g = quotaGoal(t, s, r)
			r, err := s.GoalRoutine(ctx, g.ID)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.UpdateGoalBudgetV2(ctx, topupFor(g, r), "topup", "owner", "hmac-"+sha("a")); err == nil {
				t.Fatal("revived without authorization")
			}
			if got := quotaGoal(t, s, r); got.State != "budget_exhausted" || got.Limits != g.Limits || got.Budget != g.Budget {
				t.Fatal(got)
			}
		})
	}
}
