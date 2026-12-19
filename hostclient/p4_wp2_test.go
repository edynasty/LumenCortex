package hostclient

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

// TestP4WP2AgentDebugNegotiation proves the SDK preflights version, transport and the exact grant
// conjunction before any packet, then admits debug.agent.start only under a matching durable receipt.
func TestP4WP2AgentDebugNegotiation(t *testing.T) {
	ctx := context.Background()
	for _, cont := range []bool{false, true} {
		req := hostapi.DebugAgentStartRequest{
			Scope:        hostapi.Scope{WorkspaceID: "w", SessionID: "s"},
			AttachmentID: "a",
			Intent:       hostapi.AgentDebugStartIntent{Mode: "interactive", ContinueFlag: cont},
			Debug:        hostapi.AgentDebugStartOptions{PauseOnStart: true},
		}
		ref := hostapi.IPCCommandMeta{CommandNamespace: "ns-debug", CommandID: "cmd-debug"}
		allCaps := []string{
			hostapi.CapAgentDebugStart, hostapi.CapAgentDebugRead, hostapi.CapExecutionIntent,
			hostapi.CapWorkspace, hostapi.CapDaemonDetach, hostapi.CapSessionsRead,
			hostapi.CapReceiptsDurable, hostapi.CapExecutionRead,
		}

		// 1.5 daemon with every grant: the version preflight refuses before any packet.
		tr := &p3cSDKTransport{}
		c := p3cSDKClient(tr, "1.5", hostapi.TransportDaemon, allCaps...)
		if _, err := c.DebugAgentStart(ctx, ref, req); hostapi.CodeOf(err) != hostapi.CodeNotSupported || len(tr.calls) != 0 {
			t.Fatalf("1.5 daemon cont=%v: %v calls=%v", cont, err, tr.calls)
		}
		// 1.6 embedded: the transport preflight refuses before any packet.
		c = p3cSDKClient(tr, "1.6", hostapi.TransportEmbedded, allCaps...)
		if _, err := c.DebugAgentStart(ctx, ref, req); hostapi.CodeOf(err) != hostapi.CodeNotSupported || len(tr.calls) != 0 {
			t.Fatalf("1.6 embedded cont=%v: %v calls=%v", cont, err, tr.calls)
		}
		// 1.6 daemon without the primary grant: the permission preflight refuses before any packet.
		c = p3cSDKClient(tr, "1.6", hostapi.TransportDaemon, allCaps...)
		for i := range c.handshake.Capabilities {
			if c.handshake.Capabilities[i].Name == hostapi.CapAgentDebugStart {
				c.handshake.Capabilities[i].Permitted = false
			}
		}
		if _, err := c.DebugAgentStart(ctx, ref, req); hostapi.CodeOf(err) != hostapi.CodePermissionDenied || len(tr.calls) != 0 {
			t.Fatalf("ungranted cont=%v: %v calls=%v", cont, err, tr.calls)
		}

		// Fully granted 1.6 daemon: exactly one admitted durable call with the exact request on the wire.
		c = p3cSDKClient(tr, "1.6", hostapi.TransportDaemon, allCaps...)
		tr.receipt = &hostapi.CommandReceipt{
			CommandNamespace: ref.CommandNamespace, CommandID: ref.CommandID,
			Durability: hostapi.ReceiptDurabilityDurable, Phase: hostapi.PhaseAdmitted, RunID: "r",
		}
		rec, err := c.DebugAgentStart(ctx, ref, req)
		if err != nil || len(tr.calls) != 1 || tr.calls[0] != hostapi.MethodDebugAgentStart {
			t.Fatalf("admitted cont=%v: %v calls=%v", cont, err, tr.calls)
		}
		if rec.RunID != "r" || rec.Phase != hostapi.PhaseAdmitted || rec.CommandID != ref.CommandID {
			t.Fatalf("receipt not returned verbatim: %+v", rec)
		}
		if tr.commandMeta.CommandNamespace != ref.CommandNamespace || tr.commandMeta.CommandID != ref.CommandID {
			t.Fatalf("wrong command meta: %+v", tr.commandMeta)
		}
		var wire hostapi.DebugAgentStartRequest
		if err := json.Unmarshal(tr.raw, &wire); err != nil || !reflect.DeepEqual(wire, req) {
			t.Fatalf("wire request differs cont=%v: %v %+v", cont, err, wire)
		}
		for _, outcome := range []hostapi.Outcome{hostapi.OutcomeUnknown, "future", ""} {
			tr.receipt.Phase, tr.receipt.Outcome = hostapi.PhaseSettled, outcome
			if _, err := c.DebugAgentStart(ctx, ref, req); hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown {
				t.Fatalf("indeterminate settlement %q treated as success: %v", outcome, err)
			}
		}
		tr.receipt.Phase, tr.receipt.Outcome, tr.receipt.RunID = hostapi.PhaseAdmitted, "", ""
		if _, err := c.DebugAgentStart(ctx, ref, req); hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown {
			t.Fatalf("admission without run: %v", err)
		}
		tr.receipt.RunID = "r"
		// A receipt under a different command ID is outcome-unknown, never success.
		tr.receipt.CommandID = "other"
		if _, err := c.DebugAgentStart(ctx, ref, req); hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown {
			t.Fatalf("mismatched receipt cont=%v: %v", cont, err)
		}
	}
}

// TestP4WP2ContractGlobalSDK proves the global form of mcp.config.scope.get needs no workspace
// grant while the workspace form preflights workspace.describe.v1 and is never dispatched without it.
func TestP4WP2ContractGlobalSDK(t *testing.T) {
	ctx := context.Background()
	tr := &p3cSDKTransport{result: json.RawMessage("{}")}
	c := p3cSDKClient(tr, "1.6", hostapi.TransportDaemon, hostapi.CapDaemonDetach, hostapi.CapConfiguration)
	if _, err := c.MCPConfigScopeGet(ctx, hostapi.MCPConfigScopeGetRequest{ScopeKind: "global"}); err != nil || len(tr.calls) != 1 || tr.calls[0] != hostapi.MethodMCPConfigScopeGet {
		t.Fatalf("global scope.get: %v calls=%v", err, tr.calls)
	}
	before := len(tr.calls)
	_, err := c.MCPConfigScopeGet(ctx, hostapi.MCPConfigScopeGetRequest{
		Scope: &hostapi.Scope{WorkspaceID: "ws1"}, ScopeKind: "workspace",
	})
	if hostapi.CodeOf(err) != hostapi.CodeNotSupported && hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Fatalf("workspace form without workspace grant: %v", err)
	}
	if len(tr.calls) != before {
		t.Fatal("refused workspace query was dispatched")
	}
}

func TestP4WP2AdmissionSDKIdentity(t *testing.T) {
	ctx := context.Background()
	tr := &p3cSDKTransport{result: json.RawMessage(`{}`)}
	c := p3cSDKClient(tr, "1.6", hostapi.TransportDaemon, hostapi.SupportedCapabilities()...)
	for _, bad := range []string{"", " id", "id ", "id\x00", strings.Repeat("a", 129)} {
		for _, ref := range []hostapi.IPCCommandMeta{{CommandNamespace: bad, CommandID: "i"}, {CommandNamespace: "n", CommandID: bad}} {
			if _, _, err := c.DebugDAPDiscoverySet(ctx, ref, hostapi.DebugDAPDiscoverySetRequest{}); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument || len(tr.calls) != 0 {
				t.Errorf("global accepted malformed identity: %v, %v", err, tr.calls)
				tr.calls = nil
			}
			if _, err := c.DebugAgentStart(ctx, ref, hostapi.DebugAgentStartRequest{}); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument || len(tr.calls) != 0 {
				t.Errorf("start accepted malformed identity: %v, %v", err, tr.calls)
				tr.calls = nil
			}
		}
	}
	ctx = WithCommand(ctx, hostapi.IPCCommandMeta{CommandNamespace: "n", CommandID: "i"})
	if _, err := c.DebugDAPHost(ctx, hostapi.DebugDAPHostRequest{}); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument || len(tr.calls) != 0 {
		t.Fatalf("query accepted command: %v, %v", err, tr.calls)
	}
	if _, err := c.DebugAgentWatch(ctx, hostapi.DebugAgentWatchRequest{}); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
		t.Fatalf("stream accepted command: %v", err)
	}
}
