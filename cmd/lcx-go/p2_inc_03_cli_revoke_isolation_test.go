//go:build darwin || linux

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/daemon"
	"github.com/edynasty/LumenCortex/internal/session"
)

// TestReviewCLIRevokePreservesOtherInFlightReceipt preserves Sol's exact SOL-P2-INC-03 reproducer:
// invoking the real CLI revoke subprocess for principal A MUST retire A without replacement while
// leaving principal B's live in-flight 'reserved' row untouched in global_receipts.db.
func TestReviewCLIRevokePreservesOtherInFlightReceipt(t *testing.T) {
	if base := os.Getenv("LC_REVIEW_CLI_REVOKE_FIXTURE"); base != "" {
		if err := runDaemonClient([]string{"revoke", "--profile", "review", "--runtime-dir", filepath.Join(base, "run"), "--state-dir", filepath.Join(base, "state"), "cli-review-stop"}); err != nil {
			t.Fatal(err)
		}
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	base := t.TempDir()
	state := filepath.Join(base, "state")
	clients, err := daemon.OpenClientStore(state, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"cli-review-stop", "cli-review-keep"} {
		if _, _, err := clients.Register(daemon.RegisterOptions{ClientID: id, PrincipalName: "review fixture", WorkspaceScopes: []string{"*"}}); err != nil {
			t.Fatal(err)
		}
	}
	g, err := daemon.OpenGlobalReceiptStore(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	stopping, err := g.EnsureActiveNamespace(ctx, "cli-review-stop")
	if err != nil {
		t.Fatal(err)
	}
	ongoing, err := g.EnsureActiveNamespace(ctx, "cli-review-keep")
	if err != nil {
		t.Fatal(err)
	}
	row := session.HostCommandReceipt{
		Namespace:    ongoing.Namespace,
		CommandID:    "ordinary-in-flight",
		PrincipalID:  ongoing.PrincipalID,
		WorkspaceID:  daemon.GlobalControlWorkspace,
		Method:       hostapi.MethodWorkspaceOpen,
		IntentDigest: "fixture",
	}
	if _, created, err := g.Reserve(ctx, row); !created || err != nil {
		t.Fatalf("seed live reservation: created=%t err=%v", created, err)
	}
	p := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestReviewCLIRevokePreservesOtherInFlightReceipt$")
	p.Env = append(os.Environ(), "LC_REVIEW_CLI_REVOKE_FIXTURE="+base)
	if out, err := p.CombinedOutput(); err != nil {
		t.Fatalf("revoke subprocess: %v: %s", err, out)
	}
	status, current, err := g.LookupNamespace(ctx, stopping.Namespace, stopping.PrincipalID)
	if err != nil || status != session.HostNamespaceRetired || current != "" {
		t.Fatalf("revoked namespace: status=%q replacement=%q err=%v", status, current, err)
	}
	actual, err := g.Get(ctx, row.Namespace, row.CommandID, row.PrincipalID)
	if err != nil || actual.Phase != session.HostReceiptReserved || actual.Disposition != "" {
		t.Fatalf("revoking one principal must not run orphan recovery against another live reservation: phase=%s disposition=%s err=%v", actual.Phase, actual.Disposition, err)
	}
}

// TestP2Inc03CLIRevokeCrossClientIsolationConcurrentSettleAndDaemonStartupRecovery verifies all
// SOL-P2-INC-03 invariants on real persistent SQLite storage:
//  1. Revoking client A retires A with no authority revival while leaving client B's in-flight
//     reserved, admitted, and retired settled receipts completely untouched and settleable.
//  2. Concurrent cross-process CLI revocations alongside active client B reserve/commit operations
//     never corrupt B's receipts or mislabel B as outcome_unknown.
//  3. Exclusive Daemon startup (OpenGlobalReceiptStore) STILL reconciles genuine crash-orphaned
//     'reserved' rows cleanly.
func TestP2Inc03CLIRevokeCrossClientIsolationConcurrentSettleAndDaemonStartupRecovery(t *testing.T) {
	if base := os.Getenv("LC_INC03_CLI_REVOKE_BASE"); base != "" {
		target := os.Getenv("LC_INC03_CLI_REVOKE_TARGET")
		if err := runDaemonClient([]string{"revoke", "--profile", "inc03", "--runtime-dir", filepath.Join(base, "run"), "--state-dir", filepath.Join(base, "state"), target}); err != nil {
			t.Fatal(err)
		}
		return
	}

	t.Run("ClientBInFlightAndSettledReceiptsUnaffectedAndStillSettleable", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		base := t.TempDir()
		state := filepath.Join(base, "state")

		clients, err := daemon.OpenClientStore(state, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{"client-a", "client-b"} {
			if _, _, err := clients.Register(daemon.RegisterOptions{
				ClientID:        id,
				PrincipalName:   id,
				Grants:          []string{hostapi.CapDaemonAdmin, hostapi.CapConfiguration},
				WorkspaceScopes: []string{"*"},
			}); err != nil {
				t.Fatal(err)
			}
		}

		g, err := daemon.OpenGlobalReceiptStore(ctx, state)
		if err != nil {
			t.Fatal(err)
		}
		defer g.Close()

		nsA, err := g.EnsureActiveNamespace(ctx, "client-a")
		if err != nil {
			t.Fatal(err)
		}
		// Give client-b one retired settled receipt, one active reserved row, and one active admitted row.
		nsBHist, err := g.EnsureActiveNamespace(ctx, "client-b")
		if err != nil {
			t.Fatal(err)
		}
		bHist := session.HostCommandReceipt{
			Namespace:    nsBHist.Namespace,
			CommandID:    "b-hist-settled",
			PrincipalID:  "client-b",
			WorkspaceID:  daemon.GlobalControlWorkspace,
			Method:       hostapi.MethodConfigPatch,
			IntentDigest: "sha256:b-hist",
			Phase:        session.HostReceiptSettled,
			Outcome:      "succeeded",
			ResultJSON:   `{"ok":true}`,
		}
		if _, created, err := g.Reserve(ctx, bHist); !created || err != nil {
			t.Fatalf("seed bHist: created=%v err=%v", created, err)
		}
		if err := g.Commit(ctx, bHist); err != nil {
			t.Fatal(err)
		}
		nsB, err := g.RotateNamespace(ctx, "client-b")
		if err != nil {
			t.Fatal(err)
		}

		bReserved := session.HostCommandReceipt{
			Namespace:    nsB.Namespace,
			CommandID:    "b-inflight-reserved",
			PrincipalID:  "client-b",
			WorkspaceID:  daemon.GlobalControlWorkspace,
			Method:       hostapi.MethodWorkspaceOpen,
			IntentDigest: "sha256:b-reserved",
		}
		if _, created, err := g.Reserve(ctx, bReserved); !created || err != nil {
			t.Fatalf("seed bReserved: created=%v err=%v", created, err)
		}

		bAdmitted := session.HostCommandReceipt{
			Namespace:    nsB.Namespace,
			CommandID:    "b-inflight-admitted",
			PrincipalID:  "client-b",
			WorkspaceID:  daemon.GlobalControlWorkspace,
			Method:       hostapi.MethodConfigPatch,
			IntentDigest: "sha256:b-admitted",
			Phase:        session.HostReceiptAdmitted,
		}
		if _, created, err := g.Reserve(ctx, bAdmitted); !created || err != nil {
			t.Fatalf("seed bAdmitted: created=%v err=%v", created, err)
		}
		if err := g.Commit(ctx, bAdmitted); err != nil {
			t.Fatal(err)
		}

		// Execute real CLI revoke subprocess for client-a.
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestP2Inc03CLIRevokeCrossClientIsolationConcurrentSettleAndDaemonStartupRecovery$")
		cmd.Env = append(os.Environ(), "LC_INC03_CLI_REVOKE_BASE="+base, "LC_INC03_CLI_REVOKE_TARGET=client-a")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("CLI revoke client-a failed: %v: %s", err, out)
		}

		// 1. Client A must be retired with no replacement and no authority revival.
		if err := clients.SyncFromDisk(); err != nil {
			t.Fatal(err)
		}
		if clients.IsActive("client-a") {
			t.Fatal("client-a still active after CLI revoke")
		}
		stA, curA, err := g.LookupNamespace(ctx, nsA.Namespace, "client-a")
		if err != nil || stA != session.HostNamespaceRetired || curA != "" {
			t.Fatalf("client-a namespace after revoke: status=%q cur=%q err=%v", stA, curA, err)
		}
		if _, _, err := g.Reserve(ctx, session.HostCommandReceipt{
			Namespace:    nsA.Namespace,
			CommandID:    "a-revive-attempt",
			PrincipalID:  "client-a",
			WorkspaceID:  daemon.GlobalControlWorkspace,
			Method:       hostapi.MethodConfigPatch,
			IntentDigest: "sha256:a-revive",
		}); !errors.Is(err, session.ErrHostNamespaceUnknown) {
			t.Fatalf("revoked client-a namespace accepted new command: %v", err)
		}

		// 2. Client B's namespace, reserved row, admitted row, and retired settled row MUST all be untouched.
		stB, curB, err := g.LookupNamespace(ctx, nsB.Namespace, "client-b")
		if err != nil || stB != session.HostNamespaceActive || curB != nsB.Namespace {
			t.Fatalf("client-b active namespace altered: status=%q cur=%q err=%v", stB, curB, err)
		}
		gotRes, err := g.Get(ctx, bReserved.Namespace, bReserved.CommandID, "client-b")
		if err != nil || gotRes.Phase != session.HostReceiptReserved || gotRes.Disposition != "" || gotRes.Outcome != "" {
			t.Fatalf("client-b reserved row polluted: %+v err=%v", gotRes, err)
		}
		gotAdm, err := g.Get(ctx, bAdmitted.Namespace, bAdmitted.CommandID, "client-b")
		if err != nil || gotAdm.Phase != session.HostReceiptAdmitted || gotAdm.Disposition != "" {
			t.Fatalf("client-b admitted row polluted: %+v err=%v", gotAdm, err)
		}
		gotHist, err := g.Get(ctx, bHist.Namespace, bHist.CommandID, "client-b")
		if err != nil || gotHist.Phase != session.HostReceiptSettled || gotHist.Outcome != "succeeded" {
			t.Fatalf("client-b historical receipt polluted: %+v err=%v", gotHist, err)
		}

		// 3. Client B MUST still be able to settle its in-flight reservation normally!
		bSettled := bReserved
		bSettled.Phase = session.HostReceiptSettled
		bSettled.Outcome = "succeeded"
		bSettled.ResultJSON = `{"workspaceId":"ws-ok"}`
		if err := g.Commit(ctx, bSettled); err != nil {
			t.Fatalf("client-b settle after client-a revoke failed: %v", err)
		}
		gotDone, err := g.Get(ctx, bReserved.Namespace, bReserved.CommandID, "client-b")
		if err != nil || gotDone.Phase != session.HostReceiptSettled || gotDone.Outcome != "succeeded" || gotDone.Disposition != "" {
			t.Fatalf("client-b final settled receipt wrong: %+v err=%v", gotDone, err)
		}
	})

	t.Run("ConcurrentCLIRevokesAndClientBReserveCommitAndTrueOrphanStartupRecovery", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		base := t.TempDir()
		state := filepath.Join(base, "state")

		clients, err := daemon.OpenClientStore(state, nil)
		if err != nil {
			t.Fatal(err)
		}
		revokeTargets := []string{"rev-1", "rev-2", "rev-3", "rev-4"}
		for _, id := range append([]string{"client-b"}, revokeTargets...) {
			if _, _, err := clients.Register(daemon.RegisterOptions{
				ClientID:        id,
				PrincipalName:   id,
				WorkspaceScopes: []string{"*"},
			}); err != nil {
				t.Fatal(err)
			}
		}

		g, err := daemon.OpenGlobalReceiptStore(ctx, state)
		if err != nil {
			t.Fatal(err)
		}
		nsB, err := g.EnsureActiveNamespace(ctx, "client-b")
		if err != nil {
			t.Fatal(err)
		}
		targetNS := make(map[string]string, len(revokeTargets))
		for _, id := range revokeTargets {
			ns, err := g.EnsureActiveNamespace(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			targetNS[id] = ns.Namespace
		}

		// Run concurrent CLI revoke subprocesses while client-b repeatedly reserves, holds briefly,
		// verifies still 'reserved', and settles to 'succeeded'.
		var wg sync.WaitGroup
		errCh := make(chan error, len(revokeTargets)+1)

		for _, id := range revokeTargets {
			wg.Add(1)
			go func(target string) {
				defer wg.Done()
				cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestP2Inc03CLIRevokeCrossClientIsolationConcurrentSettleAndDaemonStartupRecovery$")
				cmd.Env = append(os.Environ(), "LC_INC03_CLI_REVOKE_BASE="+base, "LC_INC03_CLI_REVOKE_TARGET="+target)
				if out, err := cmd.CombinedOutput(); err != nil {
					errCh <- fmt.Errorf("CLI revoke %s: %v: %s", target, err, out)
				}
			}(id)
		}

		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 12; i++ {
				rec := session.HostCommandReceipt{
					Namespace:    nsB.Namespace,
					CommandID:    fmt.Sprintf("b-conc-%d", i),
					PrincipalID:  "client-b",
					WorkspaceID:  daemon.GlobalControlWorkspace,
					Method:       hostapi.MethodConfigPatch,
					IntentDigest: fmt.Sprintf("sha256:b-conc-%d", i),
				}
				if _, created, err := g.Reserve(ctx, rec); err != nil || !created {
					errCh <- fmt.Errorf("client-b reserve %d: created=%v err=%v", i, created, err)
					return
				}
				time.Sleep(15 * time.Millisecond)
				mid, err := g.Get(ctx, rec.Namespace, rec.CommandID, "client-b")
				if err != nil || mid.Phase != session.HostReceiptReserved || mid.Disposition != "" {
					errCh <- fmt.Errorf("client-b in-flight %d polluted during concurrent revokes: %+v err=%v", i, mid, err)
					return
				}
				rec.Phase = session.HostReceiptSettled
				rec.Outcome = "succeeded"
				rec.ResultJSON = `{"ok":true}`
				if err := g.Commit(ctx, rec); err != nil {
					errCh <- fmt.Errorf("client-b commit %d: %v", i, err)
					return
				}
			}
		}()

		wg.Wait()
		close(errCh)
		for e := range errCh {
			if e != nil {
				t.Fatal(e)
			}
		}

		// Verify all revoked targets are retired with no replacement.
		for _, id := range revokeTargets {
			st, cur, err := g.LookupNamespace(ctx, targetNS[id], id)
			if err != nil || st != session.HostNamespaceRetired || cur != "" {
				t.Fatalf("revoked %s: status=%q cur=%q err=%v", id, st, cur, err)
			}
		}

		// Now seed a genuine crash-orphaned 'reserved' row for client-b, close store (simulating daemon
		// death), and reopen via exclusive daemon startup (OpenGlobalReceiptStore): genuine orphan MUST
		// still be reconciled to settled/outcome_unknown!
		orphan := session.HostCommandReceipt{
			Namespace:    nsB.Namespace,
			CommandID:    "b-real-crash-orphan",
			PrincipalID:  "client-b",
			WorkspaceID:  daemon.GlobalControlWorkspace,
			Method:       hostapi.MethodConfigPatch,
			IntentDigest: "sha256:b-orphan",
		}
		if _, created, err := g.Reserve(ctx, orphan); !created || err != nil {
			t.Fatalf("seed orphan: created=%v err=%v", created, err)
		}
		if err := g.Close(); err != nil {
			t.Fatal(err)
		}

		reopened, err := daemon.OpenGlobalReceiptStore(ctx, state)
		if err != nil {
			t.Fatal(err)
		}
		defer reopened.Close()
		gotOrphan, err := reopened.Get(ctx, orphan.Namespace, orphan.CommandID, "client-b")
		if err != nil || gotOrphan.Phase != session.HostReceiptSettled || gotOrphan.Disposition != session.HostDispositionOutcomeUnknown {
			t.Fatalf("exclusive daemon startup failed to reconcile genuine orphan: %+v err=%v", gotOrphan, err)
		}
	})
}
