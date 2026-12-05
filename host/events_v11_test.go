package host_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
)

// tamperPosition rewrites the position of an opaque cursor, keeping its binding (HP1-F07: a cursor is
// not authentication; a position the store never committed is still refused).
func tamperPosition(t *testing.T, cursor string, delta uint64) string {
	t.Helper()
	body, ok := strings.CutPrefix(cursor, "c1.")
	if !ok {
		t.Fatalf("%q is not a cursor", cursor)
	}
	raw, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(string(raw), "|")
	if len(parts) != 6 {
		t.Fatalf("cursor has %d binding parts: %v", len(parts), parts)
	}
	n, err := strconv.ParseUint(parts[5], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	parts[5] = strconv.FormatUint(n+delta, 10)
	return "c1." + base64.RawURLEncoding.EncodeToString([]byte(strings.Join(parts, "|")))
}

func resetReason(t *testing.T, err error) string {
	t.Helper()
	var e *hostapi.Error
	if !asError(err, &e) || e.Code != hostapi.CodeCursorExpired {
		t.Fatalf("want CURSOR_EXPIRED, got %v", err)
	}
	var d hostapi.CursorResetDetails
	if err := json.Unmarshal(e.Details, &d); err != nil {
		t.Fatalf("CURSOR_EXPIRED details: %v", err)
	}
	return d.Reason
}

func asError(err error, target **hostapi.Error) bool {
	e, ok := hostapi.AsError(err)
	if ok {
		*target = e
	}
	return ok
}

// HP1-F07: a cursor is bound to the filter it was issued for. Resuming a broader or narrower query
// from a filtered pointer is an explicit reset, never a silent skip of the events the filter left out.
func TestScopedHistoryCursorIsFilterBound(t *testing.T) {
	h := newHarness(t, answer("history"), harnessOptions{})
	ctx := context.Background()
	s := h.session("cursor binding")
	h.settle(must[hostapi.CommandReceipt](t)(h.start(s.SessionID, "cmd-bind")))

	filtered := must[hostapi.EventsHistoryPage](t)(h.client.EventsHistory(ctx, hostapi.EventsHistoryRequest{
		Scope: h.client.Session(s.SessionID), Type: "run.started",
	}))
	if filtered.CursorSchema != hostapi.CursorSchemaV11 || filtered.Instance == "" || filtered.Filter == "" {
		t.Fatalf("filtered page binding: %+v", filtered)
	}
	if len(filtered.Events) == 0 || filtered.Events[0].Type != "run.started" {
		t.Fatalf("filtered page events: %+v", filtered.Events)
	}
	// The same filter resumes.
	if _, err := h.client.EventsHistory(ctx, hostapi.EventsHistoryRequest{Scope: h.client.Session(s.SessionID), Type: "run.started", After: filtered.NextCursor}); err != nil {
		t.Fatalf("resuming the same filter: %v", err)
	}
	// A broader query must not continue from a filtered pointer.
	if _, err := h.client.EventsHistory(ctx, hostapi.EventsHistoryRequest{Scope: h.client.Session(s.SessionID), After: filtered.NextCursor}); resetReason(t, err) != hostapi.CursorResetFilterChanged {
		t.Fatalf("broadening from a filtered cursor: %v", err)
	}
	// A position beyond committed history is refused, not treated as complete.
	if _, err := h.client.EventsHistory(ctx, hostapi.EventsHistoryRequest{Scope: h.client.Session(s.SessionID), Type: "run.started", After: tamperPosition(t, filtered.NextCursor, 1<<20)}); resetReason(t, err) != hostapi.CursorResetAhead {
		t.Fatalf("ahead cursor: %v", err)
	}
}

// HP1-F07: a cursor of another server instance (a replaced store at the same scope identity) is a reset.
func TestScopedHistoryCursorIsInstanceBound(t *testing.T) {
	h := newHarness(t, answer("instance"), harnessOptions{})
	ctx := context.Background()
	s := h.session("instance binding")
	h.settle(must[hostapi.CommandReceipt](t)(h.start(s.SessionID, "cmd-inst")))
	page := must[hostapi.EventsHistoryPage](t)(h.client.EventsHistory(ctx, hostapi.EventsHistoryRequest{Scope: h.client.Session(s.SessionID)}))
	if page.NextCursor == "" {
		t.Fatalf("no cursor: %+v", page)
	}

	second, err := host.NewEmbedded(host.Config{Engine: h.engine, Supervisor: h.supervisor, Principal: host.Principal{Name: "second"}})
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if second.WorkspaceID() == "" || second.WorkspaceID() != h.server.WorkspaceID() {
		t.Fatalf("the second server is not on the same workspace")
	}
	client, err := hostclient.Dial(ctx, second, "second-test", "0")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.EventsHistory(ctx, hostapi.EventsHistoryRequest{Scope: client.Session(s.SessionID), After: page.NextCursor}); resetReason(t, err) != hostapi.CursorResetInstanceChanged {
		t.Fatalf("cursor of another instance: %v", err)
	}
	// The same instance still resumes.
	if _, err := h.client.EventsHistory(ctx, hostapi.EventsHistoryRequest{Scope: h.client.Session(s.SessionID), After: page.NextCursor}); err != nil {
		t.Fatalf("same-instance resume: %v", err)
	}
}

// HP1-F07 (legacy 1.0 surface): a filtered cursor may not be replayed unfiltered, and an ahead
// position is refused there too; safe unfiltered paging keeps working.
func TestLegacyFilteredCursorIsSafe(t *testing.T) {
	h := newHarness(t, answer("legacy"), harnessOptions{})
	ctx := context.Background()
	s := h.session("legacy cursor")
	h.settle(must[hostapi.CommandReceipt](t)(h.start(s.SessionID, "cmd-legacy")))

	page := must[hostapi.EventPage](t)(h.client.QueryEvents(ctx, hostapi.QueryEventsRequest{Scope: h.client.Session(s.SessionID), Type: "run.started"}))
	if page.NextCursor == "" {
		t.Fatalf("filtered page without a cursor: %+v", page)
	}
	if _, err := h.client.QueryEvents(ctx, hostapi.QueryEventsRequest{Scope: h.client.Session(s.SessionID), After: page.NextCursor}); codeOf(t, err) != hostapi.CodeCursorExpired {
		t.Fatalf("broadening from a filtered legacy cursor: %v", err)
	}
	unfiltered := must[hostapi.EventPage](t)(h.client.QueryEvents(ctx, hostapi.QueryEventsRequest{Scope: h.client.Session(s.SessionID)}))
	if _, err := h.client.QueryEvents(ctx, hostapi.QueryEventsRequest{Scope: h.client.Session(s.SessionID), After: tamperPosition(t, unfiltered.NextCursor, 1<<20)}); codeOf(t, err) != hostapi.CodeCursorExpired {
		t.Fatalf("ahead legacy cursor: %v", err)
	}
	if _, err := h.client.QueryEvents(ctx, hostapi.QueryEventsRequest{Scope: h.client.Session(s.SessionID), After: unfiltered.NextCursor}); err != nil {
		t.Fatalf("unfiltered resume: %v", err)
	}
}

// HP1-F06: events.detail is a bounded, fenced projection of authorized transcript rows under its own
// grant, and it never resolves an event of another session.
func TestEventsDetailIsBoundedAndFenced(t *testing.T) {
	tool := &scripted{fn: func(_ context.Context, n int64, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if n == 1 {
			return protocol.ProviderResponse{
				Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "call-1", Name: "read_file",
					Arguments: json.RawMessage(`{"path":"README.md"}`)}}},
				FinishReason: "tool_calls",
			}, nil
		}
		return protocol.ProviderResponse{Message: protocol.Message{Content: "done"}, FinishReason: "stop"}, nil
	}}
	h := newHarness(t, tool, harnessOptions{})
	ctx := context.Background()
	s := h.session("detail")
	h.settle(must[hostapi.CommandReceipt](t)(h.start(s.SessionID, "cmd-detail")))

	page := must[hostapi.EventsHistoryPage](t)(h.client.EventsHistory(ctx, hostapi.EventsHistoryRequest{Scope: h.client.Session(s.SessionID)}))
	var toolEvent *hostapi.EventEnvelope
	for i := range page.Events {
		if page.Events[i].Type == "tool.start" {
			toolEvent = &page.Events[i]
		}
	}
	if toolEvent == nil || toolEvent.RunID == "" {
		t.Fatalf("no durable tool event with a run identity: %+v", page.Events)
	}
	detail := must[hostapi.EventDetailView](t)(h.client.EventDetail(ctx, hostapi.EventDetailRequest{Scope: h.client.Session(s.SessionID), EventID: toolEvent.ID}))
	if detail.Event.ID != toolEvent.ID || detail.Event.RunID != toolEvent.RunID {
		t.Fatalf("detail of another identity: %+v", detail)
	}
	if detail.ContentStatus != hostapi.DetailBoundedTranscript {
		t.Fatalf("content status %q", detail.ContentStatus)
	}
	if len(detail.Arguments) == 0 || detail.ArgumentsBytes != len(detail.Arguments) || detail.ArgumentsBytes > hostapi.MaxEventDetailBytes {
		t.Fatalf("arguments are not bounded: bytes=%d len=%d", detail.ArgumentsBytes, len(detail.Arguments))
	}
	if !strings.Contains(string(detail.Arguments), "README.md") {
		t.Fatalf("arguments are not the authorized transcript row: %s", detail.Arguments)
	}

	// Another session's scope cannot resolve this event.
	other := h.session("other")
	if _, err := h.client.EventDetail(ctx, hostapi.EventDetailRequest{Scope: h.client.Session(other.SessionID), EventID: toolEvent.ID}); codeOf(t, err) != hostapi.CodeNotFound {
		t.Fatalf("cross-session detail: %v", err)
	}
	// The detail read needs its own grant.
	h.server.SetGrants([]string{hostapi.CapEventsHistory})
	if _, err := h.client.EventDetail(ctx, hostapi.EventDetailRequest{Scope: h.client.Session(s.SessionID), EventID: toolEvent.ID}); codeOf(t, err) != hostapi.CodePermissionDenied {
		t.Fatalf("detail without its grant: %v", err)
	}
}

// HP1-F08: the scoped stream opens with its binding; a revocation after establishment ends it even
// when the capability is granted again, because the generation was captured at establishment.
func TestScopedStreamBindsAndCapturesItsGrant(t *testing.T) {
	h := newHarness(t, answer("stream"), harnessOptions{})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s := h.session("scoped stream")
	sub, err := h.client.SubscribeEventsScoped(ctx, hostapi.SubscribeEventsScopedRequest{Scope: h.client.Session(s.SessionID)})
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	open, err := sub.Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if open.CursorSchema != hostapi.CursorSchemaV11 || open.Instance == "" || open.SessionID != s.SessionID {
		t.Fatalf("stream binding: %+v", open)
	}
	tracker := hostclient.NewTracker(func(string) bool { return true })
	if a := tracker.ObserveScopedStream(hostapi.ScopedStreamItem{Kind: hostapi.StreamOpen, Open: &open}); a != hostclient.ActionHint {
		t.Fatalf("binding classified %s", a)
	}
	// A run started directly by the host produces stream items.
	if _, err := h.supervisor.Start(ctx, s.SessionID, runtime.AgentOptions{Policy: "read-only"}); err != nil {
		t.Fatal(err)
	}
	for {
		item, err := sub.Next(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if item.Kind == hostapi.StreamEvent && item.Event != nil {
			if a := tracker.ObserveScopedStream(item); a != hostclient.ActionHint && a != hostclient.ActionCatchUp || tracker.ReadOnly() {
				t.Fatalf("durable stream item classified %s readOnly=%v", a, tracker.ReadOnly())
			}
			break
		}
	}
	// Revoke, re-grant, then deliver: the establishment generation is gone, so the stream refuses.
	h.server.SetGrants([]string{hostapi.CapSessionsRead})
	h.server.SetGrants(nil)
	if _, err := sub.Next(ctx); codeOf(t, err) != hostapi.CodePermissionDenied {
		t.Fatalf("a re-granted stream resumed a revoked generation: %v", err)
	}
}
