package host_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

// seedHistoricalVaultItem seeds a realistic historical control-verified vault item (such as one left by an
// earlier build before DT04-CR-19 Sol Option A contracted automated checkout moves) without invoking automated
// deletion, returning the vault item id and the checkout's original bound path.
func seedHistoricalVaultItem(t *testing.T, h *harness) (string, string) {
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
	id := "qv-20261205T000000Z-0123456789abcdef"
	vaultDir := filepath.Join(filepath.Dir(identity.Path), ".lc-quarantine-vault")
	if err := os.MkdirAll(vaultDir, 0o700); err != nil {
		t.Fatal(err)
	}
	itemDir := filepath.Join(vaultDir, id)
	if err := os.Rename(identity.Path, itemDir); err != nil {
		t.Fatal(err)
	}
	metaDir := filepath.Join(h.engine.StateInfo().Path, "quarantine-meta")
	if err := os.MkdirAll(metaDir, 0o700); err != nil {
		t.Fatal(err)
	}
	meta := runtime.QuarantinedWorktree{
		ID:                id,
		State:             runtime.QuarantineStateQuarantined,
		Workspace:         h.engine.StateInfo().Workspace,
		SessionID:         s.SessionID,
		Owner:             s.SessionID,
		OriginalPath:      identity.Path,
		Branch:            in.Branch,
		Head:              in.Head,
		Mode:              "keep_branch",
		StatusDigest:      in.StatusDigest,
		TreeWitnessDigest: in.TreeWitness,
		CheckoutIdentity:  in.CheckoutIdentity,
		IgnoredFiles:      []string{".env"},
		EntryCount:        2,
		SizeBytes:         12,
		QuarantinedAt:     time.Now().UTC(),
	}
	raw, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(metaDir, id+".json"), append(raw, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	return id, identity.Path
}

// DT04-CR-19 D3 + Sol Option A: a 1.3 consumer lists and inspects its workspace's historical vault items through
// the Host API without leaking vault paths; automated Host Restore is explicitly unsupported (NOT_SUPPORTED on
// both client and server), leaving the vault item and its control record intact for trusted local recovery.
func TestCR19HostQuarantineListInspectAndRestoreRefused(t *testing.T) {
	h := newHarness(t, answer("done"), harnessOptions{git: true})
	ctx := context.Background()
	id, bound := seedHistoricalVaultItem(t, h)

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
		if strings.HasPrefix(m.Name, "worktree.quarantine.") && m.Name != hostapi.MethodQuarantineList && m.Name != hostapi.MethodQuarantineInspect {
			t.Fatalf("unexpected vault method %s (MethodQuarantineRestore must not be in catalog)", m.Name)
		}
	}

	// Automated Host Restore is refused by both the typed client and direct raw server Call with NOT_SUPPORTED.
	if _, err := h.client.QuarantineRestore(ctx, hostapi.QuarantineItemRequest{Scope: h.client.Workspace(), QuarantineID: id}); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("client QuarantineRestore: %v, want NOT_SUPPORTED", err)
	}
	if _, e := h.raw(hostapi.MethodQuarantineRestore, `{"scope":`+wsScope(h)+`,"quarantineId":"`+id+`"}`); e == nil || e.Code != hostapi.CodeNotSupported {
		t.Fatalf("raw server QuarantineRestore: %v, want NOT_SUPPORTED", e)
	}
	// Vault item and its .env remain intact after refused restore.
	if _, err := os.Lstat(bound); !os.IsNotExist(err) {
		t.Fatalf("refused restore moved item back to bound path: %v", err)
	}
	if list, err = h.client.QuarantineList(ctx, hostapi.QuarantineListRequest{Scope: h.client.Workspace()}); err != nil || len(list.Items) != 1 || list.Usage.Entries != 1 {
		t.Fatalf("list after refused restore: %+v %v", list, err)
	}
	if b, err := os.ReadFile(filepath.Join(filepath.Dir(bound), ".lc-quarantine-vault", id, ".env")); err != nil || string(b) != "TOKEN=vault\n" {
		t.Fatalf("vaulted .env altered after refused restore: %q %v", b, err)
	}
}

// The read-only vault methods are 1.3 only and capability-gated on the server, whatever a client sends.
func TestCR19HostQuarantineNegotiationAndGrants(t *testing.T) {
	t.Run("1.2 consumer", func(t *testing.T) {
		h := newHarness(t, answer("done"), harnessOptions{git: true})
		h.server = h.newTransport(t)
		raw, _ := json.Marshal(hostapi.HandshakeRequest{ClientName: "old", ClientVersion: "1", HostAPI: "1.2"})
		if _, err := h.server.Call(context.Background(), hostapi.MethodHandshake, raw); err != nil {
			t.Fatal(err)
		}
		// SOL-CR19-03 / FAR-05: a hand-crafted 1.3 delete is refused; a plain delete on an existing worktree
		// directory refuses NOT_SUPPORTED under Sol Option A; once the directory is absent, a plain 1.2 delete
		// succeeds without carrying 1.3 fields.
		s := h.session("old consumer")
		identity, err := h.engine.AttachWorktree(context.Background(), s.SessionID, "HEAD")
		if err != nil {
			t.Fatal(err)
		}
		if _, e := h.raw(hostapi.MethodDeleteSession, `{"scope":`+sessScope(h, s.SessionID)+`,"expect":{"head":"x","statusDigest":"y"}}`); e == nil || e.Code != hostapi.CodeNotSupported {
			t.Fatalf("1.3 expect from a 1.2 consumer: %v, want NOT_SUPPORTED", e)
		}
		if _, e := h.raw(hostapi.MethodDeleteSession, `{"scope":`+sessScope(h, s.SessionID)+`}`); e == nil || e.Code != hostapi.CodeNotSupported {
			t.Fatalf("1.2 delete over existing worktree dir: %v, want NOT_SUPPORTED", e)
		}
		if err := os.RemoveAll(identity.Path); err != nil {
			t.Fatal(err)
		}
		// Absent directory with pending Git registration refuses PRECONDITION_FAILED without 1.3 details on 1.2.
		if _, e := h.raw(hostapi.MethodDeleteSession, `{"scope":`+sessScope(h, s.SessionID)+`}`); e == nil || e.Code != hostapi.CodePreconditionFailed || len(e.Details) != 0 {
			t.Fatalf("1.2 delete with pending registration: %+v, want plain PRECONDITION_FAILED", e)
		}
		cmd := exec.Command("git", "worktree", "prune", "--expire", "now")
		cmd.Dir = h.workspace
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git worktree prune: %v\n%s", err, out)
		}
		out, e := h.raw(hostapi.MethodDeleteSession, `{"scope":`+sessScope(h, s.SessionID)+`}`)
		if e != nil || strings.Contains(string(out), "quarantined") || strings.Contains(string(out), "ignoredFiles") || !strings.Contains(string(out), `"worktreeAction":"removed"`) || strings.Contains(string(out), `"directoryRemoved":true`) {
			t.Fatalf("1.2 delete response %s %v carries 1.3 fields, lied about directoryRemoved, or did not complete", out, e)
		}
		for _, m := range []string{hostapi.MethodQuarantineList, hostapi.MethodQuarantineInspect, hostapi.MethodQuarantineRestore} {
			if _, e := h.raw(m, `{"scope":`+wsScope(h)+`,"quarantineId":"qv-x"}`); e == nil || e.Code != hostapi.CodeNotSupported {
				t.Fatalf("%s from a 1.2 consumer: %v, want NOT_SUPPORTED", m, e)
			}
		}
	})
	t.Run("read grant works and restore stays unsupported", func(t *testing.T) {
		h := newHarness(t, answer("done"), harnessOptions{git: true, grants: []string{
			hostapi.CapSessionsRead, hostapi.CapSessionsWrite, hostapi.CapSessionsDelete, hostapi.CapSessionDeleteConfirm, hostapi.CapWorkspace, hostapi.CapQuarantineRead,
		}})
		id, _ := seedHistoricalVaultItem(t, h)
		if _, err := h.client.QuarantineList(context.Background(), hostapi.QuarantineListRequest{Scope: h.client.Workspace()}); err != nil {
			t.Fatal(err)
		}
		if _, e := h.raw(hostapi.MethodQuarantineRestore, `{"scope":`+wsScope(h)+`,"quarantineId":"`+id+`"}`); e == nil || e.Code != hostapi.CodeNotSupported {
			t.Fatalf("restore under Sol Option A: %v, want NOT_SUPPORTED", e)
		}
		if list, err := h.client.QuarantineList(context.Background(), hostapi.QuarantineListRequest{Scope: h.client.Workspace()}); err != nil || len(list.Items) != 1 {
			t.Fatalf("a refused restore moved the item: %+v %v", list, err)
		}
	})
}
