//go:build darwin || linux

package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

// TestP3CHandshakeProjection checks both discovery and dispatch, including
// the unsupported placeholder older clients already depended upon.
func TestP3CHandshakeProjection(t *testing.T) {
	gate := host.NewGrantGate(hostapi.SupportedCapabilities(), nil)
	if hostapi.WireProtocolVersion != "1.0" {
		t.Fatal(hostapi.WireProtocolVersion)
	}
	for minor := 0; minor <= 5; minor++ {
		want := max(1, minor)
		offered := ipcVersion(minor)
		req := httptest.NewRequest("POST", "http://"+ExpectedIPCHost+"/host/handshake", nil)
		got, e := negotiatedIPCMinor(req, nil, &offered)
		if e != nil || got != want {
			t.Fatalf("offer %s: %d %v", offered, got, e)
		}
		visible := map[string]hostapi.CapabilityStatus{}
		for _, c := range daemonHandshakeCapabilities(gate, got) {
			if _, ok := visible[c.Name]; ok {
				t.Fatalf("duplicate capability %s", c.Name)
			}
			visible[c.Name] = c
			if got < 5 && hostapi.IsV15AddedCapability(c.Name) {
				t.Errorf("legacy %d advertised %s", minor, c.Name)
			}
		}
		old, ok := visible[hostapi.CapRecoveryChild]
		if !ok || got < 5 && (old.Supported || old.Permitted || old.Reason != hostapi.LegacyRecoveryChildReason) || got == 5 && !old.Usable() {
			t.Fatalf("minor %d: %+v", minor, old)
		}
		for _, m := range hostapi.Catalog() {
			if m.Since != "1.5" {
				continue
			}
			if hostapi.MethodAvailableAt(m, got) != (got == 5) || got == 5 && !visible[m.Capability].Usable() {
				t.Errorf("wrong exposure %s for minor %d", m.Name, got)
			}
		}
	}
}

func TestGitHistoryHandshakeProjection(t *testing.T) {
	gate := host.NewGrantGate(hostapi.SupportedCapabilities(), nil)
	for _, minor := range []int{13, 14} {
		visible := false
		for _, c := range daemonHandshakeCapabilities(gate, minor) {
			if c.Name == hostapi.CapGitHistory {
				visible = true
				if !c.Usable() {
					t.Fatalf("explicit history grant unusable: %+v", c)
				}
			}
		}
		if visible != (minor == 14) {
			t.Fatalf("1.%d: history visible=%t", minor, visible)
		}
	}
}

// A decision read cannot implicitly create, repair or fence continuity.
// Exercise the real global SQLite authority, both before and after rotation.
func TestP3CDecisionProofIsReadOnly(t *testing.T) {
	ctx := context.Background()
	g, err := OpenGlobalReceiptStoreForAdmin(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	ns, err := g.EnsureActiveNamespace(ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	info := host.WorkspaceContinuityInfo{Namespace: ns.Namespace, PrincipalID: "owner", WorkspaceID: "workspace", StoreID: "store", DBIncarnation: "db"}
	seq, err := g.BeginReserve(ctx, info)
	if err != nil {
		t.Fatal(err)
	}
	info.CurrentSeq = seq
	if err := g.ConfirmReserve(ctx, info, seq); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		before, after := int64(0), int64(0)
		if err := g.db.QueryRowContext(ctx, "SELECT total_changes()").Scan(&before); err != nil {
			t.Fatal(err)
		}
		if !g.ReadWorkspaceProof(ctx, info) {
			t.Fatal("lost authorized historical binding")
		}
		bad := info
		bad.PrincipalID = "another"
		if g.ReadWorkspaceProof(ctx, bad) {
			t.Fatal("cross-principal proof")
		}
		bad = info
		bad.DBIncarnation = "changed"
		if g.ReadWorkspaceProof(ctx, bad) {
			t.Fatal("changed workspace proof")
		}
		bad = info
		bad.CurrentSeq = 0
		if g.ReadWorkspaceProof(ctx, bad) {
			t.Fatal("uncommitted proof")
		}
		if !g.ReadWorkspaceProof(ctx, info) {
			t.Fatal("query mutated a valid binding")
		}
		if err := g.db.QueryRowContext(ctx, "SELECT total_changes()").Scan(&after); err != nil || before != after {
			t.Fatalf("global proof wrote rows: %d -> %d, %v", before, after, err)
		}
	}
	check()
	g.SetRetentionPolicy(session.HostReceiptRetentionPolicy{MaxRetiredNamespaces: 1})
	for range 3 {
		if _, err := g.RotateNamespace(ctx, "owner"); err != nil {
			t.Fatal(err)
		}
		check()
	}
	if _, _, err := g.Verify(ctx, info); !errors.Is(err, session.ErrHostNamespacePruned) {
		t.Fatalf("fixture did not exercise pruned continuity: %v", err)
	}
}

func TestUnifiedIPCVersionStaysPinnedAcrossHandshakesAndCalls(t *testing.T) {
	h := newIPCTestHarness(t, nil)
	_, tok, err := h.clients.Register(RegisterOptions{PrincipalName: "unified", Grants: allIPCGrants(), WorkspaceScopes: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	var socket net.Conn
	post := func(route, header string, params any) (json.RawMessage, hostapi.Code) {
		t.Helper()
		p, err := json.Marshal(params)
		if err != nil {
			t.Fatal(err)
		}
		body, err := json.Marshal(hostapi.IPCRequest{Params: p})
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest(http.MethodPost, "http://"+ExpectedIPCHost+route, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		if header != "" {
			req.Header.Set(hostapi.IPCHostAPIVersionHeader, header)
		}
		var used net.Conn
		req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) { used = info.Conn }}))
		res, err := h.httpCli.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		if socket != nil && used != socket {
			t.Fatal("request did not reuse the socket under test")
		}
		socket = used
		if res.StatusCode != http.StatusOK {
			var he hostapi.Error
			if err := json.Unmarshal(raw, &he); err != nil {
				t.Fatal(err)
			}
			return nil, he.Code
		}
		var env hostapi.IPCResponse
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatal(err)
		}
		return env.Result, ""
	}
	offer := func(ver string) hostapi.HandshakeRequest {
		return hostapi.HandshakeRequest{HostAPI: ver, ClientName: "unified"}
	}
	const handshake = "/host/handshake"
	const rpc = "/host/v1/rpc/"
	if _, code := post(handshake, "", offer("1.2")); code != "" {
		t.Fatalf("initial handshake: %s", code)
	}
	if _, code := post(handshake, "", offer("1.3")); code != hostapi.CodeVersionIncompatible {
		t.Fatalf("renegotiation: %s", code)
	}
	if _, code := post(rpc+hostapi.MethodAcknowledgeReceipt, "", struct{}{}); code != hostapi.CodeNotSupported {
		t.Fatalf("ACK on an old connection: %s", code)
	}
	if _, code := post(rpc+hostapi.MethodAcknowledgeReceipt, "1.3", struct{}{}); code != hostapi.CodeVersionIncompatible {
		t.Fatalf("header cannot change a pinned socket: %s", code)
	}
	if data, code := post(handshake, "1.2", offer("1.2")); code != "" {
		t.Fatalf("compatible repeat: %s", code)
	} else {
		var hs hostapi.HandshakeResponse
		if err := json.Unmarshal(data, &hs); err != nil || hs.HostAPI != "1.2" {
			t.Fatalf("compatible repeat negotiated %q: %v", hs.HostAPI, err)
		}
		for _, c := range hs.Capabilities {
			if hostapi.IsV13AddedCapability(c.Name) {
				t.Fatalf("leaked v1.3 capability on 1.2: %s", c.Name)
			}
		}
	}
}

// TestUnifiedIPCWorkspaceRoute3ProjectionMatrix is the formal repository regression for
// NEON-UNIFIED-F01: Workspace-scoped IPC Route 3 responses (fresh calls, replays, receipt queries,
// legacy error details, response size bounds, projection failure safety, and workspace handshake
// pinning) must follow the exact Host API 1.1/1.2/1.3 projection contract without ever mutating
// canonical SQLite receipts, ResultJSON, cleanup obligations, namespaces, or capacity.
func TestUnifiedIPCWorkspaceRoute3ProjectionMatrix(t *testing.T) {
	h := newIPCTestHarness(t, nil)
	ctx := context.Background()
	clientView, tok, err := h.clients.Register(RegisterOptions{
		PrincipalName:   "unified-route3-matrix",
		Grants:          allIPCGrants(),
		WorkspaceScopes: []string{"*"},
	})
	if err != nil {
		t.Fatal(err)
	}
	clientID := clientView.ClientID
	wsID := h.facade.WorkspaceID()
	nsRec, err := h.engine.EnsureActiveHostNamespace(ctx, clientID, wsID)
	if err != nil {
		t.Fatal(err)
	}
	ns := nsRec.Namespace

	doRPC := func(t *testing.T, ver, method string, params any, cmd *hostapi.IPCCommandMeta) (*hostapi.IPCResponse, *hostapi.Error, int) {
		t.Helper()
		p, err := json.Marshal(params)
		if err != nil {
			t.Fatal(err)
		}
		body, err := json.Marshal(hostapi.IPCRequest{Params: p, Command: cmd})
		if err != nil {
			t.Fatal(err)
		}
		route := "/host/v1/rpc/" + method
		if method == hostapi.MethodHandshake {
			route = "/host/handshake"
		}
		req, err := http.NewRequest(http.MethodPost, "http://"+ExpectedIPCHost+route, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		if ver != "" {
			req.Header.Set(hostapi.IPCHostAPIVersionHeader, ver)
		}
		req.Close = true
		res, err := h.httpCli.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != http.StatusOK {
			var he hostapi.Error
			if err := json.Unmarshal(raw, &he); err != nil {
				t.Fatalf("%s (v%s) HTTP %d non-error body: %s", method, ver, res.StatusCode, raw)
			}
			return nil, &he, res.StatusCode
		}
		var env hostapi.IPCResponse
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatalf("%s (v%s) decode: %v (%s)", method, ver, err, raw)
		}
		return &env, nil, res.StatusCode
	}

	assertCanonicalUnchanged := func(t *testing.T, before, after session.HostCommandReceipt) {
		t.Helper()
		if after.Phase != before.Phase ||
			after.Outcome != before.Outcome ||
			after.Disposition != before.Disposition ||
			after.ResultJSON != before.ResultJSON ||
			after.ErrorJSON != before.ErrorJSON ||
			after.Namespace != before.Namespace ||
			after.SessionID != before.SessionID ||
			after.RunID != before.RunID {
			t.Fatalf("projection mutated canonical SQLite receipt:\nbefore=%+v\nafter =%+v", before, after)
		}
	}

	// Seed canonical workspace receipts covering cleanup_pending, outcome_unknown_acknowledged, and normal succeeded.
	delCleanupRec := session.HostCommandReceipt{
		Namespace:    ns,
		CommandID:    "cmd-matrix-cleanup-pending",
		PrincipalID:  clientID,
		WorkspaceID:  wsID,
		Method:       hostapi.MethodDeleteSession,
		IntentDigest: "sha256:matrix-del-cleanup",
		SessionID:    "sess-matrix-del-1",
		Phase:        session.HostReceiptTombstone,
		Outcome:      "succeeded",
		Disposition:  session.HostDispositionCleanupPending,
	}
	if _, _, err := h.engine.ReserveHostReceipt(ctx, delCleanupRec); err != nil {
		t.Fatal(err)
	}
	if err := h.engine.CommitHostReceipt(ctx, delCleanupRec); err != nil {
		t.Fatal(err)
	}

	ackUnknownRec := session.HostCommandReceipt{
		Namespace:    ns,
		CommandID:    "cmd-matrix-ack-unknown",
		PrincipalID:  clientID,
		WorkspaceID:  wsID,
		Method:       hostapi.MethodCreateSession,
		IntentDigest: "sha256:matrix-ack-unk",
		SessionID:    "sess-matrix-ack-1",
		Phase:        session.HostReceiptSettled,
		Outcome:      "succeeded",
		Disposition:  session.HostDispositionOutcomeUnknown,
	}
	if _, _, err := h.engine.ReserveHostReceipt(ctx, ackUnknownRec); err != nil {
		t.Fatal(err)
	}
	if err := h.engine.CommitHostReceipt(ctx, ackUnknownRec); err != nil {
		t.Fatal(err)
	}
	if _, err := h.engine.AcknowledgeHostReceiptOutcomeUnknown(ctx, ns, "cmd-matrix-ack-unknown", clientID, wsID); err != nil {
		t.Fatal(err)
	}

	okRec := session.HostCommandReceipt{
		Namespace:    ns,
		CommandID:    "cmd-matrix-succeeded",
		PrincipalID:  clientID,
		WorkspaceID:  wsID,
		Method:       hostapi.MethodCreateSession,
		IntentDigest: "sha256:matrix-ok",
		SessionID:    "sess-matrix-ok-1",
		Phase:        session.HostReceiptSettled,
		Outcome:      "succeeded",
		ResultJSON:   `{"sessionId":"sess-matrix-ok-1"}`,
	}
	if _, _, err := h.engine.ReserveHostReceipt(ctx, okRec); err != nil {
		t.Fatal(err)
	}
	if err := h.engine.CommitHostReceipt(ctx, okRec); err != nil {
		t.Fatal(err)
	}

	t.Run("workspace_receipt_cleanup_pending_1_1_1_2_1_3", func(t *testing.T) {
		before, err := h.engine.GetHostReceipt(ctx, ns, "cmd-matrix-cleanup-pending", clientID, wsID)
		if err != nil {
			t.Fatal(err)
		}
		for _, ver := range []string{"", "1.1", "1.2", "1.3"} {
			env, he, status := doRPC(t, ver, hostapi.MethodCommandReceipt, hostapi.ReceiptRequest{
				Scope:            hostapi.Scope{WorkspaceID: wsID},
				CommandNamespace: ns,
				CommandID:        "cmd-matrix-cleanup-pending",
			}, nil)
			if he != nil || status != http.StatusOK {
				t.Fatalf("v%q status=%d err=%v", ver, status, he)
			}
			var got hostapi.CommandReceipt
			if err := json.Unmarshal(env.Result, &got); err != nil {
				t.Fatal(err)
			}
			if got.DispositionRef != "cleanup_pending" {
				t.Fatalf("v%q dispositionRef=%q, want cleanup_pending", ver, got.DispositionRef)
			}
			if ver == "1.3" {
				if got.Durability != hostapi.ReceiptDurabilityDurable || got.Outcome != hostapi.OutcomeSucceeded {
					t.Fatalf("v1.3 native receipt altered: %+v", got)
				}
			} else {
				if got.Durability != hostapi.ReceiptDurabilityProcess {
					t.Errorf("v%q durability=%q, want %q", ver, got.Durability, hostapi.ReceiptDurabilityProcess)
				}
				if got.Outcome != hostapi.OutcomeUnknown {
					t.Errorf("v%q outcome=%q, want %q (cleanup_pending must not look succeeded)", ver, got.Outcome, hostapi.OutcomeUnknown)
				}
			}
		}
		after, err := h.engine.GetHostReceipt(ctx, ns, "cmd-matrix-cleanup-pending", clientID, wsID)
		if err != nil {
			t.Fatal(err)
		}
		assertCanonicalUnchanged(t, before, after)
	})

	t.Run("workspace_receipt_acknowledged_unknown_1_1_1_2_1_3", func(t *testing.T) {
		before, err := h.engine.GetHostReceipt(ctx, ns, "cmd-matrix-ack-unknown", clientID, wsID)
		if err != nil {
			t.Fatal(err)
		}
		for _, ver := range []string{"", "1.1", "1.2", "1.3"} {
			env, he, status := doRPC(t, ver, hostapi.MethodCommandReceipt, hostapi.ReceiptRequest{
				Scope:            hostapi.Scope{WorkspaceID: wsID},
				CommandNamespace: ns,
				CommandID:        "cmd-matrix-ack-unknown",
			}, nil)
			if he != nil || status != http.StatusOK {
				t.Fatalf("v%q status=%d err=%v", ver, status, he)
			}
			var got hostapi.CommandReceipt
			if err := json.Unmarshal(env.Result, &got); err != nil {
				t.Fatal(err)
			}
			if ver == "1.3" {
				if got.Durability != hostapi.ReceiptDurabilityDurable ||
					got.DispositionRef != hostapi.ReceiptDispositionOutcomeUnknownAcknowledged ||
					got.Outcome != hostapi.OutcomeSucceeded {
					t.Fatalf("v1.3 native acknowledged receipt altered: %+v", got)
				}
			} else {
				if got.Durability != hostapi.ReceiptDurabilityProcess {
					t.Errorf("v%q durability=%q, want %q", ver, got.Durability, hostapi.ReceiptDurabilityProcess)
				}
				if got.DispositionRef != "outcome_unknown" {
					t.Errorf("v%q dispositionRef=%q, want outcome_unknown", ver, got.DispositionRef)
				}
				if got.Outcome != hostapi.OutcomeUnknown {
					t.Errorf("v%q outcome=%q, want %q", ver, got.Outcome, hostapi.OutcomeUnknown)
				}
			}
		}
		after, err := h.engine.GetHostReceipt(ctx, ns, "cmd-matrix-ack-unknown", clientID, wsID)
		if err != nil {
			t.Fatal(err)
		}
		assertCanonicalUnchanged(t, before, after)
	})

	t.Run("workspace_receipt_succeeded_1_1_1_2_1_3", func(t *testing.T) {
		before, err := h.engine.GetHostReceipt(ctx, ns, "cmd-matrix-succeeded", clientID, wsID)
		if err != nil {
			t.Fatal(err)
		}
		for _, ver := range []string{"", "1.1", "1.2", "1.3"} {
			env, he, status := doRPC(t, ver, hostapi.MethodCommandReceipt, hostapi.ReceiptRequest{
				Scope:            hostapi.Scope{WorkspaceID: wsID},
				CommandNamespace: ns,
				CommandID:        "cmd-matrix-succeeded",
			}, nil)
			if he != nil || status != http.StatusOK {
				t.Fatalf("v%q status=%d err=%v", ver, status, he)
			}
			var got hostapi.CommandReceipt
			if err := json.Unmarshal(env.Result, &got); err != nil {
				t.Fatal(err)
			}
			if got.Outcome != hostapi.OutcomeSucceeded {
				t.Errorf("v%q outcome=%q, want succeeded", ver, got.Outcome)
			}
			wantDur := hostapi.ReceiptDurabilityProcess
			if ver == "1.3" {
				wantDur = hostapi.ReceiptDurabilityDurable
			}
			if got.Durability != wantDur {
				t.Errorf("v%q durability=%q, want %q", ver, got.Durability, wantDur)
			}
		}
		after, err := h.engine.GetHostReceipt(ctx, ns, "cmd-matrix-succeeded", clientID, wsID)
		if err != nil {
			t.Fatal(err)
		}
		assertCanonicalUnchanged(t, before, after)
	})

	t.Run("workspace_start_intent_fresh_and_replay_1_1_1_2_1_3", func(t *testing.T) {
		for _, ver := range []string{"1.1", "1.2", "1.3"} {
			sess, err := h.engine.NewSession(ctx, runtime.SessionOptions{Goal: "start-intent-" + ver})
			if err != nil {
				t.Fatal(err)
			}
			cmdID := "cmd-start-intent-" + ver
			req := hostapi.StartIntentRequest{
				Scope:            hostapi.Scope{WorkspaceID: wsID, SessionID: sess.ID},
				CommandNamespace: ns,
				CommandID:        cmdID,
				Input:            "hello",
				Mode:             hostapi.ModeNonInteractive,
			}
			meta := &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: cmdID}
			// Fresh admission + idempotent replay across versions.
			for _, attempt := range []struct {
				label string
				ver   string
			}{
				{"fresh", ver},
				{"replay-same", ver},
				{"replay-1.1", "1.1"},
				{"replay-1.2", "1.2"},
				{"replay-1.3", "1.3"},
			} {
				env, he, status := doRPC(t, attempt.ver, hostapi.MethodStartIntent, req, meta)
				if he != nil || status != http.StatusOK {
					t.Fatalf("seed=%s %s (v%s) status=%d err=%v", ver, attempt.label, attempt.ver, status, he)
				}
				var resRec hostapi.CommandReceipt
				if err := json.Unmarshal(env.Result, &resRec); err != nil {
					t.Fatal(err)
				}
				if env.Receipt == nil {
					t.Fatalf("seed=%s %s (v%s) missing envelope receipt", ver, attempt.label, attempt.ver)
				}
				wantDur := hostapi.ReceiptDurabilityProcess
				if attempt.ver == "1.3" {
					wantDur = hostapi.ReceiptDurabilityDurable
				}
				if resRec.Durability != wantDur || env.Receipt.Durability != wantDur {
					t.Errorf("seed=%s %s (v%s) result.durability=%q envelope.receipt.durability=%q want=%q",
						ver, attempt.label, attempt.ver, resRec.Durability, env.Receipt.Durability, wantDur)
				}
				if resRec.RunID == "" || resRec.RunID != env.Receipt.RunID {
					t.Errorf("seed=%s %s (v%s) runID mismatch result=%q envelope=%q", ver, attempt.label, attempt.ver, resRec.RunID, env.Receipt.RunID)
				}
			}
		}

		// MethodStartExecution is embedded-only over IPC (NOT_SUPPORTED), while prepareIPCResponse
		// projects its CommandReceipt result + envelope receipt consistently across 1.1, 1.2, and 1.3.
		if _, he, status := doRPC(t, "1.2", hostapi.MethodStartExecution, hostapi.StartExecutionRequest{
			Scope: hostapi.Scope{WorkspaceID: wsID, SessionID: "sess-any"},
			Input: "hi",
		}, nil); status != http.StatusNotImplemented || he == nil || he.Code != hostapi.CodeNotSupported {
			t.Fatalf("IPC MethodStartExecution status=%d err=%v, want 501 NOT_SUPPORTED", status, he)
		}
		sampleStartRec := hostapi.CommandReceipt{
			CommandNamespace: ns,
			CommandID:        "cmd-start-exec-sample",
			SessionID:        "sess-se-1",
			RunID:            "run-se-1",
			Phase:            hostapi.PhaseAdmitted,
			Durability:       hostapi.ReceiptDurabilityDurable,
		}
		rawStartRec, err := json.Marshal(sampleStartRec)
		if err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			minor   int
			wantDur string
		}{
			{1, hostapi.ReceiptDurabilityProcess},
			{2, hostapi.ReceiptDurabilityProcess},
			{3, hostapi.ReceiptDurabilityDurable},
		} {
			_, payload, err := prepareIPCResponse(tc.minor, hostapi.MethodStartExecution, rawStartRec, &sampleStartRec)
			if err != nil {
				t.Fatalf("prepareIPCResponse(MethodStartExecution, minor=%d): %v", tc.minor, err)
			}
			var env hostapi.IPCResponse
			if err := json.Unmarshal(payload, &env); err != nil {
				t.Fatal(err)
			}
			var resRec hostapi.CommandReceipt
			if err := json.Unmarshal(env.Result, &resRec); err != nil {
				t.Fatal(err)
			}
			if resRec.Durability != tc.wantDur || env.Receipt == nil || env.Receipt.Durability != tc.wantDur {
				t.Fatalf("MethodStartExecution minor=%d result.durability=%q envelope.receipt=%+v want=%q", tc.minor, resRec.Durability, env.Receipt, tc.wantDur)
			}
		}
	})

	t.Run("workspace_delete_fresh_and_replay_v13_field_isolation", func(t *testing.T) {
		sess, err := h.engine.NewSession(ctx, runtime.SessionOptions{Goal: "del-replay-matrix"})
		if err != nil {
			t.Fatal(err)
		}
		cmdID := "cmd-del-quarantine-replay"
		delReq := hostapi.DeleteSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsID, SessionID: sess.ID}}
		meta := &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: cmdID}
		env13, he, status := doRPC(t, "1.3", hostapi.MethodDeleteSession, delReq, meta)
		if he != nil || status != http.StatusOK || env13.Receipt == nil || env13.Receipt.Durability != hostapi.ReceiptDurabilityDurable {
			t.Fatalf("v1.3 delete failed: status=%d err=%v env=%+v", status, he, env13)
		}
		stored, err := h.engine.GetHostReceipt(ctx, ns, cmdID, clientID, wsID)
		if err != nil {
			t.Fatal(err)
		}
		canonicalResult := `{"sessionId":"` + sess.ID + `","worktreeAction":"quarantined","directoryRemoved":true,"ignoredFiles":[".env"],"quarantined":true,"quarantineId":"qv-matrix-1"}`
		stored.ResultJSON = canonicalResult
		if err := h.engine.CommitHostReceipt(ctx, stored); err != nil {
			t.Fatal(err)
		}
		before, err := h.engine.GetHostReceipt(ctx, ns, cmdID, clientID, wsID)
		if err != nil {
			t.Fatal(err)
		}

		for _, ver := range []string{"1.1", "1.2", "1.3"} {
			env, he, status := doRPC(t, ver, hostapi.MethodDeleteSession, delReq, meta)
			if he != nil || status != http.StatusOK {
				t.Fatalf("v%s delete replay status=%d err=%v", ver, status, he)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(env.Result, &fields); err != nil {
				t.Fatal(err)
			}
			if env.Receipt == nil {
				t.Fatalf("v%s delete replay missing envelope receipt", ver)
			}
			if ver == "1.3" {
				for _, required := range []string{"ignoredFiles", "quarantined", "quarantineId"} {
					if _, present := fields[required]; !present {
						t.Errorf("v1.3 delete replay missing native field %q: %s", required, env.Result)
					}
				}
				if env.Receipt.Durability != hostapi.ReceiptDurabilityDurable {
					t.Errorf("v1.3 envelope receipt durability=%q, want durable", env.Receipt.Durability)
				}
			} else {
				for _, forbidden := range []string{"ignoredFiles", "quarantined", "quarantineId"} {
					if _, leaked := fields[forbidden]; leaked {
						t.Errorf("v%s delete replay leaked v1.3-only field %q: %s", ver, forbidden, env.Result)
					}
				}
				if env.Receipt.Durability != hostapi.ReceiptDurabilityProcess {
					t.Errorf("v%s envelope receipt durability=%q, want process", ver, env.Receipt.Durability)
				}
			}
		}
		after, err := h.engine.GetHostReceipt(ctx, ns, cmdID, clientID, wsID)
		if err != nil {
			t.Fatal(err)
		}
		assertCanonicalUnchanged(t, before, after)
	})

	t.Run("legacy_error_details_projection_1_1_1_2_1_3", func(t *testing.T) {
		// Replaying a workspace delete whose canonical receipt is cleanup_pending returns OUTCOME_UNKNOWN
		// with the CommandReceipt embedded in error.details; verify legacy 1.1/1.2 project that detail
		// while 1.3 keeps the native durable detail.
		sess, err := h.engine.NewSession(ctx, runtime.SessionOptions{Goal: "del-err-details"})
		if err != nil {
			t.Fatal(err)
		}
		cmdID := "cmd-del-err-details"
		delReq := hostapi.DeleteSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsID, SessionID: sess.ID}}
		meta := &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: cmdID}
		if _, he, status := doRPC(t, "1.3", hostapi.MethodDeleteSession, delReq, meta); he != nil || status != http.StatusOK {
			t.Fatalf("seed delete status=%d err=%v", status, he)
		}
		stored, err := h.engine.GetHostReceipt(ctx, ns, cmdID, clientID, wsID)
		if err != nil {
			t.Fatal(err)
		}
		stored.Disposition = session.HostDispositionCleanupPending
		if err := h.engine.CommitHostReceipt(ctx, stored); err != nil {
			t.Fatal(err)
		}
		for _, ver := range []string{"1.1", "1.2", "1.3"} {
			_, he, status := doRPC(t, ver, hostapi.MethodDeleteSession, delReq, meta)
			if status != http.StatusConflict || he == nil || he.Code != hostapi.CodeOutcomeUnknown {
				t.Fatalf("v%s replay cleanup_pending status=%d err=%v, want 409 OUTCOME_UNKNOWN", ver, status, he)
			}
			var detailRec hostapi.CommandReceipt
			if err := json.Unmarshal(he.Details, &detailRec); err != nil {
				t.Fatalf("v%s decode error details: %v (%s)", ver, err, he.Details)
			}
			if ver == "1.3" {
				if detailRec.Durability != hostapi.ReceiptDurabilityDurable || detailRec.Outcome != hostapi.OutcomeSucceeded {
					t.Errorf("v1.3 error detail altered: %+v", detailRec)
				}
			} else {
				if detailRec.Durability != hostapi.ReceiptDurabilityProcess || detailRec.Outcome != hostapi.OutcomeUnknown {
					t.Errorf("v%s error detail not projected: %+v", ver, detailRec)
				}
			}
		}

		// Verify WorktreeRefusalDetails stripped on <1.3 and StartRefusalDetails stripped on <1.2.
		wtErr := hostapi.NewError(hostapi.CodePreconditionFailed, "worktree dirty").
			WithDetails(hostapi.WorktreeRefusalDetails{Reason: hostapi.WorktreeRefusalRegistrationPending})
		for _, minor := range []int{1, 2} {
			pe, _ := hostapi.AsError(host.ProjectError(minor, wtErr))
			if len(pe.Details) != 0 {
				t.Errorf("minor %d leaked WorktreeRefusalDetails: %s", minor, pe.Details)
			}
		}
		if pe, _ := hostapi.AsError(host.ProjectError(3, wtErr)); len(pe.Details) == 0 {
			t.Errorf("minor 3 stripped WorktreeRefusalDetails")
		}
		stErr := hostapi.NewError(hostapi.CodeInvalidArgument, "unknown model").
			WithDetails(hostapi.StartRefusalDetails{Reason: hostapi.StartUnknownModel})
		if pe, _ := hostapi.AsError(host.ProjectError(1, stErr)); len(pe.Details) != 0 {
			t.Errorf("minor 1 leaked StartRefusalDetails: %s", pe.Details)
		}
		for _, minor := range []int{2, 3} {
			if pe, _ := hostapi.AsError(host.ProjectError(minor, stErr)); len(pe.Details) == 0 {
				t.Errorf("minor %d stripped StartRefusalDetails", minor)
			}
		}
	})

	t.Run("projection_failure_and_size_limit_never_unexecute_committed_op", func(t *testing.T) {
		// Case 1: Committed receipt whose ResultJSON exceeds MaxPageBytes returns PAYLOAD_TOO_LARGE
		// (RetryNever) and preserves the committed tombstone row in SQLite untouched.
		sessLarge, err := h.engine.NewSession(ctx, runtime.SessionOptions{Goal: "del-oversized"})
		if err != nil {
			t.Fatal(err)
		}
		cmdLarge := "cmd-del-oversized"
		reqLarge := hostapi.DeleteSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsID, SessionID: sessLarge.ID}}
		metaLarge := &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: cmdLarge}
		if _, he, status := doRPC(t, "1.3", hostapi.MethodDeleteSession, reqLarge, metaLarge); he != nil || status != http.StatusOK {
			t.Fatalf("seed oversized delete: status=%d err=%v", status, he)
		}
		storedLarge, err := h.engine.GetHostReceipt(ctx, ns, cmdLarge, clientID, wsID)
		if err != nil {
			t.Fatal(err)
		}
		storedLarge.ResultJSON = `{"sessionId":"` + sessLarge.ID + `","worktreeAction":"` + strings.Repeat("x", hostapi.MaxPageBytes+64) + `"}`
		if err := h.engine.CommitHostReceipt(ctx, storedLarge); err != nil {
			t.Fatal(err)
		}
		beforeLarge, err := h.engine.GetHostReceipt(ctx, ns, cmdLarge, clientID, wsID)
		if err != nil {
			t.Fatal(err)
		}
		_, he, status := doRPC(t, "1.2", hostapi.MethodDeleteSession, reqLarge, metaLarge)
		if status != http.StatusRequestEntityTooLarge || he == nil || he.Code != hostapi.CodePayloadTooLarge || he.Retry != hostapi.RetryNever {
			t.Fatalf("oversized Route 3 reply: status=%d err=%+v, want 413 PAYLOAD_TOO_LARGE RetryNever", status, he)
		}
		afterLarge, err := h.engine.GetHostReceipt(ctx, ns, cmdLarge, clientID, wsID)
		if err != nil {
			t.Fatal(err)
		}
		assertCanonicalUnchanged(t, beforeLarge, afterLarge)

		// Case 2: Committed receipt whose ResultJSON fails legacy JSON projection returns INTERNAL
		// (RetryAfterReconcile, never RetrySameCommand) and preserves the committed tombstone row untouched.
		sessBad, err := h.engine.NewSession(ctx, runtime.SessionOptions{Goal: "del-bad-json"})
		if err != nil {
			t.Fatal(err)
		}
		cmdBad := "cmd-del-bad-json"
		reqBad := hostapi.DeleteSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsID, SessionID: sessBad.ID}}
		metaBad := &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: cmdBad}
		if _, he, status := doRPC(t, "1.3", hostapi.MethodDeleteSession, reqBad, metaBad); he != nil || status != http.StatusOK {
			t.Fatalf("seed bad-json delete: status=%d err=%v", status, he)
		}
		storedBad, err := h.engine.GetHostReceipt(ctx, ns, cmdBad, clientID, wsID)
		if err != nil {
			t.Fatal(err)
		}
		storedBad.ResultJSON = `{"sessionId":` // malformed JSON forces ProjectResponse error on legacy 1.2
		if err := h.engine.CommitHostReceipt(ctx, storedBad); err != nil {
			t.Fatal(err)
		}
		beforeBad, err := h.engine.GetHostReceipt(ctx, ns, cmdBad, clientID, wsID)
		if err != nil {
			t.Fatal(err)
		}
		_, he, status = doRPC(t, "1.2", hostapi.MethodDeleteSession, reqBad, metaBad)
		if status != http.StatusInternalServerError || he == nil || he.Code != hostapi.CodeInternal || he.Retry != hostapi.RetryAfterReconcile {
			t.Fatalf("projection-failure Route 3 reply: status=%d err=%+v, want 500 INTERNAL RetryAfterReconcile", status, he)
		}
		afterBad, err := h.engine.GetHostReceipt(ctx, ns, cmdBad, clientID, wsID)
		if err != nil {
			t.Fatal(err)
		}
		assertCanonicalUnchanged(t, beforeBad, afterBad)
		// execution.receipt still returns the committed tombstone receipt.
		envRec, he, status := doRPC(t, "1.2", hostapi.MethodCommandReceipt, hostapi.ReceiptRequest{
			Scope:            hostapi.Scope{WorkspaceID: wsID},
			CommandNamespace: ns,
			CommandID:        cmdBad,
		}, nil)
		if he != nil || status != http.StatusOK {
			t.Fatalf("receipt lookup after projection error: status=%d err=%v", status, he)
		}
		var rec hostapi.CommandReceipt
		if err := json.Unmarshal(envRec.Result, &rec); err != nil {
			t.Fatal(err)
		}
		if rec.Phase != hostapi.PhaseSettled || rec.Outcome != hostapi.OutcomeSucceeded || rec.Durability != hostapi.ReceiptDurabilityProcess {
			t.Fatalf("unexpected receipt after projection error: %+v", rec)
		}

		// Boundary check on prepareIPCResponse exact MaxPageBytes vs MaxPageBytes+1.
		exact := json.RawMessage(`"` + strings.Repeat("a", hostapi.MaxPageBytes-2) + `"`)
		if len(exact) != hostapi.MaxPageBytes {
			t.Fatalf("test setup len=%d want %d", len(exact), hostapi.MaxPageBytes)
		}
		if _, _, err := prepareIPCResponse(3, hostapi.MethodDaemonHealth, exact, nil); err != nil {
			t.Fatalf("exact MaxPageBytes rejected: %v", err)
		}
		over := json.RawMessage(`"` + strings.Repeat("a", hostapi.MaxPageBytes-1) + `"`)
		if _, _, err := prepareIPCResponse(3, hostapi.MethodDaemonHealth, over, nil); hostapi.CodeOf(err) != hostapi.CodePayloadTooLarge {
			t.Fatalf("MaxPageBytes+1 err=%v, want PAYLOAD_TOO_LARGE", err)
		}
	})

	t.Run("workspace_route3_handshake_pins_connection_and_projects", func(t *testing.T) {
		var socket net.Conn
		postPinned := func(route, header string, params any) (*hostapi.IPCResponse, hostapi.Code) {
			t.Helper()
			p, err := json.Marshal(params)
			if err != nil {
				t.Fatal(err)
			}
			body, err := json.Marshal(hostapi.IPCRequest{Params: p})
			if err != nil {
				t.Fatal(err)
			}
			req, err := http.NewRequest(http.MethodPost, "http://"+ExpectedIPCHost+route, bytes.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+tok)
			req.Header.Set("Content-Type", "application/json")
			if header != "" {
				req.Header.Set(hostapi.IPCHostAPIVersionHeader, header)
			}
			var used net.Conn
			req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) { used = info.Conn }}))
			res, err := h.httpCli.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			raw, err := io.ReadAll(res.Body)
			if err != nil {
				t.Fatal(err)
			}
			if socket != nil && used != socket {
				t.Fatal("request did not reuse pinned socket")
			}
			socket = used
			if res.StatusCode != http.StatusOK {
				var he hostapi.Error
				if err := json.Unmarshal(raw, &he); err != nil {
					t.Fatal(err)
				}
				return nil, he.Code
			}
			var env hostapi.IPCResponse
			if err := json.Unmarshal(raw, &env); err != nil {
				t.Fatal(err)
			}
			return &env, ""
		}

		hsEnv, code := postPinned("/host/handshake", "", hostapi.HandshakeRequest{
			HostAPI:    "1.2",
			ClientName: "route3-pin",
		})
		if code != "" {
			t.Fatalf("handshake 1.2 failed: %s", code)
		}
		var hsResp hostapi.HandshakeResponse
		if err := json.Unmarshal(hsEnv.Result, &hsResp); err != nil || hsResp.HostAPI != "1.2" {
			t.Fatalf("handshake negotiated %q: %v", hsResp.HostAPI, err)
		}
		if _, code := postPinned("/host/handshake", "", hostapi.HandshakeRequest{
			HostAPI:    "1.3",
			ClientName: "route3-pin",
		}); code != hostapi.CodeVersionIncompatible {
			t.Fatalf("handshake renegotiation code=%s, want VERSION_INCOMPATIBLE", code)
		}
		// Subsequent Route 3 receipt query on the pinned 1.2 socket without header must still project as 1.2.
		recEnv, code := postPinned("/host/v1/rpc/"+hostapi.MethodCommandReceipt, "", hostapi.ReceiptRequest{
			Scope:            hostapi.Scope{WorkspaceID: wsID},
			CommandNamespace: ns,
			CommandID:        "cmd-matrix-cleanup-pending",
		})
		if code != "" {
			t.Fatalf("pinned 1.2 workspace receipt failed: %s", code)
		}
		var got hostapi.CommandReceipt
		if err := json.Unmarshal(recEnv.Result, &got); err != nil {
			t.Fatal(err)
		}
		if got.Durability != hostapi.ReceiptDurabilityProcess || got.Outcome != hostapi.OutcomeUnknown {
			t.Fatalf("pinned 1.2 workspace receipt not projected: %+v", got)
		}
	})
}

// TestUnifiedIPCGlobalAndGrantGenerationProjectionMatrix inherits Opus U-1 as the global-path
// positive control (Route 2 global cleanup_pending + succeeded receipts + canonical DB/obligation/
// capacity invariance) and verifies outbound grant-generation revocation refuses disclosure on both
// Route 2 and Route 3 even when response projection runs at the wire boundary.
func TestUnifiedIPCGlobalAndGrantGenerationProjectionMatrix(t *testing.T) {
	t.Run("global_cleanup_pending_and_succeeded_positive_control", func(t *testing.T) {
		e := p2flEnv(t)
		id, tok := e.register(t, "owner", nil)
		ns := e.handshake(t, tok)
		ws := e.mustOpen(t, tok, ns, "open").Workspace.WorkspaceID
		db := p2oGlobalDB(t, e.daemonState)
		if _, err := db.Exec(`CREATE TRIGGER u_proj_fail_arm BEFORE INSERT ON global_cleanup_obligations BEGIN SELECT RAISE(ABORT,'injected'); END`); err != nil {
			t.Fatal(err)
		}
		if _, he := p2flClose(t, e, tok, ns, ws, "close"); p2oCode(he) != hostapi.CodeOutcomeUnknown {
			t.Fatalf("first close reply: %v", he)
		}
		if _, err := db.Exec(`DROP TRIGGER u_proj_fail_arm`); err != nil {
			t.Fatal(err)
		}
		e.stop(t)
		e.start(t)
		e.d.GlobalReceipts().SetRetentionPolicy(p2flPolicy)

		beforeClose := p2flGlobal(t, e.d, ns, "close", id)
		rowsBefore := len(p2flObligations(t, e.d))
		if beforeClose.Disposition != session.HostDispositionCleanupPending {
			t.Fatalf("precondition: close not cleanup_pending: %+v", beforeClose)
		}
		callGlobal := func(ver, method string, params any, cmd *hostapi.IPCCommandMeta) (json.RawMessage, *hostapi.Error) {
			t.Helper()
			p, _ := json.Marshal(params)
			body, _ := json.Marshal(hostapi.IPCRequest{Params: p, Command: cmd})
			req, err := http.NewRequest(http.MethodPost, "http://"+ExpectedIPCHost+"/host/v1/rpc/"+method, bytes.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			req.Host = ExpectedIPCHost
			req.Close = true
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+tok)
			if ver != "" {
				req.Header.Set(hostapi.IPCHostAPIVersionHeader, ver)
			}
			res, err := e.cli.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			raw, _ := io.ReadAll(res.Body)
			if res.StatusCode != http.StatusOK {
				var he hostapi.Error
				if err := json.Unmarshal(raw, &he); err != nil {
					t.Fatalf("%s status %d body %s", method, res.StatusCode, raw)
				}
				return nil, &he
			}
			var env hostapi.IPCResponse
			if err := json.Unmarshal(raw, &env); err != nil {
				t.Fatal(err)
			}
			return env.Result, nil
		}

		// Global cleanup_pending across "", 1.1, 1.2, 1.3 (inherited Opus U-1).
		for _, ver := range []string{"", "1.1", "1.2", "1.3"} {
			out, he := callGlobal(ver, hostapi.MethodCommandReceipt, hostapi.ReceiptRequest{CommandNamespace: ns, CommandID: "close"}, nil)
			if he != nil {
				t.Fatalf("global close receipt v%q: %v", ver, he)
			}
			var r hostapi.CommandReceipt
			if err := json.Unmarshal(out, &r); err != nil {
				t.Fatal(err)
			}
			if r.DispositionRef != "cleanup_pending" {
				t.Fatalf("global close v%q dispositionRef=%q, want cleanup_pending", ver, r.DispositionRef)
			}
			if ver == "1.3" {
				if r.Durability != hostapi.ReceiptDurabilityDurable {
					t.Fatalf("global close v1.3 durability=%q, want durable", r.Durability)
				}
			} else if r.Durability != hostapi.ReceiptDurabilityProcess || r.Outcome != hostapi.OutcomeUnknown {
				t.Fatalf("global close v%q overstates certainty: %+v", ver, r)
			}
		}

		// Global normal succeeded ("open") across 1.1, 1.2, 1.3.
		for _, ver := range []string{"1.1", "1.2", "1.3"} {
			out, he := callGlobal(ver, hostapi.MethodCommandReceipt, hostapi.ReceiptRequest{CommandNamespace: ns, CommandID: "open"}, nil)
			if he != nil {
				t.Fatalf("global open receipt v%q: %v", ver, he)
			}
			var r hostapi.CommandReceipt
			if err := json.Unmarshal(out, &r); err != nil {
				t.Fatal(err)
			}
			if r.Outcome != hostapi.OutcomeSucceeded {
				t.Errorf("global open v%q outcome=%q, want succeeded", ver, r.Outcome)
			}
			wantDur := hostapi.ReceiptDurabilityProcess
			if ver == "1.3" {
				wantDur = hostapi.ReceiptDurabilityDurable
			}
			if r.Durability != wantDur {
				t.Errorf("global open v%q durability=%q, want %q", ver, r.Durability, wantDur)
			}
		}

		// Legacy sockets still cannot reach ACK or workspace.close, and canonical global state + obligations + unresolved slot stay intact.
		for _, ver := range []string{"", "1.2"} {
			_, he := callGlobal(ver, hostapi.MethodAcknowledgeReceipt,
				hostapi.AcknowledgeReceiptRequest{CommandNamespace: ns, CommandID: "close"},
				&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "ack-legacy-" + ver})
			if p2oCode(he) != hostapi.CodeNotSupported {
				t.Fatalf("legacy ACK v%q: %v, want NOT_SUPPORTED", ver, he)
			}
		}
		_, ackErr := p2oAck(t, e, tok, hostapi.Scope{}, ns, "close")
		if p2oDetailReason(ackErr) != "cleanup_pending" {
			t.Fatalf("1.3 ACK released cleanup_pending: %v", ackErr)
		}
		afterClose := p2flGlobal(t, e.d, ns, "close", id)
		rowsAfter := len(p2flObligations(t, e.d))
		if afterClose.Phase != beforeClose.Phase || afterClose.Outcome != beforeClose.Outcome || afterClose.Disposition != beforeClose.Disposition || afterClose.ResultJSON != beforeClose.ResultJSON || rowsAfter != rowsBefore {
			t.Fatalf("global projection mutated durable state: before=%+v after=%+v rows %d->%d", beforeClose, afterClose, rowsBefore, rowsAfter)
		}
		ns2 := e.handshake(t, tok)
		if _, openErr := e.openWS(t, tok, ns2, "after-proj"); p2oDetailCapacity(openErr) != "unresolved" {
			t.Fatalf("unresolved capacity slot was released: %v", openErr)
		}
	})

	t.Run("grant_generation_change_refuses_projected_response_route2_and_route3", func(t *testing.T) {
		h := newIPCTestHarness(t, nil)
		ctx := context.Background()
		clientView, tok, err := h.clients.Register(RegisterOptions{
			PrincipalName:   "grant-gen-proj",
			Grants:          allIPCGrants(),
			WorkspaceScopes: []string{"*"},
		})
		if err != nil {
			t.Fatal(err)
		}
		clientID := clientView.ClientID
		wsID := h.facade.WorkspaceID()
		nsRec, err := h.engine.EnsureActiveHostNamespace(ctx, clientID, wsID)
		if err != nil {
			t.Fatal(err)
		}
		ns := nsRec.Namespace

		// Route 2: bump grant generation inside daemon handler before response publication.
		// Using ServeHTTP + httptest.ResponseRecorder isolates the HoldGeneration guard before
		// writeIPCResponse (on a live UDS socket SetGrants also severs the socket, which is covered
		// by auth_outbound_test.go).
		h.server.SetDaemonHandler(hostapi.MethodDaemonHealth, func(ctx context.Context, cli *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
			if _, gerr := h.clients.SetGrants(clientID, []string{hostapi.CapDaemonDetach}); gerr != nil {
				return nil, nil, gerr
			}
			return map[string]string{"status": "secret-health"}, nil, nil
		})
		bodyR2, _ := json.Marshal(hostapi.IPCRequest{Params: json.RawMessage(`{}`)})
		reqR2 := httptest.NewRequest(http.MethodPost, "http://"+ExpectedIPCHost+"/host/v1/rpc/"+hostapi.MethodDaemonHealth, bytes.NewReader(bodyR2))
		reqR2.Host = ExpectedIPCHost
		reqR2.Header.Set("Authorization", "Bearer "+tok)
		reqR2.Header.Set("Content-Type", "application/json")
		reqR2.Header.Set(hostapi.IPCHostAPIVersionHeader, "1.3")
		recR2 := httptest.NewRecorder()
		h.server.ServeHTTP(recR2, reqR2)
		rawR2 := recR2.Body.Bytes()
		var heR2 hostapi.Error
		if recR2.Code != http.StatusForbidden || json.Unmarshal(rawR2, &heR2) != nil || heR2.Code != hostapi.CodePermissionDenied {
			t.Fatalf("Route 2 grant-generation change: status=%d body=%s, want 403 PERMISSION_DENIED", recR2.Code, rawR2)
		}
		if strings.Contains(string(rawR2), "secret-health") {
			t.Fatalf("Route 2 leaked response payload after grant change: %s", rawR2)
		}

		// Restore full grants for Route 3 test.
		if _, err := h.clients.SetGrants(clientID, allIPCGrants()); err != nil {
			t.Fatal(err)
		}
		// Route 3: bump grant generation inside ResolveNamespace (after Capture+ObservedGeneration,
		// before deliverGuardedResponse/writeIPCResponse).
		rec := session.HostCommandReceipt{
			Namespace:    ns,
			CommandID:    "cmd-grant-gen-r3",
			PrincipalID:  clientID,
			WorkspaceID:  wsID,
			Method:       hostapi.MethodCreateSession,
			IntentDigest: "sha256:grant-gen-r3",
			SessionID:    "sess-gg-1",
			Phase:        session.HostReceiptSettled,
			Outcome:      "succeeded",
		}
		if _, _, err := h.engine.ReserveHostReceipt(ctx, rec); err != nil {
			t.Fatal(err)
		}
		if err := h.engine.CommitHostReceipt(ctx, rec); err != nil {
			t.Fatal(err)
		}
		h.server.cfg.ResolveNamespace = func(ctx context.Context, cid, namespace string) (string, string, error) {
			if _, gerr := h.clients.SetGrants(cid, []string{hostapi.CapDaemonDetach}); gerr != nil {
				return "", "", gerr
			}
			return session.HostNamespaceActive, namespace, nil
		}
		pR3, _ := json.Marshal(hostapi.ReceiptRequest{
			Scope:            hostapi.Scope{WorkspaceID: wsID},
			CommandNamespace: ns,
			CommandID:        "cmd-grant-gen-r3",
		})
		bodyR3, _ := json.Marshal(hostapi.IPCRequest{Params: pR3})
		reqR3 := httptest.NewRequest(http.MethodPost, "http://"+ExpectedIPCHost+"/host/v1/rpc/"+hostapi.MethodCommandReceipt, bytes.NewReader(bodyR3))
		reqR3.Host = ExpectedIPCHost
		reqR3.Header.Set("Authorization", "Bearer "+tok)
		reqR3.Header.Set("Content-Type", "application/json")
		reqR3.Header.Set(hostapi.IPCHostAPIVersionHeader, "1.2")
		recR3 := httptest.NewRecorder()
		h.server.ServeHTTP(recR3, reqR3)
		rawR3 := recR3.Body.Bytes()
		var heR3 hostapi.Error
		if recR3.Code != http.StatusForbidden || json.Unmarshal(rawR3, &heR3) != nil || heR3.Code != hostapi.CodePermissionDenied {
			t.Fatalf("Route 3 grant-generation change: status=%d body=%s, want 403 PERMISSION_DENIED", recR3.Code, rawR3)
		}
		if strings.Contains(string(rawR3), "sess-gg-1") {
			t.Fatalf("Route 3 leaked receipt sessionId after grant change: %s", rawR3)
		}
	})
}
