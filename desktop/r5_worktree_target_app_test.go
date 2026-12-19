package main

// HB-S08 Round 5, Workpack D at the Wails boundary: an owner checkout is only removed when the
// confirmation names the HEAD and status digest Desktop inspected, and a discard is only sent for a
// target Core would honor it for. Both are Desktop's own refusals before dispatch (Core 9ccc200 has no
// identity compare-and-swap for a non-discard cleanup); Core's lease and matrix stay the authority.

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex-Desktop/internal/backend"
)

func newAppWorktreeFixture(t *testing.T) (*App, string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init")
	git("config", "user.email", "test@example.com")
	git("config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "README.md")
	git("commit", "-m", "initial")

	app := NewApp()
	t.Cleanup(func() { app.shutdown(t.Context()) })
	if _, err := app.OpenWorkspace(root); err != nil {
		t.Fatal(err)
	}
	return app, root
}

func TestR5AppRefusesOwnerRemovalWithoutInspectedIdentity(t *testing.T) {
	app, _ := newAppWorktreeFixture(t)
	session, err := app.CreateSessionWithRuntime("owner removal at the boundary", nil, backend.RuntimeWorktree, "HEAD")
	if err != nil || session.ID == "" || session.WorktreeError != "" {
		t.Fatalf("create worktree session: %+v, %v", session, err)
	}
	insp, err := app.InspectSessionWorktree(session.ID)
	if err != nil || insp.Role != "owner" || !insp.Exists || insp.Head == "" || insp.CheckoutIdentity == "" || insp.Path != "" {
		t.Fatalf("inspection = %+v, %v", insp, err)
	}

	checkout, err := app.backend.SessionCheckoutRoot(t.Context(), session.ID)
	if err != nil {
		t.Fatal(err)
	}
	base := backend.WorktreeCleanup{
		ExpectedWorkspace:           insp.Workspace,
		ExpectedWorkspaceGeneration: insp.WorkspaceGeneration,
		ExpectedCheckoutIdentity:    insp.CheckoutIdentity,
		ExpectedOperation:           "delete",
		InspectionToken:             insp.InspectionToken,
	}
	if out, err := app.DeleteSession(session.ID, base); err != nil || out.Refusal == nil || out.Refusal.Code != backend.WorktreeRefusalStale || out.Result != nil {
		t.Fatalf("owner removal without head/digest = %+v, %v; want a stale refusal", out, err)
	}
	other := base
	other.ExpectedHead = insp.Head
	other.ExpectedStatusDigest = "sha256:another"
	if out, err := app.DeleteSession(session.ID, other); err != nil || out.Refusal == nil || out.Refusal.Code != backend.WorktreeRefusalStale || out.Result != nil {
		t.Fatalf("owner removal with another digest = %+v, %v; want a stale refusal", out, err)
	}
	if _, err := os.Stat(checkout); err != nil {
		t.Fatalf("refused removals changed the checkout: %v", err)
	}
	if _, err := app.GetSession(session.ID); err != nil {
		t.Fatalf("refused removals changed the session: %v", err)
	}

	valid := base
	valid.ExpectedHead = insp.Head
	valid.ExpectedStatusDigest = insp.StatusDigest
	if _, err := app.InspectSessionWorktree(session.ID); err != nil { // the dialog's re-read (OPUS-R5-D01)
		t.Fatal(err)
	}
	out, err := app.DeleteSession(session.ID, valid)
	if err != nil || out.Result != nil || out.Refusal == nil || out.Refusal.Code != backend.WorktreeRefusalAutoMoveUnsupported {
		t.Fatalf("valid bound delete = %+v, %v", out, err)
	}
	if _, err := os.Stat(checkout); err != nil {
		t.Fatalf("Core changed the checkout despite refusal: %v", err)
	}
}

func TestR5AppRefusesDiscardForLocalSession(t *testing.T) {
	app, _ := newAppWorktreeFixture(t)
	session, err := app.CreateSession("local target at the boundary")
	if err != nil {
		t.Fatal(err)
	}
	insp, err := app.InspectSessionWorktree(session.ID)
	if err != nil || insp.Role != "" || insp.CheckoutIdentity != "" {
		t.Fatalf("local inspection = %+v, %v", insp, err)
	}
	cleanup := backend.WorktreeCleanup{
		ExpectedWorkspace:           insp.Workspace,
		ExpectedWorkspaceGeneration: insp.WorkspaceGeneration,
		ExpectedOperation:           "delete",
		InspectionToken:             insp.InspectionToken,
		Discard:                     &backend.WorktreeDiscard{ExpectHead: "head", ExpectStatusDigest: "digest"},
	}
	if out, err := app.DeleteSession(session.ID, cleanup); err != nil || out.Refusal == nil || out.Refusal.Code != backend.WorktreeRefusalStale || out.Result != nil {
		t.Fatalf("discard for a local target = %+v, %v; want a stale refusal", out, err)
	}
	if _, err := app.GetSession(session.ID); err != nil {
		t.Fatalf("refused discard changed the session: %v", err)
	}
}
