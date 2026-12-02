package host_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/protocol"
)

// cursorColumn returns one field of an opaque c1 cursor: workspace, session, instance, filter, schema,
// position.
func cursorColumn(t *testing.T, cursor string, column int) string {
	t.Helper()
	body, ok := strings.CutPrefix(cursor, "c1.")
	if !ok {
		t.Fatalf("%q is not a cursor", cursor)
	}
	raw, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		t.Fatalf("cursor %q is not base64url: %v", cursor, err)
	}
	parts := strings.Split(string(raw), "|")
	if len(parts) != 6 {
		t.Fatalf("cursor %q has %d binding parts", cursor, len(parts))
	}
	return parts[column]
}

// multiToolAnswer keeps a run alive for turns tool calls, so durable events of several types interleave
// before the terminal ones.
func multiToolAnswer(turns int) *scripted {
	return &scripted{fn: func(_ context.Context, call int64, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if call <= int64(turns) {
			return protocol.ProviderResponse{
				Message: protocol.Message{ToolCalls: []protocol.ToolCall{{
					ID: fmt.Sprintf("call-%d", call), Name: "read_file",
					Arguments: json.RawMessage(`{"path":"README.md"}`),
				}}},
				FinishReason: "tool_calls",
			}, nil
		}
		return protocol.ProviderResponse{Message: protocol.Message{Content: "done"}, FinishReason: "stop"}, nil
	}}
}

// HP1C-SOL-F03: a scoped stream with an exact-Type filter delivers only that type out of an interleaved
// run, and every item cursor stays in the same v1.1 binding events.history uses, so the history can
// resume from a genuine stream item without a schema or filter reset.
func TestScopedStreamFilterDeliversOnlyMatchingTypeAndResumesHistory(t *testing.T) {
	h := newHarness(t, multiToolAnswer(3), harnessOptions{})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	s := h.session("scoped filter")
	sub, err := h.client.SubscribeEventsScoped(ctx, hostapi.SubscribeEventsScopedRequest{
		Scope: h.client.Session(s.SessionID), Type: "run.stopped", Buffer: 64,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	open, err := sub.Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if open.CursorSchema != hostapi.CursorSchemaV11 || open.Filter == "" || open.SessionID != s.SessionID {
		t.Fatalf("scoped binding: %+v", open)
	}
	h.settle(must[hostapi.CommandReceipt](t)(h.start(s.SessionID, "cmd-filter")))
	var stopped *hostapi.EventEnvelope
	for stopped == nil {
		item, err := sub.Next(ctx)
		if err != nil {
			t.Fatalf("stream ended before the filtered type arrived: %v", err)
		}
		switch item.Kind {
		case hostapi.StreamGap:
			t.Fatalf("a single matching type overflowed a 64-item buffer: %+v", item.Gap)
		case hostapi.StreamEvent:
			if item.Event == nil || item.Event.Type != "run.stopped" {
				t.Fatalf("scoped filter delivered %+v", item.Event)
			}
			stopped = item.Event
		}
	}
	if stopped.Cursor == "" || stopped.Reliability != hostapi.ReliabilityDurable {
		t.Fatalf("run.stopped without its durable cursor: %+v", stopped)
	}
	if got := cursorColumn(t, stopped.Cursor, 3); got != open.Filter {
		t.Fatalf("stream item filter %q, open binding %q", got, open.Filter)
	}
	if got := cursorColumn(t, stopped.Cursor, 4); got != strconv.Itoa(hostapi.CursorSchemaV11) {
		t.Fatalf("stream item cursor schema %q, want %d", got, hostapi.CursorSchemaV11)
	}
	page := must[hostapi.EventsHistoryPage](t)(h.client.EventsHistory(ctx, hostapi.EventsHistoryRequest{
		Scope: h.client.Session(s.SessionID), Type: "run.stopped", After: stopped.Cursor,
	}))
	if page.CursorSchema != open.CursorSchema || page.Filter != open.Filter || page.Instance != open.Instance {
		t.Fatalf("history binding does not match the stream: page=%+v open=%+v", page, open)
	}
	for _, ev := range page.Events {
		if ev.Type != "run.stopped" {
			t.Fatalf("history under run.stopped returned %q", ev.Type)
		}
	}
	// The stream item is the same durable row in the same store: the beginning of the filtered history
	// contains it, with the same identity and cursor.
	all := must[hostapi.EventsHistoryPage](t)(h.client.EventsHistory(ctx, hostapi.EventsHistoryRequest{
		Scope: h.client.Session(s.SessionID), Type: "run.stopped",
	}))
	var sameRow *hostapi.EventEnvelope
	for i := range all.Events {
		if all.Events[i].ID == stopped.ID {
			sameRow = &all.Events[i]
		}
	}
	if sameRow == nil || sameRow.Cursor != stopped.Cursor {
		t.Fatalf("stream item is not the filtered history row: stream=%+v history=%+v", stopped, all.Events)
	}
	if _, err := h.client.EventsHistory(ctx, hostapi.EventsHistoryRequest{
		Scope: h.client.Session(s.SessionID), Type: "run.started", After: stopped.Cursor,
	}); resetReason(t, err) != hostapi.CursorResetFilterChanged {
		t.Fatalf("a broader filter resumed a stream cursor: %v", err)
	}
}

// HP1C-SOL-F03: the 1.0 stream keeps its schema-1, unfiltered cursor values. events.query continues
// from them; the 1.1 history refuses them explicitly instead of silently reading another cursor space.
func TestLegacyStreamCursorValuesStaySchemaOne(t *testing.T) {
	h := newHarness(t, answer("legacy cursor"), harnessOptions{})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	s := h.session("legacy cursor stream")
	sub, err := h.client.SubscribeEvents(ctx, hostapi.SubscribeEventsRequest{
		Scope: h.client.Session(s.SessionID), Buffer: 64,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	h.settle(must[hostapi.CommandReceipt](t)(h.start(s.SessionID, "cmd-legacy-stream")))
	var durable *hostapi.EventEnvelope
	for durable == nil {
		item, err := sub.Next(ctx)
		if err != nil {
			t.Fatalf("legacy stream ended early: %v", err)
		}
		if item.Event != nil && item.Event.Reliability == hostapi.ReliabilityDurable && item.Event.Cursor != "" {
			durable = item.Event
		}
	}
	if got := cursorColumn(t, durable.Cursor, 4); got != strconv.Itoa(hostapi.SupportedEventSchema) {
		t.Fatalf("legacy stream cursor schema %q, want %d", got, hostapi.SupportedEventSchema)
	}
	if got := cursorColumn(t, durable.Cursor, 3); got != "" {
		t.Fatalf("legacy stream cursor names a filter %q", got)
	}
	if _, err := h.client.QueryEvents(ctx, hostapi.QueryEventsRequest{
		Scope: h.client.Session(s.SessionID), After: durable.Cursor,
	}); err != nil {
		t.Fatalf("legacy query refused its own stream cursor: %v", err)
	}
	if _, err := h.client.EventsHistory(ctx, hostapi.EventsHistoryRequest{
		Scope: h.client.Session(s.SessionID), After: durable.Cursor,
	}); resetReason(t, err) != hostapi.CursorResetSchemaChanged {
		t.Fatalf("v1.1 history accepted a v1.0 stream cursor: %v", err)
	}
}

// HP1C-SOL-F03: a real loss of matching durable deliveries is reported as a gap whose cursors are in
// the stream's own v1.1 binding, and events.history with the same filter resumes from them.
func TestScopedStreamGapResumesTheFilteredHistory(t *testing.T) {
	h := newHarness(t, multiToolAnswer(8), harnessOptions{})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s := h.session("filtered gap")
	sub, err := h.client.SubscribeEventsScoped(ctx, hostapi.SubscribeEventsScopedRequest{
		Scope: h.client.Session(s.SessionID), Type: "llm.complete", Buffer: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	open, err := sub.Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	h.settle(must[hostapi.CommandReceipt](t)(h.start(s.SessionID, "cmd-gap")))

	var gap *hostapi.StreamGapInfo
	var afterGap *hostapi.EventEnvelope
	for afterGap == nil {
		item, err := sub.Next(ctx)
		if err != nil {
			t.Fatalf("stream ended before a gap and a following item: %v", err)
		}
		switch item.Kind {
		case hostapi.StreamGap:
			if item.Gap == nil || item.Gap.FromCursor == "" || item.Gap.ToCursor == "" || item.Gap.Lost == 0 {
				t.Fatalf("gap does not name the lost durable range: %+v", item.Gap)
			}
			if got := cursorColumn(t, item.Gap.ToCursor, 3); got != open.Filter {
				t.Fatalf("gap filter %q, open binding %q", got, open.Filter)
			}
			if got := cursorColumn(t, item.Gap.ToCursor, 4); got != strconv.Itoa(hostapi.CursorSchemaV11) {
				t.Fatalf("gap cursor schema %q", got)
			}
			gap = item.Gap
		case hostapi.StreamEvent:
			if item.Event == nil || item.Event.Type != "llm.complete" {
				t.Fatalf("stream delivered %+v", item.Event)
			}
			if gap != nil {
				afterGap = item.Event
			}
		}
	}
	page := must[hostapi.EventsHistoryPage](t)(h.client.EventsHistory(ctx, hostapi.EventsHistoryRequest{
		Scope: h.client.Session(s.SessionID), Type: "llm.complete", After: gap.ToCursor,
	}))
	if page.CursorSchema != open.CursorSchema || page.Filter != open.Filter || page.Instance != open.Instance {
		t.Fatalf("history binding does not match the gap: page=%+v open=%+v", page, open)
	}
	for _, ev := range page.Events {
		if ev.Type != "llm.complete" {
			t.Fatalf("history under llm.complete returned %q", ev.Type)
		}
	}
	if _, err := h.client.EventsHistory(ctx, hostapi.EventsHistoryRequest{
		Scope: h.client.Session(s.SessionID), Type: "llm.complete", After: afterGap.Cursor,
	}); err != nil {
		t.Fatalf("history could not resume from the stream item after the gap: %v", err)
	}
}

// HP1C-SOL-F03: a quiet scoped stream with no matching events still ends promptly when its captured
// generation is replaced, the caller cancels, or the server closes.
func TestScopedStreamEndsWithoutMatchingEvents(t *testing.T) {
	t.Run("grant replacement", func(t *testing.T) {
		h := newHarness(t, answer("unused"), harnessOptions{})
		ctx := context.Background()
		s := h.session("quiet grant")
		sub, err := h.client.SubscribeEventsScoped(ctx, hostapi.SubscribeEventsScopedRequest{
			Scope: h.client.Session(s.SessionID), Type: "session.never.happens", Buffer: 1,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer sub.Close()
		if _, err := sub.Open(ctx); err != nil {
			t.Fatal(err)
		}
		h.server.SetGrants([]string{hostapi.CapSessionsRead})
		rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if _, err := sub.Next(rctx); codeOf(t, err) != hostapi.CodePermissionDenied {
			t.Fatalf("a replaced generation left a quiet stream open: %v", err)
		}
	})

	t.Run("cancel", func(t *testing.T) {
		h := newHarness(t, answer("unused"), harnessOptions{})
		ctx := context.Background()
		s := h.session("quiet cancel")
		sub, err := h.client.SubscribeEventsScoped(ctx, hostapi.SubscribeEventsScopedRequest{
			Scope: h.client.Session(s.SessionID), Type: "session.never.happens", Buffer: 1,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer sub.Close()
		if _, err := sub.Open(ctx); err != nil {
			t.Fatal(err)
		}
		rctx, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := sub.Next(rctx); codeOf(t, err) != hostapi.CodeCancelled {
			t.Fatalf("a canceled Recv on a quiet stream: %v", err)
		}
	})

	t.Run("close", func(t *testing.T) {
		h := newHarness(t, answer("unused"), harnessOptions{})
		ctx := context.Background()
		s := h.session("quiet close")
		sub, err := h.client.SubscribeEventsScoped(ctx, hostapi.SubscribeEventsScopedRequest{
			Scope: h.client.Session(s.SessionID), Type: "session.never.happens", Buffer: 1,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer sub.Close()
		if _, err := sub.Open(ctx); err != nil {
			t.Fatal(err)
		}
		h.server.Close()
		rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		_, err = sub.Next(rctx)
		if c := codeOf(t, err); c != hostapi.CodeServerDraining && c != hostapi.CodeCancelled {
			t.Fatalf("a closed server left a quiet stream open: %v", err)
		}
	})
}
