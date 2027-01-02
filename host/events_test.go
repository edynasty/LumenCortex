package host_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
	"github.com/edynasty/LumenCortex/runtime"
)

// HP-G06/HP-G07: a client subscribes first, then reads durable history from its last applied cursor.
// History through the host is exactly Core's committed history; every durable event is applied once,
// in order, whether the stream or a page delivered it; an unknown event type asks for a refresh, never
// counts as applied state.
func TestDurableHistoryAppliesOnceAndMatchesCore(t *testing.T) {
	h := newHarness(t, answer("history"), harnessOptions{})
	ctx := context.Background()
	s := h.session("events")
	sub, err := h.client.SubscribeEvents(ctx, hostapi.SubscribeEventsRequest{Scope: h.client.Session(s.SessionID)})
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	stopped, unsubscribe, err := h.engine.SubscribeRuntimeEventsFiltered(ctx, s.SessionID, "run.stopped", 4)
	if err != nil {
		t.Fatal(err)
	}
	defer unsubscribe()
	r := h.settle(must[hostapi.CommandReceipt](t)(h.start(s.SessionID, "cmd-e")))
	stopCtx, cancelStop := context.WithTimeout(ctx, 10*time.Second)
	defer cancelStop()
	for {
		select {
		case ev, ok := <-stopped:
			if !ok {
				t.Fatal("runtime event stream closed before run.stopped")
			}
			if ev.Type == "run.stopped" && ev.RunID == r.RunID {
				goto runStopped
			}
		case <-stopCtx.Done():
			t.Fatal("timed out waiting for durable run.stopped")
		}
	}
runStopped:

	// The stream delivered at least one item, and every durable one is a catch-up signal, not state.
	tracker := hostclient.NewTracker(func(string) bool { return true })
	rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	item, err := sub.Next(rctx)
	cancel()
	if err != nil {
		t.Fatalf("no stream item after a run: %v", err)
	}
	if a := tracker.ObserveStream(item); a != hostclient.ActionCatchUp && a != hostclient.ActionHint {
		t.Fatalf("stream item classified %s", a)
	}

	core, err := h.engine.QueryRuntimeEvents(ctx, runtime.RuntimeEventQuery{SessionID: s.SessionID, Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if len(core.Events) == 0 {
		t.Fatal("Core committed no history for a run")
	}
	var applied []string
	refreshed := 0
	for pages := 0; ; pages++ {
		page := must[hostapi.EventPage](t)(h.client.QueryEvents(ctx, hostapi.QueryEventsRequest{Scope: h.client.Session(s.SessionID), After: tracker.After(), Limit: 2}))
		for _, ev := range page.Events {
			if ev.Reliability != hostapi.ReliabilityDurable || !strings.HasPrefix(ev.Cursor, "c1.") {
				t.Fatalf("history event without an opaque durable cursor: %+v", ev)
			}
			switch tracker.ObserveHistory(ev) {
			case hostclient.ActionApply:
				applied = append(applied, ev.ID)
			case hostclient.ActionRefresh:
				refreshed++
				applied = append(applied, ev.ID)
			default:
				t.Fatalf("history event %s classified unexpectedly", ev.Type)
			}
			tracker.MarkApplied(ev)
		}
		tracker.PageDone(page)
		if !page.HasMore {
			break
		}
		if pages > 1000 {
			t.Fatal("history paging does not terminate")
		}
	}
	if len(applied) != len(core.Events) {
		t.Fatalf("applied %d events, Core committed %d", len(applied), len(core.Events))
	}
	for i, ev := range core.Events {
		if applied[i] != ev.ID {
			t.Fatalf("event %d: host %s, Core %s", i, applied[i], ev.ID)
		}
	}
	// Reading again from the applied cursor yields nothing new; replaying a page is all duplicates.
	again := must[hostapi.EventPage](t)(h.client.QueryEvents(ctx, hostapi.QueryEventsRequest{Scope: h.client.Session(s.SessionID), After: tracker.After()}))
	if len(again.Events) != 0 {
		t.Fatalf("history after the applied cursor: %d events", len(again.Events))
	}
	replay := must[hostapi.EventPage](t)(h.client.QueryEvents(ctx, hostapi.QueryEventsRequest{Scope: h.client.Session(s.SessionID)}))
	for _, ev := range replay.Events {
		if a := tracker.ObserveHistory(ev); a != hostclient.ActionDuplicate {
			t.Fatalf("replayed event %s classified %s", ev.ID, a)
		}
	}
	// A filter still advances the cursor past what it leaves out.
	filtered := must[hostapi.EventPage](t)(h.client.QueryEvents(ctx, hostapi.QueryEventsRequest{Scope: h.client.Session(s.SessionID), Type: "no.such.type"}))
	if len(filtered.Events) != 0 || filtered.NextCursor == "" {
		t.Fatalf("filtered page: %+v", filtered)
	}
}

// A cursor is bound to the workspace and session it came from: another session's cursor is refused
// instead of silently reading a different history, and a forged one is invalid.
func TestCursorsAreScopedAndOpaque(t *testing.T) {
	h := newHarness(t, answer("x"), harnessOptions{})
	ctx := context.Background()
	a, b := h.session("a"), h.session("b")
	h.settle(must[hostapi.CommandReceipt](t)(h.start(a.SessionID, "cmd-a")))
	page := must[hostapi.EventPage](t)(h.client.QueryEvents(ctx, hostapi.QueryEventsRequest{Scope: h.client.Session(a.SessionID), Limit: 1}))
	if len(page.Events) != 1 || page.Events[0].Cursor == "" {
		t.Fatalf("page of a: %+v", page)
	}
	cursor := page.Events[0].Cursor
	if _, err := h.client.QueryEvents(ctx, hostapi.QueryEventsRequest{Scope: h.client.Session(b.SessionID), After: cursor}); codeOf(t, err) != hostapi.CodeCursorScopeMismatch {
		t.Fatalf("a's cursor on b: %v", err)
	}
	for _, forged := range []string{"42", "c1.!!!", "c1." + strings.Repeat("A", 8)} {
		if _, err := h.client.QueryEvents(ctx, hostapi.QueryEventsRequest{Scope: h.client.Session(a.SessionID), After: forged}); codeOf(t, err) != hostapi.CodeInvalidArgument {
			t.Fatalf("forged cursor %q: %v", forged, err)
		}
	}
}

// Tracker semantics that do not depend on Core: newer-schema events make the view read-only until it
// is rebuilt, a gap is a catch-up, an unknown stream item kind is never assumed harmless, and
// CURSOR_EXPIRED resets the tracker.
func TestTrackerDegradesSafelyOnUnknowns(t *testing.T) {
	tr := hostclient.NewTracker(func(string) bool { return true })
	if a := tr.ObserveStream(hostapi.StreamItem{Kind: hostapi.StreamGap, Gap: &hostapi.StreamGapInfo{Lost: 3}}); a != hostclient.ActionCatchUp {
		t.Fatalf("gap: %s", a)
	}
	if a := tr.ObserveStream(hostapi.StreamItem{Kind: "snapshot"}); a != hostclient.ActionCatchUp {
		t.Fatalf("unknown item kind: %s", a)
	}
	if a := tr.ObserveStream(hostapi.StreamItem{Kind: hostapi.StreamEvent, Event: &hostapi.EventEnvelope{ID: "l1", Reliability: hostapi.ReliabilityLive, SchemaVersion: 1}}); a != hostclient.ActionHint {
		t.Fatalf("live event: %s", a)
	}
	future := hostapi.EventEnvelope{ID: "f1", Cursor: "c1.x", Reliability: hostapi.ReliabilityDurable, SchemaVersion: hostapi.SupportedEventSchema + 1, Type: "session.started"}
	if a := tr.ObserveHistory(future); a != hostclient.ActionResync || !tr.ReadOnly() {
		t.Fatalf("newer schema: %s readOnly=%v", a, tr.ReadOnly())
	}
	next := hostapi.EventEnvelope{ID: "n1", Cursor: "c1.y", Reliability: hostapi.ReliabilityDurable, SchemaVersion: 1, Type: "session.started"}
	if a := tr.ObserveHistory(next); a != hostclient.ActionResync {
		t.Fatalf("event after a required unknown: %s", a)
	}
	tr.PageDone(hostapi.EventPage{NextCursor: "c1.z"})
	if tr.After() != "" {
		t.Fatal("a read-only tracker advanced its cursor")
	}
	// Retention expiry forgets the cursors and asks for a rebuild, but it is not an unlock: the
	// required-unknown block stays until an explicit Reset after an authoritative rebuild (HP1-F08).
	if !tr.HandleQueryError(hostapi.NewError(hostapi.CodeCursorExpired, "")) || tr.After() != "" {
		t.Fatal("CURSOR_EXPIRED must forget the cursors and ask for a rebuild")
	}
	if !tr.ReadOnly() || !tr.Expired() {
		t.Fatal("retention expiry must preserve the required-unknown block")
	}
	if tr.HandleQueryError(hostapi.NewError(hostapi.CodeUnavailable, "")) {
		t.Fatal("UNAVAILABLE asked for a rebuild")
	}
	tr.Reset()
	if tr.ReadOnly() || tr.Expired() || tr.After() != "" {
		t.Fatal("an explicit Reset after an authoritative rebuild did not unlock the tracker")
	}
}
