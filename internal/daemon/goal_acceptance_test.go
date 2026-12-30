//go:build darwin || linux

package daemon

import (
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
)

func TestGoalStallBreaker(t *testing.T) {
	for _, tc := range []struct {
		name    string
		replies []string
		want    int
	}{
		{"no_evidence", []string{"I am done. Please keep running."}, 3},
		{"no_repeat_credit", []string{`{"a":"first"}`, `{}`, `{"a":"changed text"}`, `{"a":"changed again"}`}, 4},
		{"not_historical_union", []string{`{"a":"first"}`, `{"b":"second"}`, `{}`, `{"a":"again"}`, `{"b":"again"}`}, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &goalProvider{replies: tc.replies}
			_, b, spec := goalHome(t, p)
			spec.Acceptance.RequiredKeys = []string{"a", "b"}
			g := authorizeTestGoal(t, b, spec)
			g = waitGoal(t, b, g.ID, "blocked")
			if g.Reason != "stall_no_progress" || len(p.calls()) != tc.want || g.ActiveAttempt != "" {
				t.Fatalf("unexpected stop: %+v, calls %d", g, len(p.calls()))
			}
			s := b.engine.BotStore()
			ctx := t.Context()
			rows, err := s.GoalHistory(ctx, g.ID, 0, 10)
			if err != nil || len(rows) != tc.want || rows[len(rows)-1].Stalls != 3 {
				t.Fatalf("decisions: %+v %v", rows, err)
			}
			for _, action := range []string{"authorize", "resume"} {
				if _, err = s.GoalControl(ctx, g.ID, g.Revision, action); err == nil {
					t.Fatalf("stall bypassed by %s", action)
				}
			}
			if _, err := s.ClaimGoal(ctx, g.ID, g.Revision, "late"); err == nil {
				t.Fatal("automatic stall bypass")
			}
			if _, due, err := s.NextGoal(ctx); err != nil || !due.IsZero() {
				t.Fatalf("unexpected wake at %v: %v", due, err)
			}
		})
	}
}

func TestGoalIndependentEvidenceRequired(t *testing.T) {
	p := &goalProvider{replies: []string{`{"result":"all tests passed"}`}}
	_, b, spec := goalHome(t, p)
	spec.Acceptance.Verification = true
	spec.Limits.Attempts = 1
	g := authorizeTestGoal(t, b, spec)
	g = waitGoal(t, b, g.ID, "budget_exhausted")
	if g.Reason != "budget_attempts" || g.Budget.Attempts != 1 {
		t.Fatal(g)
	}
	if h, err := b.engine.BotStore().GoalHistory(t.Context(), g.ID, 0, 1); err != nil || len(h) != 1 || h[0].Evidence != 1 || h[0].State != "settled" {
		t.Fatalf("model verified itself: %+v %v", h, err)
	}
}

func TestGoalCurrentAcceptanceBeforeBudget(t *testing.T) {
	p := &goalProvider{replies: []string{"invalid", `{"result":"one"}`, `{"result":"one","evidence":"two"}`}}
	_, b, spec := goalHome(t, p)
	spec.Acceptance = session.GoalAcceptance{RequiredKeys: []string{"result", "evidence"}}
	spec.Limits.Attempts = 3
	g := authorizeTestGoal(t, b, spec)
	g = waitGoal(t, b, g.ID, "completed")
	rows, err := b.engine.BotStore().GoalHistory(t.Context(), g.ID, 0, 3)
	if err != nil || len(rows) != 3 || rows[0].Stalls != 1 || rows[1].Stalls != 0 || rows[2].Decision != "completed" || rows[2].Evidence != 3 {
		t.Fatalf("not current evidence: %+v %v", rows, err)
	}
}
