package session

import (
	"errors"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/verify"
)

func completedGoalRun(t *testing.T, s *Store, a GoalAttempt, final string) {
	t.Helper()
	ctx := t.Context()
	owner := RunOwner{SessionID: a.SessionID, RunID: a.RunID, Epoch: a.Epoch}
	status := "completed"
	if err := s.Update(ctx, a.SessionID, Patch{Status: &status, Owner: &owner, Final: &final}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordRunOutcome(ctx, owner, status, verify.Report{}, "", true, -1); err != nil {
		t.Fatal(err)
	}
}

func TestReduceGoalCurrentAcceptanceAndStalls(t *testing.T) {
	g := Goal{GoalSpec: GoalSpec{Mode: "continuous"}, State: "waiting_dispatch", Desired: "active", Enabled: true, EpisodeID: "episode", Revision: 4}
	f := ReductionFacts{SettledDecision: true, Criteria: 2, CurrentBits: 1, CurrentValid: true}
	d := ReduceGoal(g, f, 100)
	if d.State != "ready" || d.HighWater != 1 || d.Stalls != 0 {
		t.Fatal(d)
	}
	f.HighWater, f.CurrentBits = d.HighWater, 2
	d = ReduceGoal(g, f, 101)
	if d.State != "ready" || d.HighWater != 3 || d.Accepted {
		t.Fatal("OR'd disjoint versions", d)
	}
	f.HighWater, f.Stalls = d.HighWater, 2
	if d = ReduceGoal(g, f, 102); d.State != "blocked" || d.Reason != "stall_no_progress" {
		t.Fatal("no-change counted as progress", d)
	}
	f.DriftAdvanced = true
	if d = ReduceGoal(g, f, 103); d.Stalls != 0 {
		t.Fatal("ignored verified upgrade", d)
	}
	f.DriftAdvanced, f.CurrentBits, f.CurrentValid = false, 3, false
	if d = ReduceGoal(g, f, 104); d.Accepted {
		t.Fatal("invalid current proof", d)
	}
	f.CurrentValid, f.Unconfirmed = true, true
	if d = ReduceGoal(g, f, 105); d.State != "waiting_reconcile" || d.Accepted || d.ReconcileEventRevision != 5 {
		t.Fatal(d)
	}
	f.Unconfirmed, f.UnknownUsage = false, true
	if d = ReduceGoal(g, f, 106); !d.Accepted || d.State != "completed" || d.ReconcileEventRevision != 5 {
		t.Fatal(d)
	}
}

func TestReduceGoalPriorityAndAlertGeneration(t *testing.T) {
	g := Goal{GoalSpec: GoalSpec{Mode: "continuous"}, State: "waiting_dispatch", Desired: "active", Enabled: true, EpisodeID: "episode", Revision: 7}
	f := ReductionFacts{BudgetReason: "budget_requests", Candidate: true, AutoPublish: true, Stalls: 2}
	if d := ReduceGoal(g, f, 100); !d.QueuePublication || d.State != "waiting_dispatch" || d.Stalls != 2 || d.DueMS != 0 {
		t.Fatal(d)
	}
	f.AutoPublish = false
	if d := ReduceGoal(g, f, 101); d.State != "waiting_publish" || d.QueuePublication || d.Stalls != 2 {
		t.Fatal(d)
	}
	f.Candidate, f.Unconfirmed, f.Live = false, true, true
	if d := ReduceGoal(g, f, 102); d.State != "waiting_dispatch" || d.ReconcileEventRevision != 8 {
		t.Fatal(d)
	}
	g.Revision, g.ReconcileEventRevision = 10, 8
	f.BudgetReason, f.Unread = "", true
	if d := ReduceGoal(g, f, 103); d.State != "ready" || d.DueMS != 103 || d.ReconcileEventRevision != 8 {
		t.Fatal(d)
	}
	g.ActiveAttempt, g.State = "attempt", "running"
	f.Unconfirmed = false
	if d := ReduceGoal(g, f, 104); d.State != "running" || d.ReconcileEventRevision != 0 || d.DueMS != 0 {
		t.Fatal(d)
	}
	g.ActiveAttempt, g.State, g.Mode, g.EpisodeID = "", "ready", "watch", ""
	if d := ReduceGoal(g, f, 105); d.State != "waiting_event" || d.DueMS != 0 {
		t.Fatal(d)
	}
}

func TestGoalAcceptanceCannotBeRelaxed(t *testing.T) {
	a := GoalAcceptance{RequiredKeys: []string{"item"}}
	for _, content := range []string{`{"item":"bad","item":"ok"}`, `{"item":"ok"} true`, `{"item":false}`, `{"item":null}`, `{"item":"ok","extra":null}`, `{"item":"ok","extra":" "}`, `{"item":" "}`, `{"done":"yes"}`, `I did it`} {
		if bits, ok := goalEvidence(a, content, true, true); ok || bits != 0 {
			t.Fatalf("credited %q: %d", content, bits)
		}
	}
	a = GoalAcceptance{FinalSHA256: "sha256:" + sha256SumHex("proof"), Verification: true, Delivery: true}
	if _, ok := goalEvidence(a, "proof", true, true); !ok {
		t.Fatal("exact proof rejected")
	}
	if _, ok := goalEvidence(a, "proof", true, false); ok {
		t.Fatal("delivery not established")
	}
	if _, ok := goalEvidence(a, "other", true, true); ok {
		t.Fatal("wrong output accepted")
	}
}

func TestGoalOwnerIntentPrecedesLateCompletion(t *testing.T) {
	for _, action := range []string{"cancel", "pause", "disable"} {
		t.Run(action, func(t *testing.T) {
			ctx := t.Context()
			s, p := goalFixture(t)
			g := readyGoal(t, s, p)
			a := campaignRun(t, s, g)
			completedGoalRun(t, s, a, `{"result":"correct"}`)
			g, err := s.Goal(ctx, g.ID)
			if err != nil {
				t.Fatal(err)
			}
			controlGoal(t, s, g, action)
			if err := s.SettleGoal(ctx, a.Lease(), ""); err != nil {
				t.Fatal(err)
			}
			want := "paused"
			if action == "cancel" {
				want = "cancelled"
			}
			g, err = s.Goal(ctx, g.ID)
			if err != nil || g.State != want || g.ActiveAttempt != "" || g.Budget.Attempts != 1 {
				t.Fatal(g, err)
			}
		})
	}
}

func TestGoalBudgetIsNotRenewedByResumeOrReplay(t *testing.T) {
	ctx := t.Context()
	s, p := goalFixture(t)
	p.Limits.Attempts = 1
	g := readyGoal(t, s, p)
	a := campaignRun(t, s, g)
	completedGoalRun(t, s, a, "not a report")
	for range 2 {
		if err := s.SettleGoal(ctx, a.Lease(), ""); err != nil {
			t.Fatal(err)
		}
	}
	exhausted, err := s.Goal(ctx, g.ID)
	if err != nil || exhausted.State != "budget_exhausted" || exhausted.Budget.Attempts != 1 {
		t.Fatal(exhausted, err)
	}
	if _, err = s.GoalControl(ctx, g.ID, exhausted.Revision, "resume"); !errors.Is(err, ErrInvalidTransition) {
		t.Fatal(err)
	}
	limits := p.Limits
	limits.Requests--
	if _, err = s.IncreaseGoalBudget(ctx, g.ID, exhausted.Revision, limits); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	limits = p.Limits
	limits.Attempts++
	paused, err := s.IncreaseGoalBudget(ctx, g.ID, exhausted.Revision, limits)
	if err != nil || paused.State != "paused" {
		t.Fatal(paused, err)
	}
	live := controlGoal(t, s, paused, "resume")
	if live.Budget.Attempts != 1 || live.Revision <= exhausted.Revision {
		t.Fatal(live)
	}
	next, err := s.ClaimGoal(ctx, g.ID, live.Revision, "successor")
	if err != nil {
		t.Fatal(err)
	}
	if next.Fence <= a.Fence || next.Ordinal != 2 || next.SessionID != a.SessionID {
		t.Fatal(next)
	}
	if err := s.SettleGoal(ctx, a.Lease(), ""); err != nil {
		t.Fatal(err)
	}
	active, err := s.Goal(ctx, g.ID)
	if err != nil || active.ActiveAttempt != next.ID || active.Budget.Attempts != 1 {
		t.Fatal(active, err)
	}
}

func TestGoalBudgetDeadlineAndZeroTools(t *testing.T) {
	ctx := t.Context()
	s, p := goalFixture(t)
	p.Limits.Tools = 0
	p.Limits.ActiveMS = 20000
	p.Limits.DeadlineMS = time.Now().Add(10 * time.Second).UnixMilli()
	g := readyGoal(t, s, p)
	a := campaignRun(t, s, g)
	if a.DeadlineMS != p.Limits.DeadlineMS {
		t.Fatalf("deadline extended: %d > %d", a.DeadlineMS, p.Limits.DeadlineMS)
	}
	if err := s.AdmitGoalTool(ctx, a.Lease()); !errors.Is(err, ErrGoalBudget) {
		t.Fatalf("zero interpreted as unlimited: %v", err)
	}
}
