//go:build darwin || linux

package runtime

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/bot"
	"github.com/edynasty/LumenCortex/protocol"
)

// Exercise the real native execution journal and SQLite WAL, not a constructed
// snapshot. The helper exits at the boundary without Finish or any cleanup.
func TestSentinelProcessCommitBoundary(t *testing.T) {
	const rootEnv = "LCX_TEST_SENTINEL_ROOT"
	const pointEnv = "LCX_TEST_SENTINEL_POINT"
	const cutExit = 97
	if dir := os.Getenv(rootEnv); dir != "" {
		h, err := bot.Open(dir, "muse")
		if err != nil {
			t.Fatal(err)
		}
		stop := func() { os.Exit(cutExit) }
		switch os.Getenv(pointEnv) {
		case "admitted":
			testHookAfterExecAdmit = stop
		case "before_commit":
			testHookBeforeToolCommit = stop
		case "committed":
			testHookAfterToolCommit = stop
		default:
			t.Fatal("missing crash boundary")
		}
		e, s := openBotRuntime(t, h, &exitProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			return toolCallResponse("ask", "show_card", `{"kind":"confirm","title":"Continue after review?"}`), nil
		}})
		g, a := claimNativeGoal(t, e, 2)
		done := make(chan HostRunSettlement, 1)
		if _, err := s.StartGoalAttempt(WithSentinelTools(t.Context(), true, false), g, a, allowManualTurn, func(end HostRunSettlement) { done <- end }); err != nil {
			t.Fatal(err)
		}
		t.Fatalf("missed crash boundary: %+v", awaitBot(t, done))
	}
	for _, point := range []string{"admitted", "before_commit", "committed"} {
		t.Run(point, func(t *testing.T) {
			root := t.TempDir()
			if _, err := bot.Create(root, "muse", "Muse"); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSentinelProcessCommitBoundary$", "-test.count=1")
			cmd.Env = append(os.Environ(), rootEnv+"="+root, pointEnv+"="+point)
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != cutExit {
				t.Fatalf("unexpected helper exit: %v %s", err, out)
			}
			h, err := bot.Open(root, "muse")
			if err != nil {
				t.Fatal(err)
			}
			p := &exitProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				t.Error("replayed during recovery")
				return finalResponse("unexpected"), nil
			}}
			e, _ := openBotRuntime(t, h, p)
			store := e.BotStore()
			ids, err := store.GoalIDs(ctx, "", 2)
			if err != nil || len(ids) != 1 {
				t.Fatal(ids, err)
			}
			for range 2 {
				if err := store.RecoverGoals(ctx, h.Profile.ID); err != nil {
					t.Fatal(err)
				}
			}
			g, err := store.Goal(ctx, ids[0])
			if err != nil || g.ActiveAttempt != "" || g.Budget.Attempts != 1 || g.Budget.Requests != 1 || g.Budget.Tools != 1 || g.Fence != 1 || g.DueMS != 0 || p.n != 0 {
				t.Fatal(g, err)
			}
			cards, err := store.CardIDs(ctx, "", 2)
			if err != nil {
				t.Fatal(err)
			}
			effects, err := store.GoalEffects(ctx, g.ID)
			if err != nil {
				t.Fatal(err)
			}
			if point != "committed" {
				if len(cards) != 0 || g.State != "blocked" || len(effects) != 1 || effects[0].Outcome != "outcome_unknown" || effects[0].Resolution != "" {
					t.Fatal(cards, g.State, g.Reason, effects)
				}
				return
			}
			if len(cards) != 1 || g.State != "awaiting_card" || len(effects) != 0 || g.Budget.UnknownMS != 0 {
				t.Fatal(cards, g.State, g.Reason, effects, g.Budget)
			}
			card, err := store.Card(ctx, cards[0])
			if err != nil || card.GoalID != g.ID || card.State != "pending" || card.Spec.Title != "Continue after review?" {
				t.Fatal(card, err)
			}
		})
	}
}
