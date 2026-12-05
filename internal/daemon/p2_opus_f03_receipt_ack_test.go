//go:build darwin || linux

package daemon

// P2INC-OPUS-F03 regression: the unresolved-receipt bound has a production release path. The owning
// client acknowledges a reconciled outcome-unknown receipt through execution.receipt.acknowledge
// (Host API 1.3, CapReceiptsAcknowledge, daemon IPC). Acknowledgement never fabricates an outcome,
// never re-executes, never releases cleanup obligations, and stays reachable at full capacity.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

func p2oDialClient(t *testing.T, e *p2oEnv, tok string) *hostclient.Client {
	t.Helper()
	tr, err := hostclient.NewIPCTransport(hostclient.IPCConfig{SocketPath: e.d.Endpoint().SocketPath, Token: tok})
	if err != nil {
		t.Fatal(err)
	}
	c, err := hostclient.Dial(context.Background(), tr, "p2o-ack", "test")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	return c
}

func p2oAck(t *testing.T, e *p2oEnv, tok string, scope hostapi.Scope, ns, id string) (hostapi.AcknowledgeReceiptResult, *hostapi.Error) {
	t.Helper()
	r, he, _ := callDaemonRPC[hostapi.AcknowledgeReceiptResult](t, e.cli, tok, hostapi.MethodAcknowledgeReceipt,
		hostapi.AcknowledgeReceiptRequest{Scope: scope, CommandNamespace: ns, CommandID: id},
		&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: id})
	return r, he
}

func p2oDetailReason(he *hostapi.Error) string {
	if he == nil {
		return ""
	}
	var d struct {
		Reason string `json:"reason"`
	}
	_ = json.Unmarshal(he.Details, &d)
	return d.Reason
}

// Original Opus F-B shape: MaxUnresolvedPerPrincipal=3, three unprovable open failures exhaust the
// principal's budget; the fault clears; acknowledgement through the real hostclient restores
// admission; replay never re-executes; the state survives restart.
func TestP2OpusF03AcknowledgeRestoresGlobalAdmission(t *testing.T) {
	var failOpen atomic.Bool
	var failedCalls atomic.Int64
	var e *p2oEnv
	real := p2oRealEngine(&e)
	e = p2oNewEnv(t, func(ctx context.Context, canonical string) (*runtime.Engine, error) {
		if failOpen.Load() {
			failedCalls.Add(1)
			return nil, errors.New("simulated: engine subsystem failed after start")
		}
		return real(ctx, canonical)
	})
	_, tok := e.register(t, "f03-global", nil)
	pol := session.HostReceiptRetentionPolicy{MaxActiveReceiptsPerNamespace: 16, MaxRetiredReceipts: 8, MaxRetiredNamespaces: 8, MaxUnresolvedPerPrincipal: 3, MaxUnresolvedTotal: 3, MaxTotalReceipts: 64}
	e.d.GlobalReceipts().SetRetentionPolicy(pol)
	ns := e.handshake(t, tok)
	failOpen.Store(true)
	for i := 0; i < 3; i++ {
		if _, he := e.openWS(t, tok, ns, fmt.Sprintf("bad-open-%d", i)); p2oCode(he) != hostapi.CodeOutcomeUnknown {
			t.Fatalf("bad-open-%d = %v", i, he)
		}
	}
	if _, he := e.openWS(t, tok, ns, "bad-open-3"); p2oCode(he) != hostapi.CodeCapacityExceeded || p2oDetailCapacity(he) != "unresolved" {
		t.Fatalf("4th = %v (class %q), want CAPACITY_EXCEEDED/unresolved", he, p2oDetailCapacity(he))
	}
	failOpen.Store(false)
	if _, he := e.openWS(t, tok, ns, "good-open-blocked"); p2oCode(he) != hostapi.CodeCapacityExceeded {
		t.Fatalf("healthy open before acknowledgement = %v, want CAPACITY_EXCEEDED", he)
	}
	// Acknowledge through the production client (command identity derived from the target).
	c := p2oDialClient(t, e, tok)
	if !c.Capability(hostapi.CapReceiptsAcknowledge).Permitted {
		t.Fatalf("capability not reported/permitted: %+v", c.Capability(hostapi.CapReceiptsAcknowledge))
	}
	res, err := c.AcknowledgeReceipt(context.Background(), hostapi.AcknowledgeReceiptRequest{CommandNamespace: ns, CommandID: "bad-open-0"})
	if err != nil || !res.Acknowledged || res.AlreadyAcknowledged {
		t.Fatalf("acknowledge: %+v %v", res, err)
	}
	if res.Receipt.Phase != hostapi.PhaseSettled || res.Receipt.Outcome != hostapi.OutcomeUnknown || res.Receipt.DispositionRef != hostapi.ReceiptDispositionOutcomeUnknownAcknowledged {
		t.Fatalf("acknowledged receipt claims more than an unknown outcome: %+v", res.Receipt)
	}
	// Admission restored for exactly one slot.
	if _, he := e.openWS(t, tok, ns, "good-open"); he != nil {
		t.Fatalf("healthy open after acknowledgement: %v", he)
	}
	// Idempotent.
	res2, err := c.AcknowledgeReceipt(context.Background(), hostapi.AcknowledgeReceiptRequest{CommandNamespace: ns, CommandID: "bad-open-0"})
	if err != nil || res2.Acknowledged || !res2.AlreadyAcknowledged {
		t.Fatalf("re-acknowledge: %+v %v", res2, err)
	}
	// Replaying the acknowledged command never executes it again.
	failedBefore := failedCalls.Load()
	failOpen.Store(true)
	if _, he := e.openWS(t, tok, ns, "bad-open-0"); p2oCode(he) != hostapi.CodeOutcomeUnknown {
		t.Fatalf("replay of acknowledged command = %v, want the fenced OUTCOME_UNKNOWN", he)
	}
	failOpen.Store(false)
	if failedCalls.Load() != failedBefore {
		t.Fatal("acknowledged command executed again on replay")
	}
	// Durable across restart.
	e.stop(t)
	e.start(t)
	e.d.GlobalReceipts().SetRetentionPolicy(pol)
	r, he := e.receipt(t, tok, hostapi.Scope{}, ns, "bad-open-0")
	if he != nil || r.DispositionRef != hostapi.ReceiptDispositionOutcomeUnknownAcknowledged || r.Outcome != hostapi.OutcomeUnknown {
		t.Fatalf("after restart: %+v %v", r, he)
	}
	if r, _ := e.receipt(t, tok, hostapi.Scope{}, ns, "bad-open-1"); r.DispositionRef != session.HostDispositionOutcomeUnknown {
		t.Fatalf("unacknowledged sibling changed: %+v", r)
	}
}

func p2oSeedWorkspaceUnknown(t *testing.T, e *p2oEnv, eng *runtime.Engine, clientID, wsID, ns, id, disposition, phase string) {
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
	rec.Phase, rec.Disposition = phase, disposition
	if err := eng.CommitHostReceipt(ctx, rec); err != nil {
		t.Fatal(err)
	}
}

// Workspace receipts: active and retired namespaces; in-flight, cleanup-pending and clean rows are
// refused; cross-principal and cross-workspace access is refused; the retired fence holds.
func TestP2OpusF03AcknowledgeWorkspaceReceipts(t *testing.T) {
	ctx := context.Background()
	var e *p2oEnv
	e = p2oNewEnv(t, p2oRealEngine(&e))
	aID, tokA := e.register(t, "f03-ws-a", nil)
	_, tokB := e.register(t, "f03-ws-b", nil)
	nsA := e.handshake(t, tokA)
	e.handshake(t, tokB)
	wsID := e.mustOpen(t, tokA, nsA, "open").Workspace.WorkspaceID
	eng := e.d.Workspaces().Engines()[wsID]
	scope := hostapi.Scope{WorkspaceID: wsID}
	p2oSeedWorkspaceUnknown(t, e, eng, aID, wsID, nsA, "unk-active", session.HostDispositionOutcomeUnknown, session.HostReceiptSettled)
	p2oSeedWorkspaceUnknown(t, e, eng, aID, wsID, nsA, "cleanup", session.HostDispositionCleanupPending, session.HostReceiptAdmitted)
	if _, he := e.create(t, tokA, wsID, nsA, "clean"); he != nil {
		t.Fatal(he)
	}
	// Another principal cannot acknowledge, even with the grant.
	if _, he := p2oAck(t, e, tokB, scope, nsA, "unk-active"); p2oCode(he) != hostapi.CodePermissionDenied {
		t.Fatalf("cross-principal = %v", he)
	}
	// Owner acknowledges in the active namespace.
	res, he := p2oAck(t, e, tokA, scope, nsA, "unk-active")
	if he != nil || !res.Acknowledged || res.Receipt.Outcome != hostapi.OutcomeUnknown || res.Receipt.DispositionRef != hostapi.ReceiptDispositionOutcomeUnknownAcknowledged {
		t.Fatalf("active acknowledgement: %+v %v", res, he)
	}
	// Refusals that must not release anything.
	if _, he := p2oAck(t, e, tokA, scope, nsA, "cleanup"); p2oCode(he) != hostapi.CodePreconditionFailed || p2oDetailReason(he) != "cleanup_pending" {
		t.Fatalf("cleanup_pending = %v", he)
	}
	if r, _ := eng.GetHostReceipt(ctx, nsA, "cleanup", aID, wsID); r.Disposition != session.HostDispositionCleanupPending || r.Phase != session.HostReceiptAdmitted {
		t.Fatalf("cleanup obligation released: %+v", r)
	}
	if _, he := p2oAck(t, e, tokA, scope, nsA, "clean"); p2oCode(he) != hostapi.CodePreconditionFailed || p2oDetailReason(he) != "not_outcome_unknown" {
		t.Fatalf("clean settled = %v", he)
	}
	if _, he := p2oAck(t, e, tokA, scope, nsA, "never-sent"); p2oCode(he) != hostapi.CodeNotFound {
		t.Fatalf("unknown command = %v", he)
	}
	// Mismatched command identity is refused before touching the store.
	_, he, _ = callDaemonRPC[hostapi.AcknowledgeReceiptResult](t, e.cli, tokA, hostapi.MethodAcknowledgeReceipt,
		hostapi.AcknowledgeReceiptRequest{Scope: scope, CommandNamespace: nsA, CommandID: "unk-active"},
		&hostapi.IPCCommandMeta{CommandNamespace: nsA, CommandID: "other"})
	if p2oCode(he) != hostapi.CodeInvalidArgument {
		t.Fatalf("identity mismatch = %v", he)
	}
	// Retired namespace: rotate A, then acknowledge an outcome-unknown receipt of the old namespace.
	p2oSeedWorkspaceUnknown(t, e, eng, aID, wsID, nsA, "unk-retired", session.HostDispositionOutcomeUnknown, session.HostReceiptSettled)
	fresh, err := e.d.GlobalReceipts().RotateNamespace(ctx, aID)
	if err != nil {
		t.Fatal(err)
	}
	if _, he := e.create(t, tokA, wsID, fresh.Namespace, "fresh-1"); he != nil {
		t.Fatal(he)
	}
	if _, he := e.create(t, tokA, wsID, nsA, "old-new"); p2oCode(he) != hostapi.CodeReconciliationRequired {
		t.Fatalf("retired fence: %v", he)
	}
	if res, he := p2oAck(t, e, tokA, scope, nsA, "unk-retired"); he != nil || !res.Acknowledged {
		t.Fatalf("retired acknowledgement: %+v %v", res, he)
	}
	if _, he := e.create(t, tokA, wsID, nsA, "old-new-2"); p2oCode(he) != hostapi.CodeReconciliationRequired {
		t.Fatalf("retired fence after acknowledgement: %v", he)
	}
	// Workspace scope binds the receipt domain: the global domain does not hold this receipt.
	if _, he := p2oAck(t, e, tokA, hostapi.Scope{}, nsA, "unk-retired"); p2oCode(he) != hostapi.CodeNotFound {
		t.Fatalf("wrong domain = %v", he)
	}
}

// Grants and revocation: a client without the new grant (an existing registration) cannot
// acknowledge; granting it enables the call; revocation disables it.
func TestP2OpusF03AcknowledgeGrantAndRevocation(t *testing.T) {
	ctx := context.Background()
	var e *p2oEnv
	e = p2oNewEnv(t, p2oRealEngine(&e))
	var legacy []string
	for _, g := range allIPCGrants() {
		if g != hostapi.CapReceiptsAcknowledge {
			legacy = append(legacy, g)
		}
	}
	id, tok := e.register(t, "f03-legacy", legacy)
	ns := e.handshake(t, tok)
	rec := session.HostCommandReceipt{Namespace: ns, CommandID: "g-unk", PrincipalID: id, WorkspaceID: GlobalControlWorkspace, Method: hostapi.MethodConfigPatch, IntentDigest: "sha256:g-unk"}
	if _, _, err := e.d.GlobalReceipts().Reserve(ctx, rec); err != nil {
		t.Fatal(err)
	}
	rec.Phase, rec.Disposition = session.HostReceiptSettled, session.HostDispositionOutcomeUnknown
	if err := e.d.GlobalReceipts().Commit(ctx, rec); err != nil {
		t.Fatal(err)
	}
	if _, he := p2oAck(t, e, tok, hostapi.Scope{}, ns, "g-unk"); p2oCode(he) != hostapi.CodePermissionDenied {
		t.Fatalf("without grant = %v", he)
	}
	if _, err := e.d.Clients().SetGrants(id, allIPCGrants()); err != nil {
		t.Fatal(err)
	}
	if res, he := p2oAck(t, e, tok, hostapi.Scope{}, ns, "g-unk"); he != nil || !res.Acknowledged {
		t.Fatalf("after grant: %+v %v", res, he)
	}
	if err := e.d.Clients().Revoke(id); err != nil {
		t.Fatal(err)
	}
	if _, he := p2oAck(t, e, tok, hostapi.Scope{}, ns, "g-unk"); p2oCode(he) != hostapi.CodeNotAuthenticated {
		t.Fatalf("after revocation = %v", he)
	}
}

// Concurrent acknowledgements converge to exactly one recording; a failing acknowledgement
// transaction changes nothing and the call can be repeated.
func TestP2OpusF03AcknowledgeConcurrencyAndTransactionFailure(t *testing.T) {
	ctx := context.Background()
	var e *p2oEnv
	e = p2oNewEnv(t, p2oRealEngine(&e))
	id, tok := e.register(t, "f03-conc", nil)
	ns := e.handshake(t, tok)
	for _, cid := range []string{"c-unk", "f-unk"} {
		rec := session.HostCommandReceipt{Namespace: ns, CommandID: cid, PrincipalID: id, WorkspaceID: GlobalControlWorkspace, Method: hostapi.MethodConfigPatch, IntentDigest: "sha256:" + cid}
		if _, _, err := e.d.GlobalReceipts().Reserve(ctx, rec); err != nil {
			t.Fatal(err)
		}
		rec.Phase, rec.Outcome, rec.Disposition = session.HostReceiptSettled, "succeeded", session.HostDispositionOutcomeUnknown
		if err := e.d.GlobalReceipts().Commit(ctx, rec); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	var recorded, already atomic.Int32
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, he := p2oAck(t, e, tok, hostapi.Scope{}, ns, "c-unk")
			switch {
			case he != nil:
				t.Errorf("concurrent ack: %v", he)
			case res.Acknowledged:
				recorded.Add(1)
			case res.AlreadyAcknowledged:
				already.Add(1)
			}
		}()
	}
	wg.Wait()
	if recorded.Load() != 1 || already.Load() != 7 {
		t.Fatalf("recorded=%d already=%d, want 1/7", recorded.Load(), already.Load())
	}
	// A reply-lost success keeps its known outcome after acknowledgement (never downgraded/upgraded).
	if r, _ := e.d.GlobalReceipts().Get(ctx, ns, "c-unk", id); r.Disposition != "" {
		t.Fatalf("acknowledged reply-lost success = %+v", r)
	} else if original, ok := session.AcknowledgedOutcome(r); !ok || original != "succeeded" {
		t.Fatalf("acknowledged reply-lost success = %+v", r)
	}
	db := p2oGlobalDB(t, e.daemonState)
	if _, err := db.Exec(`CREATE TRIGGER f03_block_ack BEFORE UPDATE ON host_command_receipts
		WHEN NEW.phase = 'tombstone' BEGIN SELECT RAISE(ABORT, 'injected acknowledgement failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, he := p2oAck(t, e, tok, hostapi.Scope{}, ns, "f-unk"); p2oCode(he) != hostapi.CodeInternal {
		t.Fatalf("failing transaction = %v, want INTERNAL", he)
	}
	if r, _ := e.d.GlobalReceipts().Get(ctx, ns, "f-unk", id); r.Disposition != session.HostDispositionOutcomeUnknown || r.Phase != session.HostReceiptSettled {
		t.Fatalf("failed acknowledgement changed the receipt: %+v", r)
	}
	if _, err := db.Exec(`DROP TRIGGER f03_block_ack`); err != nil {
		t.Fatal(err)
	}
	if res, he := p2oAck(t, e, tok, hostapi.Scope{}, ns, "f-unk"); he != nil || !res.Acknowledged {
		t.Fatalf("retry after transaction failure: %+v %v", res, he)
	}
}
