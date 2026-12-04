package host_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

// vaultedSession deletes an attached session whose checkout holds an ignored .env with a confirmed Expect, so the
// checkout is retained in the quarantine vault, and returns the vault item id and the checkout's bound path.
func vaultedSession(t *testing.T, h *harness) (string, string) {
	t.Helper()
	ctx := context.Background()
	for _, args := range [][]string{{"add", ".gitignore"}, {"commit", "-qm", "ignore .env"}} {
		if args[0] == "add" {
			if err := os.WriteFile(filepath.Join(h.workspace, ".gitignore"), []byte(".env\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.Command("git", args...)
		cmd.Dir = h.workspace
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	s := h.session("vault")
	identity, err := h.engine.AttachWorktree(ctx, s.SessionID, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(identity.Path, ".env"), []byte("TOKEN=vault\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	in, err := h.engine.InspectSessionWorktree(ctx, s.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	yes := true
	res, err := h.client.DeleteSession(ctx, hostapi.DeleteSessionRequest{Scope: h.client.Session(s.SessionID), KeepBranch: true, Expect: &hostapi.WorktreeExpectation{
		RuntimeKind: in.RuntimeKind, Role: in.Role, Branch: in.Branch, CheckoutIdentity: in.CheckoutIdentity,
		Head: in.Head, StatusDigest: in.StatusDigest, HasIgnored: &yes,
	}})
	if err != nil || !res.Quarantined || res.QuarantineID == "" {
		t.Fatalf("confirmed delete into the vault: %+v %v", res, err)
	}
	return res.QuarantineID, identity.Path
}

// DT04-CR-19 D3: a 1.3 consumer lists, inspects and restores its workspace's vault items through the Host API; no
// response carries a vault path, a restore is files-only and lands where Core chooses, and nothing offers a delete.
func TestCR19HostQuarantineListInspectRestore(t *testing.T) {
	h := newHarness(t, answer("done"), harnessOptions{git: true})
	ctx := context.Background()
	id, bound := vaultedSession(t, h)

	list, err := h.client.QuarantineList(ctx, hostapi.QuarantineListRequest{Scope: h.client.Workspace()})
	if err != nil || len(list.Items) != 1 || list.Items[0].QuarantineID != id || list.Usage.Entries != 1 || list.Usage.MaxEntries == 0 {
		t.Fatalf("list: %+v %v", list, err)
	}
	item := list.Items[0]
	if item.State != hostapi.QuarantineStateQuarantined || item.IgnoredCount != 1 || item.CurrentBytes == 0 || item.AdmittedEntries == 0 {
		t.Fatalf("item view: %+v", item)
	}
	raw, _ := json.Marshal(list)
	if strings.Contains(string(raw), "lc-quarantine") || strings.Contains(string(raw), filepath.Dir(bound)) {
		t.Fatalf("list leaks a filesystem path: %s", raw)
	}
	got, err := h.client.QuarantineInspect(ctx, hostapi.QuarantineItemRequest{Scope: h.client.Workspace(), QuarantineID: id})
	if err != nil || got.QuarantineID != id || got.TreeWitnessDigest == "" {
		t.Fatalf("inspect: %+v %v", got, err)
	}
	if _, err := h.client.QuarantineInspect(ctx, hostapi.QuarantineItemRequest{Scope: h.client.Workspace(), QuarantineID: "qv-unknown"}); hostapi.CodeOf(err) != hostapi.CodeNotFound {
		t.Fatalf("inspect unknown: %v, want NOT_FOUND", err)
	}
	for _, m := range hostapi.Catalog() {
		if strings.HasPrefix(m.Name, "worktree.quarantine.") && m.Name != hostapi.MethodQuarantineList && m.Name != hostapi.MethodQuarantineInspect && m.Name != hostapi.MethodQuarantineRestore {
			t.Fatalf("unexpected vault method %s", m.Name)
		}
	}

	res, err := h.client.QuarantineRestore(ctx, hostapi.QuarantineItemRequest{Scope: h.client.Workspace(), QuarantineID: id})
	if err != nil || !res.FilesOnly || res.Recovery || res.RestoredPath != bound {
		t.Fatalf("restore: %+v %v, want the free original path %s", res, err, bound)
	}
	if b, err := os.ReadFile(filepath.Join(res.RestoredPath, ".env")); err != nil || string(b) != "TOKEN=vault\n" {
		t.Fatalf("restored .env: %q %v", b, err)
	}
	if _, err := h.client.QuarantineRestore(ctx, hostapi.QuarantineItemRequest{Scope: h.client.Workspace(), QuarantineID: id}); hostapi.CodeOf(err) != hostapi.CodeNotFound {
		t.Fatalf("second restore: %v, want NOT_FOUND", err)
	}
	if list, err = h.client.QuarantineList(ctx, hostapi.QuarantineListRequest{Scope: h.client.Workspace()}); err != nil || len(list.Items) != 0 || list.Usage.Entries != 0 {
		t.Fatalf("list after restore: %+v %v", list, err)
	}
}

// The vault methods are 1.3 only and capability-gated on the server, whatever a client sends.
func TestCR19HostQuarantineNegotiationAndGrants(t *testing.T) {
	t.Run("1.2 consumer", func(t *testing.T) {
		h := newHarness(t, answer("done"), harnessOptions{git: true})
		raw, _ := json.Marshal(hostapi.HandshakeRequest{ClientName: "old", ClientVersion: "1", HostAPI: "1.2"})
		if _, err := h.server.Call(context.Background(), hostapi.MethodHandshake, raw); err != nil {
			t.Fatal(err)
		}
		// SOL-CR19-03 / FAR-05: a hand-crafted 1.3 delete is refused, and a plain delete answers without 1.3 fields.
		s := h.session("old consumer")
		if _, err := h.engine.AttachWorktree(context.Background(), s.SessionID, "HEAD"); err != nil {
			t.Fatal(err)
		}
		if _, e := h.raw(hostapi.MethodDeleteSession, `{"scope":`+sessScope(h, s.SessionID)+`,"expect":{"head":"x","statusDigest":"y"}}`); e == nil || e.Code != hostapi.CodeNotSupported {
			t.Fatalf("1.3 expect from a 1.2 consumer: %v, want NOT_SUPPORTED", e)
		}
		out, e := h.raw(hostapi.MethodDeleteSession, `{"scope":`+sessScope(h, s.SessionID)+`}`)
		if e != nil || strings.Contains(string(out), "quarantined") || strings.Contains(string(out), "ignoredFiles") || !strings.Contains(string(out), `"worktreeAction":"removed"`) {
			t.Fatalf("1.2 delete response %s %v carries 1.3 fields or did not remove", out, e)
		}
		for _, m := range []string{hostapi.MethodQuarantineList, hostapi.MethodQuarantineInspect, hostapi.MethodQuarantineRestore} {
			if _, e := h.raw(m, `{"scope":`+wsScope(h)+`,"quarantineId":"qv-x"}`); e == nil || e.Code != hostapi.CodeNotSupported {
				t.Fatalf("%s from a 1.2 consumer: %v, want NOT_SUPPORTED", m, e)
			}
		}
	})
	t.Run("read without restore grant", func(t *testing.T) {
		h := newHarness(t, answer("done"), harnessOptions{git: true, grants: []string{
			hostapi.CapSessionsRead, hostapi.CapSessionsWrite, hostapi.CapSessionsDelete, hostapi.CapSessionDeleteConfirm, hostapi.CapWorkspace, hostapi.CapQuarantineRead,
		}})
		id, _ := vaultedSession(t, h)
		if _, err := h.client.QuarantineList(context.Background(), hostapi.QuarantineListRequest{Scope: h.client.Workspace()}); err != nil {
			t.Fatal(err)
		}
		if _, e := h.raw(hostapi.MethodQuarantineRestore, `{"scope":`+wsScope(h)+`,"quarantineId":"`+id+`"}`); e == nil || e.Code != hostapi.CodePermissionDenied {
			t.Fatalf("restore without the grant: %v, want PERMISSION_DENIED", e)
		}
		if list, err := h.client.QuarantineList(context.Background(), hostapi.QuarantineListRequest{Scope: h.client.Workspace()}); err != nil || len(list.Items) != 1 {
			t.Fatalf("a refused restore moved the item: %+v %v", list, err)
		}
	})
}
