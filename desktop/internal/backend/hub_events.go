package backend

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	lcx "github.com/edynasty/LumenCortex/runtime"
)

// The Hub's live channel. Core persists every execution event with a per-session cursor, and a
// subscriber's bounded buffer can drop deliveries; Core reports that as one hub.events.gap naming the
// durable cursor range it lost. Desktop therefore never trusts the live stream alone: it subscribes
// first, replays durable history from the caller's cursor to its end, and repairs a gap by reading the
// durable range again. What reaches the UI is always the durable history plus a notice that a gap
// happened, and a stream that ends without its caller stopping it says so in a last notice.

// hubEventGapType is Core's marker for lost live deliveries.
const hubEventGapType = "hub.events.gap"

const (
	// hubEventBuffer bounds one live subscription's buffer. Core drops the oldest delivery past it and
	// reports the loss as a gap.
	hubEventBuffer = 256
	// hubEventPageLimit bounds one durable read, so a replay page is small enough to deliver promptly.
	// A replay reads page after page until it reaches the end of the history: stopping earlier would
	// let the next live event move the cursor past events the caller never received.
	hubEventPageLimit = 200
)

// errHubStreamClosed is the reason a stream reports when Core closed its subscription, as it does when
// the workspace closes.
var errHubStreamClosed = errors.New("the runtime closed the event stream")

// HubEventGap is Core's record of live deliveries a full buffer dropped: the durable cursor range that
// must be read again.
type HubEventGap struct {
	From uint64 `json:"from"`
	To   uint64 `json:"to"`
	Lost int    `json:"lost"`
}

// HubEventNotice is one delivery to the UI: the events of one page, the cursor after them, and — when
// the live stream lost deliveries — the gap that was repaired from durable history.
type HubEventNotice struct {
	SessionID string       `json:"sessionId"`
	Events    []Event      `json:"events"`
	Cursor    uint64       `json:"cursor"`
	Gap       *HubEventGap `json:"gap,omitempty"`
	// Repaired marks a page read because a gap named it, not a page of the initial replay.
	Repaired bool `json:"repaired,omitempty"`
	// Closed marks the stream's last notice: the stream ended without its caller stopping it, for the
	// reason in Error. Cursor is the last event it delivered, so a new stream resumes from there.
	Closed bool   `json:"closed,omitempty"`
	Error  string `json:"error,omitempty"`
}

// SubscribeHubEvents streams the root's durable events from after, then its live events, into deliver,
// until the returned stop function or ctx ends it. buffer bounds the live subscription (0 uses the
// default). The subscription is taken before the first history read, so nothing committed between them
// is lost. A stream that ends any other way - Core closes the subscription, or a durable read fails -
// delivers one last notice marked Closed with the reason; a stream its caller ends delivers nothing more.
func (r *Runtime) SubscribeHubEvents(ctx context.Context, root string, after uint64, buffer int, deliver func(HubEventNotice)) (func(), error) {
	if root == "" {
		return nil, errors.New("hub events need a session")
	}
	if deliver == nil {
		return nil, errors.New("hub events need a delivery function")
	}
	engine, err := r.currentEngine()
	if err != nil {
		return nil, err
	}
	if buffer <= 0 {
		buffer = hubEventBuffer
	}
	streamCtx, cancel := context.WithCancel(ctx)
	events, unsubscribe, err := engine.SubscribeRuntimeEvents(streamCtx, root, buffer)
	if err != nil {
		cancel()
		return nil, err
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer unsubscribe()
		cursor := after
		end := func(reason error) {
			if streamCtx.Err() != nil {
				return
			}
			deliver(HubEventNotice{SessionID: root, Events: []Event{}, Cursor: cursor, Closed: true, Error: reason.Error()})
		}
		var err error
		if cursor, err = replayHubEvents(streamCtx, engine, root, cursor, nil, deliver); err != nil {
			end(err)
			return
		}
		for {
			select {
			case <-streamCtx.Done():
				return
			case event, ok := <-events:
				if !ok {
					end(errHubStreamClosed)
					return
				}
				if event.Type == hubEventGapType {
					// The live stream lost a range: read the durable history it named instead of
					// presenting the stream as complete.
					if cursor, err = replayHubEvents(streamCtx, engine, root, cursor, decodeHubGap(event), deliver); err != nil {
						end(err)
						return
					}
					continue
				}
				if event.Cursor != 0 && event.Cursor <= cursor {
					continue
				}
				if event.Cursor > cursor {
					cursor = event.Cursor
				}
				deliver(HubEventNotice{SessionID: root, Events: []Event{event}, Cursor: cursor})
			}
		}
	}()
	var once sync.Once
	stop := func() {
		once.Do(func() {
			cancel()
			<-done
		})
	}
	return stop, nil
}

// replayHubEvents delivers the durable events after cursor, one bounded page at a time, and returns the
// cursor of the last one. gap, when set, names the live deliveries that were lost and is reported with the
// first page; the read continues until the gap range is covered or the history has no more events. A
// failed read returns its error: the events after the returned cursor were not delivered.
func replayHubEvents(ctx context.Context, engine *lcx.Engine, root string, after uint64, gap *HubEventGap, deliver func(HubEventNotice)) (uint64, error) {
	cursor := after
	pending := gap
	for {
		if err := ctx.Err(); err != nil {
			return cursor, err
		}
		result, err := engine.ResumeRuntimeEvents(ctx, RuntimeEventQuery{
			SessionID: root, After: cursor, Limit: hubEventPageLimit,
		})
		if err != nil {
			return cursor, err
		}
		batch := make([]Event, 0, len(result.Events))
		for _, event := range result.Events {
			if event.Cursor != 0 && event.Cursor <= cursor {
				continue
			}
			if event.Cursor > cursor {
				cursor = event.Cursor
			}
			batch = append(batch, event)
		}
		if len(batch) == 0 && pending == nil {
			return cursor, nil
		}
		notice := HubEventNotice{SessionID: root, Events: batch, Cursor: cursor}
		if pending != nil {
			notice.Gap, notice.Repaired = pending, true
			pending = nil
		}
		deliver(notice)
		if !result.HasMore || len(batch) == 0 {
			return cursor, nil
		}
		if gap != nil && cursor >= gap.To {
			return cursor, nil
		}
	}
}

// decodeHubGap reads a hub.events.gap payload; an unreadable payload still reports that a gap happened.
func decodeHubGap(event Event) *HubEventGap {
	gap := &HubEventGap{}
	if len(event.Data) > 0 {
		if err := json.Unmarshal(event.Data, gap); err != nil {
			return &HubEventGap{}
		}
	}
	return gap
}
