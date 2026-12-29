package host

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
)

func TestReplyStreamPreservesFailureBeforeClosing(t *testing.T) {
	gate := NewGrantGate(nil, nil)
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tt := range []struct {
		name string
		ctx  context.Context
		err  error
		want hostapi.Code
	}{
		{"fenced", t.Context(), session.ErrFenced, hostapi.CodePermissionDenied},
		{"storage", t.Context(), sql.ErrConnDone, hostapi.CodeInternal},
		{"caller cancelled", cancelled, sql.ErrConnDone, hostapi.CodeCancelled},
	} {
		streamCtx, release := context.WithCancel(t.Context())
		s := replyStream{h: &WorkspaceFacade{}, gate: gate, generation: gate.Generation(), ctx: streamCtx, release: release}
		err := s.ended(tt.ctx, tt.err)
		if hostapi.CodeOf(err) != tt.want || streamCtx.Err() == nil {
			t.Errorf("%s: got %v, want %s and a closed stream", tt.name, err, tt.want)
		}
	}
}

// A client that never pulls again holds nothing in Core: the reader is let go as soon as the opening
// context ends, the grant is replaced or the facade closes.
func TestReplyStreamLetsGoOfItsReaderWithoutAPull(t *testing.T) {
	f := newLinearFixture(t)
	scope := hostapi.Scope{WorkspaceID: f.h.WorkspaceID(), SessionID: f.session("quiet")}
	raw, err := json.Marshal(hostapi.WatchReplyRequest{Scope: scope})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.h.Call(t.Context(), hostapi.MethodHandshake, json.RawMessage(`{"hostApi":"1.11","clientName":"idle"}`)); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name string
		end  func(cancel context.CancelFunc)
	}{
		{"opening context", func(cancel context.CancelFunc) { cancel() }},
		{"grant", func(context.CancelFunc) { f.h.SetGrants(hostapi.SupportedCapabilities()) }},
		{"facade", func(context.CancelFunc) { _ = f.h.Close() }},
	} {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		opened, err := f.h.Stream(ctx, hostapi.MethodWatchReply, raw)
		if err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		stream := opened.(*replyStream)
		released := make(chan struct{})
		release := stream.release
		stream.release = func() { release(); close(released) }
		tt.end(cancel)
		select {
		case <-released:
		case <-time.After(linearBound):
			t.Errorf("%s: the reader stayed", tt.name)
		}
		if item, err := stream.Recv(t.Context()); err == nil {
			t.Errorf("%s: delivered %s afterwards", tt.name, item)
		}
	}
}
