//go:build darwin || linux

package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
)

// TestReviewWorkspaceAdmissionReclaimsExternallyRetiredRows preserves Sol's exact SOL-P2-INC-02
// reproducer: when the global control store rotates namespaces externally while clean settled
// workspace receipts fill MaxTotalReceipts with 0 protected rows, the first command in the fresh
// namespace MUST reconcile verified global retirements and succeed rather than returning
// CAPACITY_EXCEEDED.
func TestReviewWorkspaceAdmissionReclaimsExternallyRetiredRows(t *testing.T) {
	ctx := context.Background()
	d, _, ws, cli := p2DaemonEnv(t, nil)
	client, tok, err := d.Clients().Register(RegisterOptions{
		PrincipalName:   "review-cap",
		Grants:          allIPCGrants(),
		WorkspaceScopes: []string{"*"},
	})
	if err != nil {
		t.Fatal(err)
	}
	handshake, he, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok, hostapi.MethodHandshake,
		hostapi.HandshakeRequest{HostAPI: "1.3", ClientName: "review"}, nil)
	if he != nil {
		t.Fatal(he)
	}
	open, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: ws},
		&hostapi.IPCCommandMeta{CommandNamespace: handshake.CommandNamespace, CommandID: "open"})
	if he != nil {
		t.Fatal(he)
	}
	id := open.Workspace.WorkspaceID
	e := d.Workspaces().Engines()[id]
	e.SetHostReceiptRetentionPolicy(session.HostReceiptRetentionPolicy{
		MaxActiveReceiptsPerNamespace: 16,
		MaxRetiredReceipts:            1,
		MaxRetiredNamespaces:          2,
		MaxUnresolvedPerPrincipal:     3,
		MaxUnresolvedTotal:            3,
		MaxTotalReceipts:              3,
	})
	create := func(ns string) (hostapi.SessionView, *hostapi.Error) {
		v, he, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession,
			hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: id}, Goal: "bounded review fixture"},
			&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "create"})
		return v, he
	}
	ns := handshake.CommandNamespace
	for i := 0; i < 3; i++ {
		v, he := create(ns)
		if he != nil || v.SessionID == "" {
			t.Fatalf("fill clean durable receipts: i=%d, err=%v", i, he)
		}
		next, rotated, err := d.GlobalReceipts().RetireAndRotateIfActive(ctx, client.ClientID, ns)
		if err != nil || !rotated || next == ns {
			t.Fatalf("ordinary control namespace rotation: rotated=%t err=%v", rotated, err)
		}
		ns = next
	}
	before, err := e.HostReceiptStats(ctx)
	if err != nil || before.TotalReceipts != 3 || before.ProtectedReceipts != 0 {
		t.Fatalf("expected full store of clean historical receipts: %+v err=%v", before, err)
	}
	if v, he := create(ns); he != nil || v.SessionID == "" {
		t.Fatalf("fresh command after control rotations should reclaim clean retired rows; local retired receipts=%d: %v", before.RetiredReceipts, he)
	}
}

// TestP2Inc02PostRotationCapacityPreservesHistoryBoundsActiveAndProtectsUnresolved verifies:
//  1. Settled historical receipts in rotated namespaces do NOT block the new namespace's first
//     command under a scaled-down policy, while retained historical receipts and replay fences stay
//     intact.
//  2. Genuine active in-flight reservations in the new namespace remain strictly capacity-limited.
//  3. Externally retired namespaces belonging to another principal are also reconciled cleanly at
//     the capacity boundary without disturbing that principal's active or unresolved receipts.
//  4. Unresolved rows (reserved/outcome_unknown) in rotated namespaces are NEVER evicted and
//     continue to enforce hard unresolved caps.
func TestP2Inc02PostRotationCapacityPreservesHistoryBoundsActiveAndProtectsUnresolved(t *testing.T) {
	t.Run("RetainedHistoryReplayFenceAndRealActiveReservationLimit", func(t *testing.T) {
		ctx := context.Background()
		d, _, ws, cli := p2DaemonEnv(t, nil)
		client, tok, err := d.Clients().Register(RegisterOptions{
			PrincipalName:   "inc02-hist",
			Grants:          allIPCGrants(),
			WorkspaceScopes: []string{"*"},
		})
		if err != nil {
			t.Fatal(err)
		}
		hs, he, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok, hostapi.MethodHandshake,
			hostapi.HandshakeRequest{HostAPI: "1.3", ClientName: "inc02-hist"}, nil)
		if he != nil {
			t.Fatal(he)
		}
		openV, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
			hostapi.WorkspaceOpenRequest{Path: ws},
			&hostapi.IPCCommandMeta{CommandNamespace: hs.CommandNamespace, CommandID: "open"})
		if he != nil {
			t.Fatal(he)
		}
		wsID := openV.Workspace.WorkspaceID
		eng := d.Workspaces().Engines()[wsID]
		eng.SetHostReceiptRetentionPolicy(session.HostReceiptRetentionPolicy{
			MaxActiveReceiptsPerNamespace: 2,
			MaxRetiredReceipts:            2,
			MaxRetiredNamespaces:          4,
			MaxUnresolvedPerPrincipal:     2,
			MaxUnresolvedTotal:            2,
			MaxTotalReceipts:              4,
		})

		ns0 := hs.CommandNamespace
		var histSessions [2]hostapi.SessionView
		for i := 0; i < 2; i++ {
			v, he, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession,
				hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, Goal: fmt.Sprintf("hist-%d", i)},
				&hostapi.IPCCommandMeta{CommandNamespace: ns0, CommandID: fmt.Sprintf("hist-%d", i)})
			if he != nil || v.SessionID == "" {
				t.Fatalf("create hist-%d: %v", i, he)
			}
			histSessions[i] = v
		}
		// Creating 2 settled receipts saturates MaxActiveReceiptsPerNamespace=2 and auto-rotates ns0 -> ns1;
		// fetch the new active namespace via RetireAndRotateIfActive (idempotent if already rotated).
		ns1, _, err := d.GlobalReceipts().RetireAndRotateIfActive(ctx, client.ClientID, ns0)
		if err != nil || ns1 == "" || ns1 == ns0 {
			t.Fatalf("resolve rotated ns1 from ns0: ns1=%q err=%v", ns1, err)
		}
		st, err := eng.HostReceiptStats(ctx)
		if err != nil || st.ProtectedReceipts != 0 {
			t.Fatalf("expected 0 unresolved before ns1 command: %+v err=%v", st, err)
		}

		// First command in ns1 MUST succeed without CAPACITY_EXCEEDED.
		sNew, he, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession,
			hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, Goal: "ns1-first"},
			&hostapi.IPCCommandMeta{CommandNamespace: ns1, CommandID: "ns1-cmd-0"})
		if he != nil || sNew.SessionID == "" {
			t.Fatalf("first command in rotated ns1 failed: %v", he)
		}

		// Both historical settled receipts in ns0 MUST still be preserved and readable via command.receipt,
		// and a brand-new commandId in retired ns0 MUST still fail closed (RECONCILIATION_REQUIRED).
		for i := 0; i < 2; i++ {
			rcpt, he, _ := callDaemonRPC[hostapi.CommandReceipt](t, cli, tok, hostapi.MethodCommandReceipt,
				hostapi.ReceiptRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, CommandNamespace: ns0, CommandID: fmt.Sprintf("hist-%d", i)}, nil)
			if he != nil || rcpt.SessionID != histSessions[i].SessionID || rcpt.Phase != hostapi.PhaseSettled {
				t.Fatalf("historical receipt hist-%d lost or altered: rcpt=%+v err=%v", i, rcpt, he)
			}
		}
		_, he, _ = callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession,
			hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, Goal: "retired-new"},
			&hostapi.IPCCommandMeta{CommandNamespace: ns0, CommandID: "brand-new-in-ns0"})
		if he == nil || he.Code != hostapi.CodeReconciliationRequired {
			t.Fatalf("new command in retired ns0: got %v, want RECONCILIATION_REQUIRED", he)
		}

		// Now seed a genuine active in-flight reservation in ns1 (reaching 2/2 MaxActiveReceiptsPerNamespace):
		// a third command in ns1 MUST still be rejected with CAPACITY_EXCEEDED.
		curSeq, err := eng.HostReceiptContinuitySeq(ctx, ns1)
		if err != nil {
			t.Fatal(err)
		}
		_, created, newSeq, err := eng.ReserveHostReceiptWithContinuity(ctx, session.HostCommandReceipt{
			Namespace:    ns1,
			CommandID:    "ns1-inflight-1",
			PrincipalID:  client.ClientID,
			WorkspaceID:  wsID,
			Method:       hostapi.MethodCreateSession,
			IntentDigest: "sha256:ns1-inflight-1",
		}, curSeq+1)
		if err != nil || !created {
			t.Fatalf("seed real active reservation: created=%v err=%v", created, err)
		}
		if _, err := d.GlobalReceipts().BeginReserve(ctx, continuityInfoForTest(eng, ns1, client.ClientID, wsID, curSeq)); err != nil {
			t.Fatal(err)
		}
		if err := d.GlobalReceipts().ConfirmReserve(ctx, continuityInfoForTest(eng, ns1, client.ClientID, wsID, newSeq), newSeq); err != nil {
			t.Fatal(err)
		}

		_, he, _ = callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession,
			hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, Goal: "must-block"},
			&hostapi.IPCCommandMeta{CommandNamespace: ns1, CommandID: "ns1-overflow-2"})
		// P2INC-OPUS-F02 (deliberate semantic change, previously CAPACITY_EXCEEDED): a saturated namespace
		// whose principal still has unresolved budget is rotated by the authority and the command is
		// answered RECONCILIATION_REQUIRED naming the fresh namespace (no row written, no side effect).
		if he == nil || he.Code != hostapi.CodeReconciliationRequired {
			t.Fatalf("saturated ns1 with unresolved budget left: got %v, want RECONCILIATION_REQUIRED", he)
		}
		var det struct {
			CommandNamespace string `json:"commandNamespace"`
		}
		_ = json.Unmarshal(he.Details, &det)
		ns2 := det.CommandNamespace
		if ns2 == "" || ns2 == ns1 {
			t.Fatalf("rotation named %q (ns1 %s)", ns2, ns1)
		}
		// The REAL in-flight bound is not bypassed by the rotation: ns1-inflight-1 still counts, so one
		// more in-flight reservation fills MaxUnresolvedPerPrincipal=2 and the next command is refused
		// with CAPACITY_EXCEEDED (class unresolved) in the fresh namespace.
		if err := eng.SyncHostNamespace(ctx, ns2, client.ClientID, wsID, session.HostNamespaceActive); err != nil {
			t.Fatal(err)
		}
		curSeq2, err := eng.HostReceiptContinuitySeq(ctx, ns2)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.GlobalReceipts().BeginReserve(ctx, continuityInfoForTest(eng, ns2, client.ClientID, wsID, curSeq2)); err != nil {
			t.Fatal(err)
		}
		_, created, newSeq2, err := eng.ReserveHostReceiptWithContinuity(ctx, session.HostCommandReceipt{
			Namespace: ns2, CommandID: "ns2-inflight-1", PrincipalID: client.ClientID, WorkspaceID: wsID,
			Method: hostapi.MethodCreateSession, IntentDigest: "sha256:ns2-inflight-1",
		}, curSeq2+1)
		if err != nil || !created {
			t.Fatalf("seed ns2 in-flight: created=%v err=%v", created, err)
		}
		if err := d.GlobalReceipts().ConfirmReserve(ctx, continuityInfoForTest(eng, ns2, client.ClientID, wsID, newSeq2), newSeq2); err != nil {
			t.Fatal(err)
		}
		_, he, _ = callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession,
			hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, Goal: "must-block"},
			&hostapi.IPCCommandMeta{CommandNamespace: ns2, CommandID: "ns2-overflow"})
		if he == nil || he.Code != hostapi.CodeCapacityExceeded {
			t.Fatalf("real in-flight capacity limit failed: got %v, want CAPACITY_EXCEEDED", he)
		}
	})

	t.Run("CrossPrincipalRetiredMirrorsReclaimedWhileUnresolvedRowsStayProtected", func(t *testing.T) {
		ctx := context.Background()
		d, _, ws, cli := p2DaemonEnv(t, nil)
		clientA, tokA, err := d.Clients().Register(RegisterOptions{
			PrincipalName:   "inc02-a",
			Grants:          allIPCGrants(),
			WorkspaceScopes: []string{"*"},
		})
		if err != nil {
			t.Fatal(err)
		}
		clientB, tokB, err := d.Clients().Register(RegisterOptions{
			PrincipalName:   "inc02-b",
			Grants:          allIPCGrants(),
			WorkspaceScopes: []string{"*"},
		})
		if err != nil {
			t.Fatal(err)
		}
		hsA, he, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tokA, hostapi.MethodHandshake,
			hostapi.HandshakeRequest{HostAPI: "1.3", ClientName: "inc02-a"}, nil)
		if he != nil {
			t.Fatal(he)
		}
		hsB, he, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tokB, hostapi.MethodHandshake,
			hostapi.HandshakeRequest{HostAPI: "1.3", ClientName: "inc02-b"}, nil)
		if he != nil {
			t.Fatal(he)
		}
		openV, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tokA, hostapi.MethodWorkspaceOpen,
			hostapi.WorkspaceOpenRequest{Path: ws},
			&hostapi.IPCCommandMeta{CommandNamespace: hsA.CommandNamespace, CommandID: "open-a"})
		if he != nil {
			t.Fatal(he)
		}
		wsID := openV.Workspace.WorkspaceID
		eng := d.Workspaces().Engines()[wsID]
		eng.SetHostReceiptRetentionPolicy(session.HostReceiptRetentionPolicy{
			MaxActiveReceiptsPerNamespace: 16,
			MaxRetiredReceipts:            1,
			MaxRetiredNamespaces:          2,
			MaxUnresolvedPerPrincipal:     3,
			MaxUnresolvedTotal:            3,
			MaxTotalReceipts:              3,
		})

		// Client B creates 3 clean settled receipts across 3 rotated namespaces, filling MaxTotalReceipts=3.
		nsB := hsB.CommandNamespace
		var lastBNS string
		var lastBSess hostapi.SessionView
		for i := 0; i < 3; i++ {
			v, he, _ := callDaemonRPC[hostapi.SessionView](t, cli, tokB, hostapi.MethodCreateSession,
				hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, Goal: fmt.Sprintf("b-%d", i)},
				&hostapi.IPCCommandMeta{CommandNamespace: nsB, CommandID: fmt.Sprintf("b-%d", i)})
			if he != nil || v.SessionID == "" {
				t.Fatalf("clientB create %d: %v", i, he)
			}
			lastBNS = nsB
			lastBSess = v
			next, rotated, err := d.GlobalReceipts().RetireAndRotateIfActive(ctx, clientB.ClientID, nsB)
			if err != nil || !rotated {
				t.Fatalf("rotate B %d: rotated=%v err=%v", i, rotated, err)
			}
			nsB = next
		}

		// Client A's first command MUST succeed by reconciling Client B's verified-retired stale mirrors,
		// while Client B's newest retired receipt (within MaxRetiredReceipts=1) remains intact!
		sA, he, _ := callDaemonRPC[hostapi.SessionView](t, cli, tokA, hostapi.MethodCreateSession,
			hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, Goal: "a-first"},
			&hostapi.IPCCommandMeta{CommandNamespace: hsA.CommandNamespace, CommandID: "a-0"})
		if he != nil || sA.SessionID == "" {
			t.Fatalf("clientA blocked by clientB externally retired settled receipts: %v", he)
		}
		gotB, he, _ := callDaemonRPC[hostapi.CommandReceipt](t, cli, tokB, hostapi.MethodCommandReceipt,
			hostapi.ReceiptRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, CommandNamespace: lastBNS, CommandID: "b-2"}, nil)
		if he != nil || gotB.SessionID != lastBSess.SessionID {
			t.Fatalf("retained clientB retired receipt lost: got=%+v err=%v", gotB, he)
		}

		// Now test unresolved protection across rotated namespaces: keep MaxUnresolvedPerPrincipal=3
		// and MaxUnresolvedTotal=3 while allowing room for the 2 existing clean receipts + 3 unresolved.
		eng.SetHostReceiptRetentionPolicy(session.HostReceiptRetentionPolicy{
			MaxActiveReceiptsPerNamespace: 16,
			MaxRetiredReceipts:            1,
			MaxRetiredNamespaces:          2,
			MaxUnresolvedPerPrincipal:     3,
			MaxUnresolvedTotal:            3,
			MaxTotalReceipts:              5,
		})
		// Fill all 3 unresolved slots with outcome_unknown rows across rotated namespaces for clientA:
		// rotation + reconciliation MUST NOT evict unresolved rows and MUST still return CAPACITY_EXCEEDED!
		nsA := hsA.CommandNamespace
		for i := 0; i < 3; i++ {
			if i > 0 {
				next, rotated, err := d.GlobalReceipts().RetireAndRotateIfActive(ctx, clientA.ClientID, nsA)
				if err != nil || !rotated {
					t.Fatalf("rotate A %d: %v", i, err)
				}
				nsA = next
				if err := eng.SyncHostNamespace(ctx, nsA, clientA.ClientID, wsID, session.HostNamespaceActive); err != nil {
					t.Fatal(err)
				}
			}
			rec := session.HostCommandReceipt{
				Namespace:    nsA,
				CommandID:    fmt.Sprintf("a-unk-%d", i),
				PrincipalID:  clientA.ClientID,
				WorkspaceID:  wsID,
				Method:       hostapi.MethodCreateSession,
				IntentDigest: fmt.Sprintf("sha256:a-unk-%d", i),
				Phase:        session.HostReceiptSettled,
				Outcome:      "outcome_unknown",
				Disposition:  session.HostDispositionOutcomeUnknown,
			}
			if _, created, err := eng.ReserveHostReceipt(ctx, rec); err != nil || !created {
				t.Fatalf("seed unresolved %d: created=%v err=%v", i, created, err)
			}
			if err := eng.CommitHostReceipt(ctx, rec); err != nil {
				t.Fatal(err)
			}
		}
		nsAFinal, rotated, err := d.GlobalReceipts().RetireAndRotateIfActive(ctx, clientA.ClientID, nsA)
		if err != nil || !rotated {
			t.Fatal(err)
		}
		_, he, _ = callDaemonRPC[hostapi.SessionView](t, cli, tokA, hostapi.MethodCreateSession,
			hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, Goal: "must-stay-blocked"},
			&hostapi.IPCCommandMeta{CommandNamespace: nsAFinal, CommandID: "a-bypass"})
		if he == nil || he.Code != hostapi.CodeCapacityExceeded {
			t.Fatalf("unresolved cap bypassed after rotation/reconcile: got %v, want CAPACITY_EXCEEDED", he)
		}
		stAfter, err := eng.HostReceiptStats(ctx)
		if err != nil || stAfter.ProtectedReceipts != 3 {
			t.Fatalf("unresolved rows evicted during reconciliation: stats=%+v err=%v", stAfter, err)
		}
	})
}
