package main

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/edynasty/LumenCortex-Desktop/internal/backend"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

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
// owns it, like the Hub stream (app_hub.go). attempt numbers every switch, stop and shutdown; active is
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
