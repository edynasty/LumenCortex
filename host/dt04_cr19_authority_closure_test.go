package host

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

// Workpack B (VD03 — Principle D5): Real Embedded grant revocation (via SetGrants) must refuse DeleteHostSession
// BEFORE any request-triggered quarantine recovery move executes, leaving the quarantined checkout untouched on disk
// and truthfully classifying the failure as ProvablyPreEffect=true.
func TestCR19AuthorityRealEmbeddedRevokedGrantNeverMovesQuarantinedCheckout(t *testing.T) {
	f := newLinearFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*linearBound)
	defer cancel()
	ws := f.h.facade.WorkspacePath()

	// Add git repo fixture with ignored .env in worktree
	for _, args := range [][]string{{"init", "-q"}, {"config", "user.email", "test@example.com"}, {"config", "user.name", "test"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = ws
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(ws, ".gitignore"), []byte(".env\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", ".gitignore"}, {"commit", "-qm", "init"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = ws
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}

	id := f.session("revoked-recovery")
	identity, err := f.engine.AttachWorktree(ctx, id, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(identity.Path, ".env"), []byte("TOKEN=keep\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	in, err := f.engine.InspectSessionWorktree(ctx, id)
	if err != nil {
		t.Fatal(err)
	}

	// Simulate an interrupted cleanup left at .lc-quarantine-<name>-<hex> via real git worktree move.
	qPath := filepath.Join(filepath.Dir(identity.Path), ".lc-quarantine-"+filepath.Base(identity.Path)+"-deadbeef87654321")
	cmd := exec.Command("git", "worktree", "move", identity.Path, qPath)
	cmd.Dir = ws
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git worktree move: %v: %s", err, out)
	}

	// Capture grant before revocation, then revoke via real Embedded.SetGrants.
	g, err := f.h.gate.Capture(hostapi.CapSessionsDelete)
	if err != nil {
		t.Fatal(err)
	}
	scope := hostapi.Scope{WorkspaceID: f.h.WorkspaceID(), SessionID: id}
	guard, err := f.env().mutationGuard(context.WithValue(ctx, callGrantKey{}, g), hostapi.CapSessionsDelete, scope, true)
	if err != nil {
		t.Fatal(err)
	}
	f.h.SetGrants(allBut(hostapi.CapSessionsDelete))

	_, delErr := f.engine.DeleteHostSession(ctx, id, runtime.WorktreeCleanup{KeepBranch: true, Expect: in.Expectation()}, guard)
	if hostapi.CodeOf(delErr) != hostapi.CodePermissionDenied {
		t.Fatalf("expected PERMISSION_DENIED under revoked real Embedded grant, got: %v", delErr)
	}
	if _, err := os.Lstat(identity.Path); !os.IsNotExist(err) {
		t.Fatalf("revoked Embedded grant still moved checkout back to bound path: %v", err)
	}
	if _, err := os.Lstat(qPath); err != nil {
		t.Fatalf("quarantined checkout moved despite revoked Embedded grant: %v", err)
	}
	cls := runtime.ClassifyCleanupError(delErr)
	if cls.Stage != runtime.DeleteStagePreflight || cls.SideEffectStarted || !cls.ProvablyPreEffect {
		t.Fatalf("revoked Embedded grant with zero moves must classify ProvablyPreEffect=true: %+v", cls)
	}

	// Now re-grant and verify under DT04-CR-19 Sol Option A that even an authorized delete refuses
	// automated interrupted-cleanup recovery BEFORE any move (NOT_SUPPORTED, ProvablyPreEffect=true),
	// leaving the quarantined checkout untouched at qPath for trusted local manual recovery.
	f.h.SetGrants(append(allBut(hostapi.CapSessionsDelete), hostapi.CapSessionsDelete))
	g2, err := f.h.gate.Capture(hostapi.CapSessionsDelete)
	if err != nil {
		t.Fatal(err)
	}
	guard2, err := f.env().mutationGuard(context.WithValue(ctx, callGrantKey{}, g2), hostapi.CapSessionsDelete, scope, true)
	if err != nil {
		t.Fatal(err)
	}
	_, delErr2 := f.engine.DeleteHostSession(ctx, id, runtime.WorktreeCleanup{}, guard2)
	if !errors.Is(delErr2, runtime.ErrWorktreeAutoMoveUnsupported) || f.h.facade.mapError(delErr2).Code != hostapi.CodeNotSupported {
		t.Fatalf("authorized delete over pending quarantine recovery: %v, want ErrWorktreeAutoMoveUnsupported -> NOT_SUPPORTED", delErr2)
	}
	if _, err := os.Lstat(identity.Path); !os.IsNotExist(err) {
		t.Fatalf("authorized delete must NOT automatically move checkout back to bound path: %v", err)
	}
	if raw, err := os.ReadFile(filepath.Join(qPath, ".env")); err != nil || string(raw) != "TOKEN=keep\n" {
		t.Fatalf("quarantined checkout was altered: %q %v", raw, err)
	}
	cls2 := runtime.ClassifyCleanupError(delErr2)
	if cls2.Stage != runtime.DeleteStagePreflight || cls2.SideEffectStarted || !cls2.ProvablyPreEffect {
		t.Fatalf("pre-effect refusal of automated recovery must classify ProvablyPreEffect=true: %+v", cls2)
	}
}
