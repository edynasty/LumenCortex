//go:build darwin || linux

package daemon

// SOL-P2-INC-04 regressions (implemented in the Opus consolidated round, joint with F02/F03/F05):
// revocation keeps the empty retired namespace bound with a metadata-only reclaim, never touches
// receipts or other principals' active namespaces, and a reclaimed namespace can never execute an
// old command again.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
)

func p2oEmptyRetired(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM host_command_namespaces n WHERE n.status = 'retired'
		AND NOT EXISTS (SELECT 1 FROM host_command_receipts r WHERE r.namespace = n.namespace)`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// The revocation reclaim deletes namespace metadata only: even with a zero retired-receipt
// retention it never deletes another principal's retired receipts (what the full prune would do).
func TestP2OpusInc04RevokeReclaimIsMetadataOnly(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "state")
	g, err := OpenGlobalReceiptStore(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	other, err := g.EnsureActiveNamespace(ctx, "other")
	if err != nil {
		t.Fatal(err)
	}
	rec := session.HostCommandReceipt{Namespace: other.Namespace, CommandID: "old-clean", PrincipalID: "other", WorkspaceID: GlobalControlWorkspace, Method: hostapi.MethodConfigPatch, IntentDigest: "sha256:old"}
	if _, _, err := g.Reserve(ctx, rec); err != nil {
		t.Fatal(err)
	}
	rec.Phase, rec.Outcome, rec.ResultJSON = session.HostReceiptSettled, "succeeded", `{"ok":true}`
	if err := g.Commit(ctx, rec); err != nil {
		t.Fatal(err)
	}
	if _, err := g.RotateNamespace(ctx, "other"); err != nil { // other's history is now retired
		t.Fatal(err)
	}
	admin, err := OpenGlobalReceiptStoreForAdmin(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	admin.SetRetentionPolicy(session.HostReceiptRetentionPolicy{MaxRetiredReceipts: 0, MaxRetiredNamespaces: 2})
	db := p2oGlobalDB(t, dir)
	for i := range 6 {
		id := fmt.Sprintf("gone-%d", i)
		if _, err := g.EnsureActiveNamespace(ctx, id); err != nil {
			t.Fatal(err)
		}
		if err := admin.RetireActiveForPrincipal(ctx, id); err != nil {
			t.Fatal(err)
		}
		if n := p2oEmptyRetired(t, db); n > 2 {
			t.Fatalf("revoke %d: %d empty retired namespaces > 2", i, n)
		}
	}
	if r, err := g.Get(ctx, other.Namespace, "old-clean", "other"); err != nil || r.Phase != session.HostReceiptSettled || r.Outcome != "succeeded" {
		t.Fatalf("revocation deleted another principal's retired receipt: %+v %v", r, err)
	}
	if st, _, err := g.LookupNamespace(ctx, other.Namespace, "other"); err != nil || st != session.HostNamespaceRetired {
		t.Fatalf("receipt-owning retired namespace reclaimed: %q %v", st, err)
	}
}

// A failing reclaim aborts the whole revocation transaction (the target stays active, nothing is
// half-written); daemon startup then reconciles the revocation and the bound.
func TestP2OpusInc04RevokeReclaimFailureIsAtomicAndRecovers(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "state")
	g, err := OpenGlobalReceiptStore(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	limit := session.DefaultHostMaxRetiredNamespaces
	for i := range limit {
		id := fmt.Sprintf("seed-%02d", i)
		if _, err := g.EnsureActiveNamespace(ctx, id); err != nil {
			t.Fatal(err)
		}
		if err := g.RetireActiveForPrincipal(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	target, err := g.EnsureActiveNamespace(ctx, "target")
	if err != nil {
		t.Fatal(err)
	}
	db := p2oGlobalDB(t, dir)
	if _, err := db.Exec(`CREATE TRIGGER inc04_block_reclaim BEFORE DELETE ON host_command_namespaces
		BEGIN SELECT RAISE(ABORT, 'injected reclaim failure'); END`); err != nil {
		t.Fatal(err)
	}
	admin, err := OpenGlobalReceiptStoreForAdmin(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := admin.RetireActiveForPrincipal(ctx, "target"); err == nil {
		t.Fatal("revocation reported success although its reclaim failed")
	}
	_ = admin.Close()
	if st, _, err := g.LookupNamespace(ctx, target.Namespace, "target"); err != nil || st != session.HostNamespaceActive {
		t.Fatalf("failed revocation half-applied: %q %v", st, err)
	}
	if n := p2oEmptyRetired(t, db); n != limit {
		t.Fatalf("failed revocation changed retired rows: %d", n)
	}
	if _, err := db.Exec(`DROP TRIGGER inc04_block_reclaim`); err != nil {
		t.Fatal(err)
	}
	_ = g.Close()
	g2, err := OpenGlobalReceiptStore(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer g2.Close()
	if n, err := g2.RetireActiveForRevokedOrUnknownPrincipals(ctx, nil); err != nil || n != 1 {
		t.Fatalf("startup reconciliation: n=%d err=%v", n, err)
	}
	st, err := g2.Stats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.ActiveNamespaces != 0 || st.RetiredNamespaces > limit {
		t.Fatalf("after recovery: %+v", st)
	}
}

// A namespace whose history was pruned and whose row was then reclaimed by revocation churn can
// never run an old or a new command again; the principal recovers through a fresh handshake.
func TestP2OpusInc04ReclaimedNamespaceNeverReexecutes(t *testing.T) {
	ctx := context.Background()
	var e *p2oEnv
	e = p2oNewEnv(t, p2oRealEngine(&e))
	bID, tok := e.register(t, "inc04-b", nil)
	nsB := e.handshake(t, tok)
	wsID := e.mustOpen(t, tok, nsB, "b-open").Workspace.WorkspaceID
	sess, he := e.create(t, tok, wsID, nsB, "b-sess")
	if he != nil {
		t.Fatal(he)
	}
	scope := hostapi.Scope{WorkspaceID: wsID, SessionID: sess.SessionID}
	if _, he := e.startIntent(t, tok, scope, nsB, "b-intent"); he != nil {
		t.Fatal(he)
	}
	e.settle(t, tok, hostapi.Scope{WorkspaceID: wsID}, nsB, "b-intent")
	calls := e.qp.calls.Load()

	// Retire nsB with zero retired-receipt retention so its global history is pruned.
	e.d.globalReceipts.SetRetentionPolicy(session.HostReceiptRetentionPolicy{MaxRetiredReceipts: 0, MaxRetiredNamespaces: session.DefaultHostMaxRetiredNamespaces})
	if _, err := e.d.globalReceipts.RotateNamespace(ctx, bID); err != nil {
		t.Fatal(err)
	}
	admin, err := OpenGlobalReceiptStoreForAdmin(ctx, e.daemonState)
	if err != nil {
		t.Fatal(err)
	}
	for i := range session.DefaultHostMaxRetiredNamespaces + 6 {
		id := fmt.Sprintf("inc04-churn-%02d", i)
		if _, err := e.d.globalReceipts.EnsureActiveNamespace(ctx, id); err != nil {
			t.Fatal(err)
		}
		if err := admin.RetireActiveForPrincipal(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	_ = admin.Close()
	db := p2oGlobalDB(t, e.daemonState)
	var rows int
	if err := db.QueryRow(`SELECT COUNT(*) FROM host_command_namespaces WHERE namespace = ?`, nsB).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("precondition: nsB row still present (%d, %v)", rows, err)
	}

	if _, he := e.openWS(t, tok, nsB, "b-open"); he == nil {
		t.Fatal("replay of b-open in a reclaimed namespace succeeded")
	}
	if _, he := e.openWS(t, tok, nsB, "b-open-new"); he == nil {
		t.Fatal("new global command in a reclaimed namespace succeeded")
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM host_command_receipts WHERE namespace = ?`, nsB).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("a receipt was written into the reclaimed namespace (%d, %v)", rows, err)
	}
	_, heReplay := e.startIntent(t, tok, scope, nsB, "b-intent")
	if _, he := e.startIntent(t, tok, scope, nsB, "b-intent-new"); he == nil {
		t.Fatal("new workspace command in a reclaimed namespace succeeded")
	}
	time.Sleep(200 * time.Millisecond)
	if got := e.qp.calls.Load(); got != calls {
		t.Fatalf("provider calls %d -> %d after replay (replay err=%v): a command executed in a reclaimed namespace", calls, got, heReplay)
	}
	fresh := e.handshake(t, tok)
	if fresh == nsB {
		t.Fatal("handshake returned the reclaimed namespace")
	}
	if _, he := e.startIntent(t, tok, scope, fresh, "b-intent-fresh"); he != nil {
		t.Fatalf("fresh namespace refused: %v", he)
	}
	e.settle(t, tok, hostapi.Scope{WorkspaceID: wsID}, fresh, "b-intent-fresh")
	if got := e.qp.calls.Load(); got != calls+1 {
		t.Fatalf("fresh command calls %d -> %d, want exactly one execution", calls, got)
	}
}

// Online and offline revocations run concurrently with another principal's commands; the bound
// holds, the other principal's replies match its persisted receipts, and a restart preserves both.
func TestP2OpusInc04ConcurrentRevocationsWithLiveCommands(t *testing.T) {
	ctx := context.Background()
	var e *p2oEnv
	e = p2oNewEnv(t, p2oRealEngine(&e))
	_, tokB := e.register(t, "inc04-live", nil)
	nsB := e.handshake(t, tokB)
	wsID := e.mustOpen(t, tokB, nsB, "live-open").Workspace.WorkspaceID
	sess, he := e.create(t, tokB, wsID, nsB, "live-sess")
	if he != nil {
		t.Fatal(he)
	}
	scope := hostapi.Scope{WorkspaceID: wsID, SessionID: sess.SessionID}
	victimID, victimTok := e.register(t, "inc04-victim", nil)
	e.handshake(t, victimTok)

	const perSide = 60
	errs := make(chan error, 2*perSide+2)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { // online: the daemon's own revocation hook
		defer wg.Done()
		for i := range perSide {
			id := victimID
			if i > 0 {
				rec, _, err := e.d.Clients().Register(RegisterOptions{PrincipalName: fmt.Sprintf("on-%d", i), WorkspaceScopes: []string{"*"}})
				if err != nil {
					errs <- err
					return
				}
				id = rec.ClientID
				if _, err := e.d.globalReceipts.EnsureActiveNamespace(ctx, id); err != nil {
					errs <- err
					return
				}
			}
			if err := e.d.Clients().Revoke(id); err != nil {
				errs <- err
				return
			}
		}
	}()
	go func() { // offline: what `lcx-go daemon client revoke` does to global_receipts.db
		defer wg.Done()
		for i := range perSide {
			id := fmt.Sprintf("off-%d", i)
			if _, err := e.d.globalReceipts.EnsureActiveNamespace(ctx, id); err != nil {
				errs <- err
				return
			}
			admin, err := OpenGlobalReceiptStoreForAdmin(ctx, e.daemonState)
			if err != nil {
				errs <- err
				return
			}
			err = admin.RetireActiveForPrincipal(ctx, id)
			_ = admin.Close()
			if err != nil {
				errs <- err
				return
			}
		}
	}()
	var ids []string
	for i := range 12 {
		id := fmt.Sprintf("live-%d", i)
		if _, he := e.startIntent(t, tokB, scope, nsB, id); he != nil {
			t.Fatalf("%s during revocations: %v", id, he)
		}
		e.settle(t, tokB, hostapi.Scope{WorkspaceID: wsID}, nsB, id) // one run per session at a time
		if _, he := e.openWS(t, tokB, nsB, "live-open-"+id); he != nil {
			t.Fatalf("global command during revocations: %v", he)
		}
		ids = append(ids, id)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	for _, id := range ids {
		r := e.settle(t, tokB, hostapi.Scope{WorkspaceID: wsID}, nsB, id)
		if r.Outcome != hostapi.OutcomeSucceeded || r.DispositionRef != "" {
			t.Fatalf("%s settled as %+v", id, r)
		}
		g, he := e.receipt(t, tokB, hostapi.Scope{}, nsB, "live-open-"+id)
		if he != nil || g.Phase != hostapi.PhaseSettled || g.Outcome != hostapi.OutcomeSucceeded || g.DispositionRef != "" {
			t.Fatalf("global receipt live-open-%s = %+v %v", id, g, he)
		}
	}
	if got := e.qp.calls.Load(); got != int64(len(ids)) {
		t.Fatalf("provider calls = %d, want %d", got, len(ids))
	}
	db := p2oGlobalDB(t, e.daemonState)
	check := func(when string) {
		t.Helper()
		st, err := e.d.globalReceipts.Stats(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if n := p2oEmptyRetired(t, db); n > session.DefaultHostMaxRetiredNamespaces {
			t.Fatalf("%s: %d empty retired namespaces", when, n)
		}
		if st.ActiveNamespaces != 1 {
			t.Fatalf("%s: active namespaces = %d, want only the live principal's", when, st.ActiveNamespaces)
		}
	}
	check("after concurrent revocations")
	e.stop(t)
	e.start(t)
	check("after restart")
	if ns := e.handshake(t, tokB); ns != nsB {
		t.Fatalf("restart changed the live principal's namespace: %s -> %s", nsB, ns)
	}
	if _, he := e.openWS(t, victimTok, nsB, "victim-after"); p2oCode(he) != hostapi.CodeNotAuthenticated {
		t.Fatalf("revoked client after restart = %v", he)
	}
}

// Joint F02/F03/F05/INC-04 pressure on one real global store: saturation rotation, store-wide
// reclaim, outcome-unknown accumulation released only by explicit acknowledgement, and revocation
// churn. Every bound holds at every step, and no unacknowledged outcome-unknown row disappears.
func TestP2OpusInc04JointCapacityLifecyclePressure(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "state")
	g, err := OpenGlobalReceiptStore(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	pol := session.HostReceiptRetentionPolicy{MaxActiveReceiptsPerNamespace: 4, MaxRetiredReceipts: 4, MaxRetiredNamespaces: 3, MaxUnresolvedPerPrincipal: 3, MaxUnresolvedTotal: 6, MaxTotalReceipts: 14}
	g.SetRetentionPolicy(pol)
	admin, err := OpenGlobalReceiptStoreForAdmin(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	admin.SetRetentionPolicy(pol)
	db := p2oGlobalDB(t, dir)

	type key struct{ ns, cmd, principal string }
	unacked := map[key]bool{}
	ackOne := func(principal string) bool {
		for k := range unacked {
			if principal != "" && k.principal != principal {
				continue
			}
			a, err := g.AcknowledgeOutcomeUnknown(ctx, k.ns, k.cmd, k.principal)
			if err != nil || !a.Acknowledged || !session.IsAcknowledgedOutcomeUnknown(a.Receipt) {
				t.Fatalf("acknowledge %v: %+v %v", k, a, err)
			}
			delete(unacked, k)
			return true
		}
		return false
	}
	principals := []string{"j1", "j2", "j3", "j4", "j5"}
	refusals := map[string]int{}
	seenNS := map[string]map[string]bool{}
	for step := range 400 {
		p := principals[step%len(principals)]
		id := fmt.Sprintf("cmd-%03d", step)
		unknown := step%4 == 0
		admitted := false
		for attempt := 0; attempt < 6 && !admitted; attempt++ {
			ns, err := g.EnsureActiveNamespace(ctx, p)
			if err != nil {
				t.Fatal(err)
			}
			if seenNS[p] == nil {
				seenNS[p] = map[string]bool{}
			}
			seenNS[p][ns.Namespace] = true
			rec := session.HostCommandReceipt{Namespace: ns.Namespace, CommandID: id, PrincipalID: p, WorkspaceID: GlobalControlWorkspace, Method: hostapi.MethodConfigPatch, IntentDigest: "sha256:" + id}
			_, _, err = g.Reserve(ctx, rec)
			switch {
			case err == nil:
				admitted = true
				rec.Phase = session.HostReceiptSettled
				if unknown {
					rec.Disposition = session.HostDispositionOutcomeUnknown
					unacked[key{ns.Namespace, id, p}] = true
				} else {
					rec.Outcome, rec.ResultJSON = "succeeded", `{"ok":true}`
				}
				if err := g.Commit(ctx, rec); err != nil {
					t.Fatal(err)
				}
			case errors.Is(err, session.ErrHostNamespaceRotatedByReclaim):
				refusals["reclaim-rotated"]++
			case errors.Is(err, session.ErrHostNamespaceSaturated):
				refusals["saturated"]++
				if _, err := g.RotateNamespace(ctx, p); err != nil {
					t.Fatal(err)
				}
			case errors.Is(err, session.ErrHostUnresolvedCapacityExceeded):
				refusals["unresolved"]++
				if !ackOne(p) && !ackOne("") {
					t.Fatalf("step %d: unresolved bound with nothing to acknowledge", step)
				}
			case errors.Is(err, session.ErrHostStoreCapacityExceeded):
				refusals["store"]++
				if !ackOne("") {
					t.Fatalf("step %d: store bound with nothing to acknowledge", step)
				}
			default:
				t.Fatalf("step %d: %v", step, err)
			}
		}
		if !admitted {
			t.Fatalf("step %d (%s): never admitted; refusals=%v", step, p, refusals)
		}
		if step%7 == 0 { // revocation churn of short-lived principals
			churn := fmt.Sprintf("churn-%03d", step)
			if _, err := g.EnsureActiveNamespace(ctx, churn); err != nil {
				t.Fatal(err)
			}
			if err := admin.RetireActiveForPrincipal(ctx, churn); err != nil {
				t.Fatal(err)
			}
		}
		st, err := g.Stats(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if st.TotalReceipts > pol.MaxTotalReceipts {
			t.Fatalf("step %d: total %d > %d", step, st.TotalReceipts, pol.MaxTotalReceipts)
		}
		if n := p2oEmptyRetired(t, db); n > pol.MaxRetiredNamespaces {
			t.Fatalf("step %d: %d empty retired namespaces > %d", step, n, pol.MaxRetiredNamespaces)
		}
		for k := range unacked {
			var disp string
			if err := db.QueryRow(`SELECT disposition FROM host_command_receipts WHERE namespace = ? AND command_id = ?`, k.ns, k.cmd).Scan(&disp); err != nil || disp != session.HostDispositionOutcomeUnknown {
				t.Fatalf("step %d: unacknowledged outcome-unknown %v lost or rewritten (%q, %v)", step, k, disp, err)
			}
		}
	}
	// Saturation is rotated by the global authority itself (no refusal surfaces), so it shows as
	// several namespaces per principal; store-wide reclaim shows as reclaim-rotated refusals.
	for _, p := range principals {
		if len(seenNS[p]) < 2 {
			t.Fatalf("principal %s was never rotated: %v", p, seenNS[p])
		}
	}
	for _, want := range []string{"unresolved", "reclaim-rotated"} {
		if refusals[want] == 0 {
			t.Fatalf("pressure never exercised %s refusals: %v", want, refusals)
		}
	}
	t.Logf("refusals handled: %v", refusals)
}
