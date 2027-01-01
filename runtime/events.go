package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"sync"
	"sync/atomic"
	"time"

	"github.com/edynasty/LumenCortex/internal/diag"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/pluginapi"
)

// Event is a Core notification. Plugins receive the same type through pluginapi.Host.
type Event = pluginapi.Event

// hostShellEvent carries the interactive command in the live stream only. Durable lifecycle
// metadata must fit even when the command or error exceeds the event content limit.
type hostShellEvent map[string]any

// EventStats is an immutable snapshot of the event bus counters. Counters only
// grow; reading them never resets them.
//
//   - Published counts events accepted by publish while the bus was open: one per
//     event, whatever the number of subscribers (zero included). Events published
//     after Close are not accepted and are not counted.
//   - Dropped counts lost deliveries, not affected events: each time publish had to
//     discard an event because one subscriber's buffer was full, Dropped grows by
//     one. When it makes room it discards that subscriber's oldest queued event;
//     the new event is delivered. Two subscribers that both overflow on the same
//     event add two. Events left unread in a buffer when a subscriber unsubscribes
//     or the bus closes are not counted. A subscriber with an exact event-type
//     filter is charged only for deliveries of that type: an excluded event is not
//     one of its deliveries, so it never adds to Dropped or turns into a gap.
//
// Published and Dropped are read independently, so a snapshot taken during
// concurrent publishing may show a Dropped that includes deliveries of an event
// not yet reflected in Published.
type EventStats struct {
	Published           uint64 `json:"published"`
	Dropped             uint64 `json:"dropped"`
	PersistenceFailures uint64 `json:"persistenceFailures"`
}

const maxSubscriberLostRanges = 64

type lostRange struct {
	from      uint64
	to        uint64
	lost      int
	maxSeq    uint64
	maxDurOrd uint64
	reset     bool
}

type queuedEvent struct {
	event  Event
	durOrd uint64
}

type subscriber struct {
	mu        sync.Mutex
	ch        chan Event
	sessionID string
	// filter is the exact event type this subscriber receives; "" receives every event. It is matched
	// before a delivery enters the queue, so an excluded event never displaces a queued matching event,
	// never adds to Dropped and never turns into a gap.
	filter    string
	trackLoss bool
	// useQueue selects the single-mutex linearizable bounded FIFO queue (buf + notify) used by
	// production SubscribeRuntimeEvents* streams (P2-FINAL-04). Enqueue, oldest-eviction, gap-range
	// accounting, and consumer pop are atomic under mu with zero inter-select window.
	useQueue bool
	bufCap   int
	buf      []queuedEvent
	// Queue lifecycle (P2INC-OPUS-F01): notify is a wake-only token channel that is NEVER closed, so
	// enqueue/pop may signal it at any time, including after close while queued events drain. done is
	// closed exactly once, under mu, by the call that flips closed to true; a waiting pop observes it
	// and returns once the queue is empty. Publishers, poppers, unsubscribe and bus close therefore
	// never send on or close an already-closed channel.
	notify chan struct{}
	done   chan struct{}
	closed bool

	// nextDurOrd assigns a strictly increasing subscriber-local ordinal to every matching durable
	// event (Cursor > 0). Two dropped durable events coalesce into one contiguous lostRange ONLY
	// when the newly dropped event's ordinal equals last.maxDurOrd + 1, proving zero durable
	// matching events were delivered in between.
	nextDurOrd uint64
	// durOrds maps Event.Seq -> durOrd for events currently buffered in legacy channel mode (ch).
	durOrds map[uint64]uint64

	// maxLostRanges bounds distinct disjoint lostRange records per subscriber (defaults to
	// maxSubscriberLostRanges). Exceeding it transitions to explicit cursor-reset mode rather than
	// fabricating an inaccurate exact lost count across delivered events.
	maxLostRanges  int
	lostRanges     []lostRange
	sealLost       bool
	lossOverflowed bool
	resetFrom      uint64
	resetTo        uint64
	resetMaxSeq    uint64
}

func (s *subscriber) lostCapLocked() int {
	if s.maxLostRanges > 0 {
		return s.maxLostRanges
	}
	return maxSubscriberLostRanges
}

func (s *subscriber) signalLocked() {
	if s.notify == nil {
		return
	}
	select {
	case s.notify <- struct{}{}:
	default:
	}
}

func (s *subscriber) nextDurableOrdinalLocked(cursor uint64) uint64 {
	if cursor == 0 {
		return 0
	}
	s.nextDurOrd++
	return s.nextDurOrd
}

// recordLostLocked records that one durable cursor with subscriber-local durable ordinal durOrd was
// dropped for this subscriber. Caller holds s.mu.
func (s *subscriber) recordLostLocked(cursor, seq, durOrd uint64) {
	if !s.trackLoss || cursor == 0 {
		return
	}
	if s.lossOverflowed {
		if s.resetFrom == 0 || cursor < s.resetFrom {
			s.resetFrom = cursor
		}
		if cursor > s.resetTo {
			s.resetTo = cursor
		}
		if seq > s.resetMaxSeq {
			s.resetMaxSeq = seq
		}
		return
	}
	canMerge := false
	if len(s.lostRanges) > 0 && !s.sealLost {
		last := s.lostRanges[len(s.lostRanges)-1]
		if durOrd != 0 && last.maxDurOrd != 0 {
			// Strict contiguity proof: coalesce ONLY when no matching durable event was delivered
			// between last and this dropped event.
			canMerge = durOrd == last.maxDurOrd+1
		} else {
			canMerge = true
		}
	}
	if !canMerge {
		s.sealLost = false
		if len(s.lostRanges) >= s.lostCapLocked() {
			// Metadata bound reached: switch to explicit cursor-reset mode (O(1) memory, never
			// merges disjoint ranges across delivered events into a false exact lost count).
			s.lossOverflowed = true
			s.resetFrom = s.lostRanges[0].from
			s.resetTo = cursor
			s.resetMaxSeq = seq
			s.lostRanges = nil
			return
		}
		s.lostRanges = append(s.lostRanges, lostRange{
			from:      cursor,
			to:        cursor,
			lost:      1,
			maxSeq:    seq,
			maxDurOrd: durOrd,
		})
		return
	}
	last := &s.lostRanges[len(s.lostRanges)-1]
	last.to = cursor
	last.lost++
	last.maxSeq = seq
	last.maxDurOrd = durOrd
}

// enqueueQueueLocked pushes e into a linearizable loss-tracking queue under s.mu, atomically
// evicting the oldest queued item and recording its loss when full (P2-FINAL-04).
func (s *subscriber) enqueueQueue(e Event) (dropped bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	ord := s.nextDurableOrdinalLocked(e.Cursor)
	if len(s.buf) < s.bufCap {
		if len(s.lostRanges) > 0 {
			s.sealLost = true
		}
		s.buf = append(s.buf, queuedEvent{event: e, durOrd: ord})
		s.signalLocked()
		return false
	}
	evicted := s.buf[0]
	copy(s.buf, s.buf[1:])
	s.buf[len(s.buf)-1] = queuedEvent{event: e, durOrd: ord}
	s.recordLostLocked(evicted.event.Cursor, evicted.event.Seq, evicted.durOrd)
	s.signalLocked()
	return true
}

// pop atomically pops the oldest queued event together with every lost range / explicit reset
// strictly preceding that event under s.mu, sealing future drops so no subsequent eviction can ever
// coalesce across the delivered event (P2-FINAL-04).
func (s *subscriber) pop(ctx context.Context) (Event, []lostRange, bool) {
	for {
		s.mu.Lock()
		if len(s.buf) > 0 {
			item := s.buf[0]
			copy(s.buf, s.buf[1:])
			s.buf = s.buf[:len(s.buf)-1]
			gaps := s.takeLostBeforeLocked(item.event.Seq)
			if len(s.lostRanges) > 0 {
				s.sealLost = true
			}
			if len(s.buf) > 0 {
				s.signalLocked()
			}
			s.mu.Unlock()
			return item.event, gaps, true
		}
		if s.closed {
			s.mu.Unlock()
			return Event{}, nil, false
		}
		notify, done := s.notify, s.done
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return Event{}, nil, false
		case <-notify:
		case <-done:
		}
	}
}

func (s *subscriber) closeSub() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	if s.useQueue {
		// Queued events stay deliverable (drain contract); only the lifecycle channel closes.
		if s.done != nil {
			close(s.done)
		}
	} else if s.ch != nil {
		close(s.ch)
	}
	s.mu.Unlock()
}

func (s *subscriber) takeLostBeforeLocked(beforeSeq uint64) []lostRange {
	if s.lossOverflowed {
		if s.resetMaxSeq < beforeSeq {
			out := []lostRange{{
				from:   s.resetFrom,
				to:     s.resetTo,
				lost:   0,
				maxSeq: s.resetMaxSeq,
				reset:  true,
			}}
			s.lossOverflowed = false
			s.resetFrom = 0
			s.resetTo = 0
			s.resetMaxSeq = 0
			return out
		}
		// Reset spans across beforeSeq (possible only with direct channel consumption): still signal
		// explicit cursor reset strictly before beforeSeq without fabricating an exact count.
		out := []lostRange{{
			from:   s.resetFrom,
			to:     0,
			lost:   0,
			maxSeq: beforeSeq - 1,
			reset:  true,
		}}
		s.resetFrom = 0
		return out
	}
	if len(s.lostRanges) == 0 {
		return nil
	}
	n := 0
	for n < len(s.lostRanges) && s.lostRanges[n].maxSeq < beforeSeq {
		n++
	}
	if n == 0 {
		return nil
	}
	out := append([]lostRange(nil), s.lostRanges[:n]...)
	remaining := copy(s.lostRanges, s.lostRanges[n:])
	s.lostRanges = s.lostRanges[:remaining]
	if len(s.lostRanges) == 0 {
		s.sealLost = false
	}
	return out
}

// takeLost returns and clears the oldest loss range recorded since the last call.
func (b *eventBus) takeLost(s *subscriber) (from, to uint64, lost int) {
	if s == nil {
		return 0, 0, 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lossOverflowed {
		from, to = s.resetFrom, s.resetTo
		s.lossOverflowed = false
		s.resetFrom = 0
		s.resetTo = 0
		s.resetMaxSeq = 0
		return from, to, 0
	}
	if len(s.lostRanges) == 0 {
		return 0, 0, 0
	}
	first := s.lostRanges[0]
	remaining := copy(s.lostRanges, s.lostRanges[1:])
	s.lostRanges = s.lostRanges[:remaining]
	if len(s.lostRanges) == 0 {
		s.sealLost = false
	}
	return first.from, first.to, first.lost
}

// takeLostBefore returns and removes every leading contiguous lost range (or explicit cursor reset)
// whose events strictly preceded beforeSeq, keeping any later overflow range for the next delivery.
func (b *eventBus) takeLostBefore(s *subscriber, beforeSeq uint64) []lostRange {
	if s == nil || beforeSeq == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.takeLostBeforeLocked(beforeSeq)
}

// eventBus fans events out to subscribers without ever waiting for one (I11).
// publish performs only non-blocking channel operations under mu.
type eventBus struct {
	mu          sync.Mutex
	writeMu     sync.Mutex
	store       *session.Store
	runs        map[string]string
	onFailure   func(string, error)
	failure     error
	failed      atomic.Uint64
	nextSubID   uint64
	nextEventID atomic.Uint64
	published   atomic.Uint64
	dropped     atomic.Uint64
	subs        map[uint64]*subscriber
	closed      bool
}

func newEventBus() *eventBus {
	return &eventBus{subs: map[uint64]*subscriber{}, runs: map[string]string{}}
}

func (b *eventBus) subscribe(buffer int) (<-chan Event, func()) {
	return b.subscribeSession(buffer, "")
}

func (b *eventBus) subscribeSession(buffer int, sessionID string) (<-chan Event, func()) {
	ch, _, unsubscribe := b.subscribeSessionInternal(buffer, sessionID, "", false)
	return ch, unsubscribe
}

// subscribeSessionLoss subscribes like subscribeSession and also returns the subscriber, whose lostRange
// reports the durable cursors a full buffer made undeliverable: a reader turns them into one
// hub.events.gap and repairs the loss by resuming from its own cursor.
func (b *eventBus) subscribeSessionLoss(buffer int, sessionID string) (<-chan Event, *subscriber, func()) {
	return b.subscribeSessionLossFiltered(buffer, sessionID, "")
}

// subscribeSessionLossFiltered subscribes to the exact event type of sessionID; "" is every event.
// The selector is applied at queueing time, so ordinary excluded events have no delivery cost and
// cannot manufacture a loss (HP1C-SOL-F03).
func (b *eventBus) subscribeSessionLossFiltered(buffer int, sessionID, filter string) (<-chan Event, *subscriber, func()) {
	return b.subscribeSessionInternal(buffer, sessionID, filter, true)
}

// subscribeLossQueue subscribes to matching events for sessionID using the single-mutex linearizable
// bounded FIFO queue (s.pop(ctx)) with exact gap isolation and bounded cursor-reset mode (P2-FINAL-04).
func (b *eventBus) subscribeLossQueue(buffer int, sessionID, filter string) (*subscriber, func()) {
	if buffer <= 0 {
		buffer = 128
	}
	buffer = min(buffer, 4096)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		s := &subscriber{sessionID: sessionID, filter: filter, trackLoss: true, useQueue: true, bufCap: buffer, closed: true}
		return s, func() {}
	}
	b.nextSubID++
	id := b.nextSubID
	s := &subscriber{
		sessionID: sessionID,
		filter:    filter,
		trackLoss: true,
		useQueue:  true,
		bufCap:    buffer,
		buf:       make([]queuedEvent, 0, buffer),
		notify:    make(chan struct{}, 1),
		done:      make(chan struct{}),
	}
	b.subs[id] = s
	return s, func() {
		b.mu.Lock()
		current, ok := b.subs[id]
		if ok {
			delete(b.subs, id)
		}
		b.mu.Unlock()
		if ok {
			current.closeSub()
		}
	}
}

func (b *eventBus) subscribeSessionInternal(buffer int, sessionID, filter string, trackLoss bool) (<-chan Event, *subscriber, func()) {
	if buffer <= 0 {
		buffer = 128
	}
	buffer = min(buffer, 4096)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		ch := make(chan Event)
		close(ch)
		return ch, nil, func() {}
	}
	b.nextSubID++
	id := b.nextSubID
	s := &subscriber{
		ch:        make(chan Event, buffer),
		sessionID: sessionID,
		filter:    filter,
		trackLoss: trackLoss,
		bufCap:    buffer,
	}
	if trackLoss {
		s.durOrds = make(map[uint64]uint64, buffer+2)
	}
	b.subs[id] = s
	return s.ch, s, func() {
		b.mu.Lock()
		current, ok := b.subs[id]
		if ok {
			delete(b.subs, id)
		}
		b.mu.Unlock()
		if ok {
			current.closeSub()
		}
	}
}

func (b *eventBus) publish(eventType, sessionID string, payload any) Event {
	b.writeMu.Lock()
	defer b.writeMu.Unlock()
	return b.publishLocked(eventType, sessionID, payload)
}

// publishLocked requires writeMu, including when a live hint first needs to
// validate its generation in the serialized publication order.
func (b *eventBus) publishLocked(eventType, sessionID string, payload any) Event {
	b.mu.Lock()
	closed := b.closed
	b.mu.Unlock()
	if closed {
		return Event{}
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		b.persistenceFailed(sessionID, err)
		return Event{}
	}
	id, err := newRunID()
	if err != nil {
		b.persistenceFailed(sessionID, err)
		return Event{}
	}
	e := Event{ID: id, SchemaVersion: 1, At: time.Now().UTC(), Type: eventType,
		SessionID: sessionID, Data: diag.RuntimeEventPayload(eventType, raw), Sensitivity: "session", Reliability: "live"}
	b.mu.Lock()
	e.RunID = b.runs[sessionID]
	b.mu.Unlock()
	var fields struct {
		RunID       string `json:"runId"`
		Purpose     string `json:"purpose"`
		ParentRunID string `json:"parentRunId"`
		WorkerID    string `json:"workerId"`
		TaskID      string `json:"taskId"`
		RequestID   string `json:"requestId"`
		ToolCallID  string `json:"toolCallId"`
		Phase       string `json:"phase"`
	}
	_ = json.Unmarshal(e.Data, &fields)
	if fields.RunID != "" || eventType == "llm.complete" && fields.Purpose == session.PurposeCompaction {
		// Explicit compaction has no run. Never attach it to a stale session binding.
		e.RunID = fields.RunID
	} else if eventType == "run.stopped" {
		// A stop without its own captured identity is never attributed to the session's current run:
		// the binding may already name a successor, whose identity this event is not (HP1-F11).
		e.RunID = ""
	}
	e.ParentRunID, e.WorkerID, e.TaskID, e.Phase = fields.ParentRunID, fields.WorkerID, fields.TaskID, fields.Phase
	e.CorrelationID, e.CausationID = fields.ToolCallID, fields.RequestID
	if e.CorrelationID == "" {
		e.CorrelationID = fields.RequestID
	}
	if b.store != nil && durableEvent(eventType, sessionID) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		record := e
		if shell, ok := payload.(hostShellEvent); ok {
			metadata := maps.Clone(shell)
			delete(metadata, "command")
			delete(metadata, "error")
			record.Data, _ = json.Marshal(metadata) // a subset of the payload already marshaled above
		}
		stored, saveErr := b.store.AppendRuntimeEvent(ctx, record)
		cancel()
		if saveErr != nil {
			b.persistenceFailed(sessionID, saveErr)
			e.Reliability = "unavailable"
		} else {
			e.Cursor, e.Sequence, e.Reliability = stored.Cursor, stored.Sequence, "durable"
		}
	}
	e.Seq = b.nextEventID.Add(1)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return e
	}
	b.published.Add(1)
	for _, s := range b.subs {
		// A workspace checkout invalidation is live and carries no command or
		// proof. Host checks the stream generation and the attached grants before
		// forwarding it. Never broaden subscriptions for ordinary workspace events.
		if s.sessionID != "" && s.sessionID != sessionID && !(sessionID == "" && eventType == "worktree.reconciliation_required") {
			continue
		}
		// Match before queueing. Loss controls are generated per subscriber, outside this loop.
		if s.filter != "" && s.filter != eventType {
			continue
		}
		if s.useQueue {
			if s.enqueueQueue(e) {
				b.dropped.Add(1)
			}
			continue
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			continue
		}
		var ord uint64
		if s.trackLoss {
			ord = s.nextDurableOrdinalLocked(e.Cursor)
			if ord != 0 {
				if len(s.durOrds) > s.bufCap*4+16 {
					// Trim stale consumed ordinals safely in legacy channel mode.
					minKeep := uint64(0)
					if e.Seq > uint64(s.bufCap*4) {
						minKeep = e.Seq - uint64(s.bufCap*4)
					}
					for k := range s.durOrds {
						if k < minKeep {
							delete(s.durOrds, k)
						}
					}
				}
				s.durOrds[e.Seq] = ord
			}
		}
		select {
		case s.ch <- e:
			if len(s.lostRanges) > 0 {
				s.sealLost = true
			}
			s.mu.Unlock()
			continue
		default:
		}
		droppedOne := false
		select {
		case dropped := <-s.ch:
			droppedOne = true
			b.dropped.Add(1)
			dropOrd := uint64(0)
			if s.durOrds != nil {
				dropOrd = s.durOrds[dropped.Seq]
				delete(s.durOrds, dropped.Seq)
			}
			s.recordLostLocked(dropped.Cursor, dropped.Seq, dropOrd)
		default:
		}
		select {
		case s.ch <- e:
			if !droppedOne && len(s.lostRanges) > 0 {
				s.sealLost = true
			}
		default:
			b.dropped.Add(1)
			if s.durOrds != nil {
				delete(s.durOrds, e.Seq)
			}
			s.recordLostLocked(e.Cursor, e.Seq, ord)
		}
		s.mu.Unlock()
	}
	if eventType == "run.stopped" {
		// Clear the session's run binding only when it still names the run this stop belongs to. A
		// successor that already recorded itself must keep its identity: a prior run's stop is an
		// invalidation for its own generation, not the successor's (HP1-F11).
		if e.RunID != "" && b.runs[sessionID] == e.RunID {
			delete(b.runs, sessionID)
		}
	}
	return e
}

func (b *eventBus) stats() EventStats {
	return EventStats{Published: b.published.Load(), Dropped: b.dropped.Load(), PersistenceFailures: b.failed.Load()}
}

func (b *eventBus) close() {
	b.writeMu.Lock()
	defer b.writeMu.Unlock()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.closed = true
	for id, s := range b.subs {
		s.closeSub()
		delete(b.subs, id)
	}
}

func durableEvent(kind, sessionID string) bool {
	if sessionID == "" {
		return false
	}
	switch kind {
	case "tool.output", "llm.delta", "model.output", "dap.output", "debug.module", "shell.output", "eval.output", "subagent.event", "job.lease_expiring":
		return false
	case "edit.committed", "edit.conflict":
		// An edit event is live: Desktop's diff view and any subscriber see the new revision at once, and
		// the tool result and the execution record already carry the change durably. Persisting an event
		// per edited file would add a write per edit and duplicate the transcript.
		return false
	}
	return true
}

func (b *eventBus) persistenceFailed(sessionID string, err error) {
	b.failed.Add(1)
	b.mu.Lock()
	if b.failure == nil {
		b.failure = errors.New("runtime event persistence unavailable")
	}
	b.mu.Unlock()
	if b.onFailure != nil {
		b.onFailure(sessionID, err)
	}
}

func (b *eventBus) persistenceError() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.failure
}

func (b *eventBus) noteRun(sessionID, runID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.runs[sessionID] = runID
}

func (b *eventBus) forgetRun(sessionID, runID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.runs[sessionID] == runID {
		delete(b.runs, sessionID)
	}
}

// gapEventType is the control item a subscriber receives instead of a lost durable range. It is not a
// data event: a filtered subscriber still receives it, so a loss is never hidden by the selector.
const gapEventType = "hub.events.gap"

// gapEvent is the subscriber-facing record of lost deliveries: the durable cursor range it must read
// again. It is built for one subscriber, so it never enters the bus or another subscriber's stream.
func (b *eventBus) gapEvent(sessionID string, from, to uint64, lost int) Event {
	return b.gapEventRange(sessionID, lostRange{from: from, to: to, lost: lost})
}

func (b *eventBus) gapEventRange(sessionID string, r lostRange) Event {
	payload := map[string]any{"from": r.from, "to": r.to, "lost": r.lost}
	if r.reset {
		payload["reset"] = true
	}
	raw, _ := json.Marshal(payload)
	id, _ := newRunID()
	b.mu.Lock()
	runID := b.runs[sessionID]
	b.mu.Unlock()
	return Event{
		ID: id, SchemaVersion: 1, At: time.Now().UTC(), Type: gapEventType,
		SessionID: sessionID, RunID: runID, Data: raw, Sensitivity: "session", Reliability: "live",
		Seq: b.nextEventID.Add(1),
	}
}
