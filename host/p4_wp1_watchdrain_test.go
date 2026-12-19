package host

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
)

// TestP4WP1LSPWatchDrain proves the watch stream lifecycle obligations: an idle watch with no
// Recv is cleaned up by grant replacement and by attachment release — references are actually
// released (an explicit Stop of the exact generation then succeeds) and no frames pend delivery.
func TestP4WP1LSPWatchDrain(t *testing.T) {
	f := newP4LSPFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	startRaw, err := f.facade.Call(ctx, f.cc("cmd-wd-start"), hostapi.MethodLSPStart, p4MustJSON(t, hostapi.LSPStartRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Language: "go",
	}))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	var server hostapi.LSPServerView
	if err := json.Unmarshal(startRaw, &server); err != nil {
		t.Fatal(err)
	}
	target := *server.Target

	cases := []struct {
		name           string
		breakAuthority func(f *p4Fixture)
	}{
		{"grant replacement", func(f *p4Fixture) { f.gate.SetGrants(hostapi.SupportedCapabilities()) }},
		{"attachment release", func(f *p4Fixture) { close(f.releaseCh) }},
		{"facade close", func(f *p4Fixture) { f.facade.Close() }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := newP4LSPFixture(t)
			cx, cancel2 := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel2()
			raw, err := fx.facade.Call(cx, fx.cc("cmd-wds"), hostapi.MethodLSPStart, p4MustJSON(t, hostapi.LSPStartRequest{
				Scope: fx.scope(), AttachmentID: fx.attachment, Language: "go",
			}))
			if err != nil {
				t.Fatalf("start: %v", err)
			}
			var srv hostapi.LSPServerView
			if err := json.Unmarshal(raw, &srv); err != nil {
				t.Fatal(err)
			}
			tgt := *srv.Target
			stream, err := fx.facade.OpenStream(cx, fx.cc(""), hostapi.MethodLSPWatch, p4MustJSON(t, hostapi.LSPWatchRequest{
				Scope: fx.scope(), AttachmentID: fx.attachment, Target: tgt,
			}))
			if err != nil {
				t.Fatalf("watch: %v", err)
			}
			// Intentionally no Recv beyond the open frame.
			if _, err := stream.Recv(cx); err != nil {
				t.Fatalf("open frame: %v", err)
			}
			tc.breakAuthority(fx)
			// The watcher self-closes: the counted reference is released without any further Recv,
			// so an exact-generation Stop is no longer busy-blocked by the watch.
			svc, _, err := fx.engine.HostLSPService(cx, "")
			if err != nil {
				t.Fatal(err)
			}
			// The drain is proven when Stop succeeds: while the watch holds its counted reference
			// Stop is busy-refused, so success is only possible after real release.
			var stopped bool
			var stopErr error
			ok := awaitPoll(8*time.Second, func() bool {
				stopped, stopErr = svc.Stop(cx, tgt.Language, parseP4Pos(tgt.Generation))
				return stopErr == nil
			})
			if !ok {
				t.Fatalf("stop after watch drain: %v", stopErr)
			}
			if !stopped {
				t.Fatal("stop reported not-stopped")
			}
			if _, err := stream.Recv(cx); err == nil {
				t.Fatal("frame delivered after authority loss")
			}
		})
	}
	_ = target
}
