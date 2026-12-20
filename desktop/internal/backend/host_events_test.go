package backend

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// These tests drive Desktop's Host event consumers (host_events.go) against a real Core: the Engine, the
// in-process Host and Core's own event bus. Events come from real Hub commands (attach records durable
// hub.command.accepted events with no run and no model request).

// hubRecorder collects a Hub stream's notices.
type hubRecorder struct {
	mu      sync.Mutex
	notices []HubEventNotice
}

func (h *hubRecorder) deliver(n HubEventNotice) {
	h.mu.Lock()
	h.notices = append(h.notices, n)
	h.mu.Unlock()
}

func (h *hubRecorder) snapshot() []HubEventNotice {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]HubEventNotice(nil), h.notices...)
}

// applied lists the ids of the durable events the stream applied, in delivery order.
func (h *hubRecorder) applied() []string {
	var ids []string
	for _, n := range h.snapshot() {
		for _, e := range n.Events {
			if e.Cursor != "" {
				ids = append(ids, e.ID)
			}
		}
	}
	return ids
}

func (h *hubRecorder) await(t *testing.T, what string, ok func([]HubEventNotice) bool) []HubEventNotice {
	t.Helper()
	var got []HubEventNotice
	waitUntil(t, what, func() bool {
		got = h.snapshot()
		return ok(got)
	})
	return got
}

func opened(ns []HubEventNotice) (HubEventNotice, bool) {
	for _, n := range ns {
		if n.Opened {
			return n, true
		}
	}
	return HubEventNotice{}, false
}

func closedNotice(ns []HubEventNotice) (HubEventNotice, bool) {
	for _, n := range ns {
		if n.Closed {
			return n, true
		}
	}
	return HubEventNotice{}, false
}

func attach(t *testing.T, r *Runtime, sessionID, id string) {
	t.Helper()
	if _, err := r.ControlHub(context.Background(), HubCommand{SessionID: sessionID, CommandID: id, Verb: lcx.HubVerbAttach}); err != nil {
		t.Fatal(err)
	}
}

// historyAfter reads every durable event id after cursor through the Host, as the timeline does.
func historyAfter(t *testing.T, r *Runtime, sessionID, cursor string) []string {
	t.Helper()
	var ids []string
	for {
		page, err := r.EventsHistory(context.Background(), sessionID, cursor, 1000)
		if err != nil || page.Reset != "" {
			t.Fatalf("history after %q: %+v, %v", cursor, page.Reset, err)
		}
		for _, e := range page.Events {
			ids = append(ids, e.ID)
		}
		if !page.HasMore {
			return ids
		}
		cursor = page.NextCursor
	}
}

func subscribeHub(t *testing.T, r *Runtime, sessionID, after string, buffer int, deliver func(HubEventNotice)) func() {
	t.Helper()
	stop, err := r.SubscribeHubEvents(context.Background(), sessionID, after, buffer, deliver)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	return stop
}

// A new stream starts at the end of the history: it opens with the cursor of the newest event, delivers
// nothing older, and then every new event once.
func TestHubStreamOpensAtTheEndAndDeliversNewEvents(t *testing.T) {
	r := openHubWorkspace(t, nil)
	session, err := r.CreateSession(context.Background(), "hub opens at the end")
	if err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		attach(t, r, session.ID, fmt.Sprintf("before-%d", i))
	}
	before := historyAfter(t, r, session.ID, "")
	rec := &hubRecorder{}
	subscribeHub(t, r, session.ID, "", 0, rec.deliver)
	ns := rec.await(t, "the opening notice", func(ns []HubEventNotice) bool { _, ok := opened(ns); return ok })
	open, _ := opened(ns)
	if open.Cursor == "" || len(rec.applied()) != 0 {
		t.Fatalf("opening %+v applied %v; want the end cursor and no history", open, rec.applied())
	}
	if after := historyAfter(t, r, session.ID, open.Cursor); len(after) != 0 || len(before) == 0 {
		t.Fatalf("the opening cursor is not the end of %d events: %d after it", len(before), len(after))
	}
	attach(t, r, session.ID, "after")
	want := historyAfter(t, r, session.ID, open.Cursor)
	rec.await(t, "the new events", func([]HubEventNotice) bool { return len(rec.applied()) >= len(want) })
	if got := rec.applied(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("applied %v, history after the opening %v", got, want)
	}
	if !hasType(rec.snapshot(), "hub.command.accepted") {
		t.Fatal("the attach's event never reached the panel")
	}
	// The page tells a notice it never received by the stream's numbering.
	if ns := rec.snapshot(); !seqsContiguous(ns) {
		t.Fatalf("notice numbers are not 1..%d: %+v", len(ns), ns)
	}
}

func hasType(ns []HubEventNotice, eventType string) bool {
	for _, n := range ns {
		for _, e := range n.Events {
			if e.Type == eventType {
				return true
			}
		}
	}
	return false
}

// A stream resumed from an earlier cursor applies every event after it, in history order and once,
// even far more than one catch-up page.
func TestHubStreamResumesEveryEventAfterItsCursor(t *testing.T) {
	r := openHubWorkspace(t, nil)
	session, err := r.CreateSession(context.Background(), "hub resume")
	if err != nil {
		t.Fatal(err)
	}
	first := &hubRecorder{}
	stop := subscribeHub(t, r, session.ID, "", 0, first.deliver)
	ns := first.await(t, "the opening notice", func(ns []HubEventNotice) bool { _, ok := opened(ns); return ok })
	open, _ := opened(ns)
	stop()
	for i := range 450 {
		attach(t, r, session.ID, fmt.Sprintf("bulk-%d", i))
	}
	want := historyAfter(t, r, session.ID, open.Cursor)
	if len(want) <= 2*hubEventPageLimit {
		t.Fatalf("only %d events after the cursor; the test needs more than two catch-up pages", len(want))
	}
	rec := &hubRecorder{}
	subscribeHub(t, r, session.ID, open.Cursor, 0, rec.deliver)
	rec.await(t, "the resumed events", func([]HubEventNotice) bool { return len(rec.applied()) >= len(want) })
	if got := rec.applied(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("resumed %d events, history holds %d after the cursor (or another order)", len(got), len(want))
	}
}

// When the live subscription drops deliveries the Host reports a gap; the stream reads the missing
// history and the panel gets every event once, plus the gap.
func TestHubStreamRepairsAGapFromHistory(t *testing.T) {
	r := openHubWorkspace(t, nil)
	session, err := r.CreateSession(context.Background(), "hub gap")
	if err != nil {
		t.Fatal(err)
	}
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	rec := &hubRecorder{}
	deliver := func(n HubEventNotice) {
		rec.deliver(n)
		if n.Opened {
			<-gate // Keep the Desktop reader from draining the real Host subscription.
		}
	}
	subscribeHub(t, r, session.ID, "", 1, deliver)
	t.Cleanup(release) // Unblock delivery before the subscription's cleanup waits for it.
	ns := rec.await(t, "the opening notice", func(ns []HubEventNotice) bool { _, ok := opened(ns); return ok })
	open, _ := opened(ns)
	for i := range 10 {
		attach(t, r, session.ID, fmt.Sprintf("attach-%d", i))
	}
	want := historyAfter(t, r, session.ID, open.Cursor)
	release()
	// History can already have delivered every row before the stream reports its gap.
	ns = rec.await(t, "the gap repair", func(ns []HubEventNotice) bool {
		if len(rec.applied()) < len(want) {
			return false
		}
		for _, n := range ns {
			if n.Gap != nil {
				return true
			}
		}
		return false
	})
	var gap *HubEventGap
	for _, n := range ns {
		if n.Gap != nil {
			gap = n.Gap
			if !n.Repaired {
				t.Fatalf("a gap notice without the repaired history: %+v", n)
			}
		}
	}
	if gap == nil || gap.Lost <= 0 {
		t.Fatalf("no gap was reported: %+v", gap)
	}
	if got := rec.applied(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("applied %v, history %v", got, want)
	}
}

// A stream its caller stops says nothing more; one the workspace's close ends says so, with a reason.
func TestHubStreamReportsItsEnd(t *testing.T) {
	r := openHubWorkspace(t, nil)
	session, err := r.CreateSession(context.Background(), "hub stream end")
	if err != nil {
		t.Fatal(err)
	}
	stopped := &hubRecorder{}
	stop := subscribeHub(t, r, session.ID, "", 0, stopped.deliver)
	stopped.await(t, "the opening notice", func(ns []HubEventNotice) bool { _, ok := opened(ns); return ok })
	stop()
	attach(t, r, session.ID, "after-stop")
	if n, ok := closedNotice(stopped.snapshot()); ok || hasType(stopped.snapshot(), "hub.command.accepted") {
		t.Fatalf("a stream its caller stopped kept talking: %+v", n)
	}

	live := &hubRecorder{}
	subscribeHub(t, r, session.ID, "", 0, live.deliver)
	live.await(t, "the opening notice", func(ns []HubEventNotice) bool { _, ok := opened(ns); return ok })
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	ns := live.await(t, "the closing notice", func(ns []HubEventNotice) bool { _, ok := closedNotice(ns); return ok })
	end, _ := closedNotice(ns)
	if end.SessionID != session.ID || end.Error == "" || end.End == "" || end.Reset {
		t.Fatalf("closing notice %+v", end)
	}
}

// Withdrawing the stream's authorization ends it as revoked, at once and without a further event, and
// a new stream is refused by the Host: nothing reopens it through the Engine.
func TestHubStreamEndsWhenItsAuthorizationIsRevoked(t *testing.T) {
	r := openHubWorkspace(t, nil)
	session, err := r.CreateSession(context.Background(), "hub revoked")
	if err != nil {
		t.Fatal(err)
	}
	rec := &hubRecorder{}
	subscribeHub(t, r, session.ID, "", 0, rec.deliver)
	rec.await(t, "the opening notice", func(ns []HubEventNotice) bool { _, ok := opened(ns); return ok })
	r.host.embedded.SetGrants([]string{hostapi.CapSessionsRead})
	t.Cleanup(func() { r.host.embedded.SetGrants(nil) })
	ns := rec.await(t, "the closing notice", func(ns []HubEventNotice) bool { _, ok := closedNotice(ns); return ok })
	if end, _ := closedNotice(ns); end.End != HubEndRevoked || end.Reset {
		t.Fatalf("closing notice %+v, want revoked", end)
	}
	attach(t, r, session.ID, "after-revoke")
	if hasType(rec.snapshot(), "hub.command.accepted") {
		t.Fatal("a revoked stream delivered an event")
	}
	if _, err := r.SubscribeHubEvents(context.Background(), session.ID, "", 0, rec.deliver); !isHostCode(err, hostapi.CodePermissionDenied) {
		t.Fatalf("a new stream without the grant: %v, want PERMISSION_DENIED", err)
	}
	if _, err := r.EventsHistory(context.Background(), session.ID, "", 10); !isHostCode(err, hostapi.CodePermissionDenied) {
		t.Fatalf("history without the grant: %v, want PERMISSION_DENIED", err)
	}
}

// An event of a type this Desktop does not handle and the Host classes required (here: no published
// class, which the Host treats as required) stops the stream for a rebuild. The applied cursor stays
// before the event, so nothing is applied past what the Desktop understood.
func TestHubStreamStopsAtARequiredUnknownEvent(t *testing.T) {
	r := openHubWorkspace(t, nil)
	r.eventKnown = func(eventType string) bool {
		return !strings.HasPrefix(eventType, "hub.") && desktopKnowsEvent(eventType)
	}
	session, err := r.CreateSession(context.Background(), "hub unknown")
	if err != nil {
		t.Fatal(err)
	}
	if _, published := hostapi.KnownEventClass("hub.command.accepted"); published {
		t.Fatal("the test needs a type with no published class")
	}
	rec := &hubRecorder{}
	subscribeHub(t, r, session.ID, "", 0, rec.deliver)
	ns := rec.await(t, "the opening notice", func(ns []HubEventNotice) bool { _, ok := opened(ns); return ok })
	open, _ := opened(ns)
	attach(t, r, session.ID, "unknown")
	ns = rec.await(t, "the closing notice", func(ns []HubEventNotice) bool { _, ok := closedNotice(ns); return ok })
	end, _ := closedNotice(ns)
	if end.End != HubEndResync || !end.Reset {
		t.Fatalf("closing notice %+v, want a resync that resets the cursor", end)
	}
	if hasType(ns, "hub.command.accepted") {
		t.Fatal("the unknown event was delivered as applied")
	}
	if end.Cursor != open.Cursor {
		t.Fatalf("the applied cursor moved past the unknown event: %q, opened at %q", end.Cursor, open.Cursor)
	}
	// R3-B3: EventsHistory must enforce the same fail-closed rule as the Hub stream while the event
	// type is unknown; restoring desktopKnowsEvent lets the test confirm the event sits after end.Cursor.
	if _, err := r.EventsHistory(context.Background(), session.ID, end.Cursor, 100); !errors.Is(err, ErrEventTypeUnsupported) {
		t.Fatalf("EventsHistory with unknown required event err=%v, want ErrEventTypeUnsupported", err)
	}
	r.mu.Lock()
	r.eventKnown = nil
	r.mu.Unlock()
	if after := historyAfter(t, r, session.ID, end.Cursor); len(after) == 0 {
		t.Fatal("history after the applied cursor does not hold the unknown event")
	}
}

// A cursor the Host cannot resume for this stream (here: one of a filtered history read) ends the stream
// as a cursor reset; the timeline's history read reports the reset with its reason instead of failing.
func TestHostEventCursorOfAnotherFilterIsAReset(t *testing.T) {
	r := openHubWorkspace(t, nil)
	session, err := r.CreateSession(context.Background(), "hub reset")
	if err != nil {
		t.Fatal(err)
	}
	attach(t, r, session.ID, "first")
	filtered, err := r.host.client.EventsHistory(context.Background(), hostapi.EventsHistoryRequest{
		Scope: r.host.client.Session(session.ID), Type: "hub.command.accepted", Limit: 10,
	})
	if err != nil || filtered.NextCursor == "" {
		t.Fatalf("filtered history: %+v, %v", filtered, err)
	}
	rec := &hubRecorder{}
	subscribeHub(t, r, session.ID, filtered.NextCursor, 0, rec.deliver)
	ns := rec.await(t, "the closing notice", func(ns []HubEventNotice) bool { _, ok := closedNotice(ns); return ok })
	if end, _ := closedNotice(ns); end.End != HubEndCursorReset || !end.Reset {
		t.Fatalf("closing notice %+v, want a cursor reset", end)
	}
	if _, ok := opened(ns); ok {
		t.Fatal("a stream whose cursor was refused opened")
	}
	page, err := r.EventsHistory(context.Background(), session.ID, filtered.NextCursor, 10)
	if err != nil || page.Reset != hostapi.CursorResetFilterChanged || len(page.Events) != 0 {
		t.Fatalf("history with the filtered cursor: %+v, %v", page, err)
	}
}

// The timeline's history is Core's durable history, page by page, through the Host.
func TestHostEventsHistoryIsCoresHistory(t *testing.T) {
	r := openHubWorkspace(t, nil)
	session, err := r.CreateSession(context.Background(), "history")
	if err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		attach(t, r, session.ID, fmt.Sprintf("h-%d", i))
	}
	// The oracle is Core's own store read through the Engine, independent of the Host path under test.
	core, err := r.engine.QueryRuntimeEvents(context.Background(), RuntimeEventQuery{SessionID: session.ID, Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, e := range core.Events {
		want = append(want, e.ID)
	}
	var got []string
	for cursor := ""; ; {
		page, err := r.EventsHistory(context.Background(), session.ID, cursor, 2)
		if err != nil || page.Reset != "" {
			t.Fatalf("page after %q: %+v, %v", cursor, page, err)
		}
		for _, e := range page.Events {
			if e.Cursor == "" || e.Reliability != hostapi.ReliabilityDurable {
				t.Fatalf("history event without a durable cursor: %+v", e)
			}
			got = append(got, e.ID)
		}
		if !page.HasMore {
			break
		}
		if page.NextCursor == "" || page.NextCursor == cursor {
			t.Fatalf("page does not advance: %+v", page)
		}
		cursor = page.NextCursor
	}
	if strings.Join(got, ",") != strings.Join(want, ",") || len(want) == 0 {
		t.Fatalf("Host history %v, Core history %v", got, want)
	}
}

// Desktop knows exact event types, not families (DT04 §12.2). The reviewed published list is the Host's
// class catalog at the pinned contract, no more and no less, so a type Core adds fails here until it is
// reviewed; the reviewed unpublished types are not in the catalog (else they belong to the first list).
// Through Core's own Tracker, a type of a known family that nobody reviewed is a resync, not an apply.
func TestDesktopKnowsExactReviewedEventTypes(t *testing.T) {
	catalog := hostapi.EventClasses()
	for eventType := range catalog {
		if !desktopReviewedPublishedEvents[eventType] {
			t.Errorf("published event type %q has not been reviewed by Desktop", eventType)
		}
	}
	for eventType := range desktopReviewedPublishedEvents {
		if _, ok := catalog[eventType]; !ok {
			t.Errorf("reviewed published type %q is not in the Host's catalog", eventType)
		}
	}
	for eventType := range desktopReviewedUnpublishedEvents {
		if class, ok := hostapi.KnownEventClass(eventType); ok {
			t.Errorf("%q now has the published class %q: move it to the published list", eventType, class)
		}
	}
	cursor := 0
	durable := func(eventType string) hostapi.EventEnvelope {
		cursor++
		return hostapi.EventEnvelope{ID: fmt.Sprintf("e%d", cursor), Type: eventType, SchemaVersion: 1,
			Reliability: hostapi.ReliabilityDurable, Cursor: fmt.Sprintf("c%d", cursor)}
	}
	for _, eventType := range []string{"session.complete", "agent.steer.applied", "task_state.changed"} {
		if got := hostclient.NewTracker(desktopKnowsEvent).ObserveHistory(durable(eventType)); got != hostclient.ActionApply {
			t.Errorf("reviewed %q: %v, want apply", eventType, got)
		}
	}
	// A sibling of known types in known families, and a run-time-named type of an open set.
	for _, eventType := range []string{"session.frobnicated", "run.paused", "task_state.forked", "hook.BeforeToolCall", "debug.breakpoint"} {
		if desktopKnowsEvent(eventType) {
			t.Errorf("unreviewed %q counts as known", eventType)
		}
		if got := hostclient.NewTracker(desktopKnowsEvent).ObserveHistory(durable(eventType)); got != hostclient.ActionResync {
			t.Errorf("unreviewed %q: %v, want resync", eventType, got)
		}
	}
}

// seqsContiguous reports whether a stream's notices are numbered 1..n in delivery order.
func seqsContiguous(ns []HubEventNotice) bool {
	for i, n := range ns {
		if n.Seq != int64(i+1) {
			return false
		}
	}
	return true
}

// HBS08-NEON-F06: a history page holding an event of a newer envelope schema is refused whole; Core 1.2
// only emits schema 1, so the page is built here.
func TestHostEventsHistoryRefusesANewerEventSchema(t *testing.T) {
	ok := []hostapi.EventEnvelope{{ID: "e1", SchemaVersion: 1}, {ID: "e2", SchemaVersion: hostapi.SupportedEventSchema}}
	if err := knownEventSchemas(ok); err != nil {
		t.Fatalf("a page of known schemas refused: %v", err)
	}
	newer := append(ok, hostapi.EventEnvelope{ID: "e3", SchemaVersion: hostapi.SupportedEventSchema + 1})
	if err := knownEventSchemas(newer); !errors.Is(err, ErrEventSchemaUnsupported) || !strings.Contains(err.Error(), "e3") {
		t.Fatalf("a page with a newer schema: %v, want ErrEventSchemaUnsupported naming e3", err)
	}
}
