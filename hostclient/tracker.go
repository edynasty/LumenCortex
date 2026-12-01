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
	// ActionRefresh: a durable event whose class is optional and whose type this client does not
	// understand. Re-read the authoritative view of its scope (session, run, task state), then
	// MarkApplied: the cursor advances, nothing is shown as succeeded because of a notification.
	ActionRefresh Action = "refresh"
	// ActionCatchUp: the stream reported new durable history or a gap. Query history from After();
	// stream items are notifications and are never applied out of order.
	ActionCatchUp Action = "catch_up"
	// ActionHint: a live, cursorless event (progress). It may be shown, but it is not state: losing it is
	// repaired by re-reading, never by replay.
	ActionHint Action = "hint"
	// ActionResync: an event this client cannot prove it may ignore: a newer schema, a required type it
	// does not know, or a type with no published class. The tracker is read-only from now on; rebuild the
	// scope's view from authoritative reads and Reset.
	ActionResync Action = "resync"
	// ActionStale: an event that names a run generation which is no longer the session's current run.
	// It is an invalidation of its own generation: never authority for the current run. Advance past it;
	// re-read the authoritative view if it matters.
	ActionStale Action = "stale"
)

// maxSeen bounds the event ids remembered for duplicate detection.
const maxSeen = 4096

// Tracker applies one session's durable history exactly once and in order, whatever mix of live
// stream and history queries delivers it (HP-G06, HP-G07, HP1-F08). It separates the newest cursor
// received from the newest cursor applied: queries resume from the applied cursor, so an event that was
// received but not applied (a crash in between) is read again, and an applied one is recognised as a
// duplicate.
//
// A read-only tracker never advances its applied cursor: a required unknown, a newer schema or a filter
// change leaves the view untrustworthy until the client rebuilt it. Expiry (retention) forgets the
// cursors but does not unlock the view; only Reset — after an authoritative rebuild with the required
// capabilities confirmed — does. Cursors are opaque: the tracker compares them only for equality and
// binds a v1.1 stream/history page to one instance/filter/schema binding. A Tracker is not safe for
// concurrent use: one tracker serves one scope, filter and generation, processed serially.
type Tracker struct {
	known    func(eventType string) bool
	classes  func(eventType string) string
	applied  string
	received string
	readOnly bool
	expired  bool
	seen     map[string]struct{}
	order    []string

	// binding is the instance/filter/schema of the 1.1 cursors this tracker applies. It is adopted from
	// the first scoped stream opening item or history page and refused if it changes.
	instance string
	filter   string
	schema   int
	bound    bool

	// currentRun is the newest run generation this tracker applied; a stop of another generation is
	// stale and never authority for it.
	currentRun string
}

// NewTracker makes a tracker for one session. known reports the event types this client understands;
// nil understands none, so every durable event whose class is optional asks for a refresh and every one
// whose class is required makes the view read-only.
func NewTracker(known func(eventType string) bool) *Tracker {
	return NewTrackerWithClasses(known, nil)
}

// NewTrackerWithClasses is NewTracker with an explicit event class catalog. classes reports the safety
// class of a type (hostapi's classes when nil); a type the catalog does not define is required.
func NewTrackerWithClasses(known func(eventType string) bool, classes func(eventType string) string) *Tracker {
	if classes == nil {
		classes = hostapi.EventClassOf
	}
	return &Tracker{known: known, classes: classes, seen: map[string]struct{}{}}
}

// After is the cursor the next events.query resumes from: the newest applied one ("" from the start).
func (t *Tracker) After() string { return t.applied }

// Received is the newest cursor the tracker has seen in history, applied or not.
func (t *Tracker) Received() string { return t.received }

// ReadOnly reports that the view cannot be trusted: the client must not act on this scope's view until
// it rebuilt it from authoritative reads and called Reset.
func (t *Tracker) ReadOnly() bool { return t.readOnly }

// Expired reports that retained history was pruned under this tracker: its cursors were forgotten and
// the view must be rebuilt. Expiry is not an unlock: a read-only tracker stays read-only.
func (t *Tracker) Expired() bool { return t.expired }

// Binding is the instance/filter/schema the applied cursor belongs to ("" when unbound).
func (t *Tracker) Binding() (instance, filter string, schema int) {
	return t.instance, t.filter, t.schema
}

// ObserveStream classifies one live stream item of the 1.0 surface.
func (t *Tracker) ObserveStream(item hostapi.StreamItem) Action {
	switch item.Kind {
	case hostapi.StreamGap:
		return ActionCatchUp
	case hostapi.StreamEvent:
		if item.Event == nil {
			return ActionCatchUp
		}
		return t.observe(*item.Event, false)
	default:
		// An item kind of a newer server: the stream may have carried something this client cannot
		// interpret, so it catches up from history rather than assuming nothing happened.
		return ActionCatchUp
	}
}

// ObserveScopedStream classifies one item of the 1.1 scoped stream. The first item binds the stream; a
// binding the tracker cannot use is a resync, never a silent application.
func (t *Tracker) ObserveScopedStream(item hostapi.ScopedStreamItem) Action {
	if item.Kind == hostapi.StreamOpen {
		if item.Open == nil {
			return ActionCatchUp
		}
		return t.bind(item.Open.Instance, item.Open.Filter, item.Open.CursorSchema)
	}
	if item.Kind == hostapi.StreamGap {
		return ActionCatchUp
	}
	if item.Event == nil {
		return ActionCatchUp
	}
	return t.observe(*item.Event, false)
}

// ObserveHistory classifies one event of an events.query page, in page order.
func (t *Tracker) ObserveHistory(ev hostapi.EventEnvelope) Action {
	return t.observe(ev, true)
}

// ObserveHistoryPage binds an events.history page before its events are observed: a page of another
// instance, filter or cursor schema is a resync, so its cursor is never adopted.
func (t *Tracker) ObserveHistoryPage(page hostapi.EventsHistoryPage) Action {
	return t.bind(page.Instance, page.Filter, page.CursorSchema)
}

// observe classifies one event for either surface. History events are durable by definition; a stream
// event may be live.
func (t *Tracker) observe(ev hostapi.EventEnvelope, history bool) Action {
	if ev.SchemaVersion > hostapi.SupportedEventSchema {
		t.readOnly = true
		return ActionResync
	}
	if t.readOnly {
		return ActionResync
	}
	if ev.Reliability == hostapi.ReliabilityDurable && ev.Cursor != "" {
		t.received = ev.Cursor
	}
	if t.has(ev.ID) {
		return ActionDuplicate
	}
	if ev.Reliability != hostapi.ReliabilityDurable || ev.Cursor == "" {
		return ActionHint
	}
	if ev.Type == "run.stopped" && ev.RunID != "" && t.currentRun != "" && ev.RunID != t.currentRun {
		if !history {
			return ActionCatchUp
		}
		// A stop of a superseded generation is an invalidation for its own run: it says nothing about
		// the current one (HP1-F11).
		return ActionStale
	}
	if t.known != nil && t.known(ev.Type) {
		if !history {
			return ActionCatchUp
		}
		return ActionApply
	}
	switch t.classes(ev.Type) {
	case hostapi.EventClassOptional, hostapi.EventClassHint:
		if !history {
			return ActionCatchUp
		}
		return ActionRefresh
	default:
		// Required or no published class: the client cannot prove that ignoring it is safe.
		t.readOnly = true
		return ActionResync
	}
}

// bind adopts the 1.1 binding of a stream or page, or reports a resync when it differs from the one the
// applied cursor belongs to.
func (t *Tracker) bind(instance, filter string, schema int) Action {
	if schema > 0 && schema > hostapi.CursorSchemaV11 {
		t.readOnly = true
		return ActionResync
	}
	if !t.bound {
		t.instance, t.filter, t.schema, t.bound = instance, filter, schema, true
		return ActionHint
	}
	if t.instance != instance || t.filter != filter || (schema > 0 && t.schema != 0 && t.schema != schema) {
		// A different instance or filter is a different cursor space: the applied cursor is not
		// this one. The client re-reads from the start instead of mixing two histories.
		t.readOnly = true
		return ActionResync
	}
	return ActionHint
}

// MarkApplied records that ev was applied (or refreshed past). It never advances the cursor of a
// read-only or expired tracker: the view must be rebuilt first.
func (t *Tracker) MarkApplied(ev hostapi.EventEnvelope) {
	if t.readOnly || t.expired {
		return
	}
	if ev.Cursor != "" {
		t.applied = ev.Cursor
	}
	t.remember(ev.ID)
	if ev.Type == "run.started" && ev.RunID != "" {
		t.currentRun = ev.RunID
	}
	if ev.Type == "run.stopped" && ev.RunID != "" && ev.RunID == t.currentRun {
		t.currentRun = ""
	}
}

// PageDone records that every event of page was handled: the applied cursor moves to the page's
// NextCursor, which also skips events a filter left out.
func (t *Tracker) PageDone(page hostapi.EventPage) {
	if t.readOnly || t.expired {
		return
	}
	if page.NextCursor != "" {
		t.applied = page.NextCursor
		t.received = page.NextCursor
	}
}

// HistoryDone is PageDone for an events.history page.
func (t *Tracker) HistoryDone(page hostapi.EventsHistoryPage) {
	if t.readOnly || t.expired {
		return
	}
	if page.NextCursor != "" {
		t.applied = page.NextCursor
		t.received = page.NextCursor
	}
}

// HandleQueryError reports whether err means the view must be rebuilt (CURSOR_EXPIRED): the tracker
// then forgets its cursors so the client re-reads from the start. It never unlocks a read-only view:
// retention expiry and a required-unknown block are different things, and only Reset clears the block.
func (t *Tracker) HandleQueryError(err error) bool {
	var e *hostapi.Error
	if errors.As(err, &e) && e.Code == hostapi.CodeCursorExpired {
		t.expired = true
		t.forgetCursors()
		return true
	}
	return false
}

// Reset forgets cursors, duplicates and the read-only state. Call it only after an authoritative
// rebuild of the scope's view with the required capabilities confirmed usable: it is the explicit
// unlock, and nothing else is.
func (t *Tracker) Reset() {
	t.expired = false
	t.readOnly = false
	t.forgetCursors()
}

func (t *Tracker) forgetCursors() {
	t.applied, t.received, t.currentRun = "", "", ""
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
