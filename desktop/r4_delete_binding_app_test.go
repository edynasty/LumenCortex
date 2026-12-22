package main

import (
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex-Desktop/internal/backend"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// wantStale asserts the Wails boundary's pre-dispatch stale stop: no result, no error, and the typed
// refusal the cleanup dialog acts on (backend.WorktreeRefusalStale).
func wantStale(t *testing.T, what string, refusal *backend.WorktreeRefusal, hasResult bool, err error) {
	t.Helper()
	if err != nil || refusal == nil || refusal.Code != backend.WorktreeRefusalStale || hasResult {
		t.Fatalf("%s = refusal %+v hasResult=%v err=%v; want a stale refusal, no result, no error", what, refusal, hasResult, err)
	}
}

// R3-SOL-07: Wails App boundary MUST enforce mandatory owner binding on DeleteSession and
// RemoveSessionWorktree (fail-closed on unbound calls AND stale workspace/generation/token calls,
// even when Workspace A and Workspace B contain the exact same sessionId).
func TestR4AppBoundaryEnforcesDeleteRemoveBinding(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())

	wsA := t.TempDir()
	wsB := t.TempDir()

	app := newTestApp(t)
	t.Cleanup(func() { app.shutdown(t.Context()) })

	// 1. Open A and create session S.
	stateA, err := app.OpenWorkspace(wsA)
	if err != nil {
		t.Fatalf("OpenWorkspace A: %v", err)
	}
	if stateA.WorkspaceGeneration == 0 {
		t.Fatalf("expected non-zero WorkspaceGeneration from App.OpenWorkspace")
	}
	sessA, err := app.CreateSession("app-A-session")
	if err != nil {
		t.Fatalf("CreateSession A: %v", err)
	}

	// 2. Unbound DeleteSession / RemoveSessionWorktree at the Wails App boundary MUST fail closed!
	{
		out, err := app.DeleteSession(sessA.ID, backend.WorktreeCleanup{})
		wantStale(t, "unbound App.DeleteSession", out.Refusal, out.Result != nil, err)
	}
	{
		out, err := app.RemoveSessionWorktree(sessA.ID, backend.WorktreeCleanup{})
		wantStale(t, "unbound App.RemoveSessionWorktree", out.Refusal, out.Result != nil, err)
	}

	// 3. Seed B with the EXACT SAME sessionId.
	if _, err := app.OpenWorkspace(wsB); err != nil {
		t.Fatalf("OpenWorkspace B (seed): %v", err)
	}
	sessB, err := app.CreateSession("app-B-precious")
	if err != nil {
		t.Fatalf("CreateSession B: %v", err)
	}
	// Close B before asking the test fixture Engine for its state location and rekeying the row.
	if _, err := app.OpenWorkspace(wsA); err != nil {
		t.Fatalf("reopen A: %v", err)
	}
	probe, err := lcx.Open(lcx.Options{Workspace: wsB, DeferScheduler: true})
	if err != nil {
		t.Fatal(err)
	}
	dbB := filepath.Join(probe.StateInfo().Path, "lumencortex.db")
	if err := probe.Close(); err != nil {
		t.Fatal(err)
	}
	sql := "PRAGMA foreign_keys = OFF; " +
		"UPDATE sessions SET id = '" + sessA.ID + "' WHERE id = '" + sessB.ID + "';"
	if out, err := exec.Command("sqlite3", dbB, sql).CombinedOutput(); err != nil {
		t.Fatalf("sqlite3 rekey B: %v\n%s", err, string(out))
	}

	// 4. Inspect S while on A, then switch App to B -> submitting A's bound Delete/Remove MUST refuse!
	inspA, err := app.InspectSessionWorktree(sessA.ID)
	if err != nil {
		t.Fatalf("App.InspectSessionWorktree A: %v", err)
	}
	if _, err := app.OpenWorkspace(wsB); err != nil {
		t.Fatalf("OpenWorkspace B: %v", err)
	}
	gotB, err := app.GetSession(sessA.ID)
	if err != nil || gotB.Goal != "app-B-precious" {
		t.Fatalf("expected B to hold shared sessionId %s: got=%+v err=%v", sessA.ID, gotB, err)
	}

	staleDelete := backend.WorktreeCleanup{
		ExpectedWorkspace:           inspA.Workspace,
		ExpectedWorkspaceGeneration: inspA.WorkspaceGeneration,
		ExpectedCheckoutIdentity:    inspA.CheckoutIdentity,
		ExpectedOperation:           "delete",
		InspectionToken:             inspA.InspectionToken,
	}
	{
		out, err := app.DeleteSession(sessA.ID, staleDelete)
		wantStale(t, "stale A App.DeleteSession on B", out.Refusal, out.Result != nil, err)
	}
	staleRemove := staleDelete
	staleRemove.ExpectedOperation = "remove"
	{
		out, err := app.RemoveSessionWorktree(sessA.ID, staleRemove)
		wantStale(t, "stale A App.RemoveSessionWorktree on B", out.Refusal, out.Result != nil, err)
	}

	// B's session is still completely intact!
	stillB, err := app.GetSession(sessA.ID)
	if err != nil || stillB.Goal != "app-B-precious" {
		t.Fatalf("B session was modified after stale A call: %+v, %v", stillB, err)
	}

	// 5. Properly inspected & bound DeleteSession on active B succeeds!
	inspB, err := app.InspectSessionWorktree(sessA.ID)
	if err != nil {
		t.Fatalf("App.InspectSessionWorktree B: %v", err)
	}
	validDelete := backend.WorktreeCleanup{
		ExpectedWorkspace:           inspB.Workspace,
		ExpectedWorkspaceGeneration: inspB.WorkspaceGeneration,
		ExpectedCheckoutIdentity:    inspB.CheckoutIdentity,
		ExpectedOperation:           "delete",
		InspectionToken:             inspB.InspectionToken,
	}
	if _, err := app.InspectSessionWorktree(sessA.ID); err != nil { // the dialog's re-read (OPUS-R5-D01)
		t.Fatal(err)
	}
	out, err := app.DeleteSession(sessA.ID, validDelete)
	if err != nil || out.Result == nil {
		t.Fatalf("valid bound App.DeleteSession on B failed: outcome=%+v err=%v", out, err)
	}
}
