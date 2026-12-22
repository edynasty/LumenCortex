package backend

// OPUS-R5-D01: the Host-only Delete cannot read the checkout, so WorktreeCleanupDialog reads Core's
// inspection again immediately before dispatch and the backend accepts the confirmation only when that
// read observed the confirmed target unchanged. Real embedded Core, temporary Git repository.

import (
	"context"
	"path/filepath"
	"testing"

	lcx "github.com/edynasty/LumenCortex/runtime"
)

// keepBranchFixture is an owner worktree with an unapplied commit, nothing dirty and nothing ignored:
// the dialog offers KeepBranch, and Core's matrix accepts KeepBranch with ignored files.
func keepBranchFixture(t *testing.T) (*Runtime, string, Session, SessionRuntime, WorktreeInspection) {
	t.Helper()
	useConfigDir(t)
	r, root := worktreeRuntime(t) // .gitignore lists .env
	session, identity := worktreeSession(t, r, "keep-branch reread")
	commitFile(t, identity.Path, "feature.txt", "unapplied work\n")
	insp, err := r.InspectSessionWorktree(context.Background(), session.ID)
	if err != nil || insp.Role != lcx.WorktreeOwner || len(insp.UnappliedCommits) == 0 || len(insp.DirtyFiles) != 0 || len(insp.IgnoredFiles) != 0 {
		t.Fatalf("fixture inspection = %+v, %v", insp, err)
	}
	return r, root, session, identity, insp
}

// The payload the dialog sends for its "keepBranch" choice (buildBoundWorktreeCleanup).
func keepBranchDelete(in WorktreeInspection) WorktreeCleanup {
	return WorktreeCleanup{
		KeepBranch:                  true,
		ExpectedWorkspace:           in.Workspace,
		ExpectedWorkspaceGeneration: in.WorkspaceGeneration,
		ExpectedCheckoutIdentity:    in.CheckoutIdentity,
		ExpectedOperation:           "delete",
		InspectionToken:             in.InspectionToken,
		ExpectedHead:                in.Head,
		ExpectedStatusDigest:        in.StatusDigest,
	}
}

func TestR5DeleteRefusesIgnoredFileSeenByRereadBeforeDispatch(t *testing.T) {
	r, root, session, identity, insp := keepBranchFixture(t)
	ctx := context.Background()
	secret := filepath.Join(identity.Path, ".env")
	writeFile(t, secret, "LOCAL_SECRET=created-after-the-dialog-opened\n")
	rereadForDelete(t, r, session.ID)
	dispatched := newDispatchCounter(r)

	out, err := r.DeleteSessionBound(ctx, session.ID, keepBranchDelete(insp))
	wantStale(t, "ignored file after the confirmed inspection", out.Refusal, out.Result != nil, err)
	if dispatched.Load() != 0 {
		t.Fatalf("drifted Delete dispatched %d times, want 0", dispatched.Load())
	}
	if !exists(secret) || !exists(identity.Path) || !hasBranch(root, identity.Branch) {
		t.Fatalf("refused Delete changed the checkout: .env=%v checkout=%v branch=%v", exists(secret), exists(identity.Path), hasBranch(root, identity.Branch))
	}
	if _, err := r.GetSession(ctx, session.ID); err != nil {
		t.Fatalf("refused Delete removed the session: %v", err)
	}
	// A second re-read after the drift does not revive the invalidated confirmation.
	rereadForDelete(t, r, session.ID)
	out, err = r.DeleteSessionBound(ctx, session.ID, keepBranchDelete(insp))
	wantStale(t, "invalidated confirmation after another re-read", out.Refusal, out.Result != nil, err)
	if dispatched.Load() != 0 || !exists(secret) {
		t.Fatalf("invalidated confirmation dispatched %d times, .env=%v", dispatched.Load(), exists(secret))
	}
}

func TestR5DeleteKeepBranchAfterUnchangedRereadReachesCoreRefusal(t *testing.T) {
	r, root, session, identity, insp := keepBranchFixture(t)
	ctx := context.Background()
	rereadForDelete(t, r, session.ID)
	dispatched := newDispatchCounter(r)

	out, err := r.DeleteSessionBound(ctx, session.ID, keepBranchDelete(insp))
	if err != nil || out.Result != nil || out.Refusal == nil || out.Refusal.Code != WorktreeRefusalAutoMoveUnsupported {
		t.Fatalf("unchanged KeepBranch Delete = %+v, %v", out, err)
	}
	if dispatched.Load() != 1 || !exists(identity.Path) || !hasBranch(root, identity.Branch) {
		t.Fatalf("dispatch=%d checkout=%v branch=%v", dispatched.Load(), exists(identity.Path), hasBranch(root, identity.Branch))
	}
}

func TestR5DeleteRefusesConfirmationWithoutReread(t *testing.T) {
	r, _, session, identity, insp := keepBranchFixture(t)
	dispatched := newDispatchCounter(r)

	out, err := r.DeleteSessionBound(context.Background(), session.ID, keepBranchDelete(insp))
	wantStale(t, "confirmation that was not read again", out.Refusal, out.Result != nil, err)
	if dispatched.Load() != 0 || !exists(identity.Path) {
		t.Fatalf("unread confirmation dispatched %d times, checkout=%v", dispatched.Load(), exists(identity.Path))
	}
}

// A read that started before the confirmation was issued may have observed the target before the
// confirmed inspection did; it neither accepts nor invalidates that confirmation.
func TestR5DeleteRereadMustStartAfterTheConfirmationWasIssued(t *testing.T) {
	useConfigDir(t)
	r, _ := worktreeRuntime(t)
	ctx := context.Background()
	session, identity := worktreeSession(t, r, "reread ordering")
	r.mu.RLock()
	pin := workspacePin{generation: r.generation, workspace: r.workspace, host: r.host, attachmentID: r.attachment.AttachmentID}
	r.mu.RUnlock()

	early := r.worktreeObservationMark()
	insp, err := r.InspectSessionWorktree(ctx, session.ID)
	if err != nil || insp.Role != lcx.WorktreeOwner {
		t.Fatalf("inspection = %+v, %v", insp, err)
	}
	cleanup := boundCleanupFromInspection(insp, "delete")
	dispatched := newDispatchCounter(r)

	same := insp
	r.bindWorktreeInspection(pin, session.ID, same, early)
	out, err := r.DeleteSessionBound(ctx, session.ID, cleanup)
	wantStale(t, "re-read that started before the confirmation", out.Refusal, out.Result != nil, err)

	changed := same
	changed.StatusDigest = "sha256:observed-before-the-confirmation"
	r.bindWorktreeInspection(pin, session.ID, changed, early)
	if _, ok := r.lookupWorktreeInspection(cleanup.InspectionToken); !ok {
		t.Fatal("a read that started before the confirmation invalidated it")
	}

	r.bindWorktreeInspection(pin, session.ID, same, r.worktreeObservationMark())
	out, err = r.DeleteSessionBound(ctx, session.ID, cleanup)
	if err != nil || out.Result != nil || out.Refusal == nil || out.Refusal.Code != WorktreeRefusalAutoMoveUnsupported || dispatched.Load() != 1 || !exists(identity.Path) {
		t.Fatalf("re-read after the confirmation: outcome=%+v err=%v dispatch=%d checkout=%v", out, err, dispatched.Load(), exists(identity.Path))
	}
}
