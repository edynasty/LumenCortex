package main

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/edynasty/LumenCortex-Desktop/internal/backend"
	"github.com/edynasty/LumenCortex/hostapi"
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
func (a *App) QueryRuntimeEvents(q backend.RuntimeEventQuery) (backend.RuntimeEventPage, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.QueryRuntimeEvents(ctx, q)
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

func (a *App) GetRunSnapshot(sessionID string) (backend.RunSnapshot, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.GetRunSnapshot(ctx, sessionID)
}
func (a *App) GetWorkerTree(sessionID string) (backend.WorkerTree, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.GetWorkerTree(ctx, sessionID)
}
func (a *App) GetExecutionTimeline(q backend.RuntimeEventQuery) (backend.RuntimeEventPage, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.GetExecutionTimeline(ctx, q)
}

func (a *App) GetRuntimeEventDetails(sessionID, eventID string) (backend.RuntimeEventDetails, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.GetRuntimeEventDetails(ctx, sessionID, eventID)
}
