package hostapi

import "encoding/json"

// ---- Host API 1.1: scoped event history, scoped subscription and event detail (HP1-F06..F08, HP-10) ----
//
// The 1.0 event surface (events.query / events.subscribe / EventEnvelope / EventPage) is unchanged and
// remains the trusted Embedded compatibility surface. The 1.1 surface is additive and negotiated through
// its capabilities: cursors are bound to one workspace, session, filter, event schema and store
// instance, so a filtered pointer can never be replayed as a broader one; a stream opens with an
// explicit binding item; event detail is a separate grant and a bounded projection of already
// authorized transcript rows, never a copy of the transcript or of provider output.

// Method names of the additive 1.1 event surface.
const (
	MethodEventsHistory         = "events.history"
	MethodSubscribeEventsScoped = "events.subscribeScoped"
	MethodEventsDetail          = "events.detail"
)

// Capability names of the additive 1.1 event surface. Each is a separate grant: reading scoped history
// never implies reading detail content, and neither is required for the 1.0 surface.
const (
	CapEventsHistory         = "events.session.history.v1"
	CapEventsSubscribeScoped = "events.session.subscribe.scoped.v1"
	CapEventsDetail          = "events.session.detail.v1"
)

// CursorSchemaV11 is the cursor generation of the 1.1 history and stream methods. A cursor of another
// generation is a reset (CURSOR_EXPIRED), never a resume.
const CursorSchemaV11 = 2

// MaxEventDetailBytes bounds the arguments and the result of one event detail; a larger value is
// omitted with its size, never truncated into a different document.
const MaxEventDetailBytes = 64 << 10

// Cursor reset reasons reported by CURSOR_EXPIRED for the 1.1 surface.
const (
	CursorResetRetention       = "retention"
	CursorResetFilterChanged   = "filter_changed"
	CursorResetSchemaChanged   = "schema_changed"
	CursorResetInstanceChanged = "instance_changed"
	// CursorResetAhead: the position is beyond the session's committed history, so it is not a resume
	// point of this store. It is never treated as a complete replay.
	CursorResetAhead = "ahead_of_history"
)

// Event safety classes. The class says what a client that does not understand an event of this type
// must do; it is never permission and never a claim that an effect happened.
const (
	// EventClassRequired: not understanding the event invalidates the scope's view. The client rebuilds
	// it from authoritative reads and stays read-only until it did.
	EventClassRequired = "required"
	// EventClassOptional: the event carries information the view already has elsewhere. The client
	// refreshes the authoritative view of its scope and advances past it.
	EventClassOptional = "optional"
	// EventClassHint: live progress without a durable cursor. Losing it is repaired by re-reading.
	EventClassHint = "hint"
)

// publicEventClasses is the closed class catalog of the public event surface. A type not listed here has
// an undetermined safety class and is treated as required (conservative), so a newer Core can never make
// an older client apply something it does not understand.
var publicEventClasses = map[string]string{
	// Run and session lifecycle: a client that misses these cannot claim the session is idle or done.
	"run.started":            EventClassRequired,
	"run.stopped":            EventClassRequired,
	"session.complete":       EventClassRequired,
	"session.title":          EventClassOptional,
	"context.compacted":      EventClassOptional,
	"session.interrupted":    EventClassRequired,
	"session.imported":       EventClassRequired,
	"session.isolated":       EventClassRequired,
	"session.projected":      EventClassRequired,
	"session.start":          EventClassOptional,
	"session.message":        EventClassOptional,
	"source.revoked":         EventClassRequired,
	"capability.changed":     EventClassRequired,
	"window.overflow":        EventClassRequired,
	"worktree.created":       EventClassRequired,
	"worktree.applied":       EventClassRequired,
	"worktree.removed":       EventClassRequired,
	"mcp.stopped":            EventClassRequired,
	"schedule.changed":       EventClassRequired,
	"schedule.fired":         EventClassRequired,
	"plugin.failed":          EventClassRequired,
	"plugin.hook.failed":     EventClassRequired,
	"hub.state.error":        EventClassRequired,
	"verification.completed": EventClassOptional,
	"notebook.updated":       EventClassOptional,

	// Tools: the durable rows carry the arguments and the result; the events are notifications.
	"tool.start":     EventClassOptional,
	"tool.end":       EventClassOptional,
	"tool.started":   EventClassOptional,
	"tool.completed": EventClassOptional,
	"tool.output":    EventClassHint,
	"edit.committed": EventClassHint,
	"edit.conflict":  EventClassHint,

	// Model and provider progress: never state.
	"llm.request":            EventClassOptional,
	"llm.complete":           EventClassOptional,
	"llm.delta":              EventClassHint,
	"model.output":           EventClassHint,
	"provider.failover":      EventClassOptional,
	"provider.retry":         EventClassOptional,
	"provider.recovered":     EventClassOptional,
	"provider.cooldown":      EventClassOptional,
	"provider.retry_stopped": EventClassOptional,
	"window.capacity_retry":  EventClassOptional,
	"budget.warning":         EventClassOptional,
	"budget.spend":           EventClassOptional,
	"debug.agent.state":      EventClassHint,

	// Task State, tasks, jobs and workers: durable decisions a view must re-read.
	"task_state.changed":              EventClassRequired,
	"task_state.resolved":             EventClassRequired,
	"task_state.evidence_unavailable": EventClassRequired,
	"task_state.edit_queued":          EventClassRequired,
	"task.started":                    EventClassRequired,
	"task.delivered":                  EventClassRequired,
	"task.lease.claimed":              EventClassRequired,
	"task.lease.released":             EventClassRequired,
	"task.lease.renewed":              EventClassRequired,
	"task.lease.expired":              EventClassRequired,
	"task.lease.transferred":          EventClassRequired,
	"task.lease.rejected":             EventClassRequired,
	"task.lease.error":                EventClassRequired,
	"worker.task.assigned":            EventClassRequired,
	"worker.task.blocked":             EventClassRequired,
	"worker.result.ready":             EventClassRequired,
	"worker.message.sent":             EventClassRequired,
	"worker.message.received":         EventClassRequired,
	"worker.message.acked":            EventClassRequired,
	"job.state":                       EventClassRequired,
	"delivery.result":                 EventClassRequired,

	// Approvals and gates: a decision is read from Core, never inferred from the notification.
	"checks.approved":         EventClassRequired,
	"checks.revoked":          EventClassRequired,
	"checks.binding_approved": EventClassRequired,
	"check.accepted":          EventClassRequired,
	"workflow.approved":       EventClassRequired,

	// Subagents and cognition.
	"subagent.spawned":             EventClassRequired,
	"subagent.stopped":             EventClassRequired,
	"subagent.event":               EventClassHint,
	"job.lease_expiring":           EventClassHint,
	"cognition.finalized":          EventClassOptional,
	"cognition.maintained":         EventClassOptional,
	"cognition.inheritance.failed": EventClassOptional,
	"skills.loaded":                EventClassOptional,
	"skills.error":                 EventClassOptional,

	// Live-only output streams: they have no durable cursor by definition.
	"dap.output":     EventClassHint,
	"debug.module":   EventClassHint,
	"shell.output":   EventClassHint,
	"eval.output":    EventClassHint,
	"hub.events.gap": EventClassHint,
}

// KnownEventClass returns the safety class of one public event type and whether this package defines it.
func KnownEventClass(eventType string) (string, bool) {
	class, ok := publicEventClasses[eventType]
	return class, ok
}

// EventClassOf returns the safety class of eventType; a type this package does not define is required,
// because a client cannot prove that ignoring it is safe.
func EventClassOf(eventType string) string {
	if class, ok := publicEventClasses[eventType]; ok {
		return class
	}
	return EventClassRequired
}

// EventClasses returns a copy of the class catalog, for the handshake's event metadata.
func EventClasses() map[string]string {
	out := make(map[string]string, len(publicEventClasses))
	for k, v := range publicEventClasses {
		out[k] = v
	}
	return out
}

// EventsHistoryRequest reads durable history of Scope.SessionID after After. Type filters by event type;
// a cursor of another filter, event schema or store instance is refused with CURSOR_EXPIRED and its
// reset reason, never resumed as if it were this one. A cursor ahead of the session's committed history
// is INVALID_ARGUMENT.
type EventsHistoryRequest struct {
	Scope Scope  `json:"scope"`
	After string `json:"after,omitempty"`
	Type  string `json:"type,omitempty"`
	Limit int    `json:"limit,omitempty"`
}

// EventsHistoryPage is one page of durable history. CursorSchema, Filter and Instance name the binding
// NextCursor belongs to, so a client can tell before sending whether its pointer is still usable. A
// filtered page's NextCursor never moves past an event the filter left out.
type EventsHistoryPage struct {
	Events        []EventEnvelope `json:"events"`
	NextCursor    string          `json:"nextCursor,omitempty"`
	PrunedThrough string          `json:"prunedThrough,omitempty"`
	HighWatermark string          `json:"highWatermark,omitempty"`
	HasMore       bool            `json:"hasMore"`
	CursorSchema  int             `json:"cursorSchema"`
	Filter        string          `json:"filter,omitempty"`
	Instance      string          `json:"instance,omitempty"`
}

// CursorResetDetails is the CURSOR_EXPIRED detail of the 1.1 surface: why the pointer cannot be resumed
// and what it was bound to.
type CursorResetDetails struct {
	Reason        string `json:"reason"`
	Filter        string `json:"filter,omitempty"`
	Instance      string `json:"instance,omitempty"`
	PrunedThrough string `json:"prunedThrough,omitempty"`
}

// SubscribeEventsScopedRequest opens a live stream of Scope.SessionID. The first item is always
// StreamOpen, naming the instance, cursor schema and filter the stream's cursors belong to; items are
// notifications, so the client queries history from its applied cursor and deduplicates by event ID.
// Type filters the stream; Buffer bounds the server-side queue (0: default, clamped to 4096).
type SubscribeEventsScopedRequest struct {
	Scope  Scope  `json:"scope"`
	Type   string `json:"type,omitempty"`
	Buffer int    `json:"buffer,omitempty"`
}

// Stream item kinds of the 1.1 scoped stream. StreamOpen is sent once, before any event.
const StreamOpen = "open"

// ScopedStreamItem is one item of a scoped event stream. Open is present on the first item only.
type ScopedStreamItem struct {
	Kind  string            `json:"kind"`
	Open  *ScopedStreamOpen `json:"open,omitempty"`
	Event *EventEnvelope    `json:"event,omitempty"`
	Gap   *StreamGapInfo    `json:"gap,omitempty"`
}

// ScopedStreamOpen binds the stream's cursors: an event of another instance, schema or filter is not
// this stream's, and a client that sees a binding it cannot use stops applying the stream.
type ScopedStreamOpen struct {
	SessionID    string `json:"sessionId"`
	Instance     string `json:"instance"`
	CursorSchema int    `json:"cursorSchema"`
	Filter       string `json:"filter,omitempty"`
}

// EventDetailRequest reads the bounded detail of one durable event of Scope.SessionID.
type EventDetailRequest struct {
	Scope   Scope  `json:"scope"`
	EventID string `json:"eventId"`
}

// Event detail content statuses.
const (
	// DetailMetadataOnly: the event has no tool content to resolve; its data is the whole detail.
	DetailMetadataOnly = "metadata_only"
	// DetailBoundedTranscript: the arguments and/or the result come from the run's authorized transcript
	// rows, bounded by MaxEventDetailBytes.
	DetailBoundedTranscript = "bounded_transcript"
	// DetailWithheld: the rows were withheld (revocation or privacy); no content is returned.
	DetailWithheld = "withheld"
	// DetailUnavailable: Core reported a status this client does not know, or the content was too large.
	DetailUnavailable = "unavailable"
)

// EventDetailView is the bounded detail of one event. Arguments and Result are sanitized transcript
// content, not provider payloads; a value over MaxEventDetailBytes is omitted with its size.
type EventDetailView struct {
	Event          EventEnvelope   `json:"event"`
	ContentStatus  string          `json:"contentStatus"`
	Arguments      json.RawMessage `json:"arguments,omitempty"`
	Result         json.RawMessage `json:"result,omitempty"`
	ArgumentsBytes int             `json:"argumentsBytes,omitempty"`
	ResultBytes    int             `json:"resultBytes,omitempty"`
	ContentOmitted bool            `json:"contentOmitted,omitempty"`
}

// v11EventCatalog is the additive 1.1 event catalog. It is merged into the server's catalog; the 1.0
// inventory and its schema bytes are not rewritten by it.
var v11EventCatalog = []Method{
	{MethodEventsHistory, KindQuery, CapEventsHistory, "EventsHistoryRequest", "EventsHistoryPage", true, "1.1"},
	{MethodSubscribeEventsScoped, KindStream, CapEventsSubscribeScoped, "SubscribeEventsScopedRequest", "ScopedStreamItem", true, "1.1"},
	{MethodEventsDetail, KindQuery, CapEventsDetail, "EventDetailRequest", "EventDetailView", true, "1.1"},
}

// V11EventCatalog returns a copy of the additive 1.1 event methods, in a stable order.
func V11EventCatalog() []Method {
	out := make([]Method, len(v11EventCatalog))
	copy(out, v11EventCatalog)
	return out
}

// LookupV11EventMethod finds an additive 1.1 event method.
func LookupV11EventMethod(name string) (Method, bool) {
	for _, m := range v11EventCatalog {
		if m.Name == name {
			return m, true
		}
	}
	return Method{}, false
}

// V11EventCapabilities lists the capabilities the 1.1 event surface implements, sorted.
func V11EventCapabilities() []string {
	return []string{CapEventsDetail, CapEventsHistory, CapEventsSubscribeScoped}
}
