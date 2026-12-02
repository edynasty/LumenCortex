//go:build darwin || linux

package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

func newDurableUnixClient(sockPath string) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", sockPath)
			},
		},
	}
}

type quickProvider struct {
	reply string
	calls int
}

func (p *quickProvider) Model() string { return "quick" }
func (p *quickProvider) Complete(_ context.Context, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	p.calls++
	return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: p.reply}, FinishReason: "stop"}, nil
}

// TestDurableReceiptsSurviveRestartRotationTombstoneAndV12_04 verifies C6 end-to-end across a real
// daemon restart:
//  1. Global receipts (workspace.open) and workspace receipts (session.create, execution.startIntent,
//     session.delete tombstone) persist in SQLite and replay identically after daemon restart.
//  2. Same commandId with changed intent -> IDEMPOTENCY_CONFLICT; another client -> PERMISSION_DENIED.
//  3. Namespace rotation keeps old receipts readable/replay-fenced while refusing new commands in
//     the retired namespace with RECONCILIATION_REQUIRED carrying the fresh active namespace.
//  4. V12-04 post-commit encode failure on global mutation preserves settled truth (never rejected).
//  5. M-P2-06: Event cursors bound to db_incarnation survive normal daemon restart and fail with
//     CURSOR_EXPIRED (instance_changed) when the workspace database is rebuilt.
func TestDurableReceiptsSurviveRestartRotationTombstoneAndV12_04(t *testing.T) {
	base, err := os.MkdirTemp("/tmp", "lc-c6-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	rtDir := filepath.Join(base, "run")
	stDir := filepath.Join(base, "state")
	wsDir := filepath.Join(base, "ws")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Install isolated test catalog so execution.startIntent resolves test/b0 cleanly.
	home := filepath.Join(base, "home")
	xdg := filepath.Join(home, "xdg")
	if err := os.MkdirAll(filepath.Join(xdg, "lumencortex"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "xdg-state"))
	for _, name := range []string{"LCX_MODEL", "LCX_ENDPOINT", "LCX_BASE_URL", "LCX_API_KEY", "LCX_REASONING_FORMAT"} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	cfgBody := `{"model":"test/b0","providers":{"test":{"settings":{"baseURL":"http://127.0.0.1:9/v1"},"models":{"b0":{"modelID":"b0"}}}}}`
	if err := os.WriteFile(filepath.Join(xdg, "lumencortex", config.FileName), []byte(cfgBody), 0o644); err != nil {
		t.Fatal(err)
	}

	qp := &quickProvider{reply: "durable-run-ok"}

	// Start daemon #1.
	d1, err := Start(Config{
		Profile:    "c6-test",
		RuntimeDir: rtDir,
		StateDir:   stDir,
		ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
			return qp, nil
		},
	})
	if err != nil {
		t.Fatalf("Start d1: %v", err)
	}
	t.Cleanup(func() { _ = d1.Shutdown(context.Background()) })

	_, tokA, err := d1.Clients().Register(RegisterOptions{
		PrincipalName:   "client-a",
		Grants:          allIPCGrants(),
		WorkspaceScopes: []string{"*"},
		IntentAuthority: &host.IntentAuthority{Policy: hostapi.PolicyWorkspace, Delegation: "none"},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, tokB, err := d1.Clients().Register(RegisterOptions{
		PrincipalName:   "client-b",
		Grants:          allIPCGrants(),
		WorkspaceScopes: []string{"*"},
		IntentAuthority: &host.IntentAuthority{Policy: hostapi.PolicyWorkspace, Delegation: "none"},
	})
	if err != nil {
		t.Fatal(err)
	}

	cli1 := newDurableUnixClient(d1.Endpoint().SocketPath)
	hsA, he, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli1, tokA, hostapi.MethodHandshake,
		hostapi.HandshakeRequest{ClientName: "cli-a", HostAPI: "1.3"}, nil)
	if he != nil || hsA.CommandNamespace == "" {
		t.Fatalf("handshake A: %+v err=%v", hsA, he)
	}
	nsA1 := hsA.CommandNamespace

	// 1. Open workspace, create session, start intent, capture durable event cursor.
	openV, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli1, tokA, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: wsDir},
		&hostapi.IPCCommandMeta{CommandNamespace: nsA1, CommandID: "cmd-open-1"})
	if he != nil || openV.DBIncarnation == "" {
		t.Fatalf("workspace.open: %+v err=%v", openV, he)
	}
	wsID := openV.Workspace.WorkspaceID
	wsScope := hostapi.Scope{WorkspaceID: wsID}

	sessV, he, _ := callDaemonRPC[hostapi.SessionView](t, cli1, tokA, hostapi.MethodCreateSession,
		hostapi.CreateSessionRequest{Scope: wsScope, Goal: "c6 durable session"},
		&hostapi.IPCCommandMeta{CommandNamespace: nsA1, CommandID: "cmd-sess-1"})
	if he != nil || sessV.SessionID == "" {
		t.Fatalf("session.create: %+v err=%v", sessV, he)
	}

	// Duplicate session.create with same commandId returns exact same sessionId (idempotent!).
	sessReplay, he, _ := callDaemonRPC[hostapi.SessionView](t, cli1, tokA, hostapi.MethodCreateSession,
		hostapi.CreateSessionRequest{Scope: wsScope, Goal: "c6 durable session"},
		&hostapi.IPCCommandMeta{CommandNamespace: nsA1, CommandID: "cmd-sess-1"})
	if he != nil || sessReplay.SessionID != sessV.SessionID {
		t.Fatalf("session.create replay: got %+v err=%v, want sessionId=%s", sessReplay, he, sessV.SessionID)
	}

	// Reusing cmd-sess-1 with a DIFFERENT goal -> IDEMPOTENCY_CONFLICT.
	_, conflictErr, _ := callDaemonRPC[hostapi.SessionView](t, cli1, tokA, hostapi.MethodCreateSession,
		hostapi.CreateSessionRequest{Scope: wsScope, Goal: "different goal"},
		&hostapi.IPCCommandMeta{CommandNamespace: nsA1, CommandID: "cmd-sess-1"})
	if conflictErr == nil || conflictErr.Code != hostapi.CodeIdempotencyConflict {
		t.Fatalf("conflicting commandId: got %v, want IDEMPOTENCY_CONFLICT", conflictErr)
	}

	// Client B cannot access Client A's receipt or namespace -> PERMISSION_DENIED.
	_, crossErr, _ := callDaemonRPC[hostapi.CommandReceipt](t, cli1, tokB, hostapi.MethodCommandReceipt,
		hostapi.ReceiptRequest{Scope: wsScope, CommandNamespace: nsA1, CommandID: "cmd-sess-1"}, nil)
	if crossErr == nil || crossErr.Code != hostapi.CodePermissionDenied {
		t.Fatalf("client B lookup of A receipt: got %v, want PERMISSION_DENIED", crossErr)
	}

	// Start execution via execution.startIntent and wait for settlement.
	sessScope := hostapi.Scope{WorkspaceID: wsID, SessionID: sessV.SessionID}
	startRec, he, _ := callDaemonRPC[hostapi.CommandReceipt](t, cli1, tokA, hostapi.MethodStartIntent,
		hostapi.StartIntentRequest{
			CommandNamespace: nsA1,
			CommandID:        "cmd-start-1",
			Scope:            sessScope,
			Input:            "say hello",
			Mode:             hostapi.ModeNonInteractive,
			Policy:           hostapi.PolicyReadOnly,
		},
		&hostapi.IPCCommandMeta{CommandNamespace: nsA1, CommandID: "cmd-start-1"})
	if he != nil || startRec.RunID == "" || startRec.Durability != hostapi.ReceiptDurabilityDurable {
		t.Fatalf("execution.startIntent: %+v err=%v", startRec, he)
	}

	// Wait for run to settle in SQLite.
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		r, rerr, _ := callDaemonRPC[hostapi.CommandReceipt](t, cli1, tokA, hostapi.MethodCommandReceipt,
			hostapi.ReceiptRequest{Scope: wsScope, CommandNamespace: nsA1, CommandID: "cmd-start-1"}, nil)
		if rerr == nil && r.Phase == hostapi.PhaseSettled {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	// Read durable event cursor for M-P2-06 verification across restart.
	evPage1, he, _ := callDaemonRPC[hostapi.EventPage](t, cli1, tokA, hostapi.MethodEventsHistory,
		hostapi.EventsHistoryRequest{Scope: sessScope, Limit: 50}, nil)
	if he != nil || evPage1.NextCursor == "" {
		t.Fatalf("events.history before restart: %+v err=%v", evPage1, he)
	}
	savedCursor := evPage1.NextCursor

	// Create a second session and delete it to persist a tombstone receipt.
	sessDel, he, _ := callDaemonRPC[hostapi.SessionView](t, cli1, tokA, hostapi.MethodCreateSession,
		hostapi.CreateSessionRequest{Scope: wsScope, Goal: "to be deleted"},
		&hostapi.IPCCommandMeta{CommandNamespace: nsA1, CommandID: "cmd-sess-del-target"})
	if he != nil {
		t.Fatalf("create second session: %v", he)
	}
	delRes, he, _ := callDaemonRPC[hostapi.DeleteSessionResult](t, cli1, tokA, hostapi.MethodDeleteSession,
		hostapi.DeleteSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsID, SessionID: sessDel.SessionID}},
		&hostapi.IPCCommandMeta{CommandNamespace: nsA1, CommandID: "cmd-delete-1"})
	if he != nil || delRes.SessionID != sessDel.SessionID {
		t.Fatalf("session.delete: %+v err=%v", delRes, he)
	}

	// Capture stateDir path before restarting daemon #1.
	eng1 := d1.Workspaces().Engines()[wsID]
	stateDirWS := eng1.StateInfo().Path
	origIncarnation := openV.DBIncarnation

	// ---- RESTART DAEMON (d1 -> d2) ----
	if err := d1.Shutdown(context.Background()); err != nil {
		t.Fatalf("d1.Shutdown: %v", err)
	}
	d2, err := Start(Config{
		Profile:    "c6-test",
		RuntimeDir: rtDir,
		StateDir:   stDir,
		ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
			return qp, nil
		},
	})
	if err != nil {
		t.Fatalf("Start d2: %v", err)
	}
	t.Cleanup(func() { _ = d2.Shutdown(context.Background()) })
	cli2 := newDurableUnixClient(d2.Endpoint().SocketPath)

	// Re-open workspace on d2 (fresh commandId, same durable db_incarnation!).
	openV2, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli2, tokA, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: wsDir},
		&hostapi.IPCCommandMeta{CommandNamespace: nsA1, CommandID: "cmd-open-2"})
	if he != nil || openV2.DBIncarnation != origIncarnation {
		t.Fatalf("workspace.open after restart: inc=%q want=%q err=%v", openV2.DBIncarnation, origIncarnation, he)
	}

	// Global receipt lookup for cmd-open-1 survives daemon restart!
	globRec, he, _ := callDaemonRPC[hostapi.CommandReceipt](t, cli2, tokA, hostapi.MethodCommandReceipt,
		hostapi.ReceiptRequest{CommandNamespace: nsA1, CommandID: "cmd-open-1"}, nil)
	if he != nil || globRec.Durability != hostapi.ReceiptDurabilityDurable || globRec.Phase != hostapi.PhaseSettled {
		t.Fatalf("global receipt after restart: %+v err=%v", globRec, he)
	}

	// Workspace startIntent receipt & replay survive daemon restart (ZERO second provider call!).
	callsBeforeReplay := qp.calls
	startRecAfter, he, _ := callDaemonRPC[hostapi.CommandReceipt](t, cli2, tokA, hostapi.MethodStartIntent,
		hostapi.StartIntentRequest{
			CommandNamespace: nsA1,
			CommandID:        "cmd-start-1",
			Scope:            sessScope,
			Input:            "say hello",
			Mode:             hostapi.ModeNonInteractive,
			Policy:           hostapi.PolicyReadOnly,
		},
		&hostapi.IPCCommandMeta{CommandNamespace: nsA1, CommandID: "cmd-start-1"})
	if he != nil || startRecAfter.RunID != startRec.RunID || startRecAfter.Phase != hostapi.PhaseSettled || qp.calls != callsBeforeReplay {
		t.Fatalf("startIntent replay after restart: %+v err=%v calls=%d/%d", startRecAfter, he, qp.calls, callsBeforeReplay)
	}

	// session.delete tombstone survives daemon restart and replays cleanly!
	delReplay, he, _ := callDaemonRPC[hostapi.DeleteSessionResult](t, cli2, tokA, hostapi.MethodDeleteSession,
		hostapi.DeleteSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsID, SessionID: sessDel.SessionID}},
		&hostapi.IPCCommandMeta{CommandNamespace: nsA1, CommandID: "cmd-delete-1"})
	if he != nil || delReplay.SessionID != sessDel.SessionID {
		t.Fatalf("delete replay after restart: %+v err=%v", delReplay, he)
	}
	delReceipt, he, _ := callDaemonRPC[hostapi.CommandReceipt](t, cli2, tokA, hostapi.MethodCommandReceipt,
		hostapi.ReceiptRequest{Scope: wsScope, CommandNamespace: nsA1, CommandID: "cmd-delete-1"}, nil)
	if he != nil || delReceipt.Phase != hostapi.PhaseSettled || delReceipt.DispositionRef != "tombstone" {
		t.Fatalf("delete tombstone receipt after restart: %+v err=%v", delReceipt, he)
	}

	// M-P2-06 Part 1: Event cursor from d1 CONTINUES cleanly on d2 (same db_incarnation)!
	if _, he, _ := callDaemonRPC[hostapi.EventPage](t, cli2, tokA, hostapi.MethodEventsHistory,
		hostapi.EventsHistoryRequest{Scope: sessScope, After: savedCursor, Limit: 50}, nil); he != nil {
		t.Fatalf("cursor continuation across normal daemon restart failed: %v", he)
	}

	// Namespace rotation: old receipts stay readable & replay-fenced; new commands in retired ns -> RECONCILIATION_REQUIRED!
	cliARec, err := d2.Clients().Authenticate(tokA)
	if err != nil {
		t.Fatal(err)
	}
	rotated, err := d2.GlobalReceipts().RotateNamespace(context.Background(), cliARec.ClientID)
	if err != nil {
		t.Fatal(err)
	}
	nsA2 := rotated.Namespace
	if nsA2 == nsA1 {
		t.Fatalf("rotated namespace did not change: %q", nsA2)
	}
	// Old receipt still readable.
	if r, rerr, _ := callDaemonRPC[hostapi.CommandReceipt](t, cli2, tokA, hostapi.MethodCommandReceipt,
		hostapi.ReceiptRequest{Scope: wsScope, CommandNamespace: nsA1, CommandID: "cmd-sess-1"}, nil); rerr != nil || r.Phase != hostapi.PhaseSettled {
		t.Fatalf("retired ns old receipt lookup: %+v err=%v", r, rerr)
	}
	// Brand-new command in retired nsA1 is refused with RECONCILIATION_REQUIRED carrying nsA2!
	_, retErr, _ := callDaemonRPC[hostapi.SessionView](t, cli2, tokA, hostapi.MethodCreateSession,
		hostapi.CreateSessionRequest{Scope: wsScope, Goal: "should be refused"},
		&hostapi.IPCCommandMeta{CommandNamespace: nsA1, CommandID: "cmd-new-in-retired"})
	if retErr == nil || retErr.Code != hostapi.CodeReconciliationRequired {
		t.Fatalf("new cmd in retired namespace: got %v, want RECONCILIATION_REQUIRED", retErr)
	}
	var det map[string]string
	_ = json.Unmarshal(retErr.Details, &det)
	if det["commandNamespace"] != nsA2 {
		t.Fatalf("reconcile details = %v, want commandNamespace=%s", det, nsA2)
	}

	// V12-04 on global mutation: injected encode failure after commit preserves settled truth in global_receipts.db.
	d2.testEncodeHook = func(method string, _ any) error {
		if method == hostapi.MethodDaemonDrain {
			return errors.New("injected global encode error")
		}
		return nil
	}
	_, encErr, _ := callDaemonRPC[hostapi.DaemonDrainResult](t, cli2, tokA, hostapi.MethodDaemonDrain,
		hostapi.DaemonDrainRequest{Action: hostapi.DrainActionQuiesce},
		&hostapi.IPCCommandMeta{CommandNamespace: nsA2, CommandID: "cmd-drain-enc-fail"})
	d2.testEncodeHook = nil
	if encErr == nil || encErr.Code != hostapi.CodeOutcomeUnknown {
		t.Fatalf("global V12-04 encode failure: got %v, want OUTCOME_UNKNOWN", encErr)
	}
	gRec, gerr := d2.GlobalReceipts().Get(context.Background(), nsA2, "cmd-drain-enc-fail", cliARec.ClientID)
	if gerr != nil || gRec.Phase != session.HostReceiptSettled || gRec.Disposition != session.HostDispositionOutcomeUnknown {
		t.Fatalf("global receipt after encode failure = %+v err=%v, want settled/outcome_unknown", gRec, gerr)
	}
	// Un-quiesce cleanly before rebuilding workspace DB.
	_, _, _ = callDaemonRPC[hostapi.DaemonDrainResult](t, cli2, tokA, hostapi.MethodDaemonDrain,
		hostapi.DaemonDrainRequest{Action: hostapi.DrainActionCancelQuiesce},
		&hostapi.IPCCommandMeta{CommandNamespace: nsA2, CommandID: "cmd-unquiesce"})

	// M-P2-06 Part 2: Rebuild workspace SQLite DB (new db_incarnation) -> old cursor MUST fail with CURSOR_EXPIRED (instance_changed)!
	if _, he, _ := callDaemonRPC[hostapi.WorkspaceCloseResult](t, cli2, tokA, hostapi.MethodWorkspaceClose,
		hostapi.WorkspaceCloseRequest{Scope: wsScope, Confirm: true},
		&hostapi.IPCCommandMeta{CommandNamespace: nsA2, CommandID: "cmd-close-for-rebuild"}); he != nil {
		t.Fatalf("workspace.close for rebuild: %v", he)
	}
	for _, suffix := range []string{"lumencortex.db", "lumencortex.db-wal", "lumencortex.db-shm"} {
		_ = os.Remove(filepath.Join(stateDirWS, suffix))
	}
	openV3, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli2, tokA, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: wsDir},
		&hostapi.IPCCommandMeta{CommandNamespace: nsA2, CommandID: "cmd-open-rebuilt"})
	if he != nil || openV3.DBIncarnation == "" || openV3.DBIncarnation == origIncarnation {
		t.Fatalf("rebuilt workspace db_incarnation = %q (orig=%q) err=%v", openV3.DBIncarnation, origIncarnation, he)
	}
	sessRebuilt, he, _ := callDaemonRPC[hostapi.SessionView](t, cli2, tokA, hostapi.MethodCreateSession,
		hostapi.CreateSessionRequest{Scope: wsScope, Goal: "rebuilt"},
		&hostapi.IPCCommandMeta{CommandNamespace: nsA2, CommandID: "cmd-sess-rebuilt"})
	if he != nil {
		t.Fatalf("create session on rebuilt DB: %v", he)
	}
	// Replay savedCursor (even against same sessionId format by using original sessionId on rebuilt DB):
	// decodeCursor checks instance BEFORE session DB lookup, returning CURSOR_EXPIRED (instance_changed)!
	_, curErr, _ := callDaemonRPC[hostapi.EventPage](t, cli2, tokA, hostapi.MethodEventsHistory,
		hostapi.EventsHistoryRequest{Scope: sessScope, After: savedCursor, Limit: 10}, nil)
	if curErr == nil || curErr.Code != hostapi.CodeCursorExpired {
		t.Fatalf("old cursor on rebuilt DB (sess=%s): got %v, want CURSOR_EXPIRED", sessRebuilt.SessionID, curErr)
	}
	var curDet hostapi.CursorResetDetails
	_ = json.Unmarshal(curErr.Details, &curDet)
	if curDet.Reason != hostapi.CursorResetInstanceChanged {
		t.Fatalf("cursor reset reason = %q, want %q", curDet.Reason, hostapi.CursorResetInstanceChanged)
	}
}
