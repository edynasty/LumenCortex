package host_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

// TestCR19ScopeClosure_HostDeleteRefusesExistingCheckoutWithoutSilentConversion verifies that Host
// DeleteSession refuses any operation that would move or remove an existing checkout directory
// pre-effect with NOT_SUPPORTED / worktree_auto_move_unsupported, never silently converts delete
// into unbind/retain, and keeps the session, checkout, and branch intact.
func TestCR19ScopeClosure_HostDeleteRefusesExistingCheckoutWithoutSilentConversion(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, answer("done"), harnessOptions{git: true})

	s := h.session("existing-checkout")
	wt, err := h.engine.AttachWorktree(ctx, s.SessionID, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	in, err := h.engine.InspectSessionWorktree(ctx, s.SessionID)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name        string
		req         hostapi.DeleteSessionRequest
		wantDetails bool
	}{
		{
			name: "default_plain",
			req:  hostapi.DeleteSessionRequest{Scope: h.client.Session(s.SessionID)},
		},
		{
			name:        "default_with_confirm_details",
			req:         hostapi.DeleteSessionRequest{Scope: h.client.Session(s.SessionID), RequiredCapabilities: []string{hostapi.CapSessionDeleteConfirm}},
			wantDetails: true,
		},
		{
			name:        "keep_branch_with_confirm_details",
			req:         hostapi.DeleteSessionRequest{Scope: h.client.Session(s.SessionID), KeepBranch: true, RequiredCapabilities: []string{hostapi.CapSessionDeleteConfirm}},
			wantDetails: true,
		},
		{
			name: "keep_branch_expect",
			req: hostapi.DeleteSessionRequest{
				Scope:      h.client.Session(s.SessionID),
				KeepBranch: true,
				Expect: &hostapi.WorktreeExpectation{
					Head:             in.Head,
					StatusDigest:     in.StatusDigest,
					CheckoutIdentity: in.CheckoutIdentity,
				},
			},
			wantDetails: true,
		},
		{
			name: "discard_with_confirm_details",
			req: hostapi.DeleteSessionRequest{
				Scope:                h.client.Session(s.SessionID),
				RequiredCapabilities: []string{hostapi.CapSessionDeleteConfirm},
				Discard:              &hostapi.WorktreeDiscard{ExpectHead: in.Head, ExpectStatusDigest: in.StatusDigest},
			},
			wantDetails: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := h.client.DeleteSession(ctx, tc.req)
			var herr *hostapi.Error
			if !errors.As(err, &herr) || herr.Code != hostapi.CodeNotSupported {
				t.Fatalf("DeleteSession(%s) err=%v, want NOT_SUPPORTED", tc.name, err)
			}
			if tc.wantDetails {
				var details hostapi.WorktreeRefusalDetails
				if len(herr.Details) == 0 || json.Unmarshal(herr.Details, &details) != nil {
					t.Fatalf("DeleteSession(%s) missing refusal details: %+v", tc.name, herr)
				}
				if details.Reason != hostapi.WorktreeRefusalAutoMoveUnsupported {
					t.Fatalf("DeleteSession(%s) reason=%q, want %q", tc.name, details.Reason, hostapi.WorktreeRefusalAutoMoveUnsupported)
				}
			} else if len(herr.Details) != 0 {
				t.Fatalf("DeleteSession(%s) unexpectedly emitted 1.3 details without opt-in: %s", tc.name, herr.Details)
			}
			// Session must still exist and remain bound (no silent conversion to unbind/retain).
			if _, _, err := h.engine.Session(ctx, s.SessionID); err != nil {
				t.Fatalf("session must stay alive after refusal: %v", err)
			}
			rt, err := h.engine.SessionRuntime(ctx, s.SessionID)
			if err != nil || rt.Kind != runtime.RuntimeWorktree {
				t.Fatalf("session binding must stay intact: rt=%+v err=%v", rt, err)
			}
			if _, err := os.Stat(wt.Path); err != nil {
				t.Fatalf("checkout directory must remain intact: %v", err)
			}
		})
	}
}

// TestCR19ScopeClosure_HostQuarantineRestoreRemovedAndReadOnlyPreserved verifies that Host API 1.3
// does not advertise or execute worktree.quarantine.restore, while retaining workspace-scoped
// read-only list and inspect.
func TestCR19ScopeClosure_HostQuarantineRestoreRemovedAndReadOnlyPreserved(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, answer("done"), harnessOptions{git: true})
	id, bound := seedHistoricalVaultItem(t, h)

	// Handshake response must advertise read capability and explicitly report restore as unsupported.
	raw, _ := json.Marshal(hostapi.HandshakeRequest{ClientName: "scope-closure-test", ClientVersion: "1.0.0", HostAPI: "1.3"})
	respRaw, herr := h.newTransport(t).Call(ctx, hostapi.MethodHandshake, raw)
	if herr != nil {
		t.Fatalf("Handshake: %+v", herr)
	}
	var hs hostapi.HandshakeResponse
	if err := json.Unmarshal(respRaw, &hs); err != nil {
		t.Fatalf("unmarshal handshake: %v", err)
	}
	hasRead, hasRestoreSupported, hasRestoreUnsupported := false, false, false
	for _, capStatus := range hs.Capabilities {
		if capStatus.Name == hostapi.CapQuarantineRead && capStatus.Supported {
			hasRead = true
		}
		if capStatus.Name == hostapi.CapQuarantineRestore {
			if capStatus.Supported {
				hasRestoreSupported = true
			} else {
				hasRestoreUnsupported = true
			}
		}
	}
	if !hasRead || hasRestoreSupported || !hasRestoreUnsupported {
		t.Fatalf("capabilities=%+v, want read=supported restore=unsupported", hs.Capabilities)
	}

	// List and inspect work read-only.
	listRes, err := h.client.QuarantineList(ctx, hostapi.QuarantineListRequest{Scope: h.client.Workspace()})
	if err != nil || len(listRes.Items) != 1 || listRes.Items[0].QuarantineID != id {
		t.Fatalf("QuarantineList res=%+v err=%v", listRes, err)
	}
	inspRes, err := h.client.QuarantineInspect(ctx, hostapi.QuarantineItemRequest{Scope: h.client.Workspace(), QuarantineID: id})
	if err != nil || inspRes.QuarantineID != id {
		t.Fatalf("QuarantineInspect res=%+v err=%v", inspRes, err)
	}

	// Host restore is rejected with NOT_SUPPORTED (never silently succeeds or moves anything).
	if _, err := h.client.QuarantineRestore(ctx, hostapi.QuarantineItemRequest{Scope: h.client.Workspace(), QuarantineID: id}); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("client QuarantineRestore err=%v, want NOT_SUPPORTED", err)
	}
	if _, e := h.raw(hostapi.MethodQuarantineRestore, `{"scope":`+wsScope(h)+`,"quarantineId":"`+id+`"}`); e == nil || e.Code != hostapi.CodeNotSupported {
		t.Fatalf("raw QuarantineRestore err=%+v, want NOT_SUPPORTED", e)
	}
	// Vault data and control record remain untouched.
	vaultItemEnv := filepath.Join(filepath.Dir(bound), ".lc-quarantine-vault", id, ".env")
	if b, err := os.ReadFile(vaultItemEnv); err != nil || string(b) != "TOKEN=vault\n" {
		t.Fatalf("vault item altered: raw=%q err=%v", string(b), err)
	}
}

// TestCR19ScopeClosure_HostSafeDeleteTruthfulAfterLocalRemoval verifies that Host DeleteSession
// succeeds for local sessions and for worktree owners after trusted local directory removal,
// reporting DirectoryRemoved=false truthfully.
func TestCR19ScopeClosure_HostSafeDeleteTruthfulAfterLocalRemoval(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, answer("done"), harnessOptions{git: true})

	// Local session.
	local := h.session("local-ok")
	localRes, err := h.client.DeleteSession(ctx, hostapi.DeleteSessionRequest{Scope: h.client.Session(local.SessionID)})
	if err != nil || localRes.DirectoryRemoved || localRes.BranchDeleted || localRes.Quarantined {
		t.Fatalf("local DeleteSession res=%+v err=%v", localRes, err)
	}

	// Worktree owner after trusted local directory removal:
	// first refuses PRECONDITION_FAILED while registration still exists, then succeeds once target registration is resolved.
	owned := h.session("owned-removed-locally")
	wt, err := h.engine.AttachWorktree(ctx, owned.SessionID, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(wt.Path); err != nil {
		t.Fatal(err)
	}
	_, err = h.client.DeleteSession(ctx, hostapi.DeleteSessionRequest{Scope: h.client.Session(owned.SessionID)})
	if hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("owned DeleteSession while registration pending err=%v, want PRECONDITION_FAILED", err)
	}
	cmd := exec.Command("git", "worktree", "prune", "--expire", "now")
	cmd.Dir = h.workspace
	if out, gerr := cmd.CombinedOutput(); gerr != nil {
		t.Fatalf("git worktree prune: %v\n%s", gerr, out)
	}
	ownedRes, err := h.client.DeleteSession(ctx, hostapi.DeleteSessionRequest{Scope: h.client.Session(owned.SessionID)})
	if err != nil {
		t.Fatalf("owned DeleteSession after local removal and registration resolution err=%v", err)
	}
	if ownedRes.DirectoryRemoved || !ownedRes.BranchDeleted || ownedRes.Quarantined {
		t.Fatalf("owned DeleteSession result not truthful: %+v", ownedRes)
	}
}
