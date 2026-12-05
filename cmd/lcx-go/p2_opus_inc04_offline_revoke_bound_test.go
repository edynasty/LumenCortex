//go:build darwin || linux

package main

// SOL-P2-INC-04 regression (implemented in the Opus consolidated round): ordinary offline
// `lcx-go daemon client revoke` keeps the empty retired namespace bound through hundreds of
// register/revoke cycles across many principals, never deletes a receipt row (protected or clean,
// any principal), and never retires another principal's active namespace.

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/daemon"
	"github.com/edynasty/LumenCortex/internal/session"
)

func TestP2OpusInc04OfflineRevokeChurnStaysBoundedAndKeepsReceipts(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	state := filepath.Join(base, "state")
	clients, err := daemon.OpenClientStore(state, nil)
	if err != nil {
		t.Fatal(err)
	}
	g, err := daemon.OpenGlobalReceiptStore(ctx, state) // the live daemon's store
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	register := func(id string) session.HostCommandNamespace {
		t.Helper()
		if _, _, err := clients.Register(daemon.RegisterOptions{ClientID: id, PrincipalName: id, WorkspaceScopes: []string{"*"}}); err != nil {
			t.Fatal(err)
		}
		ns, err := g.EnsureActiveNamespace(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return ns
	}
	revoke := func(id string) {
		t.Helper()
		if err := runDaemonClient([]string{"revoke", "--profile", "inc04", "--runtime-dir", filepath.Join(base, "run"), "--state-dir", state, id}); err != nil {
			t.Fatal(err)
		}
	}
	put := func(ns session.HostCommandNamespace, id, phase, outcome, disposition string) {
		t.Helper()
		rec := session.HostCommandReceipt{Namespace: ns.Namespace, CommandID: id, PrincipalID: ns.PrincipalID, WorkspaceID: daemon.GlobalControlWorkspace, Method: hostapi.MethodConfigPatch, IntentDigest: "sha256:" + id}
		if _, _, err := g.Reserve(ctx, rec); err != nil {
			t.Fatal(err)
		}
		if phase == session.HostReceiptReserved {
			return
		}
		rec.Phase, rec.Outcome, rec.Disposition = phase, outcome, disposition
		if phase == session.HostReceiptRejected {
			rec.ErrorJSON = `{"code":"INVALID_ARGUMENT","message":"x","retry":"never"}`
		}
		if phase == session.HostReceiptSettled {
			rec.ResultJSON = `{"ok":true}`
		}
		if disposition == session.HostDispositionCleanupPending {
			// Seed an unresolved legacy receipt in this test-owned database. This test
			// exercises offline revocation, not the live Engine cleanup-intent writer.
			db, err := sql.Open("sqlite3", filepath.Join(state, "global_receipts.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err := db.ExecContext(ctx, `UPDATE host_command_receipts SET phase = ?, outcome = ?, disposition = ?, result_json = ? WHERE namespace = ? AND command_id = ?`, phase, outcome, disposition, rec.ResultJSON, ns.Namespace, id); err != nil {
				t.Fatal(err)
			}
			return
		}
		if err := g.Commit(ctx, rec); err != nil {
			t.Fatal(err)
		}
	}

	// A live principal that keeps its active namespace (with an in-flight row) through the churn.
	keep := register("inc04-keep")
	put(keep, "keep-reserved", session.HostReceiptReserved, "", "")
	put(keep, "keep-settled", session.HostReceiptSettled, "succeeded", "")
	// A revoked principal whose retired namespace holds protected and clean receipts.
	prot := register("inc04-protected")
	put(prot, "p-reserved", session.HostReceiptReserved, "", "")
	put(prot, "p-admitted", session.HostReceiptAdmitted, "", "")
	put(prot, "p-unknown", session.HostReceiptSettled, "", session.HostDispositionOutcomeUnknown)
	put(prot, "p-cleanup", session.HostReceiptSettled, "succeeded", session.HostDispositionCleanupPending)
	put(prot, "p-clean", session.HostReceiptSettled, "succeeded", "")
	put(prot, "p-rejected", session.HostReceiptRejected, "", "")
	revoke("inc04-protected")
	want := map[string][2]string{
		"p-reserved": {session.HostReceiptReserved, ""}, "p-admitted": {session.HostReceiptAdmitted, ""},
		"p-unknown": {session.HostReceiptSettled, session.HostDispositionOutcomeUnknown}, "p-cleanup": {session.HostReceiptSettled, session.HostDispositionCleanupPending},
		"p-clean": {session.HostReceiptSettled, ""}, "p-rejected": {session.HostReceiptRejected, ""},
	}

	const cycles = 320
	limit := session.DefaultHostMaxRetiredNamespaces
	for i := range cycles {
		id := fmt.Sprintf("inc04-churn-%03d", i)
		register(id)
		if i%9 == 0 { // some principals own several retired namespaces before revocation
			if _, err := g.RotateNamespace(ctx, id); err != nil {
				t.Fatal(err)
			}
		}
		revoke(id)
		stats, err := g.Stats(ctx)
		if err != nil {
			t.Fatal(err)
		}
		// One retired namespace (inc04-protected) owns receipts and is not part of the empty bound.
		if stats.RetiredNamespaces > limit+1 {
			t.Fatalf("cycle %d: retired namespaces %d exceed bound %d (+1 protected)", i, stats.RetiredNamespaces, limit)
		}
		if stats.ActiveNamespaces != 1 {
			t.Fatalf("cycle %d: active namespaces = %d, want only inc04-keep", i, stats.ActiveNamespaces)
		}
	}
	stats, err := g.Stats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stats.TotalReceipts != 8 {
		t.Fatalf("revocation churn changed receipt rows: %+v", stats)
	}
	for id, w := range want {
		r, err := g.Get(ctx, prot.Namespace, id, prot.PrincipalID)
		if err != nil || r.Phase != w[0] || r.Disposition != w[1] {
			t.Fatalf("protected %s after churn = %+v err=%v want %v", id, r, err, w)
		}
	}
	if st, active, err := g.LookupNamespace(ctx, keep.Namespace, keep.PrincipalID); err != nil || st != session.HostNamespaceActive || active != keep.Namespace {
		t.Fatalf("other principal's active namespace disturbed: %q %q %v", st, active, err)
	}
	if r, err := g.Get(ctx, keep.Namespace, "keep-reserved", keep.PrincipalID); err != nil || r.Phase != session.HostReceiptReserved || r.Disposition != "" {
		t.Fatalf("other principal's in-flight row rewritten: %+v %v", r, err)
	}
	// Restart (the daemon's exclusive startup path) keeps the bound and the revocations.
	_ = g.Close()
	g2, err := daemon.OpenGlobalReceiptStore(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer g2.Close()
	if n, err := g2.RetireActiveForRevokedOrUnknownPrincipals(ctx, clients.ActiveClientIDs()); err != nil || n != 0 {
		t.Fatalf("startup found un-retired revoked principals: n=%d err=%v", n, err)
	}
	s2, err := g2.Stats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if s2.RetiredNamespaces > limit+1 || s2.ActiveNamespaces != 1 {
		t.Fatalf("after restart: %+v", s2)
	}
	if r, err := g2.Get(ctx, prot.Namespace, "p-unknown", prot.PrincipalID); err != nil || r.Disposition != session.HostDispositionOutcomeUnknown {
		t.Fatalf("outcome_unknown lost across restart: %+v %v", r, err)
	}
}

// TestReviewOfflineRevokeKeepsEmptyNamespaceBound preserves Sol's exact SOL-P2-INC-04 reproducer
// (TestSolRevalidationOfflineRevokeKeepsEmptyNamespaceBound, unchanged body): 65 offline revokes of
// receipt-free principals must leave at most DefaultHostMaxRetiredNamespaces retired namespaces.
func TestReviewOfflineRevokeKeepsEmptyNamespaceBound(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	state := filepath.Join(base, "state")
	c, err := daemon.OpenClientStore(state, nil)
	if err != nil {
		t.Fatal(err)
	}
	g, err := daemon.OpenGlobalReceiptStore(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	const retiredLimit = session.DefaultHostMaxRetiredNamespaces
	for i := 0; i < retiredLimit+1; i++ {
		id := fmt.Sprintf("sol-retired-%03d", i)
		if _, _, err := c.Register(daemon.RegisterOptions{ClientID: id, PrincipalName: id, WorkspaceScopes: []string{"*"}}); err != nil {
			t.Fatal(err)
		}
		if _, err := g.EnsureActiveNamespace(ctx, id); err != nil {
			t.Fatal(err)
		}
		// These are ordinary control-store administrative operations, run on a disposable test DB.
		if err := runDaemonClient([]string{"revoke", "--profile", "sol-reval", "--runtime-dir", filepath.Join(base, "run"), "--state-dir", state, id}); err != nil {
			t.Fatal(err)
		}
	}
	stats, err := g.Stats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stats.ActiveNamespaces != 0 || stats.TotalReceipts != 0 || stats.RetiredNamespaces > retiredLimit {
		t.Fatalf("offline revoke exceeded the configured empty retired namespace bound: %+v limit=%d", stats, retiredLimit)
	}
}
