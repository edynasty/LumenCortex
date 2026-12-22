package main

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/edynasty/LumenCortex/desktop/internal/backend"
	"github.com/edynasty/LumenCortex/hostapi"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

func (a *App) inspectionContext() (context.Context, context.CancelFunc) {
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithTimeout(ctx, 10*time.Second)
}

// controlContext allows a debugger control call to wait for a stop for as long as Core's own cap
// (30s) plus room to send the wait result, so the Wails timeout never turns a legitimate timeout
// StopInfo into a transport error.
func (a *App) controlContext() (context.Context, context.CancelFunc) {
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithTimeout(ctx, 35*time.Second)
}

// secondsToDuration converts a UI wait in seconds. Zero and negatives select Core's default wait;
// a value above Core's 30s cap is clamped here so the UI shows the same bound Core enforces.
func secondsToDuration(seconds float64) time.Duration {
	if seconds <= 0 {
		return 0
	}
	wait := time.Duration(seconds * float64(time.Second))
	if wait > 30*time.Second {
		wait = 30 * time.Second
	}
	return wait
}

// HostEventsHistoryRefusal is a history read this Desktop refused, in the Host contract's own shape
// (hostapi.Error): the stable Code, the Retry class that code owns, a human Message, and the Host's
// optional Details. Message is for a person; what the page does next is decided from Code and Retry
// alone, so no surface has to match a phrase (R5-B3).
type HostEventsHistoryRefusal struct {
	Code    string          `json:"code"`
	Retry   string          `json:"retry"`
	Message string          `json:"message"`
	Details json.RawMessage `json:"details,omitempty"`
}

// HostEventsHistoryResult is what GetEventsHistory answers the page: one page of the session's durable
// history, or the structured refusal that stopped the read. The page's own fields are embedded, so a
// successful read keeps the JSON shape it always had; refusal is absent then. Exactly one of the two
// answers is set, and the frontend bridge turns the second into a typed error.
//
// A cursor the Host cannot resume is not a refusal: the page still answers, with Reset naming the
// Host's reason (CursorResetDetails.Reason) and nothing in it, and the reader starts again from the
// beginning.
type HostEventsHistoryResult struct {
	backend.HostEventsPage
	Refusal *HostEventsHistoryRefusal `json:"refusal,omitempty"`
}

// hostEventsHistoryRefusal puts err in the Host contract's shape. An error that is not a Host error has
// no code the page may act on, so the contract's rule applies (hostapi.CodeOf): a read its own deadline
// ended is DEADLINE_EXCEEDED and one this Desktop cancelled is CANCELLED — both retried from the
// preserved cursor — and anything else is INTERNAL. The page never classifies by message.
func hostEventsHistoryRefusal(err error) *HostEventsHistoryRefusal {
	e, ok := hostapi.AsError(err)
	switch {
	case ok:
	case errors.Is(err, context.DeadlineExceeded):
		e = hostapi.NewError(hostapi.CodeDeadlineExceeded, err.Error())
	case errors.Is(err, context.Canceled):
		e = hostapi.NewError(hostapi.CodeCancelled, err.Error())
	default:
		e = hostapi.NewError(hostapi.CodeInternal, err.Error())
	}
	return &HostEventsHistoryRefusal{
		Code:    string(e.Code),
		Retry:   string(e.Retry),
		Message: e.Message,
		Details: e.Details,
	}
}

// GetEventsHistory reads one page of the session's durable history through the Host (events.history).
// The timeline's text search does not come here: the page sends a search to ResumeRuntimeEvents.
//
// A refusal is an answer, not a failed call: it travels in the result so the page receives its Code and
// Retry intact. Wails carries only error.Error() across the bridge, which is why a refusal is never
// returned as error — that channel would leave the page with a message to parse.
func (a *App) GetEventsHistory(sessionID, after string, limit int) (HostEventsHistoryResult, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	page, err := a.backend.EventsHistory(ctx, sessionID, after, limit)
	if err != nil {
		return HostEventsHistoryResult{
			HostEventsPage: backend.HostEventsPage{Events: []backend.HostEvent{}},
			Refusal:        hostEventsHistoryRefusal(err),
		}, nil
	}
	return HostEventsHistoryResult{HostEventsPage: page}, nil
}

// ResumeRuntimeEvents searches one session's durable events through events.history.search.
func (a *App) ResumeRuntimeEvents(q backend.RuntimeEventSearchQuery) (RuntimeEventSearchResult, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	page, err := a.backend.ResumeRuntimeEvents(ctx, q)
	if err != nil {
		page.Events = []backend.HostEvent{}
		return RuntimeEventSearchResult{RuntimeEventSearchPage: page, Refusal: hostEventsHistoryRefusal(err)}, nil
	}
	return RuntimeEventSearchResult{RuntimeEventSearchPage: page}, nil
}

// RuntimeEventSearchResult preserves the search page keys and carries the same structured refusal as history.
type RuntimeEventSearchResult struct {
	backend.RuntimeEventSearchPage
	Refusal *HostEventsHistoryRefusal `json:"refusal,omitempty"`
}

func (a *App) GetRuntimeEventDetails(sessionID, eventID string) (backend.RuntimeEventDetails, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.GetRuntimeEventDetails(ctx, sessionID, eventID)
}

// runtimeEventName is the Wails event the window's watched-session stream is forwarded on. The daemon
// serves only session-scoped streams over IPC, so the page names the thread it shows (WatchSessionEvents)
// and hears that thread's events live; another thread's state is read again when it is opened.
const runtimeEventName = "runtime:event"

// runtimeEvent is one forwarded event in the page's RuntimeEvent shape. Seq numbers the window's
// forwarded events; the Host cursor stays opaque and is not exposed.
type runtimeEvent struct {
	WorkspaceGeneration uint64          `json:"workspaceGeneration"`
	ID                  string          `json:"id,omitempty"`
	SchemaVersion       int             `json:"schemaVersion,omitempty"`
	Reliability         string          `json:"reliability,omitempty"`
	Seq                 int64           `json:"seq"`
	At                  string          `json:"at"`
	Type                string          `json:"type"`
	SessionID           string          `json:"sessionId,omitempty"`
	RunID               string          `json:"runId,omitempty"`
	WorkerID            string          `json:"workerId,omitempty"`
	TaskID              string          `json:"taskId,omitempty"`
	Phase               string          `json:"phase,omitempty"`
	Data                json.RawMessage `json:"data,omitempty"`
}

// sessionWatch is the window's one watched-session stream; it is bound to the Runtime generation that
// owns it, like the Hub stream (app_agents_hub.go). attempt numbers every switch, stop and shutdown; active is
// the attempt whose stream is installed (0: none), so a failed or superseded switch never silences the
// installed stream (NEON-W3S3-01).
type sessionWatch struct {
	mu       sync.Mutex
	stop     func()
	session  string
	ownerGen uint64
	minGen   uint64
	attempt  uint64
	active   uint64
	seq      int64
	closed   bool
}

// afterSessionSubscribeHook, when set by a test, runs in WatchSessionEvents after the subscribe returns
// and before the install check.
var afterSessionSubscribeHook func(sessionID string)

// WatchSessionEvents replaces the window's watched-session stream with one for sessionID, starting at the
// end of its history; "" stops it. Each event reaches the page as runtime:event.
func (a *App) WatchSessionEvents(sessionID string) error {
	w := &a.watch
	if sessionID == "" {
		w.mu.Lock()
		w.attempt++
		stop := w.stop
		w.stop, w.active, w.session, w.ownerGen = nil, 0, "", 0
		w.mu.Unlock()
		if stop != nil {
			stop()
		}
		return nil
	}
	ctx := a.ctx
	if ctx == nil {
		return errNoWindowContext
	}
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return errAppClosing
	}
	if w.stop != nil && w.active != 0 && w.session == sessionID && w.ownerGen == a.backend.Generation() {
		// Already watching sessionID: supersede any switch still in flight so it cannot replace this stream.
		w.attempt++
		w.mu.Unlock()
		return nil
	}
	w.attempt++
	stream := w.attempt
	w.mu.Unlock()

	ready := make(chan struct{})
	cancelled := make(chan struct{})
	var once sync.Once
	cancelGate := func() { once.Do(func() { close(cancelled) }) }
	var ownerGen uint64
	stop, gen, err := a.backend.SubscribeHubEventsOwned(ctx, sessionID, "", 0, func(notice backend.HubEventNotice) {
		select {
		case <-ready:
		case <-cancelled:
			return
		}
		a.emitWatched(ctx, stream, ownerGen, notice.Events)
	})
	if err != nil {
		cancelGate()
		return err
	}
	if afterSessionSubscribeHook != nil {
		afterSessionSubscribeHook(sessionID)
	}
	ownerGen = gen
	wrapped := func() { cancelGate(); stop() }
	w.mu.Lock()
	if w.closed || w.attempt != stream || gen < w.minGen || a.backend.Generation() != gen {
		w.mu.Unlock()
		wrapped()
		if a.isClosed() {
			return errAppClosing
		}
		return errors.New("the session event stream was superseded before it could install")
	}
	previous := w.stop
	w.stop, w.active, w.session, w.ownerGen = wrapped, stream, sessionID, gen
	w.mu.Unlock()
	if previous != nil {
		previous()
	}
	close(ready)
	return nil
}

func (a *App) emitWatched(ctx context.Context, stream, ownerGen uint64, events []backend.HostEvent) {
	if ctx.Err() != nil || a.isClosed() || a.backend.Generation() != ownerGen {
		return
	}
	w := &a.watch
	for _, event := range events {
		w.mu.Lock()
		if stream == 0 || w.active != stream {
			w.mu.Unlock()
			return
		}
		w.seq++
		seq := w.seq
		w.mu.Unlock()
		a.emitRuntimeEvent(ctx, runtimeEvent{
			WorkspaceGeneration: ownerGen, ID: event.ID, SchemaVersion: event.SchemaVersion, Reliability: event.Reliability,
			Seq: seq, At: event.At.Format(time.RFC3339Nano), Type: event.Type, SessionID: event.SessionID,
			RunID: event.RunID, WorkerID: event.WorkerID, TaskID: event.TaskID, Phase: event.Phase, Data: event.Data,
		})
	}
}

// stopSessionWatchBefore stops a watched-session stream owned by a generation older than newGen and
// refuses any late install for one (the Hub stream's rule, R3 A1/A5).
func (a *App) stopSessionWatchBefore(newGen uint64) {
	w := &a.watch
	w.mu.Lock()
	if newGen > w.minGen {
		w.minGen = newGen
	}
	var stop func()
	if w.stop != nil && w.ownerGen < newGen {
		stop = w.stop
		w.stop, w.active, w.session, w.ownerGen = nil, 0, "", 0
	}
	w.mu.Unlock()
	if stop != nil {
		stop()
	}
}

func (a *App) stopSessionWatchForShutdown() {
	w := &a.watch
	w.mu.Lock()
	w.closed = true
	w.attempt++
	stop := w.stop
	w.stop, w.active, w.session, w.ownerGen = nil, 0, "", 0
	w.mu.Unlock()
	if stop != nil {
		stop()
	}
}

func emitRuntimeEventToPage(ctx context.Context, event runtimeEvent) {
	wailsruntime.EventsEmit(ctx, runtimeEventName, event)
}
