package hostclient

import (
	"context"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestV17SDKRefusesBeforeDispatch(t *testing.T) {
	ctx := context.Background()
	scope := hostapi.Scope{WorkspaceID: "ws", SessionID: "session"}
	ref := hostapi.IPCCommandMeta{CommandNamespace: "ns", CommandID: "cmd"}
	q := hostapi.SessionToolOutputsRequest{Scope: scope, AttachmentID: "att", Limit: 5}
	cmd := hostapi.HubControlRequest{Scope: scope, AttachmentID: "att", Verb: "start"}
	tr := &p3cSDKTransport{}
	for _, client := range []*Client{
		p3cSDKClient(tr, "1.6", hostapi.TransportDaemon, hostapi.SupportedCapabilities()...),
		p3cSDKClient(tr, "1.7", hostapi.TransportEmbedded, hostapi.SupportedCapabilities()...),
	} {
		if _, err := client.SessionToolOutputs(ctx, q); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
			t.Errorf("tool projection: %v", err)
		}
		if _, _, err := client.HubControl(ctx, ref, cmd); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
			t.Errorf("hub start: %v", err)
		}
	}
	client := p3cSDKClient(tr, "1.7", hostapi.TransportDaemon, hostapi.SupportedCapabilities()...)
	if _, err := client.SessionToolOutputs(WithCommand(ctx, ref), q); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
		t.Errorf("query with command identity: %v", err)
	}
	if _, _, err := client.HubControl(ctx, hostapi.IPCCommandMeta{}, cmd); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
		t.Errorf("command without identity: %v", err)
	}
	for i, cap := range client.handshake.Capabilities {
		if cap.Name == hostapi.CapExecutionStart {
			client.handshake.Capabilities[i].Permitted = false
		}
	}
	for _, verb := range []string{"start", "retry", "handoff"} {
		cmd.Verb = verb
		if _, _, err := client.HubControl(ctx, ref, cmd); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
			t.Errorf("ungranted %s: %v", cmd.Verb, err)
		}
	}
	if len(tr.calls) != 0 {
		t.Fatalf("unsupported requests reached transport: %v", tr.calls)
	}
}
