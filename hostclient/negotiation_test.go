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
