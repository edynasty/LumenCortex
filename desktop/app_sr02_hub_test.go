package main

import (
	"context"
	"sync"
	"testing"

	"github.com/edynasty/LumenCortex-Desktop/internal/backend"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// SR-02 B2: replacing a live Hub stream when the replacement SubscribeHubEvents fails must NOT
// leave the window with the previous healthy stream already killed and no active stream.
func TestSR02_StartHubEventsFailurePreservesExistingLiveStream(t *testing.T) {
	app := isolatedApp(t, `{"model": "test/a", "providers": {"test": {"models": {"a": {"modelID": "upstream-a"}}}}}`, nil)
	session, err := app.CreateSession("preserve live hub stream on failed replacement")
	if err != nil {
		t.Fatal(err)
	}

	var (
		mu        sync.Mutex
		delivered []backend.HubEventNotice
	)
	app.emitHubEvent = func(_ context.Context, notice backend.HubEventNotice) {
		mu.Lock()
		delivered = append(delivered, notice)
		mu.Unlock()
	}
	notices := func() []backend.HubEventNotice {
		mu.Lock()
		defer mu.Unlock()
		return append([]backend.HubEventNotice(nil), delivered...)
	}

	first, err := app.StartHubEvents(session.ID, "")
	if err != nil || first == 0 {
		t.Fatalf("first stream: %v %v", first, err)
	}
	waitFor(t, "first stream to open", func() bool {
		for _, n := range notices() {
			if n.Stream == first && n.Opened {
				return true
			}
		}
		return false
	})

	// Ask for a replacement that fails in SubscribeHubEvents (empty session id).
	if replaced, err := app.StartHubEvents("", ""); err == nil || replaced != 0 {
		t.Fatalf("invalid replacement unexpectedly succeeded: %d %v", replaced, err)
	}

	// The existing healthy stream must still be installed and still delivering notices!
	if !hubStreamRunning(app) {
		t.Fatal("failed StartHubEvents killed the existing healthy Hub stream before the replacement opened")
	}
	if _, err := app.backend.ControlHub(context.Background(), backend.HubCommand{
		SessionID: session.ID, CommandID: "still-alive-after-failed-replace", Verb: lcx.HubVerbAttach,
	}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "existing stream to still deliver after failed replacement", func() bool {
		for _, n := range notices() {
			if n.Stream == first && len(n.Events) > 0 {
				return true
			}
		}
		return false
	})
}

// SR-02 B2: a valid replacement still stops the old stream completely before the new stream emits its
// first notice, and concurrent StartHubEvents calls never leak a stream or deliver out of order.
func TestSR02_StartHubEventsAtomicReplacementAndNoOverlap(t *testing.T) {
	app := isolatedApp(t, `{"model": "test/a", "providers": {"test": {"models": {"a": {"modelID": "upstream-a"}}}}}`, nil)
	session, err := app.CreateSession("atomic replacement")
	if err != nil {
		t.Fatal(err)
	}
	var (
		mu        sync.Mutex
		delivered []backend.HubEventNotice
	)
	app.emitHubEvent = func(_ context.Context, notice backend.HubEventNotice) {
		mu.Lock()
		delivered = append(delivered, notice)
		mu.Unlock()
	}
	notices := func() []backend.HubEventNotice {
		mu.Lock()
		defer mu.Unlock()
		return append([]backend.HubEventNotice(nil), delivered...)
	}

	first, err := app.StartHubEvents(session.ID, "")
	if err != nil || first == 0 {
		t.Fatalf("first: %v %v", first, err)
	}
	waitFor(t, "first opened", func() bool {
		for _, n := range notices() {
			if n.Stream == first && n.Opened {
				return true
			}
		}
		return false
	})

	second, err := app.StartHubEvents(session.ID, "")
	if err != nil || second <= first {
		t.Fatalf("second: %v %v", second, err)
	}
	waitFor(t, "second opened", func() bool {
		for _, n := range notices() {
			if n.Stream == second && n.Opened {
				return true
			}
		}
		return false
	})
	if _, err := app.backend.ControlHub(context.Background(), backend.HubCommand{
		SessionID: session.ID, CommandID: "after-atomic-replace", Verb: lcx.HubVerbAttach,
	}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "second delivers attach", func() bool {
		for _, n := range notices() {
			if n.Stream == second && len(n.Events) > 0 {
				return true
			}
		}
		return false
	})

	secondSeen := false
	for _, n := range notices() {
		if n.Stream == second {
			secondSeen = true
		} else if secondSeen {
			t.Fatalf("old stream %d delivered after replacement stream %d: %+v", n.Stream, second, n)
		}
	}
}
