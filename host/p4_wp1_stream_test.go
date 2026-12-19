package host

import (
	"context"
	"encoding/json"
	"runtime"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
)

// awaitPoll spins with Gosched (never a sleep) until cond or the deadline; reports expiry.
func awaitPoll(deadline time.Duration, cond func() bool) bool {
	end := time.Now().Add(deadline)
	for time.Now().Before(end) {
		if cond() {
			return true
		}
		runtime.Gosched()
	}
	return cond()
}

// streamObserverLive resolves the terminal through the fixture engine and reports observer liveness.
func streamObserverLive(f *p4Fixture, terminalID, observerID string) bool {
	mgr, err := f.engine.HostTerminalManager("")
	if err != nil {
		return false
	}
	term, err := mgr.LookupAny(terminalID)
	if err != nil {
		return false
	}
	return term.ObserverLive(observerID)
}

func openOutputStream(t *testing.T, f *p4Fixture, ctx context.Context, target hostapi.TerminalRef) (hostapi.Stream, string) {
	t.Helper()
	stream, err := f.facade.OpenStream(ctx, f.cc(""), hostapi.MethodTerminalOutput, p4MustJSON(t, hostapi.TerminalOutputRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: target, Offset: "0",
	}))
	if err != nil {
		t.Fatalf("open stream: %v", err)
	}
	openRaw, err := stream.Recv(ctx)
	if err != nil {
		t.Fatalf("open frame: %v", err)
	}
	var openItem hostapi.TerminalOutputItem
	if err := json.Unmarshal(openRaw, &openItem); err != nil {
		t.Fatal(err)
	}
	if openItem.Kind != "open" || openItem.ObserverID == "" {
		t.Fatalf("open frame: %+v", openItem)
	}
	return stream, openItem.ObserverID
}

// TestP4WP1StreamFacadeCloseDrain proves the hard drain requirement: Facade.Close with an idle
// stream that NEVER received a single Recv synchronously closes the stream, detaches the observer
// and returns with zero frames delivered — and repeated concurrent Close calls all complete.
func TestP4WP1StreamFacadeCloseDrain(t *testing.T) {
	f := newP4Fixture(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	v := authStartTerminal(t, f, ctx, "cmd-drain-1")
	stream, observerID := openOutputStream(t, f, ctx, v.Target)
	_ = stream // intentionally never Recv'd again: the drain must not depend on a reader
	if !streamObserverLive(f, v.Target.TerminalID, observerID) {
		t.Fatal("observer not live before close")
	}
	done := make(chan struct{})
	go func() {
		f.facade.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Facade.Close did not drain within 10s")
	}
	if streamObserverLive(f, v.Target.TerminalID, observerID) {
		t.Fatal("observer survived facade close")
	}
	// Repeated concurrent Close calls all return without deadlock.
	conc := make(chan struct{}, 4)
	for i := 0; i < 4; i++ {
		go func() {
			f.facade.Close()
			conc <- struct{}{}
		}()
	}
	for i := 0; i < 4; i++ {
		select {
		case <-conc:
		case <-time.After(5 * time.Second):
			t.Fatal("concurrent Close stuck")
		}
	}
	// After close, no frame is ever delivered: Recv reports the end, never data.
	if _, err := stream.Recv(ctx); err == nil {
		t.Fatal("Recv after facade close delivered a frame")
	}
}

// TestP4WP1StreamAttachmentReleaseSelfClose proves the lifetime watcher closes the stream itself
// on attachment release without any Recv: the observer is detached and the next Recv fails.
func TestP4WP1StreamAttachmentReleaseSelfClose(t *testing.T) {
	f := newP4Fixture(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	v := authStartTerminal(t, f, ctx, "cmd-rel-1")
	stream, observerID := openOutputStream(t, f, ctx, v.Target)
	close(f.releaseCh)
	// No Recv needed: the watcher itself detaches the observer.
	if !awaitPoll(5*time.Second, func() bool {
		return !streamObserverLive(f, v.Target.TerminalID, observerID)
	}) {
		t.Fatal("observer still live after attachment release without any Recv")
	}
	if _, err := stream.Recv(ctx); err == nil {
		t.Fatal("Recv after release delivered a frame")
	}
}

// TestP4WP1StreamGrantReplacementSelfClose proves a grant replacement closes the stream without
// any Recv and no frame is delivered afterwards, even though output is pending in the ring.
func TestP4WP1StreamGrantReplacementSelfClose(t *testing.T) {
	f := newP4Fixture(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	v := authStartTerminal(t, f, ctx, "cmd-gr-1")
	stream, observerID := openOutputStream(t, f, ctx, v.Target)
	// Concurrent replacement: identical grant set still advances the generation.
	genBefore := f.gate.Generation()
	f.gate.SetGrants(hostapi.SupportedCapabilities())
	if f.gate.Generation() == genBefore {
		t.Fatal("SetGrants did not advance the generation")
	}
	if !awaitPoll(5*time.Second, func() bool {
		return !streamObserverLive(f, v.Target.TerminalID, observerID)
	}) {
		t.Fatal("observer survived grant replacement without any Recv")
	}
	if _, err := stream.Recv(ctx); err == nil {
		t.Fatal("frame delivered after grant replacement")
	}
}

// TestP4WP1StreamObserverForeignGeneration proves the observer binding: after a grant replacement
// the observer of the old generation cannot write even when presented with the correct controller
// generation — it is indistinguishable from absence.
func TestP4WP1StreamObserverForeignGeneration(t *testing.T) {
	f := newP4Fixture(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	v := authStartTerminal(t, f, ctx, "cmd-fg-1")
	// First generation: open stream, acquire, then rotate grants. The next admission captures the
	// new generation and the old observer no longer matches the binding.
	obs := authObserver(t, f, ctx, v.Target)
	ctl := authAcquire(t, f, ctx, "cmd-fg-2", v.Target, obs)
	f.gate.SetGrants(hostapi.SupportedCapabilities())
	_, err := f.facade.Call(ctx, f.cc("cmd-fg-3"), hostapi.MethodTerminalWrite, p4MustJSON(t, hostapi.TerminalWriteRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Target: v.Target,
		ObserverID: obs, ControllerGeneration: ctl.ControllerGeneration,
		InputSequence: "1", DataBase64: "eA==",
	}))
	if err == nil {
		t.Fatal("write with observer of the old grant generation succeeded")
	}
}

// TestP4WP1HeldDeliveryRevocation proves the delivery-hold barrier for BOTH stream types: a
// grant change cannot complete while a delivery hold is outstanding, and after the hold releases
// and revocation lands, no further hold is granted and no data frame is delivered.
func TestP4WP1HeldDeliveryRevocation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	openTerminalStream := func(t *testing.T, f *p4Fixture) hostapi.Stream {
		v := authStartTerminal(t, f, ctx, "cmd-holdterm")
		stream, _ := openOutputStream(t, f, ctx, v.Target)
		return stream
	}
	openLSPStream := func(t *testing.T, f *p4Fixture) hostapi.Stream {
		raw, err := f.facade.Call(ctx, f.cc("cmd-holdlsp"), hostapi.MethodLSPStart, p4MustJSON(t, hostapi.LSPStartRequest{
			Scope: f.scope(), AttachmentID: f.attachment, Language: "go",
		}))
		if err != nil {
			t.Fatalf("lsp start: %v", err)
		}
		var srv hostapi.LSPServerView
		if err := json.Unmarshal(raw, &srv); err != nil {
			t.Fatal(err)
		}
		stream, err := f.facade.OpenStream(ctx, f.cc(""), hostapi.MethodLSPWatch, p4MustJSON(t, hostapi.LSPWatchRequest{
			Scope: f.scope(), AttachmentID: f.attachment, Target: *srv.Target,
		}))
		if err != nil {
			t.Fatalf("watch: %v", err)
		}
		if _, err := stream.Recv(ctx); err != nil {
			t.Fatalf("open frame: %v", err)
		}
		return stream
	}

	cases := []struct {
		name    string
		fixture func(t *testing.T) *p4Fixture
		open    func(t *testing.T, f *p4Fixture) hostapi.Stream
	}{
		{"terminal output", func(t *testing.T) *p4Fixture { return newP4Fixture(t, true) }, openTerminalStream},
		{"lsp watch", func(t *testing.T) *p4Fixture { return newP4LSPFixture(t) }, openLSPStream},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := tc.fixture(t)
			stream := tc.open(t, f)
			hold, ok := stream.(interface {
				HoldDelivery(context.Context) (func(), error)
			})
			if !ok {
				t.Fatal("stream lacks HoldDelivery")
			}
			unlock, err := hold.HoldDelivery(ctx)
			if err != nil {
				t.Fatalf("initial hold: %v", err)
			}
			gen := f.gate.Generation()
			done := make(chan struct{})
			go func() {
				f.gate.SetGrants([]string{})
				close(done)
			}()
			// While the hold is outstanding the revocation cannot COMPLETE: the generation counter
			// itself advances immediately by design, but the SetGrants call must stay blocked in
			// the drain until every hold of the superseded generation releases.
			if !awaitPoll(2*time.Second, func() bool { return f.gate.Generation() != gen }) {
				t.Fatal("generation never advanced — SetGrants did not even begin")
			}
			select {
			case <-done:
				t.Fatal("grant change completed under a held delivery")
			default:
			}
			unlock()
			// After release the revocation lands.
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("grant change never completed after hold release")
			}
			// No further hold is granted under the revoked generation.
			if release2, err := hold.HoldDelivery(ctx); err == nil {
				release2()
				t.Fatal("hold granted after revocation")
			}
			// No frame of any shape is delivered after revocation: the receive must error out
			// under a live (non-expired) probe context — a deadline hit is a false green.
			rctx, rcancel := context.WithTimeout(context.Background(), 5*time.Second)
			frame, err := stream.Recv(rctx)
			if rctx.Err() != nil {
				t.Fatal("post-revocation probe context expired — revocation never landed")
			}
			rcancel()
			if err == nil {
				t.Fatalf("recv succeeded after revocation: %d bytes", len(frame))
			}
			if len(frame) > 0 {
				t.Fatalf("frame bytes delivered after revocation: %d", len(frame))
			}
		})
	}
}
