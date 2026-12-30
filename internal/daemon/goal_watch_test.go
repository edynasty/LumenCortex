//go:build darwin || linux

package daemon

import (
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/pluginapi"
)

func TestGoalWatchIdleAndOneEvent(t *testing.T) {
	ctx := t.Context()
	p := &goalProvider{replies: []string{`{"result":"one"}`}}
	_, b, spec := goalHome(t, p)
	store := b.engine.BotStore()
	src, err := store.CreateGoal(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	spec.Mode, spec.Source, spec.EventType, spec.Incarnation = "watch", src.ControlSessionID, "run.stopped", store.DBIncarnation()
	g := authorizeTestGoal(t, b, spec)
	// Advance the actual cursor reader's clock, without waiting or an extra scheduler.
	d := goalSource{bot: b, engine: b.engine}
	b.mu.Lock()
	err = d.pollWatches(ctx, time.Now().Add(30*time.Minute))
	b.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if len(p.calls()) != 0 {
		t.Fatal("idle watch called a provider")
	}
	waitGoal(t, b, g.ID, "waiting_event")
	for range 3 {
		if _, err := store.AppendRuntimeEvent(ctx, pluginapi.Event{SessionID: src.ControlSessionID, Type: spec.EventType, ID: "event1"}); err != nil {
			t.Fatal(err)
		}
	}
	b.engine.WakeGoals()
	deadline := time.Now().Add(7 * time.Second)
	for {
		g, err = store.Goal(ctx, g.ID)
		if err != nil {
			t.Fatal(err)
		}
		if g.State == "waiting_event" && g.Budget.Attempts == 1 {
			break
		}
		if time.Now().After(deadline) || g.State == "blocked" {
			t.Fatalf("event not settled: %+v", g)
		}
		time.Sleep(10 * time.Millisecond)
	}
	h, err := store.GoalHistory(ctx, g.ID, 0, 10)
	if err != nil || len(h) != 1 || h[0].Reason != "accepted" || h[0].SessionID == src.ControlSessionID || len(p.calls()) != 1 {
		t.Fatal(h, err)
	}
}
