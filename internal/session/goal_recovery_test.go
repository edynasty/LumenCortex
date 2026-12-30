package session

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestGoalRecoveryInspectsUnknownEffectOnce(t *testing.T) {
	ctx := t.Context()
	s, p := goalFixture(t)
	g := readyGoal(t, s, p)
	a := campaignRun(t, s, g)
	effect := ExecutionAdmission{SessionID: a.SessionID, RunID: a.RunID, ExecutionID: "external", RequestID: "answer", ToolName: "mcp__post", ToolCallID: "call:cb1", ParentToolCallID: "call", ArgsDigest: sha("b"), PreUnavailable: true}
	if err := s.AdmitExecution(ctx, effect); err != nil {
		t.Fatal(err)
	}
	// Model a crash after an external publish and before CommitToolResult.
	path := filepath.Join(t.TempDir(), "outbox")
	if err := os.WriteFile(path, []byte("delivered"), 0600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(s.Path())
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopen, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopen.Close()
	if err := reopen.ReconcileOnOpen(ctx, a.SessionID); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := reopen.RecoverGoals(ctx, g.BotID); err != nil {
			t.Fatal(err)
		}
	}
	g, err = reopen.Goal(ctx, g.ID)
	if err != nil || g.State != "blocked" || g.Reason != "effect_outcome_unknown" || g.ActiveAttempt != "" || g.Budget.Attempts != 1 || g.Budget.UnknownMS == 0 {
		t.Fatal(g, err)
	}
	inspected, err := reopen.InspectGoal(ctx, g.ID, g.Revision)
	if err != nil {
		t.Fatal(err)
	}
	list, err := reopen.GoalEffects(ctx, g.ID)
	if err != nil || len(list) != 1 || list[0].Disposition != "external_unknown" || list[0].Outcome != "outcome_unknown" {
		t.Fatal(list, err)
	}
	choice := list[0]
	choice.Resolution = "applied"
	if _, err := reopen.ResolveGoalEffect(ctx, g.ID, g.Revision, choice); !errors.Is(err, ErrBotConflict) {
		t.Fatal(err)
	}
	resolved, err := reopen.ResolveGoalEffect(ctx, g.ID, inspected.Revision, choice)
	if err != nil || resolved.State != "blocked" {
		t.Fatal(resolved, err)
	}
	if _, err := reopen.ClaimGoal(ctx, g.ID, resolved.Revision, "another"); !errors.Is(err, ErrInvalidTransition) {
		t.Fatal(err)
	}
	orig, err := reopen.Execution(ctx, effect.ExecutionID)
	if err != nil || orig.Outcome != OutcomeUnknown {
		t.Fatal(orig, err)
	}
	if content, err := os.ReadFile(path); err != nil || string(content) != "delivered" {
		t.Fatalf("external state changed: %q %v", content, err)
	}
	if _, due, err := reopen.NextGoal(ctx); err != nil || !due.IsZero() {
		t.Fatal(due, err)
	}
}

func TestGoalRecoveryFencesAndTerminalProof(t *testing.T) {
	for _, phase := range []string{"reserved", "running", "missing-outcome", "accepted", "revoked", "deleted"} {
		t.Run(phase, func(t *testing.T) {
			ctx := t.Context()
			s, p := goalFixture(t)
			g := readyGoal(t, s, p)
			if _, _, err := s.BeginRun(ctx, g.ControlSessionID, RunStart{RunID: "unleased"}); !errors.Is(err, ErrRunAdmission) {
				t.Fatalf("unleased continuation: %v", err)
			}
			if phase == "reserved" {
				a, err := s.ClaimGoal(ctx, g.ID, g.Revision, "first")
				if err != nil {
					t.Fatal(err)
				}
				if _, err = s.db.Exec(`UPDATE goal_attempts SET lease_ms=0 WHERE attempt_id=?`, a.ID); err != nil {
					t.Fatal(err)
				}
				if err = s.SettleGoal(ctx, a.Lease(), "cancelled"); !errors.Is(err, ErrBotConflict) {
					t.Fatal(err)
				}
				if _, err = s.ClaimGoal(ctx, g.ID, g.Revision, "second"); !errors.Is(err, ErrBotConflict) {
					t.Fatal(err)
				}
				if err = s.RecoverGoals(ctx, g.BotID); err != nil {
					t.Fatal(err)
				}
				out, err := s.Goal(ctx, g.ID)
				if err != nil || out.State != "ready" || out.ActiveAttempt != "" || out.Budget.Attempts != 0 {
					t.Fatal(out, err)
				}
				return
			}
			a := campaignRun(t, s, g)
			if phase == "running" {
				if err := s.RecoverGoals(ctx, g.BotID); !errors.Is(err, ErrBotBusy) {
					t.Fatalf("stole live Run: %v", err)
				}
				return
			}
			if phase == "missing-outcome" {
				finish(t, s, a.SessionID, "completed")
			} else {
				completedGoalRun(t, s, a, `{"result":"done"}`)
			}
			if phase == "revoked" {
				if err := s.RevokeBot(ctx, g.BotID, g.AuthorityRevision, "authority_revoked"); err != nil {
					t.Fatal(err)
				}
			}
			if phase == "deleted" {
				if _, _, err := s.BeginPrivacyDeletion(ctx, []string{a.SessionID}); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 {
				if err := s.RecoverGoals(ctx, g.BotID); err != nil {
					t.Fatal(err)
				}
			}
			got, err := s.Goal(ctx, g.ID)
			if err != nil || got.Budget.Attempts != 1 || got.ActiveAttempt != "" {
				t.Fatal(got, err)
			}
			if phase == "accepted" {
				if got.State != "completed" {
					t.Fatal(got)
				}
			} else if got.State != "blocked" {
				t.Fatal(got)
			}
			if phase == "deleted" && got.Objective != "" {
				t.Fatal("private objective survived deletion")
			}
		})
	}
}
