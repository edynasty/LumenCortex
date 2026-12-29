package hostclient

import (
	"encoding/json"
	"slices"
	"strings"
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

func TestHarnessSDKRegistryAndIDNegotiation(t *testing.T) {
	ctx := t.Context()
	scope := hostapi.Scope{WorkspaceID: "w"}
	tr := &p3cSDKTransport{result: json.RawMessage(`{"harnesses":[{"id":"my-agent","label":"Example","loginCommand":"example login"}]}`)}
	for _, version := range []string{"1.10", "1.11", "1.12"} {
		c := p3cSDKClient(tr, version, hostapi.TransportDaemon, hostapi.SupportedCapabilities()...)
		ids := []string{"My-Agent", "other/path", "1bad", strings.Repeat("a", 65)}
		if version != "1.12" {
			if _, err := c.ListHarnesses(ctx, scope); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
				t.Fatalf("%s list: %v", version, err)
			}
			ids = append(ids, "my-agent", "opencode")
		}
		for _, id := range ids {
			want := hostapi.CodeInvalidArgument
			if id == "my-agent" || id == "opencode" {
				want = hostapi.CodeNotSupported
			}
			_, probeErr := c.ProbeHarness(ctx, hostapi.ProbeHarnessRequest{Scope: scope, Harness: id})
			_, _, createErr := c.SessionCreateWithContext(ctx, hostapi.IPCCommandMeta{}, hostapi.SessionCreateWithContextRequest{Scope: scope, Harness: id})
			_, startErr := c.StartIntent(ctx, hostapi.StartIntentRequest{Scope: scope, Harness: id})
			for _, err := range []error{probeErr, createErr, startErr} {
				if hostapi.CodeOf(err) != want {
					t.Fatalf("%s %q: want %s, got %v", version, id, want, err)
				}
			}
		}
	}
	denied := p3cSDKClient(tr, "1.12", hostapi.TransportDaemon, hostapi.CapWorkspace, hostapi.CapDaemonDetach, hostapi.CapExternalHarness)
	denied.handshake.Capabilities[2].Permitted = false
	if _, err := denied.ListHarnesses(ctx, scope); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Fatalf("denied listing: %v", err)
	}
	c := p3cSDKClient(tr, "1.12", hostapi.TransportDaemon, hostapi.CapWorkspace, hostapi.CapExternalHarness, hostapi.CapDaemonDetach)
	for _, name := range []string{"", "lcx"} {
		client := p3cSDKClient(tr, "1.12", hostapi.TransportDaemon, hostapi.SupportedCapabilities()...)
		if _, err := client.StartIntent(ctx, hostapi.StartIntentRequest{Scope: scope, Harness: name, HarnessSettings: []hostapi.HarnessSetting{{ID: "model", Value: "x"}}}); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
			t.Fatalf("native settings accepted for %q: %v", name, err)
		}
	}
	if _, err := c.ListHarnesses(WithCommand(ctx, hostapi.IPCCommandMeta{CommandID: "forged"}), scope); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
		t.Fatalf("commanded list: %v", err)
	}
	if _, err := c.ListHarnesses(ctx, hostapi.Scope{WorkspaceID: "w", SessionID: "s"}); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
		t.Fatalf("session list: %v", err)
	}
	if len(tr.calls) != 0 {
		t.Fatalf("refused calls dispatched: %v", tr.calls)
	}
	list, err := c.ListHarnesses(ctx, scope)
	if err != nil || !slices.Equal(tr.calls, []string{hostapi.MethodListHarnesses}) || string(tr.raw) != `{"scope":{"workspaceId":"w"}}` || len(list) != 1 || list[0].ID != "my-agent" || list[0].LoginCommand != "example login" {
		t.Fatalf("passive list: %v %s %+v %v", tr.calls, tr.raw, list, err)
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
