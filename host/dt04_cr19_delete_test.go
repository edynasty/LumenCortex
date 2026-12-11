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
)

// DT04-CR-19, CR19-AC20 + Sol Option A: the frozen session.delete shape cannot destroy ignored entries.
// keepBranch alone (what a 1.0-1.2 client can send) is refused with PRECONDITION_FAILED and the files stay.
// Under Sol Option A, a confirmed discard over an existing checkout directory is also refused pre-effect with
// NOT_SUPPORTED (leaving the checkout intact) until the user disposes of the checkout directory locally; once
// the directory and its Git registration are resolved locally, session.delete safely deletes the branch and
// session while truthfully reporting DirectoryRemoved=false.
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
	_, err = h.client.DeleteSession(ctx, hostapi.DeleteSessionRequest{Scope: h.client.Session(s.SessionID), Discard: &hostapi.WorktreeDiscard{ExpectHead: in.Head, ExpectStatusDigest: in.StatusDigest}})
	if hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("confirmed discard over existing directory: %v, want NOT_SUPPORTED", err)
	}
	if raw, err := os.ReadFile(env); err != nil || string(raw) != "TOKEN=keep\n" {
		t.Fatalf("the refused discard touched .env: %q %v", raw, err)
	}

	// Removing only the directory leaves the Git worktree registration pending, which refuses pre-effect
	// (PRECONDITION_FAILED) rather than running repository-wide git worktree prune.
	if err := os.RemoveAll(identity.Path); err != nil {
		t.Fatal(err)
	}
	if _, err := h.client.DeleteSession(ctx, hostapi.DeleteSessionRequest{Scope: h.client.Session(s.SessionID)}); hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("delete with pending registration: %v, want PRECONDITION_FAILED", err)
	}
	// Once the user resolves the target registration locally, session.delete succeeds safely without
	// falsely reporting DirectoryRemoved=true.
	gitRun(h.workspace, "worktree", "prune", "--expire", "now")
	res, err := h.client.DeleteSession(ctx, hostapi.DeleteSessionRequest{Scope: h.client.Session(s.SessionID)})
	if err != nil || res.WorktreeAction != "removed" || res.DirectoryRemoved || !res.BranchDeleted {
		t.Fatalf("delete after local directory and registration disposal: %+v %v", res, err)
	}
}

func TestCR19HostV13VersionAndCapabilityNegotiation(t *testing.T) {
	h := newHarness(t, answer("done"), harnessOptions{git: true})
	ctx := context.Background()
	transports := map[string]*host.Embedded{hostapi.APIVersion: h.server}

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
		server := transports[ver]
		if server == nil {
			server = h.newTransport(t)
			transports[ver] = server
		}
		out, err := server.Call(ctx, hostapi.MethodHandshake, raw)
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

	// 1.3 client gets 1.3, sees CapSessionDeleteConfirm and CapQuarantineRead usable, and sees
	// CapQuarantineRestore + unimplemented HP-P2 capabilities explicitly advertised as supported=false.
	r13, err := handshake("1.3", hostapi.CapSessionDeleteConfirm, hostapi.CapQuarantineRead)
	if err != nil || r13.HostAPI != "1.3" {
		t.Fatalf("1.3 handshake: %+v %v", r13, err)
	}
	if c, ok := hasCap(r13.Capabilities, hostapi.CapSessionDeleteConfirm); !ok || !c.Usable() {
		t.Fatalf("1.3 client should see CapSessionDeleteConfirm usable: %+v %v", c, ok)
	}
	if c, ok := hasCap(r13.Capabilities, hostapi.CapQuarantineRead); !ok || !c.Usable() {
		t.Fatalf("1.3 client should see CapQuarantineRead usable: %+v %v", c, ok)
	}
	for _, unimpl := range []string{hostapi.CapQuarantineRestore, hostapi.CapDaemonDetach, hostapi.CapReceiptsDurable, hostapi.CapConfiguration} {
		if c, ok := hasCap(r13.Capabilities, unimpl); !ok || c.Supported {
			t.Fatalf("Embedded must never falsely advertise %s as supported: %+v %v", unimpl, c, ok)
		}
	}
	if _, err := handshake("1.3", hostapi.CapQuarantineRestore); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("1.3 requiring unsupported CapQuarantineRestore: %v, want NOT_SUPPORTED", err)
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

	// Confirmed KeepBranch + Expect over an existing checkout directory refuses pre-effect under Sol Option A
	// with NOT_SUPPORTED and WorktreeRefusalAutoMoveUnsupported (no raw path leak, .env intact).
	_, err = h.client.DeleteSession(ctx, hostapi.DeleteSessionRequest{
		Scope:      h.client.Session(s1.SessionID),
		KeepBranch: true,
		Expect:     exp1,
	})
	if hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("confirmed v1.3 KeepBranch+Expect on existing dir: err=%v, want NOT_SUPPORTED", err)
	}
	details, ok = hostapi.DecodeWorktreeRefusalDetails(err)
	if !ok || details.Reason != hostapi.WorktreeRefusalAutoMoveUnsupported || details.CheckoutIdentity != in1.CheckoutIdentity {
		t.Fatalf("unexpected auto-move refusal details: ok=%v details=%+v err=%v", ok, details, err)
	}
	if he, _ := hostapi.AsError(err); strings.Contains(string(he.Details), id1.Path) || strings.Contains(he.Message, id1.Path) {
		t.Fatalf("Host auto-move refusal leaked raw filesystem path: msg=%q details=%s", he.Message, he.Details)
	}
	if raw, err := os.ReadFile(env1); err != nil || string(raw) != "TOKEN=v13\n" {
		t.Fatalf("refused KeepBranch+Expect touched .env: %q %v", raw, err)
	}
	// Removing only the directory leaves the Git registration pending: v1.3 KeepBranch+Expect refuses
	// pre-effect with PRECONDITION_FAILED and sanitized WorktreeRefusalRegistrationPending (no raw path leak).
	if err := os.RemoveAll(id1.Path); err != nil {
		t.Fatal(err)
	}
	in1Gone, err := h.engine.InspectSessionWorktree(ctx, s1.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = h.client.DeleteSession(ctx, hostapi.DeleteSessionRequest{
		Scope:      h.client.Session(s1.SessionID),
		KeepBranch: true,
		Expect: &hostapi.WorktreeExpectation{
			RuntimeKind:  in1Gone.RuntimeKind,
			Role:         in1Gone.Role,
			Branch:       in1Gone.Branch,
			Head:         in1Gone.Head,
			StatusDigest: in1Gone.StatusDigest,
		},
	})
	if hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("v1.3 KeepBranch+Expect with pending registration: err=%v, want PRECONDITION_FAILED", err)
	}
	if d, ok := hostapi.DecodeWorktreeRefusalDetails(err); !ok || d.Reason != hostapi.WorktreeRefusalRegistrationPending || d.Branch != in1Gone.Branch {
		t.Fatalf("pending registration refusal details: ok=%v details=%+v err=%v", ok, d, err)
	}
	if he, _ := hostapi.AsError(err); strings.Contains(string(he.Details), id1.Path) || strings.Contains(he.Message, id1.Path) {
		t.Fatalf("Host registration-pending refusal leaked raw filesystem path: msg=%q details=%s", he.Message, he.Details)
	}
	// Once the user resolves the target registration locally, KeepBranch+Expect succeeds safely,
	// keeps the branch, and truthfully reports DirectoryRemoved=false.
	gitRun(h.workspace, "worktree", "prune", "--expire", "now")
	in1Gone, err = h.engine.InspectSessionWorktree(ctx, s1.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	res1, err := h.client.DeleteSession(ctx, hostapi.DeleteSessionRequest{
		Scope:      h.client.Session(s1.SessionID),
		KeepBranch: true,
		Expect: &hostapi.WorktreeExpectation{
			RuntimeKind:  in1Gone.RuntimeKind,
			Role:         in1Gone.Role,
			Branch:       in1Gone.Branch,
			Head:         in1Gone.Head,
			StatusDigest: in1Gone.StatusDigest,
		},
	})
	if err != nil || res1.WorktreeAction != "removed" || res1.DirectoryRemoved || !res1.BranchKept || res1.BranchDeleted || res1.Quarantined {
		t.Fatalf("confirmed v1.3 KeepBranch+Expect after local disposal: res=%+v err=%v", res1, err)
	}

	// Session 2: Default + Expect on existing clean checkout refuses NOT_SUPPORTED (WorktreeRefusalAutoMoveUnsupported),
	// then succeeds cleanly after local directory disposal with DirectoryRemoved=false and BranchDeleted=true.
	s2 := h.session("cr19 v13 default")
	id2, err := h.engine.AttachWorktree(ctx, s2.SessionID, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	in2, err := h.engine.InspectSessionWorktree(ctx, s2.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	hasNoIgnored := false
	_, err = h.client.DeleteSession(ctx, hostapi.DeleteSessionRequest{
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
	if hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("confirmed v1.3 Default+Expect on existing dir: err=%v, want NOT_SUPPORTED", err)
	}
	if d, ok := hostapi.DecodeWorktreeRefusalDetails(err); !ok || d.Reason != hostapi.WorktreeRefusalAutoMoveUnsupported {
		t.Fatalf("Default+Expect refusal details: ok=%v details=%+v err=%v", ok, d, err)
	}
	gitRun(h.workspace, "worktree", "remove", "--force", id2.Path)
	in2Gone, err := h.engine.InspectSessionWorktree(ctx, s2.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	res2, err := h.client.DeleteSession(ctx, hostapi.DeleteSessionRequest{
		Scope: h.client.Session(s2.SessionID),
		Expect: &hostapi.WorktreeExpectation{
			RuntimeKind:  in2Gone.RuntimeKind,
			Role:         in2Gone.Role,
			Branch:       in2Gone.Branch,
			Head:         in2Gone.Head,
			StatusDigest: in2Gone.StatusDigest,
		},
	})
	if err != nil || res2.WorktreeAction != "removed" || res2.DirectoryRemoved || !res2.BranchDeleted {
		t.Fatalf("confirmed v1.3 Default+Expect after local dir disposal: res=%+v err=%v", res2, err)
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
