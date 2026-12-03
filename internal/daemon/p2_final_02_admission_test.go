//go:build darwin || linux

package daemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

func continuityInfoForTest(eng *runtime.Engine, ns, principalID, wsID string, seq int64) host.WorkspaceContinuityInfo {
	return host.WorkspaceContinuityInfo{
		Namespace:     ns,
		PrincipalID:   principalID,
		WorkspaceID:   wsID,
		StoreID:       eng.HostReceiptStoreID(),
		DBIncarnation: eng.StateInfo().DBIncarnation,
		CurrentSeq:    seq,
	}
}

// Inherited verbatim from Sol cross-review probe (SOL-P2-F02 / P2-FINAL-02):
// The bound includes growth under legitimate concurrent work, and does not throw away unknowns.
func TestSolGlobalReceiptAdmissionAtCapacity(t *testing.T) {
	ctx := context.Background()
	g, err := OpenGlobalReceiptStore(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	ns, err := g.EnsureActiveNamespace(ctx, "sol-test")
	if err != nil {
		t.Fatal(err)
	}
	cap := g.RetentionPolicy().MaxActiveReceiptsPerNamespace
	for i := 0; i <= cap; i++ {
		id := fmt.Sprintf("pending-%d", i)
		_, created, err := g.Reserve(ctx, session.HostCommandReceipt{Namespace: ns.Namespace, CommandID: id, PrincipalID: ns.PrincipalID, WorkspaceID: GlobalControlWorkspace, Method: hostapi.MethodWorkspaceOpen, IntentDigest: id})
		if i == cap && err == nil && created {
			t.Fatalf("admitted reservation %d with cap=%d and no completed receipts", i+1, cap)
		}
		if i < cap && (err != nil || !created) {
			t.Fatalf("reservation %d: created=%t err=%v", i, created, err)
		}
	}
}

// TestP2Final02AdmissionBoundsWorkspaceAndGlobal verifies atomic new-command admission bounds across
// both Global Control and Workspace receipt domains, unresolved bounds across namespace rotations
// and restarts, concurrent admission races, non-blocking authorized lookup/replay at 100% capacity,
// explicit operator recovery, and zero business side effects on capacity-rejected IPC calls.
func TestP2Final02AdmissionBoundsWorkspaceAndGlobal(t *testing.T) {
	t.Run("GlobalConcurrentAdmissionAndLookupAtFullCapacity", func(t *testing.T) {
		ctx := context.Background()
		g, err := OpenGlobalReceiptStore(ctx, filepath.Join(t.TempDir(), "state"))
		if err != nil {
			t.Fatal(err)
		}
		defer g.Close()
		g.SetRetentionPolicy(session.HostReceiptRetentionPolicy{
			MaxActiveReceiptsPerNamespace: 16,
			MaxRetiredReceipts:            8,
			MaxRetiredNamespaces:          8,
			MaxUnresolvedPerPrincipal:     16,
			MaxUnresolvedTotal:            32,
			MaxTotalReceipts:              64,
		})
		ns, err := g.EnsureActiveNamespace(ctx, "cli-conc")
		if err != nil {
			t.Fatal(err)
		}

		const workers = 40
		var admitted atomic.Int32
		var rejected atomic.Int32
		var wg sync.WaitGroup
		startCh := make(chan struct{})
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				<-startCh
				cid := fmt.Sprintf("race-%02d", idx)
				_, created, rerr := g.Reserve(ctx, session.HostCommandReceipt{
					Namespace:    ns.Namespace,
					CommandID:    cid,
					PrincipalID:  ns.PrincipalID,
					WorkspaceID:  GlobalControlWorkspace,
					Method:       hostapi.MethodConfigPatch,
					IntentDigest: "sha256:" + cid,
				})
				switch {
				case rerr == nil && created:
					admitted.Add(1)
				case errors.Is(rerr, session.ErrHostReceiptCapacityExceeded) && !created:
					rejected.Add(1)
				default:
					t.Errorf("worker %d unexpected result: created=%v err=%v", idx, created, rerr)
				}
			}(i)
		}
		close(startCh)
		wg.Wait()

		if admitted.Load() != 16 || rejected.Load() != workers-16 {
			t.Fatalf("admitted=%d rejected=%d, want 16 and %d", admitted.Load(), rejected.Load(), workers-16)
		}

		// Authorized lookup and existing-command replay MUST still succeed at 100% capacity.
		stats, err := g.Stats(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if stats.TotalReceipts != 16 || stats.ProtectedReceipts != 16 {
			t.Fatalf("stats=%+v, want Total=16 Protected=16", stats)
		}
		foundOne := false
		for i := 0; i < workers; i++ {
			cid := fmt.Sprintf("race-%02d", i)
			got, gerr := g.Get(ctx, ns.Namespace, cid, ns.PrincipalID)
			if gerr == nil {
				foundOne = true
				existing, created, rerr := g.Reserve(ctx, session.HostCommandReceipt{
					Namespace:    ns.Namespace,
					CommandID:    cid,
					PrincipalID:  ns.PrincipalID,
					WorkspaceID:  GlobalControlWorkspace,
					Method:       hostapi.MethodConfigPatch,
					IntentDigest: "sha256:" + cid,
				})
				if rerr != nil || created || existing == nil || existing.CommandID != cid {
					t.Fatalf("existing command replay at capacity failed: existing=%+v created=%v err=%v", existing, created, rerr)
				}
				if got.Phase != session.HostReceiptReserved {
					t.Fatalf("got phase=%q, want reserved", got.Phase)
				}
				break
			}
		}
		if !foundOne {
			t.Fatal("expected at least one admitted command readable via Get")
		}
	})

	t.Run("RotationCannotBypassUnresolvedBudgetRestartPreservesAndRecoveryWorks", func(t *testing.T) {
		ctx := context.Background()
		stateDir := filepath.Join(t.TempDir(), "state-rot")
		policy := session.HostReceiptRetentionPolicy{
			MaxActiveReceiptsPerNamespace: 4,
			MaxRetiredReceipts:            2,
			MaxRetiredNamespaces:          2,
			MaxUnresolvedPerPrincipal:     3,
			MaxUnresolvedTotal:            5,
			MaxTotalReceipts:              10,
		}
		g, err := OpenGlobalReceiptStore(ctx, stateDir)
		if err != nil {
			t.Fatal(err)
		}
		g.SetRetentionPolicy(policy)

		// Accumulate 3 outcome_unknown rows across TWO rotated namespaces for cli-rot.
		ns1, err := g.EnsureActiveNamespace(ctx, "cli-rot")
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 2; i++ {
			rec := session.HostCommandReceipt{
				Namespace:    ns1.Namespace,
				CommandID:    fmt.Sprintf("unk-1-%d", i),
				PrincipalID:  "cli-rot",
				WorkspaceID:  GlobalControlWorkspace,
				Method:       hostapi.MethodConfigPatch,
				IntentDigest: fmt.Sprintf("sha256:unk-1-%d", i),
				Phase:        session.HostReceiptSettled,
				Outcome:      "outcome_unknown",
				Disposition:  session.HostDispositionOutcomeUnknown,
			}
			if _, created, err := g.Reserve(ctx, rec); err != nil || !created {
				t.Fatalf("reserve %s: created=%v err=%v", rec.CommandID, created, err)
			}
			if err := g.Commit(ctx, rec); err != nil {
				t.Fatal(err)
			}
		}

		// Rotate namespace: unresolved budget MUST carry across retired ns1!
		ns2, err := g.RotateNamespace(ctx, "cli-rot")
		if err != nil {
			t.Fatal(err)
		}
		rec3 := session.HostCommandReceipt{
			Namespace:    ns2.Namespace,
			CommandID:    "unk-2-0",
			PrincipalID:  "cli-rot",
			WorkspaceID:  GlobalControlWorkspace,
			Method:       hostapi.MethodConfigPatch,
			IntentDigest: "sha256:unk-2-0",
			Phase:        session.HostReceiptSettled,
			Outcome:      "outcome_unknown",
			Disposition:  session.HostDispositionOutcomeUnknown,
		}
		if _, created, err := g.Reserve(ctx, rec3); err != nil || !created {
			t.Fatalf("reserve 3rd unresolved: created=%v err=%v", created, err)
		}
		if err := g.Commit(ctx, rec3); err != nil {
			t.Fatal(err)
		}

		// Rotate AGAIN to brand-new empty ns3: MUST STILL reject new command because principalUnresolved==3!
		ns3, err := g.RotateNamespace(ctx, "cli-rot")
		if err != nil {
			t.Fatal(err)
		}
		if _, created, err := g.Reserve(ctx, session.HostCommandReceipt{
			Namespace:    ns3.Namespace,
			CommandID:    "bypass-attempt",
			PrincipalID:  "cli-rot",
			WorkspaceID:  GlobalControlWorkspace,
			Method:       hostapi.MethodConfigPatch,
			IntentDigest: "sha256:bypass",
		}); !errors.Is(err, session.ErrHostReceiptCapacityExceeded) || created {
			t.Fatalf("rotation bypassed unresolved cap: created=%v err=%v, want ErrHostReceiptCapacityExceeded", created, err)
		}

		// Restart store: budget and unresolved rows MUST survive restart & maintenance/GC!
		if err := g.Close(); err != nil {
			t.Fatal(err)
		}
		g2, err := OpenGlobalReceiptStore(ctx, stateDir)
		if err != nil {
			t.Fatal(err)
		}
		defer g2.Close()
		g2.SetRetentionPolicy(policy)
		if _, err := g2.Maintain(ctx); err != nil {
			t.Fatal(err)
		}
		if _, created, err := g2.Reserve(ctx, session.HostCommandReceipt{
			Namespace:    ns3.Namespace,
			CommandID:    "after-restart-blocked",
			PrincipalID:  "cli-rot",
			WorkspaceID:  GlobalControlWorkspace,
			Method:       hostapi.MethodConfigPatch,
			IntentDigest: "sha256:after-restart",
		}); !errors.Is(err, session.ErrHostReceiptCapacityExceeded) || created {
			t.Fatalf("after restart should still be blocked: created=%v err=%v", created, err)
		}
		// Existing lookup on retired ns1 MUST still work and preserve outcome_unknown.
		gotUnk, err := g2.Get(ctx, ns1.Namespace, "unk-1-0", "cli-rot")
		if err != nil || gotUnk.Disposition != session.HostDispositionOutcomeUnknown {
			t.Fatalf("Get retired unknown at capacity: rec=%+v err=%v", gotUnk, err)
		}

		// Multi-principal total cap check: cli-other can admit up to MaxUnresolvedTotal (5 - 3 = 2), 3rd blocked!
		otherNS, err := g2.EnsureActiveNamespace(ctx, "cli-other")
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 2; i++ {
			if _, created, err := g2.Reserve(ctx, session.HostCommandReceipt{
				Namespace:    otherNS.Namespace,
				CommandID:    fmt.Sprintf("other-%d", i),
				PrincipalID:  "cli-other",
				WorkspaceID:  GlobalControlWorkspace,
				Method:       hostapi.MethodConfigPatch,
				IntentDigest: fmt.Sprintf("sha256:other-%d", i),
			}); err != nil || !created {
				t.Fatalf("cli-other reserve %d: created=%v err=%v", i, created, err)
			}
		}
		if _, created, err := g2.Reserve(ctx, session.HostCommandReceipt{
			Namespace:    otherNS.Namespace,
			CommandID:    "other-overflow-total",
			PrincipalID:  "cli-other",
			WorkspaceID:  GlobalControlWorkspace,
			Method:       hostapi.MethodConfigPatch,
			IntentDigest: "sha256:other-overflow-total",
		}); !errors.Is(err, session.ErrHostReceiptCapacityExceeded) || created {
			t.Fatalf("store-wide unresolved cap failed: created=%v err=%v", created, err)
		}
		// Explicit recovery MUST refuse active namespace / reserved rows!
		if _, err := g2.AcknowledgeRetiredOutcomeUnknown(ctx, otherNS.Namespace, "other-0", "cli-other"); !errors.Is(err, session.ErrHostReceiptConflict) {
			t.Fatalf("Acknowledge on active reserved row: got %v, want ErrHostReceiptConflict", err)
		}
		// Explicit recovery on retired settled/outcome_unknown row succeeds, keeps outcome='outcome_unknown' (never fabricates succeeded), and frees 1 slot!
		acked, err := g2.AcknowledgeRetiredOutcomeUnknown(ctx, ns1.Namespace, "unk-1-0", "cli-rot")
		if err != nil || !acked {
			t.Fatalf("AcknowledgeRetiredOutcomeUnknown: acked=%v err=%v", acked, err)
		}
		tomb, err := g2.Get(ctx, ns1.Namespace, "unk-1-0", "cli-rot")
		if err != nil || tomb.Phase != session.HostReceiptTombstone || tomb.Outcome != "outcome_unknown" || tomb.Disposition != "" {
			t.Fatalf("acknowledged receipt = %+v err=%v, want tombstone/outcome_unknown/empty-disp", tomb, err)
		}
		pubTomb := globalReceiptToPublic(tomb)
		if pubTomb.Outcome != hostapi.OutcomeUnknown {
			t.Fatalf("public acknowledged tombstone fabricated outcome=%q, want unknown", pubTomb.Outcome)
		}
		// Now cli-rot has 2 unresolved < 3 AND store total has 4 unresolved < 5 -> new admission in ns3 succeeds!
		if _, created, err := g2.Reserve(ctx, session.HostCommandReceipt{
			Namespace:    ns3.Namespace,
			CommandID:    "after-recovery-ok",
			PrincipalID:  "cli-rot",
			WorkspaceID:  GlobalControlWorkspace,
			Method:       hostapi.MethodConfigPatch,
			IntentDigest: "sha256:after-recovery-ok",
		}); err != nil || !created {
			t.Fatalf("new command after explicit recovery failed: created=%v err=%v", created, err)
		}
	})

	t.Run("WorkspaceDaemonIPCZeroSideEffectAndContinuityIntactAtCapacity", func(t *testing.T) {
		ctx := context.Background()
		d, base, _, cli := newTestDaemonEnv(t, nil)
		wsDir := filepath.Join(base, "ws-cap")
		if err := os.MkdirAll(wsDir, 0o700); err != nil {
			t.Fatal(err)
		}
		rec, tok, err := d.Clients().Register(RegisterOptions{
			PrincipalName:   "cap-client",
			Grants:          allIPCGrants(),
			WorkspaceScopes: []string{"*"},
		})
		if err != nil {
			t.Fatal(err)
		}
		hs, he, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok, hostapi.MethodHandshake,
			hostapi.HandshakeRequest{HostAPI: "1.3", ClientName: "cap-client"}, nil)
		if he != nil || hs.CommandNamespace == "" {
			t.Fatalf("handshake: %v", he)
		}
		ns := hs.CommandNamespace
		openV, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
			hostapi.WorkspaceOpenRequest{Path: wsDir}, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "open-ws"})
		if he != nil {
			t.Fatalf("workspace.open: %v", he)
		}
		wsID := openV.Workspace.WorkspaceID
		eng := d.Workspaces().Engines()[wsID]
		eng.SetHostReceiptRetentionPolicy(session.HostReceiptRetentionPolicy{
			MaxActiveReceiptsPerNamespace: 2,
			MaxRetiredReceipts:            2,
			MaxRetiredNamespaces:          2,
			MaxUnresolvedPerPrincipal:     2,
			MaxUnresolvedTotal:            4,
			MaxTotalReceipts:              8,
		})

		// Create 1 real session first (establishes continuity seq=1, settled).
		firstSess, he, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession,
			hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, Goal: "first-ok"},
			&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "create-1"})
		if he != nil || firstSess.SessionID == "" {
			t.Fatalf("first create: %v", he)
		}
		// Seed 1 unresolved reserved row directly in ws active namespace (now ns has 2/2 rows -> at active cap!).
		// Advance continuity consistently by reserving via ReserveHostReceiptWithContinuity and ConfirmReserve.
		curSeq, err := eng.HostReceiptContinuitySeq(ctx, ns)
		if err != nil {
			t.Fatal(err)
		}
		_, created, newSeq, err := eng.ReserveHostReceiptWithContinuity(ctx, session.HostCommandReceipt{
			Namespace:    ns,
			CommandID:    "inflight-2",
			PrincipalID:  rec.ClientID,
			WorkspaceID:  wsID,
			Method:       hostapi.MethodCreateSession,
			IntentDigest: "sha256:inflight-2",
		}, curSeq+1)
		if err != nil || !created {
			t.Fatalf("seed inflight-2: created=%v err=%v", created, err)
		}
		// Keep external continuity aligned with seeded reservation.
		if _, err := d.GlobalReceipts().BeginReserve(ctx, continuityInfoForTest(eng, ns, rec.ClientID, wsID, curSeq)); err != nil {
			t.Fatal(err)
		}
		if err := d.GlobalReceipts().ConfirmReserve(ctx, continuityInfoForTest(eng, ns, rec.ClientID, wsID, newSeq), newSeq); err != nil {
			t.Fatal(err)
		}

		// Now call session.create with a brand-new commandId over real IPC. P2INC-OPUS-F02 (deliberate
		// semantic change, previously CAPACITY_EXCEEDED): the saturated namespace still has unresolved
		// budget, so the authority rotates it and the command is answered RECONCILIATION_REQUIRED naming
		// the fresh namespace - and still executes ZERO business side effects (session count remains 1)!
		_, he, _ = callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession,
			hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, Goal: "must-not-exist"},
			&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "create-overflow-3"})
		if he == nil || he.Code != hostapi.CodeReconciliationRequired || !strings.Contains(string(he.Details), "gns_") || strings.Contains(string(he.Details), ns) {
			t.Fatalf("workspace IPC at namespace capacity: got %v, want RECONCILIATION_REQUIRED naming a fresh namespace", he)
		}
		sessions, err := eng.ListSessions(ctx, 20, 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(sessions) != 1 || sessions[0].ID != firstSess.SessionID {
			t.Fatalf("business side effect occurred on capacity-rejected command: sessions=%+v", sessions)
		}

		// Authorized lookup and existing replay MUST still succeed (AND continuity was NOT falsely fenced by AbortReserve!).
		rcpt, he, _ := callDaemonRPC[hostapi.CommandReceipt](t, cli, tok, hostapi.MethodCommandReceipt,
			hostapi.ReceiptRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, CommandNamespace: ns, CommandID: "create-1"}, nil)
		if he != nil || rcpt.SessionID != firstSess.SessionID || rcpt.Phase != hostapi.PhaseSettled {
			t.Fatalf("command.receipt at 100%% capacity failed: rcpt=%+v err=%v", rcpt, he)
		}
		replaySess, he, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession,
			hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, Goal: "first-ok"},
			&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "create-1"})
		if he != nil || replaySess.SessionID != firstSess.SessionID {
			t.Fatalf("replay at 100%% capacity failed: sess=%+v err=%v", replaySess, he)
		}

		// Settle inflight-2 -> active namespace now reaches 2 terminal rows, auto-rotates on commit/handshake,
		// and a fresh command succeeds without any false continuity fence!
		if err := eng.CommitHostReceipt(ctx, session.HostCommandReceipt{
			Namespace:    ns,
			CommandID:    "inflight-2",
			PrincipalID:  rec.ClientID,
			WorkspaceID:  wsID,
			Method:       hostapi.MethodCreateSession,
			IntentDigest: "sha256:inflight-2",
			Phase:        session.HostReceiptSettled,
			Outcome:      "succeeded",
		}); err != nil {
			t.Fatal(err)
		}
		freshNS, err := d.GlobalReceipts().RotateNamespace(ctx, rec.ClientID)
		if err != nil {
			t.Fatal(err)
		}
		secondSess, he, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession,
			hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, Goal: "after-settle-ok"},
			&hostapi.IPCCommandMeta{CommandNamespace: freshNS.Namespace, CommandID: "create-after-recovery"})
		if he != nil || secondSess.SessionID == "" || secondSess.SessionID == firstSess.SessionID {
			t.Fatalf("new command after settling/rotation failed: sess=%+v err=%v", secondSess, he)
		}
	})
}
