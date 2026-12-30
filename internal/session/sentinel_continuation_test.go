package session

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/protocol"
)

func TestSentinelDirectClaimLossBeforeAndAfterBeginRun(t *testing.T) {
	ctx := t.Context()
	s := provStore(t)
	card := directCardForTest(t, s, false, 3)
	answer, err := answerForTest(s, ctx, card, "short", "choose")
	if err != nil {
		t.Fatal(err)
	}
	next, err := s.NextDirectContinuation(ctx)
	if err != nil || next.ID != answer.ContinuationID {
		t.Fatal(next, err)
	}
	forged := next
	forged.Deadline = forged.Deadline.Add(time.Hour)
	if _, _, err := s.ClaimDirectContinuation(ctx, forged, true); !errors.Is(err, ErrBotConflict) {
		t.Fatal("extended continuation deadline", err)
	}
	first, left, err := s.ClaimDirectContinuation(ctx, next, true)
	if err != nil || left != 2 {
		t.Fatal(first, left, err)
	}
	if _, _, err := s.ClaimDirectContinuation(ctx, next, true); !errors.Is(err, ErrBotConflict) {
		t.Fatal("duplicate claim", err)
	}
	dir := filepath.Dir(s.Path())
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.RecoverBotTurns(ctx, card.BotID); err != nil {
		t.Fatal(err)
	}
	retry, err := db.NextDirectContinuation(ctx)
	if err != nil || retry != next {
		t.Fatalf("changed intent or deadline: %+v %v", retry, err)
	}
	second, left, err := db.ClaimDirectContinuation(ctx, retry, true)
	if err != nil || left != 2 || second.Fence <= first.Fence || second.ID == first.ID {
		t.Fatal(second, left, err)
	}
	if _, _, err := db.BeginRun(ctx, card.SessionID, RunStart{BotTurn: &first, RunID: "lost"}); !errors.Is(err, ErrBotConflict) {
		t.Fatal("reused stale lease", err)
	}
	row, _, err := db.BeginRun(ctx, card.SessionID, RunStart{BotTurn: &second, RunID: "consuming"})
	if err != nil || row.RunEpoch != 2 {
		t.Fatal(row, err)
	}
	if _, err := db.Reconcile(ctx, card.SessionID); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := db.RecoverBotTurns(ctx, card.BotID); err != nil {
			t.Fatal(err)
		}
	}
	got := mustReadCard(t, db, card.ID)
	if got.DecisionID != answer.DecisionID || got.ContinuationState != "consumed" || got.ContinuationTurnID != second.ID {
		t.Fatal(got)
	}
	if next, err := db.NextDirectContinuation(ctx); err != nil || next.ID != "" {
		t.Fatal("replayed consumed continuation", next, err)
	}
	if count(t, db, `SELECT count(*) FROM session_messages WHERE session_id=? AND instr(json,?)>0`, card.SessionID, answer.DecisionID) != 1 {
		t.Fatal("decision notice was not unique")
	}
}

func TestSentinelAdmissionRequiresAnsweredRequestAndExactLease(t *testing.T) {
	ctx := t.Context()
	s, p := goalFixture(t)
	a := campaignRun(t, s, readyGoal(t, s, p))
	leased := WithGoalLease(ctx, a.Lease())
	req := mainAdmission(a.SessionID, "protected")
	if _, err := s.AdmitRequest(leased, req); err != nil {
		t.Fatal(err)
	}
	call := protocol.ToolCall{ID: "ask", Name: "show_card", Arguments: json.RawMessage(cardConfirm)}
	x := ExecutionAdmission{SessionID: a.SessionID, RunID: a.RunID, RequestID: req.RequestID, ToolCallID: call.ID, ExecutionID: "exec", ToolName: call.Name, ArgsDigest: "sha256:" + sha256SumHex(cardConfirm)}
	if err := s.AdmitExecution(leased, x); !errors.Is(err, ErrRunAdmission) {
		t.Fatal("unanswered request", err)
	}
	if _, err := s.AppendAnsweredForRun(leased, RunOwner{SessionID: a.SessionID, RunID: a.RunID, Epoch: a.Epoch}, req.RequestID, protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call}}, "", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.AdmitExecution(ctx, x); !errors.Is(err, ErrRunAdmission) {
		t.Fatal("missing lease", err)
	}
	stale := a.Lease()
	stale.Fence++
	if err := s.AdmitExecution(WithGoalLease(ctx, stale), x); !errors.Is(err, ErrBotConflict) {
		t.Fatal("stale lease", err)
	}
	foreign := x
	foreign.RunID = "other"
	if err := s.AdmitExecution(leased, foreign); !errors.Is(err, ErrRunAdmission) {
		t.Fatal("different run", err)
	}
	if count(t, s, `SELECT count(*) FROM campaign_ledger WHERE kind='tool'`)+count(t, s, `SELECT count(*) FROM derived_origins WHERE kind='execution'`) != 0 {
		t.Fatal("denial left a charge or execution")
	}
	if err := s.AdmitExecution(leased, x); err != nil {
		t.Fatal(err)
	}
	x.ExecutionID = "second"
	if err := s.AdmitExecution(leased, x); !errors.Is(err, ErrRunAdmission) {
		t.Fatal("duplicate tool call", err)
	}
	if count(t, s, `SELECT count(*) FROM campaign_ledger WHERE kind='tool'`) != 1 {
		t.Fatal("incorrect tool charge")
	}
}

func TestRoutineProposalRejectsUnboundedSubcontracts(t *testing.T) {
	base := routineSpecForTest()
	base.Mode = "watch"
	base.Discovery = true
	base.Trigger = RoutineTrigger{Kind: "runtime_event", Source: "private", EventType: "run.stopped", IntervalSeconds: 86400}
	q := RoutineQuota{Attempts: 1, Requests: 1, ActiveMS: 50000}
	raw, err := json.Marshal(base)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{strings.Replace(string(raw), `"intervalSeconds":86400`, `"intervalSeconds":0`, 1), strings.Replace(string(raw), `"discovery":true`, `"discovery":true,"maxItemsPerScan":0`, 1)} {
		if _, err := PrepareSentinel("propose_routine", json.RawMessage(bad)); !errors.Is(err, ErrInvalid) {
			t.Fatalf("zero widened allowance: %s: %v", bad, err)
		}
	}
	for name, mutate := range map[string]func(*RoutineSpec){
		"unrecognized renewal": func(p *RoutineSpec) { p.Window = &RoutineWindow{Period: "per-event", MaxEpisodes: 1, Limits: q} },
		"zero episodes":        func(p *RoutineSpec) { p.Window = &RoutineWindow{Period: "daily", Limits: q} },
		"unlimited requests":   func(p *RoutineSpec) { v := q; v.Requests = 0; p.EpisodeLimits = &v },
		"excess tools":         func(p *RoutineSpec) { v := q; v.Tools = 1; p.EpisodeLimits = &v },
		"too many candidates":  func(p *RoutineSpec) { p.MaxItemsPerScan = 33 },
		"too frequent":         func(p *RoutineSpec) { p.Trigger.IntervalSeconds = 59 },
		"implicit discovery":   func(p *RoutineSpec) { p.Discovery = false },
		"non-calendar slot":    func(p *RoutineSpec) { p.Trigger.At = "tomorrow" },
	} {
		t.Run(name, func(t *testing.T) {
			spec := base
			mutate(&spec)
			raw, err := json.Marshal(spec)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := PrepareSentinel("propose_routine", raw); !errors.Is(err, ErrInvalid) {
				t.Fatalf("admitted %s: %v", name, err)
			}
		})
	}
}
