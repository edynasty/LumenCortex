package backend

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
)

func w1RemoveConfirmation(in WorktreeInspection) WorktreeCleanup {
	return WorktreeCleanup{
		KeepBranch: true, ExpectedWorkspace: in.Workspace, ExpectedWorkspaceGeneration: in.WorkspaceGeneration,
		ExpectedCheckoutIdentity: in.CheckoutIdentity, ExpectedOperation: "remove", InspectionToken: in.RemoveInspectionToken,
		ExpectedHead: in.Head, ExpectedStatusDigest: in.StatusDigest,
	}
}

// OPUS-HBS08-I01: a change written after every Desktop check of a Remove is refused by Core 1.3 under
// its lease (ErrWorktreeChanged). The refusal reaches the dialog typed as stale with advisory
// inspection. The dialog must fetch a new Host-backed confirmation, and the old one stays refused.
func TestW1SubWP1RemoveLateChangeIsATypedStaleRefusal(t *testing.T) {
	r, root, session, identity, insp := keepBranchFixture(t)
	late := filepath.Join(identity.Path, ".env")
	r.deleteDispatchHook = func(op, _ string, _ uint64, _ string) {
		if op == "remove" {
			writeFile(t, late, "LOCAL_SECRET=after-every-desktop-check\n")
		}
	}
	out, err := r.RemoveSessionWorktreeBound(context.Background(), session.ID, w1RemoveConfirmation(insp))
	r.deleteDispatchHook = nil
	if err != nil || out.Result != nil || out.Refusal == nil {
		t.Fatalf("want a refusal, got result=%+v refusal=%+v err=%v", out.Result, out.Refusal, err)
	}
	refusal := out.Refusal
	if refusal.Code != WorktreeRefusalStale {
		t.Fatalf("code %q, want %q (%s)", refusal.Code, WorktreeRefusalStale, refusal.Message)
	}
	fresh := refusal.Inspection
	if fresh == nil {
		t.Fatal("the stale refusal carries no fresh inspection")
	}
	if !slices.Contains(fresh.IgnoredFiles, ".env") || fresh.StatusDigest == insp.StatusDigest {
		t.Fatalf("the refusal's inspection is not Core's current state: ignored=%v digest=%q", fresh.IgnoredFiles, fresh.StatusDigest)
	}
	if fresh.RemoveInspectionToken != "" || fresh.Path != "" {
		t.Fatalf("advisory Embedded refusal must not mint a token or expose a path: %+v", fresh)
	}
	if !exists(identity.Path) || !exists(late) || !hasBranch(root, identity.Branch) {
		t.Fatal("a refused Remove changed the checkout, the late file or the branch")
	}

	// The confirmation of the state the user saw is stale now, and Desktop stops it before Core.
	again, err := r.RemoveSessionWorktreeBound(context.Background(), session.ID, w1RemoveConfirmation(insp))
	if err != nil || again.Refusal == nil || again.Refusal.Code != WorktreeRefusalStale {
		t.Fatalf("the old confirmation was not refused as stale: %+v %v", again.Refusal, err)
	}
	// A confirmation of the fresh state is accepted by Desktop and decided by Core. Under Core 1.3 an
	// existing owner checkout is never moved automatically (OPUS-HBS08-O02), so that is a typed refusal.
	reviewed, err := r.InspectSessionWorktree(context.Background(), session.ID)
	if err != nil || reviewed.RemoveInspectionToken == "" || reviewed.RemoveInspectionToken == insp.RemoveInspectionToken || reviewed.StatusDigest != fresh.StatusDigest {
		t.Fatalf("fresh Host witness = %+v, %v", reviewed, err)
	}
	confirmed, err := r.RemoveSessionWorktreeBound(context.Background(), session.ID, w1RemoveConfirmation(reviewed))
	if err != nil || confirmed.Refusal == nil || confirmed.Refusal.Code != WorktreeRefusalAutoMoveUnsupported {
		t.Fatalf("a confirmation of the fresh state: refusal=%+v err=%v", confirmed.Refusal, err)
	}
	if !exists(identity.Path) || !exists(late) || !hasBranch(root, identity.Branch) {
		t.Fatal("the checkout, the late file or the branch was removed")
	}
}

func TestW1SubWP1NormalizeContextPathsOwnedRefusesAnotherOwner(t *testing.T) {
	r, _ := worktreeRuntime(t)
	owner := r.Owner()
	writeFile(t, filepath.Join(owner.Workspace, "note.txt"), "x\n")
	paths, err := r.NormalizeContextPathsOwned(owner, []string{filepath.Join(owner.Workspace, "note.txt")})
	if err != nil || len(paths) != 1 || paths[0] != "note.txt" {
		t.Fatalf("own paths: %v %v", paths, err)
	}
	for _, stale := range []WorkspaceOwner{
		{Workspace: owner.Workspace, Generation: owner.Generation + 1},
		{Workspace: filepath.Dir(owner.Workspace), Generation: owner.Generation},
	} {
		if _, err := r.NormalizeContextPathsOwned(stale, []string{"note.txt"}); err != ErrWorkspaceChanged {
			t.Fatalf("owner %+v: want ErrWorkspaceChanged, got %v", stale, err)
		}
	}
	if _, err := newTestRuntime(t).NormalizeContextPathsOwned(owner, []string{"note.txt"}); err != ErrNoWorkspace {
		t.Fatalf("no workspace: want ErrNoWorkspace, got %v", err)
	}
}
