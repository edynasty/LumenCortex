package backend

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
//     Host query (events.history.search, ResumeRuntimeEvents). A refusal is never retried through
//     the other method.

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
	known := r.eventKnown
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
	if err := validateHistoryPage(page, known); err != nil {
		return HostEventsPage{}, err
	}
	return HostEventsPage{Events: hostEvents(page.Events), NextCursor: page.NextCursor, PrunedThrough: page.PrunedThrough, HasMore: page.HasMore}, nil
}

// ErrEventSchemaUnsupported refuses a history page holding an event whose envelope schema is newer than
// this Desktop reads (HBS08-NEON-F06). Such an event is a required unknown (hostapi.SupportedEventSchema):
// applying the page without it would show an incomplete history as complete, so none of it is applied.
var ErrEventSchemaUnsupported = errors.New("event schema newer than this Desktop supports")

// ErrEventCursorSchemaUnsupported refuses a history page whose cursor schema is newer than
// hostapi.CursorSchemaV11 (same fail-closed rule as hostclient.Tracker, R3-B3).
var ErrEventCursorSchemaUnsupported = errors.New("event cursor schema newer than this Desktop supports")

// ErrEventTypeUnsupported refuses a history page holding a durable event whose type this Desktop
// does not know and whose Host class is neither optional nor hint (same fail-closed rule as
// hostclient.Tracker, R3-B3).
var ErrEventTypeUnsupported = errors.New("event type unsupported by this Desktop")

// hostRefusal is a history refusal that is both the stable sentinel above (errors.Is) and a Host error
// with the contract's code and retry class (hostapi.AsError). The page decides from that code — the
// message is only for a person — so a refusal carries the same structural classification as a refusal
// the Host itself returns, and no consumer has to match its prose (R5-B4).
type hostRefusal struct {
	sentinel error
	host     *hostapi.Error
}

func (e *hostRefusal) Error() string { return e.host.Error() }

// Unwrap exposes both the sentinel and the Host error to errors.Is / errors.As.
func (e *hostRefusal) Unwrap() []error { return []error{e.sentinel, e.host} }

// refuse builds a refusal of code (whose retry class hostapi owns: RetryNever for these) naming sentinel.
func refuse(sentinel error, code hostapi.Code, format string, args ...any) error {
	detail := sentinel.Error() + ": " + fmt.Sprintf(format, args...)
	return &hostRefusal{sentinel: sentinel, host: hostapi.NewError(code, detail)}
}

func knownEventSchemas(events []hostapi.EventEnvelope) error {
	for _, e := range events {
		if e.SchemaVersion > hostapi.SupportedEventSchema {
			return refuse(ErrEventSchemaUnsupported, hostapi.CodeSchemaTooNew,
				"event %s has schema %d, this Desktop reads up to %d", e.ID, e.SchemaVersion, hostapi.SupportedEventSchema)
		}
	}
	return nil
}

// validateHistoryPage applies the exact fail-closed validation rules of hostclient.Tracker to an
// events.history page: cursor schema, envelope schema, and required/unpublished unknown event types.
func validateHistoryPage(page hostapi.EventsHistoryPage, known func(string) bool) error {
	return validateHistoryPageSchema(page, known, hostapi.CursorSchemaV11)
}

func validateHistoryPageSchema(page hostapi.EventsHistoryPage, known func(string) bool, maxCursorSchema int) error {
	if page.CursorSchema > maxCursorSchema {
		return refuse(ErrEventCursorSchemaUnsupported, hostapi.CodeSchemaTooNew,
			"cursor schema %d, this Desktop reads up to %d", page.CursorSchema, maxCursorSchema)
	}
	if err := knownEventSchemas(page.Events); err != nil {
		return err
	}
	if known == nil {
		known = desktopKnowsEvent
	}
	for _, e := range page.Events {
		if e.Reliability == hostapi.ReliabilityLive {
			continue
		}
		if known(e.Type) {
			continue
		}
		switch hostapi.EventClassOf(e.Type) {
		case hostapi.EventClassOptional, hostapi.EventClassHint:
			continue
		default:
			return refuse(ErrEventTypeUnsupported, hostapi.CodeNotSupported,
				"event %s has required/unpublished type %q", e.ID, e.Type)
		}
	}
	return nil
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

// Which durable event types this Desktop handles (DT04 §12.2). The rule is Core's (hostclient.Tracker):
// a type Desktop knows is applied; any other type falls to the Host's published class — optional is
// handled by re-reading Core's view, required or unpublished stops the stream (resync) because Desktop
// cannot prove ignoring it is safe. Knowing a family is not knowing its types: "session.frobnicated" is
// unknown even though "session.complete" is known.
//
// Every listed type is handled the same way on every surface that consumes the Hub stream: live output
// types are rendered as output, steer types as steer rows, and every other durable one by re-reading
// Core's Hub view, which is the panel's only state. The lists are exact and reviewed; neither grows on
// its own:
//   - desktopReviewedPublishedEvents is the Host's class catalog at the pinned contract. A test keeps it
//     equal to hostapi.EventClasses(), so a type Core adds to the catalog fails the build until reviewed.
//   - desktopReviewedUnpublishedEvents are types Core 9ccc2007 emits (a literal at an emit/publish site)
//     without a published class (DT04-CR-15). A test keeps them out of the catalog. Types whose names
//     Core builds at run time from an open set (hook.<Event>, eval.<type>, debug.<DAP event> other than
//     the four below, lsp.<type>) are not listed: they stop the stream until Core publishes a class.
var desktopReviewedPublishedEvents = map[string]bool{
	"budget.spend": true, "budget.warning": true, "capability.changed": true, "check.accepted": true,
	"checks.approved": true, "checks.binding_approved": true, "checks.revoked": true, "cognition.finalized": true,
	"cognition.inheritance.failed": true, "cognition.maintained": true, "dap.output": true, "debug.agent.state": true,
	"debug.module": true, "delivery.result": true, "edit.committed": true, "edit.conflict": true,
	"eval.output": true, "hub.events.gap": true, "hub.state.error": true, "job.lease_expiring": true, "job.state": true,
	"llm.complete": true, "llm.delta": true, "llm.request": true, "mcp.stopped": true,
	"model.output": true, "notebook.updated": true, "plugin.failed": true, "plugin.hook.failed": true,
	"provider.cooldown": true, "provider.failover": true, "provider.recovered": true, "provider.retry": true,
	"provider.retry_stopped": true, "run.started": true, "run.stopped": true, "schedule.changed": true,
	"schedule.fired": true, "session.complete": true, "session.imported": true, "session.interrupted": true,
	"session.isolated": true, "session.message": true, "session.projected": true, "session.start": true,
	"session.title": true, "context.compacted": true,
	"shell.output": true, "skills.error": true, "skills.loaded": true, "source.revoked": true,
	"subagent.event": true, "subagent.spawned": true, "subagent.stopped": true, "task.delivered": true,
	"task.lease.claimed": true, "task.lease.error": true, "task.lease.expired": true, "task.lease.rejected": true,
	"task.lease.released": true, "task.lease.renewed": true, "task.lease.transferred": true, "task.started": true,
	"task_state.changed": true, "task_state.edit_queued": true, "task_state.evidence_unavailable": true, "task_state.resolved": true,
	"tool.completed": true, "tool.end": true, "tool.output": true, "tool.start": true,
	"tool.started": true, "verification.completed": true, "window.capacity_retry": true, "window.overflow": true,
	"worker.message.acked": true, "worker.message.received": true, "worker.message.sent": true, "worker.result.ready": true,
	"worker.task.assigned": true, "worker.task.blocked": true, "workflow.approved": true, "worktree.applied": true,
	"worktree.created": true, "worktree.removed": true,
}

var desktopReviewedUnpublishedEvents = map[string]bool{
	"agent.handoff": true, "agent.handoff.failed": true, "agent.paused": true, "agent.resumed": true,
	"agent.retry": true, "agent.steer.applied": true, "agent.steer.queued": true, "attention.updated": true,
	"checkpoint.error": true, "checkpoint.saved": true, "checks.blocked_final": true, "cognition.inherited": true,
	"cognition.read": true, "cognition.recovery.failed": true, "cognition.revalidation.failed": true, "context.reset": true,
	"context.retrieval.started": true, "context.retrieval.completed": true, "context.retrieval.failed": true,
	"debug.continued": true, "debug.exited": true, "debug.stopped": true,
	"debug.terminated": true, "eval.artifact_transfer": true, "eval.callback": true, "execution_notebook.artifact": true,
	"execution_notebook.cell": true, "hub.command.accepted": true, "hub.command.rejected": true, "jobs.blocked_final": true,
	"jobs.cancel_failed": true, "jobs.gate_error": true, "jobs.run_ended": true, "mcp.started": true,
	"mcp.template.applied": true, "notebook.deleted": true, "provider.cache_fallback": true, "provider.tier_fallback": true,
	"request.settle_failed": true,
	"session.failed":        true, "task_state.edits_applied": true, "tools.deferred": true, "verification.claims_invalidated": true,
	"verification.gate": true, "verification.post_verify_overridden": true, "verification.review": true, "verification.review_failed": true,
	"verification.review_invalid": true, "verification.review_skipped": true, "verification.verifier_failed": true, "work_unit.blocked_final": true,
	"worker.message.delivered": true, "worker.task.completed": true, "workflow.blocked_final": true, "workflow.facts": true,
	"workflow.gate_waiting": true, "workflow.transition": true,
}

func desktopKnowsEvent(eventType string) bool {
	return desktopReviewedPublishedEvents[eventType] || desktopReviewedUnpublishedEvents[eventType]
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
//
// Cursor positions (DT04 §12.1). The tracker's received cursor is the newest durable cursor the backend
// has seen; its processed cursor is the last event the backend put into a notice (Cursor below), and it
// is what this stream's own next history read continues from. Neither says the page applied anything: a
// Wails emit has no acknowledgement. The page's applied cursor is its own — the Cursor of a notice it
// took, promoted only after an authoritative read of Core's view that started after the notice arrived
// succeeded — and only that one is passed back to StartHubEvents to resume.
type HubEventNotice struct {
	SessionID string `json:"sessionId"`
	// Stream is the StartHubEvents call that produced the notice; a notice of an earlier stream that
	// arrives late is ignored by the page. Seq numbers this stream's notices from 1 without gaps, so the
	// page can tell a notice it never received.
	Stream int64 `json:"stream"`
	Seq    int64 `json:"seq"`
	// Events are processed events in history order, or one live (cursorless) event.
	Events []HostEvent `json:"events"`
	// Cursor is the backend's processed cursor after this notice. It is not an applied cursor (above).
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
	stop, _, err := r.SubscribeHubEventsOwned(ctx, root, after, buffer, deliver)
	return stop, err
}

// SubscribeHubEventsOwned opens a Hub event stream and returns the exact Runtime generation that
// owns the subscribed Host adapter, captured atomically under r.mu.RLock() (R3 A1/A5).
func (r *Runtime) SubscribeHubEventsOwned(ctx context.Context, root, after string, buffer int, deliver func(HubEventNotice)) (func(), uint64, error) {
	if root == "" {
		return nil, 0, errors.New("hub events need a session")
	}
	if deliver == nil {
		return nil, 0, errors.New("hub events need a delivery function")
	}
	r.mu.RLock()
	h, err := r.hostLocked()
	known := r.eventKnown
	gen := r.generation
	r.mu.RUnlock()
	if err != nil {
		return nil, 0, err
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
		return nil, 0, err
	}
	open, err := sub.Open(streamCtx)
	if err != nil {
		_ = sub.Close()
		cancel()
		return nil, 0, err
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
	return stop, gen, nil
}

// hubFeed is one Hub stream: one subscription and one tracker, processed serially.
type hubFeed struct {
	ctx     context.Context
	client  *hostclient.Client
	scope   hostapi.Scope
	sub     *hostclient.ScopedSubscription
	tracker *hostclient.Tracker
	deliver func(HubEventNotice)
	// seq numbers the notices this stream delivered; only the stream's goroutine touches it.
	seq int64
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
				// MarkApplied here records that the backend processed the event into this notice, which
				// is what the stream's next read continues from; the page's applied cursor is separate.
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
		f.seq++
		n.Seq = f.seq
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
	f.seq++
	n.Seq = f.seq
	f.deliver(n)
}
