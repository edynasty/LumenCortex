package hostclient_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

type consumerLegacyTransport struct {
	legacyHandshake
	version string
}

func (t *consumerLegacyTransport) Call(_ context.Context, method string, _ json.RawMessage) (json.RawMessage, error) {
	t.calls = append(t.calls, method)
	return json.RawMessage(`{"hostApi":"` + t.version + `","commandNamespace":"legacy","capabilities":[{"name":"execution.intent.v1","supported":true,"available":true,"permitted":true}]}`), nil
}

func TestConsumerOperationsDoNotFallBackOnOlderServers(t *testing.T) {
	ctx := context.Background()
	for _, version := range []string{"1.0", "1.1"} {
		t.Run(version, func(t *testing.T) {
			transport := &consumerLegacyTransport{version: version}
			client, err := hostclient.Dial(ctx, transport, "fixture", "1")
			if err != nil {
				t.Fatal(err)
			}
			_, list := client.ListSessionRows(ctx, hostapi.ListSessionsRequest{})
			_, get := client.GetSessionRow(ctx, "session")
			_, patch := client.PatchPresentation(ctx, hostapi.UpdateSessionUIRequest{})
			_, start := client.StartIntent(ctx, hostapi.StartIntentRequest{RequiredCapabilities: []string{hostapi.CapStartRefusals}})
			for _, err := range []error{list, get, patch, start} {
				if hostapi.CodeOf(err) != hostapi.CodeNotSupported {
					t.Fatalf("unexpected refusal: %v", err)
				}
			}
			if len(transport.calls) != 1 || transport.calls[0] != hostapi.MethodHandshake {
				t.Fatalf("unexpected dispatch on old server: %v", transport.calls)
			}
		})
	}
}
