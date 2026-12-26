package host_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestInteractiveTitleInvalidatesHostRow(t *testing.T) {
	h := newHarness(t, answer("ok"), harnessOptions{})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	const goal = "Inspect parser\nDo not expose this line"
	s := h.session(goal)
	scope := h.client.Session(s.SessionID)
	sub, err := h.client.SubscribeEventsScoped(ctx, hostapi.SubscribeEventsScopedRequest{Scope: scope, Type: "session.title", Buffer: 8})
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	if _, err := sub.Open(ctx); err != nil {
		t.Fatal(err)
	}
	r := h.settle(must[hostapi.CommandReceipt](t)(h.client.StartIntent(ctx, hostapi.StartIntentRequest{Scope: scope, CommandID: "name-session", Mode: hostapi.ModeInteractive})))
	if r.Outcome != hostapi.OutcomeSucceeded {
		t.Fatalf("start: %+v", r)
	}
	for {
		item, err := sub.Next(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if item.Kind != hostapi.StreamEvent {
			continue
		}
		ev := item.Event
		if ev == nil || ev.Type != "session.title" || ev.SessionID != s.SessionID || ev.RunID != r.RunID || ev.Cursor == "" || strings.Contains(string(ev.Data), "parser") {
			t.Fatalf("unexpected title event: %+v", ev)
		}
		break
	}
	row, err := h.client.GetSessionRow(ctx, s.SessionID)
	if err != nil || row.Session.Title != "Inspect parser" || row.Session.Goal != goal {
		t.Fatalf("title refresh: %+v %v", row, err)
	}
}
