package runtime

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// HP1C-SOL-F03: an exact-Type selector is applied before queue/drop accounting, so ordinary excluded
// events never fill a subscriber's buffer, never displace a queued matching event and never turn into
// a false gap.
func TestFilteredSubscriberIgnoresExcludedBeforeDropAccounting(t *testing.T) {
	bus := newEventBus()
	defer bus.close()
	ch, sub, unsubscribe := bus.subscribeSessionLossFiltered(1, "session", "matching.type")
	defer unsubscribe()

	for i := range 200 {
		bus.publish("excluded.type", "session", map[string]int{"i": i})
	}
	if got := bus.stats(); got.Published != 200 || got.Dropped != 0 {
		t.Fatalf("excluded flood changed delivery accounting: %+v", got)
	}
	if from, to, lost := bus.takeLost(sub); lost != 0 || from != 0 || to != 0 {
		t.Fatalf("excluded events produced a gap %d-%d lost=%d", from, to, lost)
	}

	// A matching event of another session is not this subscriber's, whatever its type.
	bus.publish("matching.type", "other", map[string]string{})
	select {
	case e := <-ch:
		t.Fatalf("foreign session event delivered: %s", e.Type)
	default:
	}

	bus.publish("matching.type", "session", map[string]string{})
	select {
	case e := <-ch:
		if e.Type != "matching.type" {
			t.Fatalf("delivered %q", e.Type)
		}
	case <-time.After(guard):
		t.Fatal("matching event was not delivered")
	}
}

// An excluded flood around one queued matching delivery leaves that delivery intact and uncounted.
func TestFilteredQueuedDeliverySurvivesExcludedFlood(t *testing.T) {
	bus := newEventBus()
	defer bus.close()
	ch, sub, unsubscribe := bus.subscribeSessionLossFiltered(1, "session", "matching.type")
	defer unsubscribe()

	bus.publish("matching.type", "session", map[string]int{})
	for i := range 100 {
		bus.publish("excluded.type", "session", map[string]int{"i": i})
	}
	if got := bus.stats(); got.Dropped != 0 {
		t.Fatalf("excluded flood dropped queued deliveries: %+v", got)
	}
	if from, to, lost := bus.takeLost(sub); lost != 0 || from != 0 || to != 0 {
		t.Fatalf("excluded flood manufactured a gap %d-%d lost=%d", from, to, lost)
	}
	select {
	case e := <-ch:
		if e.Type != "matching.type" {
			t.Fatalf("queued delivery replaced by %q", e.Type)
		}
	case <-time.After(guard):
		t.Fatal("queued matching delivery was lost")
	}
}

// A genuine loss of matching durable deliveries is still reported as one gap carrying the lost
// cursors, and the excluded flood around it neither created nor widened that loss.
func TestFilteredSubscriptionGapCarriesMatchingDurableCursors(t *testing.T) {
	engine := openTestEngine(t)
	ctx := context.Background()
	h := newTestSession(t, engine, "filtered loss")
	stream, cancel, err := engine.SubscribeRuntimeEventsFiltered(ctx, h.ID, "matching.type", 1)
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()

	for i := range 20 {
		engine.events.publish("excluded.type", h.ID, map[string]any{"i": i})
	}
	if got := engine.events.stats(); got.Dropped != 0 {
		t.Fatalf("excluded events counted as lost deliveries: %+v", got)
	}

	engine.events.publish("matching.type", h.ID, map[string]any{"i": 0})
	select {
	case e := <-stream:
		if e.Type != "matching.type" {
			t.Fatalf("first delivery is %q, want the matching event", e.Type)
		}
		if e.Cursor == 0 {
			t.Fatal("a durable matching event reached the stream without its cursor")
		}
	case <-time.After(guard):
		t.Fatal("matching event was not delivered")
	}

	// Without a reader the small buffer overflows: the reader gets a gap before the next delivery.
	for i := 1; i <= 6; i++ {
		engine.events.publish("matching.type", h.ID, map[string]any{"i": i})
	}
	var gap Event
	for gap.Type == "" {
		select {
		case e := <-stream:
			if e.Type == gapEventType {
				gap = e
				continue
			}
			if e.Type != "matching.type" {
				t.Fatalf("filtered stream delivered %q", e.Type)
			}
		case <-time.After(guard):
			t.Fatal("matching losses were not reported as a gap")
		}
	}
	var payload struct {
		From uint64 `json:"from"`
		To   uint64 `json:"to"`
		Lost int    `json:"lost"`
	}
	if err := json.Unmarshal(gap.Data, &payload); err != nil {
		t.Fatalf("gap payload: %v", err)
	}
	if payload.From == 0 || payload.To == 0 || payload.From > payload.To || payload.Lost == 0 {
		t.Fatalf("gap does not name the lost durable range: %+v", payload)
	}
}
