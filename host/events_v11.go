package host

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

// handleEventsHistory is events.history: the same Core store and bus as events.query, with a cursor
// bound to the workspace, session, filter, cursor schema and store instance (HP1-F07). A pointer of
// another filter, schema, instance or a position ahead of committed history is CURSOR_EXPIRED, so a
// broader or narrower query can never silently continue from something this filter left out.
func handleEventsHistory(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.EventsHistoryRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, true); err != nil {
		return nil, err
	}
	if len(req.Type) > 128 {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "type is longer than 128 bytes")
	}
	sessionID := req.Scope.SessionID
	b := h.cursorBinding(req.Type, hostapi.CursorSchemaV11)
	after, err := h.decodeCursor(sessionID, b, req.After)
	if err != nil {
		return nil, err
	}
	page, err := h.queryEventPage(ctx, runtime.RuntimeEventQuery{
		SessionID: sessionID, Type: req.Type, After: after, Limit: hostapi.ClampLimit(req.Limit, 200),
	})
	if errors.Is(err, runtime.ErrEventCursorExpired) {
		return nil, hostapi.NewError(hostapi.CodeCursorExpired, "").WithDetails(hostapi.CursorResetDetails{
			Reason: hostapi.CursorResetRetention, Filter: b.filter, Instance: b.instance,
			PrunedThrough: h.encodeCursor(b, sessionID, page.PrunedThrough),
		})
	}
	if err != nil {
		return nil, err
	}
	if after > page.HighWatermark {
		return nil, hostapi.NewError(hostapi.CodeCursorExpired, "").WithDetails(hostapi.CursorResetDetails{
			Reason: hostapi.CursorResetAhead, Filter: b.filter, Instance: b.instance,
			PrunedThrough: h.encodeCursor(b, sessionID, page.PrunedThrough),
		})
	}
	out := hostapi.EventsHistoryPage{
		Events: make([]hostapi.EventEnvelope, 0, len(page.Events)), HasMore: page.HasMore,
		CursorSchema: hostapi.CursorSchemaV11, Filter: b.filter, Instance: b.instance,
		NextCursor:    h.encodeCursor(b, sessionID, page.Cursor),
		PrunedThrough: h.encodeCursor(b, sessionID, page.PrunedThrough),
		HighWatermark: h.encodeCursor(b, sessionID, page.HighWatermark),
	}
	total := 0
	for _, e := range page.Events {
		v := h.envelope(e, b)
		size := len(v.Data) + 256
		if total+size > hostapi.MaxPageBytes && len(out.Events) > 0 {
			// Resume at the last kept event: the next query reads the dropped ones, and a filtered
			// cursor never jumps over them.
			out.HasMore = true
			out.NextCursor = out.Events[len(out.Events)-1].Cursor
			break
		}
		total += size
		out.Events = append(out.Events, v)
	}
	return out, nil
}

// handleEventsDetail is events.detail: a bounded, sanitized projection of already authorized transcript
// rows for one event, resolved through Core's existing fence and withheld rules (HP1-F06). It never
// copies the transcript, never returns provider payloads and never grants anything.
func handleEventsDetail(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.EventDetailRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, true); err != nil {
		return nil, err
	}
	if req.EventID == "" || len(req.EventID) > 128 {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "eventId must be 1-128 bytes")
	}
	details, err := h.engine.GetRuntimeEventDetails(ctx, req.Scope.SessionID, req.EventID)
	if err != nil {
		return nil, err
	}
	if omitEvent(h.cc.HostAPIMinor, details.Event.Type) {
		return nil, hostapi.NewError(hostapi.CodeNotFound, "")
	}
	b := h.cursorBinding("", hostapi.CursorSchemaV11)
	out := hostapi.EventDetailView{Event: h.envelope(details.Event, b)}
	out.Arguments, out.ArgumentsBytes, out.ContentOmitted = boundedDetail(details.Arguments)
	result, resultBytes, resultOmitted := boundedDetail(details.Result)
	out.Result, out.ResultBytes = result, resultBytes
	out.ContentOmitted = out.ContentOmitted || resultOmitted
	out.ContentStatus = detailStatus(details.ContentStatus)
	if out.ContentStatus == hostapi.DetailWithheld {
		out.Arguments, out.Result, out.ArgumentsBytes, out.ResultBytes = nil, nil, 0, 0
	}
	return out, nil
}

// boundedDetail keeps a detail value within MaxEventDetailBytes and reports its size either way.
func boundedDetail(raw json.RawMessage) (json.RawMessage, int, bool) {
	if len(raw) == 0 {
		return nil, 0, false
	}
	if len(raw) > hostapi.MaxEventDetailBytes {
		return nil, len(raw), true
	}
	return raw, len(raw), false
}

// detailStatus maps Core's content status to the public one; an unknown status is unavailable, never a
// claim that the content is complete.
func detailStatus(status string) string {
	switch status {
	case hostapi.DetailMetadataOnly, hostapi.DetailBoundedTranscript, hostapi.DetailWithheld:
		return status
	default:
		return hostapi.DetailUnavailable
	}
}
