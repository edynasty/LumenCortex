package host_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/editing"
)

func runGitHostTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestP3BHostAPI14NegotiationAndLegacyCompatibility(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, nil, harnessOptions{})

	// 1.0, 1.1, 1.2, 1.3 handshakes must hide CapFilesWriteLease & CapGitDiffPair, keep CapFilesWriteCAS
	// reported as Supported=false with the frozen reason, and reject all 5 v1.4 methods with NOT_SUPPORTED.
	for _, offer := range []string{"1.0", "1.1", "1.2", "1.3"} {
		t.Run("legacy-"+offer, func(t *testing.T) {
			srv := h.newTransport(t)
			raw, _ := json.Marshal(hostapi.HandshakeRequest{ClientName: "legacy", HostAPI: offer})
			out, err := srv.Call(ctx, hostapi.MethodHandshake, raw)
			if err != nil {
				t.Fatalf("handshake %s: %v", offer, err)
			}
			var hs hostapi.HandshakeResponse
			if err := json.Unmarshal(out, &hs); err != nil {
				t.Fatal(err)
			}
			var sawCAS bool
			for _, c := range hs.Capabilities {
				if hostapi.IsV14AddedCapability(c.Name) {
					t.Fatalf("offer %s leaked v1.4 capability %s", offer, c.Name)
				}
				if c.Name == hostapi.CapFilesWriteCAS {
					sawCAS = true
					if c.Supported || c.Available || c.Permitted || c.Reason != "not in Host API v1 (CORE-REQ-02 writes are not implemented in Core)" {
						t.Fatalf("offer %s CapFilesWriteCAS = %+v, want frozen unsupported", offer, c)
					}
				}
			}
			if !sawCAS {
				t.Fatalf("offer %s missing CapFilesWriteCAS unsupported entry", offer)
			}

			wsScope := hostapi.Scope{WorkspaceID: hs.Workspace.WorkspaceID}
			for method, body := range map[string]any{
				hostapi.MethodWriteFileLeaseAcquire: hostapi.WriteFileLeaseAcquireRequest{Scope: wsScope, Path: "a.txt"},
				hostapi.MethodWriteFileCAS:          hostapi.WriteFileCASRequest{Scope: wsScope, Path: "a.txt", Content: "x", CreateIfMissing: true},
				hostapi.MethodGitDiffPair:           hostapi.GitDiffPairRequest{Scope: wsScope, Path: "a.txt", Mode: hostapi.GitDiffPairUnstaged},
			} {
				b, _ := json.Marshal(body)
				if _, err := srv.Call(ctx, method, b); codeOf(t, err) != hostapi.CodeNotSupported {
					t.Fatalf("offer %s method %s: got %v, want NOT_SUPPORTED", offer, method, err)
				}
			}

			srv2 := h.newTransport(t)
			reqRaw, _ := json.Marshal(hostapi.HandshakeRequest{
				ClientName:           "legacy",
				HostAPI:              offer,
				RequiredCapabilities: []string{hostapi.CapGitDiffPair},
			})
			if _, err := srv2.Call(ctx, hostapi.MethodHandshake, reqRaw); codeOf(t, err) != hostapi.CodeNotSupported {
				t.Fatalf("offer %s requiring CapGitDiffPair: got %v, want NOT_SUPPORTED", offer, err)
			}
		})
	}

	// 1.4 enforces separate grants for CapFilesWriteLease, CapFilesWriteCAS, and CapGitDiffPair,
	// plus immediate refusal after SetGrants revocation.
	t.Run("v1.4-separate-grants-and-revocation", func(t *testing.T) {
		hLeaseOnly := newHarness(t, nil, harnessOptions{
			grants: []string{hostapi.CapWorkspace, hostapi.CapFilesRead, hostapi.CapFilesWriteLease},
		})
		if !hLeaseOnly.client.Capability(hostapi.CapFilesWriteLease).Usable() {
			t.Fatal("CapFilesWriteLease should be usable when granted")
		}
		if hLeaseOnly.client.Capability(hostapi.CapFilesWriteCAS).Permitted {
			t.Fatal("CapFilesWriteCAS must not be permitted without its own grant")
		}
		if hLeaseOnly.client.Capability(hostapi.CapGitDiffPair).Permitted {
			t.Fatal("CapGitDiffPair must not be permitted without its own grant")
		}
		lease, err := hLeaseOnly.client.AcquireWriteFileLease(ctx, hostapi.WriteFileLeaseAcquireRequest{
			Scope: hLeaseOnly.client.Workspace(),
			Path:  "granted.txt",
		})
		if err != nil {
			t.Fatalf("lease acquire with grant failed: %v", err)
		}
		writeRaw, _ := json.Marshal(hostapi.WriteFileCASRequest{
			Scope:           hLeaseOnly.client.Workspace(),
			Path:            "granted.txt",
			Content:         "hi\n",
			CreateIfMissing: true,
			LeaseID:         lease.LeaseID,
		})
		if _, err := hLeaseOnly.server.Call(ctx, hostapi.MethodWriteFileCAS, writeRaw); codeOf(t, err) != hostapi.CodePermissionDenied {
			t.Fatalf("ungranted files.writeCas: got %v, want PERMISSION_DENIED", err)
		}
		hLeaseOnly.server.SetGrants([]string{hostapi.CapWorkspace})
		renewRaw, _ := json.Marshal(hostapi.WriteFileLeaseRenewRequest{
			Scope:   hLeaseOnly.client.Workspace(),
			LeaseID: lease.LeaseID,
		})
		if _, err := hLeaseOnly.server.Call(ctx, hostapi.MethodWriteFileLeaseRenew, renewRaw); codeOf(t, err) != hostapi.CodePermissionDenied {
			t.Fatalf("revoked CapFilesWriteLease renew: got %v, want PERMISSION_DENIED", err)
		}
	})
}

func TestP3BHostClientWP5AndWP7EndToEnd(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, nil, harnessOptions{git: true})
	ws := h.workspace

	if err := os.WriteFile(filepath.Join(ws, "doc.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitHostTest(t, ws, "add", "doc.txt")
	runGitHostTest(t, ws, "commit", "-m", "add doc")

	read1, err := h.client.ReadFile(ctx, hostapi.ReadFileRequest{Scope: h.client.Workspace(), Path: "doc.txt"})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := h.client.AcquireWriteFileLease(ctx, hostapi.WriteFileLeaseAcquireRequest{
		Scope:      h.client.Workspace(),
		Path:       "doc.txt",
		TTLSeconds: 60,
	})
	if err != nil {
		t.Fatalf("acquire lease: %v", err)
	}
	renewed, err := h.client.RenewWriteFileLease(ctx, hostapi.WriteFileLeaseRenewRequest{
		Scope:      h.client.Workspace(),
		LeaseID:    lease.LeaseID,
		TTLSeconds: 120,
	})
	if err != nil || renewed.LeaseID != lease.LeaseID {
		t.Fatalf("renew lease: %+v err=%v", renewed, err)
	}
	bom := true
	written, err := h.client.WriteFileCAS(ctx, hostapi.WriteFileCASRequest{
		Scope:            h.client.Workspace(),
		Path:             "doc.txt",
		Content:          "v2\nline2\n",
		ExpectedRevision: read1.Revision,
		LeaseID:          lease.LeaseID,
		BOM:              &bom,
		EOL:              "crlf",
	})
	if err != nil {
		t.Fatalf("writeCas: %v", err)
	}
	if written.PreviousRevision != read1.Revision || !written.BOM || written.EOL != "crlf" || !written.Changed {
		t.Fatalf("unexpected write result: %+v", written)
	}

	// Typed stale conflict details.
	_, staleErr := h.client.WriteFileCAS(ctx, hostapi.WriteFileCASRequest{
		Scope:            h.client.Workspace(),
		Path:             "doc.txt",
		Content:          "v3\n",
		ExpectedRevision: read1.Revision,
		LeaseID:          lease.LeaseID,
	})
	he, ok := hostapi.AsError(staleErr)
	if !ok || he.Code != hostapi.CodePreconditionFailed {
		t.Fatalf("stale write: got %v, want PRECONDITION_FAILED", staleErr)
	}
	var details hostapi.FileWriteConflictDetails
	if err := json.Unmarshal(he.Details, &details); err != nil {
		t.Fatalf("unmarshal conflict details: %v", err)
	}
	if details.Reason != hostapi.FileWriteConflictStaleRevision || details.CurrentRevision != written.Revision || details.ExpectedRevision != read1.Revision {
		t.Fatalf("unexpected conflict details: %+v", details)
	}

	// WP7 read-only GitDiffPair observes exact HEAD ("v1\n") vs Worktree ("v2\r\nline2\r\n", BOM=true, Revision==written.Revision).
	pair, err := h.client.GitDiffPair(ctx, hostapi.GitDiffPairRequest{
		Scope: h.client.Workspace(),
		Path:  "doc.txt",
		Mode:  hostapi.GitDiffPairHeadToWorktree,
	})
	if err != nil {
		t.Fatalf("git.diff.pair: %v", err)
	}
	if pair.Status != "modified" || pair.Left.Content != "v1\n" || pair.Right.Content != "v2\r\nline2\r\n" || !pair.Right.BOM || pair.Right.Revision != written.Revision {
		t.Fatalf("unexpected diff pair: %+v", pair)
	}

	// Release lease (idempotent).
	rel1, err := h.client.ReleaseWriteFileLease(ctx, hostapi.WriteFileLeaseReleaseRequest{
		Scope:   h.client.Workspace(),
		LeaseID: lease.LeaseID,
	})
	if err != nil || !rel1.Released {
		t.Fatalf("release1: %+v err=%v", rel1, err)
	}
	rel2, err := h.client.ReleaseWriteFileLease(ctx, hostapi.WriteFileLeaseReleaseRequest{
		Scope:   h.client.Workspace(),
		LeaseID: lease.LeaseID,
	})
	if err != nil || rel2.Released {
		t.Fatalf("release2: %+v err=%v", rel2, err)
	}
}

func TestP3BDurableReceiptReplayAndPreEffectRejectionOnIPC(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, nil, harnessOptions{})
	if err := os.WriteFile(filepath.Join(h.workspace, "durable.txt"), []byte("v0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	v0 := editing.RevOf([]byte("v0\n"))

	facade, err := host.NewWorkspaceFacade(host.FacadeConfig{
		Engine:     h.engine,
		Supervisor: h.supervisor,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer facade.Close()
	ns, err := h.engine.EnsureActiveHostNamespace(ctx, "daemon-client-1", facade.WorkspaceID())
	if err != nil {
		t.Fatal(err)
	}
	gate := host.NewGrantGate(hostapi.SupportedCapabilities(), nil)

	callIPC := func(cmdID string, req any) (json.RawMessage, *hostapi.CommandReceipt, error) {
		raw, _ := json.Marshal(req)
		cc := &host.CallContext{
			ClientID:           "daemon-client-1",
			Principal:          host.Principal{Name: "alice"},
			Gate:               gate,
			TransportKind:      hostapi.TransportDaemon,
			HostAPIMinor:       4,
			WireProtocol:       hostapi.WireProtocolVersion,
			ServerInstanceID:   "daemon-p3b-test",
			HandshakeNamespace: ns.Namespace,
			CommandMeta: &hostapi.IPCCommandMeta{
				CommandNamespace: ns.Namespace,
				CommandID:        cmdID,
			},
		}
		var out json.RawMessage
		var rec *hostapi.CommandReceipt
		err := facade.CallWithReceiptWriter(ctx, cc, hostapi.MethodWriteFileCAS, raw, func(o json.RawMessage, r *hostapi.CommandReceipt) error {
			out = o
			rec = r
			return nil
		})
		return out, rec, err
	}

	wsScope := hostapi.Scope{WorkspaceID: facade.WorkspaceID()}
	writeReq := hostapi.WriteFileCASRequest{
		Scope:            wsScope,
		Path:             "durable.txt",
		Content:          "v1\n",
		ExpectedRevision: v0,
	}

	// 1. First execution commits and records durable receipt.
	out1, rec1, err := callIPC("cmd-write-1", writeReq)
	if err != nil {
		t.Fatalf("first durable writeCas: %v", err)
	}
	if rec1 == nil || rec1.Phase != hostapi.PhaseSettled || rec1.Outcome != hostapi.OutcomeSucceeded {
		t.Fatalf("unexpected receipt1: %+v", rec1)
	}
	var res1 hostapi.WriteFileCASResult
	if err := json.Unmarshal(out1, &res1); err != nil {
		t.Fatal(err)
	}

	// 2. Duplicate retry with SAME (namespace, commandId) replays exact committed result without stale_revision!
	out2, rec2, err := callIPC("cmd-write-1", writeReq)
	if err != nil {
		t.Fatalf("duplicate durable writeCas replay failed: %v", err)
	}
	var res2 hostapi.WriteFileCASResult
	if err := json.Unmarshal(out2, &res2); err != nil {
		t.Fatal(err)
	}
	if res2 != res1 || rec2 == nil || rec2.Outcome != hostapi.OutcomeSucceeded {
		t.Fatalf("replay mismatch: res1=%+v res2=%+v rec2=%+v", res1, res2, rec2)
	}

	// 3. Pre-effect stale refusal settles cleanly as phase='rejected' (NOT outcome_unknown).
	_, _, staleErr := callIPC("cmd-write-stale", hostapi.WriteFileCASRequest{
		Scope:            wsScope,
		Path:             "durable.txt",
		Content:          "v2-stale\n",
		ExpectedRevision: v0,
	})
	if codeOf(t, staleErr) != hostapi.CodePreconditionFailed {
		t.Fatalf("expected PRECONDITION_FAILED, got %v", staleErr)
	}
	qRaw, _ := json.Marshal(hostapi.ReceiptRequest{Scope: wsScope, CommandNamespace: ns.Namespace, CommandID: "cmd-write-stale"})
	qCC := &host.CallContext{
		ClientID:           "daemon-client-1",
		Principal:          host.Principal{Name: "alice"},
		Gate:               gate,
		TransportKind:      hostapi.TransportDaemon,
		HostAPIMinor:       4,
		WireProtocol:       hostapi.WireProtocolVersion,
		ServerInstanceID:   "daemon-p3b-test",
		HandshakeNamespace: ns.Namespace,
	}
	qOut, err := facade.Call(ctx, qCC, hostapi.MethodCommandReceipt, qRaw)
	if err != nil {
		t.Fatalf("query stale receipt: %v", err)
	}
	var staleRec hostapi.CommandReceipt
	if err := json.Unmarshal(qOut, &staleRec); err != nil {
		t.Fatal(err)
	}
	if staleRec.Phase != hostapi.PhaseRejected || staleRec.Error == nil || staleRec.Error.Code != hostapi.CodePreconditionFailed {
		t.Fatalf("stale pre-effect refusal must settle as rejected with PRECONDITION_FAILED, got %+v", staleRec)
	}

	// 4. Reopen continuity: brand-new WorkspaceFacade over same Engine/DB observes committed receipt.
	facade2, err := host.NewWorkspaceFacade(host.FacadeConfig{Engine: h.engine, Supervisor: h.supervisor})
	if err != nil {
		t.Fatal(err)
	}
	defer facade2.Close()
	qOkRaw, _ := json.Marshal(hostapi.ReceiptRequest{Scope: wsScope, CommandNamespace: ns.Namespace, CommandID: "cmd-write-1"})
	qOkOut, err := facade2.Call(ctx, qCC, hostapi.MethodCommandReceipt, qOkRaw)
	if err != nil {
		t.Fatalf("reopened facade query committed receipt: %v", err)
	}
	var okRec hostapi.CommandReceipt
	if err := json.Unmarshal(qOkOut, &okRec); err != nil {
		t.Fatal(err)
	}
	if okRec.Phase != hostapi.PhaseSettled || okRec.Outcome != hostapi.OutcomeSucceeded {
		t.Fatalf("reopened committed receipt mismatch: %+v", okRec)
	}
}

func TestP3BWP5LeaseHolderIsolationAndReconnect(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, nil, harnessOptions{})
	if err := os.WriteFile(filepath.Join(h.workspace, "a.txt"), []byte("a0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.workspace, "b.txt"), []byte("b0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	revA0 := editing.RevOf([]byte("a0\n"))
	revB0 := editing.RevOf([]byte("b0\n"))

	facade, err := host.NewWorkspaceFacade(host.FacadeConfig{
		Engine:     h.engine,
		Supervisor: h.supervisor,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer facade.Close()
	gate := host.NewGrantGate(hostapi.SupportedCapabilities(), nil)
	wsScope := hostapi.Scope{WorkspaceID: facade.WorkspaceID()}

	makeCC := func(transport, clientID, principalName, cmdID string) *host.CallContext {
		cc := &host.CallContext{
			ClientID:         clientID,
			Principal:        host.Principal{Name: principalName},
			Gate:             gate,
			TransportKind:    transport,
			HostAPIMinor:     4,
			WireProtocol:     hostapi.WireProtocolVersion,
			ServerInstanceID: "daemon-wp5-test",
		}
		if transport == hostapi.TransportDaemon {
			ns, err := h.engine.EnsureActiveHostNamespace(ctx, clientID, facade.WorkspaceID())
			if err != nil {
				t.Fatalf("EnsureActiveHostNamespace(%q): %v", clientID, err)
			}
			cc.HandshakeNamespace = ns.Namespace
			cc.CommandMeta = &hostapi.IPCCommandMeta{
				CommandNamespace: ns.Namespace,
				CommandID:        cmdID,
			}
		}
		return cc
	}

	call := func(cc *host.CallContext, method string, req any) (json.RawMessage, error) {
		raw, _ := json.Marshal(req)
		return facade.Call(ctx, cc, method, raw)
	}

	// 1. Two distinct authenticated daemon clients under the SAME Principal ("alice").
	outA, err := call(makeCC(hostapi.TransportDaemon, "cli_alice_1", "alice", "acq-a1"),
		hostapi.MethodWriteFileLeaseAcquire,
		hostapi.WriteFileLeaseAcquireRequest{Scope: wsScope, Path: "a.txt", TTLSeconds: 60})
	if err != nil {
		t.Fatalf("client A acquire a.txt: %v", err)
	}
	var leaseA hostapi.WriteFileLeaseView
	if err := json.Unmarshal(outA, &leaseA); err != nil {
		t.Fatal(err)
	}

	// Client B under the same Principal can independently acquire a lease on b.txt.
	outB, err := call(makeCC(hostapi.TransportDaemon, "cli_alice_2", "alice", "acq-b1"),
		hostapi.MethodWriteFileLeaseAcquire,
		hostapi.WriteFileLeaseAcquireRequest{Scope: wsScope, Path: "b.txt", TTLSeconds: 60})
	if err != nil {
		t.Fatalf("client B acquire b.txt: %v", err)
	}
	var leaseB hostapi.WriteFileLeaseView
	if err := json.Unmarshal(outB, &leaseB); err != nil {
		t.Fatal(err)
	}

	// Client B cannot acquire, renew, release, or write (with OR without LeaseID) on Client A's leased file.
	if _, err := call(makeCC(hostapi.TransportDaemon, "cli_alice_2", "alice", "bad-acq"),
		hostapi.MethodWriteFileLeaseAcquire,
		hostapi.WriteFileLeaseAcquireRequest{Scope: wsScope, Path: "a.txt", TTLSeconds: 60}); codeOf(t, err) != hostapi.CodeLeaseConflict {
		t.Fatalf("cross-client acquire must fail with LEASE_CONFLICT, got %v", err)
	}
	if _, err := call(makeCC(hostapi.TransportDaemon, "cli_alice_2", "alice", "bad-renew"),
		hostapi.MethodWriteFileLeaseRenew,
		hostapi.WriteFileLeaseRenewRequest{Scope: wsScope, LeaseID: leaseA.LeaseID, TTLSeconds: 60}); codeOf(t, err) != hostapi.CodeLeaseConflict {
		t.Fatalf("cross-client renew must fail with LEASE_CONFLICT, got %v", err)
	}
	if _, err := call(makeCC(hostapi.TransportDaemon, "cli_alice_2", "alice", "bad-rel"),
		hostapi.MethodWriteFileLeaseRelease,
		hostapi.WriteFileLeaseReleaseRequest{Scope: wsScope, LeaseID: leaseA.LeaseID}); codeOf(t, err) != hostapi.CodeLeaseConflict {
		t.Fatalf("cross-client release must fail with LEASE_CONFLICT, got %v", err)
	}
	if _, err := call(makeCC(hostapi.TransportDaemon, "cli_alice_2", "alice", "bad-write-noid"),
		hostapi.MethodWriteFileCAS,
		hostapi.WriteFileCASRequest{Scope: wsScope, Path: "a.txt", Content: "b-hijack\n", ExpectedRevision: revA0}); codeOf(t, err) != hostapi.CodeLeaseConflict {
		t.Fatalf("cross-client write without leaseID must fail with LEASE_CONFLICT, got %v", err)
	}
	if _, err := call(makeCC(hostapi.TransportDaemon, "cli_alice_2", "alice", "bad-write-stolen"),
		hostapi.MethodWriteFileCAS,
		hostapi.WriteFileCASRequest{Scope: wsScope, Path: "a.txt", Content: "b-hijack\n", ExpectedRevision: revA0, LeaseID: leaseA.LeaseID}); codeOf(t, err) != hostapi.CodeLeaseConflict {
		t.Fatalf("cross-client write with stolen leaseID must fail with LEASE_CONFLICT, got %v", err)
	}

	// 2. Reconnect behavior: Client A reconnects with a brand-new CallContext carrying its stable ClientID
	// (even with a changed display label) and succeeds on renew, CAS write, and release.
	if _, err := call(makeCC(hostapi.TransportDaemon, "cli_alice_1", "alice-reconnected", "renew-a1"),
		hostapi.MethodWriteFileLeaseRenew,
		hostapi.WriteFileLeaseRenewRequest{Scope: wsScope, LeaseID: leaseA.LeaseID, TTLSeconds: 120}); err != nil {
		t.Fatalf("reconnected client A renew failed: %v", err)
	}
	if _, err := call(makeCC(hostapi.TransportDaemon, "cli_alice_1", "alice-reconnected", "write-a1"),
		hostapi.MethodWriteFileCAS,
		hostapi.WriteFileCASRequest{Scope: wsScope, Path: "a.txt", Content: "a1\n", ExpectedRevision: revA0, LeaseID: leaseA.LeaseID}); err != nil {
		t.Fatalf("reconnected client A write failed: %v", err)
	}
	if _, err := call(makeCC(hostapi.TransportDaemon, "cli_alice_1", "alice-reconnected", "rel-a1"),
		hostapi.MethodWriteFileLeaseRelease,
		hostapi.WriteFileLeaseReleaseRequest{Scope: wsScope, LeaseID: leaseA.LeaseID}); err != nil {
		t.Fatalf("reconnected client A release failed: %v", err)
	}
	// Client B independently writes b.txt and releases its lease.
	if _, err := call(makeCC(hostapi.TransportDaemon, "cli_alice_2", "alice", "write-b1"),
		hostapi.MethodWriteFileCAS,
		hostapi.WriteFileCASRequest{Scope: wsScope, Path: "b.txt", Content: "b1\n", ExpectedRevision: revB0, LeaseID: leaseB.LeaseID}); err != nil {
		t.Fatalf("client B write b.txt failed: %v", err)
	}
	if _, err := call(makeCC(hostapi.TransportDaemon, "cli_alice_2", "alice", "rel-b1"),
		hostapi.MethodWriteFileLeaseRelease,
		hostapi.WriteFileLeaseReleaseRequest{Scope: wsScope, LeaseID: leaseB.LeaseID}); err != nil {
		t.Fatalf("client B release b.txt failed: %v", err)
	}

	// 3. Adversarial collision vectors: Daemon clientID="embedded" vs display name with "@", and Daemon vs Embedded.
	outEmbDaemon, err := call(makeCC(hostapi.TransportDaemon, "embedded", "alice@bob", "acq-emb-d"),
		hostapi.MethodWriteFileLeaseAcquire,
		hostapi.WriteFileLeaseAcquireRequest{Scope: wsScope, Path: "a.txt", TTLSeconds: 60})
	if err != nil {
		t.Fatalf("daemon clientID=embedded acquire: %v", err)
	}
	var leaseEmbDaemon hostapi.WriteFileLeaseView
	if err := json.Unmarshal(outEmbDaemon, &leaseEmbDaemon); err != nil {
		t.Fatal(err)
	}
	if _, err := call(makeCC(hostapi.TransportDaemon, "bob", "alice", "coll-bob"),
		hostapi.MethodWriteFileCAS,
		hostapi.WriteFileCASRequest{Scope: wsScope, Path: "a.txt", Content: "x\n", ExpectedRevision: editing.RevOf([]byte("a1\n"))}); codeOf(t, err) != hostapi.CodeLeaseConflict {
		t.Fatalf("daemon clientID=bob must not collide with clientID=embedded, got %v", err)
	}
	if _, err := call(makeCC(hostapi.TransportEmbedded, "embedded", "alice@bob", "coll-emb-real"),
		hostapi.MethodWriteFileCAS,
		hostapi.WriteFileCASRequest{Scope: wsScope, Path: "a.txt", Content: "x\n", ExpectedRevision: editing.RevOf([]byte("a1\n"))}); codeOf(t, err) != hostapi.CodeLeaseConflict {
		t.Fatalf("embedded transport must not collide with daemon clientID=embedded, got %v", err)
	}
	if _, err := call(makeCC(hostapi.TransportDaemon, "embedded", "alice@bob", "rel-emb-d"),
		hostapi.MethodWriteFileLeaseRelease,
		hostapi.WriteFileLeaseReleaseRequest{Scope: wsScope, LeaseID: leaseEmbDaemon.LeaseID}); err != nil {
		t.Fatalf("release daemon clientID=embedded lease: %v", err)
	}

	// 4. Missing/unsupported transport identity fails closed with NOT_AUTHENTICATED.
	badCC := &host.CallContext{
		ClientID:     "cli_orphan",
		Principal:    host.Principal{Name: "alice"},
		Gate:         gate,
		HostAPIMinor: 4,
	}
	if _, err := call(badCC, hostapi.MethodWriteFileLeaseAcquire,
		hostapi.WriteFileLeaseAcquireRequest{Scope: wsScope, Path: "a.txt", TTLSeconds: 60}); codeOf(t, err) != hostapi.CodeNotAuthenticated {
		t.Fatalf("missing TransportKind must fail closed with NOT_AUTHENTICATED, got %v", err)
	}
}
