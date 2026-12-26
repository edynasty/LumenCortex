package agent

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestServedRoleCandidateSurvivesCooldownExpiryWithinTurn(t *testing.T) {
	const backup config.ModelRef = "test/backup"
	now := time.Unix(1000, 0)
	health := NewHealth(func() time.Time { return now })
	primary := &flakyProvider{script: []any{unavailable(protocol.ReasonServerError, 503, 0), answerOf("primary")}}
	secondary := &funcProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if n == 1 {
			now = now.Add(time.Hour)
			return shellCall("one"), nil
		}
		return answerOf("backup"), nil
	}}
	store := newState("role")
	l := Loop{Models: map[config.ModelRef]Model{testRef: testModel(testRef, primary), backup: testModel(backup, secondary)}, Health: health, Store: store, Tools: fakeTools{}}
	opts := Options{Session: testRef, Failover: []config.ModelRef{backup}, MaxSteps: 3, Interactive: true, RunID: "run"}
	result, err := l.Run(t.Context(), "role", opts)
	if err != nil || result.Final != "backup" || len(primary.seen) != 1 || secondary.n != 2 {
		t.Fatalf("turn switched back: %+v err=%v calls=%d/%d", result, err, len(primary.seen), secondary.n)
	}
	for _, rec := range store.steps {
		raw, _ := json.Marshal(rec)
		if err := VerifyStep(raw); err != nil {
			t.Fatal(err)
		}
	}
	l.Store = newState("next")
	result, err = l.Run(t.Context(), "next", opts)
	if err != nil || result.Final != "primary" || len(primary.seen) != 2 {
		t.Fatalf("fresh turn: %+v %v", result, err)
	}
}

func TestServiceTierAdaptationHonorsAdmissionAndHardCostLimit(t *testing.T) {
	for _, tc := range []struct {
		name  string
		limit int
		cost  float64
		count int
		first string
	}{
		{"adapt-once", 3, 0, 3, "priority"}, {"request-bound", 1, 0, 1, "priority"}, {"no-multiplier", 3, 1, 1, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &flakyProvider{script: []any{&protocol.ProviderError{Class: protocol.ClassBadRequest, Status: 400, Reason: protocol.ReasonServiceTierUnsupported}, shellCall("cmd"), answerOf("ok")}}
			if tc.cost > 0 {
				p.script = []any{answerOf("ok")}
			}
			m := testModel(testRef, p)
			m.ServiceTier = "priority"
			m.Price = &config.Cost{Input: 1, Output: 1}
			store := newState("tier")
			result, err := (&Loop{Models: map[config.ModelRef]Model{testRef: m}, Tools: fakeTools{}, Store: store}).Run(t.Context(), "tier", Options{Session: testRef, RunID: "run", Interactive: true, MaxSteps: 3, Budget: config.Budget{MaxModelRequests: tc.limit, CostLimitUSD: tc.cost}})
			if len(p.seen) != tc.count || store.admissions != tc.count || p.seen[0].ServiceTier != tc.first || (tc.limit > 1 && (err != nil || result.Final != "ok")) || (tc.limit == 1 && result.ExitKind != KindBudgetModelRequests) {
				t.Fatalf("%+v, %v; requests %d, admissions %d", result, err, len(p.seen), store.admissions)
			}
			for _, r := range p.seen[1:] {
				if r.ServiceTier != "" || r.DisablePromptCache {
					t.Fatalf("wrong downgrade: tier=%q, cache disabled=%v", r.ServiceTier, r.DisablePromptCache)
				}
			}
		})
	}
}
