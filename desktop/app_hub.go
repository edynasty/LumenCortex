package main

import (
	"context"
	"time"

	"github.com/edynasty/LumenCortex-Desktop/internal/backend"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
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

// StartHubEvents replaces the window's Hub stream with one for sessionID resuming after cursor. Events,
// including a repaired hub.events.gap, arrive on the hub:event Wails event.
func (a *App) StartHubEvents(sessionID string, after float64) (bool, error) {
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	cursor := uint64(0)
	if after > 0 {
		cursor = uint64(after)
	}
	notify := func(notice backend.HubEventNotice) {
		if ctx := a.ctx; ctx != nil {
			wailsruntime.EventsEmit(ctx, hubEventName, notice)
		}
	}
	stop, err := a.backend.SubscribeHubEvents(ctx, sessionID, cursor, 0, notify)
	if err != nil {
		return false, err
	}
	a.setHubStream(stop)
	return true, nil
}

func (a *App) StopHubEvents() {
	a.setHubStream(nil)
}

// setHubStream installs stop as the window's only Hub stream, closing the previous one.
func (a *App) setHubStream(stop func()) {
	a.hubMu.Lock()
	previous := a.stopHubEvents
	a.stopHubEvents = stop
	a.hubMu.Unlock()
	if previous != nil {
		previous()
	}
}

func (a *App) stopHubStream() {
	a.hubMu.Lock()
	stop := a.stopHubEvents
	a.stopHubEvents = nil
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

func (a *App) GetWorkerMessages(root string, after int64) (backend.WorkerMessagePage, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.WorkerMessages(ctx, root, after)
}
