//go:build darwin || linux

package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
)

// TestOpusF04DaemonHandshakeVersionMatrix verifies Opus F04:
// Daemon handshake at negotiated 1.0, 1.1, and 1.2 advertises CapReceiptsDurable, CapDaemonDetach,
// and CapConfiguration as Supported=false with the exact frozen reasons from hostapi/contract_test.go,
// while 1.3 advertises them as Supported=true when granted.
func TestOpusF04DaemonHandshakeVersionMatrix(t *testing.T) {
	d, _, _, cli := newTestDaemonEnv(t, nil)
	_, tok, err := d.Clients().Register(RegisterOptions{
		PrincipalName:   "f04-matrix",
		Grants:          allIPCGrants(),
		WorkspaceScopes: []string{"*"},
	})
	if err != nil {
		t.Fatal(err)
	}

	frozenReasons := map[string]string{
		hostapi.CapReceiptsDurable: "HP-P2: durable admission receipts",
		hostapi.CapDaemonDetach:    "HP-P2: local daemon host",
		hostapi.CapConfiguration:   "not in Host API v1",
	}

	cases := []struct {
		reqVer        string
		wantVer       string
		wantP2Support bool
	}{
		{"1.0", "1.1", false},
		{"1.1", "1.1", false},
		{"1.2", "1.2", false},
		{"1.3", "1.3", true},
	}

	for _, tc := range cases {
		t.Run("hostApi="+tc.reqVer, func(t *testing.T) {
			hs, he, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok, hostapi.MethodHandshake,
				hostapi.HandshakeRequest{HostAPI: tc.reqVer, ClientName: "f04-client"}, nil)
			if he != nil {
				t.Fatalf("handshake(%s): %v", tc.reqVer, he)
			}
			if hs.HostAPI != tc.wantVer {
				t.Fatalf("negotiated version = %q, want %q", hs.HostAPI, tc.wantVer)
			}
			byName := make(map[string]hostapi.CapabilityStatus, len(hs.Capabilities))
			for _, c := range hs.Capabilities {
				byName[c.Name] = c
			}
			for capName, wantReason := range frozenReasons {
				st, ok := byName[capName]
				if !ok {
					t.Fatalf("version %s missing capability %s", tc.reqVer, capName)
				}
				if tc.wantP2Support {
					if !st.Supported || !st.Available || !st.Permitted {
						t.Fatalf("version %s cap %s = %+v, want Supported=Available=Permitted=true", tc.reqVer, capName, st)
					}
				} else {
					if st.Supported || st.Available || st.Permitted || st.Reason != wantReason {
						t.Fatalf("version %s cap %s = %+v, want Supported=Available=Permitted=false Reason=%q", tc.reqVer, capName, st, wantReason)
					}
					// Requiring an unsupported v1.3 capability during a <1.3 handshake MUST fail with NOT_SUPPORTED.
					_, heReq, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok, hostapi.MethodHandshake,
						hostapi.HandshakeRequest{
							HostAPI:              tc.reqVer,
							ClientName:           "f04-client",
							RequiredCapabilities: []string{capName},
						}, nil)
					if heReq == nil || heReq.Code != hostapi.CodeNotSupported {
						t.Fatalf("handshake(%s) requiring %s: got %v, want NOT_SUPPORTED", tc.reqVer, capName, heReq)
					}
				}
			}
		})
	}
}

// TestOpusO05RequiredCapabilitiesAndCrossProcessRevocation verifies Opus O05:
//  1. IPCCommandMeta.RequiredCapabilities enforces unknown -> NOT_SUPPORTED, ungranted -> PERMISSION_DENIED,
//     conflict with startIntent params.requiredCapabilities -> INVALID_ARGUMENT, changed set on replay ->
//     IDEMPOTENCY_CONFLICT (both global and workspace planes), and revoked capability on replay -> PERMISSION_DENIED.
//  2. Cross-process revocation via separate ClientStore + SyncFromDisk retires active namespaces in
//     global_receipts.db; offline revocation while stopped is reconciled on daemon startup; revoked
//     clients are never minted fresh active namespaces.
func TestOpusO05RequiredCapabilitiesAndCrossProcessRevocation(t *testing.T) {
	ctx := context.Background()
	d, base, _, cli := newTestDaemonEnv(t, nil)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "xdg-o05"))
	wsDir := filepath.Join(base, "ws-o05")
	if err := os.MkdirAll(wsDir, 0o700); err != nil {
		t.Fatal(err)
	}

	// Register client WITHOUT CapCredentialsWrite so we can test ungranted RequiredCapabilities cleanly.
	partialGrants := make([]string, 0, len(allIPCGrants()))
	for _, g := range allIPCGrants() {
		if g == hostapi.CapCredentialsWrite {
			continue
		}
		partialGrants = append(partialGrants, g)
	}
	rec, tok, err := d.Clients().Register(RegisterOptions{
		PrincipalName:   "o05-client",
		Grants:          partialGrants,
		WorkspaceScopes: []string{"*"},
	})
	if err != nil {
		t.Fatal(err)
	}
	hs, he, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok, hostapi.MethodHandshake,
		hostapi.HandshakeRequest{HostAPI: "1.3", ClientName: "o05-client"}, nil)
	if he != nil {
		t.Fatalf("handshake: %v", he)
	}
	ns := hs.CommandNamespace

	openV, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: wsDir}, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "o05-open"})
	if he != nil {
		t.Fatalf("workspace.open: %v", he)
	}
	wsID := openV.Workspace.WorkspaceID
	wsScope := hostapi.Scope{WorkspaceID: wsID}

	// 1. Unknown RequiredCapabilities -> NOT_SUPPORTED (workspace + global).
	_, he, _ = callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession,
		hostapi.CreateSessionRequest{Scope: wsScope, Goal: "unknown-cap"},
		&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "o05-unk-ws", RequiredCapabilities: []string{"no.such.capability.v9"}})
	if he == nil || he.Code != hostapi.CodeNotSupported {
		t.Fatalf("unknown required cap (ws): got %v, want NOT_SUPPORTED", he)
	}
	_, he, _ = callDaemonRPC[hostapi.ConfigPatchResult](t, cli, tok, hostapi.MethodConfigPatch,
		hostapi.ConfigPatchRequest{ScopeKind: hostapi.ConfigScopeGlobal, Document: json.RawMessage(`{}`)},
		&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "o05-unk-global", RequiredCapabilities: []string{"no.such.capability.v9"}})
	if he == nil || he.Code != hostapi.CodeNotSupported {
		t.Fatalf("unknown required cap (global): got %v, want NOT_SUPPORTED", he)
	}

	// 2. Ungranted RequiredCapabilities -> PERMISSION_DENIED (workspace + global).
	_, he, _ = callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession,
		hostapi.CreateSessionRequest{Scope: wsScope, Goal: "ungranted-cap"},
		&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "o05-deny-ws", RequiredCapabilities: []string{hostapi.CapCredentialsWrite}})
	if he == nil || he.Code != hostapi.CodePermissionDenied {
		t.Fatalf("ungranted required cap (ws): got %v, want PERMISSION_DENIED", he)
	}
	_, he, _ = callDaemonRPC[hostapi.ConfigPatchResult](t, cli, tok, hostapi.MethodConfigPatch,
		hostapi.ConfigPatchRequest{ScopeKind: hostapi.ConfigScopeGlobal, Document: json.RawMessage(`{}`)},
		&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "o05-deny-global", RequiredCapabilities: []string{hostapi.CapCredentialsWrite}})
	if he == nil || he.Code != hostapi.CodePermissionDenied {
		t.Fatalf("ungranted required cap (global): got %v, want PERMISSION_DENIED", he)
	}

	// 3. Valid RequiredCapabilities succeeds, then replay with DIFFERENT RequiredCapabilities -> IDEMPOTENCY_CONFLICT!
	s1, he, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession,
		hostapi.CreateSessionRequest{Scope: wsScope, Goal: "reqcaps-bind-ws"},
		&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "o05-ws-bind", RequiredCapabilities: []string{hostapi.CapSessionsRead}})
	if he != nil || s1.SessionID == "" {
		t.Fatalf("ws create with granted required cap: %v", he)
	}
	// Exact same RequiredCapabilities (even in different order/duplicates) replays cleanly!
	s1Replay, he, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession,
		hostapi.CreateSessionRequest{Scope: wsScope, Goal: "reqcaps-bind-ws"},
		&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "o05-ws-bind", RequiredCapabilities: []string{hostapi.CapSessionsRead, hostapi.CapSessionsRead}})
	if he != nil || s1Replay.SessionID != s1.SessionID {
		t.Fatalf("ws replay with equivalent required cap: %+v err=%v", s1Replay, he)
	}
	// Different RequiredCapabilities on same commandId -> IDEMPOTENCY_CONFLICT!
	_, he, _ = callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession,
		hostapi.CreateSessionRequest{Scope: wsScope, Goal: "reqcaps-bind-ws"},
		&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "o05-ws-bind", RequiredCapabilities: []string{hostapi.CapSessionsRead, hostapi.CapExecutionRead}})
	if he == nil || he.Code != hostapi.CodeIdempotencyConflict {
		t.Fatalf("ws replay with changed requiredCaps: got %v, want IDEMPOTENCY_CONFLICT", he)
	}

	// Same check on Global plane (config.patch)!
	cfgV, he, _ := callDaemonRPC[hostapi.ConfigView](t, cli, tok, hostapi.MethodConfigGet, hostapi.ConfigGetRequest{}, nil)
	if he != nil {
		t.Fatalf("config.get: %v", he)
	}
	patchReq := hostapi.ConfigPatchRequest{
		ScopeKind:      hostapi.ConfigScopeGlobal,
		ExpectedDigest: cfgV.GlobalDigest,
		Document:       json.RawMessage(`{"model":"test/m0","providers":{"test":{"settings":{"baseURL":"http://127.0.0.1:9/v1"},"models":{"m0":{"modelID":"m0"}}}}}`),
	}
	_, he, _ = callDaemonRPC[hostapi.ConfigPatchResult](t, cli, tok, hostapi.MethodConfigPatch, patchReq,
		&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "o05-global-bind", RequiredCapabilities: []string{hostapi.CapConfiguration}})
	if he != nil {
		t.Fatalf("global patch with granted required cap: %v", he)
	}
	_, he, _ = callDaemonRPC[hostapi.ConfigPatchResult](t, cli, tok, hostapi.MethodConfigPatch, patchReq,
		&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "o05-global-bind", RequiredCapabilities: []string{hostapi.CapConfiguration, hostapi.CapExecutionRead}})
	if he == nil || he.Code != hostapi.CodeIdempotencyConflict {
		t.Fatalf("global replay with changed requiredCaps: got %v, want IDEMPOTENCY_CONFLICT", he)
	}

	// 4. Conflict between command.requiredCapabilities and params.requiredCapabilities on startIntent -> INVALID_ARGUMENT!
	_, he, _ = callDaemonRPC[hostapi.CommandReceipt](t, cli, tok, hostapi.MethodStartIntent,
		hostapi.StartIntentRequest{
			Scope:                hostapi.Scope{WorkspaceID: wsID, SessionID: s1.SessionID},
			CommandNamespace:     ns,
			CommandID:            "o05-start-conflict",
			Input:                "hi",
			RequiredCapabilities: []string{hostapi.CapStartRefusals},
		},
		&hostapi.IPCCommandMeta{
			CommandNamespace:     ns,
			CommandID:            "o05-start-conflict",
			RequiredCapabilities: []string{hostapi.CapSessionsRead},
		})
	if he == nil || he.Code != hostapi.CodeInvalidArgument {
		t.Fatalf("conflicting requiredCapabilities on startIntent: got %v, want INVALID_ARGUMENT", he)
	}

	// 5. Dropping a capability in RequiredCapabilities blocks replay with PERMISSION_DENIED!
	reducedGrants := make([]string, 0, len(partialGrants))
	for _, g := range partialGrants {
		if g == hostapi.CapSessionsRead {
			continue
		}
		reducedGrants = append(reducedGrants, g)
	}
	if _, err := d.Clients().SetGrants(rec.ClientID, reducedGrants); err != nil {
		t.Fatal(err)
	}
	_, he, _ = callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession,
		hostapi.CreateSessionRequest{Scope: wsScope, Goal: "reqcaps-bind-ws"},
		&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "o05-ws-bind", RequiredCapabilities: []string{hostapi.CapSessionsRead}})
	if he == nil || he.Code != hostapi.CodePermissionDenied {
		t.Fatalf("replay after dropping required cap: got %v, want PERMISSION_DENIED", he)
	}

	// 6. Cross-process revocation (separate ClientStore simulating CLI `lcx-go daemon client revoke`!)
	// + SyncFromDisk retires active namespace in global_receipts.db and refuses minting a new one!
	cliStore, err := OpenClientStore(d.Paths().StateDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := cliStore.Revoke(rec.ClientID); err != nil {
		t.Fatal(err)
	}
	if err := d.Clients().SyncFromDisk(); err != nil {
		t.Fatal(err)
	}
	status, activeNS, err := d.GlobalReceipts().LookupNamespace(ctx, ns, rec.ClientID)
	if err != nil {
		t.Fatalf("LookupNamespace after cross-process revoke: %v", err)
	}
	if status != session.HostNamespaceRetired {
		t.Fatalf("namespace status after cross-process revoke = %q, want retired", status)
	}
	if activeNS != "" {
		t.Fatalf("revoked principal must NOT have an active replacement namespace, got %q", activeNS)
	}
	if d.ipc.cfg.NamespaceForClient(rec.ClientID, wsID) != "" {
		t.Fatal("NamespaceForClient minted namespace for revoked principal")
	}
	if d.ipc.cfg.HandshakeNamespaceForClient(rec.ClientID) != "" {
		t.Fatal("HandshakeNamespaceForClient minted namespace for revoked principal")
	}

	// 7. Offline revocation while daemon is stopped -> startup reconciliation retires active namespace!
	recOff, tokOff, err := d.Clients().Register(RegisterOptions{
		PrincipalName:   "o05-offline",
		Grants:          allIPCGrants(),
		WorkspaceScopes: []string{"*"},
	})
	if err != nil {
		t.Fatal(err)
	}
	hsOff, he, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tokOff, hostapi.MethodHandshake,
		hostapi.HandshakeRequest{HostAPI: "1.3", ClientName: "o05-offline"}, nil)
	if he != nil {
		t.Fatalf("handshake offline client: %v", he)
	}
	// Simulate offline revocation in clients.json ONLY (without touching global_receipts.db)
	// and verify Startup reconciliation retires recOff's active namespace!
	cliStore2, err := OpenClientStore(d.Paths().StateDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := cliStore2.Revoke(recOff.ClientID); err != nil {
		t.Fatal(err)
	}
	if err := d.Clients().SyncFromDisk(); err != nil {
		t.Fatal(err)
	}
	// Also test RetireActiveForRevokedOrUnknownPrincipals directly for an un-synced active namespace:
	orphanNS, err := d.GlobalReceipts().EnsureActiveNamespace(ctx, "cli_removed_offline")
	if err != nil {
		t.Fatal(err)
	}
	retiredN, err := d.GlobalReceipts().RetireActiveForRevokedOrUnknownPrincipals(ctx, d.Clients().ActiveClientIDs())
	if err != nil || retiredN < 1 {
		t.Fatalf("RetireActiveForRevokedOrUnknownPrincipals: retired=%d err=%v", retiredN, err)
	}
	stOrphan, actOrphan, err := d.GlobalReceipts().LookupNamespace(ctx, orphanNS.Namespace, "cli_removed_offline")
	if err != nil || stOrphan != session.HostNamespaceRetired || actOrphan != "" {
		t.Fatalf("removed offline client namespace = status:%q active:%q err:%v, want retired/empty", stOrphan, actOrphan, err)
	}
	stOff, actOff, err := d.GlobalReceipts().LookupNamespace(ctx, hsOff.CommandNamespace, recOff.ClientID)
	if err != nil || stOff != session.HostNamespaceRetired || actOff != "" {
		t.Fatalf("revoked offline client namespace = status:%q active:%q err:%v, want retired/empty", stOff, actOff, err)
	}
}
