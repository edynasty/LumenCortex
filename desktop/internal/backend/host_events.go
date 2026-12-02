package backend

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

// Desktop's event consumption through the Stable Host Contract (DT-04c, CR-13). Two product paths read
// events, and both go through the Host:
//
//   - The Hub stream (SubscribeHubEvents) is the window's one live event stream: events.subscribeScoped
//     for wake-ups and events.history for the events themselves, fed into one hostclient.Tracker that
//     binds the stream's instance/filter/schema, separates the received cursor from the applied one,
//     repairs gaps from history and stops at anything it cannot prove it may ignore. Live items are
//     notifications; the panel's state stays Core's Hub view, which it re-reads.
//   - The timeline reads durable history page by page (EventsHistory). Its text search is a separate
//     product query that the page routes to Core's search before calling (ResumeRuntimeEvents); a
//     history read the Host refuses is never retried through the search entry.

// HostEvent is one event as the Host delivers it. Cursor is opaque and bound to the stream or history
// binding it came from; Data is absent with its size when the Host left it out for its size.
type HostEvent struct {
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
	Cursor        string          `json:"cursor,omitempty"`
	Data          json.RawMessage `json:"data,omitempty"`
	DataBytes     int             `json:"dataBytes,omitempty"`
	DataOmitted   bool            `json:"dataOmitted,omitempty"`
}

func hostEvent(e hostapi.EventEnvelope) HostEvent {
	return HostEvent{
		ID: e.ID, Type: e.Type, SchemaVersion: e.SchemaVersion, Reliability: e.Reliability, SessionID: e.SessionID,
		RunID: e.RunID, WorkerID: e.WorkerID, TaskID: e.TaskID, Phase: e.Phase, At: e.At, Cursor: e.Cursor,
		Data: e.Data, DataBytes: e.DataBytes, DataOmitted: e.DataOmitted,
	}
}

func hostEvents(events []hostapi.EventEnvelope) []HostEvent {
	out := make([]HostEvent, 0, len(events))
	for _, e := range events {
		out = append(out, hostEvent(e))
	}
	return out
}

// HostEventsPage is one page of a session's durable history. Reset, when set, is the Host's reason the
// cursor cannot be resumed (retention, another instance, filter or schema, or a position past the
// history): the page holds nothing and the reader starts again from the beginning.
type HostEventsPage struct {
	Events        []HostEvent `json:"events"`
	NextCursor    string      `json:"nextCursor,omitempty"`
	PrunedThrough string      `json:"prunedThrough,omitempty"`
	HasMore       bool        `json:"hasMore"`
	Reset         string      `json:"reset,omitempty"`
}

// EventsHistory reads one page of the session's durable history after the cursor (empty: from the
// start) through the Host's events.history.
func (r *Runtime) EventsHistory(ctx context.Context, sessionID, after string, limit int) (HostEventsPage, error) {
	r.mu.RLock()
	h, err := r.hostLocked()
	r.mu.RUnlock()
	if err != nil {
		return HostEventsPage{}, err
	}
	page, err := h.client.EventsHistory(ctx, hostapi.EventsHistoryRequest{Scope: h.client.Session(sessionID), After: after, Limit: limit})
	if reset, ok := cursorReset(err); ok {
		return HostEventsPage{Events: []HostEvent{}, Reset: reset.Reason, PrunedThrough: reset.PrunedThrough}, nil
	}
	if err != nil {
		return HostEventsPage{}, err
	}
	return HostEventsPage{Events: hostEvents(page.Events), NextCursor: page.NextCursor, PrunedThrough: page.PrunedThrough, HasMore: page.HasMore}, nil
}

// cursorReset reads a CURSOR_EXPIRED refusal. A refusal without a readable reason is still a reset.
func cursorReset(err error) (hostapi.CursorResetDetails, bool) {
	var e *hostapi.Error
	if !errors.As(err, &e) || e.Code != hostapi.CodeCursorExpired {
		return hostapi.CursorResetDetails{}, false
	}
	var details hostapi.CursorResetDetails
	if len(e.Details) > 0 {
		_ = json.Unmarshal(e.Details, &details)
	}
	if details.Reason == "" {
		details.Reason = hostapi.CursorResetRetention
	}
	return details, true
}

// desktopEventFamilies are the event families Desktop handles: the timeline renders every event of
// them, and the Hub shows each applied one as output or re-reads Core's Hub view for it (steers are also
// recorded); the re-read is what makes applying an event of any listed family safe.
// An event outside them, of a type the Host publishes no class for or classes required, is one this
// Desktop cannot prove it may ignore: the Hub stream stops and the panel rebuilds from Core's view.
// The list covers every family of the Host's event class catalog (host_events_test.go checks it) and the
// families Core emits without a published class (DT04-CR-15).
var desktopEventFamilies = map[string]bool{
	"agent": true, "attention": true, "budget": true, "capability": true, "check": true, "checks": true,
	"checkpoint": true, "cognition": true, "context": true, "dap": true, "debug": true, "delivery": true,
	"edit": true, "eval": true, "execution_notebook": true, "hub": true, "job": true, "jobs": true, "llm": true,
	"mcp": true, "model": true, "notebook": true, "plugin": true, "provider": true, "request": true, "run": true,
	"schedule": true, "session": true, "shell": true, "skills": true, "source": true, "subagent": true,
	"task": true, "task_state": true, "tool": true, "tools": true, "verification": true, "window": true,
	"work_unit": true, "worker": true, "workflow": true, "worktree": true,
}

func desktopKnowsEvent(eventType string) bool {
	family, _, _ := strings.Cut(eventType, ".")
	return desktopEventFamilies[family]
}

const (
	// hubEventBuffer bounds the live subscription's server-side queue; past it the Host reports a gap.
	hubEventBuffer = 256
	// hubEventPageLimit bounds one history read of a catch-up.
	hubEventPageLimit = 200
)

// Why a Hub stream ended without its caller stopping it.
const (
	// HubEndResync: an event the Desktop cannot prove it may ignore (a required type it does not
	// handle, a newer schema, a binding it cannot use). The cursor is not resumed; the panel re-reads
	// Core's view and a new stream starts at the end of the history.
	HubEndResync = "resync"
	// HubEndCursorReset: the Host refused the cursor (CURSOR_EXPIRED). Same recovery as a resync.
	HubEndCursorReset = "cursor_reset"
	// HubEndRevoked: the Host withdrew the stream's authorization.
	HubEndRevoked = "revoked"
	// HubEndClosed: the workspace closed or the server is draining.
	HubEndClosed = "closed"
	// HubEndFailed: any other failure of the stream or a history read.
	HubEndFailed = "failed"
)

// HubEventGap reports that the live stream lost deliveries; the stream read the history it missed.
type HubEventGap struct {
	Lost int `json:"lost"`
}

// HubEventNotice is one delivery to the panel.
type HubEventNotice struct {
	SessionID string `json:"sessionId"`
	// Events are applied events in history order, or one live (cursorless) event.
	Events []HostEvent `json:"events"`
	// Cursor is the applied cursor after this notice: the position a new stream resumes from.
	Cursor string `json:"cursor,omitempty"`
	// Opened is the stream's first notice: every event after Cursor reaches the panel from now on, so the
	// panel re-reads Core's view once to cover what happened before.
	Opened bool         `json:"opened,omitempty"`
	Gap    *HubEventGap `json:"gap,omitempty"`
	// Repaired marks events read because the live stream reported a gap.
	Repaired bool `json:"repaired,omitempty"`
	// Refresh asks the panel to re-read Core's view: the history held an event it handled by re-reading.
	Refresh bool `json:"refresh,omitempty"`
	// Closed marks the stream's last notice: it ended without its caller stopping it, for End, with the
	// Host's message in Error. A resync or cursor reset also sets Reset: Cursor must not be resumed.
	Closed bool   `json:"closed,omitempty"`
	End    string `json:"end,omitempty"`
	Reset  bool   `json:"reset,omitempty"`
	Error  string `json:"error,omitempty"`
}

// SubscribeHubEvents streams the root session's events into deliver through the Host until the
// returned stop function or ctx ends it. after is a cursor an earlier notice gave ("" starts at the end of
// the history). The subscription is opened, and its binding read, before any history read, so nothing
// committed in between is lost. A stream that ends any other way delivers one last notice marked Closed;
// a stream its caller stops delivers nothing once the stop function returns (it waits for the stream).
func (r *Runtime) SubscribeHubEvents(ctx context.Context, root, after string, buffer int, deliver func(HubEventNotice)) (func(), error) {
	if root == "" {
		return nil, errors.New("hub events need a session")
	}
	if deliver == nil {
		return nil, errors.New("hub events need a delivery function")
	}
	r.mu.RLock()
	h, err := r.hostLocked()
	known := r.eventKnown
	r.mu.RUnlock()
	if err != nil {
		return nil, err
	}
	if known == nil {
		known = desktopKnowsEvent
	}
	if buffer <= 0 {
		buffer = hubEventBuffer
	}
	streamCtx, cancel := context.WithCancel(ctx)
	scope := h.client.Session(root)
	sub, err := h.client.SubscribeEventsScoped(streamCtx, hostapi.SubscribeEventsScopedRequest{Scope: scope, Buffer: buffer})
	if err != nil {
		cancel()
		return nil, err
	}
	open, err := sub.Open(streamCtx)
	if err != nil {
		_ = sub.Close()
		cancel()
		return nil, err
	}
	feed := &hubFeed{ctx: streamCtx, client: h.client, scope: scope, sub: sub, tracker: hostclient.NewTracker(known), deliver: deliver}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { _ = sub.Close() }()
		feed.run(open, after)
	}()
	stopped := make(chan struct{})
	stop := func() {
		select {
		case <-stopped:
		default:
			close(stopped)
			cancel()
		}
		<-done
	}
	return stop, nil
}

// hubFeed is one Hub stream: one subscription and one tracker, processed serially.
type hubFeed struct {
	ctx     context.Context
	client  *hostclient.Client
	scope   hostapi.Scope
	sub     *hostclient.ScopedSubscription
	tracker *hostclient.Tracker
	deliver func(HubEventNotice)
}

func (f *hubFeed) notice() HubEventNotice {
	return HubEventNotice{SessionID: f.scope.SessionID, Events: []HostEvent{}, Cursor: f.tracker.After()}
}

func (f *hubFeed) run(open hostapi.ScopedStreamOpen, after string) {
	if f.tracker.ObserveScopedStream(hostapi.ScopedStreamItem{Kind: hostapi.StreamOpen, Open: &open}) == hostclient.ActionResync {
		f.end(HubEndResync, nil)
		return
	}
	if after == "" {
		if !f.positionAtEnd() {
			return
		}
	} else {
		// Resume where an earlier stream of this panel stopped. The Host validates the cursor against
		// this stream's binding at the first read: another instance, filter or schema is a reset.
		f.tracker.HistoryDone(hostapi.EventsHistoryPage{NextCursor: after})
		if !f.catchUp(nil) {
			return
		}
	}
	opened := f.notice()
	opened.Opened = true
	f.send(opened)
	for {
		item, err := f.sub.Next(f.ctx)
		if err != nil {
			f.fail(err)
			return
		}
		switch f.tracker.ObserveScopedStream(item) {
		case hostclient.ActionHint:
			if item.Event != nil {
				n := f.notice()
				n.Events = []HostEvent{hostEvent(*item.Event)}
				f.send(n)
			}
		case hostclient.ActionDuplicate:
		case hostclient.ActionResync:
			f.end(HubEndResync, nil)
			return
		default:
			// A durable event, a gap or an item of a newer server: the events come from history.
			var gap *HubEventGap
			if item.Kind == hostapi.StreamGap {
				gap = &HubEventGap{}
				if item.Gap != nil {
					gap.Lost = item.Gap.Lost
				}
			}
			if !f.catchUp(gap) {
				return
			}
		}
	}
}

// positionAtEnd moves the applied cursor to the end of the session's history. What happened before is
// in Core's view, which the panel re-reads on the Opened notice; the subscription is already open, so
// every later event reaches the stream.
func (f *hubFeed) positionAtEnd() bool {
	page, err := f.client.EventsHistory(f.ctx, hostapi.EventsHistoryRequest{Scope: f.scope, Limit: 1})
	if err != nil {
		f.queryFailed(err)
		return false
	}
	if f.tracker.ObserveHistoryPage(page) == hostclient.ActionResync {
		f.end(HubEndResync, nil)
		return false
	}
	f.tracker.HistoryDone(hostapi.EventsHistoryPage{NextCursor: page.HighWatermark})
	return true
}

// catchUp reads history from the applied cursor to its end and delivers what it applied. gap, when
// set, is reported with the first notice.
func (f *hubFeed) catchUp(gap *HubEventGap) bool {
	for {
		page, err := f.client.EventsHistory(f.ctx, hostapi.EventsHistoryRequest{Scope: f.scope, After: f.tracker.After(), Limit: hubEventPageLimit})
		if err != nil {
			f.queryFailed(err)
			return false
		}
		if f.tracker.ObserveHistoryPage(page) == hostclient.ActionResync {
			f.end(HubEndResync, nil)
			return false
		}
		n := f.notice()
		for _, ev := range page.Events {
			switch f.tracker.ObserveHistory(ev) {
			case hostclient.ActionApply:
				n.Events = append(n.Events, hostEvent(ev))
				f.tracker.MarkApplied(ev)
			case hostclient.ActionRefresh, hostclient.ActionStale:
				// Handled by re-reading Core's view; a stop of a superseded run says nothing about the
				// current one.
				n.Refresh = true
				f.tracker.MarkApplied(ev)
			case hostclient.ActionResync:
				// The events applied before it are not delivered: the panel rebuilds from Core's view.
				f.end(HubEndResync, nil)
				return false
			}
		}
		f.tracker.HistoryDone(page)
		n.Cursor = f.tracker.After()
		if gap != nil {
			n.Gap, n.Repaired = gap, true
			gap = nil
		}
		if len(n.Events) > 0 || n.Refresh || n.Gap != nil {
			f.send(n)
		}
		if !page.HasMore || len(page.Events) == 0 {
			return true
		}
	}
}

func (f *hubFeed) queryFailed(err error) {
	if f.tracker.HandleQueryError(err) {
		f.end(HubEndCursorReset, err)
		return
	}
	f.fail(err)
}

// fail ends the stream for a Host error. A stream its caller stopped ends silently.
func (f *hubFeed) fail(err error) {
	if f.ctx.Err() != nil {
		return
	}
	end := HubEndFailed
	var e *hostapi.Error
	if errors.As(err, &e) {
		switch e.Code {
		case hostapi.CodePermissionDenied:
			end = HubEndRevoked
		case hostapi.CodeServerDraining:
			end = HubEndClosed
		}
	}
	f.end(end, err)
}

// send delivers n unless the caller has asked the stream to stop. A notice already being delivered when
// stop is called may still arrive; none arrives after stop returns, which waits for this goroutine.
func (f *hubFeed) send(n HubEventNotice) {
	if f.ctx.Err() == nil {
		f.deliver(n)
	}
}

func (f *hubFeed) end(end string, err error) {
	if f.ctx.Err() != nil {
		return
	}
	n := f.notice()
	n.Closed, n.End = true, end
	n.Reset = end == HubEndResync || end == HubEndCursorReset
	if err != nil {
		n.Error = err.Error()
	} else {
		n.Error = end
	}
	f.deliver(n)
}
