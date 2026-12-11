package hostapi

import (
	"encoding/json"
	"time"
)

// Event reliability classes (HP-10). Durable events are committed history with a cursor: a client can
// resume after the last cursor it applied. Live events are best-effort progress without a cursor; their
// loss is repaired by re-reading authoritative state, never by replay.
const (
	ReliabilityDurable = "durable"
	ReliabilityLive    = "live"
)

// SupportedEventSchema is the newest event envelope schema this package knows. An event with a newer
// SchemaVersion is a required unknown: the client stops applying the scope and rebuilds it.
const SupportedEventSchema = 1

// EventEnvelope is one runtime event. Cursor is an opaque token present on durable events only; it is
// bound to the workspace and session it came from and is refused elsewhere. Data larger than
// MaxEventDataBytes is omitted with its size. An event is a notification: never permission, approval
// or verification authority.
type EventEnvelope struct {
	Cursor        string          `json:"cursor,omitempty"`
	ID            string          `json:"id"`
	Type          string          `json:"type"`
	SchemaVersion int             `json:"schemaVersion"`
	Reliability   string          `json:"reliability"`
	SessionID     string          `json:"sessionId,omitempty"`
	RunID         string          `json:"runId,omitempty"`
	WorkerID      string          `json:"workerId,omitempty"`
	TaskID        string          `json:"taskId,omitempty"`
	Phase         string          `json:"phase,omitempty"`
	At            time.Time       `json:"at"`
	Data          json.RawMessage `json:"data,omitempty"`
	DataBytes     int             `json:"dataBytes,omitempty"`
	DataOmitted   bool            `json:"dataOmitted,omitempty"`
	// ResourceRevision (Host API 1.4) is an opaque equality token for durable events; never ordered.
	ResourceRevision string `json:"resourceRevision,omitempty"`
}

// QueryEventsRequest reads durable history of Scope.SessionID after After (empty: from the start).
// Type filters by event type. A cursor older than retained history is CURSOR_EXPIRED with
// details {"prunedThrough": <cursor>}; the client rebuilds its view instead of assuming completeness.
type QueryEventsRequest struct {
	Scope Scope  `json:"scope"`
	After string `json:"after,omitempty"`
	Type  string `json:"type,omitempty"`
	Limit int    `json:"limit,omitempty"`
}

// EventPage is one page of durable history. NextCursor is where the next query resumes; it advances
// past filtered-out events too. HighWatermark is the newest committed cursor of the session.
type EventPage struct {
	Events        []EventEnvelope `json:"events"`
	NextCursor    string          `json:"nextCursor,omitempty"`
	PrunedThrough string          `json:"prunedThrough,omitempty"`
	HighWatermark string          `json:"highWatermark,omitempty"`
	HasMore       bool            `json:"hasMore"`
}

// CursorExpiredDetails are the details of CURSOR_EXPIRED.
type CursorExpiredDetails struct {
	PrunedThrough string `json:"prunedThrough"`
}

// SubscribeEventsRequest opens a live stream of Scope.SessionID. Subscribe first, then query history
// from the last applied cursor, and deduplicate by event ID / cursor: the stream is never assumed to
// be complete. Buffer bounds the server-side queue (0: default, clamped to 4096).
type SubscribeEventsRequest struct {
	Scope  Scope `json:"scope"`
	Buffer int   `json:"buffer,omitempty"`
}

// Stream item kinds.
const (
	StreamEvent = "event"
	StreamGap   = "gap"
)

// StreamItem is one item of an event stream. A gap reports that the server dropped deliveries for a
// slow reader: the durable cursors (FromCursor, ToCursor] must be re-read with events.query.
type StreamItem struct {
	Kind  string         `json:"kind"`
	Event *EventEnvelope `json:"event,omitempty"`
	Gap   *StreamGapInfo `json:"gap,omitempty"`
}

// StreamGapInfo is a reported loss.
type StreamGapInfo struct {
	FromCursor string `json:"fromCursor,omitempty"`
	ToCursor   string `json:"toCursor,omitempty"`
	Lost       int    `json:"lost"`
}
