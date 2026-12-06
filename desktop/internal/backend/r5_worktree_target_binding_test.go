package backend

// HB-S08 Round 5, Workpack D: the destructive target Desktop confirms must still be the target it
// dispatches to. Core 9ccc200 has no identity compare-and-swap for a non-discard cleanup, and its
// planCleanup returns Action "none" for a local session before it reads Discard, so Desktop refuses
// the destructive paths it cannot prove and stops a target that is already known to have changed
// before any Host/Engine mutation. These fixtures use ordinary public Core operations only: no
// exploit, no forged grant, and every refused call is checked to have left the fixture intact.

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

func newDispatchCounter(r *Runtime) *atomic.Int32 {
	var dispatched atomic.Int32
	r.deleteDispatchHook = func(string, string, uint64, string) { dispatched.Add(1) }
	return &dispatched
}

// rereadForDelete is the inspection WorktreeCleanupDialog reads again immediately before a Delete
// (OPUS-R5-D01); the Host-only Delete accepts a confirmation only after such a read.
func rereadForDelete(t *testing.T, r *Runtime, sessionID string) {
	t.Helper()
	if _, err := r.InspectSessionWorktree(context.Background(), sessionID); err != nil {
		t.Fatalf("re-read before delete: %v", err)
	}
}

// A local session that becomes a worktree after the user inspected it must not be deleted through the
// old confirmation. The saved Sol Round 4 probe (probes/delete-round4.review.go.txt) is this scenario.
func TestR5DeleteRefusesChangedCheckoutBeforeDispatch(t *testing.T) {
	useConfigDir(t)
	r, _ := worktreeRuntime(t)
	ctx := context.Background()
	session, err := r.CreateSession(ctx, "isolated checkout change")
	if err != nil {
		t.Fatal(err)
	}
	old, err := r.InspectSessionWorktree(ctx, session.ID)
	if err != nil || old.Path != "" || old.InspectionToken == "" {
		t.Fatalf("local inspection = %+v, %v", old, err)
	}
	// A legitimate public Core change under the same workspace owner: the session gains a worktree
	// without Desktop inspecting it again (so the old token is still the one the user confirmed).
	identity, err := r.engine.AttachWorktree(ctx, session.ID, "HEAD")
	if err != nil || identity.Path == "" {
		t.Fatalf("attach path=%q err=%v", identity.Path, err)
	}
	dispatched := newDispatchCounter(r)
	// Withhold the delete grant: the correct path stops before dispatch; a wrong path would reach the
	// Host and be refused there, which the dispatch count exposes.
	r.host.embedded.SetGrants([]string{hostapi.CapSessionsRead})
	t.Cleanup(func() { r.host.embedded.SetGrants(nil) })

	{
		out, err := r.DeleteSessionBound(ctx, session.ID, boundCleanupFromInspection(old, "delete"))
		wantStale(t, "changed checkout", out.Refusal, out.Result != nil, err)
		if dispatched.Load() != 0 {
			t.Fatalf("changed checkout dispatched %d times, want 0", dispatched.Load())
		}
	}
	if _, err := r.GetSession(ctx, session.ID); err != nil || !exists(identity.Path) {
		t.Fatalf("refusal changed the fixture: session err=%v checkout exists=%v", err, exists(identity.Path))
	}

	// A fresh inspection is the current target: it reaches the granted boundary exactly once, and the
	// withheld grant (not a Desktop guess) is what refuses the deletion.
	fresh, err := r.InspectSessionWorktree(ctx, session.ID)
	if err != nil || fresh.Path != identity.Path {
		t.Fatalf("read after refusal: inspection=%+v err=%v", fresh, err)
	}
	rereadForDelete(t, r, session.ID)
	before := dispatched.Load()
	if out, err := r.DeleteSessionBound(ctx, session.ID, boundCleanupFromInspection(fresh, "delete")); hostCode(err) != hostapi.CodePermissionDenied || out.Result != nil || out.Refusal != nil || dispatched.Load() != before+1 {
		t.Fatalf("current target reaches the granted boundary once: outcome=%+v err=%v dispatch=%d", out, err, dispatched.Load()-before)
	}
	if _, err := r.GetSession(ctx, session.ID); err != nil || !exists(identity.Path) {
		t.Fatalf("grant refusal changed the fixture: session err=%v checkout exists=%v", err, exists(identity.Path))
	}
}

// Core's planCleanup ignores a Discard for a local session (Action "none" is returned before Discard
// is read). Desktop must never issue a discard for a target it did not inspect as an owner checkout.
func TestR5DeleteRefusesDiscardForNonOwnerBeforeDispatch(t *testing.T) {
	useConfigDir(t)
	r, _ := worktreeRuntime(t)
	ctx := context.Background()
	session, err := r.CreateSession(ctx, "local target with a discard")
	if err != nil {
		t.Fatal(err)
	}
	insp, err := r.InspectSessionWorktree(ctx, session.ID)
	if err != nil || insp.Role != "" {
		t.Fatalf("local inspection = %+v, %v", insp, err)
	}
	dispatched := newDispatchCounter(r)
	cleanup := boundCleanupFromInspection(insp, "delete")
	cleanup.Discard = &WorktreeDiscard{ExpectHead: "not-a-head", ExpectStatusDigest: "not-a-digest"}
	{
		out, err := r.DeleteSession(ctx, session.ID, cleanup)
		wantStale(t, "discard for a local target", out.Refusal, out.Result != nil, err)
		if dispatched.Load() != 0 {
			t.Fatalf("discard for a local target dispatched %d times, want 0", dispatched.Load())
		}
	}
	if _, err := r.GetSession(ctx, session.ID); err != nil {
		t.Fatalf("refusal changed the local session: %v", err)
	}
}

// A discard must name exactly the HEAD and status digest Desktop showed. A digest from another
// inspection (a stale dialog, another session) is refused before dispatch.
func TestR5DeleteRefusesDiscardDigestNotFromInspectionBeforeDispatch(t *testing.T) {
	useConfigDir(t)
	r, _ := worktreeRuntime(t)
	ctx := context.Background()
	session, identity := worktreeSession(t, r, "discard digest mismatch")
	writeFile(t, filepath.Join(identity.Path, "draft.txt"), "work in progress\n")
	insp, err := r.InspectSessionWorktree(ctx, session.ID)
	if err != nil || insp.Role != lcx.WorktreeOwner || insp.Head == "" || insp.StatusDigest == "" {
		t.Fatalf("owner inspection = %+v, %v", insp, err)
	}
	dispatched := newDispatchCounter(r)

	forged := boundCleanupFromInspection(insp, "delete")
	forged.Discard = &WorktreeDiscard{ExpectHead: insp.Head, ExpectStatusDigest: "sha256:forged"}
	{
		out, err := r.DeleteSession(ctx, session.ID, forged)
		wantStale(t, "forged discard digest", out.Refusal, out.Result != nil, err)
		if dispatched.Load() != 0 {
			t.Fatalf("forged discard digest dispatched %d times, want 0", dispatched.Load())
		}
	}
	if !exists(filepath.Join(identity.Path, "draft.txt")) {
		t.Fatal("refused discard destroyed the draft")
	}
}

// Removing an existing owner checkout is destructive even without a discard, so the confirmation must
// carry the inspected HEAD and status digest; a missing or different pair stops before dispatch.
func TestR5DeleteRequiresInspectedHeadAndDigestForOwnerRemoval(t *testing.T) {
	useConfigDir(t)
	r, _ := worktreeRuntime(t)
	ctx := context.Background()
	session, _ := worktreeSession(t, r, "owner removal binding")
	insp, err := r.InspectSessionWorktree(ctx, session.ID)
	if err != nil || insp.Role != lcx.WorktreeOwner || !insp.Exists || insp.Head == "" {
		t.Fatalf("owner inspection = %+v, %v", insp, err)
	}
	dispatched := newDispatchCounter(r)

	unboundIdentity := WorktreeCleanup{
		ExpectedWorkspace:           insp.Workspace,
		ExpectedWorkspaceGeneration: insp.WorkspaceGeneration,
		ExpectedCheckoutPath:        insp.Path,
		ExpectedOperation:           "delete",
		InspectionToken:             insp.InspectionToken,
	}
	{
		out, err := r.DeleteSession(ctx, session.ID, unboundIdentity)
		wantStale(t, "owner removal without head/digest", out.Refusal, out.Result != nil, err)
		if dispatched.Load() != 0 {
			t.Fatalf("owner removal without head/digest dispatched %d times, want 0", dispatched.Load())
		}
	}
	wrongDigest := unboundIdentity
	wrongDigest.ExpectedHead = insp.Head
	wrongDigest.ExpectedStatusDigest = "sha256:other"
	{
		out, err := r.DeleteSession(ctx, session.ID, wrongDigest)
		wantStale(t, "owner removal with another digest", out.Refusal, out.Result != nil, err)
		if dispatched.Load() != 0 {
			t.Fatalf("owner removal with another digest dispatched %d times, want 0", dispatched.Load())
		}
	}
	if _, err := r.GetSession(ctx, session.ID); err != nil || !exists(insp.Path) {
		t.Fatalf("refusals changed the fixture: session err=%v checkout exists=%v", err, exists(insp.Path))
	}

	// Valid user confirmation reaches Core, which still refuses to move the checkout.
	valid := unboundIdentity
	valid.ExpectedHead = insp.Head
	valid.ExpectedStatusDigest = insp.StatusDigest
	rereadForDelete(t, r, session.ID)
	if out, err := r.DeleteSession(ctx, session.ID, valid); err != nil || out.Result != nil || out.Refusal == nil || out.Refusal.Code != WorktreeRefusalAutoMoveUnsupported || !exists(insp.Path) {
		t.Fatalf("valid bound Delete = %+v, %v", out, err)
	}
	if dispatched.Load() != 1 {
		t.Fatalf("valid Delete dispatched %d times, want 1", dispatched.Load())
	}
}

// The Embedded Remove path can inspect the target again immediately before dispatch. A worktree whose
// HEAD moved after the inspection is a known-stale target: stop, do not let Core re-plan against it.
func TestR5RemoveRefusesChangedHeadBeforeDispatch(t *testing.T) {
	useConfigDir(t)
	r, _ := worktreeRuntime(t)
	ctx := context.Background()
	session, identity := worktreeSession(t, r, "head moved after inspection")
	insp, err := r.InspectSessionWorktree(ctx, session.ID)
	if err != nil || insp.Head == "" {
		t.Fatalf("inspection = %+v, %v", insp, err)
	}
	commitFile(t, identity.Path, "after-inspection.txt", "new work\n")
	dispatched := newDispatchCounter(r)

	cleanup := boundCleanupFromInspection(insp, "remove")
	cleanup.Discard = &WorktreeDiscard{ExpectHead: insp.Head, ExpectStatusDigest: insp.StatusDigest}
	{
		out, err := r.RemoveSessionWorktree(ctx, session.ID, cleanup)
		wantStale(t, "moved HEAD", out.Refusal, out.Result != nil, err)
		if dispatched.Load() != 0 {
			t.Fatalf("moved HEAD dispatched %d times, want 0", dispatched.Load())
		}
	}
	if !exists(filepath.Join(identity.Path, "after-inspection.txt")) {
		t.Fatal("refused Remove destroyed work committed after the inspection")
	}
}

// A local session that gained a worktree after inspection is a different target for Remove too; the
// Embedded seam re-inspects and refuses before dispatch.
func TestR5RemoveRefusesLocalToWorktreeDriftBeforeDispatch(t *testing.T) {
	useConfigDir(t)
	r, _ := worktreeRuntime(t)
	ctx := context.Background()
	session, err := r.CreateSession(ctx, "local target for remove")
	if err != nil {
		t.Fatal(err)
	}
	insp, err := r.InspectSessionWorktree(ctx, session.ID)
	if err != nil || insp.Path != "" {
		t.Fatalf("local inspection = %+v, %v", insp, err)
	}
	identity, err := r.engine.AttachWorktree(ctx, session.ID, "HEAD")
	if err != nil || identity.Path == "" {
		t.Fatalf("attach path=%q err=%v", identity.Path, err)
	}
	dispatched := newDispatchCounter(r)
	{
		out, err := r.RemoveSessionWorktree(ctx, session.ID, boundCleanupFromInspection(insp, "remove"))
		wantStale(t, "local -> worktree drift", out.Refusal, out.Result != nil, err)
		if dispatched.Load() != 0 {
			t.Fatalf("local -> worktree drift dispatched %d times, want 0", dispatched.Load())
		}
	}
	if !exists(identity.Path) {
		t.Fatal("refused Remove destroyed the newly attached worktree")
	}
}

// A worktree that became local after inspection (a legitimate direct Core removal) must not be
// deleted through the old worktree confirmation: the Host row says local while the confirmation names
// an owner checkout. No Host mutation is dispatched.
func TestR5DeleteRefusesWorktreeToLocalDriftBeforeDispatch(t *testing.T) {
	useConfigDir(t)
	r, root := worktreeRuntime(t)
	ctx := context.Background()
	session, identity := worktreeSession(t, r, "worktree target becomes local")
	insp, err := r.InspectSessionWorktree(ctx, session.ID)
	if err != nil || insp.Role != lcx.WorktreeOwner || !insp.Exists {
		t.Fatalf("owner inspection = %+v, %v", insp, err)
	}
	// A direct Core removal (not through Desktop) unbinds the worktree and leaves Desktop's token
	// intact; the row now reports a local session.
	resolveFixtureCheckout(t, root, identity.Path)
	if _, err := r.engine.RemoveSessionWorktree(ctx, session.ID, lcx.WorktreeCleanup{}); err != nil {
		t.Fatalf("direct Core remove: %v", err)
	}
	if exists(identity.Path) {
		t.Fatal("direct Core remove left the checkout")
	}
	dispatched := newDispatchCounter(r)
	{
		out, err := r.DeleteSessionBound(ctx, session.ID, boundCleanupFromInspection(insp, "delete"))
		wantStale(t, "worktree -> local drift", out.Refusal, out.Result != nil, err)
		if dispatched.Load() != 0 {
			t.Fatalf("worktree -> local drift dispatched %d times, want 0", dispatched.Load())
		}
	}
	if _, err := r.GetSession(ctx, session.ID); err != nil {
		t.Fatalf("refusal changed the session: %v", err)
	}
}

// The confirmation names one operation. A Remove confirmed for a Delete (or the reverse) is a
// different destructive intent and must not reach either seam.
func TestR5RefusesOperationMismatchBeforeDispatch(t *testing.T) {
	useConfigDir(t)
	r, _ := worktreeRuntime(t)
	ctx := context.Background()
	session, _ := worktreeSession(t, r, "operation mismatch")
	insp, err := r.InspectSessionWorktree(ctx, session.ID)
	if err != nil || insp.Role != lcx.WorktreeOwner {
		t.Fatalf("inspection = %+v, %v", insp, err)
	}
	// Even a confirmation verified by the dialog's re-read names one operation (OPUS-R5-D01).
	rereadForDelete(t, r, session.ID)
	dispatched := newDispatchCounter(r)

	{
		cleanup := boundCleanupFromInspection(insp, "remove")
		cleanup.ExpectedOperation = "delete"
		out, err := r.DeleteSessionBound(ctx, session.ID, cleanup)
		wantStale(t, "Delete confirmed as remove", out.Refusal, out.Result != nil, err)
		if dispatched.Load() != 0 {
			t.Fatalf("Delete confirmed as remove dispatched %d times, want 0", dispatched.Load())
		}
	}
	{
		cleanup := boundCleanupFromInspection(insp, "delete")
		cleanup.ExpectedOperation = "remove"
		out, err := r.RemoveSessionWorktreeBound(ctx, session.ID, cleanup)
		wantStale(t, "Remove confirmed as delete", out.Refusal, out.Result != nil, err)
		if dispatched.Load() != 0 {
			t.Fatalf("Remove confirmed as delete dispatched %d times, want 0", dispatched.Load())
		}
	}
	if _, err := r.GetSession(ctx, session.ID); err != nil {
		t.Fatalf("refusals changed the session: %v", err)
	}
}

// deleteRuntimeDrift is the Host-only Delete identity compare. The Host row exposes the recorded
// runtime kind and worktree branch; it does not expose the checkout path, HEAD or status digest. A
// known branch change is always a different target. An unprovable branch fails closed only where the
// action can touch the checkout (an owner removal); a borrower or uncertain binding touches no disk.
func TestR5DeleteRuntimeDriftComparesHostBranch(t *testing.T) {
	owner := lcx.WorktreeInspection{Role: lcx.WorktreeOwner, Path: "/managed/session_a", Branch: "lumencortex/a"}
	borrower := lcx.WorktreeInspection{Role: lcx.WorktreeBorrower, Path: "/managed/session_a", Branch: "lumencortex/a"}
	cases := []struct {
		name      string
		inspected lcx.WorktreeInspection
		runtime   *SessionRuntimeRecord
		stale     bool
	}{
		{"owner on the inspected branch", owner, &SessionRuntimeRecord{Kind: lcx.RuntimeWorktree, Branch: owner.Branch}, false},
		{"owner re-bound to another branch", owner, &SessionRuntimeRecord{Kind: lcx.RuntimeWorktree, Branch: "lumencortex/b"}, true},
		{"owner branch unprovable", owner, &SessionRuntimeRecord{Kind: lcx.RuntimeWorktree}, true},
		{"owner branch missing from the inspection", lcx.WorktreeInspection{Role: lcx.WorktreeOwner, Path: "/managed/session_a"}, &SessionRuntimeRecord{Kind: lcx.RuntimeWorktree, Branch: "lumencortex/a"}, true},
		{"local target stays local", lcx.WorktreeInspection{}, &SessionRuntimeRecord{Kind: lcx.RuntimeLocal}, false},
		{"local target became a worktree", lcx.WorktreeInspection{}, &SessionRuntimeRecord{Kind: lcx.RuntimeWorktree, Branch: "lumencortex/a"}, true},
		{"worktree target became local", owner, &SessionRuntimeRecord{Kind: lcx.RuntimeLocal}, true},
		{"borrower branch changed", borrower, &SessionRuntimeRecord{Kind: lcx.RuntimeWorktree, Branch: "lumencortex/b"}, true},
		{"borrower branch unprovable is non-destructive", borrower, &SessionRuntimeRecord{Kind: lcx.RuntimeWorktree}, false},
		{"runtime unprovable", owner, nil, true},
		{"unknown runtime kind", owner, &SessionRuntimeRecord{Kind: "detached"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := deleteRuntimeDrift(tc.inspected, tc.runtime)
			refusal, mapped := staleTargetRefusal(err)
			if tc.stale && (!errors.Is(err, ErrDeleteTargetStale) || !mapped || refusal.Code != WorktreeRefusalStale) {
				t.Fatalf("want ErrDeleteTargetStale mapped to a stale refusal, got %v (refusal %+v)", err, refusal)
			}
			if !tc.stale && (err != nil || mapped) {
				t.Fatalf("want no refusal, got %v", err)
			}
		})
	}
	// Only Desktop's own stale stop becomes a refusal; every other error stays an error, so a Host
	// read failure or a missing workspace is never presented as "nothing was deleted, try again".
	for _, err := range []error{ErrNoWorkspace, ErrWorkspaceChanged, errors.New("host read failed")} {
		if refusal, mapped := staleTargetRefusal(err); mapped || refusal != nil {
			t.Fatalf("%v was mapped to a refusal: %+v", err, refusal)
		}
	}
}

// The Host row's recorded branch is compared before a Delete is dispatched. Core's public operations
// always derive the branch from the session id, so a real re-bind to another branch is not reachable
// through them; this fixture records the inspection the user confirmed with another branch and proves
// the dispatch path applies deleteRuntimeDrift and stops with zero Host mutations. The delete grant is
// withheld so a regression reaches the Host and is denied there, leaving the fixture intact.
func TestR5DeleteRefusesHostBranchNotNamedByInspectionBeforeDispatch(t *testing.T) {
	useConfigDir(t)
	r, _ := worktreeRuntime(t)
	ctx := context.Background()
	session, identity := worktreeSession(t, r, "host branch drift")
	insp, err := r.InspectSessionWorktree(ctx, session.ID)
	if err != nil || insp.Role != lcx.WorktreeOwner || insp.Branch == "" {
		t.Fatalf("owner inspection = %+v, %v", insp, err)
	}
	r.mu.RLock()
	pin := workspacePin{generation: r.generation, workspace: r.workspace, engine: r.engine, host: r.host}
	r.mu.RUnlock()
	otherBranch := lcx.WorktreeInspection{
		SessionID:        insp.SessionID,
		Role:             insp.Role,
		Owner:            insp.Owner,
		Path:             insp.Path,
		Branch:           identity.Branch + "-rebound",
		Exists:           insp.Exists,
		Registered:       insp.Registered,
		BranchExists:     insp.BranchExists,
		Head:             insp.Head,
		TargetHead:       insp.TargetHead,
		DirtyFiles:       insp.DirtyFiles,
		IgnoredFiles:     insp.IgnoredFiles,
		StatusDigest:     insp.StatusDigest,
		UnappliedCommits: insp.UnappliedCommits,
	}
	token := r.bindWorktreeInspection(pin, session.ID, otherBranch, r.worktreeObservationMark()).InspectionToken
	cleanup := boundCleanupFromInspection(insp, "delete")
	cleanup.InspectionToken = token
	dispatched := newDispatchCounter(r)
	r.host.embedded.SetGrants([]string{hostapi.CapSessionsRead})
	t.Cleanup(func() { r.host.embedded.SetGrants(nil) })

	{
		out, err := r.DeleteSessionBound(ctx, session.ID, cleanup)
		wantStale(t, "host branch drift", out.Refusal, out.Result != nil, err)
		if dispatched.Load() != 0 {
			t.Fatalf("host branch drift dispatched %d times, want 0", dispatched.Load())
		}
	}
	if _, err := r.GetSession(ctx, session.ID); err != nil || !exists(identity.Path) {
		t.Fatalf("refusal changed the fixture: session err=%v checkout exists=%v", err, exists(identity.Path))
	}
}
