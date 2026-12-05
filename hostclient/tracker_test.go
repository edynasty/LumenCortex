package hostclient_test

import (
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

func envelope(id, typ, reliability, cursor, runID string) hostapi.EventEnvelope {
	return hostapi.EventEnvelope{
		ID: id, Type: typ, SchemaVersion: 1, Reliability: reliability, Cursor: cursor, RunID: runID,
	}
}

// HP1-F08: a durable event whose type this client does not understand is only safe to skip when the
// published catalog says it is optional. A required one, or one with no published class, invalidates
// the view: the tracker refuses to advance its cursor and asks for a rebuild that no expiry can unlock.
func TestRequiredUnknownBlocksTheAppliedCursor(t *testing.T) {
	tr := hostclient.NewTracker(func(string) bool { return false })
	// The class catalog says run.stopped is required; the client did not declare it known.
	ev := envelope("e1", "run.stopped", hostapi.ReliabilityDurable, "c1.a", "run-1")
	if a := tr.ObserveHistory(ev); a != hostclient.ActionResync || !tr.ReadOnly() {
		t.Fatalf("required unknown: %s readOnly=%v", a, tr.ReadOnly())
	}
	tr.MarkApplied(ev)
	if tr.After() != "" {
		t.Fatal("a read-only tracker advanced its applied cursor")
	}
	// A known required type is applied.
	known := hostclient.NewTracker(func(string) bool { return true })
	if a := known.ObserveHistory(envelope("e1", "run.stopped", hostapi.ReliabilityDurable, "c1.a", "run-1")); a != hostclient.ActionApply {
		t.Fatalf("known required: %s", a)
	}
	known.MarkApplied(envelope("e1", "run.stopped", hostapi.ReliabilityDurable, "c1.a", "run-1"))
	if known.After() != "c1.a" {
		t.Fatalf("known required did not advance: %q", known.After())
	}
}

// An optional event this client does not understand is a refresh: the authoritative view already holds
// the same fact, so the cursor may advance after that read.
func TestOptionalUnknownRefreshes(t *testing.T) {
	tr := hostclient.NewTracker(func(string) bool { return false })
	ev := envelope("o1", "tool.start", hostapi.ReliabilityDurable, "c1.o", "")
	if a := tr.ObserveHistory(ev); a != hostclient.ActionRefresh || tr.ReadOnly() {
		t.Fatalf("optional unknown: %s readOnly=%v", a, tr.ReadOnly())
	}
	tr.MarkApplied(ev)
	if tr.After() != "c1.o" {
		t.Fatalf("optional unknown did not advance: %q", tr.After())
	}
}

// A type with no published class cannot be proven harmless, so it blocks like a required one.
func TestUnclassifiedTypeIsConservative(t *testing.T) {
	tr := hostclient.NewTracker(func(string) bool { return false })
	if a := tr.ObserveHistory(envelope("u1", "future.unknown", hostapi.ReliabilityDurable, "c1.u", "")); a != hostclient.ActionResync || !tr.ReadOnly() {
		t.Fatalf("unclassified: %s readOnly=%v", a, tr.ReadOnly())
	}
}

// A newer schema reusing an applied ID is still a newer schema: the duplicate check must not hide it.
func TestNewerSchemaWithReusedIDResyncs(t *testing.T) {
	tr := hostclient.NewTracker(func(string) bool { return true })
	first := envelope("same", "run.started", hostapi.ReliabilityDurable, "c1.s", "run-1")
	if a := tr.ObserveHistory(first); a != hostclient.ActionApply {
		t.Fatalf("first: %s", a)
	}
	tr.MarkApplied(first)
	future := first
	future.SchemaVersion = hostapi.SupportedEventSchema + 1
	if a := tr.ObserveHistory(future); a != hostclient.ActionResync || !tr.ReadOnly() {
		t.Fatalf("newer schema with a reused id: %s readOnly=%v", a, tr.ReadOnly())
	}
}

// Expiry forgets the cursors but does not unlock a blocked view; Reset is the only unlock and only
// after an authoritative rebuild.
func TestExpiryDoesNotUnlock(t *testing.T) {
	tr := hostclient.NewTracker(func(string) bool { return false })
	blocked := envelope("b1", "run.stopped", hostapi.ReliabilityDurable, "c1.b", "run-1")
	if a := tr.ObserveHistory(blocked); a != hostclient.ActionResync {
		t.Fatalf("unexpected %s", a)
	}
	if !tr.ReadOnly() {
		t.Fatal("not blocked")
	}
	if !tr.HandleQueryError(hostapi.NewError(hostapi.CodeCursorExpired, "")) {
		t.Fatal("CURSOR_EXPIRED must ask for a rebuild")
	}
	if !tr.ReadOnly() || !tr.Expired() || tr.After() != "" {
		t.Fatalf("expiry: readOnly=%v expired=%v after=%q", tr.ReadOnly(), tr.Expired(), tr.After())
	}
	tr.Reset()
	if tr.ReadOnly() || tr.Expired() {
		t.Fatal("Reset after an authoritative rebuild must unlock")
	}
}

// A gap and an unknown stream item are catch-ups; a live event is a hint and never durable state.
func TestStreamClassification(t *testing.T) {
	tr := hostclient.NewTracker(func(string) bool { return true })
	cases := []struct {
		name string
		item hostapi.StreamItem
		want hostclient.Action
	}{
		{"gap", hostapi.StreamItem{Kind: hostapi.StreamGap, Gap: &hostapi.StreamGapInfo{Lost: 2}}, hostclient.ActionCatchUp},
		{"unknown kind", hostapi.StreamItem{Kind: "future"}, hostclient.ActionCatchUp},
		{"live", hostapi.StreamItem{Kind: hostapi.StreamEvent, Event: &hostapi.EventEnvelope{ID: "l", Type: "tool.output", Reliability: hostapi.ReliabilityLive, SchemaVersion: 1}}, hostclient.ActionHint},
		{"durable out of order", hostapi.StreamItem{Kind: hostapi.StreamEvent, Event: ptrEvent(envelope("d", "run.stopped", hostapi.ReliabilityDurable, "c1.d", "run-1"))}, hostclient.ActionCatchUp},
	}
	for _, c := range cases {
		if got := tr.ObserveStream(c.item); got != c.want {
			t.Fatalf("%s: %s, want %s", c.name, got, c.want)
		}
	}
	if tr.After() != "" || tr.Received() != "c1.d" {
		t.Fatalf("live catch-up advanced applied history: after=%q received=%q", tr.After(), tr.Received())
	}
}

func ptrEvent(ev hostapi.EventEnvelope) *hostapi.EventEnvelope { return &ev }

// The 1.1 stream's opening item binds the cursor space; a page or stream of another instance or
// filter is a resync, never a silent continuation of a different history.
func TestScopedBindingMismatchResyncs(t *testing.T) {
	tr := hostclient.NewTracker(func(string) bool { return true })
	open := hostapi.ScopedStreamItem{Kind: hostapi.StreamOpen, Open: &hostapi.ScopedStreamOpen{
		SessionID: "s", Instance: "i1", CursorSchema: hostapi.CursorSchemaV11, Filter: "f1",
	}}
	if a := tr.ObserveScopedStream(open); a != hostclient.ActionHint {
		t.Fatalf("first open: %s", a)
	}
	other := open
	other.Open = &hostapi.ScopedStreamOpen{SessionID: "s", Instance: "i2", CursorSchema: hostapi.CursorSchemaV11, Filter: "f1"}
	if a := tr.ObserveScopedStream(other); a != hostclient.ActionResync || !tr.ReadOnly() {
		t.Fatalf("instance change: %s readOnly=%v", a, tr.ReadOnly())
	}
	fresh := hostclient.NewTracker(func(string) bool { return true })
	page := hostapi.EventsHistoryPage{Instance: "i1", Filter: "f1", CursorSchema: hostapi.CursorSchemaV11}
	if a := fresh.ObserveHistoryPage(page); a != hostclient.ActionHint {
		t.Fatalf("bound page: %s", a)
	}
	page.Filter = "f2"
	if a := fresh.ObserveHistoryPage(page); a != hostclient.ActionResync || !fresh.ReadOnly() {
		t.Fatalf("filter change: %s readOnly=%v", a, fresh.ReadOnly())
	}
}

// A stop of a superseded run generation is stale: it is never authority for the current run, and it
// does not clear the current generation (HP1-F11).
func TestSupersededRunStopIsStale(t *testing.T) {
	tr := hostclient.NewTracker(func(string) bool { return true })
	startB := envelope("s1", "run.started", hostapi.ReliabilityDurable, "c1.1", "run-B")
	tr.MarkApplied(startB)
	stopA := envelope("s2", "run.stopped", hostapi.ReliabilityDurable, "c1.2", "run-A")
	if a := tr.ObserveHistory(stopA); a != hostclient.ActionStale {
		t.Fatalf("stop of a superseded run: %s", a)
	}
	tr.MarkApplied(stopA)
	stopB := envelope("s3", "run.stopped", hostapi.ReliabilityDurable, "c1.3", "run-B")
	if a := tr.ObserveHistory(stopB); a != hostclient.ActionApply {
		t.Fatalf("stop of the current run: %s", a)
	}
}

// While blocked, a page's NextCursor never moves the applied cursor.
func TestBlockedPageDoesNotAdvance(t *testing.T) {
	tr := hostclient.NewTracker(func(string) bool { return false })
	tr.ObserveHistory(envelope("x", "run.stopped", hostapi.ReliabilityDurable, "c1.x", "r"))
	tr.HistoryDone(hostapi.EventsHistoryPage{NextCursor: "c1.page"})
	tr.PageDone(hostapi.EventPage{NextCursor: "c1.page"})
	if tr.After() != "" {
		t.Fatalf("a blocked tracker advanced to %q", tr.After())
	}
}
