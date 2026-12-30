//go:build darwin || linux

package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestSentinelDirectTurnResumesExactDecisionAndBudget(t *testing.T) {
	ctx := WithSentinelTools(t.Context(), true, true)
	useGlobalConfig(t, strings.Replace(boundCatalog("test/b0"), "{", `{"execution":{"budget":{"maxModelRequests":2,"maxToolCalls":1}},`, 1))
	h := newBotHome(t)
	var affinity, decision string
	var deadline time.Time
	p := &exitProvider{fn: func(ctx context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		switch n {
		case 1:
			affinity = req.CacheAffinity
			deadline, _ = ctx.Deadline()
			if affinity == "" || req.DisablePromptCache {
				t.Error("private run lost cache affinity")
			}
			return toolCallResponse("ask", "show_card", `{"kind":"choice","title":"Pick a format","options":[{"id":"short","label":"Short"},{"id":"long","label":"Long"}]}`), nil
		case 2:
			if end, ok := ctx.Deadline(); !ok || end.After(deadline) || len(req.Tools) != 0 || req.CacheAffinity != affinity || req.DisablePromptCache {
				t.Errorf("renewed authority, deadline or cache on continuation: %v, tools=%v", end, req.Tools)
			}
			var inputs, decisions, receipts int
			for _, m := range req.Messages {
				if m.Role == "user" && m.Content == "choose" {
					inputs++
				}
				if m.Role == "user" && m.Origin == protocol.OriginRuntimeNotice && strings.Contains(m.Content, decision) && strings.Contains(m.Content, "short") {
					decisions++
				}
				if m.Role == "tool" && m.Name == "show_card" && m.ToolCallID == "ask" && strings.Contains(m.Content, `"requiresHumanDecision":true`) {
					receipts++
				}
			}
			if inputs != 1 || decisions != 1 || receipts != 1 {
				t.Errorf("wrong continuation inputs=%d decisions=%d receipts=%d", inputs, decisions, receipts)
			}
			return finalResponse("short answer"), nil
		default:
			t.Error("extra provider request")
			return finalResponse("unexpected"), nil
		}
	}}
	e, s := openBotRuntime(t, h, p)
	store := e.BotStore()
	turn := claimManualTurn(t, e, 1, 5*time.Minute)
	done := make(chan HostRunSettlement, 1)
	settle := func(result HostRunSettlement) { done <- result }
	sid, started, err := s.StartBotTurn(ctx, turn, "choose", allowManualTurn, settle)
	if err != nil {
		t.Fatal(err)
	}
	if end := awaitBot(t, done); end.Status != "interrupted" || end.Kind != "sentinel:card_pending" || p.n != 1 || s.Active(sid) {
		t.Fatalf("not safely paused: %+v calls=%d", end, p.n)
	}
	if outcome, err := e.RunOutcome(ctx, sid, started.Epoch); err != nil || !outcome.Facts.Clean || outcome.TaskCompleted || outcome.DeliverySucceeded {
		t.Fatalf("wrong pause outcome %+v: %v", outcome, err)
	}
	if ids, err := store.CardIDs(ctx, "", 2); err != nil || len(ids) != 0 {
		t.Fatalf("published before settlement: %v %v", ids, err)
	}
	if err := store.SettleBotTurn(ctx, turn.ID, turn.Fence, ""); err != nil {
		t.Fatal(err)
	}
	ids, err := store.CardIDs(ctx, "", 2)
	if err != nil || len(ids) != 1 {
		t.Fatalf("missing card %v: %v", ids, err)
	}
	card, err := store.Card(ctx, ids[0])
	if err != nil || card.SessionID != sid || card.TurnID != turn.ID || card.GoalID != "" || card.State != "pending" {
		t.Fatalf("wrong card: %+v, err=%v", card, err)
	}
	card, err = store.AnswerCard(ctx, card.ID, card.Revision, card.Digest, "short", "owner", "answer-1", "hmac-sha256:"+strings.Repeat("a", 64))
	if err != nil || card.DecisionID == "" {
		t.Fatalf("answer: %+v, err=%v", card, err)
	}
	decision = card.DecisionID
	next, err := store.NextDirectContinuation(ctx)
	if err != nil || next.SessionID != sid {
		t.Fatalf("missing continuation %+v: %v", next, err)
	}
	claimed, remaining, err := store.ClaimDirectContinuation(ctx, next, true)
	if err != nil || remaining != 1 {
		t.Fatalf("claim allowance %d: %v", remaining, err)
	}
	resumed, err := s.StartBotContinuation(ctx, claimed, next.SessionID, next.Deadline, remaining, allowManualTurn, settle)
	if err != nil || resumed.Epoch != started.Epoch+1 || resumed.RunID == started.RunID {
		t.Fatalf("resume %+v: %v", resumed, err)
	}
	if end := awaitBot(t, done); end.Status != "completed" || p.n != 2 {
		t.Fatalf("continuation failed %+v, calls=%d", end, p.n)
	}
	if err := store.SettleBotTurn(ctx, claimed.ID, claimed.Fence, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartBotContinuation(ctx, claimed, next.SessionID, next.Deadline, remaining, allowManualTurn, settle); err == nil || p.n != 2 {
		t.Fatalf("replayed decision or refilled budget: %v", err)
	}
}

func TestSentinelGoalAuthorityAndRoutineCeiling(t *testing.T) {
	for _, mode := range []string{"card", "denied", "empty"} {
		t.Run(mode, func(t *testing.T) {
			ctx := WithSentinelTools(WithRoutineTools(t.Context(), mode != "empty"), true, true)
			h := newBotHome(t)
			writeBotInput(t, filepath.Join(h.SkillsDir, "verse", "SKILL.md"), "---\ndescription: PRIVATE-CATALOG\n---\nprivate")
			p := &exitProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				for _, m := range req.Messages {
					if strings.Contains(m.Content, "PRIVATE-CATALOG") {
						t.Error("routine included private skill catalog")
					}
				}
				if mode == "empty" {
					if len(req.Tools) != 0 {
						t.Errorf("empty routine grant widened: %v", req.Tools)
					}
					if n == 1 {
						return toolCallResponse("proposal", "propose_routine", `{"title":"Not allowed"}`), nil
					}
					return finalResponse("done"), nil
				}
				if len(req.Tools) != 1 || req.Tools[0].Name != "show_card" {
					t.Errorf("wrong unattended tools: %v", req.Tools)
				}
				return toolCallResponse("ask", "show_card", `{"kind":"confirm","title":"Continue?"}`), nil
			}}
			e, s := openBotRuntime(t, h, p)
			g, a := claimNativeGoal(t, e, 2)
			done := make(chan HostRunSettlement, 1)
			guarded := 0
			guard := func(ctx context.Context, commit func() error) error {
				if protocol.ToolCallID(ctx) == "ask" {
					guarded++
					if mode == "denied" && guarded == 2 {
						return session.ErrBotAuthority
					}
				}
				return commit()
			}
			if _, err := s.StartGoalAttempt(ctx, g, a, guard, func(end HostRunSettlement) { done <- end }); err != nil {
				t.Fatal(err)
			}
			end := awaitBot(t, done)
			if err := e.BotStore().SettleGoal(ctx, a.Lease(), ""); err != nil {
				t.Fatal(err)
			}
			current, err := e.BotStore().Goal(ctx, g.ID)
			if err != nil {
				t.Fatal(err)
			}
			ids, err := e.BotStore().CardIDs(ctx, "", 2)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "empty" {
				if len(ids) != 0 || current.Budget.Tools != 0 || current.Budget.Requests != 2 || end.Status != "completed" {
					t.Fatalf("denied proposal had effects: %+v %+v", current.Budget, end)
				}
				return
			}
			if p.n != 1 || guarded != 2 || current.Budget.Tools != 1 || current.Budget.Requests != 1 {
				t.Fatalf("calls=%d guards=%d budget=%+v", p.n, guarded, current.Budget)
			}
			if mode == "card" {
				if end.Kind != "sentinel:card_pending" || current.State != "awaiting_card" || current.ActiveAttempt != "" || len(ids) != 1 {
					t.Fatalf("unsafe pause %+v: %s/%s cards=%v", end, current.State, current.Reason, ids)
				}
			} else {
				if end.Kind == "sentinel:card_pending" || len(ids) != 0 || current.State == "awaiting_card" {
					t.Fatalf("guard denial published a card: %+v %v", end, ids)
				}
				handle, _, err := e.Session(ctx, a.SessionID)
				if err != nil {
					t.Fatal(err)
				}
				paired := false
				for _, m := range transcript(t, handle) {
					if m.Role == "tool" && m.ToolCallID == "ask" && !strings.Contains(m.Content, "staged") {
						paired = true
					}
				}
				if !paired {
					t.Fatal("denied commit left a tool gap")
				}
			}
		})
	}
}

func TestSentinelProposalDoesNotEnableOrPause(t *testing.T) {
	ctx := WithSentinelTools(t.Context(), false, true)
	raw := fmt.Sprintf(`{"title":"Report","objective":"Check","mode":"continuous","trigger":{"kind":"once"},"acceptance":{"requiredKeys":["report"]},"limits":{"maxAttempts":1,"maxRequests":1,"maxTools":0,"maxActiveMs":90000,"deadlineMs":%d}}`, time.Now().Add(time.Hour).UnixMilli())
	var proposal string
	p := &exitProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if n == 1 {
			var args map[string]any
			if err := json.Unmarshal([]byte(raw), &args); err != nil {
				t.Error(err)
			}
			found := false
			for _, spec := range req.Tools {
				if spec.Name == "show_card" {
					t.Error("disabled decision capability advertised")
				}
				if spec.Name == "propose_routine" {
					found = true
					if err := toolset.ValidateToolArgs(spec, args); err != nil {
						t.Error(err)
					}
				}
			}
			if !found {
				t.Error("proposal not offered")
			}
			return toolCallResponse("suggest", "propose_routine", raw), nil
		}
		for _, m := range req.Messages {
			if m.Role == "tool" && m.ToolCallID == "suggest" {
				var receipt struct {
					ProposalID            string `json:"proposalId"`
					RequiresAuthorization bool   `json:"requiresAuthorization"`
					Enabled               *bool  `json:"enabled"`
				}
				if err := json.Unmarshal([]byte(m.Content), &receipt); err != nil || !receipt.RequiresAuthorization || receipt.Enabled == nil || *receipt.Enabled {
					t.Errorf("incorrect proposal receipt %q: %v", m.Content, err)
				}
				proposal = receipt.ProposalID
			}
		}
		return finalResponse("Proposed for review"), nil
	}}
	e, s := openBotRuntime(t, newBotHome(t), p)
	turn := claimManualTurn(t, e, 1, 5*time.Minute)
	done := make(chan HostRunSettlement, 1)
	sid, _, err := s.StartBotTurn(ctx, turn, "propose a report", allowManualTurn, func(end HostRunSettlement) { done <- end })
	if err != nil {
		t.Fatal(err)
	}
	if end := awaitBot(t, done); end.Status != "completed" || p.n != 2 || proposal == "" {
		t.Fatalf("proposal lost or run paused: %+v, calls=%d, proposal=%q", end, p.n, proposal)
	}
	if err := e.BotStore().SettleBotTurn(ctx, turn.ID, turn.Fence, ""); err != nil {
		t.Fatal(err)
	}
	r, err := e.BotStore().Routine(ctx, proposal)
	if err != nil || r.SessionID != sid || r.State != "proposed" || r.GoalID != "" || r.GrantID != "" {
		t.Fatalf("wrong proposal or implicit grant: %+v %v", r, err)
	}
}
