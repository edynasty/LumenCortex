package host

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

// Event cursors are opaque to clients: "c1." + base64url(workspaceID "|" sessionID "|" cursor). The
// binding is checked on every use, so a cursor of another workspace or session is refused instead of
// silently reading a different history (HP-G07).
func (h *Embedded) encodeCursor(sessionID string, cursor uint64) string {
	if cursor == 0 {
		return ""
	}
	return "c1." + base64.RawURLEncoding.EncodeToString([]byte(h.workspaceID+"|"+sessionID+"|"+strconv.FormatUint(cursor, 10)))
}

func (h *Embedded) decodeCursor(sessionID, tok string) (uint64, error) {
	if tok == "" {
		return 0, nil
	}
	body, ok := strings.CutPrefix(tok, "c1.")
	raw, err := base64.RawURLEncoding.DecodeString(body)
	parts := strings.Split(string(raw), "|")
	if !ok || err != nil || len(parts) != 3 {
		return 0, hostapi.NewError(hostapi.CodeInvalidArgument, "after is not a cursor of this server")
	}
	n, err := strconv.ParseUint(parts[2], 10, 64)
	if err != nil || n == 0 {
		return 0, hostapi.NewError(hostapi.CodeInvalidArgument, "after is not a cursor of this server")
	}
	if parts[0] != h.workspaceID || parts[1] != sessionID {
		return 0, hostapi.NewError(hostapi.CodeCursorScopeMismatch, "")
	}
	return n, nil
}

// envelope converts a Core event, bounding its data. Live events never carry a cursor.
func (h *Embedded) envelope(e runtime.Event) hostapi.EventEnvelope {
	v := hostapi.EventEnvelope{
		ID: e.ID, Type: e.Type, SchemaVersion: e.SchemaVersion, Reliability: e.Reliability, SessionID: e.SessionID,
		RunID: e.RunID, WorkerID: e.WorkerID, TaskID: e.TaskID, Phase: e.Phase, At: e.At,
	}
	if v.Reliability == "" {
		v.Reliability = hostapi.ReliabilityLive
	}
	if e.Cursor > 0 && v.Reliability == hostapi.ReliabilityDurable {
		v.Cursor = h.encodeCursor(e.SessionID, e.Cursor)
	}
	if len(e.Data) > hostapi.MaxEventDataBytes {
		v.DataBytes, v.DataOmitted = len(e.Data), true
	} else {
		v.Data = e.Data
	}
	return v
}

func handleQueryEvents(ctx context.Context, h *Embedded, raw json.RawMessage) (any, error) {
	var req hostapi.QueryEventsRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, true); err != nil {
		return nil, err
	}
	sessionID := req.Scope.SessionID
	after, err := h.decodeCursor(sessionID, req.After)
	if err != nil {
		return nil, err
	}
	if len(req.Type) > 128 {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "type is longer than 128 bytes")
	}
	page, err := h.engine.QueryRuntimeEvents(ctx, runtime.RuntimeEventQuery{
		SessionID: sessionID, Type: req.Type, After: after, Limit: hostapi.ClampLimit(req.Limit, 200),
	})
	if errors.Is(err, runtime.ErrEventCursorExpired) {
		return nil, hostapi.NewError(hostapi.CodeCursorExpired, "").
			WithDetails(hostapi.CursorExpiredDetails{PrunedThrough: h.encodeCursor(sessionID, page.PrunedThrough)})
	}
	if err != nil {
		return nil, err
	}
	out := hostapi.EventPage{
		Events: make([]hostapi.EventEnvelope, 0, len(page.Events)), HasMore: page.HasMore,
		NextCursor: h.encodeCursor(sessionID, page.Cursor), PrunedThrough: h.encodeCursor(sessionID, page.PrunedThrough),
		HighWatermark: h.encodeCursor(sessionID, page.HighWatermark),
	}
	total := 0
	for _, e := range page.Events {
		v := h.envelope(e)
		size := len(v.Data) + 256
		if total+size > hostapi.MaxPageBytes && len(out.Events) > 0 {
			// Resume at the last kept event: the dropped ones are read by the next query.
			out.HasMore = true
			out.NextCursor = out.Events[len(out.Events)-1].Cursor
			break
		}
		total += size
		out.Events = append(out.Events, v)
	}
	return out, nil
}

// Stream implements hostapi.Transport. The only v1 stream is events.subscribe.
func (h *Embedded) Stream(ctx context.Context, method string, request json.RawMessage) (hostapi.Stream, error) {
	m, err := h.admit(ctx, method, hostapi.KindStream)
	if err != nil {
		return nil, err
	}
	var req hostapi.SubscribeEventsRequest
	if err := decode(request, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, true); err != nil {
		return nil, err
	}
	buffer := req.Buffer
	if buffer <= 0 {
		buffer = 256
	}
	buffer = min(buffer, 4096)
	// The subscription lives until the client closes it, its context ends or the server closes.
	subCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(h.ctx, cancel)
	events, unsubscribe, err := h.engine.SubscribeRuntimeEvents(subCtx, req.Scope.SessionID, buffer)
	if err != nil {
		stop()
		cancel()
		return nil, h.mapError(err)
	}
	return &eventStream{h: h, capability: m.Capability, sessionID: req.Scope.SessionID, ctx: subCtx, events: events,
		release: func() { stop(); cancel(); unsubscribe() }}, nil
}

type eventStream struct {
	h          *Embedded
	capability string
	sessionID  string
	ctx        context.Context
	events     <-chan runtime.Event
	once       sync.Once
	release    func()
}

func (s *eventStream) Recv(ctx context.Context) (json.RawMessage, error) {
	select {
	case <-ctx.Done():
		return nil, hostapi.NewError(hostapi.CodeCancelled, "")
	case e, ok := <-s.events:
		if !ok {
			s.Close()
			if s.h.closed.Load() {
				return nil, hostapi.NewError(hostapi.CodeServerDraining, "")
			}
			if s.ctx.Err() != nil && ctx.Err() == nil {
				return nil, hostapi.NewError(hostapi.CodeCancelled, "")
			}
			// Core ended the subscription: the session became unreadable (deleted, fenced) or Core closed.
			return nil, hostapi.NewError(hostapi.CodeUnavailable, "the stream ended; re-read state and history")
		}
		if !s.h.permitted(s.capability) {
			s.Close()
			return nil, hostapi.NewError(hostapi.CodePermissionDenied, "capability "+s.capability+" was revoked")
		}
		item := hostapi.StreamItem{Kind: hostapi.StreamEvent}
		if e.Type == "hub.events.gap" {
			item = hostapi.StreamItem{Kind: hostapi.StreamGap, Gap: s.gap(e.Data)}
		} else {
			v := s.h.envelope(e)
			item.Event = &v
		}
		raw, err := json.Marshal(item)
		if err != nil {
			return nil, s.h.mapError(err)
		}
		return raw, nil
	}
}

func (s *eventStream) gap(data json.RawMessage) *hostapi.StreamGapInfo {
	var g struct {
		From uint64 `json:"from"`
		To   uint64 `json:"to"`
		Lost int    `json:"lost"`
	}
	_ = json.Unmarshal(data, &g)
	return &hostapi.StreamGapInfo{FromCursor: s.h.encodeCursor(s.sessionID, g.From), ToCursor: s.h.encodeCursor(s.sessionID, g.To), Lost: g.Lost}
}

func (s *eventStream) Close() error {
	s.once.Do(s.release)
	return nil
}
