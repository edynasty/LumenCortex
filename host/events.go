package host

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

// Event cursors are opaque to clients: "c1." + base64url(workspace "|" session "|" instance "|"
// filter "|" cursor schema "|" position). A cursor is bound to the workspace, session, filter,
// cursor schema and store instance it was issued by (HP1-F07): replaying a filtered pointer as an unfiltered
// one, or one of another server instance, is a reset the client rebuilds from, never a silent resume
// into a different history. The binding is checked on every use.
type eventCursor struct {
	instance string
	// filter is the filter identity of the query or subscription; "" is the unfiltered surface.
	filter string
	schema int
}

// filterID is the short, stable identity of a filter: "" for the unfiltered surface.
func filterID(filter string) string {
	if filter == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(filter))
	return "f" + hex.EncodeToString(sum[:8])
}

func (f *WorkspaceFacade) cursorBinding(filter string, schema int) eventCursor {
	return eventCursor{instance: f.cursorInstance, filter: filterID(filter), schema: schema}
}

func (f *WorkspaceFacade) encodeCursor(b eventCursor, sessionID string, cursor uint64) string {
	if cursor == 0 {
		return ""
	}
	body := strings.Join([]string{f.workspaceID, sessionID, b.instance, b.filter, strconv.Itoa(b.schema), strconv.FormatUint(cursor, 10)}, "|")
	return "c1." + base64.RawURLEncoding.EncodeToString([]byte(body))
}

// decodeCursor reads a cursor issued for the same workspace, session, filter, schema and instance.
// A cursor of another scope is CURSOR_SCOPE_MISMATCH; a cursor of another filter, schema or instance
// is CURSOR_EXPIRED with the reset reason, so the client rebuilds instead of reading a different
// history. A malformed token is INVALID_ARGUMENT.
func (f *WorkspaceFacade) decodeCursor(sessionID string, b eventCursor, tok string) (uint64, error) {
	if tok == "" {
		return 0, nil
	}
	invalid := func() error {
		return hostapi.NewError(hostapi.CodeInvalidArgument, "after is not a cursor of this server")
	}
	body, ok := strings.CutPrefix(tok, "c1.")
	if !ok {
		return 0, invalid()
	}
	raw, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return 0, invalid()
	}
	parts := strings.Split(string(raw), "|")
	if len(parts) != 6 {
		return 0, invalid()
	}
	n, err := strconv.ParseUint(parts[5], 10, 64)
	if err != nil || n == 0 {
		return 0, invalid()
	}
	if parts[0] != f.workspaceID || parts[1] != sessionID {
		return 0, hostapi.NewError(hostapi.CodeCursorScopeMismatch, "")
	}
	if parts[2] != b.instance {
		return 0, cursorReset(hostapi.CursorResetInstanceChanged, b)
	}
	if parts[4] != strconv.Itoa(b.schema) {
		return 0, cursorReset(hostapi.CursorResetSchemaChanged, b)
	}
	if parts[3] != b.filter {
		return 0, cursorReset(hostapi.CursorResetFilterChanged, b)
	}
	return n, nil
}

// cursorReset is CURSOR_EXPIRED for a cursor that cannot be resumed in this binding.
func cursorReset(reason string, b eventCursor) *hostapi.Error {
	return hostapi.NewError(hostapi.CodeCursorExpired, "").
		WithDetails(hostapi.CursorResetDetails{Reason: reason, Filter: b.filter, Instance: b.instance})
}

// envelope converts a Core event, bounding its data. Live events never carry a cursor; a durable one
// carries the cursor of the query or subscription that delivered it.
func (f *WorkspaceFacade) envelope(e runtime.Event, b eventCursor) hostapi.EventEnvelope {
	v := hostapi.EventEnvelope{
		ID: e.ID, Type: e.Type, SchemaVersion: e.SchemaVersion, Reliability: e.Reliability, SessionID: e.SessionID,
		RunID: e.RunID, WorkerID: e.WorkerID, TaskID: e.TaskID, Phase: e.Phase, At: e.At,
	}
	if v.Reliability == "" {
		v.Reliability = hostapi.ReliabilityLive
	}
	if e.Cursor > 0 && v.Reliability == hostapi.ReliabilityDurable {
		v.Cursor = f.encodeCursor(b, e.SessionID, e.Cursor)
	}
	if len(e.Data) > hostapi.MaxEventDataBytes {
		v.DataBytes, v.DataOmitted = len(e.Data), true
	} else {
		v.Data = e.Data
	}
	v.ResourceRevision = EventResourceRevision(v)
	return v
}

// These optional invalidations have no equivalent before 1.9. Do not invent a
// message, lifecycle transition or stream gap to stand in for them. Unknown
// types outside this pair must still reach the client's fail-closed checks.
func omitEvent(minor int, typ string) bool {
	return minor < 9 && (typ == "session.title" || typ == "context.compacted")
}

// queryEventPage keeps the store's resume position even for omitted events.
// Older readers stop on an empty page, so scan past an entirely hidden page
// up to the original high watermark rather than stranding a later visible row.
func (h *callEnv) queryEventPage(ctx context.Context, q runtime.RuntimeEventQuery) (runtime.RuntimeEventPage, error) {
	page, err := h.engine.QueryRuntimeEvents(ctx, q)
	if err != nil || h.cc.HostAPIMinor >= 9 {
		return page, err
	}
	high := page.HighWatermark
	for {
		page.Events = slices.DeleteFunc(page.Events, func(e runtime.Event) bool {
			return e.Cursor > high || omitEvent(h.cc.HostAPIMinor, e.Type)
		})
		if len(page.Events) > 0 || !page.HasMore {
			return page, nil
		}
		if omitEvent(h.cc.HostAPIMinor, q.Type) {
			page.Cursor, page.HasMore = high, false
			return page, nil
		}
		q.After = page.Cursor
		page, err = h.engine.QueryRuntimeEvents(ctx, q)
		if err != nil {
			return page, err
		}
		page.HighWatermark = high
		if page.Cursor >= high {
			page.Cursor, page.HasMore = high, false
		}
	}
}

func handleQueryEvents(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.QueryEventsRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, true); err != nil {
		return nil, err
	}
	sessionID := req.Scope.SessionID
	b := h.cursorBinding(req.Type, hostapi.SupportedEventSchema)
	after, err := h.decodeCursor(sessionID, b, req.After)
	if err != nil {
		return nil, err
	}
	if len(req.Type) > 128 {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "type is longer than 128 bytes")
	}
	page, err := h.queryEventPage(ctx, runtime.RuntimeEventQuery{
		SessionID: sessionID, Type: req.Type, After: after, Limit: hostapi.ClampLimit(req.Limit, 200),
	})
	if errors.Is(err, runtime.ErrEventCursorExpired) {
		return nil, hostapi.NewError(hostapi.CodeCursorExpired, "").
			WithDetails(hostapi.CursorExpiredDetails{PrunedThrough: h.encodeCursor(b, sessionID, page.PrunedThrough)})
	}
	if err != nil {
		return nil, err
	}
	if after > page.HighWatermark {
		// No committed history of this session ever reached this position: the cursor is not a resume
		// point of this store, whatever its syntax says.
		return nil, hostapi.NewError(hostapi.CodeCursorExpired, "").WithDetails(hostapi.CursorResetDetails{
			Reason: hostapi.CursorResetAhead, Filter: b.filter, Instance: b.instance,
			PrunedThrough: h.encodeCursor(b, sessionID, page.PrunedThrough),
		})
	}
	out := hostapi.EventPage{
		Events: make([]hostapi.EventEnvelope, 0, len(page.Events)), HasMore: page.HasMore,
		NextCursor: h.encodeCursor(b, sessionID, page.Cursor), PrunedThrough: h.encodeCursor(b, sessionID, page.PrunedThrough),
		HighWatermark: h.encodeCursor(b, sessionID, page.HighWatermark),
	}
	total := 0
	for _, e := range page.Events {
		v := h.envelope(e, b)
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

// openStream dispatches the stream methods of the catalog.
func (h *callEnv) openStream(ctx context.Context, method string, request json.RawMessage) (hostapi.Stream, error) {
	switch method {
	case hostapi.MethodSubscribeEvents:
		return h.openEventStream(ctx, method, request, false)
	case hostapi.MethodSubscribeEventsScoped:
		return h.openEventStream(ctx, method, request, true)
	case hostapi.MethodWatchReply:
		return h.openReplyStream(ctx, request)
	case hostapi.MethodTerminalOutput:
		return h.openP4TerminalStream(ctx, request)
	case hostapi.MethodLSPWatch:
		return h.openP4LSPWatchStream(ctx, request)
	case hostapi.MethodDebugDAPOutput:
		return h.openP4DebugStream(ctx, method, request, openP4DebugDAPOutputSource)
	case hostapi.MethodDebugAgentWatch:
		return h.openP4DebugStream(ctx, method, request, openP4DebugAgentWatchSource)
	default:
		_, err := h.admit(ctx, method, hostapi.KindStream)
		return nil, err
	}
}

// openEventStream opens one event subscription. The grant generation is captured here, at
// establishment: a stream whose capability was revoked or replaced never delivers a further item, so a
// revocation cannot be outrun by a reader that already holds the channel.
func (h *callEnv) openEventStream(ctx context.Context, method string, request json.RawMessage, scoped bool) (hostapi.Stream, error) {
	m, err := h.admit(ctx, method, hostapi.KindStream)
	if err != nil {
		return nil, err
	}
	generation, grantSignal, err := h.cc.Gate.CaptureWatch(m.Capability)
	if err != nil {
		return nil, err
	}
	if h.cc.ObservedGeneration != nil {
		h.cc.ObservedGeneration(generation)
	}
	scope, filter, buffer := hostapi.Scope{}, "", 0
	if scoped {
		var req hostapi.SubscribeEventsScopedRequest
		if err := decode(request, &req); err != nil {
			return nil, err
		}
		scope, filter, buffer = req.Scope, req.Type, req.Buffer
		if len(filter) > 128 {
			return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "type is longer than 128 bytes")
		}
	} else {
		var req hostapi.SubscribeEventsRequest
		if err := decode(request, &req); err != nil {
			return nil, err
		}
		scope, buffer = req.Scope, req.Buffer
	}
	if err := h.scope(scope, true); err != nil {
		return nil, err
	}
	if buffer <= 0 {
		buffer = 256
	}
	buffer = min(buffer, 4096)
	// The subscription lives until the client closes it, its context ends or the server closes.
	subCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(h.ctx, cancel)
	var events <-chan runtime.Event
	var unsubscribe func()
	if scoped {
		// The v1.1 stream and events.history share one selector and cursor space: the exact Type filter
		// is applied by Core's bus before any queue/drop accounting, so excluded events cannot produce a
		// false gap. The 1.0 stream keeps Core's unfiltered subscription (HP1C-SOL-F03).
		events, unsubscribe, err = h.engine.SubscribeRuntimeEventsFiltered(subCtx, scope.SessionID, filter, buffer)
	} else {
		events, unsubscribe, err = h.engine.SubscribeRuntimeEvents(subCtx, scope.SessionID, buffer)
	}
	if err != nil {
		stop()
		cancel()
		return nil, h.mapError(err)
	}
	cursorSchema := hostapi.SupportedEventSchema
	var wake <-chan struct{}
	if scoped {
		cursorSchema = hostapi.CursorSchemaV11
		wake = grantSignal
	} else if !h.cc.AllowEmbeddedLegacy {
		// On daemon IPC, even a quiet v1.0 stream wakes immediately on grant replacement.
		wake = grantSignal
	}
	b := h.cursorBinding(filter, cursorSchema)
	stream := &eventStream{
		h: h.WorkspaceFacade, gate: h.cc.Gate, capability: m.Capability, sessionID: scope.SessionID, ctx: subCtx, events: events,
		binding: b, generation: generation, minor: h.cc.HostAPIMinor, scoped: scoped, wake: wake,
		release: func() { stop(); cancel(); unsubscribe() },
	}
	if scoped {
		stream.pending = []hostapi.ScopedStreamItem{{Kind: hostapi.StreamOpen, Open: &hostapi.ScopedStreamOpen{
			SessionID: scope.SessionID, Instance: b.instance, CursorSchema: b.schema, Filter: b.filter,
		}}}
	}
	return stream, nil
}

type eventStream struct {
	h          *WorkspaceFacade
	gate       *GrantGate
	capability string
	sessionID  string
	ctx        context.Context
	events     <-chan runtime.Event
	binding    eventCursor
	generation uint64
	minor      int
	scoped     bool
	// wake is the stream's signal that the captured grant generation was replaced; nil on the
	// legacy Embedded stream, whose items are admitted at their next delivery.
	wake <-chan struct{}
	// pending holds items produced before any event: the scoped stream's opening binding.
	pending []hostapi.ScopedStreamItem
	once    sync.Once
	release func()
}

func (s *eventStream) permitsCheckoutNotice() bool {
	for _, cap := range hostapi.V17RequiredCapabilities(hostapi.MethodWorktreesPendingApply, false, "") {
		if !s.gate.Permitted(cap) {
			return false
		}
	}
	return true
}

func (s *eventStream) Recv(ctx context.Context) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, hostapi.NewError(hostapi.CodeCancelled, "")
	}
	if len(s.pending) > 0 {
		release, err := s.gate.HoldGeneration(ctx, s.capability, s.generation)
		if err != nil {
			s.Close()
			return nil, err
		}
		defer release()
		if s.ctx.Err() != nil {
			return nil, hostapi.NewError(hostapi.CodeCancelled, "")
		}
		item := s.pending[0]
		s.pending = nil
		return json.Marshal(item)
	}
	for {
		select {
		case <-ctx.Done():
			return nil, hostapi.NewError(hostapi.CodeCancelled, "")
		case <-s.wake:
			// A quiet scoped or daemon stream must not wait for another event once its grant is replaced.
			s.Close()
			if s.h.closed.Load() || s.gate.Closed() {
				return nil, hostapi.NewError(hostapi.CodeServerDraining, "")
			}
			return nil, hostapi.NewError(hostapi.CodePermissionDenied, "authorization changed")
		case e, ok := <-s.events:
			if !ok {
				cancelled := s.ctx.Err() != nil
				s.Close()
				if s.h.closed.Load() || s.gate.Closed() {
					return nil, hostapi.NewError(hostapi.CodeServerDraining, "")
				}
				if cancelled && ctx.Err() == nil {
					return nil, hostapi.NewError(hostapi.CodeCancelled, "")
				}
				return nil, hostapi.NewError(hostapi.CodeUnavailable, "the stream ended; re-read state and history")
			}
			if e.SessionID == "" && e.Type == "worktree.reconciliation_required" {
				if s.minor < 22 || !s.permitsCheckoutNotice() {
					continue
				}
				e.SessionID = s.sessionID
				e.Data = nil
			}
			release, err := s.gate.HoldGeneration(ctx, s.capability, s.generation)
			if err != nil {
				s.Close()
				return nil, err
			}
			if omitEvent(s.minor, e.Type) {
				release()
				continue
			}
			defer release()
			if s.scoped && s.ctx.Err() != nil {
				return nil, hostapi.NewError(hostapi.CodeCancelled, "")
			}
			raw, err := s.encode(e)
			if err != nil {
				return nil, s.h.mapError(err)
			}
			return raw, nil
		}
	}
}

// encode builds one delivered item inside the stream's admitted step.
func (s *eventStream) encode(e runtime.Event) ([]byte, error) {
	item := hostapi.ScopedStreamItem{Kind: hostapi.StreamEvent}
	if e.Type == "hub.events.gap" {
		item = hostapi.ScopedStreamItem{Kind: hostapi.StreamGap, Gap: s.gap(e.Data)}
	} else {
		v := s.h.envelope(e, s.binding)
		if s.minor < 4 {
			v.ResourceRevision = ""
		}
		item.Event = &v
	}
	if s.scoped {
		return json.Marshal(item)
	}
	return json.Marshal(hostapi.StreamItem{Kind: item.Kind, Event: item.Event, Gap: item.Gap})
}

func (s *eventStream) gap(data json.RawMessage) *hostapi.StreamGapInfo {
	var g struct {
		From  uint64 `json:"from"`
		To    uint64 `json:"to"`
		Lost  int    `json:"lost"`
		Reset bool   `json:"reset"`
	}
	_ = json.Unmarshal(data, &g)
	if g.Reset {
		// Explicit cursor-reset mode (P2-FINAL-04): bounded gap metadata exceeded exact-range cap;
		// emit StreamGap with empty cursors and Lost=0 so clients rebuild from durable history
		// without trusting a fabricated exact span or lost count.
		return &hostapi.StreamGapInfo{Lost: 0}
	}
	return &hostapi.StreamGapInfo{FromCursor: s.h.encodeCursor(s.binding, s.sessionID, g.From), ToCursor: s.h.encodeCursor(s.binding, s.sessionID, g.To), Lost: g.Lost}
}

func (s *eventStream) Close() error {
	s.once.Do(s.release)
	return nil
}
