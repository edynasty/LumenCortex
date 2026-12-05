package session

// P2INC-OPUS-F02/F03/F05 store-level regression: admission refusals are classified (namespace
// saturated / unresolved bound / store-wide bound), the store-wide bound reclaims clean history by
// a bounded, fair victim rotation instead of deadlocking, and outcome-unknown receipts have an
// acknowledgement primitive that works in active and retired namespaces without fabricating an
// outcome or releasing cleanup obligations.

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func p2oRec(ns HostCommandNamespace, id string) HostCommandReceipt {
	return HostCommandReceipt{Namespace: ns.Namespace, CommandID: id, PrincipalID: ns.PrincipalID, WorkspaceID: ns.WorkspaceID, Method: "session.create", IntentDigest: "sha256:" + id}
}

func p2oSettle(t *testing.T, s *Store, ns HostCommandNamespace, id, outcome, disp string) {
	t.Helper()
	rec := p2oRec(ns, id)
	if _, created, err := s.ReserveHostReceipt(context.Background(), rec); err != nil || !created {
		t.Fatalf("reserve %s: created=%v err=%v", id, created, err)
	}
	rec.Phase, rec.Outcome, rec.Disposition = HostReceiptSettled, outcome, disp
	if err := s.CommitHostReceipt(context.Background(), rec); err != nil {
		t.Fatalf("commit %s: %v", id, err)
	}
}

func TestP2OpusAdmissionRefusalsAreClassified(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.SetHostReceiptRetentionPolicy(HostReceiptRetentionPolicy{MaxActiveReceiptsPerNamespace: 3, MaxRetiredReceipts: 4, MaxRetiredNamespaces: 4, MaxUnresolvedPerPrincipal: 2, MaxUnresolvedTotal: 3, MaxTotalReceipts: 64})
	// Namespace saturation with clean rows: classified saturated (rotation is the remedy). A daemon-issued
	// (gns_) mirror is used because terminal-commit maintenance already rotates workspace-local ns_
	// namespaces in place.
	if err := s.SyncHostNamespace(ctx, "gns_sat", "pa", "ws", HostNamespaceActive); err != nil {
		t.Fatal(err)
	}
	a := HostCommandNamespace{Namespace: "gns_sat", PrincipalID: "pa", WorkspaceID: "ws"}
	for i := 0; i < 3; i++ {
		p2oSettle(t, s, a, fmt.Sprintf("a-%d", i), "succeeded", "")
	}
	_, _, err = s.ReserveHostReceipt(ctx, p2oRec(a, "a-next"))
	if !errors.Is(err, ErrHostNamespaceSaturated) || !errors.Is(err, ErrHostReceiptCapacityExceeded) {
		t.Fatalf("saturated namespace: %v, want ErrHostNamespaceSaturated (capacity)", err)
	}
	// Unresolved per principal: classified unresolved, never saturated (rotation cannot help).
	b, _ := s.EnsureActiveHostNamespace(ctx, "pb", "ws")
	for i := 0; i < 2; i++ {
		if _, created, err := s.ReserveHostReceipt(ctx, p2oRec(b, fmt.Sprintf("b-%d", i))); err != nil || !created {
			t.Fatal(err)
		}
	}
	_, _, err = s.ReserveHostReceipt(ctx, p2oRec(b, "b-next"))
	if !errors.Is(err, ErrHostUnresolvedCapacityExceeded) || errors.Is(err, ErrHostNamespaceSaturated) {
		t.Fatalf("unresolved bound: %v, want ErrHostUnresolvedCapacityExceeded", err)
	}
}

// Original Opus F-D shape at store level (workspace-local ns_ namespaces, local authority):
// MaxActive=4, MaxRetired=1, MaxTotal=9, three principals x 3 clean rows. A fourth principal and every
// existing principal must still be admitted; unresolved rows are never touched; storage stays bounded.
func TestP2OpusStoreWideBoundReclaimsCleanHistory(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	pol := HostReceiptRetentionPolicy{MaxActiveReceiptsPerNamespace: 4, MaxRetiredReceipts: 1, MaxRetiredNamespaces: 1, MaxUnresolvedPerPrincipal: 4, MaxUnresolvedTotal: 4, MaxTotalReceipts: 9}
	s.SetHostReceiptRetentionPolicy(pol)
	nss := map[string]HostCommandNamespace{}
	for _, p := range []string{"p1", "p2", "p3"} {
		ns, _ := s.EnsureActiveHostNamespace(ctx, p, "ws")
		nss[p] = ns
		for i := 0; i < 3; i++ {
			p2oSettle(t, s, ns, fmt.Sprintf("%s-%d", p, i), "succeeded", "")
		}
	}
	// One genuinely unresolved row survives every reclaim.
	keep, _ := s.EnsureActiveHostNamespace(ctx, "p4", "ws")
	stats, _ := s.HostReceiptStats(ctx)
	if stats.TotalReceipts != 9 {
		t.Fatalf("setup total=%d", stats.TotalReceipts)
	}
	admit := func(p, id string, settle bool) error {
		ns, err := s.EnsureActiveHostNamespace(ctx, p, "ws")
		if err != nil {
			return err
		}
		rec := p2oRec(ns, id)
		_, created, err := s.ReserveHostReceipt(ctx, rec)
		if err == nil && !created {
			return errors.New("not created")
		}
		if err != nil || !settle {
			return err
		}
		rec.Phase, rec.Outcome = HostReceiptSettled, "succeeded"
		return s.CommitHostReceipt(ctx, rec)
	}
	if err := admit("p4", "p4-unresolved", false); err != nil {
		t.Fatalf("new principal refused at store-wide bound: %v", err)
	}
	for _, p := range []string{"p1", "p2", "p3"} {
		if err := admit(p, p+"-next", true); err != nil {
			t.Fatalf("%s refused at store-wide bound: %v", p, err)
		}
	}
	stats, _ = s.HostReceiptStats(ctx)
	if stats.TotalReceipts > pol.MaxTotalReceipts {
		t.Fatalf("total %d exceeds bound %d", stats.TotalReceipts, pol.MaxTotalReceipts)
	}
	if got, err := s.GetHostReceipt(ctx, keep.Namespace, "p4-unresolved", "p4", "ws"); err != nil || got.Phase != HostReceiptReserved {
		t.Fatalf("unresolved row lost: %+v %v", got, err)
	}
	// A victim's old command id is never reported as unknown-to-server (NOT_FOUND would let a client
	// believe it never ran): it is either replayable or fenced (namespace retired/pruned).
	for p, ns := range nss {
		_, err := s.GetHostReceipt(ctx, ns.Namespace, p+"-0", p, "ws")
		if errors.Is(err, ErrHostReceiptNotFound) {
			t.Fatalf("%s: reclaimed command reported NOT_FOUND instead of fenced", p)
		}
		if _, created, rerr := s.ReserveHostReceipt(ctx, p2oRec(ns, p+"-0")); created {
			t.Fatalf("%s: reclaimed command re-admitted (err=%v)", p, rerr)
		}
	}
	// Restart keeps the bound and admission.
	if _, err := s.MaintainHostReceipts(ctx); err != nil {
		t.Fatal(err)
	}
	if err := admit("p1", "p1-after-maintain", true); err != nil {
		t.Fatalf("after maintain: %v", err)
	}
}

// When only unreclaimable (unresolved) rows fill the store, refusal is explicit and classified.
func TestP2OpusStoreWideBoundRefusesWhenOnlyUnresolvedRemain(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.SetHostReceiptRetentionPolicy(HostReceiptRetentionPolicy{MaxActiveReceiptsPerNamespace: 8, MaxRetiredReceipts: 1, MaxRetiredNamespaces: 1, MaxUnresolvedPerPrincipal: 8, MaxUnresolvedTotal: 8, MaxTotalReceipts: 3})
	ns, _ := s.EnsureActiveHostNamespace(ctx, "pu", "ws")
	for i := 0; i < 3; i++ {
		if _, created, err := s.ReserveHostReceipt(ctx, p2oRec(ns, fmt.Sprintf("u-%d", i))); err != nil || !created {
			t.Fatal(err)
		}
	}
	_, _, err = s.ReserveHostReceipt(ctx, p2oRec(ns, "u-next"))
	if !errors.Is(err, ErrHostStoreCapacityExceeded) {
		t.Fatalf("store full of unresolved rows: %v, want ErrHostStoreCapacityExceeded", err)
	}
	stats, _ := s.HostReceiptStats(ctx)
	if stats.ProtectedReceipts != 3 {
		t.Fatalf("unresolved rows touched: %+v", stats)
	}
}

// Daemon-issued (gns_) namespaces mirrored in a workspace store are not this store's to rotate: the
// store refuses with the store-wide error so the daemon authority can coordinate.
func TestP2OpusStoreWideBoundDoesNotRotateDaemonNamespacesLocally(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.SetHostReceiptRetentionPolicy(HostReceiptRetentionPolicy{MaxActiveReceiptsPerNamespace: 8, MaxRetiredReceipts: 0, MaxRetiredNamespaces: 1, MaxUnresolvedPerPrincipal: 8, MaxUnresolvedTotal: 8, MaxTotalReceipts: 3})
	if err := s.SyncHostNamespace(ctx, "gns_victim", "pg", "ws", HostNamespaceActive); err != nil {
		t.Fatal(err)
	}
	g := HostCommandNamespace{Namespace: "gns_victim", PrincipalID: "pg", WorkspaceID: "ws"}
	for i := 0; i < 3; i++ {
		p2oSettle(t, s, g, fmt.Sprintf("g-%d", i), "succeeded", "")
	}
	_, _, err = s.ReserveHostReceipt(ctx, p2oRec(g, "g-next"))
	if !errors.Is(err, ErrHostStoreCapacityExceeded) && !errors.Is(err, ErrHostNamespaceSaturated) {
		t.Fatalf("gns_ store-wide refusal: %v", err)
	}
	if cands, err := s.HostReclaimCandidates(ctx); err != nil || len(cands) != 1 || cands[0].Namespace != "gns_victim" {
		t.Fatalf("reclaim candidates = %+v err=%v", cands, err)
	}
	if st, _ := s.HostReceiptStats(ctx); st.ActiveNamespaces != 1 {
		t.Fatalf("store rotated a daemon namespace locally: %+v", st)
	}
}

// Long cyclic load across many principals: storage never exceeds the bound and nobody deadlocks.
func TestP2OpusStoreWideBoundLongLoopStaysBounded(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	pol := HostReceiptRetentionPolicy{MaxActiveReceiptsPerNamespace: 5, MaxRetiredReceipts: 3, MaxRetiredNamespaces: 3, MaxUnresolvedPerPrincipal: 3, MaxUnresolvedTotal: 6, MaxTotalReceipts: 20}
	s.SetHostReceiptRetentionPolicy(pol)
	rotatedByReclaim := 0
	admitted := 0
	for i := 0; i < 600; i++ {
		p := fmt.Sprintf("lp%d", i%7)
		ns, err := s.EnsureActiveHostNamespace(ctx, p, "ws")
		if err != nil {
			t.Fatal(err)
		}
		rec := p2oRec(ns, fmt.Sprintf("c-%d", i))
		_, created, err := s.ReserveHostReceipt(ctx, rec)
		if errors.Is(err, ErrHostNamespaceSaturated) {
			if _, err := s.RotateHostNamespace(ctx, p, "ws"); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if errors.Is(err, ErrHostNamespaceRotatedByReclaim) {
			rotatedByReclaim++
			continue // the requester's own namespace was the fairest victim; resend in the fresh one
		}
		if err != nil || !created {
			t.Fatalf("iteration %d: created=%v err=%v", i, created, err)
		}
		rec.Phase, rec.Outcome = HostReceiptSettled, "succeeded"
		if err := s.CommitHostReceipt(ctx, rec); err != nil {
			t.Fatal(err)
		}
		st, _ := s.HostReceiptStats(ctx)
		if st.TotalReceipts > pol.MaxTotalReceipts {
			t.Fatalf("iteration %d: total %d > %d", i, st.TotalReceipts, pol.MaxTotalReceipts)
		}
		admitted++
	}
	if admitted < 500 {
		t.Fatalf("only %d of 600 commands admitted (rotatedByReclaim=%d): reclaim is not making progress", admitted, rotatedByReclaim)
	}
	t.Logf("admitted=%d rotatedByReclaim=%d", admitted, rotatedByReclaim)
}

// Reclaim deletes only clean rows: a settled outcome-unknown receipt in a retired namespace is the
// OLDEST row and must still survive store-wide reclaim (it is unresolved truth, not history).
func TestP2OpusReclaimNeverDeletesOutcomeUnknownRows(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.SetHostReceiptRetentionPolicy(HostReceiptRetentionPolicy{MaxActiveReceiptsPerNamespace: 8, MaxRetiredReceipts: 0, MaxRetiredNamespaces: 4, MaxUnresolvedPerPrincipal: 8, MaxUnresolvedTotal: 8, MaxTotalReceipts: 4})
	x, _ := s.EnsureActiveHostNamespace(ctx, "px", "ws")
	p2oSettle(t, s, x, "x-unknown", "", HostDispositionOutcomeUnknown)
	p2oSettle(t, s, x, "x-clean-1", "succeeded", "")
	p2oSettle(t, s, x, "x-clean-2", "succeeded", "")
	if _, err := s.RotateHostNamespace(ctx, "px", "ws"); err != nil {
		t.Fatal(err)
	}
	y, _ := s.EnsureActiveHostNamespace(ctx, "py", "ws")
	p2oSettle(t, s, y, "y-1", "succeeded", "")
	for i := 0; i < 3; i++ {
		ns, _ := s.EnsureActiveHostNamespace(ctx, "py", "ws")
		rec := p2oRec(ns, fmt.Sprintf("y-next-%d", i))
		_, created, err := s.ReserveHostReceipt(ctx, rec)
		if errors.Is(err, ErrHostNamespaceRotatedByReclaim) {
			continue
		}
		if err != nil || !created {
			t.Fatalf("y-next-%d: %v", i, err)
		}
		rec.Phase, rec.Outcome = HostReceiptSettled, "succeeded"
		if err := s.CommitHostReceipt(ctx, rec); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.GetHostReceipt(ctx, x.Namespace, "x-unknown", "px", "ws")
	if err != nil || got.Disposition != HostDispositionOutcomeUnknown {
		t.Fatalf("outcome-unknown row reclaimed: %+v %v", got, err)
	}
}

// F03 primitive: acknowledgement of settled/outcome_unknown in active AND retired namespaces.
func TestP2OpusAcknowledgeOutcomeUnknownSemantics(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.SetHostReceiptRetentionPolicy(HostReceiptRetentionPolicy{MaxActiveReceiptsPerNamespace: 16, MaxRetiredReceipts: 8, MaxRetiredNamespaces: 8, MaxUnresolvedPerPrincipal: 3, MaxUnresolvedTotal: 8, MaxTotalReceipts: 64})
	ns, _ := s.EnsureActiveHostNamespace(ctx, "pk", "ws")
	p2oSettle(t, s, ns, "unk-null", "", HostDispositionOutcomeUnknown)        // crash-reconciled shape
	p2oSettle(t, s, ns, "unk-ok", "succeeded", HostDispositionOutcomeUnknown) // effect committed, reply lost
	p2oSettle(t, s, ns, "unk-unk", "outcome_unknown", HostDispositionOutcomeUnknown)
	if _, _, err := s.ReserveHostReceipt(ctx, p2oRec(ns, "blocked")); !errors.Is(err, ErrHostUnresolvedCapacityExceeded) {
		t.Fatalf("precondition: %v", err)
	}
	// Active namespace acknowledgement, outcome never fabricated, existing truth preserved.
	for id, wantOutcome := range map[string]string{"unk-null": "outcome_unknown", "unk-ok": "succeeded", "unk-unk": "outcome_unknown"} {
		res, err := s.AcknowledgeHostReceiptOutcomeUnknown(ctx, ns.Namespace, id, "pk", "ws")
		if err != nil || !res.Acknowledged {
			t.Fatalf("ack %s: %+v %v", id, res, err)
		}
		got, _ := s.GetHostReceipt(ctx, ns.Namespace, id, "pk", "ws")
		if original, ok := AcknowledgedOutcome(got); !ok || original != wantOutcome || got.Disposition != "" || got.Phase != HostReceiptTombstone || got.IntentDigest != "sha256:"+id {
			t.Fatalf("acked %s = %+v", id, got)
		}
		// Idempotent.
		res2, err := s.AcknowledgeHostReceiptOutcomeUnknown(ctx, ns.Namespace, id, "pk", "ws")
		if err != nil || res2.Acknowledged || !res2.AlreadyAcknowledged {
			t.Fatalf("re-ack %s: %+v %v", id, res2, err)
		}
		// Replay never re-admits the command.
		if _, created, _ := s.ReserveHostReceipt(ctx, p2oRec(ns, id)); created {
			t.Fatalf("acked %s re-admitted", id)
		}
	}
	if _, created, err := s.ReserveHostReceipt(ctx, p2oRec(ns, "after-ack")); err != nil || !created {
		t.Fatalf("admission not restored after ack: %v", err)
	}
	// Refusals: in-flight rows, cleanup obligations, another principal, another workspace.
	if _, err := s.AcknowledgeHostReceiptOutcomeUnknown(ctx, ns.Namespace, "after-ack", "pk", "ws"); !errors.Is(err, ErrHostReceiptNotAcknowledgeable) {
		t.Fatalf("ack of reserved row: %v", err)
	}
	p2oSettle(t, s, ns, "cleanup", "succeeded", HostDispositionCleanupPending)
	if _, err := s.AcknowledgeHostReceiptOutcomeUnknown(ctx, ns.Namespace, "cleanup", "pk", "ws"); !errors.Is(err, ErrHostReceiptCleanupPending) {
		t.Fatalf("ack of cleanup_pending: %v", err)
	}
	if got, _ := s.GetHostReceipt(ctx, ns.Namespace, "cleanup", "pk", "ws"); got.Disposition != HostDispositionCleanupPending {
		t.Fatalf("cleanup obligation released: %+v", got)
	}
	if _, err := s.AcknowledgeHostReceiptOutcomeUnknown(ctx, ns.Namespace, "unk-ok", "intruder", "ws"); !errors.Is(err, ErrHostReceiptForbidden) {
		t.Fatalf("cross-principal ack: %v", err)
	}
	if _, err := s.AcknowledgeHostReceiptOutcomeUnknown(ctx, ns.Namespace, "unk-ok", "pk", "other-ws"); !errors.Is(err, ErrHostNamespaceUnknown) {
		t.Fatalf("cross-workspace ack: %v", err)
	}
	// Retired namespace acknowledgement.
	p2oSettle(t, s, ns, "unk-retired", "", HostDispositionOutcomeUnknown)
	if _, err := s.RotateHostNamespace(ctx, "pk", "ws"); err != nil {
		t.Fatal(err)
	}
	if res, err := s.AcknowledgeHostReceiptOutcomeUnknown(ctx, ns.Namespace, "unk-retired", "pk", "ws"); err != nil || !res.Acknowledged {
		t.Fatalf("retired ack: %+v %v", res, err)
	}
	// A plain settled receipt (no disposition) is not an acknowledgement target.
	ns2, _ := s.EnsureActiveHostNamespace(ctx, "pk", "ws")
	p2oSettle(t, s, ns2, "clean", "succeeded", "")
	if _, err := s.AcknowledgeHostReceiptOutcomeUnknown(ctx, ns2.Namespace, "clean", "pk", "ws"); !errors.Is(err, ErrHostReceiptNotAcknowledgeable) {
		t.Fatalf("ack of clean settled: %v", err)
	}
}
