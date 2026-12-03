package host_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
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
}
