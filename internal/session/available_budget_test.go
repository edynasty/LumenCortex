package session

import (
	"database/sql"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/dispatch"
	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestAvailableBudgetHandoffUTC(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	p := routineSpecForTest()
	p.Limits.Tools = 2
	p.Limits.DeadlineMS = time.Now().Add(72 * time.Hour).UnixMilli()
	p.EpisodeLimits = &RoutineQuota{Attempts: 2, Requests: 4, Tools: 2, ActiveMS: 60000}
	p.Window = &RoutineWindow{Period: "daily", MaxEpisodes: 1, Limits: *p.EpisodeLimits}
	r, _ := quotaWatch(t, s, p)
	g := quotaGoal(t, s, r)
	// The standard fixture expires in one hour. Authorize this test's
	// synthetic boundary before issuing the execution grant.
	recSQL(t, s, `UPDATE bot_authority SET expires_at=? WHERE bot_id=?`, time.UnixMilli(p.Limits.DeadlineMS).UTC().Format(time.RFC3339Nano), g.BotID)
	b := BotBinding{ID: "binding", BotID: g.BotID, AuthorityRevision: g.AuthorityRevision, WorkspaceID: "work", DBIncarnation: "target", CanonicalPath: t.TempDir()}
	if err := s.PutBotBinding(ctx, b); err != nil {
		t.Fatal(err)
	}
	cmd := dispatch.Command{BotID: g.BotID, AuthorityRevision: g.AuthorityRevision, Actor: "owner", ConfigDigest: sha("b"), IntentDigest: "hmac-" + sha("a"), Spec: dispatch.Spec{GoalID: g.ID, BindingID: b.ID, Objective: "check", Harness: dispatch.Native, Activation: "ready_only", FinalSHA256: sha("c"), Limits: dispatch.Limits{Requests: 3, Tools: 1, WallMS: 50000, DeadlineMS: g.Limits.DeadlineMS}}}
	for _, action := range []string{"prepareOrder", "authorize"} {
		cmd.Action, cmd.OperationID = action, "handoff-"+action
		out, err := s.DispatchCommand(ctx, cmd)
		if err != nil {
			t.Fatal(action, err)
		}
		cmd.OrderID, cmd.Digest, cmd.Revision, cmd.BindingID = out.OrderID, out.Digest, out.Revision, b.ID
	}
	orders, err := s.DispatchOrders(ctx, g.ID)
	if err != nil || len(orders) != 1 {
		t.Fatal(orders, err)
	}
	cmd.OrderID, cmd.Digest, cmd.Revision = orders[0].ID, orders[0].Digest, orders[0].Revision
	boundary := time.Now().UTC().Truncate(24 * time.Hour).Add(48 * time.Hour)
	before, after := boundary.Add(-time.Second), boundary.Add(time.Second)
	a, err := s.claimGoal(ctx, g.ID, g.Revision, "worker", func() time.Time { return before })
	if err != nil {
		t.Fatal(err)
	}
	lease := a.Lease()
	if _, _, err := s.BeginRun(ctx, a.SessionID, RunStart{RunID: "run1", GoalLease: &lease, Input: &protocol.Message{Role: "user", Content: g.Objective}}); err != nil {
		t.Fatal(err)
	}
	a, err = s.GoalAttempt(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	owner := RunOwner{SessionID: a.SessionID, RunID: a.RunID, Epoch: a.Epoch}
	leased := WithGoalLease(ctx, lease)
	if _, err := s.AdmitRequest(leased, mainAdmission(a.SessionID, "req")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AppendAnsweredForRun(ctx, owner, "req", assistant("dispatch"), "", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.AdmitGoalTool(ctx, lease); err != nil {
		t.Fatal(err)
	}
	recSQL(t, s, `INSERT INTO derived_origins(session_id,run_id,kind,target_ref,source_kind,source_ref,origin_class,derived_from,lineage_complete,execution_id,tool_name,args_digest,outcome,created_at,updated_at)
 VALUES(?,?,'execution','work','request','req','tool_execution','call#1',1,'handoff','workspace_dispatch',?,'admitted',?,?)`, a.SessionID, a.RunID, sha("a"), before.Format(time.RFC3339Nano), before.Format(time.RFC3339Nano))
	cmd.Action, cmd.DispatchID = "start", "job"
	if err := s.writeTx(ctx, func(c *sql.Conn) error {
		_, err := startDispatch(ctx, c, cmd, a, SentinelStage{ID: "job", ExecutionID: "handoff"}, before.UnixMilli())
		return err
	}); err != nil {
		t.Fatal("conditional handoff", err)
	}
	if err := s.AdmitGoalTool(ctx, lease); !errors.Is(err, ErrGoalBudget) {
		t.Fatal("spent after handoff", err)
	}
	if _, err := s.AdmitRequest(leased, mainAdmission(a.SessionID, "late")); !errors.Is(err, ErrGoalBudget) {
		t.Fatal("late request", err)
	}
	recSQL(t, s, `UPDATE derived_origins SET outcome='completed',coverage='complete' WHERE execution_id='handoff'`)
	status := "interrupted"
	stop := json.RawMessage(`{"kind":"sentinel:dispatch_pending"}`)
	if err := s.Update(ctx, a.SessionID, Patch{Owner: &owner, Status: &status, Error: &stop}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordRunOutcome(ctx, owner, status, verify.Report{}, "", true, -1); err != nil {
		t.Fatal(err)
	}
	recSQL(t, s, `UPDATE sessions SET updated_at=? WHERE id=?`, before.Add(100*time.Millisecond).Format(time.RFC3339Nano), a.SessionID)
	if err := s.writeTx(ctx, func(c *sql.Conn) error { return finishGoal(ctx, c, lease, "", true, after.UnixMilli()) }); err != nil {
		t.Fatal(err)
	}
	g = quotaGoal(t, s, r)
	if g.State != "waiting_dispatch" || g.Budget.Requests != 1 || g.Budget.Attempts != 1 || g.Budget.Tools != 1 || g.Budget.ActiveMS != 100 {
		t.Fatalf("double debit or rejected promotion: %+v", g)
	}
	if count(t, s, `SELECT count(*) FROM bot_dispatch_reservations WHERE dispatch_id='job' AND state='held' AND window_ms=? AND grant_id=?`, before.Truncate(24*time.Hour).UnixMilli(), r.GrantID) != 1 {
		t.Fatal("handoff migrated billing windows")
	}
	if count(t, s, `SELECT sum(requests) FROM routine_campaign_usage WHERE grant_id=? AND window_ms=?`, r.GrantID, before.Truncate(24*time.Hour).UnixMilli()) != 4 {
		t.Fatal("window lost original charge or included the control reservation twice")
	}
}

func TestAvailableBudgetExternalAndBackfill(t *testing.T) {
	ctx := t.Context()
	s, g, _ := v2Order(t)
	u := topupFor(g, Routine{})
	u.After = u.Before
	u.After.MaxExtDispatches, u.After.MaxExtWallMS = 1, 7000
	if _, err := s.UpdateGoalBudgetV2(ctx, u, "approve-external", "owner", "hmac-"+sha("a")); err != nil {
		t.Fatal(err)
	}
	g, err := s.Goal(ctx, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	if g.Budget.MaxExtDispatches != 1 || g.Budget.MaxExtWallMS != 7000 || g.Digest != u.Digest {
		t.Fatal(g)
	}
	g = controlGoal(t, s, g, "authorize")
	a := campaignRun(t, s, g)
	completedGoalRun(t, s, a, "incomplete")
	if err := s.SettleGoal(ctx, a.Lease(), ""); err != nil {
		t.Fatal(err)
	}
	recSQL(t, s, `INSERT INTO campaign_ledger(attempt_id,kind,unit_id,state) VALUES(?1,'request','a','unknown'),(?1,'request','b','unknown'),(?1,'tool','one','unknown')`, a.ID)
	recSQL(t, s, `UPDATE campaign_budgets SET unknown_requests=1 WHERE goal_id=?`, g.ID)
	for range 2 {
		if err := s.BackfillCampaignUncertainty(ctx); err != nil {
			t.Fatal(err)
		}
	}
	g, err = s.Goal(ctx, g.ID)
	if err != nil || g.Budget.UnknownRequests != 2 || g.Budget.UnknownTools != 1 || g.Budget.UnknownAttempts != 0 {
		t.Fatal(g, err)
	}
	p, err := s.AvailableBudget(ctx, g)
	if err != nil || p.Available.Requests != 8 || p.Available.Tools != 2 || p.Available.ExtWallMS != 7000 {
		t.Fatal(p, err)
	}
	err = s.writeTx(ctx, func(c *sql.Conn) error {
		o := dispatch.Order{Spec: dispatch.Spec{SpecVersion: 2, Harness: dispatch.OMP, Limits: dispatch.Limits{WallMS: 7000, ExternalFallback: true}}}
		_, err := dispatchCapacity(ctx, c, g, Routine{}, o, a.StartedMS)
		if err != nil {
			return err
		}
		o.Limits.WallMS++
		if _, err := dispatchCapacity(ctx, c, g, Routine{}, o, a.StartedMS); !errors.Is(err, ErrGoalBudget) {
			t.Fatal("external wall cap ignored", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestAvailableBudgetHeldAndControl(t *testing.T) {
	ctx := t.Context()
	s, g, cmd := v2Order(t)
	for _, action := range []string{"authorize", "start"} {
		cmd.Action, cmd.OperationID = action, "budget-"+action
		if _, err := s.DispatchCommand(ctx, cmd); err != nil {
			t.Fatal(err)
		}
	}
	recSQL(t, s, `UPDATE campaign_budgets SET requests=2 WHERE goal_id=?`, g.ID)
	recSQL(t, s, `UPDATE bot_dispatch_reservations SET max_requests=6`)
	g, err := s.Goal(ctx, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.AvailableBudget(ctx, g)
	if err != nil || p.Available.Requests != 2 || p.Reserved.Requests != 6 || p.Reserved.Attempts != 1 {
		t.Fatal("wrong projection", p, err)
	}
	// Exercise Claim's own protection, independent of scheduler selection.
	recSQL(t, s, `UPDATE goals SET state='ready',due_ms=1,reason='' WHERE goal_id=?`, g.ID)
	a, err := s.ClaimGoal(ctx, g.ID, g.Revision, "worker")
	if err != nil || a.RequestLimit != 2 || a.ToolLimit != 2 {
		t.Fatal("claim oversubscribed", a, err)
	}
	if _, err := s.AvailableBudget(ctx, g); !errors.Is(err, ErrBotConflict) {
		t.Fatal("combined snapshots", err)
	}
}

func TestAvailableBudgetLiveAttempt(t *testing.T) {
	ctx := t.Context()
	s, p := goalFixture(t)
	g := readyGoal(t, s, p)
	a, err := s.ClaimGoal(ctx, g.ID, g.Revision, "worker")
	if err != nil {
		t.Fatal(err)
	}
	if a.RequestLimit != 8 {
		t.Fatalf("unexpected reservation: %+v", a)
	}
	err = s.writeTx(ctx, func(c *sql.Conn) error {
		o := dispatch.Order{Spec: dispatch.Spec{Limits: dispatch.Limits{Requests: 3, WallMS: 1000}}}
		_, err := dispatchCapacity(ctx, c, g, Routine{}, o, a.StartedMS)
		if !errors.Is(err, ErrGoalBudget) {
			t.Errorf("live attempt is missing from admission: %v", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestAvailableBudgetPublishBeforeExhaustion(t *testing.T) {
	ctx := t.Context()
	s, _, cmd := deliveryFixture(t, false)
	recSQL(t, s, `UPDATE goals SET state='ready',reason='reduce_pending',due_ms=1 WHERE goal_id=?`, cmd.GoalID)
	if _, err := s.ClaimGoal(ctx, cmd.GoalID, cmd.ExpectedRevision, "worker"); !errors.Is(err, ErrBotConflict) {
		t.Fatalf("model while publication pending: %v", err)
	}
	g, err := s.Goal(ctx, cmd.GoalID)
	if err != nil || g.State != "waiting_publish" || g.Budget.Attempts != 1 || g.ActiveAttempt != "" {
		t.Fatalf("unpublished candidate lost: %+v %v", g, err)
	}
}
