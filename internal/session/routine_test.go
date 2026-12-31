package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/pluginapi"
)

func routineSpecForTest() RoutineSpec {
	return RoutineSpec{Title: "Owner already approved", Objective: "Produce a report", Mode: "continuous", Trigger: RoutineTrigger{Kind: "once"},
		RequestedTools: []string{}, Acceptance: GoalAcceptance{RequiredKeys: []string{"result"}},
		Limits: CampaignLimits{Attempts: 3, Requests: 4, Tools: 0, ActiveMS: 360000, DeadlineMS: time.Now().Add(time.Hour).UnixMilli()}}
}

func routineProposal(t *testing.T, s *Store, turn BotTurn, p RoutineSpec) Routine {
	t.Helper()
	ctx := t.Context()
	claim := claimBot(t, s, turn)
	o := startBot(t, s, claim)
	body, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	stage, err := PrepareSentinel("propose_routine", body)
	if err != nil {
		t.Fatal(err)
	}
	stage.ExecutionID = "propose1"
	if err := s.writeTx(ctx, func(c *sql.Conn) error { return stageProposal(ctx, c, stage, o, Goal{}, claim) }); err != nil {
		t.Fatal(err)
	}
	status := "completed"
	if err := s.Update(ctx, o.SessionID, Patch{Status: &status, Owner: &o}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordRunOutcome(ctx, o, status, verify.Report{}, "", true, -1); err != nil {
		t.Fatal(err)
	}
	if err := s.SettleBotTurn(ctx, claim.ID, claim.Fence, ""); err != nil {
		t.Fatal(err)
	}
	r, err := s.Routine(ctx, stage.ID)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func routineAction(ctx context.Context, s *Store, r Routine, action, operation string) (Routine, error) {
	return s.ControlRoutine(ctx, r.ID, r.Revision, r.Digest, action, "owner", operation, "hmac-sha256:"+sha256SumHex(operation), "", 0)
}

func doRoutine(t *testing.T, s *Store, r Routine, action string) Routine {
	t.Helper()
	out, err := routineAction(t.Context(), s, r, action, newGoalID("op_"))
	if err != nil {
		t.Fatalf("%s from %s: %v", action, r.State, err)
	}
	return out
}

func TestRoutineRejectsAmbientCapabilitiesAndSelectors(t *testing.T) {
	for name, change := range map[string]func(*RoutineSpec){
		"skill":            func(p *RoutineSpec) { p.RequestedTools = []string{"read_skill"}; p.Limits.Tools = 1 },
		"recursive":        func(p *RoutineSpec) { p.RequestedTools = []string{"propose_routine"}; p.Limits.Tools = 1 },
		"zero-tool-budget": func(p *RoutineSpec) { p.RequestedTools = []string{"show_card"} },
		"wakeup":           func(p *RoutineSpec) { p.RequestedTools = []string{"wakeup_schedule"}; p.Limits.Tools = 1 },
		"wildcard": func(p *RoutineSpec) {
			p.Mode = "watch"
			p.Trigger = RoutineTrigger{Kind: "runtime_event", Source: "*", EventType: "run.stopped"}
		},
		"fake-timer": func(p *RoutineSpec) {
			p.Mode = "watch"
			p.Trigger = RoutineTrigger{Kind: "runtime_event", Source: routineTimerSource, EventType: "routine.slot"}
		},
		"unbounded-discovery": func(p *RoutineSpec) { p.Discovery = true },
		"unbounded-budget":    func(p *RoutineSpec) { p.Limits.Attempts = 0 },
		"model-acceptance":    func(p *RoutineSpec) { p.Acceptance = GoalAcceptance{} },
		"frequency": func(p *RoutineSpec) {
			p.Mode = "watch"
			p.Trigger = RoutineTrigger{Kind: "interval", IntervalSeconds: 59}
		},
		"bound-timer": func(p *RoutineSpec) {
			p.Mode = "watch"
			p.BindingID = "workspace"
			p.Trigger = RoutineTrigger{Kind: "interval", IntervalSeconds: 60}
		},
		"untrusted-zone": func(p *RoutineSpec) { p.Trigger.Timezone = "Local" },
	} {
		t.Run(name, func(t *testing.T) {
			p := routineSpecForTest()
			change(&p)
			body, err := json.Marshal(p)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := PrepareSentinel("propose_routine", body); !errors.Is(err, ErrInvalid) {
				t.Fatalf("unsafe contract: %v", err)
			}
		})
	}
}

func TestRoutineApprovalSeparateActivationAndReceiptReplay(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	p := routineSpecForTest()
	at := time.Now().UTC().Truncate(time.Millisecond).Add(5 * time.Minute)
	p.Trigger.At = at.Format(time.RFC3339Nano)
	r := routineProposal(t, s, botIntent(t, s), p)
	if r.State != "proposed" || r.GrantID != "" || r.GoalID != "" || count(t, s, `SELECT count(*) FROM goals`)+count(t, s, `SELECT count(*) FROM routine_grants`) != 0 {
		t.Fatal(r)
	}
	if _, err := routineAction(ctx, s, r, "enable", "early"); !errors.Is(err, ErrInvalidTransition) {
		t.Fatal(err)
	}
	stale := r
	stale.Digest = "sha256:" + strings.Repeat("a", 64)
	if _, err := routineAction(ctx, s, stale, "approve", "wrong"); !errors.Is(err, ErrBotConflict) {
		t.Fatal(err)
	}
	approved := doRoutine(t, s, r, "approve")
	if approved.State != "approved_disabled" || approved.GrantID == "" || approved.GoalID != "" || approved.Spec.RequestedTools == nil || len(approved.Spec.RequestedTools) != 0 {
		t.Fatal(approved)
	}
	if _, err := routineAction(ctx, s, r, "approve", "other-owner"); !errors.Is(err, ErrBotConflict) {
		t.Fatal(err)
	}
	if err := s.AdvanceRoutines(ctx, at); err != nil {
		t.Fatal(err)
	}
	if id, _, err := s.NextGoal(ctx); err != nil || id != "" {
		t.Fatal(id, err)
	}
	enabled, err := routineAction(ctx, s, approved, "enable", "activate")
	if err != nil || enabled.State != "enabled" || enabled.GoalID == "" {
		t.Fatal(enabled, err)
	}
	if id, due, err := s.NextGoal(ctx); err != nil || id != enabled.GoalID || !due.Equal(at) {
		t.Fatal(id, due, err)
	}
	paused := doRoutine(t, s, enabled, "pause")
	peer, err := Open(filepath.Dir(s.Path()))
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	replayed, err := routineAction(ctx, peer, approved, "enable", "activate")
	if err != nil || replayed.Revision != enabled.Revision || replayed.GoalID != enabled.GoalID || replayed.State != "enabled" || replayed.Spec.RequestedTools == nil {
		t.Fatal(replayed, err)
	}
	if _, err := routineAction(ctx, peer, paused, "enable", "activate"); !errors.Is(err, ErrBotConflict) {
		t.Fatal(err)
	}
	g, err := s.Goal(ctx, enabled.GoalID)
	if err != nil || g.State != "paused" {
		t.Fatal(g, err)
	}
	for _, action := range []string{"resume", "disable", "cancel"} {
		if _, err := s.GoalControl(ctx, g.ID, g.Revision, action); !errors.Is(err, ErrInvalidTransition) {
			t.Fatal(action, err)
		}
	}
	limits := g.Limits
	limits.Attempts++
	if _, err := s.IncreaseGoalBudget(ctx, g.ID, g.Revision, limits); err == nil {
		t.Fatal("generic campaign increase widened the grant")
	}
	disabled := doRoutine(t, s, paused, "disable")
	if g, err := s.Goal(ctx, enabled.GoalID); err != nil || g.Enabled || g.Desired != "paused" {
		t.Fatal(g, err)
	}
	resumed := doRoutine(t, s, disabled, "enable")
	if resumed.GoalID != g.ID || resumed.GrantID != enabled.GrantID || count(t, s, `SELECT count(*) FROM goals`) != 1 || count(t, s, `SELECT count(*) FROM routine_grants`) != 1 {
		t.Fatal(resumed)
	}
	if _, due, err := s.NextGoal(ctx); err != nil || !due.Equal(at) {
		t.Fatal(due, err)
	}
	g, err = s.Goal(ctx, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimGoal(ctx, g.ID, g.Revision, "early"); !errors.Is(err, ErrInvalidTransition) {
		t.Fatal("premature execution", err)
	}
	if err := s.AdvanceRoutines(ctx, time.UnixMilli(p.Limits.DeadlineMS)); err != nil {
		t.Fatal(err)
	}
	if expired, err := s.GoalRoutine(ctx, g.ID); err != nil || expired.State != "expired" || expired.GrantRevision != 2 {
		t.Fatal(expired, err)
	}
	if id, _, err := s.NextGoal(ctx); err != nil || id != "" {
		t.Fatal(id, err)
	}
}

func TestRoutineGrantRevokedBeforeLateSettlement(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	p := routineSpecForTest()
	p.RequestedTools = []string{"show_card"}
	p.Limits.Tools = 1
	r := doRoutine(t, s, doRoutine(t, s, routineProposal(t, s, botIntent(t, s), p), "approve"), "enable")
	g, err := s.Goal(ctx, r.GoalID)
	if err != nil {
		t.Fatal(err)
	}
	other := readyGoal(t, s, g.GoalSpec)
	a := campaignRun(t, s, g)
	body, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	stage, err := PrepareSentinel("propose_routine", body)
	if err != nil {
		t.Fatal(err)
	}
	stage.ExecutionID = "recursive"
	o := RunOwner{SessionID: a.SessionID, RunID: a.RunID, Epoch: a.Epoch}
	if err := s.writeTx(ctx, func(c *sql.Conn) error { return stageProposal(ctx, c, stage, o, g, BotTurn{}) }); !errors.Is(err, ErrInvalidTransition) {
		t.Fatal("unattended proposal", err)
	}
	revoked := doRoutine(t, s, r, "revoke")
	if revoked.State != "revoked" || revoked.GrantRevision != 2 || revoked.GrantID != r.GrantID {
		t.Fatal(revoked)
	}
	if err := s.AdmitGoalTool(ctx, a.Lease()); err == nil {
		t.Fatal("tool admitted after revocation")
	}
	if got, err := s.Goal(ctx, g.ID); err != nil || got.State != "cancelling" || got.ActiveAttempt != a.ID {
		t.Fatal(got, err)
	}
	completedGoalRun(t, s, a, `{"result":"late"}`)
	for range 2 {
		if err := s.SettleGoal(ctx, a.Lease(), ""); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := s.Goal(ctx, g.ID); err != nil || got.State != "cancelled" || got.ActiveAttempt != "" || got.Budget.Attempts != 1 {
		t.Fatal(got, err)
	}
	if _, err := routineAction(ctx, s, revoked, "enable", "revive"); !errors.Is(err, ErrInvalidTransition) {
		t.Fatal(err)
	}
	if id, _, err := s.NextGoal(ctx); err != nil || id != other.ID {
		t.Fatal("revocation leaked to an independent owner", id, err)
	}
}

func TestRoutineWatchSourceFencePreservesLiveSettlement(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	p := routineSpecForTest()
	p.Mode = "watch"
	p.Trigger = RoutineTrigger{Kind: "runtime_event", Source: "private", EventType: "run.stopped"}
	r := doRoutine(t, s, doRoutine(t, s, routineProposal(t, s, botIntent(t, s), p), "approve"), "enable")
	g, err := s.Goal(ctx, r.GoalID)
	if err != nil {
		t.Fatal(err)
	}
	w, page := watchEventForTest(t, s, g)
	if err := s.IngestWatchPage(ctx, w, s.DBIncarnation(), page, time.Now()); err != nil {
		t.Fatal(err)
	}
	g, err = s.Goal(ctx, r.GoalID)
	if err != nil || g.State != "ready" {
		t.Fatal(g, err)
	}
	a := campaignRun(t, s, g)
	if _, err := s.RevokeSession(ctx, p.Trigger.Source, "privacy"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Goal(ctx, g.ID); err != nil || got.Desired != "cancelled" || got.State != "cancelling" || got.ActiveAttempt != a.ID {
		t.Fatal(got, err)
	}
	if count(t, s, `SELECT count(*) FROM goal_events WHERE state='assigned'`) != 1 {
		t.Fatal("manual watch trigger settled a live routine's event")
	}
	owner := RunOwner{SessionID: a.SessionID, RunID: a.RunID, Epoch: a.Epoch}
	status := "completed"
	if err := s.Update(ctx, a.SessionID, Patch{Owner: &owner, Status: &status}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordRunOutcome(ctx, owner, status, verify.Report{}, "", true, -1); !errors.Is(err, ErrFenced) {
		t.Fatal("accepted evidence after source revocation", err)
	}
	if err := s.SettleGoal(ctx, a.Lease(), ""); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Goal(ctx, g.ID); err != nil || got.State != "cancelled" || got.ActiveAttempt != "" {
		t.Fatal(got, err)
	}
}

func TestRoutineRecoveryUsesTerminalTimeAndCurrentAuthority(t *testing.T) {
	for _, phase := range []string{"before_deadline", "at_deadline", "revoked"} {
		t.Run(phase, func(t *testing.T) {
			ctx, s := t.Context(), provStore(t)
			p := routineSpecForTest()
			p.Limits.DeadlineMS = time.Now().Add(time.Minute).UnixMilli()
			r := doRoutine(t, s, doRoutine(t, s, routineProposal(t, s, botIntent(t, s), p), "approve"), "enable")
			a := campaignRun(t, s, quotaGoal(t, s, r))
			completedGoalRun(t, s, a, `{"result":"verified"}`)
			stopped, want := a.StartedMS+25, "completed"
			switch phase {
			case "revoked":
				doRoutine(t, s, r, "revoke")
				want = "cancelled"
			case "at_deadline":
				stopped, want = a.DeadlineMS, "blocked"
			}
			recSQL(t, s, `UPDATE sessions SET updated_at=? WHERE id=?`, time.UnixMilli(stopped).UTC().Format(time.RFC3339Nano), a.SessionID)
			dir := filepath.Dir(s.Path())
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			db, err := Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			after := func() time.Time { return time.UnixMilli(p.Limits.DeadlineMS + 60000) }
			for range 2 {
				if err := db.recoverGoals(ctx, r.BotID, after); err != nil {
					t.Fatal(err)
				}
				if err := db.AdvanceRoutines(ctx, after()); err != nil {
					t.Fatal(err)
				}
			}
			g := quotaGoal(t, db, r)
			if g.State != want || g.ActiveAttempt != "" || g.Budget.Attempts != 1 || g.Budget.ActiveMS != stopped-a.StartedMS || count(t, db, `SELECT count(*) FROM goal_decisions`) != 1 {
				t.Fatal(g)
			}
			got, err := db.Routine(ctx, r.ID)
			if want == "cancelled" {
				want = "revoked"
			}
			if err != nil || got.State != want {
				t.Fatal(got, err)
			}
		})
	}
}

func TestRoutineScopeAndHighWaterArePinned(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	turn := botIntent(t, s)
	b := BotBinding{ID: "bound", BotID: turn.BotID, WorkspaceID: "allowed", CanonicalPath: t.TempDir(), DBIncarnation: "inc1", AuthorityRevision: turn.AuthorityRevision}
	if err := s.PutBotBinding(ctx, b); err != nil {
		t.Fatal(err)
	}
	turn.BindingID = b.ID
	p := routineSpecForTest()
	p.Mode = "watch"
	p.BindingID = b.ID
	p.Trigger = RoutineTrigger{Kind: "runtime_event", Source: "watched", EventType: "run.stopped"}
	r := doRoutine(t, s, routineProposal(t, s, turn, p), "approve")
	enable := func(r Routine, incarnation string, cursor uint64) (Routine, error) {
		return s.ControlRoutine(ctx, r.ID, r.Revision, r.Digest, "enable", "owner", newGoalID("op_"), "hmac-"+sha("a"), incarnation, cursor)
	}
	if _, err := enable(r, "other-db", 17); !errors.Is(err, ErrBotAuthority) || count(t, s, `SELECT count(*) FROM goals`) != 0 {
		t.Fatal("failed activation escaped transaction", err)
	}
	r, err := enable(r, b.DBIncarnation, 17)
	if err != nil {
		t.Fatal(err)
	}
	if got := watchOne(t, s); got.After != 17 {
		t.Fatal(got)
	}
	r = doRoutine(t, s, r, "disable")
	r, err = enable(r, b.DBIncarnation, 144)
	if err != nil {
		t.Fatal(err)
	}
	if got := watchOne(t, s); got.After != 17 {
		t.Fatal("cursor reset on resume", got)
	}
	if err := s.AdvanceBotScope(ctx, b); err != nil {
		t.Fatal(err)
	}
	if watches, err := s.WaitingWatches(ctx); err != nil || len(watches) != 0 {
		t.Fatal(watches, err)
	}
	if got, err := s.Routine(ctx, r.ID); err != nil || got.State != "revoked" || got.GrantRevision != 2 {
		t.Fatal(got, err)
	}
}

func TestRoutineApprovalRaceAndTerminalFailure(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	r := routineProposal(t, s, botIntent(t, s), routineSpecForTest())
	type result struct {
		r   Routine
		err error
	}
	winners := make(chan result, 2)
	for _, op := range []string{"approve1", "approve2"} {
		go func() { out, err := routineAction(ctx, s, r, "approve", op); winners <- result{out, err} }()
	}
	ok, lost := <-winners, <-winners
	if lost.err == nil {
		ok, lost = lost, ok
	}
	if ok.err != nil || !errors.Is(lost.err, ErrBotConflict) || count(t, s, `SELECT count(*) FROM routine_grants`) != 1 {
		t.Fatal(ok, lost)
	}
	enabled := doRoutine(t, s, ok.r, "enable")
	g, err := s.Goal(ctx, enabled.GoalID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.BlockGoal(ctx, g, "event_source_unavailable"); err != nil {
		t.Fatal(err)
	}
	blocked, err := s.Routine(ctx, r.ID)
	if err != nil || blocked.State != "blocked" || blocked.Reason != "event_source_unavailable" {
		t.Fatal(blocked, err)
	}
	if _, err := routineAction(ctx, s, blocked, "enable", "bypass"); !errors.Is(err, ErrInvalidTransition) {
		t.Fatal(err)
	}
}

func TestRoutineTimerSlotNeverEntersRuntimePoll(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	p := routineSpecForTest()
	p.Mode = "watch"
	p.Limits.Attempts = 1
	slot := time.Now().UTC().Truncate(time.Millisecond).Add(-time.Second)
	p.Trigger = RoutineTrigger{Kind: "interval", At: slot.Add(-8 * time.Minute).Format(time.RFC3339Nano), IntervalSeconds: 60, Timezone: "UTC"}
	r := doRoutine(t, s, doRoutine(t, s, routineProposal(t, s, botIntent(t, s), p), "approve"), "enable")
	if watches, err := s.WaitingWatches(ctx); err != nil || len(watches) != 0 {
		t.Fatal(watches, err)
	}
	if due, err := s.WatchDeadline(ctx); err != nil || !due.IsZero() {
		t.Fatal(due, err)
	}
	if due, err := s.NextRoutineDue(ctx); err != nil || !due.Equal(slot.Add(-8*time.Minute)) {
		t.Fatal(due, err)
	}
	if err := s.IngestWatchPage(ctx, WatchCursor{ID: r.GoalID}, s.DBIncarnation(), RuntimeEventPage{}, time.Now()); !errors.Is(err, ErrInvalidTransition) {
		t.Fatal(err)
	}
	for range 3 {
		if err := s.AdvanceRoutines(ctx, slot); err != nil {
			t.Fatal(err)
		}
	}
	g, err := s.Goal(ctx, r.GoalID)
	if err != nil || g.State != "ready" || count(t, s, `SELECT count(*) FROM goal_episodes`) != 1 {
		t.Fatal(g, err)
	}
	if _, err := s.CreateGoal(ctx, g.GoalSpec); !errors.Is(err, ErrInvalid) {
		t.Fatal("reserved source accepted", err)
	}
	if _, cursor, err := s.GoalEpisodeEvent(ctx, g.EpisodeID); err != nil || cursor != slot.UnixMilli() {
		t.Fatal(cursor, err)
	}
	a := campaignRun(t, s, g)
	completedGoalRun(t, s, a, `{"result":"done"}`)
	if err := s.SettleGoal(ctx, a.Lease(), ""); err != nil {
		t.Fatal(err)
	}
	if err := s.AdvanceRoutines(ctx, slot.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Routine(ctx, r.ID); err != nil || got.State != "blocked" || got.Reason != "budget_attempts" || count(t, s, `SELECT count(*) FROM goal_episodes`) != 1 {
		t.Fatal(got, err)
	}
}

func TestRoutineDiscoveryExactSourceAndWorkIdentity(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	p := routineSpecForTest()
	p.Mode = "watch"
	p.Discovery = true
	p.Trigger = RoutineTrigger{Kind: "runtime_event", Source: "private", EventType: "run.stopped"}
	r := doRoutine(t, s, doRoutine(t, s, routineProposal(t, s, botIntent(t, s), p), "approve"), "enable")
	w := watchOne(t, s)
	if err := s.IngestWatchPage(ctx, w, s.DBIncarnation(), RuntimeEventPage{Cursor: w.After, HighWatermark: w.After}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if count(t, s, `SELECT count(*) FROM goal_episodes`) != 0 {
		t.Fatal("empty scan created work")
	}
	for _, e := range []pluginapi.Event{
		{ID: "wrong-type", Type: "tool.start", SessionID: "private", RunID: "other"},
		{ID: "no-work-key", Type: p.Trigger.EventType, SessionID: "private"},
		{ID: "first", Type: p.Trigger.EventType, SessionID: "private", TaskID: "work1", RunID: "run1"},
		{ID: "reported-again", Type: p.Trigger.EventType, SessionID: "private", TaskID: "work1", RunID: "run2"},
		{ID: "distinct", Type: p.Trigger.EventType, SessionID: "private", TaskID: "work2", RunID: "run3"},
	} {
		if _, err := s.AppendRuntimeEvent(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	page, err := s.QueryRuntimeEvents(ctx, RuntimeEventQuery{SessionID: "private", Type: p.Trigger.EventType, After: w.After})
	if err != nil || len(page.Events) != 4 {
		t.Fatal(page, err)
	}
	page.Events[1].TaskID = "forged"
	if err := s.IngestWatchPage(ctx, w, s.DBIncarnation(), page, time.Now()); !errors.Is(err, ErrBotAuthority) {
		t.Fatal(err)
	}
	page.Events[1].TaskID = "work1"
	for range 2 {
		if err := s.IngestWatchPage(ctx, w, s.DBIncarnation(), page, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if count(t, s, `SELECT count(*) FROM goal_events`) != 2 || count(t, s, `SELECT count(*) FROM goal_events WHERE state='assigned' AND source_event_id='first'`) != 1 {
		t.Fatal("wrong candidate set")
	}
	g, err := s.Goal(ctx, r.GoalID)
	if err != nil {
		t.Fatal(err)
	}
	a := campaignRun(t, s, g)
	completedGoalRun(t, s, a, `{"result":"accepted"}`)
	if err := s.SettleGoal(ctx, a.Lease(), ""); err != nil {
		t.Fatal(err)
	}
	r = doRoutine(t, s, doRoutine(t, s, r, "pause"), "enable")
	pending := watchOne(t, s)
	if !pending.Pending || pending.After != page.Cursor {
		t.Fatal(pending)
	}
	if err := s.IngestWatchPage(ctx, pending, s.DBIncarnation(), RuntimeEventPage{Cursor: pending.After, HighWatermark: pending.After}, time.Now()); err != nil {
		t.Fatal(err)
	}
	g, err = s.Goal(ctx, r.GoalID)
	if err != nil || g.Budget.Attempts != 1 {
		t.Fatal(g, err)
	}
	if id, _, err := s.GoalEpisodeEvent(ctx, g.EpisodeID); err != nil || id != "distinct" {
		t.Fatal(id, err)
	}
	if _, err := s.RevokeSession(ctx, "private", "privacy"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Routine(ctx, r.ID); err != nil || got.State != "revoked" || got.Spec.Objective != "" || got.GrantRevision != 2 {
		t.Fatal(got, err)
	}
	if got, err := s.Goal(ctx, g.ID); err != nil || got.Objective != "" || got.Desired != "cancelled" {
		t.Fatal(got, err)
	}
}
