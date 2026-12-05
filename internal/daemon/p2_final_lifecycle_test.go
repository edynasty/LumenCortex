//go:build darwin || linux

package daemon

// Regressions for HP-P2 Final Lifecycle Consolidation: Core-owned verification of global
// cleanup_pending receipts (SOL-P2-CONS-01 / NEON-P2-CONSOL-04) and exclusive ownership of the
// persistent daemon state directory (SOL-P2-CONS-E01). Identifiers are prefixed p2fl.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/mcp"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
)

// p2flPolicy leaves room for exactly one unresolved command store-wide, so a single protected
// receipt blocks every principal and its release is observable as renewed admission.
var p2flPolicy = session.HostReceiptRetentionPolicy{
	MaxActiveReceiptsPerNamespace: 32, MaxRetiredReceipts: 8, MaxRetiredNamespaces: 8,
	MaxUnresolvedPerPrincipal: 1, MaxUnresolvedTotal: 1, MaxTotalReceipts: 64,
}

func p2flEnv(t *testing.T) *p2oEnv {
	t.Helper()
	var e *p2oEnv
	e = p2oNewEnv(t, p2oRealEngine(&e))
	e.stop(t)
	e.cleanupRetry = 20 * time.Millisecond
	e.start(t)
	e.d.GlobalReceipts().SetRetentionPolicy(p2flPolicy)
	return e
}

// p2flJobsFault makes the Engine's job inventory unreadable (a transient pre-teardown failure:
// Shutdown refuses before it starts the teardown) and returns the function that clears it.
func p2flJobsFault(t *testing.T, eng *runtime.Engine) func() {
	t.Helper()
	db, err := sql.Open("sqlite3", eng.Health().Database+"?_busy_timeout=5000")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(`ALTER TABLE jobs RENAME TO p2fl_jobs`); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			if _, err := db.Exec(`ALTER TABLE p2fl_jobs RENAME TO jobs`); err != nil {
				t.Error(err)
			}
		})
	}
}

func p2flClose(t *testing.T, e *p2oEnv, tok, ns, wsID, id string) (hostapi.WorkspaceCloseResult, *hostapi.Error) {
	t.Helper()
	out, he, _ := callDaemonRPC[hostapi.WorkspaceCloseResult](t, e.cli, tok, hostapi.MethodWorkspaceClose,
		hostapi.WorkspaceCloseRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, Confirm: true},
		&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: id})
	return out, he
}

func p2flGlobal(t *testing.T, d *Daemon, ns, id, principal string) session.HostCommandReceipt {
	t.Helper()
	rec, err := d.GlobalReceipts().Get(context.Background(), ns, id, principal)
	if err != nil {
		t.Fatalf("global receipt %s/%s: %v", ns, id, err)
	}
	return rec
}

func p2flObligations(t *testing.T, d *Daemon) []CleanupObligation {
	t.Helper()
	obs, err := d.GlobalReceipts().CleanupObligations(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return obs
}

// p2flAwaitDisposition polls the durable receipt until its disposition is want.
func p2flAwaitDisposition(t *testing.T, d *Daemon, ns, id, principal, want string) session.HostCommandReceipt {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		rec := p2flGlobal(t, d, ns, id, principal)
		if rec.Disposition == want {
			return rec
		}
		if time.Now().After(deadline) {
			t.Fatalf("receipt %s disposition = %q, want %q (obligations %+v)", id, rec.Disposition, want, p2flObligations(t, d))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// p2flAssertProtected checks that the receipt still holds the cleanup obligation: it stays
// cleanup_pending, a generic acknowledgement cannot lift it, and it keeps the only unresolved slot.
func p2flAssertProtected(t *testing.T, e *p2oEnv, tok, ns, id, principal, peerTok, peerNS, attempt string) {
	t.Helper()
	if rec := p2flGlobal(t, e.d, ns, id, principal); rec.Disposition != session.HostDispositionCleanupPending || rec.Phase != session.HostReceiptSettled {
		t.Fatalf("%s: receipt must stay settled/cleanup_pending while the cleanup is unverified: %+v", attempt, rec)
	}
	if _, he := p2oAck(t, e, tok, hostapi.Scope{}, ns, id); p2oCode(he) != hostapi.CodePreconditionFailed || p2oDetailReason(he) != "cleanup_pending" {
		t.Fatalf("%s: a generic acknowledgement must not lift a cleanup obligation: %v", attempt, he)
	}
	if _, he := e.openWS(t, peerTok, peerNS, attempt); p2oCode(he) != hostapi.CodeCapacityExceeded || p2oDetailCapacity(he) != "unresolved" {
		t.Fatalf("%s: the unverified obligation must keep its unresolved slot: %v", attempt, he)
	}
}

// SOL-P2-CONS-01: a workspace.close whose teardown fails before it starts keeps a Core-owned
// obligation; Core keeps retrying the teardown, and once it completes it releases the receipt,
// preserving the recorded outcome and result, and admission recovers for every principal.
func TestP2FinalLifecycleCloseCleanupVerifiedInProcess(t *testing.T) {
	ctx := context.Background()
	e := p2flEnv(t)
	ownerID, tok := e.register(t, "p2fl-owner", nil)
	_, peer := e.register(t, "p2fl-peer", nil)
	ns := e.handshake(t, tok)
	peerNS := e.handshake(t, peer)

	ws := e.mustOpen(t, tok, ns, "open").Workspace.WorkspaceID
	eng := e.d.Workspaces().Engines()[ws]
	t.Cleanup(func() { _ = eng.Close() })
	clearFault := p2flJobsFault(t, eng)
	defer clearFault()

	out, he := p2flClose(t, e, tok, ns, ws, "close")
	if he != nil || out.Closed || !out.Unconfirmed || out.State != hostapi.WorkspaceStateClosed {
		t.Fatalf("close with an unreadable job inventory must report an unconfirmed teardown: %+v %v", out, he)
	}
	obs := p2flObligations(t, e.d)
	if len(obs) != 1 || obs[0].Namespace != ns || obs[0].CommandID != "close" || obs[0].StateDir != eng.StateInfo().Path || obs[0].OwnerPID != os.Getpid() {
		t.Fatalf("close must record one obligation for the detached Engine: %+v", obs)
	}
	original := p2flGlobal(t, e.d, ns, "close", ownerID)
	if original.Outcome != "succeeded" || original.ResultJSON == "" {
		t.Fatalf("the close effect is durable and its result recorded: %+v", original)
	}

	// While the fault holds, Core retries many times (20ms base) and never releases the receipt;
	// neither maintenance, rotation nor a replay of the command releases it.
	time.Sleep(300 * time.Millisecond)
	p2flAssertProtected(t, e, tok, ns, "close", ownerID, peer, peerNS, "while-faulted")
	if _, err := e.d.GlobalReceipts().Maintain(ctx); err != nil {
		t.Fatal(err)
	}
	if _, he := p2flClose(t, e, tok, ns, ws, "close"); p2oCode(he) != hostapi.CodeOutcomeUnknown {
		t.Fatalf("replaying a cleanup_pending close must answer OUTCOME_UNKNOWN, got %v", he)
	}
	p2flAssertProtected(t, e, tok, ns, "close", ownerID, peer, peerNS, "after-maintain")

	// The fault clears: Core's next attempt completes the teardown, verifies it and releases.
	clearFault()
	released := p2flAwaitDisposition(t, e.d, ns, "close", ownerID, "")
	if released.Phase != original.Phase || released.Outcome != original.Outcome || released.ResultJSON != original.ResultJSON ||
		released.IntentDigest != original.IntentDigest || released.Method != original.Method || released.PrincipalID != original.PrincipalID {
		t.Fatalf("release changed more than the disposition:\noriginal %+v\nreleased %+v", original, released)
	}
	if obs := p2flObligations(t, e.d); len(obs) != 0 {
		t.Fatalf("a verified obligation must be discharged: %+v", obs)
	}
	if got, err := eng.Shutdown(ctx, runtime.ShutdownOptions{Confirm: true}); err != nil || got.State != runtime.ShutdownClosed {
		t.Fatalf("Core reported the teardown verified, but the Engine is not closed: %+v %v", got, err)
	}

	// A clean receipt has nothing to acknowledge; its replay returns the recorded result.
	if _, he := p2oAck(t, e, tok, hostapi.Scope{}, ns, "close"); p2oDetailReason(he) != "not_outcome_unknown" {
		t.Fatalf("a released clean receipt is not an acknowledged unknown: %v", he)
	}
	replay, he := p2flClose(t, e, tok, ns, ws, "close")
	if he != nil || replay.Closed || !replay.Unconfirmed || replay.WorkspaceID != ws {
		t.Fatalf("replay must return the recorded result: %+v %v", replay, he)
	}
	if _, he := e.openWS(t, peer, peerNS, "peer-after-release"); he != nil {
		t.Fatalf("admission must recover after the verified release: %v", he)
	}
}

// SOL-P2-CONS-01: a cleanup that is still unverified when the daemon restarts in the same process
// stays protected: the owning process is alive, so the restart rule cannot verify it, and the
// stray Engine finishing later in this process is not evidence the new daemon can observe.
func TestP2FinalLifecycleUnverifiedCleanupSurvivesSameProcessRestart(t *testing.T) {
	ctx := context.Background()
	e := p2flEnv(t)
	ownerID, tok := e.register(t, "p2fl-owner", nil)
	_, peer := e.register(t, "p2fl-peer", nil)
	ns := e.handshake(t, tok)

	ws := e.mustOpen(t, tok, ns, "open").Workspace.WorkspaceID
	eng := e.d.Workspaces().Engines()[ws]
	t.Cleanup(func() { _ = eng.Close() })
	clearFault := p2flJobsFault(t, eng)
	defer clearFault()
	if out, he := p2flClose(t, e, tok, ns, ws, "close"); he != nil || !out.Unconfirmed {
		t.Fatalf("unconfirmed close: %+v %v", out, he)
	}

	e.stop(t)
	e.start(t)
	e.d.GlobalReceipts().SetRetentionPolicy(p2flPolicy)
	peerNS := e.handshake(t, peer)
	time.Sleep(150 * time.Millisecond)
	p2flAssertProtected(t, e, tok, ns, "close", ownerID, peer, peerNS, "after-restart")

	clearFault()
	if got, err := eng.Shutdown(ctx, runtime.ShutdownOptions{Confirm: true}); err != nil || got.State != runtime.ShutdownClosed {
		t.Fatalf("stray Engine teardown: %+v %v", got, err)
	}
	time.Sleep(150 * time.Millisecond)
	p2flAssertProtected(t, e, tok, ns, "close", ownerID, peer, peerNS, "after-stray-teardown")
	if obs := p2flObligations(t, e.d); len(obs) != 1 || obs[0].OwnerPID != os.Getpid() {
		t.Fatalf("the obligation of a live owner stays recorded: %+v", obs)
	}
}

// NEON-P2-CONSOL-04 (mcp.config.update leg, no genuine obligation): an Engine without a global MCP
// layer never ran a global server, so a global document it cannot apply leaves nothing running to
// clean up. The update settles clean and takes no unresolved slot.
func TestP2FinalLifecycleMCPUpdateWithoutGlobalLayerSettlesClean(t *testing.T) {
	e := p2flEnv(t)
	ownerID, tok := e.register(t, "p2fl-owner", nil)
	ns := e.handshake(t, tok)

	home, xdg := os.Getenv("HOME"), os.Getenv("XDG_CONFIG_HOME")
	t.Setenv("HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	ws := e.mustOpen(t, tok, ns, "open").Workspace.WorkspaceID
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	eng := e.d.Workspaces().Engines()[ws]
	if err := eng.ReloadMCPConfig(mcp.ScopeGlobal, nil); !errors.Is(err, mcp.ErrScopeUnavailable) {
		t.Fatalf("fixture: the Engine must have no global layer: %v", err)
	}

	cur, he, _ := callDaemonRPC[hostapi.MCPConfigView](t, e.cli, tok, hostapi.MethodMCPConfigGet,
		hostapi.MCPConfigGetRequest{ScopeKind: hostapi.ConfigScopeGlobal}, nil)
	if he != nil {
		t.Fatal(he)
	}
	upd, he, _ := callDaemonRPC[hostapi.MCPConfigView](t, e.cli, tok, hostapi.MethodMCPConfigUpdate, hostapi.MCPConfigUpdateRequest{
		ScopeKind: hostapi.ConfigScopeGlobal, ExpectedDigest: cur.Digest,
		Servers: json.RawMessage(`{"p2fl":{"command":"echo","args":["ok"]}}`),
	}, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "mcp-upd"})
	if he != nil || upd.Digest == "" || upd.Digest == cur.Digest {
		t.Fatalf("the document is committed and reported: %+v %v", upd, he)
	}
	if rec := p2flGlobal(t, e.d, ns, "mcp-upd", ownerID); rec.Disposition != "" || rec.Outcome != "succeeded" || rec.ResultJSON == "" {
		t.Fatalf("nothing to clean up: the update settles clean: %+v", rec)
	}
	if obs := p2flObligations(t, e.d); len(obs) != 0 {
		t.Fatalf("no obligation: %+v", obs)
	}
	if out, he := p2flClose(t, e, tok, ns, ws, "close"); he != nil || !out.Closed {
		t.Fatalf("the only unresolved slot stays free: %+v %v", out, he)
	}
}

// SOL-P2-CONS-01 (an obligation on an Engine that stays in the pool, the shape mcp.config.update
// records for an Engine that refuses a reload): the Engine keeps serving, so nothing is verified
// while its workspace stays open; the confirmed close is the verified teardown that releases it.
func TestP2FinalLifecycleInPoolObligationReleasedByVerifiedClose(t *testing.T) {
	ctx := context.Background()
	e := p2flEnv(t)
	// The close that verifies the obligation needs an admission slot of its own.
	e.d.GlobalReceipts().SetRetentionPolicy(session.HostReceiptRetentionPolicy{
		MaxActiveReceiptsPerNamespace: 32, MaxRetiredReceipts: 8, MaxRetiredNamespaces: 8,
		MaxUnresolvedPerPrincipal: 2, MaxUnresolvedTotal: 2, MaxTotalReceipts: 64,
	})
	ownerID, tok := e.register(t, "p2fl-owner", nil)
	ns := e.handshake(t, tok)
	ws := e.mustOpen(t, tok, ns, "open").Workspace.WorkspaceID
	eng := e.d.Workspaces().Engines()[ws]
	client, err := e.d.Clients().Authenticate(tok)
	if err != nil {
		t.Fatal(err)
	}
	req := hostapi.IPCRequest{Params: json.RawMessage(`{}`), Command: &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "in-pool"}}
	if _, _, err := e.d.RunGlobalDurable(ctx, client, hostapi.MethodMCPConfigUpdate, req, "sha256:in-pool", func(effect *GlobalEffect) (any, error) {
		effect.MarkInProgress()
		effect.markCleanupPending(e.d.cleanup, eng)
		return map[string]bool{"applied": false}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if obs := p2flObligations(t, e.d); len(obs) != 1 || obs[0].CommandID != "in-pool" || obs[0].StateDir != eng.StateInfo().Path {
		t.Fatalf("one obligation for the pooled Engine: %+v", obs)
	}
	original := p2flGlobal(t, e.d, ns, "in-pool", ownerID)

	time.Sleep(200 * time.Millisecond)
	if rec := p2flGlobal(t, e.d, ns, "in-pool", ownerID); rec.Disposition != session.HostDispositionCleanupPending {
		t.Fatalf("a pooled Engine is never verified while it serves: %+v", rec)
	}
	if _, he := p2oAck(t, e, tok, hostapi.Scope{}, ns, "in-pool"); p2oDetailReason(he) != "cleanup_pending" {
		t.Fatalf("a generic acknowledgement must not lift the obligation: %v", he)
	}
	if got := eng.ResourceInventory(ctx); got.HasActiveExecutionWork() {
		t.Fatalf("fixture must be idle: %+v", got)
	}

	if out, he := p2flClose(t, e, tok, ns, ws, "close"); he != nil || !out.Closed {
		t.Fatalf("confirmed close: %+v %v", out, he)
	}
	released := p2flAwaitDisposition(t, e.d, ns, "in-pool", ownerID, "")
	if released.ResultJSON != original.ResultJSON || released.Outcome != original.Outcome || released.Phase != original.Phase {
		t.Fatalf("release changed the recorded outcome:\noriginal %+v\nreleased %+v", original, released)
	}
	if obs := p2flObligations(t, e.d); len(obs) != 0 {
		t.Fatalf("discharged: %+v", obs)
	}
}

// Concurrent unverified closes in several workspaces, with faults clearing concurrently while the
// tracker runs: every obligation is discharged exactly once and nothing else changes (-race).
func TestP2FinalLifecycleConcurrentCleanupsDischargeIndependently(t *testing.T) {
	e := p2flEnv(t)
	e.d.GlobalReceipts().SetRetentionPolicy(session.HostReceiptRetentionPolicy{
		MaxActiveReceiptsPerNamespace: 64, MaxRetiredReceipts: 8, MaxRetiredNamespaces: 8,
		MaxUnresolvedPerPrincipal: 8, MaxUnresolvedTotal: 8, MaxTotalReceipts: 128,
	})
	ownerID, tok := e.register(t, "p2fl-owner", nil)
	ns := e.handshake(t, tok)

	const n = 4
	wsIDs := make([]string, n)
	clears := make([]func(), n)
	for i := range n {
		dir := filepath.Join(e.base, fmt.Sprintf("ws-%d", i))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		v, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, e.cli, tok, hostapi.MethodWorkspaceOpen, hostapi.WorkspaceOpenRequest{Path: dir},
			&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: fmt.Sprintf("open-%d", i)})
		if he != nil {
			t.Fatal(he)
		}
		wsIDs[i] = v.Workspace.WorkspaceID
		eng := e.d.Workspaces().Engines()[wsIDs[i]]
		t.Cleanup(func() { _ = eng.Close() })
		clears[i] = p2flJobsFault(t, eng)
	}
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if out, he := p2flClose(t, e, tok, ns, wsIDs[i], fmt.Sprintf("close-%d", i)); he != nil || !out.Unconfirmed {
				t.Errorf("close %d: %+v %v", i, out, he)
			}
			clears[i]()
		}()
	}
	wg.Wait()
	for i := range n {
		p2flAwaitDisposition(t, e.d, ns, fmt.Sprintf("close-%d", i), ownerID, "")
	}
	if obs := p2flObligations(t, e.d); len(obs) != 0 {
		t.Fatalf("all obligations discharged: %+v", obs)
	}
}

// Legacy rows: a cleanup_pending global receipt written before obligations were recorded has no
// obligation row. It stays protected while the daemon that found it runs, and the next exclusive
// daemon startup releases it: clean when its result was recorded, outcome_unknown (which only an
// explicit acknowledgement settles) when it was not.
func TestP2FinalLifecycleUntrackedCleanupReleasedAtExclusiveStartup(t *testing.T) {
	e := p2flEnv(t)
	e.d.GlobalReceipts().SetRetentionPolicy(session.HostReceiptRetentionPolicy{
		MaxActiveReceiptsPerNamespace: 32, MaxRetiredReceipts: 8, MaxRetiredNamespaces: 8,
		MaxUnresolvedPerPrincipal: 2, MaxUnresolvedTotal: 2, MaxTotalReceipts: 64,
	})
	ownerID, tok := e.register(t, "p2fl-owner", nil)
	ns := e.handshake(t, tok)
	for i := range 2 {
		ws := e.mustOpen(t, tok, ns, fmt.Sprintf("open-%d", i)).Workspace.WorkspaceID
		if out, he := p2flClose(t, e, tok, ns, ws, fmt.Sprintf("close-%d", i)); he != nil || !out.Closed {
			t.Fatalf("clean close %d: %+v %v", i, out, he)
		}
	}
	raw := p2oGlobalDB(t, e.daemonState)
	if _, err := raw.Exec(`UPDATE host_command_receipts SET disposition = 'cleanup_pending' WHERE command_id IN ('close-0', 'close-1')`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`UPDATE host_command_receipts SET result_json = NULL WHERE command_id = 'close-1'`); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	for _, id := range []string{"close-0", "close-1"} {
		if rec := p2flGlobal(t, e.d, ns, id, ownerID); rec.Disposition != session.HostDispositionCleanupPending {
			t.Fatalf("a running daemon never releases an untracked row: %+v", rec)
		}
	}
	if _, he := e.openWS(t, tok, ns, "blocked"); p2oDetailCapacity(he) != "unresolved" {
		t.Fatalf("untracked rows hold their slots: %v", he)
	}

	e.stop(t)
	e.start(t)
	e.d.GlobalReceipts().SetRetentionPolicy(p2flPolicy)
	clean := p2flGlobal(t, e.d, ns, "close-0", ownerID)
	unknown := p2flGlobal(t, e.d, ns, "close-1", ownerID)
	if clean.Disposition != "" || clean.ResultJSON == "" || clean.Outcome != "succeeded" {
		t.Fatalf("an untracked row with a recorded result is released clean: %+v", clean)
	}
	if unknown.Disposition != session.HostDispositionOutcomeUnknown || unknown.Outcome != "succeeded" {
		t.Fatalf("an untracked row without a result is released as outcome_unknown: %+v", unknown)
	}
	if _, he := p2oAck(t, e, tok, hostapi.Scope{}, ns, "close-0"); p2oDetailReason(he) != "not_outcome_unknown" {
		t.Fatalf("a clean release is not acknowledgeable: %v", he)
	}
	ns2 := e.handshake(t, tok)
	if _, he := e.openWS(t, tok, ns2, "still-blocked"); p2oDetailCapacity(he) != "unresolved" {
		t.Fatalf("the unknown outcome still holds its slot until acknowledged: %v", he)
	}
	if res, he := p2oAck(t, e, tok, hostapi.Scope{}, ns, "close-1"); he != nil || !res.Acknowledged {
		t.Fatalf("an explicit acknowledgement settles the unknown outcome: %+v %v", res, he)
	}
	if _, he := e.openWS(t, tok, ns2, "after-ack"); he != nil {
		t.Fatalf("admission after acknowledgement: %v", he)
	}
}

// Store contract: a cleanup_pending receipt is committed only together with its obligations, the
// last discharge releases it, and discharging is idempotent.
func TestP2FinalLifecycleStoreObligationContract(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	g, err := OpenGlobalReceiptStore(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	ns, err := g.EnsureActiveNamespace(ctx, "p-1")
	if err != nil {
		t.Fatal(err)
	}
	reserve := func(id string) session.HostCommandReceipt {
		rec := session.HostCommandReceipt{Namespace: ns.Namespace, CommandID: id, PrincipalID: "p-1", WorkspaceID: GlobalControlWorkspace,
			Method: hostapi.MethodWorkspaceClose, IntentDigest: "sha256:" + id}
		if _, _, err := g.Reserve(ctx, rec); err != nil {
			t.Fatal(err)
		}
		rec.Phase, rec.Outcome = session.HostReceiptSettled, "succeeded"
		return rec
	}

	pending := reserve("pending")
	pending.Disposition = session.HostDispositionCleanupPending
	pending.ResultJSON = `{"ok":true}`
	if err := g.Commit(ctx, pending); err == nil {
		t.Fatal("a cleanup_pending receipt without obligations must be refused")
	}
	clean := reserve("clean")
	if err := g.Commit(ctx, clean, "/state/a"); err == nil {
		t.Fatal("obligations on a receipt that is not cleanup_pending must be refused")
	}
	for _, id := range []string{"pending", "clean"} {
		if rec, err := g.Get(ctx, ns.Namespace, id, "p-1"); err != nil || rec.Phase != session.HostReceiptReserved {
			t.Fatalf("a refused commit leaves the reservation untouched: %+v %v", rec, err)
		}
	}

	if err := g.Commit(ctx, pending, "/state/a", "/state/b"); err != nil {
		t.Fatal(err)
	}
	noResult := reserve("no-result")
	noResult.Disposition = session.HostDispositionCleanupPending
	if err := g.Commit(ctx, noResult, "/state/a"); err != nil {
		t.Fatal(err)
	}
	if obs, err := g.CleanupObligations(ctx); err != nil || len(obs) != 3 {
		t.Fatalf("obligations: %+v %v", obs, err)
	}
	if released, err := g.DischargeCleanup(ctx, ns.Namespace, "pending", "/state/other"); err != nil || released {
		t.Fatalf("an unrecorded state dir discharges nothing: %v %v", released, err)
	}
	if released, err := g.DischargeCleanup(ctx, ns.Namespace, "pending", "/state/a"); err != nil || released {
		t.Fatalf("one of two obligations: %v %v", released, err)
	}
	if rec, _ := g.Get(ctx, ns.Namespace, "pending", "p-1"); rec.Disposition != session.HostDispositionCleanupPending {
		t.Fatalf("a receipt with an open obligation stays protected: %+v", rec)
	}
	if released, err := g.DischargeCleanup(ctx, ns.Namespace, "pending", "/state/b"); err != nil || !released {
		t.Fatalf("the last obligation releases the receipt: %v %v", released, err)
	}
	if released, err := g.DischargeCleanup(ctx, ns.Namespace, "pending", "/state/b"); err != nil || released {
		t.Fatalf("discharge is idempotent: %v %v", released, err)
	}
	if rec, _ := g.Get(ctx, ns.Namespace, "pending", "p-1"); rec.Disposition != "" || rec.ResultJSON != `{"ok":true}` || rec.Outcome != "succeeded" {
		t.Fatalf("released with a result: %+v", rec)
	}
	if released, err := g.DischargeCleanup(ctx, ns.Namespace, "no-result", "/state/a"); err != nil || !released {
		t.Fatalf("discharge without a result: %v %v", released, err)
	}
	if rec, _ := g.Get(ctx, ns.Namespace, "no-result", "p-1"); rec.Disposition != session.HostDispositionOutcomeUnknown || rec.Outcome != "succeeded" {
		t.Fatalf("a receipt whose result was never recorded is released as outcome_unknown: %+v", rec)
	}
}

// SOL-P2-CONS-E01: a daemon owns its persistent state directory independently of its runtime
// directory. A second daemon on another runtime directory is refused before it touches the state
// (no orphan recovery, no endpoint), the non-owning admin opener still works and runs no recovery,
// and the next owner after the first stops does run recovery.
func TestP2FinalLifecycleStateDirOwnershipIsExclusive(t *testing.T) {
	ctx := context.Background()
	var e *p2oEnv
	e = p2oNewEnv(t, p2oRealEngine(&e))
	ownerID, tok := e.register(t, "p2fl-owner", nil)
	ns := e.handshake(t, tok)
	inflight := session.HostCommandReceipt{Namespace: ns, CommandID: "in-flight", PrincipalID: ownerID, WorkspaceID: GlobalControlWorkspace,
		Method: hostapi.MethodConfigPatch, IntentDigest: "sha256:in-flight"}
	if _, _, err := e.d.GlobalReceipts().Reserve(ctx, inflight); err != nil {
		t.Fatal(err)
	}

	otherRuntime := filepath.Join(e.base, "run-other")
	cfg := Config{
		Profile: "p2fl-other", RuntimeDir: otherRuntime, StateDir: e.daemonState,
		ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) { return e.qp, nil },
	}
	if d2, err := Start(cfg); !errors.Is(err, ErrDaemonStateInUse) {
		if d2 != nil {
			_ = d2.Shutdown(ctx)
		}
		t.Fatalf("a second daemon on the same state directory must be refused: %v", err)
	}
	if _, err := os.Stat(filepath.Join(otherRuntime, endpointFileName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the refused daemon must not publish an endpoint: %v", err)
	}
	if rec := p2flGlobal(t, e.d, ns, "in-flight", ownerID); rec.Phase != session.HostReceiptReserved {
		t.Fatalf("the refused daemon must not recover the live daemon's in-flight work: %+v", rec)
	}

	admin, err := OpenGlobalReceiptStoreForAdmin(ctx, e.daemonState)
	if err != nil {
		t.Fatalf("the non-owning admin opener works while the daemon runs: %v", err)
	}
	if err := admin.Close(); err != nil {
		t.Fatal(err)
	}
	if rec := p2flGlobal(t, e.d, ns, "in-flight", ownerID); rec.Phase != session.HostReceiptReserved {
		t.Fatalf("the admin opener runs no store-wide recovery: %+v", rec)
	}
	health, he, _ := callDaemonRPC[hostapi.DaemonHealthView](t, e.cli, tok, hostapi.MethodDaemonHealth, hostapi.DaemonHealthRequest{}, nil)
	if he != nil || health.ServerInstanceID != e.d.Endpoint().ServerInstanceID {
		t.Fatalf("the owning daemon is unaffected: %+v %v", health, he)
	}

	e.stop(t)
	d2, err := Start(cfg)
	if err != nil {
		t.Fatalf("the next owner starts once the first released the state: %v", err)
	}
	defer d2.Shutdown(ctx)
	rec, err := d2.GlobalReceipts().Get(ctx, ns, "in-flight", ownerID)
	if err != nil || rec.Phase != session.HostReceiptSettled || rec.Disposition != session.HostDispositionOutcomeUnknown {
		t.Fatalf("the owning daemon recovers the orphaned reservation: %+v %v", rec, err)
	}
	if _, err := os.Stat(filepath.Join(e.daemonState, daemonStateLockID+".lock")); err != nil {
		t.Fatalf("state ownership lock file: %v", err)
	}
}

// Real processes: a daemon child holds an unverified workspace.close obligation and owns the state.
// A second daemon process on another runtime directory is refused. After the owner is SIGKILLed,
// the kernel releases its ownership, and the next daemon (on the other runtime directory) proves
// the restart rule: the owning process is gone, so the obligation is discharged at startup and
// admission recovers, without any acknowledgement.
func TestP2FinalLifecycleRealProcessCrashReleasesObligationAndOwnership(t *testing.T) {
	ctx := context.Background()
	base, rtDir, stDir, wsDir := setupFIEnv(t)
	ownerID, tok := registerFIClient(t, stDir, "p2fl-owner")
	_, peer := registerFIClient(t, stDir, "p2fl-peer")

	p1 := spawnFIDaemon(t, base, rtDir, stDir)
	cli := newDurableUnixClient(p1.socketPath)
	hs, he, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok, hostapi.MethodHandshake,
		hostapi.HandshakeRequest{ClientName: "p2fl", HostAPI: "1.3"}, nil)
	if he != nil {
		t.Fatal(he)
	}
	ns := hs.CommandNamespace
	openV, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: wsDir}, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "open"})
	if he != nil {
		t.Fatal(he)
	}
	wsID := openV.Workspace.WorkspaceID

	var dbFile string
	_ = filepath.Walk(filepath.Join(base, "home", "xdg-state", "lumencortex", "workspaces"), func(p string, info os.FileInfo, err error) error {
		if err == nil && info != nil && info.Name() == "lumencortex.db" {
			dbFile = p
		}
		return nil
	})
	if dbFile == "" {
		t.Fatal("workspace database not found")
	}
	raw, err := sql.Open("sqlite3", "file:"+filepath.ToSlash(dbFile)+"?_busy_timeout=5000")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec(`ALTER TABLE jobs RENAME TO p2fl_jobs`); err != nil {
		t.Fatal(err)
	}
	out, he, _ := callDaemonRPC[hostapi.WorkspaceCloseResult](t, cli, tok, hostapi.MethodWorkspaceClose,
		hostapi.WorkspaceCloseRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, Confirm: true},
		&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "close"})
	if he != nil || !out.Unconfirmed {
		t.Fatalf("unconfirmed close in the child: %+v %v", out, he)
	}
	r, he, _ := callDaemonRPC[hostapi.CommandReceipt](t, cli, tok, hostapi.MethodCommandReceipt,
		hostapi.ReceiptRequest{CommandNamespace: ns, CommandID: "close"}, nil)
	if he != nil || r.DispositionRef != session.HostDispositionCleanupPending {
		t.Fatalf("child receipt: %+v %v", r, he)
	}

	rtOther := filepath.Join(base, "run-other")
	if err := os.MkdirAll(rtOther, 0o700); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	second := exec.Command(exe, "-test.run=^TestFIHelperDaemonProcess$")
	second.Env = append(os.Environ(), "LCX_FI_DAEMON_HELPER=1", "LCX_FI_PROFILE=fi-p2",
		"LCX_FI_RUNTIME_DIR="+rtOther, "LCX_FI_STATE_DIR="+stDir)
	if out2, err2 := second.CombinedOutput(); err2 == nil || !strings.Contains(string(out2), ErrDaemonStateInUse.Error()) {
		t.Fatalf("a second daemon process on the owned state must be refused: err=%v out=%s", err2, out2)
	}

	p1.killSIGKILL(t)
	if _, err := raw.Exec(`ALTER TABLE p2fl_jobs RENAME TO jobs`); err != nil {
		t.Fatal(err)
	}

	d2, err := Start(Config{
		Profile: "fi-p2", RuntimeDir: rtOther, StateDir: stDir,
		ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) { return &fiHelperProvider{}, nil },
	})
	if err != nil {
		t.Fatalf("the next daemon starts after the owner crashed: %v", err)
	}
	defer d2.Shutdown(ctx)
	rec, err := d2.GlobalReceipts().Get(ctx, ns, "close", ownerID)
	if err != nil || rec.Disposition != "" || rec.Phase != session.HostReceiptSettled || rec.Outcome != "succeeded" || rec.ResultJSON == "" {
		t.Fatalf("the crashed owner's obligation is discharged at startup: %+v %v", rec, err)
	}
	if obs, err := d2.GlobalReceipts().CleanupObligations(ctx); err != nil || len(obs) != 0 {
		t.Fatalf("no obligation left: %+v %v", obs, err)
	}
	d2.GlobalReceipts().SetRetentionPolicy(p2flPolicy)
	cli2 := newDurableUnixClient(d2.Endpoint().SocketPath)
	phs, he, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli2, peer, hostapi.MethodHandshake,
		hostapi.HandshakeRequest{ClientName: "p2fl-peer", HostAPI: "1.3"}, nil)
	if he != nil {
		t.Fatal(he)
	}
	if _, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli2, peer, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: wsDir}, &hostapi.IPCCommandMeta{CommandNamespace: phs.CommandNamespace, CommandID: "peer-open"}); he != nil {
		t.Fatalf("admission after the restart release: %v", he)
	}
}
