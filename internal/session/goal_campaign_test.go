package session

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/protocol"
)

func campaignRun(t *testing.T, s *Store, g Goal) GoalAttempt {
	t.Helper()
	ctx := t.Context()
	a, err := s.ClaimGoal(ctx, g.ID, g.Revision, "worker")
	if err != nil {
		t.Fatal(err)
	}
	lease := a.Lease()
	start := RunStart{RunID: "run1", GoalLease: &lease, Input: &protocol.Message{Role: "user", Content: g.Objective}}
	if _, _, err := s.BeginRun(ctx, a.SessionID, start); err != nil {
		t.Fatal(err)
	}
	a, err = s.GoalAttempt(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestGoalCampaignAdmission(t *testing.T) {
	ctx := t.Context()
	s, p := goalFixture(t)
	g := readyGoal(t, s, p)
	other := readyGoal(t, s, p)
	a := campaignRun(t, s, g)
	adm := mainAdmission(a.SessionID, "protected")
	if _, err := s.AdmitRequest(ctx, adm); !errors.Is(err, ErrRunAdmission) {
		t.Fatalf("lost goal context: %v", err)
	}
	stale := a.Lease()
	stale.Fence++
	if _, err := s.AdmitRequest(WithGoalLease(ctx, stale), adm); !errors.Is(err, ErrBotConflict) {
		t.Fatalf("stale request: %v", err)
	}
	if err := s.AdmitGoalTool(ctx, stale); !errors.Is(err, ErrBotConflict) {
		t.Fatalf("stale tool: %v", err)
	}
	leased := WithGoalLease(ctx, a.Lease())
	for _, bad := range []RequestAdmission{
		mainAdmission(other.ControlSessionID, "wrong-session"),
		{RequestID: "wrong-run", SessionID: a.SessionID, RunID: "another", Purpose: PurposeAutoEffort},
		autoAdmission(a.SessionID, "unbound"),
	} {
		if _, err := s.AdmitRequest(leased, bad); !errors.Is(err, ErrRunAdmission) {
			t.Fatalf("%s: %v", bad.RequestID, err)
		}
	}
	live, err := s.Goal(ctx, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	controlGoal(t, s, live, "pause")
	if _, err := s.AdmitRequest(leased, adm); !errors.Is(err, ErrBotConflict) {
		t.Fatalf("paused request: %v", err)
	}
	if err := s.AdmitGoalTool(ctx, a.Lease()); !errors.Is(err, ErrBotConflict) {
		t.Fatalf("paused tool: %v", err)
	}
	if count(t, s, `SELECT count(*) FROM request_envelopes`)+count(t, s, `SELECT count(*) FROM campaign_ledger`) != 0 {
		t.Fatal("a rejected admission left durable work")
	}
}

func TestGoalCampaignReservationAtomicity(t *testing.T) {
	s, p := goalFixture(t)
	p.Limits.Requests = 1
	g := readyGoal(t, s, p)
	a := campaignRun(t, s, g)
	ctx := WithGoalLease(t.Context(), a.Lease())
	if _, err := s.db.Exec(`CREATE TRIGGER refuse_envelope BEFORE INSERT ON request_envelopes
		WHEN NEW.request_id='refused' BEGIN SELECT RAISE(ABORT,'refused'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AdmitRequest(ctx, mainAdmission(a.SessionID, "refused")); err == nil {
		t.Fatal("injected envelope failure was ignored")
	}
	if _, err := s.AdmitRequest(ctx, mainAdmission(a.SessionID, "last")); err != nil {
		t.Fatalf("rolled back write consumed the last reservation: %v", err)
	}
	if _, err := s.AdmitRequest(ctx, mainAdmission(a.SessionID, "racing")); !errors.Is(err, ErrGoalBudget) {
		t.Fatalf("in-flight reservation lost: %v", err)
	}
	if err := s.SettleRequest(ctx, "last", Settlement{To: RequestFailed, Reason: "pre_send"}); err != nil {
		t.Fatal(err)
	}
	finish(t, s, a.SessionID, "failed")
	if _, err := s.AdmitRequest(ctx, mainAdmission(a.SessionID, "late")); !errors.Is(err, ErrRunSuperseded) {
		t.Fatalf("lease outlived its execution: %v", err)
	}
	if err := s.AdmitGoalTool(ctx, a.Lease()); !errors.Is(err, ErrRunSuperseded) {
		t.Fatalf("late tool: %v", err)
	}
}

func TestGoalCampaignEnvelopeAndToolLimits(t *testing.T) {
	s, p := goalFixture(t)
	p.Limits.Requests, p.Limits.Tools = 2, 1
	g := readyGoal(t, s, p)
	a := campaignRun(t, s, g)
	ctx := WithGoalLease(t.Context(), a.Lease())
	if _, err := s.AdmitRequest(ctx, mainAdmission(a.SessionID, "local")); err != nil {
		t.Fatal(err)
	}
	if err := s.SettleRequest(ctx, "local", Settlement{To: RequestFailed, Reason: "pre_send"}); err != nil {
		t.Fatal(err)
	}
	judge := autoAdmission(a.SessionID, "judge")
	judge.RunID = a.RunID
	if _, err := s.AdmitRequest(ctx, judge); err != nil {
		t.Fatal(err)
	}
	if err := s.SettleRequest(ctx, "judge", Settlement{To: RequestAnswered}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AdmitRequest(ctx, mainAdmission(a.SessionID, "main")); err != nil {
		t.Fatalf("confirmed pre-send failure consumed quota: %v", err)
	}
	owner := RunOwner{SessionID: a.SessionID, RunID: a.RunID, Epoch: a.Epoch}
	usage := &protocol.Usage{PromptTokens: 9000, CompletionTokens: 200, TotalTokens: 9200}
	if _, err := s.AppendAnsweredForRun(ctx, owner, "main", assistant("report"), "display only", usage); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AdmitRequest(ctx, mainAdmission(a.SessionID, "extra")); !errors.Is(err, ErrGoalBudget) {
		t.Fatalf("request limit: %v", err)
	}
	if err := s.AdmitGoalTool(ctx, a.Lease()); err != nil {
		t.Fatal(err)
	}
	if err := s.AdmitGoalTool(ctx, a.Lease()); !errors.Is(err, ErrGoalBudget) {
		t.Fatalf("tool limit: %v", err)
	}
	finish(t, s, a.SessionID, "failed")
	for range 2 {
		if err := s.SettleGoal(ctx, a.Lease(), ""); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Goal(ctx, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	b := got.Budget
	if b.Attempts != 1 || b.Requests != 2 || b.Tools != 1 || b.UnknownRequests != 0 || b.Exhausted(a.StartedMS) != "budget_requests" {
		t.Fatalf("expected logical requests, not cumulative tokens or repeated settlement: %+v", b)
	}
	if count(t, s, `SELECT count(*) FROM campaign_ledger WHERE attempt_id=? AND unit_id='local' AND state='released'`, a.ID) != 1 ||
		count(t, s, `SELECT count(*) FROM campaign_ledger WHERE attempt_id=? AND state='spent'`, a.ID) != 3 {
		t.Fatal("incorrect per-unit receipts")
	}
}

func TestGoalCampaignUnknownStopsRetry(t *testing.T) {
	s, p := goalFixture(t)
	g := readyGoal(t, s, p)
	a := campaignRun(t, s, g)
	ctx := WithGoalLease(t.Context(), a.Lease())
	if _, err := s.AdmitRequest(ctx, mainAdmission(a.SessionID, "uncertain")); err != nil {
		t.Fatal(err)
	}
	if err := s.SettleRequest(ctx, "uncertain", Settlement{To: RequestUnknown, Reason: "timeout"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AdmitRequest(ctx, mainAdmission(a.SessionID, "retry")); !errors.Is(err, ErrGoalBudget) {
		t.Fatalf("retry after uncertain send: %v", err)
	}
	if err := s.AdmitGoalTool(ctx, a.Lease()); !errors.Is(err, ErrGoalBudget) {
		t.Fatalf("tool after uncertain send: %v", err)
	}
	finish(t, s, a.SessionID, "failed")
	if err := s.SettleGoal(ctx, a.Lease(), ""); err != nil {
		t.Fatal(err)
	}
	got, err := s.Goal(ctx, g.ID)
	if err != nil || got.State != "blocked" || got.Reason != "budget_unknown" || got.Budget.UnknownRequests != 1 || got.Budget.Requests != 0 || got.Budget.Tools != 0 {
		t.Fatal(got, err)
	}
}

func TestGoalCampaignRestart(t *testing.T) {
	for _, phase := range []string{"reserved", "admitted", "terminal"} {
		t.Run(phase, func(t *testing.T) {
			ctx := t.Context()
			s, p := goalFixture(t)
			p.Limits.Tools = 0
			g := readyGoal(t, s, p)
			var a GoalAttempt
			if phase == "reserved" {
				var err error
				a, err = s.ClaimGoal(ctx, g.ID, g.Revision, "worker")
				if err != nil {
					t.Fatal(err)
				}
			} else {
				a = campaignRun(t, s, g)
				if err := s.AdmitGoalTool(ctx, a.Lease()); !errors.Is(err, ErrGoalBudget) {
					t.Fatalf("zero tool grant: %v", err)
				}
				if phase == "admitted" {
					if _, err := s.AdmitRequest(WithGoalLease(ctx, a.Lease()), mainAdmission(a.SessionID, "in-flight")); err != nil {
						t.Fatal(err)
					}
				} else {
					finish(t, s, a.SessionID, "failed")
					at := time.UnixMilli(a.StartedMS + 37).UTC().Format(time.RFC3339Nano)
					if _, err := s.db.Exec(`UPDATE sessions SET updated_at=? WHERE id=?`, at, a.SessionID); err != nil {
						t.Fatal(err)
					}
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
			if err := reopened.writeTx(ctx, func(c *sql.Conn) error {
				return finishGoal(ctx, c, a.Lease(), "", true, time.Now().UnixMilli())
			}); err != nil {
				t.Fatal(err)
			}
			got, err := reopened.Goal(ctx, g.ID)
			if err != nil {
				t.Fatal(err)
			}
			want := CampaignBudget{Limits: p.Limits}
			switch phase {
			case "admitted":
				want.Attempts, want.UnknownRequests, want.UnknownMS = 1, 1, a.DeadlineMS-a.StartedMS
			case "terminal":
				want.Attempts, want.ActiveMS = 1, 37
			}
			if got.Budget != want {
				t.Fatalf("got %+v, want %+v", got.Budget, want)
			}
		})
	}
}
