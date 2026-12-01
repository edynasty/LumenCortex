package hostclient

import (
	"errors"

	"github.com/edynasty/LumenCortex/hostapi"
)

// Action is what a client does with one observed event or stream item.
type Action string

const (
	// ActionApply: a new durable event of a known type; apply it, then MarkApplied.
	ActionApply Action = "apply"
	// ActionDuplicate: already applied; do nothing.
	ActionDuplicate Action = "duplicate"
	// ActionRefresh: a durable event of a type this client does not know, under a schema it does know.
	// Re-read the authoritative view of its scope (session, run, task state), then MarkApplied: the
	// cursor advances, nothing is shown as succeeded because of an event the client did not understand.
	ActionRefresh Action = "refresh"
	// ActionCatchUp: the stream reported new durable history or a gap. Query history from After();
	// stream items are notifications and are never applied out of order.
	ActionCatchUp Action = "catch_up"
	// ActionHint: a live, cursorless event (progress). It may be shown, but it is not state: losing it is
	// repaired by re-reading, never by replay.
	ActionHint Action = "hint"
	// ActionResync: an event of a newer schema than this client knows (a required unknown). The tracker
	// is read-only until Reset; rebuild the scope's view from authoritative reads.
	ActionResync Action = "resync"
)

// maxSeen bounds the event ids remembered for duplicate detection.
const maxSeen = 4096

// Tracker applies one session's durable history exactly once and in order, whatever mix of live
// stream and history queries delivers it (HP-G06, HP-G07). It separates the newest cursor received from
// the newest cursor applied: queries resume from the applied cursor, so an event that was received but
// not applied (a crash in between) is read again, and an applied one is recognised as a duplicate.
//
// Cursors are opaque: the tracker never orders or compares them except for equality. A Tracker is not
// safe for concurrent use.
type Tracker struct {
	known    func(eventType string) bool
	applied  string
	received string
	readOnly bool
	seen     map[string]struct{}
	order    []string
}

// NewTracker makes a tracker for one session. known reports the event types this client understands;
// nil understands none, so every durable event asks for a refresh.
func NewTracker(known func(eventType string) bool) *Tracker {
	return &Tracker{known: known, seen: map[string]struct{}{}}
}

// After is the cursor the next events.query resumes from: the newest applied one ("" from the start).
func (t *Tracker) After() string { return t.applied }

// Received is the newest cursor the tracker has seen in history, applied or not.
func (t *Tracker) Received() string { return t.received }

// ReadOnly reports that a required unknown was seen: the client must not act on this scope's view until
// it rebuilt it and called Reset.
func (t *Tracker) ReadOnly() bool { return t.readOnly }

// ObserveStream classifies one live stream item.
func (t *Tracker) ObserveStream(item hostapi.StreamItem) Action {
	switch item.Kind {
	case hostapi.StreamGap:
		return ActionCatchUp
	case hostapi.StreamEvent:
		if item.Event == nil {
			return ActionCatchUp
		}
		ev := *item.Event
		if ev.SchemaVersion > hostapi.SupportedEventSchema {
			t.readOnly = true
			return ActionResync
		}
		if ev.Reliability != hostapi.ReliabilityDurable || ev.Cursor == "" {
			return ActionHint
		}
		if t.has(ev.ID) {
			return ActionDuplicate
		}
		return ActionCatchUp
	default:
		// An item kind of a newer server: the stream may have carried something this client cannot
		// interpret, so it catches up from history rather than assuming nothing happened.
		return ActionCatchUp
	}
}

// ObserveHistory classifies one event of an events.query page, in page order.
func (t *Tracker) ObserveHistory(ev hostapi.EventEnvelope) Action {
	if ev.Cursor != "" {
		t.received = ev.Cursor
	}
	if t.has(ev.ID) {
		return ActionDuplicate
	}
	if ev.SchemaVersion > hostapi.SupportedEventSchema {
		t.readOnly = true
		return ActionResync
	}
	if t.readOnly {
		return ActionResync
	}
	if t.known == nil || !t.known(ev.Type) {
		return ActionRefresh
	}
	return ActionApply
}

// MarkApplied records that ev was applied (or refreshed past).
func (t *Tracker) MarkApplied(ev hostapi.EventEnvelope) {
	if ev.Cursor != "" {
		t.applied = ev.Cursor
	}
	t.remember(ev.ID)
}

// PageDone records that every event of page was handled: the applied cursor moves to the page's
// NextCursor, which also skips events a filter left out.
func (t *Tracker) PageDone(page hostapi.EventPage) {
	if t.readOnly {
		return
	}
	if page.NextCursor != "" {
		t.applied = page.NextCursor
		t.received = page.NextCursor
	}
}

// HandleQueryError reports whether err means the view must be rebuilt (CURSOR_EXPIRED): the tracker is
// then reset, and the client rebuilds from authoritative reads before querying again from the start.
func (t *Tracker) HandleQueryError(err error) bool {
	var e *hostapi.Error
	if errors.As(err, &e) && e.Code == hostapi.CodeCursorExpired {
		t.Reset()
		return true
	}
	return false
}

// Reset forgets every cursor and the read-only state, after the client rebuilt its view.
func (t *Tracker) Reset() {
	t.applied, t.received, t.readOnly = "", "", false
	t.seen = map[string]struct{}{}
	t.order = t.order[:0]
}

func (t *Tracker) has(id string) bool {
	_, ok := t.seen[id]
	return id != "" && ok
}

func (t *Tracker) remember(id string) {
	if id == "" || t.has(id) {
		return
	}
	t.seen[id] = struct{}{}
	t.order = append(t.order, id)
	if len(t.order) > maxSeen {
		delete(t.seen, t.order[0])
		t.order = t.order[1:]
	}
}
