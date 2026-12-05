//go:build darwin || linux

package daemon

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

type p2CountingProvider struct{ calls atomic.Int64 }

func (p *p2CountingProvider) Model() string { return "p2-count" }
func (p *p2CountingProvider) Complete(_ context.Context, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	p.calls.Add(1)
	return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "ok"}, FinishReason: "stop"}, nil
}

func p2CopySQLiteFiles(t *testing.T, from, to string) {
	t.Helper()
	if err := os.MkdirAll(to, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"lumencortex.db", "lumencortex.db-wal", "lumencortex.db-shm"} {
		_ = os.Remove(filepath.Join(to, suffix))
		src, err := os.Open(filepath.Join(from, suffix))
		if err != nil {
			continue
		}
		dst, err := os.Create(filepath.Join(to, suffix))
		if err != nil {
			src.Close()
			t.Fatal(err)
		}
		_, err = io.Copy(dst, src)
		src.Close()
		dst.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
}

func p2DaemonEnv(t *testing.T, pf func(config.ResolvedModel) (protocol.Provider, error)) (*Daemon, string, string, *http.Client) {
	t.Helper()
	base, err := os.MkdirTemp("/tmp", "lc-p2f01-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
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
	cfg := `{"model":"test/b0","providers":{"test":{"settings":{"baseURL":"http://127.0.0.1:9/v1"},"models":{"b0":{"modelID":"b0"}}}}}`
	if err := os.WriteFile(filepath.Join(xdg, "lumencortex", config.FileName), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	wsDir := filepath.Join(base, "ws")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	d, err := Start(Config{
		Profile:         "p2f01",
		RuntimeDir:      filepath.Join(base, "run"),
		StateDir:        filepath.Join(base, "state"),
		ProviderFactory: pf,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Shutdown(context.Background()) })
	return d, base, wsDir, newDurableUnixClient(d.Endpoint().SocketPath)
}

// Inherited directly from Opus CORE2-OPUS-F01 adversarial probe (P2-FINAL-01).
// Verifies neither a same-incarnation backup restore nor a DB rebuild lets a retried
// execution.startIntent or session.create execute anew.
func TestOpusProbeReplayAcrossWorkspaceDBRestoreAndRebuild(t *testing.T) {
	qp := &p2CountingProvider{}
	d, base, wsDir, cli := p2DaemonEnv(t, func(config.ResolvedModel) (protocol.Provider, error) { return qp, nil })

	_, tok, err := d.Clients().Register(RegisterOptions{
		PrincipalName:   "opus",
		Grants:          allIPCGrants(),
		WorkspaceScopes: []string{"*"},
		IntentAuthority: &host.IntentAuthority{Policy: hostapi.PolicyWorkspace, Delegation: "none"},
	})
	if err != nil {
		t.Fatal(err)
	}
	hs, he, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok, hostapi.MethodHandshake, hostapi.HandshakeRequest{ClientName: "opus", HostAPI: "1.3"}, nil)
	if he != nil {
		t.Fatal(he)
	}
	ns := hs.CommandNamespace
	meta := func(id string) *hostapi.IPCCommandMeta {
		return &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: id}
	}
	open := func(id string) hostapi.WorkspaceOpenView {
		v, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen, hostapi.WorkspaceOpenRequest{Path: wsDir}, meta(id))
		if he != nil {
			t.Fatalf("open %s: %v", id, he)
		}
		return v
	}
	o1 := open("open-1")
	wsID := o1.Workspace.WorkspaceID
	wsScope := hostapi.Scope{WorkspaceID: wsID}
	stateDir := d.Workspaces().Engines()[wsID].StateInfo().Path
	closeWS := func(id string) {
		if _, he, _ := callDaemonRPC[hostapi.WorkspaceCloseResult](t, cli, tok, hostapi.MethodWorkspaceClose, hostapi.WorkspaceCloseRequest{Scope: wsScope, Confirm: true}, meta(id)); he != nil {
			t.Fatalf("close %s: %v", id, he)
		}
	}
	sess, he, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession, hostapi.CreateSessionRequest{Scope: wsScope, Goal: "restore probe"}, meta("sess-1"))
	if he != nil {
		t.Fatal(he)
	}
	sessScope := hostapi.Scope{WorkspaceID: wsID, SessionID: sess.SessionID}

	// Backup closed workspace DB (session exists, no Start receipt yet).
	closeWS("close-1")
	backup := filepath.Join(base, "backup")
	p2CopySQLiteFiles(t, stateDir, backup)
	open("open-2")

	startReq := hostapi.StartIntentRequest{
		CommandNamespace: ns,
		CommandID:        "start-1",
		Scope:            sessScope,
		Input:            "hello",
		Mode:             hostapi.ModeNonInteractive,
		Policy:           hostapi.PolicyReadOnly,
	}
	r1, he, _ := callDaemonRPC[hostapi.CommandReceipt](t, cli, tok, hostapi.MethodStartIntent, startReq, meta("start-1"))
	if he != nil {
		t.Fatal(he)
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		r, rerr, _ := callDaemonRPC[hostapi.CommandReceipt](t, cli, tok, hostapi.MethodCommandReceipt, hostapi.ReceiptRequest{Scope: wsScope, CommandNamespace: ns, CommandID: "start-1"}, nil)
		if rerr == nil && r.Phase == hostapi.PhaseSettled {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	callsAfterFirst := qp.calls.Load()

	// Same-incarnation replay before restore: must be fenced (baseline sanity).
	rDup, heDup, _ := callDaemonRPC[hostapi.CommandReceipt](t, cli, tok, hostapi.MethodStartIntent, startReq, meta("start-1"))
	if heDup != nil || rDup.RunID != r1.RunID || qp.calls.Load() != callsAfterFirst {
		t.Fatalf("dup before restore: rec=%+v err=%v calls=%d/%d", rDup, heDup, qp.calls.Load(), callsAfterFirst)
	}

	// 1) Same-incarnation backup restore: start-1 MUST NOT execute anew; MUST fail closed with RECONCILIATION_REQUIRED.
	closeWS("close-2")
	p2CopySQLiteFiles(t, backup, stateDir)
	o3 := open("open-3")
	if o3.DBIncarnation != o1.DBIncarnation {
		t.Fatalf("expected same db_incarnation after backup restore: got %q want %q", o3.DBIncarnation, o1.DBIncarnation)
	}
	rRep, heRep, _ := callDaemonRPC[hostapi.CommandReceipt](t, cli, tok, hostapi.MethodStartIntent, startReq, meta("start-1"))
	if heRep == nil || heRep.Code != hostapi.CodeReconciliationRequired {
		t.Fatalf("replay start-1 after restore: got rec=%+v err=%v, want RECONCILIATION_REQUIRED", rRep, heRep)
	}
	if qp.calls.Load() != callsAfterFirst {
		t.Fatalf("P2-FINAL-01: provider calls increased after restore replay: %d -> %d", callsAfterFirst, qp.calls.Load())
	}

	// 2) Rebuild: delete DB (incarnation changes). Global close/open still work; sess-1 replay MUST fail closed.
	closeWS("close-3")
	for _, suffix := range []string{"lumencortex.db", "lumencortex.db-wal", "lumencortex.db-shm"} {
		_ = os.Remove(filepath.Join(stateDir, suffix))
	}
	o4 := open("open-4")
	if o4.DBIncarnation == o1.DBIncarnation {
		t.Fatalf("expected new db_incarnation after rebuild: %q", o4.DBIncarnation)
	}
	sRep, heS, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession, hostapi.CreateSessionRequest{Scope: wsScope, Goal: "restore probe"}, meta("sess-1"))
	if heS == nil || heS.Code != hostapi.CodeReconciliationRequired || sRep.SessionID != "" {
		t.Fatalf("P2-FINAL-01: replay sess-1 after rebuild: got sess=%+v err=%v, want RECONCILIATION_REQUIRED", sRep, heS)
	}

	// 3) Fresh handshake rotates to a brand-new active namespace for genuinely new work (never auto-replaying old commands).
	hs2, he2, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok, hostapi.MethodHandshake, hostapi.HandshakeRequest{ClientName: "opus", HostAPI: "1.3"}, nil)
	if he2 != nil || hs2.CommandNamespace == "" || hs2.CommandNamespace == ns {
		t.Fatalf("fresh handshake after fence: got ns=%q (old=%q) err=%v", hs2.CommandNamespace, ns, he2)
	}
	freshSess, heFresh, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession,
		hostapi.CreateSessionRequest{Scope: wsScope, Goal: "fresh work after reconcile"},
		&hostapi.IPCCommandMeta{CommandNamespace: hs2.CommandNamespace, CommandID: "fresh-sess-1"})
	if heFresh != nil || freshSess.SessionID == "" {
		t.Fatalf("new command in rotated namespace after handshake: sess=%+v err=%v", freshSess, heFresh)
	}
}

// Inherited directly from Sol SOL-P2-F01 adversarial probe (P2-FINAL-01).
func TestSolWorkspaceReceiptAfterDatabaseReplacement(t *testing.T) {
	for _, restore := range []bool{true, false} {
		t.Run(fmt.Sprintf("restore=%t", restore), func(t *testing.T) {
			ctx := context.Background()
			d, _, ws, cli := p2DaemonEnv(t, nil)
			rec, tok, err := d.Clients().Register(RegisterOptions{
				PrincipalName:   "sol-local-test",
				Grants:          allIPCGrants(),
				WorkspaceScopes: []string{"*"},
			})
			if err != nil {
				t.Fatal(err)
			}
			principal := rec.ClientID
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

			a := open("open-before")
			id := a.Workspace.WorkspaceID
			engine := d.Workspaces().Engines()[id]
			dbPath := engine.Health().Database
			snap := filepath.Join(t.TempDir(), "before.db")
			if restore {
				db, err := sql.Open("sqlite3", dbPath)
				if err != nil {
					t.Fatal(err)
				}
				_, err = db.ExecContext(ctx, "VACUUM INTO ?", snap)
				closeErr := db.Close()
				if err != nil || closeErr != nil {
					t.Fatalf("backup: %v %v", err, closeErr)
				}
			}
			req := hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: id}, Goal: "sol inert restore check"}
			key := cmd("create-once")
			first, he := call(hostapi.MethodCreateSession, req, key)
			if he != nil || first.SessionID == "" {
				t.Fatalf("first create did not commit: %v", he)
			}
			old, err := engine.GetHostReceipt(ctx, key.CommandNamespace, key.CommandID, principal, id)
			if err != nil || old.Outcome != "succeeded" {
				t.Fatalf("original receipt missing: %v", err)
			}
			if _, he := call(hostapi.MethodWorkspaceClose, hostapi.WorkspaceCloseRequest{Scope: req.Scope, Confirm: true}, cmd("close-before-replace")); he != nil {
				t.Fatal(he)
			}
			for _, p := range []string{dbPath, dbPath + "-wal", dbPath + "-shm"} {
				if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
					t.Fatal(err)
				}
			}
			if restore {
				data, err := os.ReadFile(snap)
				if err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(dbPath, data, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			b := open("open-after")
			if b.Workspace.WorkspaceID != id || (a.DBIncarnation == b.DBIncarnation) != restore {
				t.Fatal("workspace/database identity precondition not met")
			}
			if _, err := d.GlobalReceipts().Get(ctx, key.CommandNamespace, "open-after", principal); err != nil {
				t.Fatalf("control namespace not retained: %v", err)
			}
			v, he := call(hostapi.MethodCreateSession, req, key)
			if he == nil && v.SessionID != first.SessionID {
				t.Fatalf("same command admitted again with a distinct Session; restore=%t dbIncarnationChanged=%t", restore, a.DBIncarnation != b.DBIncarnation)
			}
			if he == nil || he.Code != hostapi.CodeReconciliationRequired {
				t.Fatalf("want reconciliation after history loss; got %v", he)
			}
		})
	}
}

// Covers Directive §4.4 crash windows, pre-effect continuity proof, GC/rotation+restore,
// multi-workspace/multi-client concurrency, retired-with-stale-mirror, and global control rebuild.
func TestP2Final01ContinuityCrashWindowsGCConcurrencyAndGlobalRebuild(t *testing.T) {
	ctx := context.Background()

	t.Run("crash_after_BeginReserve_before_workspace_reserve_fails_closed", func(t *testing.T) {
		d, _, wsDir, cli := p2DaemonEnv(t, nil)
		rec, tok, err := d.Clients().Register(RegisterOptions{PrincipalName: "crash-a", Grants: allIPCGrants(), WorkspaceScopes: []string{"*"}})
		if err != nil {
			t.Fatal(err)
		}
		hs, he, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok, hostapi.MethodHandshake, hostapi.HandshakeRequest{HostAPI: "1.3", ClientName: "crash-a"}, nil)
		if he != nil {
			t.Fatal(he)
		}
		ns := hs.CommandNamespace
		o, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen, hostapi.WorkspaceOpenRequest{Path: wsDir}, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "open-1"})
		if he != nil {
			t.Fatal(he)
		}
		wsID := o.Workspace.WorkspaceID
		eng := d.Workspaces().Engines()[wsID]
		// Simulate crash directly AFTER BeginReserve persisted pending_seq=1 in global_receipts.db
		// and BEFORE workspace ReserveHostReceipt ran (workspace seq stays 0).
		info := host.WorkspaceContinuityInfo{
			Namespace: ns, PrincipalID: rec.ClientID, WorkspaceID: wsID,
			StoreID: eng.HostReceiptStoreID(), DBIncarnation: o.DBIncarnation, CurrentSeq: 0,
		}
		if _, err := d.GlobalReceipts().BeginReserve(ctx, info); err != nil {
			t.Fatalf("BeginReserve: %v", err)
		}
		// Next command (or replay) MUST fail closed with RECONCILIATION_REQUIRED without creating any session!
		s, he, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession,
			hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, Goal: "must not execute"},
			&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "cmd-after-crash"})
		if he == nil || he.Code != hostapi.CodeReconciliationRequired || s.SessionID != "" {
			t.Fatalf("want RECONCILIATION_REQUIRED after pre-ws crash, got sess=%+v err=%v", s, he)
		}
		list, err := eng.ListSessions(ctx, 10, 0)
		if err != nil || len(list) != 0 {
			t.Fatalf("side effect leaked after pre-ws crash: sessions=%d err=%v", len(list), err)
		}
	})

	t.Run("ConfirmReserve_failure_prevents_business_side_effect_and_normal_restart_heals_committed_seq", func(t *testing.T) {
		d, base, wsDir, cli := p2DaemonEnv(t, nil)
		_, tok, err := d.Clients().Register(RegisterOptions{PrincipalName: "crash-b", Grants: allIPCGrants(), WorkspaceScopes: []string{"*"}})
		if err != nil {
			t.Fatal(err)
		}
		hs, he, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok, hostapi.MethodHandshake, hostapi.HandshakeRequest{HostAPI: "1.3", ClientName: "crash-b"}, nil)
		if he != nil {
			t.Fatal(he)
		}
		ns := hs.CommandNamespace
		o, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen, hostapi.WorkspaceOpenRequest{Path: wsDir}, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "open-1"})
		if he != nil {
			t.Fatal(he)
		}
		wsID := o.Workspace.WorkspaceID
		eng := d.Workspaces().Engines()[wsID]

		// Inject ConfirmReserve failure AFTER workspace ReserveHostReceipt committed seq=1, BEFORE NewSession!
		d.GlobalReceipts().testConfirmReserveHook = func(host.WorkspaceContinuityInfo, int64) error {
			return errors.New("injected crash before ConfirmReserve")
		}
		s, he, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession,
			hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, Goal: "blocked before side effect"},
			&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "cmd-confirm-crash"})
		d.GlobalReceipts().testConfirmReserveHook = nil
		if he == nil || he.Code != hostapi.CodeOutcomeUnknown || s.SessionID != "" {
			t.Fatalf("ConfirmReserve failure: got sess=%+v err=%v, want OUTCOME_UNKNOWN with zero session", s, he)
		}
		list, err := eng.ListSessions(ctx, 10, 0)
		if err != nil || len(list) != 0 {
			t.Fatalf("business side effect ran despite ConfirmReserve failure: sessions=%d err=%v", len(list), err)
		}

		// Normal daemon restart (NO backup restore): wsSeq==1 == pending_seq==1 -> heals committed_seq=1
		// and orphaned reserved receipt reconciles to outcome_unknown; replay never executes anew!
		if err := d.Shutdown(ctx); err != nil {
			t.Fatal(err)
		}
		d2, err := Start(Config{Profile: "p2f01", RuntimeDir: filepath.Join(base, "run"), StateDir: filepath.Join(base, "state")})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = d2.Shutdown(context.Background()) })
		cli2 := newDurableUnixClient(d2.Endpoint().SocketPath)
		if _, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli2, tok, hostapi.MethodWorkspaceOpen, hostapi.WorkspaceOpenRequest{Path: wsDir}, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "open-2"}); he != nil {
			t.Fatalf("open after normal restart: %v", he)
		}
		_, heRep, _ := callDaemonRPC[hostapi.SessionView](t, cli2, tok, hostapi.MethodCreateSession,
			hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, Goal: "blocked before side effect"},
			&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "cmd-confirm-crash"})
		if heRep == nil || heRep.Code != hostapi.CodeOutcomeUnknown {
			t.Fatalf("replay of reconciled orphan after normal restart: got %v, want OUTCOME_UNKNOWN", heRep)
		}
		// New command in ns STILL works cleanly after normal restart healing!
		okSess, heOk, _ := callDaemonRPC[hostapi.SessionView](t, cli2, tok, hostapi.MethodCreateSession,
			hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, Goal: "new cmd after heal"},
			&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "cmd-after-heal"})
		if heOk != nil || okSess.SessionID == "" {
			t.Fatalf("new cmd after normal restart heal: sess=%+v err=%v", okSess, heOk)
		}
	})

	t.Run("rotation_gc_restore_and_global_control_rebuild_fail_closed", func(t *testing.T) {
		d, base, wsDir, cli := p2DaemonEnv(t, nil)
		_, tok, err := d.Clients().Register(RegisterOptions{PrincipalName: "gc-rest", Grants: allIPCGrants(), WorkspaceScopes: []string{"*"}})
		if err != nil {
			t.Fatal(err)
		}
		hs, he, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok, hostapi.MethodHandshake, hostapi.HandshakeRequest{HostAPI: "1.3", ClientName: "gc-rest"}, nil)
		if he != nil {
			t.Fatal(he)
		}
		ns1 := hs.CommandNamespace
		o, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen, hostapi.WorkspaceOpenRequest{Path: wsDir}, &hostapi.IPCCommandMeta{CommandNamespace: ns1, CommandID: "open-1"})
		if he != nil {
			t.Fatal(he)
		}
		wsID := o.Workspace.WorkspaceID
		wsScope := hostapi.Scope{WorkspaceID: wsID}
		eng := d.Workspaces().Engines()[wsID]
		stateDirWS := eng.StateInfo().Path
		eng.SetHostReceiptRetentionPolicy(session.HostReceiptRetentionPolicy{
			MaxActiveReceiptsPerNamespace: 3, MaxRetiredReceipts: 1, MaxRetiredNamespaces: 1,
		})

		// Create 1 session, backup, then create 2 more to trigger auto-rotation + GC of ns1!
		if _, he, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession, hostapi.CreateSessionRequest{Scope: wsScope, Goal: "s1"}, &hostapi.IPCCommandMeta{CommandNamespace: ns1, CommandID: "c1"}); he != nil {
			t.Fatal(he)
		}
		if _, he, _ := callDaemonRPC[hostapi.WorkspaceCloseResult](t, cli, tok, hostapi.MethodWorkspaceClose, hostapi.WorkspaceCloseRequest{Scope: wsScope, Confirm: true}, &hostapi.IPCCommandMeta{CommandNamespace: ns1, CommandID: "close-snap"}); he != nil {
			t.Fatal(he)
		}
		snapDir := filepath.Join(base, "snap-gc")
		p2CopySQLiteFiles(t, stateDirWS, snapDir)
		if _, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen, hostapi.WorkspaceOpenRequest{Path: wsDir}, &hostapi.IPCCommandMeta{CommandNamespace: ns1, CommandID: "open-2"}); he != nil {
			t.Fatal(he)
		}
		eng = d.Workspaces().Engines()[wsID]
		eng.SetHostReceiptRetentionPolicy(session.HostReceiptRetentionPolicy{
			MaxActiveReceiptsPerNamespace: 3, MaxRetiredReceipts: 1, MaxRetiredNamespaces: 1,
		})
		for _, cid := range []string{"c2", "c3"} {
			if _, he, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession, hostapi.CreateSessionRequest{Scope: wsScope, Goal: cid}, &hostapi.IPCCommandMeta{CommandNamespace: ns1, CommandID: cid}); he != nil {
				t.Fatalf("%s: %v", cid, he)
			}
		}
		// ns1 rotated & GC pruned older receipts, yet metadata seq stayed 3!
		seqNow, err := eng.HostReceiptContinuitySeq(ctx, ns1)
		if err != nil || seqNow != 3 {
			t.Fatalf("continuity seq after GC = %d err=%v, want 3", seqNow, err)
		}

		// Restore snapshot where ns1 was still active locally with seq=1 -> MUST fail closed!
		if _, he, _ := callDaemonRPC[hostapi.WorkspaceCloseResult](t, cli, tok, hostapi.MethodWorkspaceClose, hostapi.WorkspaceCloseRequest{Scope: wsScope, Confirm: true}, &hostapi.IPCCommandMeta{CommandNamespace: ns1, CommandID: "close-2"}); he != nil && he.Code != hostapi.CodeReconciliationRequired {
			t.Fatalf("close-2: %v", he)
		}
		hs2, he2, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok, hostapi.MethodHandshake, hostapi.HandshakeRequest{HostAPI: "1.3", ClientName: "gc-rest"}, nil)
		if he2 != nil {
			t.Fatal(he2)
		}
		ns2 := hs2.CommandNamespace
		if _, he, _ := callDaemonRPC[hostapi.WorkspaceCloseResult](t, cli, tok, hostapi.MethodWorkspaceClose, hostapi.WorkspaceCloseRequest{Scope: wsScope, Confirm: true}, &hostapi.IPCCommandMeta{CommandNamespace: ns2, CommandID: "close-2b"}); he != nil && he.Code != hostapi.CodeNotFound {
			t.Fatalf("close-2b: %v", he)
		}
		p2CopySQLiteFiles(t, snapDir, stateDirWS)
		if _, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen, hostapi.WorkspaceOpenRequest{Path: wsDir}, &hostapi.IPCCommandMeta{CommandNamespace: ns2, CommandID: "open-3"}); he != nil {
			t.Fatal(he)
		}
		if _, he, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession, hostapi.CreateSessionRequest{Scope: wsScope, Goal: "c2"}, &hostapi.IPCCommandMeta{CommandNamespace: ns1, CommandID: "c2"}); he == nil || he.Code != hostapi.CodeReconciliationRequired {
			t.Fatalf("replay c2 after rotation+GC+restore: got %v, want RECONCILIATION_REQUIRED", he)
		}

		// Global Control Domain rebuild: delete global_receipts.db and restart daemon -> old ns2 fails closed!
		if err := d.Shutdown(ctx); err != nil {
			t.Fatal(err)
		}
		for _, suffix := range []string{"global_receipts.db", "global_receipts.db-wal", "global_receipts.db-shm"} {
			_ = os.Remove(filepath.Join(base, "state", suffix))
		}
		d2, err := Start(Config{Profile: "p2f01", RuntimeDir: filepath.Join(base, "run"), StateDir: filepath.Join(base, "state")})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = d2.Shutdown(context.Background()) })
		cli2 := newDurableUnixClient(d2.Endpoint().SocketPath)
		hs3, he3, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli2, tok, hostapi.MethodHandshake, hostapi.HandshakeRequest{HostAPI: "1.3", ClientName: "gc-rest"}, nil)
		if he3 != nil {
			t.Fatal(he3)
		}
		if _, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli2, tok, hostapi.MethodWorkspaceOpen, hostapi.WorkspaceOpenRequest{Path: wsDir}, &hostapi.IPCCommandMeta{CommandNamespace: hs3.CommandNamespace, CommandID: "open-after-global-rebuild"}); he != nil {
			t.Fatal(he)
		}
		// Stale ns1/ns2 from before global rebuild MUST fail closed with RECONCILIATION_REQUIRED!
		if _, he, _ := callDaemonRPC[hostapi.SessionView](t, cli2, tok, hostapi.MethodCreateSession, hostapi.CreateSessionRequest{Scope: wsScope, Goal: "stale"}, &hostapi.IPCCommandMeta{CommandNamespace: ns1, CommandID: "c-stale"}); he == nil || he.Code != hostapi.CodeReconciliationRequired {
			t.Fatalf("stale ns1 after global rebuild: got %v, want RECONCILIATION_REQUIRED", he)
		}
	})

	t.Run("multi_workspace_and_multi_client_concurrency_isolation", func(t *testing.T) {
		d, base, ws1, cli := p2DaemonEnv(t, nil)
		ws2 := filepath.Join(base, "ws2")
		if err := os.MkdirAll(ws2, 0o755); err != nil {
			t.Fatal(err)
		}
		_, tok1, err := d.Clients().Register(RegisterOptions{PrincipalName: "cli1", Grants: allIPCGrants(), WorkspaceScopes: []string{"*"}})
		if err != nil {
			t.Fatal(err)
		}
		_, tok2, err := d.Clients().Register(RegisterOptions{PrincipalName: "cli2", Grants: allIPCGrants(), WorkspaceScopes: []string{"*"}})
		if err != nil {
			t.Fatal(err)
		}
		hs1, he1, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok1, hostapi.MethodHandshake, hostapi.HandshakeRequest{HostAPI: "1.3", ClientName: "cli1"}, nil)
		hs2, he2, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok2, hostapi.MethodHandshake, hostapi.HandshakeRequest{HostAPI: "1.3", ClientName: "cli2"}, nil)
		if he1 != nil || he2 != nil {
			t.Fatalf("handshakes: %v %v", he1, he2)
		}
		o1, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok1, hostapi.MethodWorkspaceOpen, hostapi.WorkspaceOpenRequest{Path: ws1}, &hostapi.IPCCommandMeta{CommandNamespace: hs1.CommandNamespace, CommandID: "o1"})
		if he != nil {
			t.Fatal(he)
		}
		o2, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok1, hostapi.MethodWorkspaceOpen, hostapi.WorkspaceOpenRequest{Path: ws2}, &hostapi.IPCCommandMeta{CommandNamespace: hs1.CommandNamespace, CommandID: "o2"})
		if he != nil {
			t.Fatal(he)
		}
		ws1ID, ws2ID := o1.Workspace.WorkspaceID, o2.Workspace.WorkspaceID

		// Concurrent multi-client + multi-workspace reservations must advance per-(ns,ws) sequences cleanly!
		var wg sync.WaitGroup
		errCh := make(chan error, 32)
		for i := range 6 {
			i := i
			wg.Add(3)
			go func() {
				defer wg.Done()
				if _, he, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok1, hostapi.MethodCreateSession,
					hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: ws1ID}, Goal: fmt.Sprintf("c1-w1-%d", i)},
					&hostapi.IPCCommandMeta{CommandNamespace: hs1.CommandNamespace, CommandID: fmt.Sprintf("c1-w1-%d", i)}); he != nil {
					errCh <- he
				}
			}()
			go func() {
				defer wg.Done()
				if _, he, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok1, hostapi.MethodCreateSession,
					hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: ws2ID}, Goal: fmt.Sprintf("c1-w2-%d", i)},
					&hostapi.IPCCommandMeta{CommandNamespace: hs1.CommandNamespace, CommandID: fmt.Sprintf("c1-w2-%d", i)}); he != nil {
					errCh <- he
				}
			}()
			go func() {
				defer wg.Done()
				if _, he, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok2, hostapi.MethodCreateSession,
					hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: ws1ID}, Goal: fmt.Sprintf("c2-w1-%d", i)},
					&hostapi.IPCCommandMeta{CommandNamespace: hs2.CommandNamespace, CommandID: fmt.Sprintf("c2-w1-%d", i)}); he != nil {
					errCh <- he
				}
			}()
		}
		wg.Wait()
		close(errCh)
		for e := range errCh {
			t.Fatalf("concurrent create failed: %v", e)
		}

		// Rebuild ONLY ws1: (hs1, ws1) and (hs2, ws1) are fenced, while (hs1, ws2) continues uninterrupted!
		stateDir1 := d.Workspaces().Engines()[ws1ID].StateInfo().Path
		if _, he, _ := callDaemonRPC[hostapi.WorkspaceCloseResult](t, cli, tok1, hostapi.MethodWorkspaceClose,
			hostapi.WorkspaceCloseRequest{Scope: hostapi.Scope{WorkspaceID: ws1ID}, Confirm: true},
			&hostapi.IPCCommandMeta{CommandNamespace: hs1.CommandNamespace, CommandID: "close-ws1"}); he != nil {
			t.Fatal(he)
		}
		for _, suffix := range []string{"lumencortex.db", "lumencortex.db-wal", "lumencortex.db-shm"} {
			_ = os.Remove(filepath.Join(stateDir1, suffix))
		}
		if _, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok1, hostapi.MethodWorkspaceOpen, hostapi.WorkspaceOpenRequest{Path: ws1}, &hostapi.IPCCommandMeta{CommandNamespace: hs1.CommandNamespace, CommandID: "reopen-ws1"}); he != nil {
			t.Fatal(he)
		}
		if _, he, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok1, hostapi.MethodCreateSession,
			hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: ws1ID}, Goal: "c1-w1-0"},
			&hostapi.IPCCommandMeta{CommandNamespace: hs1.CommandNamespace, CommandID: "c1-w1-0"}); he == nil || he.Code != hostapi.CodeReconciliationRequired {
			t.Fatalf("cli1 ws1 after rebuild: got %v, want RECONCILIATION_REQUIRED", he)
		}
		if _, he, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok2, hostapi.MethodCreateSession,
			hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: ws1ID}, Goal: "c2-w1-0"},
			&hostapi.IPCCommandMeta{CommandNamespace: hs2.CommandNamespace, CommandID: "c2-w1-0"}); he == nil || he.Code != hostapi.CodeReconciliationRequired {
			t.Fatalf("cli2 ws1 after rebuild: got %v, want RECONCILIATION_REQUIRED", he)
		}
		// ws2 was NOT rebuilt -> cli1 still executes cleanly on ws2!
		if s2, he, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok1, hostapi.MethodCreateSession,
			hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: ws2ID}, Goal: "still-healthy"},
			&hostapi.IPCCommandMeta{CommandNamespace: hs1.CommandNamespace, CommandID: "c1-w2-after"}); he != nil || s2.SessionID == "" {
			t.Fatalf("unaffected ws2 after ws1 rebuild: sess=%+v err=%v", s2, he)
		}
	})
}
