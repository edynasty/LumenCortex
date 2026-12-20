package backend

// OPUS-R5-D01 regression matrix: every change below happens after the user confirmed an inspection,
// and the dialog's re-read immediately before the Delete observes it. The confirmed Delete must stop
// with zero Host mutations and leave the checkout, the branch and the session intact. Real embedded
// Core, temporary Git repositories. None of this closes DT04-CR-19: a change after the re-read is
// judged by Core alone (bench/evidence/.../CORE_CR19_SUPPLEMENTAL_EVIDENCE.md).

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// wantDeleteRefusedAfterReread reads the target again, as WorktreeCleanupDialog does immediately
// before a Delete, then sends the confirmed cleanup and requires a stale refusal without dispatch.
func wantDeleteRefusedAfterReread(t *testing.T, r *Runtime, sessionID string, cleanup WorktreeCleanup, what string) {
	t.Helper()
	rereadForDelete(t, r, sessionID)
	dispatched := newDispatchCounter(r)
	out, err := r.DeleteSessionBound(context.Background(), sessionID, cleanup)
	wantStale(t, what, out.Refusal, out.Result != nil, err)
	if dispatched.Load() != 0 {
		t.Fatalf("%s: dispatched %d times, want 0", what, dispatched.Load())
	}
	if _, err := r.GetSession(context.Background(), sessionID); err != nil {
		t.Fatalf("%s: refused Delete removed the session: %v", what, err)
	}
}

// The payloads the dialog sends for its "default" and "discard" choices (buildBoundWorktreeCleanup).
func defaultDelete(in WorktreeInspection) WorktreeCleanup {
	out := keepBranchDelete(in)
	out.KeepBranch = false
	return out
}

func discardDelete(in WorktreeInspection) WorktreeCleanup {
	out := defaultDelete(in)
	out.Discard = &WorktreeDiscard{ExpectHead: in.Head, ExpectStatusDigest: in.StatusDigest}
	return out
}

func TestR5DeleteRereadMatrixKeepBranch(t *testing.T) {
	cases := []struct {
		name   string
		change func(t *testing.T, root string, identity SessionRuntime) []string
	}{
		{"untracked file", func(t *testing.T, _ string, identity SessionRuntime) []string {
			path := filepath.Join(identity.Path, "draft.txt")
			writeFile(t, path, "untracked work\n")
			return []string{path}
		}},
		{"tracked file modified", func(t *testing.T, _ string, identity SessionRuntime) []string {
			path := filepath.Join(identity.Path, "feature.txt")
			writeFile(t, path, "edited after the confirmation\n")
			return []string{path}
		}},
		{"HEAD moved", func(t *testing.T, _ string, identity SessionRuntime) []string {
			commitFile(t, identity.Path, "after.txt", "committed after the confirmation\n")
			return []string{filepath.Join(identity.Path, "after.txt")}
		}},
		{"checkout moved, branch unchanged", func(t *testing.T, root string, identity SessionRuntime) []string {
			moved := filepath.Join(t.TempDir(), "moved-checkout")
			gitIn(t, root, "worktree", "move", identity.Path, moved)
			return []string{filepath.Join(moved, "feature.txt")}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, root, session, identity, insp := keepBranchFixture(t)
			kept := c.change(t, root, identity)
			wantDeleteRefusedAfterReread(t, r, session.ID, keepBranchDelete(insp), c.name)
			for _, path := range kept {
				if !exists(path) {
					t.Fatalf("refused Delete lost %s", path)
				}
			}
			if !hasBranch(root, identity.Branch) {
				t.Fatal("refused Delete removed the branch")
			}
		})
	}
}

func TestR5DeleteRereadMatrixDefaultCleanup(t *testing.T) {
	useConfigDir(t)
	r, root := worktreeRuntime(t)
	ctx := context.Background()
	session, identity := worktreeSession(t, r, "default cleanup reread")
	insp, err := r.InspectSessionWorktree(ctx, session.ID)
	if err != nil || insp.Role != lcx.WorktreeOwner || len(insp.UnappliedCommits) != 0 || len(insp.DirtyFiles) != 0 {
		t.Fatalf("clean owner inspection = %+v, %v", insp, err)
	}
	draft := filepath.Join(identity.Path, "draft.txt")
	writeFile(t, draft, "created after the confirmation\n")
	wantDeleteRefusedAfterReread(t, r, session.ID, defaultDelete(insp), "default cleanup over a new untracked file")
	if !exists(draft) || !exists(identity.Path) || !hasBranch(root, identity.Branch) {
		t.Fatalf("refused default Delete changed the checkout: draft=%v checkout=%v branch=%v", exists(draft), exists(identity.Path), hasBranch(root, identity.Branch))
	}

	// A renewed confirmation reaches Core, which must refuse without moving the checkout.
	if err := os.Remove(draft); err != nil {
		t.Fatal(err)
	}
	fresh, err := r.InspectSessionWorktree(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	rereadForDelete(t, r, session.ID)
	dispatched := newDispatchCounter(r)
	out, err := r.DeleteSessionBound(ctx, session.ID, defaultDelete(fresh))
	if err != nil || out.Result != nil || out.Refusal == nil || out.Refusal.Code != WorktreeRefusalAutoMoveUnsupported || dispatched.Load() != 1 || !exists(identity.Path) {
		t.Fatalf("confirmed default Delete = %+v, %v, dispatch=%d checkout=%v", out, err, dispatched.Load(), exists(identity.Path))
	}
}

func TestR5DeleteRereadMatrixDiscard(t *testing.T) {
	useConfigDir(t)
	r, _ := worktreeRuntime(t)
	ctx := context.Background()
	session, identity := worktreeSession(t, r, "discard reread")
	draft := filepath.Join(identity.Path, "draft.txt")
	writeFile(t, draft, "work the user agreed to discard\n")
	insp, err := r.InspectSessionWorktree(ctx, session.ID)
	if err != nil || insp.Role != lcx.WorktreeOwner || len(insp.DirtyFiles) == 0 {
		t.Fatalf("dirty owner inspection = %+v, %v", insp, err)
	}
	newer := filepath.Join(identity.Path, "newer.txt")
	writeFile(t, newer, "work the user never saw\n")
	wantDeleteRefusedAfterReread(t, r, session.ID, discardDelete(insp), "discard over work added after the confirmation")
	if !exists(draft) || !exists(newer) {
		t.Fatalf("refused discard destroyed work: draft=%v newer=%v", exists(draft), exists(newer))
	}

	// The new witness reaches Core exactly once without deleting either file.
	fresh, err := r.InspectSessionWorktree(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	rereadForDelete(t, r, session.ID)
	dispatched := newDispatchCounter(r)
	out, err := r.DeleteSessionBound(ctx, session.ID, discardDelete(fresh))
	if err != nil || out.Result != nil || out.Refusal == nil || out.Refusal.Code != WorktreeRefusalAutoMoveUnsupported || dispatched.Load() != 1 || !exists(draft) || !exists(newer) {
		t.Fatalf("confirmed discard = %+v, %v, dispatch=%d checkout=%v", out, err, dispatched.Load(), exists(identity.Path))
	}
}

// A local (unbound) session that gains a worktree after the confirmation is another target.
func TestR5DeleteRereadMatrixLocalToWorktree(t *testing.T) {
	useConfigDir(t)
	r, _ := worktreeRuntime(t)
	ctx := context.Background()
	session, err := r.CreateSession(ctx, "local target gains a worktree")
	if err != nil {
		t.Fatal(err)
	}
	insp, err := r.InspectSessionWorktree(ctx, session.ID)
	if err != nil || insp.Role != "" || insp.CheckoutIdentity != "" {
		t.Fatalf("local inspection = %+v, %v", insp, err)
	}
	h, att, err := r.daemonHost()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.client.WorktreesAttach(ctx, h.command("worktree-attach"), hostapi.WorktreesAttachRequest{
		Scope: h.client.Session(session.ID), AttachmentID: att.AttachmentID, Base: "HEAD",
	}); err != nil {
		t.Fatalf("attach worktree: %v", err)
	}
	wtPath := sessionWorktreePath(t, r, session.ID)
	wantDeleteRefusedAfterReread(t, r, session.ID, boundCleanupFromInspection(insp, "delete"), "local -> worktree")
	if !exists(wtPath) {
		t.Fatal("refused Delete removed the new worktree")
	}
}

func TestR5DeleteRereadMatrixWorktreeToLocal(t *testing.T) {
	useConfigDir(t)
	r, root := worktreeRuntime(t)
	ctx := context.Background()
	session, identity := worktreeSession(t, r, "worktree target becomes local")
	insp, err := r.InspectSessionWorktree(ctx, session.ID)
	if err != nil || insp.Role != lcx.WorktreeOwner {
		t.Fatalf("owner inspection = %+v, %v", insp, err)
	}
	resolveFixtureCheckout(t, root, identity.Path)
	h, att, err := r.daemonHost()
	if err != nil {
		t.Fatal(err)
	}
	// After the fixture directory and registration are gone, read the fresh absent-checkout
	// inspection so the direct daemon remove sends the current expectation (host/v17_worktrees.go:70).
	absent, err := h.worktreeInspection(ctx, session.ID)
	if err != nil || absent.Exists || absent.Registered {
		t.Fatalf("absent inspection: %+v err=%v", absent, err)
	}
	if view, _, err := h.client.WorktreesRemove(ctx, h.command("worktree-remove"), hostapi.WorktreesRemoveRequest{
		Scope: h.client.Session(session.ID), AttachmentID: att.AttachmentID,
		Expect: *absent.expectation(),
	}); err != nil || view.Result == nil {
		t.Fatalf("direct daemon remove: view=%+v err=%v", view, err)
	}
	wantDeleteRefusedAfterReread(t, r, session.ID, boundCleanupFromInspection(insp, "delete"), "worktree -> local")
}

// Each Delete uses up the read it was accepted on: the same confirmation sent again, after Core
// refused it, needs another read.
func TestR5DeleteRereadMatrixGrantRevokedAndEveryDeleteNeedsItsOwnRead(t *testing.T) {
	r, root, session, identity, insp := keepBranchFixture(t)
	ctx := context.Background()
	rereadForDelete(t, r, session.ID)
	dispatched := newDispatchCounter(r)

	out, err := r.DeleteSessionBound(ctx, session.ID, keepBranchDelete(insp))
	if err != nil || out.Result != nil || out.Refusal == nil || out.Refusal.Code != WorktreeRefusalAutoMoveUnsupported || dispatched.Load() != 1 {
		t.Fatalf("first Delete: outcome=%+v err=%v dispatch=%d", out, err, dispatched.Load())
	}
	if _, err := r.GetSession(ctx, session.ID); err != nil || !exists(identity.Path) || !hasBranch(root, identity.Branch) {
		t.Fatalf("Core refusal changed the fixture: session err=%v checkout=%v branch=%v", err, exists(identity.Path), hasBranch(root, identity.Branch))
	}

	out, err = r.DeleteSessionBound(ctx, session.ID, keepBranchDelete(insp))
	wantStale(t, "second Delete on one re-read", out.Refusal, out.Result != nil, err)
	if dispatched.Load() != 1 {
		t.Fatalf("second Delete on one re-read dispatched, total %d", dispatched.Load())
	}

	// Host NOT_SUPPORTED invalidates the confirmation token (worktree.go:725), so a second Delete
	// requires a fresh inspection and confirmation rather than reusing the invalidated token.
	insp, err = r.InspectSessionWorktree(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	rereadForDelete(t, r, session.ID)
	out, err = r.DeleteSessionBound(ctx, session.ID, keepBranchDelete(insp))
	if err != nil || out.Result != nil || out.Refusal == nil || out.Refusal.Code != WorktreeRefusalAutoMoveUnsupported || dispatched.Load() != 2 || !exists(identity.Path) || !hasBranch(root, identity.Branch) {
		t.Fatalf("Delete after a new read = %+v, %v, dispatch=%d", out, err, dispatched.Load())
	}
}
