//go:build darwin || linux

package daemon

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestDaemonP3BNegotiationAndMultiClientHolderIsolation(t *testing.T) {
	h := newIPCTestHarness(t, nil)

	// Initialize git repo in test workspace so git.diff.pair works over Daemon IPC too.
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = h.wsDir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(h.wsDir, "daemon.txt"), []byte("init\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "daemon.txt")
	runGit("commit", "-m", "init")

	_, tokA, err := h.clients.Register(RegisterOptions{PrincipalName: "desktop", Grants: allIPCGrants(), WorkspaceScopes: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	_, tokB, err := h.clients.Register(RegisterOptions{PrincipalName: "desktop", Grants: allIPCGrants(), WorkspaceScopes: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}

	call := func(tok, route, apiHeader string, cmd *hostapi.IPCCommandMeta, params any) (json.RawMessage, hostapi.Code) {
		t.Helper()
		p, err := json.Marshal(params)
		if err != nil {
			t.Fatal(err)
		}
		body, err := json.Marshal(hostapi.IPCRequest{Command: cmd, Params: p})
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest(http.MethodPost, "http://"+ExpectedIPCHost+route, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Close = true
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		if apiHeader != "" {
			req.Header.Set(hostapi.IPCHostAPIVersionHeader, apiHeader)
		}
		res, err := h.httpCli.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != http.StatusOK {
			var he hostapi.Error
			if err := json.Unmarshal(raw, &he); err != nil {
				t.Fatalf("decode error %d %s: %v", res.StatusCode, string(raw), err)
			}
			return nil, he.Code
		}
		var env hostapi.IPCResponse
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatal(err)
		}
		return env.Result, ""
	}

	// 1. Daemon 1.3 handshake must hide 1.4-only capabilities and report CapFilesWriteCAS as unsupported.
	raw13, code := call(tokA, "/host/handshake", "1.3", nil, hostapi.HandshakeRequest{HostAPI: "1.3", ClientName: "c13"})
	if code != "" {
		t.Fatalf("1.3 handshake: %s", code)
	}
	var hs13 hostapi.HandshakeResponse
	if err := json.Unmarshal(raw13, &hs13); err != nil {
		t.Fatal(err)
	}
	if hs13.HostAPI != "1.3" {
		t.Fatalf("got HostAPI %q, want 1.3", hs13.HostAPI)
	}
	for _, c := range hs13.Capabilities {
		if hostapi.IsV14AddedCapability(c.Name) {
			t.Fatalf("daemon 1.3 leaked 1.4 capability %s", c.Name)
		}
		if c.Name == hostapi.CapFilesWriteCAS && c.Supported {
			t.Fatalf("daemon 1.3 reported CapFilesWriteCAS supported: %+v", c)
		}
	}

	// 2. Daemon 1.4 handshake advertises CapFilesWriteCAS, CapFilesWriteLease, CapGitDiffPair as Supported=true.
	raw14, code := call(tokB, "/host/handshake", "1.4", nil, hostapi.HandshakeRequest{HostAPI: "1.4", ClientName: "c14"})
	if code != "" {
		t.Fatalf("1.4 handshake: %s", code)
	}
	var hs14 hostapi.HandshakeResponse
	if err := json.Unmarshal(raw14, &hs14); err != nil {
		t.Fatal(err)
	}
	if hs14.HostAPI != "1.4" {
		t.Fatalf("got HostAPI %q, want 1.4", hs14.HostAPI)
	}
	caps := map[string]hostapi.CapabilityStatus{}
	for _, c := range hs14.Capabilities {
		caps[c.Name] = c
	}
	for _, want := range []string{hostapi.CapFilesWriteCAS, hostapi.CapFilesWriteLease, hostapi.CapGitDiffPair} {
		if !caps[want].Usable() {
			t.Fatalf("daemon 1.4 capability %s not usable: %+v", want, caps[want])
		}
	}

	wsID := h.facade.WorkspaceID()
	wsScope := hostapi.Scope{WorkspaceID: wsID}

	// Register a third 1.4 client C with the same PrincipalName ("desktop") to prove multi-client isolation!
	_, tokC, err := h.clients.Register(RegisterOptions{PrincipalName: "desktop", Grants: allIPCGrants(), WorkspaceScopes: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	rawC, code := call(tokC, "/host/handshake", "1.4", nil, hostapi.HandshakeRequest{HostAPI: "1.4", ClientName: "c14-2"})
	if code != "" {
		t.Fatalf("handshake C: %s", code)
	}
	var hsC hostapi.HandshakeResponse
	if err := json.Unmarshal(rawC, &hsC); err != nil {
		t.Fatal(err)
	}

	// Client B acquires lease on daemon.txt.
	leaseRaw, code := call(tokB, "/host/v1/rpc/"+hostapi.MethodWriteFileLeaseAcquire, "1.4",
		&hostapi.IPCCommandMeta{CommandNamespace: hs14.CommandNamespace, CommandID: "acq-b"},
		hostapi.WriteFileLeaseAcquireRequest{Scope: wsScope, Path: "daemon.txt"})
	if code != "" {
		t.Fatalf("acquire B: %s", code)
	}
	var leaseB hostapi.WriteFileLeaseView
	if err := json.Unmarshal(leaseRaw, &leaseB); err != nil {
		t.Fatal(err)
	}

	// Client C (same PrincipalName "desktop", different ClientID!) CANNOT release, renew, or write under B's lease!
	if _, code := call(tokC, "/host/v1/rpc/"+hostapi.MethodWriteFileLeaseRelease, "1.4",
		&hostapi.IPCCommandMeta{CommandNamespace: hsC.CommandNamespace, CommandID: "rel-c"},
		hostapi.WriteFileLeaseReleaseRequest{Scope: wsScope, LeaseID: leaseB.LeaseID}); code != hostapi.CodeLeaseConflict {
		t.Fatalf("client C release of B's lease: got %s, want LEASE_CONFLICT", code)
	}
	if _, code := call(tokC, "/host/v1/rpc/"+hostapi.MethodWriteFileLeaseRenew, "1.4",
		&hostapi.IPCCommandMeta{CommandNamespace: hsC.CommandNamespace, CommandID: "ren-c"},
		hostapi.WriteFileLeaseRenewRequest{Scope: wsScope, LeaseID: leaseB.LeaseID}); code != hostapi.CodeLeaseConflict {
		t.Fatalf("client C renew of B's lease: got %s, want LEASE_CONFLICT", code)
	}

	// Client B reads current revision.
	readRaw, code := call(tokB, "/host/v1/rpc/"+hostapi.MethodReadFile, "1.4", nil, hostapi.ReadFileRequest{Scope: wsScope, Path: "daemon.txt"})
	if code != "" {
		t.Fatalf("read B: %s", code)
	}
	var fv hostapi.FileView
	if err := json.Unmarshal(readRaw, &fv); err != nil {
		t.Fatal(err)
	}

	// Client C cannot overwrite daemon.txt via files.writeCas while B holds the active lease (even with or without LeaseID).
	if _, code := call(tokC, "/host/v1/rpc/"+hostapi.MethodWriteFileCAS, "1.4",
		&hostapi.IPCCommandMeta{CommandNamespace: hsC.CommandNamespace, CommandID: "write-c-steal"},
		hostapi.WriteFileCASRequest{Scope: wsScope, Path: "daemon.txt", Content: "from-c\n", ExpectedRevision: fv.Revision, LeaseID: leaseB.LeaseID}); code != hostapi.CodeLeaseConflict {
		t.Fatalf("client C writeCas with B's leaseId: got %s, want LEASE_CONFLICT", code)
	}
	if _, code := call(tokC, "/host/v1/rpc/"+hostapi.MethodWriteFileCAS, "1.4",
		&hostapi.IPCCommandMeta{CommandNamespace: hsC.CommandNamespace, CommandID: "write-c-nolease"},
		hostapi.WriteFileCASRequest{Scope: wsScope, Path: "daemon.txt", Content: "from-c\n", ExpectedRevision: fv.Revision}); code != hostapi.CodeLeaseConflict {
		t.Fatalf("client C writeCas without leaseId while B holds lease: got %s, want LEASE_CONFLICT", code)
	}

	// Client B reconnects (fresh handshake on same bearer token -> same ClientID, new CommandNamespace)
	// and can still renew, write, and release its own active lease cleanly.
	rawBReconn, code := call(tokB, "/host/handshake", "1.4", nil, hostapi.HandshakeRequest{HostAPI: "1.4", ClientName: "c14-reconn"})
	if code != "" {
		t.Fatalf("reconnect handshake B: %s", code)
	}
	var hsBReconn hostapi.HandshakeResponse
	if err := json.Unmarshal(rawBReconn, &hsBReconn); err != nil {
		t.Fatal(err)
	}
	if _, code := call(tokB, "/host/v1/rpc/"+hostapi.MethodWriteFileLeaseRenew, "1.4",
		&hostapi.IPCCommandMeta{CommandNamespace: hsBReconn.CommandNamespace, CommandID: "ren-b-reconn"},
		hostapi.WriteFileLeaseRenewRequest{Scope: wsScope, LeaseID: leaseB.LeaseID}); code != "" {
		t.Fatalf("reconnected client B renew of own lease failed: %s", code)
	}
	writeRaw, code := call(tokB, "/host/v1/rpc/"+hostapi.MethodWriteFileCAS, "1.4",
		&hostapi.IPCCommandMeta{CommandNamespace: hsBReconn.CommandNamespace, CommandID: "write-b"},
		hostapi.WriteFileCASRequest{Scope: wsScope, Path: "daemon.txt", Content: "from-b\n", ExpectedRevision: fv.Revision, LeaseID: leaseB.LeaseID})
	if code != "" {
		t.Fatalf("write B after reconnect: %s", code)
	}
	var wres hostapi.WriteFileCASResult
	if err := json.Unmarshal(writeRaw, &wres); err != nil {
		t.Fatal(err)
	}
	if _, code := call(tokB, "/host/v1/rpc/"+hostapi.MethodWriteFileLeaseRelease, "1.4",
		&hostapi.IPCCommandMeta{CommandNamespace: hsBReconn.CommandNamespace, CommandID: "rel-b-reconn"},
		hostapi.WriteFileLeaseReleaseRequest{Scope: wsScope, LeaseID: leaseB.LeaseID}); code != "" {
		t.Fatalf("reconnected client B release of own lease failed: %s", code)
	}

	pairRaw, code := call(tokB, "/host/v1/rpc/"+hostapi.MethodGitDiffPair, "1.4", nil,
		hostapi.GitDiffPairRequest{Scope: wsScope, Path: "daemon.txt", Mode: hostapi.GitDiffPairHeadToWorktree})
	if code != "" {
		t.Fatalf("git.diff.pair B: %s", code)
	}
	var pair hostapi.GitDiffPairView
	if err := json.Unmarshal(pairRaw, &pair); err != nil {
		t.Fatal(err)
	}
	if pair.Left.Content != "init\n" || pair.Right.Content != "from-b\n" || pair.Right.Revision != wres.Revision {
		t.Fatalf("daemon git.diff.pair mismatch: %+v", pair)
	}
}
