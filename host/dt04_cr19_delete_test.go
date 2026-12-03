package host_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

// DT04-CR-19, CR19-AC20: the frozen session.delete shape cannot destroy ignored entries. keepBranch alone (what a
// 1.0-1.2 client can send) is refused with PRECONDITION_FAILED and the files stay; a discard bound to the inspected
// head and status digest is still honoured.
func TestCR19HostKeepBranchCannotDeleteIgnoredEntries(t *testing.T) {
	h := newHarness(t, answer("done"), harnessOptions{git: true})
	ctx := context.Background()
	gitRun := func(dir string, args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(h.workspace, ".gitignore"), []byte(".env\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(h.workspace, "add", ".gitignore")
	gitRun(h.workspace, "commit", "-qm", "ignore .env")
	s := h.session("cr19 host")
	identity, err := h.engine.AttachWorktree(ctx, s.SessionID, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	env := filepath.Join(identity.Path, ".env")
	if err := os.WriteFile(env, []byte("TOKEN=keep\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err = h.client.DeleteSession(ctx, hostapi.DeleteSessionRequest{Scope: h.client.Session(s.SessionID), KeepBranch: true})
	if hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("keepBranch over ignored entries: %v, want PRECONDITION_FAILED", err)
	}
	if raw, err := os.ReadFile(env); err != nil || string(raw) != "TOKEN=keep\n" {
		t.Fatalf("the refused delete touched .env: %q %v", raw, err)
	}

	in, err := h.engine.InspectSessionWorktree(ctx, s.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	res, err := h.client.DeleteSession(ctx, hostapi.DeleteSessionRequest{Scope: h.client.Session(s.SessionID), Discard: &hostapi.WorktreeDiscard{ExpectHead: in.Head, ExpectStatusDigest: in.StatusDigest}})
	if err != nil || res.WorktreeAction != "removed" || !res.DirectoryRemoved || !res.Discarded {
		t.Fatalf("confirmed discard: %+v %v", res, err)
	}
	if _, err := os.Stat(identity.Path); !os.IsNotExist(err) {
		t.Fatalf("the confirmed discard left the checkout: %v", err)
	}
	if !slices.Contains(res.IgnoredFiles, ".env") {
		t.Fatalf("confirmed discard must report deleted ignored files, got %+v", res.IgnoredFiles)
	}
}

func TestCR19HostV13VersionAndCapabilityNegotiation(t *testing.T) {
	h := newHarness(t, answer("done"), harnessOptions{git: true})
	ctx := context.Background()

	handshake := func(ver string, required ...string) (hostapi.HandshakeResponse, error) {
		raw, err := json.Marshal(hostapi.HandshakeRequest{
			ClientName:           "test-client",
			ClientVersion:        "1.0",
			HostAPI:              ver,
			RequiredCapabilities: required,
		})
		if err != nil {
			t.Fatal(err)
		}
		out, err := h.server.Call(ctx, hostapi.MethodHandshake, raw)
		if err != nil {
			return hostapi.HandshakeResponse{}, err
		}
		var resp hostapi.HandshakeResponse
		if err := json.Unmarshal(out, &resp); err != nil {
			t.Fatal(err)
		}
		return resp, nil
	}
	hasCap := func(caps []hostapi.CapabilityStatus, name string) (hostapi.CapabilityStatus, bool) {
		for _, c := range caps {
			if c.Name == name {
				return c, true
			}
		}
		return hostapi.CapabilityStatus{}, false
	}

	// 1.0/1.1 client stays on 1.1 and never sees 1.2 or 1.3-only capabilities.
	r11, err := handshake("1.1")
	if err != nil || r11.HostAPI != "1.1" {
		t.Fatalf("1.1 handshake: %+v %v", r11, err)
	}
	if _, ok := hasCap(r11.Capabilities, hostapi.CapSessionDeleteConfirm); ok {
		t.Fatal("1.1 client must not see CapSessionDeleteConfirm")
	}
	if _, err := handshake("1.1", hostapi.CapSessionDeleteConfirm); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("1.1 requiring 1.3 capability: %v, want NOT_SUPPORTED", err)
	}

	// 1.2 client stays on 1.2, sees CapStartRefusals, never sees CapSessionDeleteConfirm.
	r12, err := handshake("1.2")
	if err != nil || r12.HostAPI != "1.2" {
		t.Fatalf("1.2 handshake: %+v %v", r12, err)
	}
	if c, ok := hasCap(r12.Capabilities, hostapi.CapStartRefusals); !ok || !c.Usable() {
		t.Fatalf("1.2 client should see CapStartRefusals: %+v %v", c, ok)
	}
	if _, ok := hasCap(r12.Capabilities, hostapi.CapSessionDeleteConfirm); ok {
		t.Fatal("1.2 client must not see CapSessionDeleteConfirm")
	}
	if _, err := handshake("1.2", hostapi.CapSessionDeleteConfirm); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("1.2 requiring 1.3 capability: %v, want NOT_SUPPORTED", err)
	}

	// 1.3 client gets 1.3, sees CapSessionDeleteConfirm usable, and NEVER sees unimplemented HP-P2 capabilities as supported.
	r13, err := handshake("1.3", hostapi.CapSessionDeleteConfirm)
	if err != nil || r13.HostAPI != "1.3" {
		t.Fatalf("1.3 handshake: %+v %v", r13, err)
	}
	if c, ok := hasCap(r13.Capabilities, hostapi.CapSessionDeleteConfirm); !ok || !c.Usable() {
		t.Fatalf("1.3 client should see CapSessionDeleteConfirm usable: %+v %v", c, ok)
	}
	for _, unimpl := range []string{hostapi.CapDaemonDetach, hostapi.CapReceiptsDurable, hostapi.CapConfiguration} {
		if c, ok := hasCap(r13.Capabilities, unimpl); !ok || c.Supported {
			t.Fatalf("Embedded must never falsely advertise %s as supported: %+v %v", unimpl, c, ok)
		}
	}
}

func TestCR19HostV13DeleteConfirmExpectRefusalsAndGrants(t *testing.T) {
	h := newHarness(t, answer("done"), harnessOptions{git: true})
	ctx := context.Background()
	gitRun := func(dir string, args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(h.workspace, ".gitignore"), []byte(".env\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(h.workspace, "add", ".gitignore")
	gitRun(h.workspace, "commit", "-qm", "ignore .env")

	// Session 1: KeepBranch + Expect deletes confirmed ignored files, keeps branch, and reports IgnoredFiles.
	s1 := h.session("cr19 v13 keep")
	id1, err := h.engine.AttachWorktree(ctx, s1.SessionID, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	env1 := filepath.Join(id1.Path, ".env")
	if err := os.WriteFile(env1, []byte("TOKEN=v13\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	in1, err := h.engine.InspectSessionWorktree(ctx, s1.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	hasIgnored := true
	exp1 := &hostapi.WorktreeExpectation{
		RuntimeKind:      in1.RuntimeKind,
		Role:             in1.Role,
		Branch:           in1.Branch,
		CheckoutIdentity: in1.CheckoutIdentity,
		Head:             in1.Head,
		StatusDigest:     in1.StatusDigest,
		HasIgnored:       &hasIgnored,
	}

	// Legacy call (no Expect, no RequiredCapabilities) gets plain PRECONDITION_FAILED with no Details.
	_, err = h.client.DeleteSession(ctx, hostapi.DeleteSessionRequest{Scope: h.client.Session(s1.SessionID), KeepBranch: true})
	if hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("legacy keepBranch on ignored: %v, want PRECONDITION_FAILED", err)
	}
	if _, ok := hostapi.DecodeWorktreeRefusalDetails(err); ok {
		t.Fatalf("legacy caller without CapSessionDeleteConfirm must not receive v1.3 details: %v", err)
	}

	// Opt-in Default + Expect refuses worktree_ignored with sanitized WorktreeRefusalDetails (no raw path leak!).
	_, err = h.client.DeleteSession(ctx, hostapi.DeleteSessionRequest{Scope: h.client.Session(s1.SessionID), Expect: exp1})
	if hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("Default+Expect on ignored: %v, want PRECONDITION_FAILED", err)
	}
	details, ok := hostapi.DecodeWorktreeRefusalDetails(err)
	if !ok || details.Reason != hostapi.WorktreeRefusalIgnored || details.IgnoredCount != 1 || details.CheckoutIdentity != in1.CheckoutIdentity {
		t.Fatalf("unexpected refusal details: ok=%v details=%+v err=%v", ok, details, err)
	}
	if he, _ := hostapi.AsError(err); strings.Contains(string(he.Details), id1.Path) || strings.Contains(he.Message, id1.Path) {
		t.Fatalf("Host refusal leaked raw filesystem path: msg=%q details=%s", he.Message, he.Details)
	}

	// Stale Expect (wrong checkoutIdentity) refuses worktree_changed with structured details.
	staleExp := *exp1
	staleExp.CheckoutIdentity = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
	_, err = h.client.DeleteSession(ctx, hostapi.DeleteSessionRequest{Scope: h.client.Session(s1.SessionID), KeepBranch: true, Expect: &staleExp})
	if details, ok := hostapi.DecodeWorktreeRefusalDetails(err); !ok || details.Reason != hostapi.WorktreeRefusalChanged {
		t.Fatalf("stale checkoutIdentity: ok=%v details=%+v err=%v", ok, details, err)
	}

	// Empty Expect returns INVALID_ARGUMENT.
	_, err = h.client.DeleteSession(ctx, hostapi.DeleteSessionRequest{Scope: h.client.Session(s1.SessionID), Expect: &hostapi.WorktreeExpectation{}})
	if hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
		t.Fatalf("empty Expect: %v, want INVALID_ARGUMENT", err)
	}

	// Confirmed KeepBranch + Expect succeeds, keeps branch, vaults checkout, and reports IgnoredFiles.
	res1, err := h.client.DeleteSession(ctx, hostapi.DeleteSessionRequest{
		Scope:      h.client.Session(s1.SessionID),
		KeepBranch: true,
		Expect:     exp1,
	})
	if err != nil || res1.WorktreeAction != "removed" || !res1.DirectoryRemoved || !res1.BranchKept || res1.BranchDeleted || !res1.Quarantined || !slices.Contains(res1.IgnoredFiles, ".env") {
		t.Fatalf("confirmed v1.3 KeepBranch+Expect: res=%+v err=%v", res1, err)
	}

	// Session 2: Default + Expect on clean checkout succeeds.
	s2 := h.session("cr19 v13 default")
	_, err = h.engine.AttachWorktree(ctx, s2.SessionID, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	in2, err := h.engine.InspectSessionWorktree(ctx, s2.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	hasNoIgnored := false
	res2, err := h.client.DeleteSession(ctx, hostapi.DeleteSessionRequest{
		Scope: h.client.Session(s2.SessionID),
		Expect: &hostapi.WorktreeExpectation{
			RuntimeKind:      in2.RuntimeKind,
			Role:             in2.Role,
			Branch:           in2.Branch,
			CheckoutIdentity: in2.CheckoutIdentity,
			Head:             in2.Head,
			StatusDigest:     in2.StatusDigest,
			HasIgnored:       &hasNoIgnored,
		},
	})
	if err != nil || res2.WorktreeAction != "removed" || !res2.DirectoryRemoved || !res2.BranchDeleted {
		t.Fatalf("confirmed v1.3 Default+Expect: res=%+v err=%v", res2, err)
	}

	// Grant enforcement: revoking CapSessionDeleteConfirm denies Expect while keeping basic CapSessionsDelete usable.
	s3 := h.session("cr19 v13 grant")
	_, err = h.engine.AttachWorktree(ctx, s3.SessionID, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	in3, err := h.engine.InspectSessionWorktree(ctx, s3.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	h.server.SetGrants([]string{hostapi.CapHandshake, hostapi.CapSessionsRead, hostapi.CapSessionsDelete})
	rawReq, _ := json.Marshal(hostapi.DeleteSessionRequest{
		Scope:  h.client.Session(s3.SessionID),
		Expect: &hostapi.WorktreeExpectation{Head: in3.Head, StatusDigest: in3.StatusDigest},
	})
	if _, err := h.server.Call(ctx, hostapi.MethodDeleteSession, rawReq); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Fatalf("Expect without CapSessionDeleteConfirm grant: %v, want PERMISSION_DENIED", err)
	}
	if _, ok := hostapi.DecodeWorktreeRefusalDetails(err); ok {
		t.Fatalf("revoked grant must not disclose WorktreeRefusalDetails: %v", err)
	}
}
