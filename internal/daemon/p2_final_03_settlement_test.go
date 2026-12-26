//go:build darwin || linux

package daemon

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

func solOpenF03(t *testing.T) (*Daemon, string, string, func(string) *hostapi.IPCCommandMeta, func(string, any, *hostapi.IPCCommandMeta) (hostapi.SessionView, *hostapi.Error), func(string) hostapi.WorkspaceOpenView) {
	t.Helper()
	d, base, _, cli := newTestDaemonEnv(t, nil)
	ws := filepath.Join(base, "w")
	if err := os.Mkdir(ws, 0o700); err != nil {
		t.Fatal(err)
	}
	rec, tok, err := d.Clients().Register(RegisterOptions{PrincipalName: "sol-local-test", Grants: allIPCGrants(), WorkspaceScopes: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	hs, he, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok, hostapi.MethodHandshake, hostapi.HandshakeRequest{HostAPI: "1.3", ClientName: "sol-local-test"}, nil)
	if he != nil || hs.CommandNamespace == "" {
		t.Fatalf("handshake: %v", he)
	}
	cmd := func(id string) *hostapi.IPCCommandMeta {
		return &hostapi.IPCCommandMeta{CommandNamespace: hs.CommandNamespace, CommandID: id}
	}
	call := func(method string, p any, c *hostapi.IPCCommandMeta) (hostapi.SessionView, *hostapi.Error) {
		v, e, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok, method, p, c)
		return v, e
	}
	open := func(id string) hostapi.WorkspaceOpenView {
		v, e, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen, hostapi.WorkspaceOpenRequest{Path: ws}, cmd(id))
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	return d, ws, rec.ClientID, cmd, call, open
}

// Inherited verbatim from Sol cross-review probe (SOL-P2-F03 / P2-FINAL-03):
// Post-effect workspace receipt settlement write failure after committed session.create MUST return
// OUTCOME_UNKNOWN (never INTERNAL) while preserving the durable reserved fence.
func TestSolWorkspaceReceiptWriteFailureAfterCreate(t *testing.T) {
	ctx := context.Background()
	d, _, principal, cmd, call, open := solOpenF03(t)
	view := open("open-for-fault")
	id := view.Workspace.WorkspaceID
	engine := d.Workspaces().Engines()[id]
	db, err := sql.Open("sqlite3", engine.Health().Database)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.ExecContext(ctx, `CREATE TRIGGER sol_fail_settlement BEFORE UPDATE ON host_command_receipts WHEN NEW.command_id='settlement-fault' AND NEW.phase='settled' BEGIN SELECT RAISE(ABORT,'sol injected receipt persistence failure'); END`); err != nil {
		t.Fatal(err)
	}
	req := hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: id}, Goal: "sol inert settlement check"}
	key := cmd("settlement-fault")
	_, he := call(hostapi.MethodCreateSession, req, key)
	list, err := engine.ListSessions(ctx, 10, 0)
	if err != nil || len(list) != 1 || list[0].Goal != req.Goal {
		t.Fatalf("side effect precondition: count=%d err=%v", len(list), err)
	}
	r, err := engine.GetHostReceipt(ctx, key.CommandNamespace, key.CommandID, principal, id)
	if err != nil || r.Phase != session.HostReceiptReserved {
		t.Fatalf("unexpected receipt: phase=%s err=%v", r.Phase, err)
	}
	if he == nil || he.Code != hostapi.CodeOutcomeUnknown {
		t.Fatalf("first response after committed create: %v (want OUTCOME_UNKNOWN); durable phase=%s", he, r.Phase)
	}
}

// TestP2Final03SettlementTruthRecoveryRevocationAndGlobalMatrix verifies:
//  1. Workspace SQLite settlement write failure -> OUTCOME_UNKNOWN (zero unpersisted settled details),
//     same-ID retry never re-executes, normal restart reconciles reserved -> settled/outcome_unknown.
//  2. Global SQLite settlement write failure -> OUTCOME_UNKNOWN (zero unpersisted settled details),
//     same-ID retry never re-executes, normal restart reconciles reserved -> settled/outcome_unknown.
//  3. Concurrent revocation during post-effect failure/settlement returns PERMISSION_DENIED with zero
//     disclosure (no committed result, no reconciliation receipt details) in both planes.
//  4. Opus O02 & F03: session.delete post-effect tombstone commit failure -> OUTCOME_UNKNOWN;
//     crash-recovered delete settles to tombstone/succeeded ONLY when privacy fence is cleaned and
//     session row is purged (never vacuously promoted when fence is missing or uncleaned).
//  5. Opus O01, O03 & remaining global IPC mutations post-effect truth (workspace.open/release/close,
//     config.trust.set, credentials.delete, daemon.drain, and config.patch pre-publish rejection).
func TestP2Final03SettlementTruthRecoveryRevocationAndGlobalMatrix(t *testing.T) {
	t.Run("WorkspaceCommitFailureRetryAndNormalRestart", func(t *testing.T) {
		ctx := context.Background()
		d, base, _, cli := newTestDaemonEnv(t, nil)
		wsDir := filepath.Join(base, "ws-f03")
		if err := os.MkdirAll(wsDir, 0o700); err != nil {
			t.Fatal(err)
		}
		rec, tok, err := d.Clients().Register(RegisterOptions{
			PrincipalName:   "f03-ws",
			Grants:          allIPCGrants(),
			WorkspaceScopes: []string{"*"},
		})
		if err != nil {
			t.Fatal(err)
		}
		hs, he, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok, hostapi.MethodHandshake,
			hostapi.HandshakeRequest{HostAPI: "1.3", ClientName: "f03-ws"}, nil)
		if he != nil {
			t.Fatalf("handshake: %v", he)
		}
		ns := hs.CommandNamespace
		openV, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
			hostapi.WorkspaceOpenRequest{Path: wsDir}, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "open-1"})
		if he != nil {
			t.Fatalf("open: %v", he)
		}
		wsID := openV.Workspace.WorkspaceID
		eng := d.Workspaces().Engines()[wsID]
		db, err := sql.Open("sqlite3", eng.Health().Database)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.ExecContext(ctx, `CREATE TRIGGER fail_ws_settle BEFORE UPDATE ON host_command_receipts
			WHEN NEW.command_id='ws-settle-fail' AND NEW.phase='settled'
			BEGIN SELECT RAISE(ABORT, 'injected ws settlement write failure'); END`); err != nil {
			t.Fatal(err)
		}

		req := hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, Goal: "must-create-once"}
		meta := &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "ws-settle-fail"}
		_, he, _ = callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession, req, meta)
		if he == nil || he.Code != hostapi.CodeOutcomeUnknown {
			t.Fatalf("1st response: got %v, want OUTCOME_UNKNOWN", he)
		}
		if len(he.Details) != 0 {
			t.Fatalf("must not attach unpersisted settled receipt details on write failure: details=%s", string(he.Details))
		}
		// Same-ID retry BEFORE restart MUST return OUTCOME_UNKNOWN and NOT create a second session.
		_, heRetry, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession, req, meta)
		if heRetry == nil || heRetry.Code != hostapi.CodeOutcomeUnknown {
			t.Fatalf("retry before restart: got %v, want OUTCOME_UNKNOWN", heRetry)
		}
		list, err := eng.ListSessions(ctx, 10, 0)
		if err != nil || len(list) != 1 {
			t.Fatalf("sessions after retry = %d (err=%v), want exactly 1", len(list), err)
		}
		// command.receipt honestly reports reserved phase before restart.
		rcpt, he, _ := callDaemonRPC[hostapi.CommandReceipt](t, cli, tok, hostapi.MethodCommandReceipt,
			hostapi.ReceiptRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, CommandNamespace: ns, CommandID: "ws-settle-fail"}, nil)
		if he != nil || rcpt.Phase != hostapi.PhaseAdmitted || rcpt.DispositionRef != "reserved" {
			t.Fatalf("command.receipt before restart = %+v err=%v, want admitted/reserved", rcpt, he)
		}

		// Drop fault trigger and perform a normal workspace close + reopen (restart).
		if _, err := db.ExecContext(ctx, `DROP TRIGGER fail_ws_settle`); err != nil {
			t.Fatal(err)
		}
		if _, he, _ := callDaemonRPC[hostapi.WorkspaceCloseResult](t, cli, tok, hostapi.MethodWorkspaceClose,
			hostapi.WorkspaceCloseRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, Confirm: true},
			&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "close-1"}); he != nil {
			t.Fatalf("close: %v", he)
		}
		if _, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
			hostapi.WorkspaceOpenRequest{Path: wsDir},
			&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "open-2"}); he != nil {
			t.Fatalf("reopen: %v", he)
		}
		eng2 := d.Workspaces().Engines()[wsID]
		rAfter, err := eng2.GetHostReceipt(ctx, ns, "ws-settle-fail", rec.ClientID, wsID)
		if err != nil || rAfter.Phase != session.HostReceiptSettled || rAfter.Disposition != session.HostDispositionOutcomeUnknown {
			t.Fatalf("receipt after normal restart = %+v err=%v, want settled/outcome_unknown", rAfter, err)
		}
		// Same-ID retry AFTER restart STILL returns OUTCOME_UNKNOWN and creates zero extra sessions!
		_, heAfter, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession, req, meta)
		if heAfter == nil || heAfter.Code != hostapi.CodeOutcomeUnknown {
			t.Fatalf("retry after restart: got %v, want OUTCOME_UNKNOWN", heAfter)
		}
		list2, err := eng2.ListSessions(ctx, 10, 0)
		if err != nil || len(list2) != 1 {
			t.Fatalf("sessions after restart retry = %d (err=%v), want 1", len(list2), err)
		}
	})

	t.Run("GlobalCommitFailureRetryAndNormalRestart", func(t *testing.T) {
		ctx := context.Background()
		d, base, _, cli := newTestDaemonEnv(t, nil)
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "xdg-cfg"))
		rec, tok, err := d.Clients().Register(RegisterOptions{
			PrincipalName:   "f03-global",
			Grants:          allIPCGrants(),
			WorkspaceScopes: []string{"*"},
		})
		if err != nil {
			t.Fatal(err)
		}
		hs, he, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok, hostapi.MethodHandshake,
			hostapi.HandshakeRequest{HostAPI: "1.3", ClientName: "f03-global"}, nil)
		if he != nil {
			t.Fatalf("handshake: %v", he)
		}
		ns := hs.CommandNamespace

		gdb, err := sql.Open("sqlite3", d.GlobalReceipts().Path())
		if err != nil {
			t.Fatal(err)
		}
		defer gdb.Close()
		if _, err := gdb.ExecContext(ctx, `CREATE TRIGGER fail_global_settle BEFORE UPDATE ON host_command_receipts
			WHEN NEW.command_id='global-settle-fail' AND NEW.phase='settled'
			BEGIN SELECT RAISE(ABORT, 'injected global settlement write failure'); END`); err != nil {
			t.Fatal(err)
		}

		cfgBefore, he, _ := callDaemonRPC[hostapi.ConfigView](t, cli, tok, hostapi.MethodConfigGet, hostapi.ConfigGetRequest{}, nil)
		if he != nil {
			t.Fatalf("config.get: %v", he)
		}
		patchReq := hostapi.ConfigPatchRequest{
			ScopeKind:      hostapi.ConfigScopeGlobal,
			ExpectedDigest: cfgBefore.GlobalDigest,
			Document:       json.RawMessage(`{"model":"deepseek/v4.1","providers":{"deepseek":{"models":{"v4.1":{}}}}}`),
		}
		meta := &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "global-settle-fail"}
		_, he, _ = callDaemonRPC[hostapi.ConfigPatchResult](t, cli, tok, hostapi.MethodConfigPatch, patchReq, meta)
		if he == nil || he.Code != hostapi.CodeOutcomeUnknown {
			t.Fatalf("global commit failure 1st response: got %v, want OUTCOME_UNKNOWN (NEVER INTERNAL)", he)
		}
		if len(he.Details) != 0 {
			t.Fatalf("must not fabricate settled receipt details on global commit failure: %s", string(he.Details))
		}
		r, err := d.GlobalReceipts().Get(ctx, ns, "global-settle-fail", rec.ClientID)
		if err != nil || r.Phase != session.HostReceiptReserved {
			t.Fatalf("global receipt after write failure = %+v err=%v, want reserved", r, err)
		}
		// Same-ID retry returns OUTCOME_UNKNOWN and does NOT re-execute (which would fail CAS!).
		_, heRetry, _ := callDaemonRPC[hostapi.ConfigPatchResult](t, cli, tok, hostapi.MethodConfigPatch, patchReq, meta)
		if heRetry == nil || heRetry.Code != hostapi.CodeOutcomeUnknown {
			t.Fatalf("global retry before restart: got %v, want OUTCOME_UNKNOWN", heRetry)
		}
		// Drop trigger and run ReconcileOrphaned (normal daemon startup recovery).
		if _, err := gdb.ExecContext(ctx, `DROP TRIGGER fail_global_settle`); err != nil {
			t.Fatal(err)
		}
		n, err := d.GlobalReceipts().ReconcileOrphaned(ctx)
		if err != nil || n < 1 {
			t.Fatalf("ReconcileOrphaned: n=%d err=%v", n, err)
		}
		rAfter, err := d.GlobalReceipts().Get(ctx, ns, "global-settle-fail", rec.ClientID)
		if err != nil || rAfter.Phase != session.HostReceiptSettled || rAfter.Disposition != session.HostDispositionOutcomeUnknown {
			t.Fatalf("global receipt after recovery = %+v err=%v, want settled/outcome_unknown", rAfter, err)
		}
	})

	t.Run("RevocationDuringPostEffectFailureReturnsPermissionDeniedZeroDisclosure", func(t *testing.T) {
		ctx := context.Background()
		d, base, _, cli := newTestDaemonEnv(t, nil)
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "xdg-rev"))
		wsDir := filepath.Join(base, "ws-rev")
		if err := os.MkdirAll(wsDir, 0o700); err != nil {
			t.Fatal(err)
		}
		rec, tok, err := d.Clients().Register(RegisterOptions{
			PrincipalName:   "rev-global",
			Grants:          allIPCGrants(),
			WorkspaceScopes: []string{"*"},
		})
		if err != nil {
			t.Fatal(err)
		}
		hs, he, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok, hostapi.MethodHandshake,
			hostapi.HandshakeRequest{HostAPI: "1.3", ClientName: "rev-global"}, nil)
		if he != nil {
			t.Fatalf("handshake: %v", he)
		}
		ns := hs.CommandNamespace

		// Global plane A (HTTP handler layer, even without socket severing): drop client's grant mid-call
		// during post-effect failure -> serveDaemonHandler MUST return PERMISSION_DENIED with zero details!
		cfgBefore, he, _ := callDaemonRPC[hostapi.ConfigView](t, cli, tok, hostapi.MethodConfigGet, hostapi.ConfigGetRequest{}, nil)
		if he != nil {
			t.Fatalf("config.get: %v", he)
		}
		clientObj, aerr := d.Clients().Authenticate(tok)
		if aerr != nil {
			t.Fatalf("authenticate failed: %v", aerr)
		}
		d.testPostEffectHook = func(method string) error {
			if method == hostapi.MethodConfigPatch {
				clientObj.Gate.SetGrants(nil)
				return errors.New("post-effect failure concurrent with grant drop")
			}
			return nil
		}
		patchBody, _ := json.Marshal(hostapi.IPCRequest{
			Params:  json.RawMessage(`{"scopeKind":"global","expectedDigest":"` + cfgBefore.GlobalDigest + `","document":{"model":"test/m0","providers":{"test":{"settings":{"baseURL":"http://127.0.0.1:9/v1"},"models":{"m0":{"modelID":"m0"}}}}}}`),
			Command: &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "rev-global-patch"},
		})
		recHTTP := httptest.NewRecorder()
		reqHTTP := httptest.NewRequest(http.MethodPost, "http://lumencortex.local/host/v1/rpc/"+hostapi.MethodConfigPatch, bytes.NewReader(patchBody))
		reqHTTP.Header.Set("Authorization", "Bearer "+tok)
		reqHTTP.Header.Set("Content-Type", "application/json")
		reqHTTP.Header.Set(hostapi.IPCHostAPIVersionHeader, hostapi.APIVersion)
		reqHTTP.Host = "lumencortex.local"
		d.ipc.ServeHTTP(recHTTP, reqHTTP)
		d.testPostEffectHook = nil
		var errRespA hostapi.Error
		if err := json.Unmarshal(recHTTP.Body.Bytes(), &errRespA); err != nil {
			t.Fatalf("decode grant-drop response %q: %v", recHTTP.Body.String(), err)
		}
		if recHTTP.Code == http.StatusOK || errRespA.Code != hostapi.CodePermissionDenied {
			t.Fatalf("grant-dropped client during global post-effect error: status=%d err=%+v, want PERMISSION_DENIED", recHTTP.Code, errRespA)
		}
		if len(errRespA.Details) != 0 {
			t.Fatalf("revoked global response leaked details: %s", string(errRespA.Details))
		}
		// Global plane B: full client revocation severs active connection (EOF = zero bytes disclosed) or returns PERMISSION_DENIED!
		rec2, tok2, err := d.Clients().Register(RegisterOptions{
			PrincipalName:   "rev-global-full",
			Grants:          allIPCGrants(),
			WorkspaceScopes: []string{"*"},
		})
		if err != nil {
			t.Fatal(err)
		}
		hs2, he2, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok2, hostapi.MethodHandshake,
			hostapi.HandshakeRequest{HostAPI: "1.3", ClientName: "rev-global-full"}, nil)
		if he2 != nil {
			t.Fatalf("handshake2: %v", he2)
		}
		cfgNow, he2, _ := callDaemonRPC[hostapi.ConfigView](t, cli, tok2, hostapi.MethodConfigGet, hostapi.ConfigGetRequest{}, nil)
		if he2 != nil {
			t.Fatalf("config.get2: %v", he2)
		}
		d.testPostEffectHook = func(method string) error {
			if method == hostapi.MethodConfigPatch {
				_ = d.Clients().Revoke(rec2.ClientID)
				return errors.New("post-effect failure concurrent with full revocation")
			}
			return nil
		}
		rawReq, _ := json.Marshal(hostapi.IPCRequest{
			Params:  json.RawMessage(`{"scopeKind":"global","expectedDigest":"` + cfgNow.GlobalDigest + `","document":{"model":"test/m1","providers":{"test":{"settings":{"baseURL":"http://127.0.0.1:9/v1"},"models":{"m1":{"modelID":"m1"}}}}}}`),
			Command: &hostapi.IPCCommandMeta{CommandNamespace: hs2.CommandNamespace, CommandID: "rev-global-full-patch"},
		})
		httpReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, "http://lumencortex.local/host/v1/rpc/"+hostapi.MethodConfigPatch, bytes.NewReader(rawReq))
		httpReq.Header.Set("Authorization", "Bearer "+tok2)
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set(hostapi.IPCHostAPIVersionHeader, hostapi.APIVersion)
		httpResp, httpErr := cli.Do(httpReq)
		d.testPostEffectHook = nil
		if httpErr == nil {
			defer httpResp.Body.Close()
			var errResp hostapi.Error
			_ = json.NewDecoder(httpResp.Body).Decode(&errResp)
			if httpResp.StatusCode == http.StatusOK || errResp.Code != hostapi.CodePermissionDenied || len(errResp.Details) != 0 {
				t.Fatalf("full revocation during post-effect returned non-safe response: status=%d err=%+v", httpResp.StatusCode, errResp)
			}
		}
		_ = rec
	})

	t.Run("DeleteSessionCommitFailureO02AndCrashRecoveryF03", func(t *testing.T) {
		ctx := context.Background()
		d, base, _, cli := newTestDaemonEnv(t, nil)
		wsDir := filepath.Join(base, "ws-del")
		if err := os.MkdirAll(wsDir, 0o700); err != nil {
			t.Fatal(err)
		}
		rec, tok, err := d.Clients().Register(RegisterOptions{
			PrincipalName:   "del-client",
			Grants:          allIPCGrants(),
			WorkspaceScopes: []string{"*"},
		})
		if err != nil {
			t.Fatal(err)
		}
		hs, he, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok, hostapi.MethodHandshake,
			hostapi.HandshakeRequest{HostAPI: "1.3", ClientName: "del-client"}, nil)
		if he != nil {
			t.Fatalf("handshake: %v", he)
		}
		ns := hs.CommandNamespace
		openV, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
			hostapi.WorkspaceOpenRequest{Path: wsDir}, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "open-del"})
		if he != nil {
			t.Fatalf("open: %v", he)
		}
		wsID := openV.Workspace.WorkspaceID
		eng := d.Workspaces().Engines()[wsID]

		// Part A (Opus O02): post-delete tombstone commit failure MUST return OUTCOME_UNKNOWN (never OK!).
		s1, he, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession,
			hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, Goal: "delete-o02"},
			&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "create-o02"})
		if he != nil {
			t.Fatalf("create s1: %v", he)
		}
		db, err := sql.Open("sqlite3", eng.Health().Database)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.ExecContext(ctx, `CREATE TRIGGER fail_del_tombstone BEFORE UPDATE ON host_command_receipts
			WHEN NEW.command_id='del-o02' AND NEW.phase='tombstone'
			BEGIN SELECT RAISE(ABORT, 'injected delete tombstone commit failure'); END`); err != nil {
			t.Fatal(err)
		}
		_, heDel, _ := callDaemonRPC[hostapi.DeleteSessionResult](t, cli, tok, hostapi.MethodDeleteSession,
			hostapi.DeleteSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsID, SessionID: s1.SessionID}},
			&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "del-o02"})
		if heDel == nil || heDel.Code != hostapi.CodeOutcomeUnknown {
			t.Fatalf("O02 delete tombstone commit failure: got %v, want OUTCOME_UNKNOWN", heDel)
		}
		if _, err := db.ExecContext(ctx, `DROP TRIGGER fail_del_tombstone`); err != nil {
			t.Fatal(err)
		}

		// Part B (Opus F03): crash-interrupted delete recovery using REAL BeginPrivacyDeletionWithReceipt!
		s2, he, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession,
			hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, Goal: "delete-f03"},
			&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "create-f03"})
		if he != nil {
			t.Fatalf("create s2: %v", he)
		}
		dbPath := eng.Health().Database
		// Close workspace cleanly first so we can open session.Store directly and simulate a crash
		// immediately after BeginPrivacyDeletionWithReceipt (before purge finishes).
		if _, he, _ := callDaemonRPC[hostapi.WorkspaceCloseResult](t, cli, tok, hostapi.MethodWorkspaceClose,
			hostapi.WorkspaceCloseRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, Confirm: true},
			&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "close-f03"}); he != nil {
			t.Fatalf("close-f03: %v", he)
		}
		rawStore, err := session.Open(filepath.Dir(dbPath))
		if err != nil {
			t.Fatal(err)
		}
		// 1. Seed a bogus cleanup_pending receipt with NO privacy fence row -> MUST NOT vacuously promote!
		if err := rawStore.CommitHostReceipt(ctx, session.HostCommandReceipt{
			Namespace:    ns,
			CommandID:    "del-missing-fence",
			PrincipalID:  rec.ClientID,
			WorkspaceID:  wsID,
			Method:       hostapi.MethodDeleteSession,
			IntentDigest: "sha256:missing",
			Phase:        session.HostReceiptAdmitted,
			SessionID:    "nonexistent-session",
			Disposition:  session.HostDispositionCleanupPending,
		}); err != nil {
			rawStore.Close()
			t.Fatal(err)
		}
		// 2. Call REAL BeginPrivacyDeletionWithReceipt for s2 and immediately close store (crash simulation!).
		delRec := session.HostCommandReceipt{
			Namespace:    ns,
			CommandID:    "del-f03-crash",
			PrincipalID:  rec.ClientID,
			WorkspaceID:  wsID,
			Method:       hostapi.MethodDeleteSession,
			IntentDigest: "sha256:f03",
			SessionID:    s2.SessionID,
		}
		if _, _, err := rawStore.BeginPrivacyDeletionWithReceipt(ctx, []string{s2.SessionID}, &delRec); err != nil {
			rawStore.Close()
			t.Fatalf("BeginPrivacyDeletionWithReceipt: %v", err)
		}
		// While privacy fence is still cleanup_pending (not yet resumed/cleaned), ReconcileOrphanedHostReceipts
		// MUST keep BOTH receipts admitted/cleanup_pending (zero vacuous promotion!).
		if _, err := rawStore.ReconcileOrphanedHostReceipts(ctx); err != nil {
			rawStore.Close()
			t.Fatal(err)
		}
		midRec, err := rawStore.GetHostReceipt(ctx, ns, "del-f03-crash", rec.ClientID, wsID)
		if err != nil || midRec.Phase != session.HostReceiptAdmitted || midRec.Disposition != session.HostDispositionCleanupPending {
			rawStore.Close()
			t.Fatalf("uncleaned delete receipt promoted prematurely: %+v err=%v", midRec, err)
		}
		if err := rawStore.Close(); err != nil {
			t.Fatal(err)
		}
		// Reopen workspace via daemon: resumeDeletions cleans s2's privacy fence & purges s2, THEN ReconcileOrphanedHostReceipts runs!
		if _, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
			hostapi.WorkspaceOpenRequest{Path: wsDir},
			&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "open-f03"}); he != nil {
			t.Fatalf("open-f03: %v", he)
		}
		// Verify del-missing-fence was STILL NOT vacuously promoted (still admitted/cleanup_pending)!
		rcptNoFence, he, _ := callDaemonRPC[hostapi.CommandReceipt](t, cli, tok, hostapi.MethodCommandReceipt,
			hostapi.ReceiptRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, CommandNamespace: ns, CommandID: "del-missing-fence"}, nil)
		if he != nil || rcptNoFence.Phase != hostapi.PhaseAdmitted || rcptNoFence.DispositionRef != session.HostDispositionCleanupPending {
			t.Fatalf("missing-fence receipt vacuously promoted: %+v err=%v", rcptNoFence, he)
		}
		// Verify del-f03-crash DID reconcile cleanly to settled/succeeded tombstone (Opus F03)!
		rcptF03, he, _ := callDaemonRPC[hostapi.CommandReceipt](t, cli, tok, hostapi.MethodCommandReceipt,
			hostapi.ReceiptRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, CommandNamespace: ns, CommandID: "del-f03-crash"}, nil)
		if he != nil || rcptF03.Phase != hostapi.PhaseSettled || rcptF03.Outcome != hostapi.OutcomeSucceeded {
			t.Fatalf("F03 crash-recovered delete receipt = %+v err=%v, want settled/succeeded", rcptF03, he)
		}
	})

	t.Run("RemainingGlobalMutationsPostEffectAndConfigO03", func(t *testing.T) {
		ctx := context.Background()
		d, base, _, cli := newTestDaemonEnv(t, nil)
		xdgCfg := filepath.Join(base, "xdg-global-matrix")
		t.Setenv("XDG_CONFIG_HOME", xdgCfg)
		wsDir := filepath.Join(base, "ws-matrix")
		if err := os.MkdirAll(wsDir, 0o700); err != nil {
			t.Fatal(err)
		}
		rec, tok, err := d.Clients().Register(RegisterOptions{
			PrincipalName:   "matrix-client",
			Grants:          allIPCGrants(),
			WorkspaceScopes: []string{"*"},
		})
		if err != nil {
			t.Fatal(err)
		}
		hs, he, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok, hostapi.MethodHandshake,
			hostapi.HandshakeRequest{HostAPI: "1.3", ClientName: "matrix-client"}, nil)
		if he != nil {
			t.Fatalf("handshake: %v", he)
		}
		ns := hs.CommandNamespace

		// Seed a credential first so credentials.delete has a target to delete.
		if _, he, _ := callDaemonRPC[hostapi.CredentialsMutationResult](t, cli, tok, hostapi.MethodCredentialsSet,
			hostapi.CredentialsSetRequest{Name: "MATRIX_KEY", Value: "secret-matrix-val"},
			&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "seed-cred"}); he != nil {
			t.Fatalf("seed cred: %v", he)
		}

		// Trigger post-effect error on ALL 6 previously uncovered global mutations:
		// workspace.open, config.trust.set, credentials.delete, workspace.release, workspace.close, daemon.drain.
		d.testPostEffectHook = func(method string) error {
			return errors.New("injected global post-effect failure on " + method)
		}

		// 1. workspace.open
		_, he, _ = callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
			hostapi.WorkspaceOpenRequest{Path: wsDir}, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "m-ws-open"})
		if he == nil || he.Code != hostapi.CodeOutcomeUnknown {
			t.Fatalf("workspace.open post-effect: got %v, want OUTCOME_UNKNOWN", he)
		}
		d.testPostEffectHook = nil
		listV, he, _ := callDaemonRPC[hostapi.WorkspaceListView](t, cli, tok, hostapi.MethodWorkspaceList, hostapi.WorkspaceListRequest{}, nil)
		if he != nil || len(listV.Workspaces) != 1 {
			t.Fatalf("workspace.list after committed open: %+v err=%v", listV, he)
		}
		wsID := listV.Workspaces[0].Workspace.WorkspaceID
		// Open once more cleanly to obtain an attachmentId for workspace.release.
		open2, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
			hostapi.WorkspaceOpenRequest{Path: wsDir}, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "m-ws-open-2"})
		if he != nil {
			t.Fatalf("open2: %v", he)
		}
		cfgV, he, _ := callDaemonRPC[hostapi.ConfigView](t, cli, tok, hostapi.MethodConfigGet, hostapi.ConfigGetRequest{}, nil)
		if he != nil {
			t.Fatalf("config.get: %v", he)
		}

		d.testPostEffectHook = func(method string) error {
			return errors.New("injected global post-effect failure on " + method)
		}
		// 2. config.trust.set
		_, he, _ = callDaemonRPC[hostapi.ConfigTrustSetResult](t, cli, tok, hostapi.MethodConfigTrustSet,
			hostapi.ConfigTrustSetRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, Trusted: true, ExpectedGlobalDigest: cfgV.GlobalDigest},
			&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "m-trust-set"})
		if he == nil || he.Code != hostapi.CodeOutcomeUnknown {
			t.Fatalf("config.trust.set post-effect: got %v, want OUTCOME_UNKNOWN", he)
		}
		// 3. credentials.delete
		_, he, _ = callDaemonRPC[hostapi.CredentialsMutationResult](t, cli, tok, hostapi.MethodCredentialsDelete,
			hostapi.CredentialsDeleteRequest{Name: "MATRIX_KEY"},
			&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "m-cred-del"})
		if he == nil || he.Code != hostapi.CodeOutcomeUnknown {
			t.Fatalf("credentials.delete post-effect: got %v, want OUTCOME_UNKNOWN", he)
		}
		// 4. workspace.release
		_, he, _ = callDaemonRPC[hostapi.WorkspaceReleaseResult](t, cli, tok, hostapi.MethodWorkspaceRelease,
			hostapi.WorkspaceReleaseRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, AttachmentID: open2.AttachmentID},
			&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "m-ws-release"})
		if he == nil || he.Code != hostapi.CodeOutcomeUnknown {
			t.Fatalf("workspace.release post-effect: got %v, want OUTCOME_UNKNOWN", he)
		}
		// 5. workspace.close
		_, he, _ = callDaemonRPC[hostapi.WorkspaceCloseResult](t, cli, tok, hostapi.MethodWorkspaceClose,
			hostapi.WorkspaceCloseRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, Confirm: true},
			&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "m-ws-close"})
		if he == nil || he.Code != hostapi.CodeOutcomeUnknown {
			t.Fatalf("workspace.close post-effect: got %v, want OUTCOME_UNKNOWN", he)
		}
		// 6. daemon.drain (quiesce)
		_, he, _ = callDaemonRPC[hostapi.DaemonDrainResult](t, cli, tok, hostapi.MethodDaemonDrain,
			hostapi.DaemonDrainRequest{Action: hostapi.DrainActionQuiesce},
			&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "m-drain"})
		if he == nil || he.Code != hostapi.CodeOutcomeUnknown {
			t.Fatalf("daemon.drain post-effect: got %v, want OUTCOME_UNKNOWN", he)
		}
		d.testPostEffectHook = nil

		// Verify ALL 6 settled as settled/outcome_unknown (NEVER rejected!).
		for _, cid := range []string{"m-ws-open", "m-trust-set", "m-cred-del", "m-ws-release", "m-ws-close", "m-drain"} {
			r, gerr := d.GlobalReceipts().Get(ctx, ns, cid, rec.ClientID)
			if gerr != nil || r.Phase != session.HostReceiptSettled || r.Disposition != session.HostDispositionOutcomeUnknown {
				t.Fatalf("global receipt %s = %+v err=%v, want settled/outcome_unknown", cid, r, gerr)
			}
		}

		// Opus O03: verify config.Save pre-publish failure (read-only target dir before os.Rename) wraps ErrSaveUnpublished!
		roDir := filepath.Join(base, "readonly-cfg")
		if err := os.MkdirAll(roDir, 0o500); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(roDir, 0o700)
		_, saveErr := config.Save(filepath.Join(roDir, config.FileName), config.File{Model: "deepseek/v4.1"}, "")
		if saveErr == nil || !errors.Is(saveErr, config.ErrSaveUnpublished) {
			t.Fatalf("pre-rename config.Save error = %v, want wrapped config.ErrSaveUnpublished", saveErr)
		}
	})
}

var _ = runtime.Engine{}
