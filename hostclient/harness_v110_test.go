package hostclient

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestHarnessSDKRefusesDowngradeAndMissingGrants(t *testing.T) {
	ctx := t.Context()
	tr := &p3cSDKTransport{}
	scope := hostapi.Scope{WorkspaceID: "ws", SessionID: "s"}
	ref := hostapi.IPCCommandMeta{CommandNamespace: "ns", CommandID: "cmd"}
	probe := hostapi.ProbeHarnessRequest{Scope: scope, Harness: "omp"}
	state := hostapi.HarnessStateRequest{Scope: scope}
	decision := hostapi.AnswerHarnessPermissionRequest{Scope: scope, RunID: "r", PermissionID: "p", OptionID: "yes"}
	for _, tc := range []struct{ version, transport, missing string }{
		{"1.9", hostapi.TransportDaemon, ""}, {"1.10", hostapi.TransportEmbedded, ""}, {"1.10", hostapi.TransportDaemon, hostapi.CapExternalHarness},
	} {
		c := p3cSDKClient(tr, tc.version, tc.transport, hostapi.SupportedCapabilities()...)
		want := hostapi.CodeNotSupported
		for i, cap := range c.handshake.Capabilities {
			if cap.Name == tc.missing {
				c.handshake.Capabilities[i].Permitted = false
				want = hostapi.CodePermissionDenied
			}
		}
		_, probeErr := c.ProbeHarness(ctx, probe)
		_, stateErr := c.HarnessState(ctx, state)
		_, decisionErr := c.AnswerHarnessPermission(ctx, decision)
		_, _, createErr := c.SessionCreateWithContext(ctx, ref, hostapi.SessionCreateWithContextRequest{Harness: "agy"})
		_, startErr := c.StartIntent(ctx, hostapi.StartIntentRequest{Scope: scope, Harness: "omp", Mode: hostapi.ModeInteractive})
		for _, err := range []error{probeErr, stateErr, decisionErr, createErr, startErr} {
			if hostapi.CodeOf(err) != want {
				t.Errorf("%+v: got %v, want %s", tc, err, want)
			}
		}
	}
	c := p3cSDKClient(tr, "1.10", hostapi.TransportDaemon, hostapi.SupportedCapabilities()...)
	for i, cap := range c.handshake.Capabilities {
		if cap.Name == hostapi.CapMessageViews {
			c.handshake.Capabilities[i].Permitted = false
		}
	}
	if _, err := c.HarnessState(ctx, state); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Fatalf("thought read: %v", err)
	}
	if _, err := c.AnswerHarnessPermission(ctx, decision); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Fatalf("thought read via decision: %v", err)
	}
	if len(tr.calls) != 0 {
		t.Fatalf("refused calls were sent: %v", tr.calls)
	}
}

func TestHarnessSDKDoesNotRetryUnknownDecision(t *testing.T) {
	tr := &p3cSDKTransport{err: hostapi.NewError(hostapi.CodeOutcomeUnknown, "")}
	c := p3cSDKClient(tr, "1.10", hostapi.TransportDaemon, hostapi.SupportedCapabilities()...)
	r := hostapi.AnswerHarnessPermissionRequest{Scope: hostapi.Scope{WorkspaceID: "w", SessionID: "s"}, RunID: "r", PermissionID: "p"}
	_, err := c.AnswerHarnessPermission(t.Context(), r)
	var sent hostapi.AnswerHarnessPermissionRequest
	if hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown || !slices.Equal(tr.calls, []string{hostapi.MethodAnswerHarnessPermission}) || json.Unmarshal(tr.raw, &sent) != nil || sent != r {
		t.Fatalf("one-shot cancel: calls %v, request %s, error %v", tr.calls, tr.raw, err)
	}
}
