package session

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/protocol"
)

func goalFixture(t *testing.T) (*Store, GoalSpec) {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	a := botIntent(t, s)
	return s, GoalSpec{BotID: a.BotID, AuthorityRevision: a.AuthorityRevision, Mode: "continuous", Objective: "return the report", Acceptance: GoalAcceptance{RequiredKeys: []string{"result"}}, Limits: CampaignLimits{Attempts: 5, Requests: 10, Tools: 3, ActiveMS: 600000, DeadlineMS: time.Now().Add(time.Hour).UnixMilli()}}
}
func readyGoal(t *testing.T, s *Store, p GoalSpec) Goal {
	t.Helper()
	g, err := s.CreateGoal(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	return controlGoal(t, s, g, "authorize")
}
func controlGoal(t *testing.T, s *Store, g Goal, action string) Goal {
	t.Helper()
	out, err := s.GoalControl(t.Context(), g.ID, g.Revision, action)
	if err != nil {
		t.Fatalf("%s %s: %v", g.State, action, err)
	}
	return out
}
func TestGoalControlCASAndPolicy(t *testing.T) {
	ctx := t.Context()
	s, p := goalFixture(t)
	bad := p
	bad.Acceptance = GoalAcceptance{}
	if _, err := s.CreateGoal(ctx, bad); !errors.Is(err, ErrInvalid) {
		t.Fatalf("accepted model-only goal: %v", err)
	}
	g, err := s.CreateGoal(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.ClaimGoal(ctx, g.ID, g.Revision, "owner"); !errors.Is(err, ErrInvalidTransition) {
		t.Fatal(err)
	}
	g = controlGoal(t, s, g, "authorize")
	if g.EpisodeID == "" || g.State != "ready" {
		t.Fatal(g)
	}
	if _, err = s.GoalControl(ctx, g.ID, 1, "cancel"); !errors.Is(err, ErrBotConflict) {
		t.Fatal(err)
	}
	g = controlGoal(t, s, g, "disable")
	if g.Enabled || g.State != "paused" {
		t.Fatal(g)
	}
	if _, err = s.GoalControl(ctx, g.ID, g.Revision, "resume"); !errors.Is(err, ErrInvalidTransition) {
		t.Fatal(err)
	}
	g = controlGoal(t, s, g, "enable")
	if g.State != "paused" {
		t.Fatal(g)
	}
	g = controlGoal(t, s, g, "resume")
	g = controlGoal(t, s, g, "cancel")
	for _, action := range []string{"pause", "resume", "authorize", "enable", "cancel"} {
		if _, err = s.GoalControl(ctx, g.ID, g.Revision, action); !errors.Is(err, ErrInvalidTransition) {
			t.Fatalf("resurrected by %s: %v", action, err)
		}
	}
}
func TestGoalConcurrentClaimAndAtomicRun(t *testing.T) {
	ctx := t.Context()
	s, p := goalFixture(t)
	g := readyGoal(t, s, p)
	winners := make(chan GoalAttempt, 8)
	var group sync.WaitGroup
	for range cap(winners) {
		group.Go(func() {
			a, err := s.ClaimGoal(ctx, g.ID, g.Revision, "worker")
			if err == nil {
				winners <- a
			} else if !errors.Is(err, ErrBotConflict) {
				t.Error(err)
			}
		})
	}
	group.Wait()
	close(winners)
	if len(winners) != 1 {
		t.Fatalf("%d owners", len(winners))
	}
	a := <-winners
	checkSlot := func(store *Store) {
		t.Helper()
		page, err := store.BotChats(ctx, g.BotID, g.AuthorityRevision, "", 1, nil)
		if err != nil || !page.Busy || page.TurnID != "" || page.Running != (BotChat{}) {
			t.Fatal("unsettled goal must hold the slot anonymously", page, err)
		}
	}
	checkSlot(s) // reserved, before BeginRun
	manual := BotTurn{ID: "manual", OperationID: "op", IntentDigest: "hmac-" + sha("a"), BotID: g.BotID, AuthorityRevision: g.AuthorityRevision, LeaseUntil: time.Now().Add(time.Minute)}
	if _, err := s.ClaimBotTurn(ctx, manual); !errors.Is(err, ErrBotBusy) {
		t.Fatal(err)
	}
	lease := a.Lease()
	lease.Fence++
	start := RunStart{RunID: "run1", Input: &protocol.Message{Role: "user", Content: g.Objective}, GoalLease: &lease}
	if _, _, err := s.BeginRun(ctx, a.SessionID, start); !errors.Is(err, ErrBotConflict) {
		t.Fatalf("stale lease: %v", err)
	}
	row, err := s.Get(ctx, a.SessionID)
	if err != nil || row.RunEpoch != 0 {
		t.Fatal(row, err)
	}
	lease = a.Lease()
	row, _, err = s.BeginRun(ctx, a.SessionID, start)
	if err != nil {
		t.Fatal(err)
	}
	reopen, err := Open(filepath.Dir(s.Path()))
	if err != nil {
		t.Fatal(err)
	}
	defer reopen.Close()
	got, err := reopen.GoalAttempt(ctx, a.ID)
	if err != nil || got.State != "running" || got.RunID != row.CurrentRunID || got.Epoch != 1 || got.EpisodeID != g.EpisodeID {
		t.Fatal(got, err)
	}
	live, err := s.Goal(ctx, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	live = controlGoal(t, s, live, "pause")
	if live.Desired != "paused" || live.State != "running" || live.ActiveAttempt != a.ID {
		t.Fatalf("pause lost active evidence: %+v", live)
	}
	live = controlGoal(t, s, live, "cancel")
	if live.State != "cancelling" {
		t.Fatal(live)
	}
	checkSlot(reopen) // cancellation is not settlement
}
