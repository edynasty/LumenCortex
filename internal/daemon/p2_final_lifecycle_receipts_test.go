//go:build darwin || linux

package daemon

// Regressions for HP-P2 Final Lifecycle Consolidation over real daemon IPC: frozen handshakes
// (SOL-P2-CONS-02 / NEON-P2-CONSOL-01), workspace refusals whose rejected receipt cannot be written
// (NEW-OPUS-OBS-01 / NEON-P2-CONSOL-05), acknowledgement versus clean tombstones (SOL-P2-CONS-03 /
// NEON-P2-CONSOL-02) and workspace history of a pruned global namespace (NEON-P2-CONSOL-03).

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

// p2flSeedSettled records a settled workspace receipt through the continuity protocol, the shape a
// command leaves when its reply was lost (disposition outcome_unknown, outcome as recorded).
func p2flSeedSettled(t *testing.T, e *p2oEnv, eng *runtime.Engine, clientID, wsID, ns, id, outcome string) {
	t.Helper()
	ctx := context.Background()
	if err := eng.SyncHostNamespace(ctx, ns, clientID, wsID, session.HostNamespaceActive); err != nil && !errors.Is(err, session.ErrHostReceiptConflict) {
		t.Fatal(err)
	}
	seq, _ := eng.HostReceiptContinuitySeq(ctx, ns)
	if _, err := e.d.GlobalReceipts().BeginReserve(ctx, continuityInfoForTest(eng, ns, clientID, wsID, seq)); err != nil {
		t.Fatal(err)
	}
	rec := session.HostCommandReceipt{Namespace: ns, CommandID: id, PrincipalID: clientID, WorkspaceID: wsID, Method: hostapi.MethodCreateSession, IntentDigest: "sha256:" + id}
	_, created, newSeq, err := eng.ReserveHostReceiptWithContinuity(ctx, rec, seq+1)
	if err != nil || !created {
		t.Fatalf("seed %s: %v", id, err)
	}
	if err := e.d.GlobalReceipts().ConfirmReserve(ctx, continuityInfoForTest(eng, ns, clientID, wsID, newSeq), newSeq); err != nil {
		t.Fatal(err)
	}
	rec.Phase, rec.Disposition, rec.Outcome = session.HostReceiptSettled, session.HostDispositionOutcomeUnknown, outcome
	if err := eng.CommitHostReceipt(ctx, rec); err != nil {
		t.Fatal(err)
	}
}

func p2flSessionCount(t *testing.T, eng *runtime.Engine) int {
	t.Helper()
	list, err := eng.ListSessions(context.Background(), 1000, 0)
	if err != nil {
		t.Fatal(err)
	}
	return len(list)
}

// The daemon's own handshake (no workspace) offers no 1.3 capability to a 1.0, 1.1 or 1.2 client and
// refuses to require one; 1.3 offers each, the acknowledgement among them, supported and permitted.
func TestP2FinalLifecycleDaemonHandshakeKeepsV13CapabilitiesOutOfFrozenVersions(t *testing.T) {
	var e *p2oEnv
	e = p2oNewEnv(t, p2oRealEngine(&e))
	_, tok := e.register(t, "p2fl-hs", nil)
	hs := func(offer string, required ...string) (hostapi.HandshakeResponse, *hostapi.Error) {
		r, he, _ := callDaemonRPC[hostapi.HandshakeResponse](t, e.cli, tok, hostapi.MethodHandshake,
			hostapi.HandshakeRequest{ClientName: "p2fl", HostAPI: offer, RequiredCapabilities: required}, nil)
		return r, he
	}
	current, he := hs("1.3")
	if he != nil || current.HostAPI != "1.3" {
		t.Fatalf("1.3 handshake: %+v %v", current, he)
	}
	var added []string
	ack := false
	for _, c := range current.Capabilities {
		if !hostapi.IsV13AddedCapability(c.Name) {
			continue
		}
		added = append(added, c.Name)
		if c.Name == hostapi.CapReceiptsAcknowledge {
			ack = c.Supported && c.Available && c.Permitted
		}
	}
	if !ack {
		t.Fatalf("1.3 handshake does not offer %s: %+v", hostapi.CapReceiptsAcknowledge, current.Capabilities)
	}
	for offer, want := range map[string]string{"1.0": "1.1", "1.1": "1.1", "1.2": "1.2"} {
		resp, he := hs(offer)
		if he != nil || resp.HostAPI != want {
			t.Fatalf("%s handshake: %+v %v (want %s)", offer, resp, he, want)
		}
		for _, c := range resp.Capabilities {
			if hostapi.IsV13AddedCapability(c.Name) || (want == "1.1" && c.Name == hostapi.CapStartRefusals) {
				t.Errorf("%s handshake lists %s: %+v", offer, c.Name, c)
			}
		}
		for _, name := range added {
			if _, he := hs(offer, name); p2oCode(he) != hostapi.CodeNotSupported {
				t.Errorf("%s handshake requiring %s: %v, want NOT_SUPPORTED", offer, name, he)
			}
		}
	}
}

// Workspace refusals whose rejected receipt cannot be written, over IPC: the reply is OUTCOME_UNKNOWN
// without details, command.receipt shows the in-flight reservation (never a rejection), the
// reservations hold the principal's unresolved budget, and after a restart both are settled
// outcome-unknown, replay as OUTCOME_UNKNOWN without executing, and are acknowledgeable, which
// restores admission.
func TestP2FinalLifecycleWorkspaceUnwrittenRejectionAcrossRestart(t *testing.T) {
	var e *p2oEnv
	e = p2oNewEnv(t, p2oRealEngine(&e))
	_, tok := e.register(t, "p2fl-reject", nil)
	ns := e.handshake(t, tok)
	ws := e.mustOpen(t, tok, ns, "open").Workspace.WorkspaceID
	scope := hostapi.Scope{WorkspaceID: ws}
	eng := e.d.Workspaces().Engines()[ws]
	eng.SetHostReceiptRetentionPolicy(session.HostReceiptRetentionPolicy{
		MaxActiveReceiptsPerNamespace: 64, MaxRetiredReceipts: 8, MaxRetiredNamespaces: 8,
		MaxUnresolvedPerPrincipal: 2, MaxUnresolvedTotal: 8, MaxTotalReceipts: 128,
	})
	db, err := sql.Open("sqlite3", eng.Health().Database+"?_busy_timeout=5000")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TRIGGER p2fl_block_reject BEFORE UPDATE ON host_command_receipts
		WHEN NEW.phase = 'rejected' BEGIN SELECT RAISE(ABORT, 'injected rejected-receipt failure'); END`); err != nil {
		t.Fatal(err)
	}
	missing := hostapi.Scope{WorkspaceID: ws, SessionID: "sess_missing"}
	title := "t"
	send := func(id string) *hostapi.Error {
		meta := &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: id}
		if id == "delete" {
			_, he, _ := callDaemonRPC[hostapi.DeleteSessionResult](t, e.cli, tok, hostapi.MethodDeleteSession, hostapi.DeleteSessionRequest{Scope: missing}, meta)
			return he
		}
		_, he, _ := callDaemonRPC[hostapi.SessionView](t, e.cli, tok, hostapi.MethodUpdateSessionUI, hostapi.UpdateSessionUIRequest{Scope: missing, Title: &title}, meta)
		return he
	}
	ids := []string{"delete", "update-ui"}
	for _, id := range ids {
		if he := send(id); p2oCode(he) != hostapi.CodeOutcomeUnknown || len(he.Details) != 0 {
			t.Fatalf("%s with an unwritable rejection = %v, want OUTCOME_UNKNOWN without details", id, he)
		}
		if r, he := e.receipt(t, tok, scope, ns, id); he != nil || r.Phase != hostapi.PhaseAdmitted || r.DispositionRef != "reserved" || r.Error != nil {
			t.Fatalf("%s receipt = %+v %v, want the in-flight reservation", id, r, he)
		}
	}
	if _, he := e.create(t, tok, ws, ns, "blocked"); p2oCode(he) != hostapi.CodeCapacityExceeded || p2oDetailCapacity(he) != "unresolved" {
		t.Fatalf("the unsettled reservations must hold the unresolved budget: %v", he)
	}
	if _, err := db.Exec(`DROP TRIGGER p2fl_block_reject`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	e.stop(t)
	e.start(t)
	e.mustOpen(t, tok, ns, "reopen")
	eng = e.d.Workspaces().Engines()[ws]
	sessions := p2flSessionCount(t, eng)
	for _, id := range ids {
		if r, he := e.receipt(t, tok, scope, ns, id); he != nil || r.Phase != hostapi.PhaseSettled || r.Outcome != hostapi.OutcomeUnknown || r.Error != nil {
			t.Fatalf("%s receipt after restart = %+v %v, want settled outcome unknown", id, r, he)
		}
		if he := send(id); p2oCode(he) != hostapi.CodeOutcomeUnknown {
			t.Fatalf("%s replay after restart = %v, want OUTCOME_UNKNOWN", id, he)
		}
		if a, he := p2oAck(t, e, tok, scope, ns, id); he != nil || !a.Acknowledged || a.Receipt.Outcome != hostapi.OutcomeUnknown {
			t.Fatalf("acknowledge %s = %+v %v", id, a, he)
		}
	}
	if n := p2flSessionCount(t, eng); n != sessions {
		t.Fatalf("a replay executed: %d sessions, want %d", n, sessions)
	}
	if _, he := e.create(t, tok, ws, ns, "after-ack"); he != nil {
		t.Fatalf("admission after the acknowledgements: %v", he)
	}
}

// A clean session.delete and a compacted clean receipt are never "already acknowledged": both are
// refused as not outcome-unknown. A genuinely lost reply is acknowledged once, keeps its recorded
// outcome (succeeded, or unknown), and every later acknowledgement, before or after a restart, is
// the idempotent AlreadyAcknowledged with the same receipt.
func TestP2FinalLifecycleAcknowledgementIsDistinctFromCleanTombstones(t *testing.T) {
	ctx := context.Background()
	var e *p2oEnv
	e = p2oNewEnv(t, p2oRealEngine(&e))
	principal, tok := e.register(t, "p2fl-ack", nil)
	ns := e.handshake(t, tok)
	ws := e.mustOpen(t, tok, ns, "open").Workspace.WorkspaceID
	scope := hostapi.Scope{WorkspaceID: ws}
	eng := e.d.Workspaces().Engines()[ws]

	sess, he := e.create(t, tok, ws, ns, "create-for-delete")
	if he != nil {
		t.Fatal(he)
	}
	if _, he, _ := callDaemonRPC[hostapi.DeleteSessionResult](t, e.cli, tok, hostapi.MethodDeleteSession,
		hostapi.DeleteSessionRequest{Scope: hostapi.Scope{WorkspaceID: ws, SessionID: sess.SessionID}},
		&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "clean-delete"}); he != nil {
		t.Fatal(he)
	}
	if _, he := e.create(t, tok, ws, ns, "clean-create"); he != nil {
		t.Fatal(he)
	}
	next, err := e.d.GlobalReceipts().RotateNamespace(ctx, principal)
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.RetireHostNamespaceIfPresent(ctx, ns, principal, ws); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.CompactRetiredHostReceipts(ctx, 0); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"clean-delete", "clean-create"} {
		if rec, err := eng.GetHostReceipt(ctx, ns, id, principal, ws); err != nil || rec.Phase != session.HostReceiptTombstone || rec.Outcome != "succeeded" || rec.Disposition != "" {
			t.Fatalf("fixture: %s = %+v %v, want a clean succeeded tombstone", id, rec, err)
		}
	}
	notAcknowledgeable := func(when string) {
		t.Helper()
		for _, id := range []string{"clean-delete", "clean-create"} {
			if r, he := e.receipt(t, tok, scope, ns, id); he != nil || r.Outcome != hostapi.OutcomeSucceeded || r.DispositionRef == hostapi.ReceiptDispositionOutcomeUnknownAcknowledged {
				t.Fatalf("%s: %s receipt = %+v %v, want a clean success", when, id, r, he)
			}
			if a, he := p2oAck(t, e, tok, scope, ns, id); p2oCode(he) != hostapi.CodePreconditionFailed || p2oDetailReason(he) != "not_outcome_unknown" {
				t.Fatalf("%s: acknowledging clean %s = %+v %v, want PRECONDITION_FAILED not_outcome_unknown", when, id, a, he)
			}
		}
	}
	notAcknowledgeable("before restart")

	want := map[string]hostapi.Outcome{"lost-success": hostapi.OutcomeSucceeded, "lost-unknown": hostapi.OutcomeUnknown}
	p2flSeedSettled(t, e, eng, principal, ws, next.Namespace, "lost-success", "succeeded")
	p2flSeedSettled(t, e, eng, principal, ws, next.Namespace, "lost-unknown", "")
	acknowledged := map[string]hostapi.CommandReceipt{}
	for id, outcome := range want {
		a, he := p2oAck(t, e, tok, scope, next.Namespace, id)
		if he != nil || !a.Acknowledged || a.AlreadyAcknowledged || a.Receipt.Outcome != outcome || a.Receipt.DispositionRef != hostapi.ReceiptDispositionOutcomeUnknownAcknowledged {
			t.Fatalf("first acknowledgement of %s = %+v %v", id, a, he)
		}
		acknowledged[id] = a.Receipt
	}
	again := func(when string) {
		t.Helper()
		for id, first := range acknowledged {
			a, he := p2oAck(t, e, tok, scope, next.Namespace, id)
			if he != nil || !a.AlreadyAcknowledged || a.Receipt != first {
				t.Fatalf("%s: repeated acknowledgement of %s = %+v %v, want AlreadyAcknowledged %+v", when, id, a, he, first)
			}
			if r, he := e.receipt(t, tok, scope, next.Namespace, id); he != nil || r != first {
				t.Fatalf("%s: %s receipt = %+v %v, want %+v", when, id, r, he, first)
			}
		}
	}
	again("before restart")

	e.stop(t)
	e.start(t)
	e.mustOpen(t, tok, next.Namespace, "reopen")
	again("after restart")
	notAcknowledgeable("after restart")
}

// A retired global namespace without global receipts is pruned under the retired-namespace bound
// while the workspace still holds its receipts, one of them unresolved. Its principal can still read
// them and acknowledge the unresolved one, which restores admission; nothing in the namespace can be
// sent or replayed, and another principal reads nothing.
func TestP2FinalLifecycleWorkspaceHistoryOfPrunedNamespace(t *testing.T) {
	ctx := context.Background()
	var e *p2oEnv
	e = p2oNewEnv(t, p2oRealEngine(&e))
	aID, tokA := e.register(t, "p2fl-hist-a", nil)
	_, tokB := e.register(t, "p2fl-hist-b", nil)
	nsA := e.handshake(t, tokA)
	e.handshake(t, tokB)
	ws := e.mustOpen(t, tokA, nsA, "open").Workspace.WorkspaceID
	scope := hostapi.Scope{WorkspaceID: ws}
	eng := e.d.Workspaces().Engines()[ws]
	eng.SetHostReceiptRetentionPolicy(session.HostReceiptRetentionPolicy{
		MaxActiveReceiptsPerNamespace: 64, MaxRetiredReceipts: 8, MaxRetiredNamespaces: 8,
		MaxUnresolvedPerPrincipal: 1, MaxUnresolvedTotal: 8, MaxTotalReceipts: 128,
	})
	e.d.GlobalReceipts().SetRetentionPolicy(session.HostReceiptRetentionPolicy{
		MaxActiveReceiptsPerNamespace: 64, MaxRetiredReceipts: 8, MaxRetiredNamespaces: 2,
		MaxUnresolvedPerPrincipal: 8, MaxUnresolvedTotal: 16, MaxTotalReceipts: 128,
	})

	old, err := e.d.GlobalReceipts().RotateNamespace(ctx, aID)
	if err != nil {
		t.Fatal(err)
	}
	if _, he := e.create(t, tokA, ws, old.Namespace, "clean"); he != nil {
		t.Fatal(he)
	}
	p2flSeedSettled(t, e, eng, aID, ws, old.Namespace, "unresolved", "")
	current, err := e.d.GlobalReceipts().RotateNamespace(ctx, aID)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		id := fmt.Sprintf("p2fl-churn-%d", i)
		if _, err := e.d.GlobalReceipts().EnsureActiveNamespace(ctx, id); err != nil {
			t.Fatal(err)
		}
		if err := e.d.GlobalReceipts().RetireActiveForPrincipal(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	var rows int
	if err := p2oGlobalDB(t, e.daemonState).QueryRow(`SELECT COUNT(*) FROM host_command_namespaces WHERE namespace = ?`, old.Namespace).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("fixture: the old namespace must be pruned from the control domain (rows=%d err=%v)", rows, err)
	}

	if _, he := e.create(t, tokA, ws, current.Namespace, "blocked"); p2oCode(he) != hostapi.CodeCapacityExceeded || p2oDetailCapacity(he) != "unresolved" {
		t.Fatalf("the unresolved receipt must hold A's budget: %v", he)
	}
	readable := func(when string, wantUnresolved hostapi.CommandReceipt) {
		t.Helper()
		if r, he := e.receipt(t, tokA, scope, old.Namespace, "clean"); he != nil || r.Phase != hostapi.PhaseSettled || r.Outcome != hostapi.OutcomeSucceeded {
			t.Fatalf("%s: clean receipt = %+v %v", when, r, he)
		}
		if r, he := e.receipt(t, tokA, scope, old.Namespace, "unresolved"); he != nil || r != wantUnresolved {
			t.Fatalf("%s: unresolved receipt = %+v %v, want %+v", when, r, he, wantUnresolved)
		}
		if r, he := e.receipt(t, tokB, scope, old.Namespace, "unresolved"); he == nil || r.CommandID != "" {
			t.Fatalf("%s: another principal read %+v", when, r)
		}
	}
	unresolved, he := e.receipt(t, tokA, scope, old.Namespace, "unresolved")
	if he != nil || unresolved.Phase != hostapi.PhaseSettled || unresolved.Outcome != hostapi.OutcomeUnknown || unresolved.DispositionRef != session.HostDispositionOutcomeUnknown {
		t.Fatalf("unresolved receipt = %+v %v", unresolved, he)
	}
	readable("before acknowledgement", unresolved)

	sessions := p2flSessionCount(t, eng)
	for _, id := range []string{"clean", "unresolved", "fresh"} {
		if _, he := e.create(t, tokA, ws, old.Namespace, id); he == nil {
			t.Fatalf("command %s in the pruned namespace was accepted", id)
		}
	}
	if n := p2flSessionCount(t, eng); n != sessions {
		t.Fatalf("a command in the pruned namespace executed: %d sessions, want %d", n, sessions)
	}

	a, he := p2oAck(t, e, tokA, scope, old.Namespace, "unresolved")
	if he != nil || !a.Acknowledged {
		t.Fatalf("acknowledge = %+v %v", a, he)
	}
	if _, he := e.create(t, tokA, ws, current.Namespace, "after-ack"); he != nil {
		t.Fatalf("admission after the acknowledgement: %v", he)
	}
	readable("after acknowledgement", a.Receipt)

	e.stop(t)
	e.start(t)
	e.mustOpen(t, tokA, current.Namespace, "reopen")
	readable("after restart", a.Receipt)
	if again, he := p2oAck(t, e, tokA, scope, old.Namespace, "unresolved"); he != nil || !again.AlreadyAcknowledged || again.Receipt != a.Receipt {
		t.Fatalf("ACK replay after legitimate prune and restart: %+v %v", again, he)
	}
}
