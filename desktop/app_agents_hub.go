package main

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/edynasty/LumenCortex/desktop/internal/backend"
	"github.com/edynasty/LumenCortex/hostapi"
)

// hubEventName is the Wails event the Hub stream is forwarded on. It is separate from runtime:event
// because a Hub notice carries a gap and a cursor: the panel resumes from the cursor and shows the gap,
// where the general stream is a firehose of every session.
const hubEventName = "hub:event"

// hubContext bounds one Hub command. A handoff waits for the source run to settle (Core bounds that at
// 20s), so the generic inspection timeout is too short. A run the command starts is not bounded by it:
// backend.Runtime.ControlHub detaches such a command from the call's cancellation.
func (a *App) hubContext() (context.Context, context.CancelFunc) {
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithTimeout(ctx, 60*time.Second)
}

// Muse belongs to the verified global daemon, not the focused project.
func (a *App) GetMuseAccess() (backend.MuseAccess, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.MuseAccess(ctx)
}

func (a *App) MuseCall(request backend.MuseRequest) (backend.MuseResponse, error) {
	ctx, cancel := a.hubContext()
	defer cancel()
	return a.backend.MuseCall(ctx, request)
}

func (a *App) ConfigureHub(id string, specs []backend.HubTaskSpec) error {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.ConfigureHub(ctx, id, specs)
}

// GetHubView reads the root's Hub projection. It is the only agent state source the Hub panel renders.
func (a *App) GetHubView(id string) (backend.HubView, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.HubView(ctx, id)
}

// ControlHub sends one pause/resume/step/cancel/retry/steer/handoff command. The frontend forms the
// CommandID and the expected revision, so a retried request reuses both.
func (a *App) ControlHub(command backend.HubCommand) (backend.HubCommandOutcome, error) {
	ctx, cancel := a.hubContext()
	defer cancel()
	return a.backend.ControlHub(ctx, command)
}

// StartHubEvents replaces the window's Hub stream with one for sessionID resuming after the page's
// applied cursor ("" starts at the end of the history). Notices arrive on the hub:event Wails event and
// carry the returned stream number, so the page can ignore a late notice of a stream it replaced.
func (a *App) StartHubEvents(sessionID string, after string) (int64, error) {
	ctx := a.ctx
	if ctx == nil {
		// Without the Wails context no notice can reach the page, and a stream that dropped them
		// would leave the panel claiming to be live over a stale view (HB-07).
		return 0, errNoWindowContext
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	// Open the replacement stream BEFORE stopping the previous one (SR-02 B2): if SubscribeHubEvents
	// fails, the existing healthy stream stays active instead of leaving the window streamless. Once the
	// replacement opens, its deliveries wait on `ready` until the previous stream has stopped completely,
	// preserving strict stream ordering with zero overlap or dual active consumers.
	a.hubMu.Lock()
	if a.hubClosed {
		a.hubMu.Unlock()
		return 0, errAppClosing
	}
	a.hubStreams++
	stream := a.hubStreams
	stopEpoch := a.hubStopEpoch
	a.hubMu.Unlock()
	ready := make(chan struct{})
	cancelled := make(chan struct{})
	var cancelOnce sync.Once
	cancelGate := func() { cancelOnce.Do(func() { close(cancelled) }) }

	stop, ownerGen, err := a.backend.SubscribeHubEventsOwned(ctx, sessionID, after, 0, func(notice backend.HubEventNotice) {
		select {
		case <-ready:
		case <-cancelled:
			return
		}
		notice.Stream = stream
		a.emitHubNotice(notice)
	})
	if err != nil {
		cancelGate()
		return 0, err
	}
	wrappedStop := func() {
		cancelGate()
		stop()
	}
	if a.afterHubSubscribeHook != nil {
		a.afterHubSubscribeHook(stream)
	}
	a.hubMu.Lock()
	if a.hubClosed || a.hubStopEpoch != stopEpoch || a.hubStreams != stream || ownerGen < a.hubMinOwnerGen || a.backend.Generation() != ownerGen {
		a.hubMu.Unlock()
		wrappedStop()
		if a.isClosed() {
			return 0, errAppClosing
		}
		return 0, errors.New("Hub event stream was superseded or stopped before it could install")
	}
	previous := a.stopHubEvents
	a.stopHubEvents = wrappedStop
	a.hubActiveStream = stream
	a.hubOwnerGen = ownerGen
	a.hubMu.Unlock()
	if previous != nil {
		previous()
	}
	close(ready)
	return stream, nil
}

// errNoWindowContext is returned when a Hub stream is asked for before Wails' startup context exists.
var errNoWindowContext = errors.New("the window is not ready for a Hub event stream")

// emitHubNotice delivers one Hub notice to the page. A notice it cannot deliver never disappears
// silently (HB-07): the stream is stopped instead, so the page sees it end and falls back to reading
// Core's view. That is the only case left after StartHubEvents refused a missing context: the window is
// closing, and a stream that kept running would emit into nothing. The notice arrives on the stream's own
// goroutine and stopping waits for that goroutine to leave, so the stop runs on another one.
func (a *App) emitHubNotice(notice backend.HubEventNotice) {
	if notice.Stream != 0 {
		a.hubMu.Lock()
		active := a.hubActiveStream
		a.hubMu.Unlock()
		if notice.Stream != active {
			return
		}
	}
	ctx := a.ctx
	if ctx == nil || ctx.Err() != nil {
		go a.stopHubStreamIfActive(notice.Stream)
		return
	}
	a.emitHubEvent(ctx, notice)
}

func (a *App) StopHubEvents() {
	a.hubMu.Lock()
	a.hubStopEpoch++
	previous := a.stopHubEvents
	a.stopHubEvents = nil
	a.hubActiveStream = 0
	a.hubOwnerGen = 0
	a.hubMu.Unlock()
	if previous != nil {
		previous()
	}
}

func (a *App) stopHubStreamIfActive(stream int64) {
	a.hubMu.Lock()
	if stream != 0 && a.hubActiveStream != stream {
		a.hubMu.Unlock()
		return
	}
	stop := a.stopHubEvents
	a.stopHubEvents = nil
	a.hubActiveStream = 0
	a.hubOwnerGen = 0
	a.hubMu.Unlock()
	if stop != nil {
		stop()
	}
}

// stopHubStreamBefore stops only a Hub stream owned by a workspace generation strictly older than
// newGen (R2-SOL-01 / R3 A1), and raises hubMinOwnerGen so any late in-flight subscribe for an older
// generation is closed without disturbing the new workspace's stream (R3 A5).
func (a *App) stopHubStreamBefore(newGen uint64) {
	a.hubMu.Lock()
	if newGen > a.hubMinOwnerGen {
		a.hubMinOwnerGen = newGen
	}
	var stop func()
	if a.stopHubEvents != nil && a.hubOwnerGen < newGen {
		stop = a.stopHubEvents
		a.stopHubEvents = nil
		a.hubActiveStream = 0
		a.hubOwnerGen = 0
	}
	a.hubMu.Unlock()
	if stop != nil {
		stop()
	}
}

func (a *App) stopHubStreamForShutdown() {
	a.hubMu.Lock()
	a.hubClosed = true
	a.hubStopEpoch++
	stop := a.stopHubEvents
	a.stopHubEvents = nil
	a.hubActiveStream = 0
	a.hubOwnerGen = 0
	a.hubMu.Unlock()
	if stop != nil {
		stop()
	}
}

func (a *App) SendWorkerMessage(root, recipient, id, body string) (backend.WorkerMessage, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.SendWorkerMessage(ctx, root, recipient, id, body)
}

func (a *App) GetWorkerMessages(root string, after string) (backend.WorkerMessagePage, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.WorkerMessages(ctx, root, after)
}

func (a *App) RespawnDriftedHubTask(generation uint64, ref hostapi.RecoveryCommandRef, req backend.HubRespawnDriftedRequest) (backend.HubCommandOutcome, error) {
	ctx, cancel := a.hubContext()
	defer cancel()
	defer context.AfterFunc(a.life, cancel)()
	return a.backend.RespawnDriftedHubTask(ctx, generation, ref, req)
}
