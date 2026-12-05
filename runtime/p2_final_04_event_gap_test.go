package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"
)

// Inherited verbatim from Sol cross-review probe (SOL-P2-F04 / P2-FINAL-04):
// The same event payload, viewed by overlapping subscriptions, must produce
// subscriber-local gaps and agree with same-filter durable replay after reconnect.
func TestSolGapReplayAcrossConcurrentSubscribers(t *testing.T) {
	e := openTestEngine(t)
	ctx := context.Background()
	h := newTestSession(t, e, "independent event accounting")
	const marker = "sol.gap.match"
	slow, sub, stopSlow := e.events.subscribeSessionLossFiltered(1, h.ID, marker)
	defer stopSlow()
	fast, fastSub, stopFast := e.events.subscribeSessionLossFiltered(64, h.ID, "")
	defer stopFast()
	var published []Event
	send := func(kind string) Event {
		ev := e.events.publish(kind, h.ID, nil)
		if ev.Cursor == 0 {
			t.Fatal("no durable cursor")
		}
		published = append(published, ev)
		return ev
	}
	for i := 0; i < 3; i++ {
		send(marker)
		send("sol.gap.excluded")
		send(marker)
		send("sol.gap.excluded")
		send(marker)
	}
	// First read observes only the last match; issue another separate overflow before
	// accounting for that already-delivered event.
	previous := <-slow
	first, firstLast := published[0], published[len(published)-3]
	missing := send(marker)
	send("sol.gap.excluded")
	next := send(marker)
	gaps := e.events.takeLostBefore(sub, previous.Seq)
	if len(gaps) != 1 || gaps[0].from != first.Cursor || gaps[0].to != firstLast.Cursor || gaps[0].lost != 8 {
		t.Fatalf("first gap = %+v, previous=%d", gaps, previous.Cursor)
	}
	after := <-slow
	gaps = e.events.takeLostBefore(sub, after.Seq)
	if after.Cursor != next.Cursor || len(gaps) != 1 || gaps[0].from != missing.Cursor || gaps[0].to != missing.Cursor || gaps[0].lost != 1 {
		t.Fatalf("later gap = %+v, after=%d", gaps, after.Cursor)
	}
	for _, want := range published {
		got := <-fast
		if got.Cursor != want.Cursor || len(e.events.takeLostBefore(fastSub, got.Seq)) != 0 {
			t.Fatalf("fast subscriber changed at %d", want.Cursor)
		}
	}
	stopSlow()
	page, err := e.ResumeRuntimeEvents(ctx, RuntimeEventQuery{SessionID: h.ID, Type: marker, After: previous.Cursor, Limit: 64})
	if err != nil || len(page.Events) != 2 || page.Events[0].Cursor != missing.Cursor || page.Events[1].Cursor != next.Cursor {
		t.Fatalf("reconnect replay: %+v, %v", page, err)
	}
}

// TestP2Final04LinearizableGapQueueAndBoundedReset verifies:
//  1. Single-mutex linearizable loss queue eliminates the Opus/Sol buffer=2 overflow/pop window
//     structurally across buffer sizes 1, 2, and 4.
//  2. Durable-ordinal contiguity prevents coalescing across any delivered event even when a caller
//     reads directly from a channel between overflows.
//  3. Exceeding maxSubscriberLostRanges transitions cleanly to explicit cursor-reset mode
//     (reset=true, lost=0) instead of fabricating an inaccurate exact span across delivered events.
//  4. High-concurrency multi-subscriber stress + SubscribeRuntimeEventsFiltered + durable replay
//     under -race never emits a gap covering a delivered cursor or miscounts lost events.
func TestP2Final04LinearizableGapQueueAndBoundedReset(t *testing.T) {
	t.Run("LinearizableQueueBuffer2EliminatesOpusOverflowWindow", func(t *testing.T) {
		engine := openTestEngine(t)
		ctx := context.Background()
		h := newTestSession(t, engine, "p2-final-04-buf2")
		pub := func(n int) Event {
			return engine.events.publish("p2.gap.marker", h.ID, map[string]any{"n": n})
		}

		// Run 200 concurrent iterations of the exact Opus buffer=2 scenario:
		// x, a, b fill queue [a,b] with lost=[x]; then consumer pop() races publish(c).
		// Under single-mutex linearization, ONLY two valid linearizations exist:
		//   L1: pop() first -> delivers a with gap [x..x, lost=1], then b, c with no gaps.
		//   L2: publish(c) first -> evicts a, pop() delivers b with gap [x..a, lost=2], then c with no gaps.
		for iter := 0; iter < 200; iter++ {
			sub, unsub := engine.events.subscribeLossQueue(2, h.ID, "p2.gap.marker")
			x, a, b := pub(iter*4+1), pub(iter*4+2), pub(iter*4+3)
			var (
				c         Event
				firstEv   Event
				firstGaps []lostRange
				firstOK   bool
				wg        sync.WaitGroup
			)
			startCh := make(chan struct{})
			wg.Add(2)
			go func() {
				defer wg.Done()
				<-startCh
				c = pub(iter*4 + 4)
			}()
			go func() {
				defer wg.Done()
				<-startCh
				firstEv, firstGaps, firstOK = sub.pop(ctx)
			}()
			close(startCh)
			wg.Wait()

			if !firstOK {
				unsub()
				t.Fatalf("iter %d: first pop returned ok=false", iter)
			}
			// Drain remaining queued items.
			var delivered []Event
			var allGaps []lostRange
			delivered = append(delivered, firstEv)
			allGaps = append(allGaps, firstGaps...)
			for {
				sub.mu.Lock()
				empty := len(sub.buf) == 0
				sub.mu.Unlock()
				if empty {
					break
				}
				ev, gs, ok := sub.pop(ctx)
				if !ok {
					break
				}
				delivered = append(delivered, ev)
				allGaps = append(allGaps, gs...)
			}
			unsub()

			switch firstEv.Cursor {
			case a.Cursor:
				// Linearization 1: pop() won before publish(c).
				if len(firstGaps) != 1 || firstGaps[0].from != x.Cursor || firstGaps[0].to != x.Cursor || firstGaps[0].lost != 1 {
					t.Fatalf("iter %d (L1 pop-before-c): firstGaps=%+v, want [%d..%d] lost=1", iter, firstGaps, x.Cursor, x.Cursor)
				}
				if len(delivered) != 3 || delivered[1].Cursor != b.Cursor || delivered[2].Cursor != c.Cursor {
					t.Fatalf("iter %d (L1): delivered=%+v, want [a,b,c]", iter, delivered)
				}
				if len(allGaps) != 1 {
					t.Fatalf("iter %d (L1): unexpected extra gaps=%+v", iter, allGaps)
				}
			case b.Cursor:
				// Linearization 2: publish(c) won before pop().
				if len(firstGaps) != 1 || firstGaps[0].from != x.Cursor || firstGaps[0].to != a.Cursor || firstGaps[0].lost != 2 {
					t.Fatalf("iter %d (L2 c-before-pop): firstGaps=%+v, want [%d..%d] lost=2", iter, firstGaps, x.Cursor, a.Cursor)
				}
				if len(delivered) != 2 || delivered[1].Cursor != c.Cursor {
					t.Fatalf("iter %d (L2): delivered=%+v, want [b,c]", iter, delivered)
				}
				if len(allGaps) != 1 {
					t.Fatalf("iter %d (L2): unexpected extra gaps=%+v", iter, allGaps)
				}
			default:
				t.Fatalf("iter %d: unexpected first delivered cursor=%d (a=%d b=%d c=%d)", iter, firstEv.Cursor, a.Cursor, b.Cursor, c.Cursor)
			}
			// Invariant check: NO gap range may ever cover any delivered cursor!
			for _, g := range allGaps {
				for _, d := range delivered {
					if d.Cursor >= g.from && d.Cursor <= g.to {
						t.Fatalf("iter %d: gap %+v covered delivered cursor %d", iter, g, d.Cursor)
					}
				}
			}
		}
	})

	t.Run("DurableOrdinalContiguityPreventsMergeAcrossDeliveredInBuffer1And2And4", func(t *testing.T) {
		for _, bufSize := range []int{1, 2, 4} {
			t.Run(fmt.Sprintf("buffer=%d", bufSize), func(t *testing.T) {
				engine := openTestEngine(t)
				ctx := context.Background()
				h := newTestSession(t, engine, fmt.Sprintf("buf-%d", bufSize))
				sub, unsub := engine.events.subscribeLossQueue(bufSize, h.ID, "p2.ord")
				defer unsub()

				// Publish bufSize+2 events -> drops 2 oldest, leaves newest bufSize in queue.
				var sent []Event
				for i := 0; i < bufSize+2; i++ {
					sent = append(sent, engine.events.publish("p2.ord", h.ID, map[string]any{"i": i}))
				}
				ev1, g1, ok := sub.pop(ctx)
				if !ok || ev1.Cursor != sent[2].Cursor {
					t.Fatalf("ev1=%+v ok=%v, want cursor=%d", ev1, ok, sent[2].Cursor)
				}
				if len(g1) != 1 || g1[0].from != sent[0].Cursor || g1[0].to != sent[1].Cursor || g1[0].lost != 2 || g1[0].reset {
					t.Fatalf("g1=%+v, want exact [%d..%d] lost=2", g1, sent[0].Cursor, sent[1].Cursor)
				}
				// Trigger a second independent overflow right after ev1 was popped.
				var sent2 []Event
				for i := 0; i < bufSize+2; i++ {
					sent2 = append(sent2, engine.events.publish("p2.ord", h.ID, map[string]any{"j": i}))
				}
				ev2, g2, ok := sub.pop(ctx)
				if !ok {
					t.Fatal("ev2 pop failed")
				}
				if len(g2) != 1 || g2[0].reset || g2[0].from <= ev1.Cursor || g2[0].to >= ev2.Cursor {
					t.Fatalf("g2=%+v must lie strictly between ev1=%d and ev2=%d", g2, ev1.Cursor, ev2.Cursor)
				}
				// Exact durable count check in [g2.from, g2.to].
				page, err := engine.ResumeRuntimeEvents(ctx, RuntimeEventQuery{SessionID: h.ID, Type: "p2.ord", After: g2[0].from - 1, Limit: 64})
				if err != nil {
					t.Fatal(err)
				}
				inRange := 0
				for _, pe := range page.Events {
					if pe.Cursor >= g2[0].from && pe.Cursor <= g2[0].to {
						inRange++
					}
				}
				if inRange != g2[0].lost {
					t.Fatalf("g2.lost=%d, durable count in [%d..%d]=%d", g2[0].lost, g2[0].from, g2[0].to, inRange)
				}
			})
		}
	})

	t.Run("MetadataCapTransitionsToExplicitCursorResetWithoutFakeExactCount", func(t *testing.T) {
		engine := openTestEngine(t)
		h := newTestSession(t, engine, "reset-cap")
		ch, sub, unsub := engine.events.subscribeSessionLossFiltered(1, h.ID, "p2.reset")
		defer unsub()
		// Configure a small exact-range cap to deterministically test the metadata bound.
		sub.mu.Lock()
		sub.maxLostRanges = 3
		sub.mu.Unlock()

		// Create 4 disjoint overflows separated by consumer pops WITHOUT calling takeLostBefore yet:
		// ranges 1, 2, 3 fit in exact mode; range 4 exceeds cap=3 and MUST switch to explicit reset!
		var popped []Event
		for round := 0; round < 4; round++ {
			engine.events.publish("p2.reset", h.ID, map[string]any{"r": round, "k": 1})
			engine.events.publish("p2.reset", h.ID, map[string]any{"r": round, "k": 2}) // drops k=1
			popped = append(popped, <-ch)
		}
		lastEv := engine.events.publish("p2.reset", h.ID, map[string]any{"r": 99})
		gaps := engine.events.takeLostBefore(sub, lastEv.Seq)
		if len(gaps) != 1 || !gaps[0].reset || gaps[0].lost != 0 {
			t.Fatalf("exceeding maxLostRanges must emit single explicit reset gap (reset=true, lost=0), got %+v", gaps)
		}
		// Verify gapEventRange serializes explicit "reset": true in hub.events.gap payload.
		gapEv := engine.events.gapEventRange(h.ID, gaps[0])
		var decoded struct {
			From  uint64 `json:"from"`
			To    uint64 `json:"to"`
			Lost  int    `json:"lost"`
			Reset bool   `json:"reset"`
		}
		if err := json.Unmarshal(gapEv.Data, &decoded); err != nil {
			t.Fatal(err)
		}
		if !decoded.Reset || decoded.Lost != 0 {
			t.Fatalf("gapEventRange reset payload = %+v, want reset=true lost=0", decoded)
		}
		_ = popped
	})

	t.Run("ConcurrentPublishPopCloseAndFilteredSubscribeInvariantsUnderRace", func(t *testing.T) {
		engine := openTestEngine(t)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		h := newTestSession(t, engine, "race-invariants")

		const (
			matchType   = "p2.race.match"
			ignoredType = "p2.race.other"
			totalMatch  = 120
		)
		streamSlow, unsubSlow, err := engine.SubscribeRuntimeEventsFiltered(ctx, h.ID, matchType, 2)
		if err != nil {
			t.Fatal(err)
		}
		defer unsubSlow()
		streamFast, unsubFast, err := engine.SubscribeRuntimeEventsFiltered(ctx, h.ID, matchType, 256)
		if err != nil {
			t.Fatal(err)
		}
		defer unsubFast()

		// Producer publishes alternating matched and excluded events concurrently while slow consumer
		// deliberately pauses to trigger real multi-overflow interleavings.
		prodDone := make(chan struct{})
		go func() {
			defer close(prodDone)
			for i := 0; i < totalMatch; i++ {
				engine.events.publish(ignoredType, h.ID, map[string]any{"i": i})
				engine.events.publish(matchType, h.ID, map[string]any{"i": i})
				if i%7 == 0 {
					time.Sleep(time.Millisecond)
				}
			}
		}()

		type gapRec struct {
			From  uint64 `json:"from"`
			To    uint64 `json:"to"`
			Lost  int    `json:"lost"`
			Reset bool   `json:"reset"`
		}
		var (
			slowDelivered = map[uint64]bool{}
			slowGaps      []gapRec
			lastCursor    uint64
			pendingGap    *gapRec
			wg            sync.WaitGroup
		)
		wg.Add(2)
		go func() {
			defer wg.Done()
			for {
				select {
				case ev, ok := <-streamSlow:
					if !ok {
						return
					}
					if ev.Type == gapEventType {
						var g gapRec
						if err := json.Unmarshal(ev.Data, &g); err != nil {
							t.Errorf("unmarshal gap: %v", err)
							return
						}
						if !g.Reset && lastCursor > 0 && g.From <= lastCursor {
							t.Errorf("exact gap %+v starts at/before already-delivered cursor %d", g, lastCursor)
						}
						slowGaps = append(slowGaps, g)
						cp := g
						pendingGap = &cp
						continue
					}
					if ev.Type != matchType {
						t.Errorf("filtered stream delivered excluded type %q", ev.Type)
					}
					if pendingGap != nil && !pendingGap.Reset && ev.Cursor <= pendingGap.To {
						t.Errorf("delivered cursor %d is not strictly after preceding gap.To %d", ev.Cursor, pendingGap.To)
					}
					pendingGap = nil
					if ev.Cursor <= lastCursor {
						t.Errorf("cursor regressed: %d <= %d", ev.Cursor, lastCursor)
					}
					lastCursor = ev.Cursor
					slowDelivered[ev.Cursor] = true
					time.Sleep(2 * time.Millisecond)
				case <-prodDone:
					// Drain any buffered items once producer finishes.
					for {
						select {
						case ev, ok := <-streamSlow:
							if !ok {
								return
							}
							if ev.Type == gapEventType {
								var g gapRec
								_ = json.Unmarshal(ev.Data, &g)
								slowGaps = append(slowGaps, g)
							} else if ev.Cursor > 0 {
								slowDelivered[ev.Cursor] = true
							}
						case <-time.After(80 * time.Millisecond):
							return
						}
					}
				}
			}
		}()

		fastCount := 0
		go func() {
			defer wg.Done()
			for fastCount < totalMatch {
				select {
				case ev, ok := <-streamFast:
					if !ok {
						return
					}
					if ev.Type == gapEventType {
						t.Errorf("fast subscriber (buf=256) saw unexpected gap for %d events", totalMatch)
						return
					}
					fastCount++
				case <-ctx.Done():
					return
				}
			}
		}()
		wg.Wait()

		if fastCount != totalMatch {
			t.Fatalf("fast subscriber got %d events, want %d", fastCount, totalMatch)
		}
		// Verify ZERO exact gap in slowGaps overlaps ANY delivered cursor in slowDelivered, and that
		// every exact gap's lost count matches durable history for the same filter.
		page, err := engine.ResumeRuntimeEvents(ctx, RuntimeEventQuery{SessionID: h.ID, Type: matchType, After: 0, Limit: 256})
		if err != nil || len(page.Events) != totalMatch {
			t.Fatalf("durable replay: len=%d err=%v, want %d", len(page.Events), err, totalMatch)
		}
		for _, g := range slowGaps {
			if g.Reset {
				continue
			}
			for cur := range slowDelivered {
				if cur >= g.From && cur <= g.To {
					t.Fatalf("exact gap %+v overlapped delivered cursor %d", g, cur)
				}
			}
			count := 0
			for _, pe := range page.Events {
				if pe.Cursor >= g.From && pe.Cursor <= g.To {
					count++
				}
			}
			if count != g.Lost {
				t.Fatalf("exact gap %+v reported lost=%d, durable matching count=%d", g, g.Lost, count)
			}
		}
	})
}
