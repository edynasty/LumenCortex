//go:build darwin || linux

package daemon

// P2INC-OPUS-F06 re-verification against the SOL-P2-INC-03 fix (no production change in this
// round). The original Opus probe opened the exclusive daemon-startup store twice, which is no
// longer any production path: the CLI revoke uses OpenGlobalReceiptStoreForAdmin and the daemon uses
// the startup opener only after AcquireInstance. These tests exercise the production paths.

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

// Store level, exactly the N2 sequence but through the CLI's admin opener.
func TestP2OpusF06AdminRevokeKeepsOtherPrincipalsInFlightTruth(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "state")
	daemonStore, err := OpenGlobalReceiptStore(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer daemonStore.Close()
	ns, err := daemonStore.EnsureActiveNamespace(ctx, "victim")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := daemonStore.EnsureActiveNamespace(ctx, "revoked"); err != nil {
		t.Fatal(err)
	}
	mk := func(id string) session.HostCommandReceipt {
		return session.HostCommandReceipt{Namespace: ns.Namespace, CommandID: id, PrincipalID: "victim", WorkspaceID: GlobalControlWorkspace, Method: hostapi.MethodConfigPatch, IntentDigest: "sha256:" + id}
	}
	for _, id := range []string{"inflight-reject", "inflight-success", "inflight-admitted"} {
		if _, _, err := daemonStore.Reserve(ctx, mk(id)); err != nil {
			t.Fatal(err)
		}
	}
	adm := mk("inflight-admitted")
	adm.Phase = session.HostReceiptAdmitted
	if err := daemonStore.Commit(ctx, adm); err != nil {
		t.Fatal(err)
	}
	// What `lcx-go daemon client revoke` does while the daemon runs.
	cli, err := OpenGlobalReceiptStoreForAdmin(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := cli.RetireActiveForPrincipal(ctx, "revoked"); err != nil {
		t.Fatal(err)
	}
	_ = cli.Close()
	for id, want := range map[string]string{"inflight-reject": session.HostReceiptReserved, "inflight-success": session.HostReceiptReserved, "inflight-admitted": session.HostReceiptAdmitted} {
		if r, _ := daemonStore.Get(ctx, ns.Namespace, id, "victim"); r.Phase != want || r.Disposition != "" {
			t.Fatalf("%s rewritten by admin revoke: %+v", id, r)
		}
	}
	rej := mk("inflight-reject")
	rej.Phase, rej.ErrorJSON = session.HostReceiptRejected, `{"code":"INVALID_ARGUMENT","message":"x","retry":"never"}`
	if err := daemonStore.Commit(ctx, rej); err != nil {
		t.Fatal(err)
	}
	ok := mk("inflight-success")
	ok.Phase, ok.Outcome, ok.ResultJSON = session.HostReceiptSettled, "succeeded", `{"ok":true}`
	if err := daemonStore.Commit(ctx, ok); err != nil {
		t.Fatal(err)
	}
	if r, _ := daemonStore.Get(ctx, ns.Namespace, "inflight-reject", "victim"); r.Phase != session.HostReceiptRejected || r.Disposition != "" {
		t.Fatalf("rejected settlement lost: %+v", r)
	}
	if r, _ := daemonStore.Get(ctx, ns.Namespace, "inflight-success", "victim"); r.Phase != session.HostReceiptSettled || r.Outcome != "succeeded" || r.Disposition != "" {
		t.Fatalf("succeeded settlement degraded: %+v", r)
	}
	// Genuine crash orphan recovery still happens at daemon startup (exclusive opener).
	if _, _, err := daemonStore.Reserve(ctx, mk("crash-orphan")); err != nil {
		t.Fatal(err)
	}
	_ = daemonStore.Close()
	reopened, err := OpenGlobalReceiptStore(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if r, _ := reopened.Get(ctx, ns.Namespace, "crash-orphan", "victim"); r.Phase != session.HostReceiptSettled || r.Disposition != session.HostDispositionOutcomeUnknown {
		t.Fatalf("startup orphan recovery skipped: %+v", r)
	}
	if r, _ := reopened.Get(ctx, ns.Namespace, "inflight-success", "victim"); r.Disposition != "" {
		t.Fatalf("startup recovery rewrote a settled receipt: %+v", r)
	}
}

// Daemon level: online revocation of client A while client B has a global command in flight; B's
// reply and its persisted receipt agree for both a success and a pre-effect rejection.
func TestP2OpusF06OnlineRevokeWhileOtherClientInFlight(t *testing.T) {
	var e *p2oEnv
	gate := make(chan struct{})
	entered := make(chan struct{}, 2)
	var refuse bool
	real := p2oRealEngine(&e)
	e = p2oNewEnv(t, func(ctx context.Context, canonical string) (*runtime.Engine, error) {
		entered <- struct{}{}
		<-gate
		if refuse {
			return nil, fmt.Errorf("open: %w", runtime.ErrDatabaseInUse)
		}
		return real(ctx, canonical)
	})
	aID, tokA := e.register(t, "f06-a", nil)
	cID, _ := e.register(t, "f06-c", nil)
	_, tokB := e.register(t, "f06-b", nil)
	e.handshake(t, tokA)
	nsB := e.handshake(t, tokB)
	// run starts B's command, revokes another client while B's command is inside its effect, then lets
	// B's command finish.
	run := func(id, revoke string) *hostapi.Error {
		done := make(chan *hostapi.Error, 1)
		go func() { _, he := e.openWS(t, tokB, nsB, id); done <- he }()
		<-entered
		if err := e.d.Clients().Revoke(revoke); err != nil {
			t.Fatal(err)
		}
		gate <- struct{}{}
		select {
		case he := <-done:
			return he
		case <-time.After(15 * time.Second):
			t.Fatal("B's command did not finish")
			return nil
		}
	}
	refuse = true
	if he := run("b-reject", aID); p2oCode(he) != hostapi.CodeUnavailable {
		t.Fatalf("B pre-effect refusal across A's revocation = %v", he)
	}
	if r, he := e.receipt(t, tokB, hostapi.Scope{}, nsB, "b-reject"); he != nil || r.Phase != hostapi.PhaseRejected || r.Error == nil || r.Error.Code != hostapi.CodeUnavailable {
		t.Fatalf("B rejected receipt = %+v %v", r, he)
	}
	refuse = false
	if he := run("b-ok", cID); he != nil {
		t.Fatalf("B success across C's revocation = %v", he)
	}
	if r, he := e.receipt(t, tokB, hostapi.Scope{}, nsB, "b-ok"); he != nil || r.Phase != hostapi.PhaseSettled || r.Outcome != hostapi.OutcomeSucceeded || r.DispositionRef != "" {
		t.Fatalf("B success receipt = %+v %v", r, he)
	}
	if _, he := e.openWS(t, tokA, nsB, "a-after"); p2oCode(he) != hostapi.CodeNotAuthenticated {
		t.Fatalf("revoked A = %v", he)
	}
}
