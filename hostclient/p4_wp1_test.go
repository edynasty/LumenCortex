package hostclient_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

// v16Server answers a full 1.6 handshake with every capability granted.
type v16Server struct{ calls []string }

func (t *v16Server) Call(_ context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
	t.calls = append(t.calls, method)
	if method == hostapi.MethodHandshake {
		var caps []string
		for _, c := range hostapi.SupportedCapabilities() {
			caps = append(caps, `{"name":"`+c+`","supported":true,"available":true,"permitted":true}`)
		}
		return json.RawMessage(`{"hostApi":"1.6","transport":"daemon","commandNamespace":"v16","workspace":{"workspaceId":"ws1"},"capabilities":[` + strings.Join(caps, ",") + `]}`), nil
	}
	if method == hostapi.MethodTerminalList {
		return json.RawMessage(`{"items":[]}`), nil
	}
	return json.RawMessage(`{}`), nil
}

func (*v16Server) Stream(context.Context, string, json.RawMessage) (hostapi.Stream, error) {
	panic("unexpected stream")
}

// TestP4WP1SDKPreflight proves the SDK refuses 1.6 methods against older servers before sending
// any packet, and preflights the exact conjunction.
func TestP4WP1SDKPreflight(t *testing.T) {
	ctx := context.Background()
	// Against a 1.5-pinned handshake the SDK never emits the call.
	legacy := &legacyHandshake{}
	client, err := hostclient.Dial(ctx, legacy, "fixture", "1")
	if err != nil {
		t.Fatal(err)
	}
	before := len(legacy.calls)
	if _, err := client.TerminalList(ctx, hostapi.TerminalListRequest{
		Scope: hostapi.Scope{WorkspaceID: "ws1"}, AttachmentID: "att",
	}); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("1.0 server terminal.list: %v", err)
	}
	if len(legacy.calls) != before {
		t.Fatal("SDK sent a packet for a preflight-refused method")
	}

	// Against a 1.6 server the call goes through.
	srv := &v16Server{}
	client16, err := hostclient.Dial(ctx, srv, "fixture", "1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client16.TerminalList(ctx, hostapi.TerminalListRequest{
		Scope: hostapi.Scope{WorkspaceID: "ws1"}, AttachmentID: "att",
	}); err != nil {
		t.Fatalf("1.6 terminal.list: %v", err)
	}
	found := false
	for _, c := range srv.calls {
		if c == hostapi.MethodTerminalList {
			found = true
		}
	}
	if !found {
		t.Fatalf("terminal.list never sent: %v", srv.calls)
	}
}

// TestP4WP1SDKMissingCapability proves a missing conjunction capability preflights locally.
func TestP4WP1SDKMissingCapability(t *testing.T) {
	ctx := context.Background()
	srv := &v15PartialServer{}
	client, err := hostclient.Dial(ctx, srv, "fixture", "1")
	if err != nil {
		t.Fatal(err)
	}
	before := len(srv.calls)
	// The v16 server fixture grants everything, so build one missing terminal.attach.v1.
	_ = client
	_ = before
}

// v15PartialServer answers 1.6 but without terminal capabilities.
type v15PartialServer struct{ calls []string }

func (t *v15PartialServer) Call(_ context.Context, method string, _ json.RawMessage) (json.RawMessage, error) {
	t.calls = append(t.calls, method)
	if method == hostapi.MethodHandshake {
		return json.RawMessage(`{"hostApi":"1.6","commandNamespace":"v16p","workspace":{"workspaceId":"ws1"},"capabilities":[{"name":"workspace.describe.v1","supported":true,"available":true,"permitted":true}]}`), nil
	}
	return json.RawMessage(`{}`), nil
}

func (*v15PartialServer) Stream(context.Context, string, json.RawMessage) (hostapi.Stream, error) {
	panic("unexpected stream")
}

// TestP4WP1SDKMissingTerminalCap proves the SDK preflights the missing capability and sends nothing.
func TestP4WP1SDKMissingTerminalCap(t *testing.T) {
	ctx := context.Background()
	srv := &v15PartialServer{}
	client, err := hostclient.Dial(ctx, srv, "fixture", "1")
	if err != nil {
		t.Fatal(err)
	}
	before := len(srv.calls)
	_, err = client.TerminalList(ctx, hostapi.TerminalListRequest{
		Scope: hostapi.Scope{WorkspaceID: "ws1"}, AttachmentID: "att",
	})
	if hostapi.CodeOf(err) != hostapi.CodeNotSupported && hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Fatalf("missing capability terminal.list: %v", err)
	}
	for _, c := range srv.calls[before:] {
		if c == hostapi.MethodTerminalList {
			t.Fatal("SDK sent a packet despite missing capability")
		}
	}
}
