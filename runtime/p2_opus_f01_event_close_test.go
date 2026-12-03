package runtime

// P2INC-OPUS-F01 regression: the loss-tracking event queue must survive Close / unsubscribe while
// events are still queued. Before the fix closeSub closed notify and the next pop called
// signalLocked, sending on the closed channel ("send on closed channel" panic). These tests never
// recover() inside production code; the unit test recovers only to report the failure readably.

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Unit reproducer (original Opus probe N1.unit): 3 queued events, unsubscribe, drain.
func TestP2OpusF01PopAfterCloseDrainsQueuedEventsWithoutPanic(t *testing.T) {
	engine := openTestEngine(t)
	h := newTestSession(t, engine, "f01-unit")
	sub, unsub := engine.events.subscribeLossQueue(4, h.ID, "f01.unit")
	for i := 0; i < 3; i++ {
		engine.events.publish("f01.unit", h.ID, map[string]any{"i": i})
	}
	unsub()
	unsub() // double unsubscribe must be a no-op (no double close)
	var panicked any
	popped := 0
	func() {
		defer func() { panicked = recover() }()
		for {
			_, _, ok := sub.pop(context.Background())
			if !ok {
				return
			}
			popped++
		}
	}()
	if panicked != nil {
		t.Fatalf("pop panicked after close with queued items: %v", panicked)
	}
	// Drain contract: events queued before the close are still delivered, then the stream ends.
	if popped != 3 {
		t.Fatalf("popped %d queued events after close, want 3 (queue must drain, not be discarded)", popped)
	}
	// Bus close after unsubscribe: no double close of the subscriber.
	engine.events.close()
	if _, _, ok := sub.pop(context.Background()); ok {
		t.Fatal("pop after drain+close returned an event")
	}
}

// A blocked pop (empty queue) must wake and end when the subscriber is closed.
func TestP2OpusF01BlockedPopWakesOnClose(t *testing.T) {
	engine := openTestEngine(t)
	h := newTestSession(t, engine, "f01-wake")
	sub, unsub := engine.events.subscribeLossQueue(2, h.ID, "")
	done := make(chan bool, 2)
	for i := 0; i < 2; i++ { // two concurrent poppers: both must observe the close
		go func() {
			_, _, ok := sub.pop(context.Background())
			done <- ok
		}()
	}
	time.Sleep(20 * time.Millisecond)
	unsub()
	for i := 0; i < 2; i++ {
		select {
		case ok := <-done:
			if ok {
				t.Fatal("blocked pop returned an event after close of an empty queue")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("blocked pop did not wake on close")
		}
	}
}

const p2OpusF01ChildEnv = "LC_P2_OPUS_F01_E2E_CHILD"

// Child body (original Opus probe N1.e2e): a slow reader of the public filtered stream while
// Engine.Close runs with a full output channel and a full source queue.
func TestP2OpusF01EngineCloseSlowReaderChild(t *testing.T) {
	if os.Getenv(p2OpusF01ChildEnv) != "1" {
		t.Skip("child body; driven by TestP2OpusF01EngineCloseSlowReaderProcess")
	}
	engine := openTestEngine(t)
	h := newTestSession(t, engine, "f01-e2e")
	out, stop, err := engine.SubscribeRuntimeEventsFiltered(context.Background(), h.ID, "f01.e2e", 4)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	for i := 0; i < 12; i++ {
		engine.events.publish("f01.e2e", h.ID, map[string]any{"i": i})
	}
	time.Sleep(200 * time.Millisecond) // output (4) and queue (4) full, consumer blocked on send
	if err := engine.Close(); err != nil {
		t.Logf("close: %v", err)
	}
	timeout := time.After(5 * time.Second)
	for {
		select {
		case _, ok := <-out:
			if !ok {
				return
			}
		case <-timeout:
			t.Fatal("stream did not end after Engine.Close")
		}
	}
}

// Real child process: an unrecovered goroutine panic aborts the whole binary, so the e2e path is
// observed from outside.
func TestP2OpusF01EngineCloseSlowReaderProcess(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run", "^TestP2OpusF01EngineCloseSlowReaderChild$", "-test.v", "-test.count=1")
	cmd.Env = append(os.Environ(), p2OpusF01ChildEnv+"=1")
	outB, err := cmd.CombinedOutput()
	out := string(outB)
	if strings.Contains(out, "send on closed channel") || strings.Contains(out, "close of closed channel") {
		t.Fatalf("child panicked:\n%s", out)
	}
	if err != nil {
		t.Fatalf("child failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "--- PASS: TestP2OpusF01EngineCloseSlowReaderChild") {
		t.Fatalf("child did not run its body:\n%s", out)
	}
}

// Concurrent publishers, slow consumers, unsubscribe and bus close racing each other. Every
// subscriber must end without panic; each consumer sees strictly increasing Seq (publish is
// serialized by writeMu, so multi-publisher order is the Seq order, see O08) and every lost
// delivery is accounted for in a gap before the next delivery.
func TestP2OpusF01ConcurrentCloseUnsubscribePopPublish(t *testing.T) {
	for round := 0; round < 20; round++ {
		engine := openTestEngine(t)
		h := newTestSession(t, engine, "f01-concurrent")
		const subs = 6
		const publishers = 4
		const perPublisher = 150
		type subState struct {
			sub   *subscriber
			unsub func()
		}
		states := make([]subState, subs)
		for i := range states {
			s, u := engine.events.subscribeLossQueue(1+i%3, h.ID, "")
			states[i] = subState{s, u}
		}
		var wg sync.WaitGroup
		var delivered, lost atomic.Int64
		var violations atomic.Int64
		for i := range states {
			st := states[i]
			wg.Add(1)
			go func(slow bool) {
				defer wg.Done()
				var last uint64
				for {
					ev, gaps, ok := st.sub.pop(context.Background())
					if !ok {
						return
					}
					for _, g := range gaps {
						if g.maxSeq >= ev.Seq {
							violations.Add(1)
						}
						lost.Add(int64(g.lost))
					}
					if ev.Seq <= last {
						violations.Add(1)
					}
					last = ev.Seq
					delivered.Add(1)
					if slow {
						time.Sleep(50 * time.Microsecond)
					}
				}
			}(i%2 == 0)
		}
		var pubWG sync.WaitGroup
		for p := 0; p < publishers; p++ {
			pubWG.Add(1)
			go func(p int) {
				defer pubWG.Done()
				for i := 0; i < perPublisher; i++ {
					engine.events.publish("f01.stress", h.ID, map[string]any{"p": p, "i": i})
				}
			}(p)
		}
		// Unsubscribe half while publishers run, then close the bus (Engine.Close path).
		go func() {
			for i := 0; i < subs; i += 2 {
				states[i].unsub()
			}
		}()
		pubWG.Wait()
		engine.events.close()
		for i := range states {
			states[i].unsub() // idempotent after bus close
		}
		waitDone := make(chan struct{})
		go func() { wg.Wait(); close(waitDone) }()
		select {
		case <-waitDone:
		case <-time.After(10 * time.Second):
			t.Fatalf("round %d: consumers did not finish after close", round)
		}
		if v := violations.Load(); v != 0 {
			t.Fatalf("round %d: %d ordering/gap violations", round, v)
		}
		if delivered.Load() == 0 {
			t.Fatalf("round %d: nothing delivered", round)
		}
	}
}
