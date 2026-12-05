package host

// Regressions for HP-P2 Final Lifecycle Consolidation at the facade: frozen 1.0-1.2 handshakes
// never offer a 1.3 capability (SOL-P2-CONS-02 / NEON-P2-CONSOL-01), and a workspace refusal whose
// durable rejected receipt cannot be written answers OUTCOME_UNKNOWN, revocation first
// (NEW-OPUS-OBS-01 / NEON-P2-CONSOL-05).

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
)

func p2flHandshake(t *testing.T, call func(json.RawMessage) (json.RawMessage, error), req hostapi.HandshakeRequest) (hostapi.HandshakeResponse, error) {
	t.Helper()
	raw, err := call(mustJSON(t, req))
	if err != nil {
		return hostapi.HandshakeResponse{}, err
	}
	var resp hostapi.HandshakeResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatal(err)
	}
	return resp, nil
}

// Embedded and the workspace facade under the daemon transport: a 1.0, 1.1 or 1.2 negotiation lists
// none of the capabilities 1.3 added (the list is the schema-derived hostapi.IsV13AddedCapability)
// and refuses to require one; 1.3 lists every one, and the daemon transport supports the
// acknowledgement capability. The pre-1.2 answer stays 1.1 without start refusals.
func TestP2FinalLifecycleFacadeHandshakeKeepsV13CapabilitiesOutOfFrozenVersions(t *testing.T) {
	f := newLinearFixture(t)
	ctx := context.Background()
	daemonCC := &CallContext{
		ClientID:      "p2fl-hs",
		Principal:     Principal{Name: "p2fl-hs"},
		Gate:          NewGrantGate(hostapi.SupportedCapabilities(), nil),
		TransportKind: hostapi.TransportDaemon,
		WireProtocol:  hostapi.WireProtocolVersion,
	}
	fresh := func(transport string) func(json.RawMessage) (json.RawMessage, error) {
		if transport == hostapi.TransportDaemon {
			cc := *daemonCC // The shared facade is stateless; each daemon caller has a fresh context.
			return func(req json.RawMessage) (json.RawMessage, error) {
				return f.h.facade.Call(ctx, &cc, hostapi.MethodHandshake, req)
			}
		}
		h, err := NewEmbedded(Config{Engine: f.engine, Supervisor: f.h.facade.Supervisor(), Principal: Principal{Name: "p2fl-hs"}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = h.Close() })
		return func(req json.RawMessage) (json.RawMessage, error) { return h.Call(ctx, hostapi.MethodHandshake, req) }
	}
	for _, transport := range []string{hostapi.TransportEmbedded, hostapi.TransportDaemon} {
		call := fresh(transport)
		current, err := p2flHandshake(t, call, hostapi.HandshakeRequest{ClientName: "p2fl", HostAPI: "1.3"})
		if err != nil || current.HostAPI != "1.3" {
			t.Fatalf("%s 1.3 handshake: %+v %v", transport, current, err)
		}
		var added []string
		for _, c := range current.Capabilities {
			if hostapi.IsV13AddedCapability(c.Name) {
				added = append(added, c.Name)
				if c.Name == hostapi.CapReceiptsAcknowledge && c.Supported != (transport == hostapi.TransportDaemon) {
					t.Errorf("%s 1.3: %s = %+v", transport, c.Name, c)
				}
			}
		}
		// Named explicitly, not only through the list under test: the acknowledgement is the 1.3
		// addition the frozen handshakes leaked.
		if !slices.Contains(added, hostapi.CapReceiptsAcknowledge) {
			t.Fatalf("%s 1.3 handshake: %s is not listed as a 1.3 addition (added %v)", transport, hostapi.CapReceiptsAcknowledge, added)
		}
		for offer, want := range map[string]string{"1.0": "1.1", "1.1": "1.1", "1.2": "1.2"} {
			call := fresh(transport)
			resp, err := p2flHandshake(t, call, hostapi.HandshakeRequest{ClientName: "p2fl", HostAPI: offer})
			if err != nil || resp.HostAPI != want {
				t.Fatalf("%s %s handshake: %+v %v (want %s)", transport, offer, resp, err, want)
			}
			for _, c := range resp.Capabilities {
				if hostapi.IsV13AddedCapability(c.Name) || c.Name == hostapi.CapReceiptsAcknowledge || (want == "1.1" && c.Name == hostapi.CapStartRefusals) {
					t.Errorf("%s %s lists %s: %+v", transport, offer, c.Name, c)
				}
			}
			for _, name := range added {
				_, err := p2flHandshake(t, call, hostapi.HandshakeRequest{ClientName: "p2fl", HostAPI: offer, RequiredCapabilities: []string{name}})
				if hostapi.CodeOf(err) != hostapi.CodeNotSupported {
					t.Errorf("%s %s requiring %s: %v, want NOT_SUPPORTED", transport, offer, name, err)
				}
			}
		}
	}
}

// A provably pre-effect refusal on each durable workspace path (execution start, session.delete, a
// generic workspace mutation) whose rejected receipt cannot be written: the reply is OUTCOME_UNKNOWN
// without the unpersisted refusal or any detail, matching the in-flight receipt, and a retry of the
// same id never reports a rejection. When the caller's grant is revoked meanwhile, the reply is the
// revocation (PERMISSION_DENIED without details) whether or not the receipt was written.
func TestP2FinalLifecycleWorkspaceRejectedReceiptFailureIsOutcomeUnknownRevocationFirst(t *testing.T) {
	f := newLinearFixture(t)
	ctx := context.Background()
	ws := f.h.WorkspaceID()
	ns, err := f.engine.EnsureActiveHostNamespace(ctx, "p2fl-cli", ws)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite3", f.engine.Health().Database+"?_busy_timeout=5000")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	block := func(on bool) {
		t.Helper()
		stmt := `DROP TRIGGER IF EXISTS p2fl_block_reject`
		if on {
			stmt = `CREATE TRIGGER IF NOT EXISTS p2fl_block_reject BEFORE UPDATE ON host_command_receipts
				WHEN NEW.phase = 'rejected' BEGIN SELECT RAISE(ABORT, 'injected rejected-receipt failure'); END`
		}
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	gate := NewGrantGate(hostapi.SupportedCapabilities(), nil)
	call := func(method, id string, req any) (json.RawMessage, error) {
		cc := &CallContext{
			ClientID:           "p2fl-cli",
			Principal:          Principal{Name: "p2fl"},
			IntentAuthority:    IntentAuthority{Policy: hostapi.PolicyWorkspace, Delegation: "none"},
			Gate:               gate,
			TransportKind:      hostapi.TransportDaemon,
			HostAPIMinor:       3,
			WireProtocol:       hostapi.WireProtocolVersion,
			ServerInstanceID:   "daemon-p2fl",
			StrictGrantErrors:  true,
			CommandMeta:        &hostapi.IPCCommandMeta{CommandNamespace: ns.Namespace, CommandID: id},
			HandshakeNamespace: ns.Namespace,
		}
		return f.h.facade.Call(ctx, cc, method, mustJSON(t, req))
	}
	// inFlight decodes a replayed receipt (a start replay's result, or an OUTCOME_UNKNOWN replay's
	// details) and requires the durable in-flight shape: never a rejection or its error.
	inFlight := func(t *testing.T, raw []byte) {
		t.Helper()
		var r hostapi.CommandReceipt
		if err := json.Unmarshal(raw, &r); err != nil {
			t.Fatalf("replayed receipt %s: %v", raw, err)
		}
		if r.Phase != hostapi.PhaseAdmitted || r.DispositionRef != "reserved" || r.Error != nil {
			t.Fatalf("replayed receipt = %+v, want the in-flight reservation", r)
		}
	}
	sid := f.session("p2fl-reject")
	missing := hostapi.Scope{WorkspaceID: ws, SessionID: "sess_missing"}
	title := "t"
	commands := []struct {
		method string
		req    func(id string) any
	}{
		{hostapi.MethodStartIntent, func(id string) any {
			return hostapi.StartIntentRequest{Scope: hostapi.Scope{WorkspaceID: ws, SessionID: sid}, CommandNamespace: ns.Namespace, CommandID: id,
				AgentID: "no-such-agent", Mode: hostapi.ModeNonInteractive, Policy: hostapi.PolicyReadOnly, Delegation: "none"}
		}},
		{hostapi.MethodDeleteSession, func(string) any { return hostapi.DeleteSessionRequest{Scope: missing} }},
		{hostapi.MethodUpdateSessionUI, func(string) any { return hostapi.UpdateSessionUIRequest{Scope: missing, Title: &title} }},
	}
	for _, c := range commands {
		t.Run(c.method, func(t *testing.T) {
			// Control: the refusal is provably pre-effect and settles rejected when it can be written.
			if _, err := call(c.method, c.method+"-control", c.req(c.method+"-control")); hostapi.CodeOf(err) == hostapi.CodeOutcomeUnknown || err == nil {
				t.Fatalf("control refusal: %v", err)
			}
			if rec, err := f.engine.GetHostReceipt(ctx, ns.Namespace, c.method+"-control", "p2fl-cli", ws); err != nil || rec.Phase != session.HostReceiptRejected {
				t.Fatalf("control receipt = %+v %v, want rejected", rec, err)
			}

			block(true)
			defer block(false)
			id := c.method + "-unwritten"
			_, err := call(c.method, id, c.req(id))
			if he, ok := hostapi.AsError(err); !ok || he.Code != hostapi.CodeOutcomeUnknown || len(he.Details) != 0 {
				t.Fatalf("reply with an unwritable rejection = %v, want OUTCOME_UNKNOWN without details", err)
			}
			// A retry of the same id replays the durable in-flight receipt, never the refusal.
			out, err := call(c.method, id, c.req(id))
			if err == nil {
				if c.method != hostapi.MethodStartIntent {
					t.Fatalf("retry of an unsettled %s succeeded: %s", c.method, out)
				}
				inFlight(t, out)
			} else if he, ok := hostapi.AsError(err); !ok || he.Code != hostapi.CodeOutcomeUnknown {
				t.Fatalf("retry = %v, want OUTCOME_UNKNOWN", err)
			} else {
				inFlight(t, he.Details)
			}
			if rec, err := f.engine.GetHostReceipt(ctx, ns.Namespace, id, "p2fl-cli", ws); err != nil || rec.Phase != session.HostReceiptReserved || rec.ErrorJSON != "" {
				t.Fatalf("durable receipt = %+v %v, want still reserved", rec, err)
			}

			// Revocation first: the hook revokes the caller between the refusal and its durable write.
			for _, blocked := range []bool{true, false} {
				block(blocked)
				id := c.method + "-revoked"
				if !blocked {
					id += "-written"
				}
				f.h.facade.testRejectCommitHook = func(string) { gate.SetGrants(nil) }
				_, err := call(c.method, id, c.req(id))
				f.h.facade.testRejectCommitHook = nil
				gate.SetGrants(hostapi.SupportedCapabilities())
				he, ok := hostapi.AsError(err)
				if !ok || he.Code != hostapi.CodePermissionDenied || len(he.Details) != 0 {
					t.Fatalf("revoked during refusal (rejection written=%v) = %v, want PERMISSION_DENIED without details", !blocked, err)
				}
			}
		})
	}
}
