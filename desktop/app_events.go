package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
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
	var recovering bool
	stop, gen, err := a.backend.SubscribeHubEventsOwned(ctx, sessionID, "", 0, func(notice backend.HubEventNotice) {
		select {
		case <-ready:
		case <-cancelled:
			return
		}
		// Re-read after the new tail is established, covering a stop during the gap.
		if recovering && notice.Opened {
			notice.Refresh = true
		}
		a.emitWatched(ctx, stream, ownerGen, notice)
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
	recovering = previous != nil && w.active == 0 && w.session == sessionID && w.ownerGen == gen
	w.stop, w.active, w.session, w.ownerGen = wrapped, stream, sessionID, gen
	w.mu.Unlock()
	if previous != nil {
		previous()
	}
	close(ready)
	return nil
}

func (a *App) emitWatched(ctx context.Context, stream, ownerGen uint64, notice backend.HubEventNotice) {
	if ctx.Err() != nil || a.isClosed() || a.backend.Generation() != ownerGen {
		return
	}
	w := &a.watch
	for _, event := range notice.Events {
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
	if !notice.Closed && !notice.Refresh {
		return
	}
	w.mu.Lock()
	if stream == 0 || w.active != stream {
		w.mu.Unlock()
		return
	}
	kind := "watch.refresh"
	if notice.Closed {
		// The next watch must replace this stream even for the same session. Leave stop
		// for the replacement or shutdown: it joins this very delivery goroutine.
		w.active = 0
		kind = "watch.closed"
		if notice.Reset {
			kind = "watch.resync"
		}
	}
	w.seq++
	seq := w.seq
	w.mu.Unlock()
	// Local invalidation only: a stream closing is not proof the run ended.
	a.emitRuntimeEvent(ctx, runtimeEvent{
		WorkspaceGeneration: ownerGen, Seq: seq, At: time.Now().UTC().Format(time.RFC3339Nano),
		Type: kind, SessionID: notice.SessionID,
	})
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

// replyEventName is the Wails event live replies are forwarded on. They are not runtime events: they are
// never stored, and a notice holds only what is new since the previous one.
const replyEventName = "session:reply"

// maxReplyWatches bounds the sessions one window follows at a time. The daemon shares its stream slots
// between every client.
const maxReplyWatches = 8

// replyWatches are the live replies the window follows, one stream per session it shows.
type replyWatches struct {
	mu     sync.Mutex
	open   map[string]*replyWatch
	closed bool
}

type replyWatch struct {
	generation uint64
	cancel     context.CancelFunc
}

// WatchReplies makes sessionIDs, sessions of the workspace of generation, the ones whose live reply
// reaches the page as session:reply. One that is already followed keeps its stream; one that is not named
// any more stops. It never waits for the daemon: a stream that cannot open, or that ends, sends one last
// notice of kind "closed", and the thread shows answers when they are stored.
func (a *App) WatchReplies(generation uint64, sessionIDs []string) error {
	if len(sessionIDs) > maxReplyWatches {
		return fmt.Errorf("a window follows at most %d live replies", maxReplyWatches)
	}
	if a.ctx == nil {
		return errNoWindowContext
	}
	r := &a.replies
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return errAppClosing
	}
	// Read under the lock: a call from the project the window has left must not take the place of the
	// streams of the one it shows.
	if generation != a.backend.Generation() {
		return backend.ErrWorkspaceChanged
	}
	r.keepLocked(func(id string, w *replyWatch) bool {
		return w.generation == generation && slices.Contains(sessionIDs, id)
	})
	for _, id := range sessionIDs {
		if id == "" || r.open[id] != nil {
			continue
		}
		ctx, cancel := context.WithCancel(a.life)
		w := &replyWatch{generation: generation, cancel: cancel}
		if r.open == nil {
			r.open = make(map[string]*replyWatch)
		}
		r.open[id] = w
		go a.followReply(ctx, id, w)
	}
	return nil
}

func (a *App) followReply(ctx context.Context, sessionID string, w *replyWatch) {
	defer w.cancel()
	// The workspace is replaced a moment before its streams are stopped; nothing of it is sent by then.
	current := func() bool {
		return a.replies.open[sessionID] == w && a.backend.Generation() == w.generation
	}
	// Why it ended does not matter to the page: whether the daemon cannot serve it, withdrew it or left,
	// the thread is back to showing stored answers.
	_ = a.backend.FollowReply(ctx, sessionID, w.generation, func(notice backend.ReplyNotice) {
		a.replies.mu.Lock()
		defer a.replies.mu.Unlock()
		// Sent under the lock, so nothing of a replaced stream follows its replacement's first notice.
		if current() {
			a.emitReply(a.ctx, notice)
		}
	})
	a.replies.mu.Lock()
	defer a.replies.mu.Unlock()
	if current() {
		a.emitReply(a.ctx, backend.ReplyNotice{SessionID: sessionID, Kind: backend.ReplyClosed})
	}
	if a.replies.open[sessionID] == w {
		delete(a.replies.open, sessionID)
	}
}

// keepLocked stops every stream keep refuses.
func (r *replyWatches) keepLocked(keep func(id string, w *replyWatch) bool) {
	for id, w := range r.open {
		if !keep(id, w) {
			w.cancel()
			delete(r.open, id)
		}
	}
}

// stopRepliesBefore stops the live replies of a workspace the window has left.
func (a *App) stopRepliesBefore(generation uint64) {
	a.replies.mu.Lock()
	defer a.replies.mu.Unlock()
	a.replies.keepLocked(func(_ string, w *replyWatch) bool { return w.generation >= generation })
}

func (a *App) stopRepliesForShutdown() {
	a.replies.mu.Lock()
	defer a.replies.mu.Unlock()
	a.replies.closed = true
	a.replies.keepLocked(func(string, *replyWatch) bool { return false })
}
