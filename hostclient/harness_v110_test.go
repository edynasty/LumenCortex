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

func TestStartServiceTierRefusesDowngradeBeforeDispatch(t *testing.T) {
	tr := &p3cSDKTransport{result: json.RawMessage(`{}`)}
	ref := hostapi.IPCCommandMeta{CommandNamespace: "ns", CommandID: "cmd"}
	for _, tc := range []struct {
		version, transport, tier string
		code                     hostapi.Code
	}{
		{"1.12", hostapi.TransportDaemon, "none", hostapi.CodeNotSupported},
		{"1.13", hostapi.TransportEmbedded, "priority", hostapi.CodeNotSupported},
		{"1.13", hostapi.TransportDaemon, "fast", hostapi.CodeInvalidArgument},
	} {
		c := p3cSDKClient(tr, tc.version, tc.transport, hostapi.SupportedCapabilities()...)
		_, ordinary := c.StartIntent(t.Context(), hostapi.StartIntentRequest{ServiceTier: tc.tier})
		_, debug := c.DebugAgentStart(t.Context(), ref, hostapi.DebugAgentStartRequest{Intent: hostapi.AgentDebugStartIntent{ServiceTier: tc.tier}})
		if hostapi.CodeOf(ordinary) != tc.code || hostapi.CodeOf(debug) != tc.code || len(tr.calls) != 0 {
			t.Fatalf("%+v: start=%v debug=%v calls=%v", tc, ordinary, debug, tr.calls)
		}
	}
	legacy := p3cSDKClient(tr, "1.12", hostapi.TransportDaemon, hostapi.SupportedCapabilities()...)
	if _, err := legacy.StartIntent(t.Context(), hostapi.StartIntentRequest{Mode: hostapi.ModeInteractive}); err != nil || len(tr.calls) != 1 || strings.Contains(string(tr.raw), "serviceTier") {
		t.Fatalf("inheritance broke legacy Start: %s, %v", tr.raw, err)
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

func TestHarnessCatalogSDKAdmission(t *testing.T) {
	ctx := t.Context()
	tr := &p3cSDKTransport{result: json.RawMessage(`{"entries":[{"harness":"peer","label":"Example","status":"ready","configOptions":[{"id":"vendor-model","category":"model","currentValue":"a","options":[{"value":"a","name":"Example A"}]}]}]}`)}
	base := []string{hostapi.CapWorkspace, hostapi.CapDaemonDetach, hostapi.CapExternalHarness}
	req := hostapi.HarnessCatalogRequest{Scope: hostapi.Scope{WorkspaceID: "ws"}}
	for _, tc := range []struct{ version, transport string }{
		{"1.18", hostapi.TransportDaemon}, {"2.19", hostapi.TransportDaemon}, {"1.19", hostapi.TransportEmbedded},
	} {
		c := p3cSDKClient(tr, tc.version, tc.transport, hostapi.SupportedCapabilities()...)
		if _, err := c.HarnessCatalog(ctx, req); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
			t.Errorf("%+v: %v", tc, err)
		}
	}
	c := p3cSDKClient(tr, "1.19", hostapi.TransportDaemon, append(base, hostapi.CapExecutionIntent)...)
	for i, grant := range c.handshake.Capabilities {
		c.handshake.Capabilities[i].Permitted = false
		for _, refresh := range []string{"stale", "all", ""} {
			if grant.Name == hostapi.CapExecutionIntent && refresh == "" {
				continue
			}
			if _, err := c.HarnessCatalog(ctx, hostapi.HarnessCatalogRequest{Scope: req.Scope, Refresh: refresh}); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
				t.Errorf("refresh %q without %s: %v", refresh, grant.Name, err)
			}
		}
		c.handshake.Capabilities[i].Permitted = true
	}
	for _, bad := range []hostapi.HarnessCatalogRequest{
		{}, {Scope: hostapi.Scope{WorkspaceID: "a/b"}}, {Scope: hostapi.Scope{WorkspaceID: "ws", SessionID: "s"}}, {Scope: req.Scope, Refresh: " all "},
	} {
		if _, err := c.HarnessCatalog(ctx, bad); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
			t.Errorf("accepted invalid request %+v: %v", bad, err)
		}
	}
	if _, err := c.HarnessCatalog(WithCommand(ctx, hostapi.IPCCommandMeta{CommandID: "id"}), req); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument || len(tr.calls) != 0 {
		t.Fatalf("refused catalog dispatched: %v, %v", tr.calls, err)
	}
	reader := p3cSDKClient(tr, "1.19", hostapi.TransportDaemon, base...)
	entries, err := reader.HarnessCatalog(ctx, req)
	if err != nil || string(tr.raw) != `{"scope":{"workspaceId":"ws"}}` || len(entries) != 1 || len(entries[0].ConfigOptions) != 1 || entries[0].ConfigOptions[0].ID != "vendor-model" {
		t.Fatalf("passive read: %s, %+v, %v", tr.raw, entries, err)
	}
	req.Refresh = "all"
	if _, err := c.HarnessCatalog(ctx, req); err != nil || string(tr.raw) != `{"scope":{"workspaceId":"ws"},"refresh":"all"}` || !slices.Equal(tr.calls, []string{hostapi.MethodHarnessCatalog, hostapi.MethodHarnessCatalog}) {
		t.Fatalf("refresh: %v, %s, %v", tr.calls, tr.raw, err)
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
