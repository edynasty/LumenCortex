//go:build darwin || linux

package daemon

// P2INC-OPUS-F02 / F05 daemon-level regression: the unified receipt capacity lifecycle.
//   F02: a saturated namespace is rotated by the namespace authority whatever command path filled it;
//        new handshakes then return a usable namespace; the unresolved bounds survive rotation.
//   F05: the store-wide bound reclaims clean history (global store directly, workspace store through
//        authority-coordinated rotation of daemon-issued namespaces) instead of deadlocking.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
)

func p2oDetailNS(t *testing.T, he *hostapi.Error) string {
	t.Helper()
	if he == nil || len(he.Details) == 0 {
		return ""
	}
	var d struct {
		CommandNamespace string `json:"commandNamespace"`
	}
	_ = json.Unmarshal(he.Details, &d)
	return d.CommandNamespace
}

func p2oDetailCapacity(he *hostapi.Error) string {
	if he == nil || len(he.Details) == 0 {
		return ""
	}
	var d struct {
		Capacity string `json:"capacity"`
	}
	_ = json.Unmarshal(he.Details, &d)
	return d.Capacity
}

// Original Opus F-A shape: MaxActive=4 workspace policy; create + 3 startIntent fill the namespace.
func TestP2OpusF02StartIntentSaturationRotatesThroughAuthority(t *testing.T) {
	var e *p2oEnv
	e = p2oNewEnv(t, p2oRealEngine(&e))
	_, tok := e.register(t, "f02-start", nil)
	ns := e.handshake(t, tok)
	wsID := e.mustOpen(t, tok, ns, "open-1").Workspace.WorkspaceID
	tight := session.HostReceiptRetentionPolicy{MaxActiveReceiptsPerNamespace: 4, MaxRetiredReceipts: 8, MaxRetiredNamespaces: 8}
	setTight := func() { e.d.Workspaces().Engines()[wsID].SetHostReceiptRetentionPolicy(tight) }
	setTight()
	sess, he := e.create(t, tok, wsID, ns, "sess-1")
	if he != nil {
		t.Fatal(he)
	}
	scope := hostapi.Scope{WorkspaceID: wsID, SessionID: sess.SessionID}
	for i := 1; i <= 3; i++ {
		id := fmt.Sprintf("start-%d", i)
		if _, he := e.startIntent(t, tok, scope, ns, id); he != nil {
			t.Fatalf("%s: %v", id, he)
		}
		e.settle(t, tok, hostapi.Scope{WorkspaceID: wsID}, ns, id)
	}
	calls := e.qp.calls.Load()
	_, he1 := e.create(t, tok, wsID, ns, "after-1")
	if p2oCode(he1) != hostapi.CodeReconciliationRequired {
		t.Fatalf("new command in saturated namespace = %v, want RECONCILIATION_REQUIRED", he1)
	}
	fresh := p2oDetailNS(t, he1)
	if fresh == "" || fresh == ns {
		t.Fatalf("reconcile names %q, want a fresh namespace (old %s)", fresh, ns)
	}
	if ns2 := e.handshake(t, tok); ns2 != fresh {
		t.Fatalf("handshake after rotation = %s, want %s", ns2, fresh)
	}
	if _, he := e.create(t, tok, wsID, fresh, "after-2"); he != nil {
		t.Fatalf("command in fresh namespace: %v", he)
	}
	// Old commands stay readable and are never executed again.
	if r, he := e.receipt(t, tok, hostapi.Scope{WorkspaceID: wsID}, ns, "start-1"); he != nil || r.Phase != hostapi.PhaseSettled {
		t.Fatalf("old receipt: %+v %v", r, he)
	}
	if _, he := e.startIntent(t, tok, scope, ns, "start-2"); he != nil {
		t.Fatalf("replay of old start: %v", he)
	}
	if got := e.qp.calls.Load(); got != calls {
		t.Fatalf("provider calls %d -> %d: an old command executed again", calls, got)
	}
	e.stop(t)
	e.start(t)
	ns3 := e.handshake(t, tok)
	if ns3 == ns {
		t.Fatal("restart handed back the saturated namespace")
	}
	e.mustOpen(t, tok, ns3, "open-2")
	setTight()
	if _, he := e.create(t, tok, wsID, ns3, "after-3"); he != nil {
		t.Fatalf("after restart: %v", he)
	}
}

// Saturation reached through outcome-unknown settlements written without any terminal-commit hook
// (the shape of crash recovery / post-effect failures): the next new command still rotates.
func TestP2OpusF02OutcomeUnknownSaturationRotatesAtAdmission(t *testing.T) {
	ctx := context.Background()
	var e *p2oEnv
	e = p2oNewEnv(t, p2oRealEngine(&e))
	clientID, tok := e.register(t, "f02-unknown", nil)
	ns := e.handshake(t, tok)
	wsID := e.mustOpen(t, tok, ns, "open-1").Workspace.WorkspaceID
	eng := e.d.Workspaces().Engines()[wsID]
	eng.SetHostReceiptRetentionPolicy(session.HostReceiptRetentionPolicy{MaxActiveReceiptsPerNamespace: 3, MaxRetiredReceipts: 8, MaxRetiredNamespaces: 8, MaxUnresolvedPerPrincipal: 16, MaxUnresolvedTotal: 32, MaxTotalReceipts: 128})
	if _, he := e.create(t, tok, wsID, ns, "c-1"); he != nil {
		t.Fatal(he)
	}
	for i := 0; i < 2; i++ {
		seq, _ := eng.HostReceiptContinuitySeq(ctx, ns)
		info := continuityInfoForTest(eng, ns, clientID, wsID, seq)
		if _, err := e.d.GlobalReceipts().BeginReserve(ctx, info); err != nil {
			t.Fatal(err)
		}
		rec := session.HostCommandReceipt{Namespace: ns, CommandID: fmt.Sprintf("unk-%d", i), PrincipalID: clientID, WorkspaceID: wsID, Method: hostapi.MethodCreateSession, IntentDigest: fmt.Sprintf("sha256:unk-%d", i)}
		_, created, newSeq, err := eng.ReserveHostReceiptWithContinuity(ctx, rec, seq+1)
		if err != nil || !created {
			t.Fatalf("seed: %v", err)
		}
		if err := e.d.GlobalReceipts().ConfirmReserve(ctx, continuityInfoForTest(eng, ns, clientID, wsID, newSeq), newSeq); err != nil {
			t.Fatal(err)
		}
		if err := eng.AttachHostReceiptDisposition(ctx, ns, rec.CommandID, session.HostDispositionOutcomeUnknown); err != nil {
			t.Fatal(err)
		}
	}
	_, he := e.create(t, tok, wsID, ns, "c-next")
	if p2oCode(he) != hostapi.CodeReconciliationRequired || p2oDetailNS(t, he) == "" || p2oDetailNS(t, he) == ns {
		t.Fatalf("saturated by unknown outcomes: %v (detail %q)", he, p2oDetailNS(t, he))
	}
	fresh := p2oDetailNS(t, he)
	if _, he := e.create(t, tok, wsID, fresh, "c-fresh"); he != nil {
		t.Fatalf("fresh namespace: %v", he)
	}
	// Unresolved rows stayed where they were (fenced, still unresolved).
	if r, _ := eng.GetHostReceipt(ctx, ns, "unk-0", clientID, wsID); r.Disposition != session.HostDispositionOutcomeUnknown {
		t.Fatalf("unresolved row changed by rotation: %+v", r)
	}
}

// Global namespace saturated by in-flight reservations: the authority rotates it, concurrent
// commands converge on ONE fresh namespace, and the per-principal unresolved bound is not bypassed.
func TestP2OpusF02GlobalSaturationConcurrentRotationKeepsUnresolvedBound(t *testing.T) {
	ctx := context.Background()
	var e *p2oEnv
	e = p2oNewEnv(t, p2oRealEngine(&e))
	clientID, tok := e.register(t, "f02-global", nil)
	e.d.GlobalReceipts().SetRetentionPolicy(session.HostReceiptRetentionPolicy{MaxActiveReceiptsPerNamespace: 3, MaxRetiredReceipts: 8, MaxRetiredNamespaces: 8, MaxUnresolvedPerPrincipal: 6, MaxUnresolvedTotal: 32, MaxTotalReceipts: 128})
	ns := e.handshake(t, tok)
	for i := 0; i < 3; i++ {
		if _, created, err := e.d.GlobalReceipts().Reserve(ctx, session.HostCommandReceipt{Namespace: ns, CommandID: fmt.Sprintf("inflight-%d", i), PrincipalID: clientID, WorkspaceID: GlobalControlWorkspace, Method: hostapi.MethodConfigPatch, IntentDigest: fmt.Sprintf("sha256:inflight-%d", i)}); err != nil || !created {
			t.Fatal(err)
		}
	}
	const workers = 8
	var wg sync.WaitGroup
	got := make([]string, workers)
	codes := make([]hostapi.Code, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, he := e.openWS(t, tok, ns, fmt.Sprintf("open-%d", i))
			codes[i], got[i] = p2oCode(he), p2oDetailNS(t, he)
		}(i)
	}
	wg.Wait()
	fresh := got[0]
	for i := 0; i < workers; i++ {
		if codes[i] != hostapi.CodeReconciliationRequired || got[i] == "" || got[i] == ns || got[i] != fresh {
			t.Fatalf("worker %d: code=%s ns=%q (first %q)", i, codes[i], got[i], fresh)
		}
	}
	stats, _ := e.d.GlobalReceipts().Stats(ctx)
	if stats.ProtectedReceipts != 3 {
		t.Fatalf("in-flight rows touched by rotation: %+v", stats)
	}
	if hs := e.handshake(t, tok); hs != fresh {
		t.Fatalf("handshake = %s, want %s", hs, fresh)
	}
	// 3 unresolved carried across rotation: 3 more may be admitted (bound 6), then the bound holds.
	for i := 0; i < 3; i++ {
		if _, created, err := e.d.GlobalReceipts().Reserve(ctx, session.HostCommandReceipt{Namespace: fresh, CommandID: fmt.Sprintf("more-%d", i), PrincipalID: clientID, WorkspaceID: GlobalControlWorkspace, Method: hostapi.MethodConfigPatch, IntentDigest: fmt.Sprintf("sha256:more-%d", i)}); err != nil || !created {
			t.Fatalf("more-%d: %v", i, err)
		}
	}
	_, he := e.openWS(t, tok, fresh, "open-over")
	if p2oCode(he) != hostapi.CodeCapacityExceeded || p2oDetailCapacity(he) != "unresolved" {
		t.Fatalf("unresolved bound after rotation: %v (class %q)", he, p2oDetailCapacity(he))
	}
}

// Multi-principal, multi-workspace: A's saturation in ws1 rotates A's daemon namespace for ws2 too;
// B is untouched.
func TestP2OpusF02RotationIsPerPrincipalAcrossWorkspaces(t *testing.T) {
	var e *p2oEnv
	e = p2oNewEnv(t, p2oRealEngine(&e))
	_, tokA := e.register(t, "f02-a", nil)
	_, tokB := e.register(t, "f02-b", nil)
	nsA, nsB := e.handshake(t, tokA), e.handshake(t, tokB)
	ws1 := e.mustOpen(t, tokA, nsA, "a-open-1").Workspace.WorkspaceID
	e.mustOpen(t, tokB, nsB, "b-open-1")
	ws2Dir := filepath.Join(e.base, "ws2")
	if err := os.MkdirAll(ws2Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	v2, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, e.cli, tokA, hostapi.MethodWorkspaceOpen, hostapi.WorkspaceOpenRequest{Path: ws2Dir}, &hostapi.IPCCommandMeta{CommandNamespace: nsA, CommandID: "a-open-2"})
	if he != nil {
		t.Fatal(he)
	}
	ws2 := v2.Workspace.WorkspaceID
	e.d.Workspaces().Engines()[ws1].SetHostReceiptRetentionPolicy(session.HostReceiptRetentionPolicy{MaxActiveReceiptsPerNamespace: 2, MaxRetiredReceipts: 8, MaxRetiredNamespaces: 8})
	for i := 0; i < 2; i++ {
		if _, he := e.create(t, tokA, ws1, nsA, fmt.Sprintf("a-c-%d", i)); he != nil {
			t.Fatal(he)
		}
	}
	_, he = e.create(t, tokA, ws1, nsA, "a-c-next")
	freshA := p2oDetailNS(t, he)
	if p2oCode(he) != hostapi.CodeReconciliationRequired || freshA == "" || freshA == nsA {
		// Proactive rotation may already have rotated after a-c-1; then the reply is still a
		// reconciliation naming the fresh namespace.
		t.Fatalf("A saturated in ws1: %v", he)
	}
	if _, he := e.create(t, tokA, ws2, nsA, "a-ws2-old"); p2oCode(he) != hostapi.CodeReconciliationRequired || p2oDetailNS(t, he) != freshA {
		t.Fatalf("A in ws2 with old namespace: %v", he)
	}
	if _, he := e.create(t, tokA, ws2, freshA, "a-ws2-fresh"); he != nil {
		t.Fatalf("A in ws2 with fresh namespace: %v", he)
	}
	if nb := e.handshake(t, tokB); nb != nsB {
		t.Fatalf("B's namespace changed: %s -> %s", nsB, nb)
	}
	if _, he := e.create(t, tokB, ws1, nsB, "b-c-1"); he != nil {
		t.Fatalf("B: %v", he)
	}
}

// Original Opus F-D probe shape against the global store: MaxActive=4/MaxRetired=1/MaxTotal=9,
// three principals x 3 clean rows. Every principal, including a new one, gets admitted (directly or
// after one reconciliation into its fresh namespace); storage stays bounded across reopen+Maintain.
func TestP2OpusF05GlobalStoreWideBoundReclaims(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "state")
	g, err := OpenGlobalReceiptStore(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	pol := session.HostReceiptRetentionPolicy{MaxActiveReceiptsPerNamespace: 4, MaxRetiredReceipts: 1, MaxRetiredNamespaces: 1, MaxUnresolvedPerPrincipal: 4, MaxUnresolvedTotal: 4, MaxTotalReceipts: 9}
	g.SetRetentionPolicy(pol)
	reserveCommit := func(g *GlobalReceiptStore, principal, id string) error {
		for attempt := 0; attempt < 2; attempt++ {
			ns, err := g.EnsureActiveNamespace(ctx, principal)
			if err != nil {
				return err
			}
			rec := session.HostCommandReceipt{Namespace: ns.Namespace, CommandID: id, PrincipalID: principal, WorkspaceID: GlobalControlWorkspace, Method: hostapi.MethodConfigPatch, IntentDigest: "sha256:" + id}
			_, _, err = g.Reserve(ctx, rec)
			if errors.Is(err, session.ErrHostNamespaceRotatedByReclaim) {
				continue // own namespace was the fairest victim; resend in the fresh one
			}
			if err != nil {
				return err
			}
			rec.Phase, rec.Outcome = session.HostReceiptSettled, "succeeded"
			return g.Commit(ctx, rec)
		}
		return errors.New("rotated twice")
	}
	for _, p := range []string{"p1", "p2", "p3"} {
		for i := 0; i < 3; i++ {
			if err := reserveCommit(g, p, fmt.Sprintf("%s-%d", p, i)); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, p := range []string{"p1", "p2", "p3", "p4"} {
		if err := reserveCommit(g, p, p+"-next"); err != nil {
			t.Fatalf("%s refused at store-wide bound: %v", p, err)
		}
		st, _ := g.Stats(ctx)
		if st.TotalReceipts > pol.MaxTotalReceipts {
			t.Fatalf("total %d > %d", st.TotalReceipts, pol.MaxTotalReceipts)
		}
	}
	if _, err := g.Maintain(ctx); err != nil {
		t.Fatal(err)
	}
	_ = g.Close()
	g2, err := OpenGlobalReceiptStore(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer g2.Close()
	g2.SetRetentionPolicy(pol)
	if _, err := g2.Maintain(ctx); err != nil {
		t.Fatal(err)
	}
	if err := reserveCommit(g2, "p1", "p1-after-reopen"); err != nil {
		t.Fatalf("after reopen+Maintain: %v", err)
	}
	// A pruned command of a victim fails closed (reconcile), never NOT_FOUND.
	if _, err := g2.Get(ctx, "gns_never", "x", "p1"); !errors.Is(err, session.ErrHostNamespaceUnknown) {
		t.Fatalf("unknown namespace: %v", err)
	}
}

// Workspace store: clean history of several principals' daemon namespaces fills MaxTotal. A new
// principal is admitted because the facade asks the authority to rotate the heaviest daemon
// namespace; the victim principal reconciles once into its fresh namespace; nothing re-executes.
func TestP2OpusF05WorkspaceStoreWideBoundCoordinatedReclaim(t *testing.T) {
	ctx := context.Background()
	var e *p2oEnv
	e = p2oNewEnv(t, p2oRealEngine(&e))
	type cl struct{ id, tok, ns string }
	var cls []cl
	for i := 0; i < 4; i++ {
		id, tok := e.register(t, fmt.Sprintf("f05-%d", i), nil)
		cls = append(cls, cl{id, tok, e.handshake(t, tok)})
	}
	wsID := e.mustOpen(t, cls[0].tok, cls[0].ns, "open-0").Workspace.WorkspaceID
	eng := e.d.Workspaces().Engines()[wsID]
	pol := session.HostReceiptRetentionPolicy{MaxActiveReceiptsPerNamespace: 8, MaxRetiredReceipts: 1, MaxRetiredNamespaces: 4, MaxUnresolvedPerPrincipal: 8, MaxUnresolvedTotal: 8, MaxTotalReceipts: 9}
	eng.SetHostReceiptRetentionPolicy(pol)
	for i := 0; i < 3; i++ {
		for j := 0; j < 3; j++ {
			if _, he := e.create(t, cls[i].tok, wsID, cls[i].ns, fmt.Sprintf("c%d-%d", i, j)); he != nil {
				t.Fatalf("seed c%d-%d: %v", i, j, he)
			}
		}
	}
	sessionsBefore, _ := eng.ListSessions(ctx, 100, 0)
	if _, he := e.create(t, cls[3].tok, wsID, cls[3].ns, "c3-0"); he != nil {
		t.Fatalf("new principal refused at workspace store-wide bound: %v", he)
	}
	st, _ := eng.HostReceiptStats(ctx)
	if st.TotalReceipts > pol.MaxTotalReceipts {
		t.Fatalf("workspace total %d > %d", st.TotalReceipts, pol.MaxTotalReceipts)
	}
	// Exactly one victim (the heaviest/oldest: principal 0) was rotated by the authority.
	victimFresh := e.handshake(t, cls[0].tok)
	if victimFresh == cls[0].ns {
		t.Fatal("no daemon namespace was reclaimed")
	}
	for i := 1; i < 3; i++ {
		if ns := e.handshake(t, cls[i].tok); ns != cls[i].ns {
			t.Fatalf("principal %d also rotated (unfair over-reclaim)", i)
		}
	}
	// Victim: old namespace fails closed; its old command never re-executes.
	if _, he := e.create(t, cls[0].tok, wsID, cls[0].ns, "c0-0"); he != nil && p2oCode(he) != hostapi.CodeReconciliationRequired {
		t.Fatalf("victim replay: %v", he)
	}
	if _, he := e.create(t, cls[0].tok, wsID, cls[0].ns, "c0-new"); p2oCode(he) != hostapi.CodeReconciliationRequired {
		t.Fatalf("victim new command in retired namespace: %v", he)
	}
	if _, he := e.create(t, cls[0].tok, wsID, victimFresh, "c0-fresh"); he != nil {
		t.Fatalf("victim in fresh namespace: %v", he)
	}
	sessionsAfter, _ := eng.ListSessions(ctx, 100, 0)
	if len(sessionsAfter) != len(sessionsBefore)+2 {
		t.Fatalf("sessions %d -> %d, want +2 (c3-0, c0-fresh): an old command re-executed or a new one was lost", len(sessionsBefore), len(sessionsAfter))
	}
}

// Reclaim coordination failure (authority transaction fails) fails closed and recovers on retry.
func TestP2OpusF05ReclaimAuthorityFailureFailsClosedAndRecovers(t *testing.T) {
	var e *p2oEnv
	e = p2oNewEnv(t, p2oRealEngine(&e))
	type cl struct{ tok, ns string }
	var cls []cl
	for i := 0; i < 2; i++ {
		_, tok := e.register(t, fmt.Sprintf("f05f-%d", i), nil)
		cls = append(cls, cl{tok, e.handshake(t, tok)})
	}
	wsID := e.mustOpen(t, cls[0].tok, cls[0].ns, "open-0").Workspace.WorkspaceID
	eng := e.d.Workspaces().Engines()[wsID]
	eng.SetHostReceiptRetentionPolicy(session.HostReceiptRetentionPolicy{MaxActiveReceiptsPerNamespace: 8, MaxRetiredReceipts: 0, MaxRetiredNamespaces: 4, MaxUnresolvedPerPrincipal: 8, MaxUnresolvedTotal: 8, MaxTotalReceipts: 3})
	for j := 0; j < 3; j++ {
		if _, he := e.create(t, cls[0].tok, wsID, cls[0].ns, fmt.Sprintf("s-%d", j)); he != nil {
			t.Fatal(he)
		}
	}
	db := p2oGlobalDB(t, e.daemonState)
	if _, err := db.Exec(`CREATE TRIGGER f05_block_rotate BEFORE UPDATE ON host_command_namespaces
		WHEN NEW.status = 'retired' BEGIN SELECT RAISE(ABORT, 'injected reclaim failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, he := e.create(t, cls[1].tok, wsID, cls[1].ns, "blocked"); p2oCode(he) != hostapi.CodeUnavailable {
		t.Fatalf("reclaim with failing authority = %v, want UNAVAILABLE (fail closed)", he)
	}
	if ns := e.handshake(t, cls[0].tok); ns != cls[0].ns {
		t.Fatal("authority state changed despite failed transaction")
	}
	if _, err := db.Exec(`DROP TRIGGER f05_block_rotate`); err != nil {
		t.Fatal(err)
	}
	if _, he := e.create(t, cls[1].tok, wsID, cls[1].ns, "blocked"); he != nil {
		t.Fatalf("retry of the same command after recovery: %v", he)
	}
}
