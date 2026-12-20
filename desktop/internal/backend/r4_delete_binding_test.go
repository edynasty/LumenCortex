package backend

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
)

// wantStale asserts Desktop's pre-dispatch stale stop: no result, no error, and the typed refusal the
// cleanup dialog acts on (WorktreeRefusalStale). Nothing was attempted, so the Runtime reports the stop
// as a refusal instead of an opaque error the page could only print: the dialog then re-inspects and
// shows the current state before the user chooses again.
func wantStale(t *testing.T, what string, refusal *WorktreeRefusal, hasResult bool, err error) {
	t.Helper()
	if err != nil || refusal == nil || refusal.Code != WorktreeRefusalStale || hasResult {
		t.Fatalf("%s = refusal %+v hasResult=%v err=%v; want a stale refusal, no result, no error", what, refusal, hasResult, err)
	}
}

func boundCleanupFromInspection(in WorktreeInspection, op string) WorktreeCleanup {
	out := WorktreeCleanup{
		ExpectedWorkspace:           in.Workspace,
		ExpectedWorkspaceGeneration: in.WorkspaceGeneration,
		ExpectedCheckoutIdentity:    in.CheckoutIdentity,
		ExpectedOperation:           op,
		InspectionToken:             in.InspectionToken,
		ExpectedHead:                in.Head,
		ExpectedStatusDigest:        in.StatusDigest,
	}
	if op == "remove" {
		out.InspectionToken = in.RemoveInspectionToken
	}
	if in.Head != "" {
		out.Discard = &WorktreeDiscard{ExpectHead: in.Head, ExpectStatusDigest: in.StatusDigest}
	}
	return out
}

// R3-SOL-07: Inspect S on workspace A, then switch Runtime from A -> B before UI sees the switch.
// Submitting A's DeleteSession / RemoveSessionWorktree MUST fail closed with a stale refusal and
// dispatch 0 Host mutations to B. (The earlier SQLite rekey seeding the same sessionID into B used
// the removed in-process Engine's DB path; the owner-binding guard refuses on workspace/generation
// before consulting sessionID in B.)
func TestR4DeleteRemoveRejectsStaleWorkspaceSameSessionID(t *testing.T) {
	ctx := context.Background()
	useConfigDir(t)

	wsA := setupGitWorkspace(t)
	wsB := setupGitWorkspace(t)

	r := newTestRuntime(t)
	t.Cleanup(func() { _ = r.Close() })

	// 1. Open workspace A and create session S (with a real worktree).
	stateA, err := r.OpenWorkspace(ctx, wsA)
	if err != nil {
		t.Fatalf("open A: %v", err)
	}
	if stateA.WorkspaceGeneration == 0 {
		t.Fatalf("stateA.WorkspaceGeneration = 0, want > 0")
	}
	trustOpen(t, r)
	sessA, err := r.CreateSessionWithRuntime(ctx, "workspace-A-target", nil, RuntimeWorktree, "HEAD")
	if err != nil {
		t.Fatalf("create session in A: %v", err)
	}
	sharedID := sessA.ID

	// 2. Inspect sharedID on A -> capture A's immutable owner binding.
	inspA, err := r.InspectSessionWorktree(ctx, sharedID)
	if err != nil {
		t.Fatalf("inspect A: %v", err)
	}
	if inspA.Workspace != stateA.Workspace || inspA.WorkspaceGeneration != stateA.WorkspaceGeneration || inspA.InspectionToken == "" || inspA.CheckoutIdentity == "" {
		t.Fatalf("incomplete inspection binding on A: %+v (state=%+v)", inspA, stateA)
	}

	// 3. Runtime switches A -> B before UI observes the switch.
	stateB, err := r.OpenWorkspace(ctx, wsB)
	if err != nil {
		t.Fatalf("switch to B: %v", err)
	}
	if stateB.WorkspaceGeneration <= stateA.WorkspaceGeneration {
		t.Fatalf("expected strictly increasing WorkspaceGeneration: A=%d B=%d", stateA.WorkspaceGeneration, stateB.WorkspaceGeneration)
	}

	// Instrument dispatch hook to prove ZERO mutating calls ever reach B's Host.
	var dispatched atomic.Int32
	r.deleteDispatchHook = func(op, workspace string, generation uint64, sessionID string) {
		dispatched.Add(1)
	}

	// 4. Submit A's DeleteSession and RemoveSessionWorktree bindings while B is active -> MUST refuse!
	delCleanupA := boundCleanupFromInspection(inspA, "delete")
	{
		out, err := r.DeleteSession(ctx, sharedID, delCleanupA)
		wantStale(t, "DeleteSession with A binding on B", out.Refusal, out.Result != nil, err)
	}
	remCleanupA := boundCleanupFromInspection(inspA, "remove")
	{
		out, err := r.RemoveSessionWorktree(ctx, sharedID, remCleanupA)
		wantStale(t, "RemoveSessionWorktree with A binding on B", out.Refusal, out.Result != nil, err)
	}
	if got := dispatched.Load(); got != 0 {
		t.Fatalf("dispatched %d mutating calls to workspace B, want 0", got)
	}

	// 5. Reopen A and verify A's session S is still completely intact!
	if _, err := r.OpenWorkspace(ctx, wsA); err != nil {
		t.Fatalf("reopen A: %v", err)
	}
	stillA, err := r.GetSession(ctx, sharedID)
	if err != nil || stillA.Goal != "workspace-A-target" {
		t.Fatalf("workspace A session was modified or lost: %+v, %v", stillA, err)
	}
}

// R3-SOL-07: Switching A (gen 1) -> B (gen 2) -> A (gen 3) invalidates gen-1 Delete/Remove
// bindings even though canonical workspace path A and sessionId S are identical.
func TestR4DeleteRemoveRejectsABAGenerationMismatch(t *testing.T) {
	ctx := context.Background()
	useConfigDir(t)

	wsA := setupGitWorkspace(t)
	wsB := t.TempDir()

	r := newTestRuntime(t)
	t.Cleanup(func() { _ = r.Close() })

	state1, err := r.OpenWorkspace(ctx, wsA)
	if err != nil {
		t.Fatalf("open A gen1: %v", err)
	}
	sess, err := r.CreateSessionWithRuntime(ctx, "aba-session", nil, RuntimeLocal, "")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	insp1, err := r.InspectSessionWorktree(ctx, sess.ID)
	if err != nil {
		t.Fatalf("inspect gen1: %v", err)
	}

	// Switch A -> B -> A (same canonical path A, strictly newer generation!).
	if _, err := r.OpenWorkspace(ctx, wsB); err != nil {
		t.Fatalf("switch to B: %v", err)
	}
	state3, err := r.OpenWorkspace(ctx, wsA)
	if err != nil {
		t.Fatalf("return to A: %v", err)
	}
	if state3.Workspace != state1.Workspace || state3.WorkspaceGeneration <= state1.WorkspaceGeneration {
		t.Fatalf("expected same workspace with newer generation: gen1=%+v gen3=%+v", state1, state3)
	}
	// A read under the gen-3 owner does not validate the gen-1 confirmation (OPUS-R5-D01).
	rereadForDelete(t, r, sess.ID)

	var dispatched atomic.Int32
	r.deleteDispatchHook = func(string, string, uint64, string) { dispatched.Add(1) }

	{
		out, err := r.DeleteSession(ctx, sess.ID, boundCleanupFromInspection(insp1, "delete"))
		wantStale(t, "stale gen1 DeleteSession", out.Refusal, out.Result != nil, err)
	}
	{
		out, err := r.RemoveSessionWorktree(ctx, sess.ID, boundCleanupFromInspection(insp1, "remove"))
		wantStale(t, "stale gen1 RemoveSessionWorktree", out.Refusal, out.Result != nil, err)
	}
	if dispatched.Load() != 0 {
		t.Fatalf("dispatched %d stale gen1 mutations, want 0", dispatched.Load())
	}

	// Session still intact; re-inspecting on gen 3 produces a valid fresh binding that succeeds.
	if _, err := r.GetSession(ctx, sess.ID); err != nil {
		t.Fatalf("session disappeared after refused gen1 delete: %v", err)
	}
	insp3, err := r.InspectSessionWorktree(ctx, sess.ID)
	if err != nil {
		t.Fatalf("inspect gen3: %v", err)
	}
	rereadForDelete(t, r, sess.ID)
	out, err := r.DeleteSession(ctx, sess.ID, boundCleanupFromInspection(insp3, "delete"))
	if err != nil || out.Result == nil {
		t.Fatalf("fresh gen3 DeleteSession failed: outcome=%+v err=%v", out, err)
	}
}

// R3-SOL-07: On the same workspace & generation, operation mismatch ("remove" vs "delete"),
// checkout path mismatch, and post-remove checkout drift all fail closed with a stale refusal.
func TestR4DeleteRemoveRejectsCheckoutDriftAndOperationMismatch(t *testing.T) {
	ctx := context.Background()
	useConfigDir(t)

	wsA := setupGitWorkspace(t)
	r := newTestRuntime(t)
	t.Cleanup(func() { _ = r.Close() })

	if _, err := r.OpenWorkspace(ctx, wsA); err != nil {
		t.Fatalf("open A: %v", err)
	}
	trustOpen(t, r)
	sess, err := r.CreateSessionWithRuntime(ctx, "worktree-drift", nil, RuntimeWorktree, "HEAD")
	if err != nil {
		t.Fatalf("create worktree session: %v", err)
	}
	insp, err := r.InspectSessionWorktree(ctx, sess.ID)
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	if insp.CheckoutIdentity == "" || insp.Path != "" {
		t.Fatalf("expected an opaque checkout identity and no physical path, got %+v", insp)
	}

	// 1. Operation mismatch: DeleteSession given expectedOperation="remove" and vice versa.
	{
		out, err := r.DeleteSession(ctx, sess.ID, boundCleanupFromInspection(insp, "remove"))
		wantStale(t, "DeleteSession with op=remove", out.Refusal, out.Result != nil, err)
	}
	{
		out, err := r.RemoveSessionWorktree(ctx, sess.ID, boundCleanupFromInspection(insp, "delete"))
		wantStale(t, "RemoveSessionWorktree with op=delete", out.Refusal, out.Result != nil, err)
	}

	// 2. Checkout identity mismatch against inspection token.
	wrongIdentity := boundCleanupFromInspection(insp, "delete")
	wrongIdentity.ExpectedCheckoutIdentity = "sha256:other-checkout"
	{
		out, err := r.DeleteSession(ctx, sess.ID, wrongIdentity)
		wantStale(t, "DeleteSession with wrong checkout identity", out.Refusal, out.Result != nil, err)
	}

	// CR-19 refuses moves; resolve only this checkout locally, then bind a new Remove.
	out, err := r.RemoveSessionWorktree(ctx, sess.ID, boundCleanupFromInspection(insp, "remove"))
	refused(t, out, err, WorktreeRefusalAutoMoveUnsupported)
	checkout := sessionWorktreePath(t, r, sess.ID)
	resolveFixtureCheckout(t, wsA, checkout)
	resolved, err := r.InspectSessionWorktree(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	cleanup := boundCleanupFromInspection(resolved, "remove")
	cleanup.KeepBranch, cleanup.Discard = true, nil
	remOut, err := r.RemoveSessionWorktree(ctx, sess.ID, cleanup)
	if err != nil || remOut.Result == nil || remOut.Result.DirectoryRemoved {
		t.Fatalf("valid RemoveSessionWorktree after local resolution failed: outcome=%+v err=%v", remOut, err)
	}

	// Attempting DeleteSession with the pre-remove inspection token (bound to old worktree checkout) MUST refuse!
	{
		out, err := r.DeleteSession(ctx, sess.ID, boundCleanupFromInspection(insp, "delete"))
		wantStale(t, "DeleteSession after worktree removal using stale token", out.Refusal, out.Result != nil, err)
	}

	// Session itself is still intact and can be deleted only after fresh re-inspection.
	if _, err := r.GetSession(ctx, sess.ID); err != nil {
		t.Fatalf("session lost after refused drifted delete: %v", err)
	}
	freshInsp, err := r.InspectSessionWorktree(ctx, sess.ID)
	if err != nil {
		t.Fatalf("fresh inspect after remove: %v", err)
	}
	if freshInsp.CheckoutIdentity != "" || strings.EqualFold(freshInsp.InspectionToken, insp.InspectionToken) {
		t.Fatalf("expected fresh empty-checkout inspection token, got %+v vs old %+v", freshInsp, insp)
	}
	rereadForDelete(t, r, sess.ID)
	delOut, err := r.DeleteSession(ctx, sess.ID, boundCleanupFromInspection(freshInsp, "delete"))
	if err != nil || delOut.Result == nil {
		t.Fatalf("fresh DeleteSession after re-inspection failed: outcome=%+v err=%v", delOut, err)
	}
}
