package host

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestGrantGateOnAdvanceRunsOutsideMutexBeforeDrain(t *testing.T) {
	inEffect := make(chan struct{})
	releaseEffect := make(chan struct{})
	advanceCalled := make(chan uint64, 1)
	var muFreeDuringCallback atomic.Bool
	var effectFinished atomic.Bool

	var gate *GrantGate
	gate = NewGrantGate([]string{hostapi.CapSessionsRead}, func(newGen uint64) {
		// Prove mu is NOT held when onAdvance runs: Generation() and Permitted() acquire mu.
		_ = gate.Generation()
		_ = gate.Permitted(hostapi.CapSessionsRead)
		muFreeDuringCallback.Store(true)
		if effectFinished.Load() {
			t.Errorf("onAdvance ran after effect finished; want BEFORE drain")
		}
		select {
		case advanceCalled <- newGen:
		default:
		}
	})

	gen, err := gate.Capture(hostapi.CapSessionsRead)
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := gate.HoldGeneration(context.Background(), hostapi.CapSessionsRead, gen)
	if err != nil {
		t.Fatal(err)
	}

	effectDone := make(chan struct{})
	go func() {
		defer close(effectDone)
		defer unlock()
		close(inEffect)
		<-releaseEffect
		effectFinished.Store(true)
	}()
	<-inEffect

	setDone := make(chan struct{})
	go func() {
		gate.SetGrants([]string{})
		close(setDone)
	}()

	select {
	case newGen := <-advanceCalled:
		if newGen <= gen {
			t.Fatalf("newGen = %d, want > %d", newGen, gen)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("onAdvance was not called before drain")
	}
	if !muFreeDuringCallback.Load() {
		t.Fatal("muFreeDuringCallback not observed")
	}

	// SetGrants must still be waiting for the in-flight effect to exit.
	select {
	case <-setDone:
		t.Fatal("SetGrants returned before in-flight effect finished")
	case <-time.After(20 * time.Millisecond):
	}

	close(releaseEffect)
	select {
	case <-setDone:
	case <-time.After(3 * time.Second):
		t.Fatal("SetGrants did not return after effect exited")
	}
	<-effectDone
}

func TestWorkspaceFacadeMultiPrincipalIsolationAndQuiesce(t *testing.T) {
	f := newLinearFixture(t)
	ctx := context.Background()

	gateA := NewGrantGate([]string{
		hostapi.CapSessionsRead, hostapi.CapSessionsWrite, hostapi.CapExecutionIntent, hostapi.CapStopRun,
	}, nil)
	gateB := NewGrantGate([]string{
		hostapi.CapSessionsRead, hostapi.CapSessionsWrite, hostapi.CapExecutionIntent, hostapi.CapStopRun,
	}, nil)
	ccA := &CallContext{
		ClientID:            "client-a",
		Principal:           Principal{Name: "alice"},
		IntentAuthority:     IntentAuthority{Policy: hostapi.PolicyReadOnly, Delegation: "none"},
		Gate:                gateA,
		AllowEmbeddedLegacy: false,
		TransportKind:       hostapi.TransportDaemon,
		HostAPIMinor:        3,
		WireProtocol:        hostapi.WireProtocolVersion,
		ServerInstanceID:    "daemon-test",
		StrictGrantErrors:   true,
	}
	ccB := &CallContext{
		ClientID:            "client-b",
		Principal:           Principal{Name: "bob"},
		IntentAuthority:     IntentAuthority{Policy: hostapi.PolicyReadOnly, Delegation: "none"},
		Gate:                gateB,
		AllowEmbeddedLegacy: false,
		TransportKind:       hostapi.TransportDaemon,
		HostAPIMinor:        3,
		WireProtocol:        hostapi.WireProtocolVersion,
		ServerInstanceID:    "daemon-test",
		StrictGrantErrors:   true,
	}

	scope := hostapi.Scope{WorkspaceID: f.h.WorkspaceID()}
	nsA, err := f.engine.EnsureActiveHostNamespace(ctx, ccA.ClientID, f.h.WorkspaceID())
	if err != nil {
		t.Fatal(err)
	}
	ccA.CommandMeta = &hostapi.IPCCommandMeta{CommandNamespace: nsA.Namespace, CommandID: "mp-create-1"}
	createReq := mustJSON(t, hostapi.CreateSessionRequest{Scope: scope, Goal: "multi-principal"})
	rawSess, err := f.h.facade.Call(ctx, ccA, hostapi.MethodCreateSession, createReq)
	if err != nil {
		t.Fatalf("client A createSession: %v", err)
	}
	var sess hostapi.SessionView
	if err := json.Unmarshal(rawSess, &sess); err != nil {
		t.Fatal(err)
	}

	// Revoke client A's grants; client A is immediately denied while client B keeps full access.
	gateA.SetGrants([]string{})
	if _, err := f.h.facade.Call(ctx, ccA, hostapi.MethodListSessions, mustJSON(t, hostapi.ListSessionsRequest{Scope: scope})); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Fatalf("revoked client A listSessions: %v, want PERMISSION_DENIED", err)
	}
	if _, err := f.h.facade.Call(ctx, ccB, hostapi.MethodListSessions, mustJSON(t, hostapi.ListSessionsRequest{Scope: scope})); err != nil {
		t.Fatalf("client B listSessions after A revoked: %v", err)
	}

	// Quiesce blocks new session creation and execution starts, but allows queries and stop checks.
	f.h.facade.SetQuiescing(true)
	if _, err := f.h.facade.Call(ctx, ccB, hostapi.MethodCreateSession, createReq); hostapi.CodeOf(err) != hostapi.CodeServerDraining {
		t.Fatalf("createSession while quiescing: %v, want SERVER_DRAINING", err)
	}
	// Embedded-only execution.start is always refused on daemon IPC (A3 allowlist).
	startLegacyReq := mustJSON(t, hostapi.StartExecutionRequest{
		Scope:     hostapi.Scope{WorkspaceID: f.h.WorkspaceID(), SessionID: sess.SessionID},
		CommandID: "q-start-legacy", Policy: hostapi.PolicyReadOnly,
	})
	if _, err := f.h.facade.Call(ctx, ccB, hostapi.MethodStartExecution, startLegacyReq); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("legacy execution.start over daemon IPC: %v, want NOT_SUPPORTED", err)
	}
	startIntentReq := mustJSON(t, hostapi.StartIntentRequest{
		Scope:      hostapi.Scope{WorkspaceID: f.h.WorkspaceID(), SessionID: sess.SessionID},
		CommandID:  "q-start-intent",
		Mode:       hostapi.ModeNonInteractive,
		Policy:     hostapi.PolicyReadOnly,
		Delegation: "none",
	})
	if _, err := f.h.facade.Call(ctx, ccB, hostapi.MethodStartIntent, startIntentReq); hostapi.CodeOf(err) != hostapi.CodeServerDraining {
		t.Fatalf("startIntent while quiescing: %v, want SERVER_DRAINING", err)
	}
	if _, err := f.h.facade.Call(ctx, ccB, hostapi.MethodListSessions, mustJSON(t, hostapi.ListSessionsRequest{Scope: scope})); err != nil {
		t.Fatalf("listSessions while quiescing should remain permitted: %v", err)
	}
	stopReq := mustJSON(t, hostapi.StopRunRequest{
		Scope: hostapi.Scope{WorkspaceID: f.h.WorkspaceID(), SessionID: sess.SessionID},
		RunID: "nonexistent-run",
	})
	if _, err := f.h.facade.Call(ctx, ccB, hostapi.MethodStopRun, stopReq); hostapi.CodeOf(err) == hostapi.CodeServerDraining {
		t.Fatalf("stopRun while quiescing must NOT be refused with SERVER_DRAINING: %v", err)
	}

	// Reversible quiesce: clearing it restores admission.
	f.h.facade.SetQuiescing(false)
	nsB, err := f.engine.EnsureActiveHostNamespace(ctx, ccB.ClientID, f.h.WorkspaceID())
	if err != nil {
		t.Fatal(err)
	}
	ccB.CommandMeta = &hostapi.IPCCommandMeta{CommandNamespace: nsB.Namespace, CommandID: "mp-create-b-1"}
	if _, err := f.h.facade.Call(ctx, ccB, hostapi.MethodCreateSession, createReq); err != nil {
		t.Fatalf("createSession after un-quiesce: %v", err)
	}
}

func TestCallWithWriterHoldsGrantGenerationAcrossOutboundDelivery(t *testing.T) {
	f := newLinearFixture(t)
	ctx := context.Background()
	f.session("writer-guard")

	inWrite := make(chan struct{})
	releaseWrite := make(chan struct{})
	advanceFired := make(chan uint64, 1)
	var writeDone atomic.Bool

	gate := NewGrantGate([]string{hostapi.CapSessionsRead}, func(newGen uint64) {
		select {
		case advanceFired <- newGen:
		default:
		}
	})
	var observedGen atomic.Uint64
	cc := &CallContext{
		ClientID:            "writer-client",
		Principal:           Principal{Name: "writer"},
		Gate:                gate,
		AllowEmbeddedLegacy: false,
		TransportKind:       hostapi.TransportDaemon,
		ObservedGeneration:  func(gen uint64) { observedGen.Store(gen) },
	}
	req := mustJSON(t, hostapi.ListSessionsRequest{Scope: hostapi.Scope{WorkspaceID: f.h.WorkspaceID()}})

	callDone := make(chan error, 1)
	go func() {
		callDone <- f.h.facade.CallWithWriter(ctx, cc, hostapi.MethodListSessions, req, func(out json.RawMessage) error {
			close(inWrite)
			<-releaseWrite
			writeDone.Store(true)
			return nil
		})
	}()
	<-inWrite

	if observedGen.Load() == 0 {
		t.Fatal("ObservedGeneration callback was not invoked")
	}

	revoked := make(chan bool, 1)
	go func() {
		gate.SetGrants([]string{})
		revoked <- writeDone.Load()
	}()

	select {
	case <-advanceFired:
	case <-time.After(3 * time.Second):
		t.Fatal("onAdvance did not fire during stalled outbound write")
	}
	select {
	case <-revoked:
		t.Fatal("SetGrants returned before outbound writer finished")
	case <-time.After(20 * time.Millisecond):
	}

	close(releaseWrite)
	if err := <-callDone; err != nil {
		t.Fatalf("admitted outbound write failed: %v", err)
	}
	if !<-revoked {
		t.Fatal("SetGrants returned before writeDone was true")
	}
}

func TestHandshakeNegotiationAcross10_11_12_13AndTransportCaps(t *testing.T) {
	f := newLinearFixture(t)
	ctx := context.Background()

	cases := []struct {
		reqVersion   string
		wantVersion  string
		transport    string
		wantV12Cap   bool
		wantV13Cap   bool
		wantDaemonOK bool
	}{
		{"1.0", "1.1", hostapi.TransportEmbedded, false, false, false},
		{"1.1", "1.1", hostapi.TransportEmbedded, false, false, false},
		{"1.2", "1.2", hostapi.TransportEmbedded, true, false, false},
		{"1.3", "1.3", hostapi.TransportEmbedded, true, true, false},
		{"1.3", "1.3", hostapi.TransportDaemon, true, true, true},
	}

	for _, tc := range cases {
		t.Run(tc.transport+"_"+tc.reqVersion, func(t *testing.T) {
			var grants []string
			if tc.transport == hostapi.TransportDaemon {
				grants = append([]string(nil), hostapi.SupportedCapabilities()...)
			}
			gate := NewGrantGate(grants, nil)
			cc := &CallContext{
				ClientID:            "hs-" + tc.transport,
				Principal:           Principal{Name: "hs"},
				Gate:                gate,
				AllowEmbeddedLegacy: tc.transport == hostapi.TransportEmbedded,
				TransportKind:       tc.transport,
				WireProtocol:        hostapi.WireProtocolVersion,
			}
			raw, err := f.h.facade.Call(ctx, cc, hostapi.MethodHandshake, mustJSON(t, hostapi.HandshakeRequest{HostAPI: tc.reqVersion}))
			if err != nil {
				t.Fatalf("handshake %s: %v", tc.reqVersion, err)
			}
			var resp hostapi.HandshakeResponse
			if err := json.Unmarshal(raw, &resp); err != nil {
				t.Fatal(err)
			}
			if resp.HostAPI != tc.wantVersion {
				t.Fatalf("hostApi = %q, want %q", resp.HostAPI, tc.wantVersion)
			}
			findCap := func(name string) (hostapi.CapabilityStatus, bool) {
				i := slices.IndexFunc(resp.Capabilities, func(c hostapi.CapabilityStatus) bool { return c.Name == name })
				if i < 0 {
					return hostapi.CapabilityStatus{}, false
				}
				return resp.Capabilities[i], true
			}
			_, hasV12 := findCap(hostapi.CapStartRefusals)
			if hasV12 != tc.wantV12Cap {
				t.Fatalf("has CapStartRefusals=%v, want %v", hasV12, tc.wantV12Cap)
			}
			adminCap, hasV13 := findCap(hostapi.CapDaemonAdmin)
			if hasV13 != tc.wantV13Cap {
				t.Fatalf("has CapDaemonAdmin=%v, want %v", hasV13, tc.wantV13Cap)
			}
			if hasV13 && adminCap.Supported != tc.wantDaemonOK {
				t.Fatalf("CapDaemonAdmin.Supported=%v, want %v", adminCap.Supported, tc.wantDaemonOK)
			}
			receiptsCap, ok := findCap(hostapi.CapReceiptsDurable)
			if !ok {
				t.Fatal("CapReceiptsDurable missing from handshake capabilities")
			}
			if receiptsCap.Supported != tc.wantDaemonOK {
				t.Fatalf("CapReceiptsDurable.Supported=%v, want %v", receiptsCap.Supported, tc.wantDaemonOK)
			}
		})
	}
}

func TestStrictGrantErrorsDistinguishesPermissionDenied(t *testing.T) {
	f := newLinearFixture(t)
	ctx := context.Background()
	sid := f.session("strict-grant")

	// V12-11: Under Daemon IPC (StrictGrantErrors=true), a supported capability that is NOT granted
	// (CapStartRefusals) returns PERMISSION_DENIED rather than NOT_SUPPORTED.
	var grantsWithoutRefusal []string
	for _, c := range hostapi.SupportedCapabilities() {
		if c != hostapi.CapStartRefusals {
			grantsWithoutRefusal = append(grantsWithoutRefusal, c)
		}
	}
	gate := NewGrantGate(grantsWithoutRefusal, nil)
	cc := &CallContext{
		ClientID:            "ipc-strict",
		Principal:           Principal{Name: "strict"},
		IntentAuthority:     IntentAuthority{Policy: hostapi.PolicyReadOnly, Delegation: "none"},
		Gate:                gate,
		AllowEmbeddedLegacy: false,
		TransportKind:       hostapi.TransportDaemon,
		HostAPIMinor:        3,
		StrictGrantErrors:   true,
	}
	req := mustJSON(t, hostapi.StartIntentRequest{
		Scope:                hostapi.Scope{WorkspaceID: f.h.WorkspaceID(), SessionID: sid},
		CommandID:            "strict-refusal-1",
		Mode:                 hostapi.ModeNonInteractive,
		Policy:               hostapi.PolicyReadOnly,
		Delegation:           "none",
		RequiredCapabilities: []string{hostapi.CapStartRefusals},
	})
	_, err := f.h.facade.Call(ctx, cc, hostapi.MethodStartIntent, req)
	if hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Fatalf("strict mode missing granted capability: got %v (%q), want PERMISSION_DENIED", err, hostapi.CodeOf(err))
	}

	// Requiring a genuinely unknown/unsupported capability still returns NOT_SUPPORTED.
	reqUnsupported := mustJSON(t, hostapi.StartIntentRequest{
		Scope:                hostapi.Scope{WorkspaceID: f.h.WorkspaceID(), SessionID: sid},
		CommandID:            "strict-refusal-2",
		Mode:                 hostapi.ModeNonInteractive,
		Policy:               hostapi.PolicyReadOnly,
		Delegation:           "none",
		RequiredCapabilities: []string{"future.unsupported.v99"},
	})
	_, err = f.h.facade.Call(ctx, cc, hostapi.MethodStartIntent, reqUnsupported)
	if hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("strict mode unsupported capability: got %v (%q), want NOT_SUPPORTED", err, hostapi.CodeOf(err))
	}
}

func TestGrantGateConcurrentPanicAndCloseSafety(t *testing.T) {
	gate := NewGrantGate([]string{hostapi.CapSessionsWrite}, nil)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 25 {
				gen, err := gate.Capture(hostapi.CapSessionsWrite)
				if err != nil {
					continue
				}
				unlock, err := gate.HoldGeneration(context.Background(), hostapi.CapSessionsWrite, gen)
				if err != nil {
					continue
				}
				func() {
					defer func() { _ = recover() }()
					defer unlock()
					panic("boom")
				}()
			}
		}()
	}
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 15 {
				gate.SetGrants([]string{hostapi.CapSessionsWrite})
			}
		}()
	}
	wg.Wait()
	gate.Close()
	if _, err := gate.Capture(hostapi.CapSessionsWrite); hostapi.CodeOf(err) != hostapi.CodeServerDraining {
		t.Fatalf("Capture after Close: %v, want SERVER_DRAINING", err)
	}
}
