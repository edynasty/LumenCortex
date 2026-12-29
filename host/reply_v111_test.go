package host_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
	"github.com/edynasty/LumenCortex/protocol"
)

// The stream shows an answer while the model writes it and ends it with the row message views serve;
// a client that was behind has a prefix of that row.
func TestReplyWatchEndsWithTheStoredRow(t *testing.T) {
	seen := make(chan struct{})
	h := newHarness(t, &scripted{fn: func(ctx context.Context, _ int64, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		req.OnDelta(protocol.StreamDelta{Text: "first "})
		select {
		case <-seen: // the client read it before the answer was complete
		case <-ctx.Done():
			return protocol.ProviderResponse{}, ctx.Err()
		}
		req.OnDelta(protocol.StreamDelta{Text: "second"})
		return protocol.ProviderResponse{Message: protocol.Message{Content: "first second"}, FinishReason: "stop"}, nil
	}}, harnessOptions{})
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	id := h.session("stream").SessionID
	watch := must[*hostclient.ReplyWatch](t)(h.client.WatchReply(ctx, hostapi.WatchReplyRequest{Scope: h.client.Session(id)}))
	defer watch.Close()
	if item, err := watch.Next(ctx); err != nil || item != (hostapi.ReplyItem{Kind: hostapi.ReplyOpen}) {
		t.Fatalf("first item %+v %v", item, err)
	}
	receipt := must[hostapi.CommandReceipt](t)(h.start(id, "live"))
	text, attempt := "", int64(0)
	for {
		item, err := watch.Next(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if item.Kind == hostapi.ReplyStored {
			page := must[hostapi.MessageViewsPage](t)(h.client.MessageViews(ctx, hostapi.MessageViewsRequest{Scope: h.client.Session(id), Limit: 1}))
			if item.Attempt != attempt || len(page.Messages) != 1 || page.Messages[0].Seq != item.Seq || page.Messages[0].Text != "first second" || !strings.HasPrefix(page.Messages[0].Text, text) {
				t.Fatalf("live %q ended with %+v, transcript %+v", text, item, page.Messages)
			}
			break
		}
		if item.Kind != hostapi.ReplyAppend {
			t.Fatalf("unexpected item %+v", item)
		}
		if text += item.Text; text == "first " {
			close(seen)
		}
		attempt = item.Attempt
	}
	h.settle(receipt)
}

// The stream is a grant of its own and ends, quiet or not, when that grant is replaced.
func TestReplyWatchNeedsItsGrant(t *testing.T) {
	h := newHarness(t, nil, harnessOptions{})
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	scope := h.client.Session(h.session("quiet").SessionID)
	for name, bad := range map[string]hostapi.Scope{"no session": h.client.Workspace(), "unknown session": h.client.Session("missing"), "other workspace": {WorkspaceID: "ws_other", SessionID: scope.SessionID}} {
		if _, err := h.client.WatchReply(ctx, hostapi.WatchReplyRequest{Scope: bad}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	watch := must[*hostclient.ReplyWatch](t)(h.client.WatchReply(ctx, hostapi.WatchReplyRequest{Scope: scope}))
	defer watch.Close()
	if _, err := watch.Next(ctx); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { _, err := watch.Next(ctx); ended <- err }()
	h.server.SetGrants([]string{hostapi.CapMessageViews})
	if err := <-ended; hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Fatalf("a quiet stream outlived its grant: %v", err)
	}
	if _, err := h.client.WatchReply(ctx, hostapi.WatchReplyRequest{Scope: scope}); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Fatalf("message views implied the live reply: %v", err)
	}
}

// Nothing is delivered after the stream's own context ended, its opening item included.
func TestReplyWatchDeliversNothingAfterItsContext(t *testing.T) {
	h := newHarness(t, nil, harnessOptions{})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	watch := must[*hostclient.ReplyWatch](t)(h.client.WatchReply(ctx, hostapi.WatchReplyRequest{Scope: h.client.Session(h.session("quiet").SessionID)}))
	defer watch.Close()
	cancel()
	if item, err := watch.Next(t.Context()); hostapi.CodeOf(err) != hostapi.CodeCancelled {
		t.Fatalf("delivered %+v after its context: %v", item, err)
	}
}

// A client that negotiated 1.9 neither sees the capability nor reaches the stream.
func TestReplyWatchIsHiddenBefore110(t *testing.T) {
	h := newHarness(t, nil, harnessOptions{})
	ctx := t.Context()
	id := h.session("old").SessionID
	old := h.newTransport(t)
	var view hostapi.HandshakeResponse
	if err := json.Unmarshal(must[json.RawMessage](t)(old.Call(ctx, hostapi.MethodHandshake, json.RawMessage(`{"hostApi":"1.9","clientName":"old"}`))), &view); err != nil || view.HostAPI != "1.9" {
		t.Fatalf("handshake %+v %v", view, err)
	}
	for _, c := range view.Capabilities {
		if c.Name == hostapi.CapReplyWatch {
			t.Fatalf("1.9 lists %+v", c)
		}
	}
	raw := must[[]byte](t)(json.Marshal(hostapi.WatchReplyRequest{Scope: h.client.Session(id)}))
	if _, err := old.Stream(ctx, hostapi.MethodWatchReply, raw); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("1.9 opened the stream: %v", err)
	}
}
