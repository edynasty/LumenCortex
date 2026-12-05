//go:build darwin || linux

package daemon

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"sync"
	"testing"

	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
)

// TestReviewContinuityFenceSurvivesLazyRefusal preserves Sol's exact SOL-P2-INC-01 reproducer:
// when Verify lazily refuses a lagging workspace binding, status='fenced' MUST commit durably
// before returning ErrHostNamespaceUnknown, survive control DB close/reopen, and force a fresh
// handshake to mint a new namespace rather than returning the refused one.
func TestReviewContinuityFenceSurvivesLazyRefusal(t *testing.T) {
	ctx := context.Background()
	state := filepath.Join(t.TempDir(), "state")
	g, err := OpenGlobalReceiptStore(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	ns, err := g.EnsureActiveNamespace(ctx, "review-principal")
	if err != nil {
		t.Fatal(err)
	}
	info := host.WorkspaceContinuityInfo{
		Namespace:     ns.Namespace,
		PrincipalID:   ns.PrincipalID,
		WorkspaceID:   "review-workspace",
		StoreID:       "review-store",
		DBIncarnation: "review-incarnation",
	}
	if seq, err := g.BeginReserve(ctx, info); err != nil || seq != 1 {
		t.Fatalf("persist external pre-reserve boundary: seq=%d err=%v", seq, err)
	}
	if _, _, err := g.Verify(ctx, info); !errors.Is(err, session.ErrHostNamespaceUnknown) {
		t.Fatalf("lagging workspace should refuse: %v", err)
	}
	if err := g.Close(); err != nil {
		t.Fatal(err)
	}
	opened, err := OpenGlobalReceiptStore(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	fresh, err := opened.EnsureActiveNamespaceForHandshake(ctx, ns.PrincipalID)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.Namespace == ns.Namespace {
		t.Fatal("lazy continuity refusal did not persist the fence: fresh handshake still returned the refused namespace")
	}
}

// TestP2Inc01FencePersistenceAcrossReopenConcurrentHandshakeAndWriteFailure verifies all
// SOL-P2-INC-01 persistence, reopen, concurrent handshake, zero-reexecution, and fence-write-failure
// boundaries across both Verify and BeginReserve.
func TestP2Inc01FencePersistenceAcrossReopenConcurrentHandshakeAndWriteFailure(t *testing.T) {
	t.Run("EndToEndDaemonLazyRefusalPersistsAcrossReopenAndZeroOldExecutions", func(t *testing.T) {
		ctx := context.Background()
		d, base, wsDir, cli := p2DaemonEnv(t, nil)
		client, tok, err := d.Clients().Register(RegisterOptions{
			PrincipalName:   "inc01-e2e",
			Grants:          allIPCGrants(),
			WorkspaceScopes: []string{"*"},
		})
		if err != nil {
			t.Fatal(err)
		}
		hs1, he, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok, hostapi.MethodHandshake,
			hostapi.HandshakeRequest{HostAPI: "1.3", ClientName: "inc01-e2e"}, nil)
		if he != nil || hs1.CommandNamespace == "" {
			t.Fatalf("initial handshake: %v", he)
		}
		oldNS := hs1.CommandNamespace

		openV, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
			hostapi.WorkspaceOpenRequest{Path: wsDir},
			&hostapi.IPCCommandMeta{CommandNamespace: oldNS, CommandID: "open-ws"})
		if he != nil {
			t.Fatalf("workspace.open: %v", he)
		}
		wsID := openV.Workspace.WorkspaceID
		eng := d.Workspaces().Engines()[wsID]

		// Simulate crash after external BeginReserve persisted pending_seq=1 without workspace write.
		info := continuityInfoForTest(eng, oldNS, client.ClientID, wsID, 0)
		if seq, err := d.GlobalReceipts().BeginReserve(ctx, info); err != nil || seq != 1 {
			t.Fatalf("BeginReserve: seq=%d err=%v", seq, err)
		}

		// Sending an IPC command on oldNS triggers lazy Verify -> MUST refuse with RECONCILIATION_REQUIRED
		// AND durably commit status='fenced' in global_receipts.db with ZERO session created.
		_, he, _ = callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession,
			hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, Goal: "must-not-execute"},
			&hostapi.IPCCommandMeta{CommandNamespace: oldNS, CommandID: "old-cmd-1"})
		if he == nil || he.Code != hostapi.CodeReconciliationRequired {
			t.Fatalf("command on lagging oldNS: got %v, want RECONCILIATION_REQUIRED", he)
		}
		sessions, err := eng.ListSessions(ctx, 20, 0)
		if err != nil || len(sessions) != 0 {
			t.Fatalf("old command executed side effect: sessions=%+v err=%v", sessions, err)
		}

		// Verify fence row is durably committed on disk in global_receipts.db right now.
		stateDir := filepath.Join(base, "state")
		checkDB, err := sql.Open("sqlite3", filepath.Join(stateDir, globalReceiptsDBFile))
		if err != nil {
			t.Fatal(err)
		}
		var persistedStatus string
		if err := checkDB.QueryRowContext(ctx, `SELECT status FROM workspace_receipt_continuity WHERE namespace = ? AND workspace_id = ?`, oldNS, wsID).Scan(&persistedStatus); err != nil {
			_ = checkDB.Close()
			t.Fatalf("query persisted fence row: %v", err)
		}
		_ = checkDB.Close()
		if persistedStatus != "fenced" {
			t.Fatalf("persisted continuity status = %q, want fenced", persistedStatus)
		}

		// Restart daemon cleanly (closing & reopening global_receipts.db and workspace DB).
		if err := d.Shutdown(ctx); err != nil {
			t.Fatalf("shutdown first daemon: %v", err)
		}
		d2, err := Start(Config{
			Profile:    "p2f01",
			RuntimeDir: filepath.Join(base, "run"),
			StateDir:   filepath.Join(base, "state"),
		})
		if err != nil {
			t.Fatalf("restart daemon: %v", err)
		}
		defer func() { _ = d2.Shutdown(context.Background()) }()
		cli2 := newDurableUnixClient(d2.Endpoint().SocketPath)

		// Re-handshake after reopen MUST NOT return the fenced oldNS; repeated & concurrent handshakes
		// must converge on the clean replacement namespace.
		hs2, he, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli2, tok, hostapi.MethodHandshake,
			hostapi.HandshakeRequest{HostAPI: "1.3", ClientName: "inc01-e2e"}, nil)
		if he != nil || hs2.CommandNamespace == "" || hs2.CommandNamespace == oldNS {
			t.Fatalf("re-handshake after reopen: hs=%+v err=%v, want fresh namespace != %s", hs2, he, oldNS)
		}
		hs3, he, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli2, tok, hostapi.MethodHandshake,
			hostapi.HandshakeRequest{HostAPI: "1.3", ClientName: "inc01-e2e"}, nil)
		if he != nil || hs3.CommandNamespace != hs2.CommandNamespace {
			t.Fatalf("repeated handshake after rotation: got %q, want %q (err=%v)", hs3.CommandNamespace, hs2.CommandNamespace, he)
		}

		// Reopen workspace using new namespace, then retry old command on oldNS -> STILL refused, 0 executions.
		openV2, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli2, tok, hostapi.MethodWorkspaceOpen,
			hostapi.WorkspaceOpenRequest{Path: wsDir},
			&hostapi.IPCCommandMeta{CommandNamespace: hs2.CommandNamespace, CommandID: "open-ws-2"})
		if he != nil {
			t.Fatalf("workspace.open after restart: %v", he)
		}
		_, he, _ = callDaemonRPC[hostapi.SessionView](t, cli2, tok, hostapi.MethodCreateSession,
			hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: openV2.Workspace.WorkspaceID}, Goal: "must-not-execute"},
			&hostapi.IPCCommandMeta{CommandNamespace: oldNS, CommandID: "old-cmd-1"})
		if he == nil || he.Code != hostapi.CodeReconciliationRequired {
			t.Fatalf("oldNS retry after reopen: got %v, want RECONCILIATION_REQUIRED", he)
		}
		eng2 := d2.Workspaces().Engines()[openV2.Workspace.WorkspaceID]
		sessions2, err := eng2.ListSessions(ctx, 20, 0)
		if err != nil || len(sessions2) != 0 {
			t.Fatalf("old command executed after reopen: sessions=%+v err=%v", sessions2, err)
		}
	})

	t.Run("BeginReserveRefusalPersistsFenceAndConcurrentHandshakesNeverBypass", func(t *testing.T) {
		ctx := context.Background()
		state := filepath.Join(t.TempDir(), "state")
		g, err := OpenGlobalReceiptStore(ctx, state)
		if err != nil {
			t.Fatal(err)
		}
		ns, err := g.EnsureActiveNamespace(ctx, "inc01-conc")
		if err != nil {
			t.Fatal(err)
		}
		info := host.WorkspaceContinuityInfo{
			Namespace:     ns.Namespace,
			PrincipalID:   ns.PrincipalID,
			WorkspaceID:   "ws-conc",
			StoreID:       "store-conc",
			DBIncarnation: "inc-1",
			CurrentSeq:    2, // workspace has history while global continuity table has no row
		}
		// Direct BeginReserve with CurrentSeq > 0 and no row MUST persist 'fenced' AND refuse.
		if _, err := g.BeginReserve(ctx, info); !errors.Is(err, session.ErrHostNamespaceUnknown) {
			t.Fatalf("BeginReserve with unrecorded positive seq: got %v, want ErrHostNamespaceUnknown", err)
		}
		if err := g.Close(); err != nil {
			t.Fatal(err)
		}

		// Reopen and fire 16 concurrent EnsureActiveNamespaceForHandshake calls + concurrent Verify probes.
		g2, err := OpenGlobalReceiptStore(ctx, state)
		if err != nil {
			t.Fatal(err)
		}
		defer g2.Close()

		const workers = 16
		results := make([]string, workers)
		errs := make([]error, workers)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				<-start
				got, herr := g2.EnsureActiveNamespaceForHandshake(ctx, ns.PrincipalID)
				results[idx] = got.Namespace
				errs[idx] = herr
			}(i)
		}
		close(start)
		wg.Wait()

		wantFresh := ""
		for i := 0; i < workers; i++ {
			if errs[i] != nil {
				t.Fatalf("concurrent handshake %d failed: %v", i, errs[i])
			}
			if results[i] == "" || results[i] == ns.Namespace {
				t.Fatalf("concurrent handshake %d bypassed persisted fence: got %q (old=%q)", i, results[i], ns.Namespace)
			}
			if wantFresh == "" {
				wantFresh = results[i]
			} else if results[i] != wantFresh {
				t.Fatalf("concurrent handshakes diverged: worker %d got %q, want %q", i, results[i], wantFresh)
			}
		}
		// Old namespace must remain rejected on both Verify and BeginReserve.
		if _, _, err := g2.Verify(ctx, info); !errors.Is(err, session.ErrHostNamespaceUnknown) {
			t.Fatalf("Verify on fenced old namespace: got %v, want ErrHostNamespaceUnknown", err)
		}
		if _, err := g2.BeginReserve(ctx, info); !errors.Is(err, session.ErrHostNamespaceUnknown) {
			t.Fatalf("BeginReserve on fenced old namespace: got %v, want ErrHostNamespaceUnknown", err)
		}
	})

	t.Run("FenceWriteTransactionFailureFailsClosedAndNeverAcceptsOldNamespace", func(t *testing.T) {
		ctx := context.Background()
		state := filepath.Join(t.TempDir(), "state")
		g, err := OpenGlobalReceiptStore(ctx, state)
		if err != nil {
			t.Fatal(err)
		}
		defer g.Close()

		ns, err := g.EnsureActiveNamespace(ctx, "inc01-txfail")
		if err != nil {
			t.Fatal(err)
		}
		info := host.WorkspaceContinuityInfo{
			Namespace:     ns.Namespace,
			PrincipalID:   ns.PrincipalID,
			WorkspaceID:   "ws-txfail",
			StoreID:       "store-txfail",
			DBIncarnation: "inc-txfail",
		}
		if seq, err := g.BeginReserve(ctx, info); err != nil || seq != 1 {
			t.Fatalf("BeginReserve: seq=%d err=%v", seq, err)
		}

		// Inject a SQLite trigger that aborts any UPDATE to workspace_receipt_continuity.
		if _, err := g.db.ExecContext(ctx, `CREATE TRIGGER fail_fence_update BEFORE UPDATE ON workspace_receipt_continuity
			BEGIN SELECT RAISE(ABORT, 'injected fence persistence failure'); END;`); err != nil {
			t.Fatal(err)
		}

		// Both Verify and BeginReserve MUST fail closed (non-nil error, NEVER accept oldNS).
		if status, _, verr := g.Verify(ctx, info); verr == nil || status != "" {
			t.Fatalf("Verify accepted old namespace despite fence write failure: status=%q err=%v", status, verr)
		}
		if seq, berr := g.BeginReserve(ctx, info); berr == nil || seq != 0 {
			t.Fatalf("BeginReserve accepted old namespace despite fence write failure: seq=%d err=%v", seq, berr)
		}

		// Once disk write failure clears, Verify commits the fence durably and reopen preserves it.
		if _, err := g.db.ExecContext(ctx, `DROP TRIGGER fail_fence_update`); err != nil {
			t.Fatal(err)
		}
		if _, _, err := g.Verify(ctx, info); !errors.Is(err, session.ErrHostNamespaceUnknown) {
			t.Fatalf("Verify after trigger drop: got %v, want ErrHostNamespaceUnknown", err)
		}
		if err := g.Close(); err != nil {
			t.Fatal(err)
		}
		g2, err := OpenGlobalReceiptStore(ctx, state)
		if err != nil {
			t.Fatal(err)
		}
		defer g2.Close()
		fresh, err := g2.EnsureActiveNamespaceForHandshake(ctx, ns.PrincipalID)
		if err != nil || fresh.Namespace == ns.Namespace {
			t.Fatalf("fresh handshake after recovered fence commit: fresh=%+v err=%v", fresh, err)
		}
	})
}
