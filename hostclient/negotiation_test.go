package hostclient_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

// A 1.0 server may return a successful handshake without honoring required capabilities.
// The client must not send a mutation or fall back to the unconstrained legacy Start.
type legacyHandshake struct{ calls []string }

func (t *legacyHandshake) Call(_ context.Context, method string, _ json.RawMessage) (json.RawMessage, error) {
	t.calls = append(t.calls, method)
	return json.RawMessage(`{"hostApi":"1.0","commandNamespace":"legacy","capabilities":[{"name":"execution.start.v1","supported":true,"available":true,"permitted":true}]}`), nil
}

func (*legacyHandshake) Stream(context.Context, string, json.RawMessage) (hostapi.Stream, error) {
	panic("a Start negotiation must not open a stream")
}

func TestOldServerCannotSilentlyDropIntentLimits(t *testing.T) {
	ctx := context.Background()
	legacy := &legacyHandshake{}
	if _, err := hostclient.Dial(ctx, legacy, "fixture", "1", hostapi.CapExecutionIntent); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("required capability silently accepted: %v", err)
	}
	client, err := hostclient.Dial(ctx, legacy, "fixture", "1")
	if err != nil {
		t.Fatal(err)
	}
	maxSteps := 1
	_, err = client.StartIntent(ctx, hostapi.StartIntentRequest{CommandID: "limited", Mode: hostapi.ModeInteractive, Limits: &hostapi.ExecutionLimits{MaxSteps: &maxSteps}})
	if hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("constrained Start against old server: %v", err)
	}
	if len(legacy.calls) != 2 || legacy.calls[0] != hostapi.MethodHandshake || legacy.calls[1] != hostapi.MethodHandshake {
		t.Fatalf("client sent more than the handshakes: %v", legacy.calls)
	}
}

type v12Server struct{ calls []string }

func (t *v12Server) Call(_ context.Context, method string, _ json.RawMessage) (json.RawMessage, error) {
	t.calls = append(t.calls, method)
	if method == hostapi.MethodHandshake {
		return json.RawMessage(`{"hostApi":"1.2","commandNamespace":"v12","workspace":{"workspaceId":"ws1"},"capabilities":[{"name":"sessions.delete.v1","supported":true,"available":true,"permitted":true}]}`), nil
	}
	return json.RawMessage(`{"sessionId":"s1","worktreeAction":"none"}`), nil
}

func (*v12Server) Stream(context.Context, string, json.RawMessage) (hostapi.Stream, error) {
	panic("unexpected stream")
}

func TestV12ServerCannotSilentlyDropDeleteExpect(t *testing.T) {
	ctx := context.Background()
	srv := &v12Server{}
	if _, err := hostclient.Dial(ctx, srv, "fixture", "1", hostapi.CapSessionDeleteConfirm); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("1.2 server requiring CapSessionDeleteConfirm: %v, want NOT_SUPPORTED", err)
	}
	client, err := hostclient.Dial(ctx, srv, "fixture", "1")
	if err != nil {
		t.Fatal(err)
	}
	// Sending Expect or RequiredCapabilities against 1.2 must fail locally with NOT_SUPPORTED (never silently strip).
	_, err = client.DeleteSession(ctx, hostapi.DeleteSessionRequest{
		Scope:  client.Session("s1"),
		Expect: &hostapi.WorktreeExpectation{Head: "abc", StatusDigest: "sha256:1"},
	})
	if hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("DeleteSession+Expect against 1.2 server: %v, want NOT_SUPPORTED", err)
	}
	_, err = client.DeleteSession(ctx, hostapi.DeleteSessionRequest{
		Scope:                client.Session("s1"),
		RequiredCapabilities: []string{hostapi.CapSessionDeleteConfirm},
	})
	if hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("DeleteSession+RequiredCapabilities against 1.2 server: %v, want NOT_SUPPORTED", err)
	}
	if len(srv.calls) != 2 {
		t.Fatalf("client sent v1.3 delete fields to 1.2 server: calls=%v", srv.calls)
	}
	// Legacy plain DeleteSession still succeeds against a 1.2 server.
	res, err := client.DeleteSession(ctx, hostapi.DeleteSessionRequest{Scope: client.Session("s1")})
	if err != nil || res.SessionID != "s1" {
		t.Fatalf("legacy DeleteSession against 1.2 server failed: %+v %v", res, err)
	}
}
