//go:build unix

package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/session"
)

// TestCR19ScopeClosure_EntryEnumerationRefusesBeforeFirstMove verifies Workpack A:
// every automated checkout/vault move, recovery, or restore entry point refuses
// pre-effect (zero renameAtNoReplace calls, ProvablyPreEffect=true, SideEffectStarted=false)
// and leaves user data, checkouts, branches, vault items, and control records intact.
func TestCR19ScopeClosure_EntryEnumerationRefusesBeforeFirstMove(t *testing.T) {
	ctx := context.Background()

	t.Run("delete_and_remove_all_modes_over_existing_checkout", func(t *testing.T) {
		engine, repoDir := worktreeEngine(t)
		writeFile(t, filepath.Join(repoDir, ".gitignore"), ".env\n")
		gitIn(t, repoDir, "add", ".gitignore")
		gitIn(t, repoDir, "commit", "-qm", "ignore .env")

		h, identity := attachedSession(t, engine, "scope-closure-entries")
		envPath := filepath.Join(identity.Path, ".env")
		writeFile(t, envPath, "SECRET=keep\n")
		in, err := engine.InspectSessionWorktree(ctx, h.ID)
		if err != nil {
			t.Fatal(err)
		}

		renameCalls := 0
		engine.renameAtNoReplaceFn = func(int, string, int, string, string, string) error {
			renameCalls++
			return errors.New("unexpected renameAtNoReplace call")
		}
		defer func() { engine.renameAtNoReplaceFn = nil }()

		modes := []struct {
			name string
			opts WorktreeCleanup
		}{
			{
				name: "keep_branch_with_expect",
				opts: WorktreeCleanup{
					KeepBranch: true,
					Expect:     &WorktreeExpectation{Head: in.Head, StatusDigest: in.StatusDigest, CheckoutIdentity: in.CheckoutIdentity},
				},
			},
			{
				name: "discard",
				opts: WorktreeCleanup{
					Discard: &WorktreeDiscard{ExpectHead: in.Head, ExpectStatusDigest: in.StatusDigest},
				},
			},
		}

		for _, tc := range modes {
			if _, err := planCleanup(in, tc.opts); !errors.Is(err, ErrWorktreeAutoMoveUnsupported) {
				t.Fatalf("planCleanup(%s) err=%v, want ErrWorktreeAutoMoveUnsupported", tc.name, err)
			}
			if _, err := engine.RemoveSessionWorktree(ctx, h.ID, tc.opts); !errors.Is(err, ErrWorktreeAutoMoveUnsupported) {
				t.Fatalf("RemoveSessionWorktree(%s) err=%v, want ErrWorktreeAutoMoveUnsupported", tc.name, err)
			} else if cls := ClassifyCleanupError(err); !cls.ProvablyPreEffect || cls.SideEffectStarted {
				t.Fatalf("RemoveSessionWorktree(%s) cls=%+v, want ProvablyPreEffect=true SideEffectStarted=false", tc.name, cls)
			}
			if _, err := engine.DeleteSession(ctx, h.ID, tc.opts); !errors.Is(err, ErrWorktreeAutoMoveUnsupported) {
				t.Fatalf("DeleteSession(%s) err=%v, want ErrWorktreeAutoMoveUnsupported", tc.name, err)
			} else if cls := ClassifyCleanupError(err); !cls.ProvablyPreEffect || cls.SideEffectStarted {
				t.Fatalf("DeleteSession(%s) cls=%+v, want ProvablyPreEffect=true SideEffectStarted=false", tc.name, cls)
			}
		}

		// Clean checkout (remove .env so Default & bare KeepBranch reach plan.remove).
		if err := os.Remove(envPath); err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			name string
			opts WorktreeCleanup
		}{
			{name: "default_clean", opts: WorktreeCleanup{}},
			{name: "keep_branch_clean", opts: WorktreeCleanup{KeepBranch: true}},
		} {
			if _, err := engine.RemoveSessionWorktree(ctx, h.ID, tc.opts); !errors.Is(err, ErrWorktreeAutoMoveUnsupported) {
				t.Fatalf("RemoveSessionWorktree(%s) err=%v, want ErrWorktreeAutoMoveUnsupported", tc.name, err)
			} else if cls := ClassifyCleanupError(err); !cls.ProvablyPreEffect || cls.SideEffectStarted {
				t.Fatalf("RemoveSessionWorktree(%s) cls=%+v, want ProvablyPreEffect=true SideEffectStarted=false", tc.name, cls)
			}
			if _, err := engine.DeleteSession(ctx, h.ID, tc.opts); !errors.Is(err, ErrWorktreeAutoMoveUnsupported) {
				t.Fatalf("DeleteSession(%s) err=%v, want ErrWorktreeAutoMoveUnsupported", tc.name, err)
			} else if cls := ClassifyCleanupError(err); !cls.ProvablyPreEffect || cls.SideEffectStarted {
				t.Fatalf("DeleteSession(%s) cls=%+v, want ProvablyPreEffect=true SideEffectStarted=false", tc.name, cls)
			}
		}

		if _, err := engine.DiscardUnstartedSession(ctx, h.ID, WorktreeCleanup{}); !errors.Is(err, ErrWorktreeAutoMoveUnsupported) {
			t.Fatalf("DiscardUnstartedSession err=%v, want ErrWorktreeAutoMoveUnsupported", err)
		} else if cls := ClassifyCleanupError(err); !cls.ProvablyPreEffect || cls.SideEffectStarted {
			t.Fatalf("DiscardUnstartedSession cls=%+v, want ProvablyPreEffect=true SideEffectStarted=false", cls)
		}
		// Defense-in-depth: executeCleanup itself also refuses any plan with remove=true pre-effect.
		if err := engine.executeCleanup(ctx, &cleanupPlan{remove: true, inspected: in}); !errors.Is(err, ErrWorktreeAutoMoveUnsupported) {
			t.Fatalf("executeCleanup(remove=true) err=%v, want ErrWorktreeAutoMoveUnsupported", err)
		} else if cls := ClassifyCleanupError(err); !cls.ProvablyPreEffect || cls.SideEffectStarted {
			t.Fatalf("executeCleanup(remove=true) cls=%+v, want ProvablyPreEffect=true SideEffectStarted=false", cls)
		}

		if renameCalls != 0 {
			t.Fatalf("renameAtNoReplace called %d times, want 0", renameCalls)
		}
		if _, err := os.Stat(identity.Path); err != nil {
			t.Fatalf("checkout directory should remain intact: %v", err)
		}
		if head, err := engine.repo.GitBranchHead(ctx, identity.Branch); err != nil || head == "" {
			t.Fatalf("branch should remain intact: head=%q err=%v", head, err)
		}
		if _, _, err := engine.Session(ctx, h.ID); err != nil {
			t.Fatalf("session row should remain intact: %v", err)
		}
	})

	t.Run("interrupted_quarantine_and_staged_recovery_refuse_pre_effect", func(t *testing.T) {
		engine, _ := worktreeEngine(t)
		h, identity := attachedSession(t, engine, "interrupted-sibling")
		writeFile(t, filepath.Join(identity.Path, "note.txt"), "precious\n")
		sibling := filepath.Join(filepath.Dir(identity.Path), quarantinePrefix+filepath.Base(identity.Path)+"-0123456789abcdef")
		if err := engine.repo.GitMoveWorktree(ctx, identity.Path, sibling); err != nil {
			t.Fatal(err)
		}

		renameCalls := 0
		engine.renameAtNoReplaceFn = func(int, string, int, string, string, string) error {
			renameCalls++
			return errors.New("unexpected renameAtNoReplace")
		}
		defer func() { engine.renameAtNoReplaceFn = nil }()

		if _, err := engine.DeleteSession(ctx, h.ID, WorktreeCleanup{}); !errors.Is(err, ErrWorktreeAutoMoveUnsupported) {
			t.Fatalf("DeleteSession with sibling quarantine err=%v, want ErrWorktreeAutoMoveUnsupported", err)
		} else if cls := ClassifyCleanupError(err); !cls.ProvablyPreEffect || cls.SideEffectStarted {
			t.Fatalf("cls=%+v, want ProvablyPreEffect=true SideEffectStarted=false", cls)
		}
		if renameCalls != 0 {
			t.Fatalf("renameCalls=%d, want 0", renameCalls)
		}
		if got := readFile(t, filepath.Join(sibling, "note.txt")); got != "precious\n" {
			t.Fatalf("sibling quarantine content=%q, want precious", got)
		}

		// Move sibling into .lc-quarantine-vault/.staging-<id> with a control record.
		vaultDir := engine.quarantineVaultDir()
		if err := os.MkdirAll(vaultDir, 0o700); err != nil {
			t.Fatal(err)
		}
		id := "qv-20261205T000001Z-00000000000000aa"
		staged := filepath.Join(vaultDir, quarantineStagingPrefix+id)
		if err := os.Rename(sibling, staged); err != nil {
			t.Fatal(err)
		}
		savedHook := engine.renameAtNoReplaceFn
		engine.renameAtNoReplaceFn = nil
		if _, err := engine.writeControlMetaLocked(QuarantinedWorktree{
			ID:               id,
			State:            QuarantineStateStaging,
			Workspace:        engine.workspace,
			SessionID:        h.ID,
			Owner:            h.ID,
			OriginalPath:     identity.Path,
			Branch:           identity.Branch,
			CheckoutIdentity: repository.CheckoutRootIdentity(staged),
			QuarantinedAt:    time.Now().UTC(),
		}); err != nil {
			t.Fatal(err)
		}
		engine.renameAtNoReplaceFn = savedHook

		if _, err := engine.DeleteSession(ctx, h.ID, WorktreeCleanup{}); !errors.Is(err, ErrWorktreeAutoMoveUnsupported) {
			t.Fatalf("DeleteSession with staged vault entry err=%v, want ErrWorktreeAutoMoveUnsupported", err)
		} else if cls := ClassifyCleanupError(err); !cls.ProvablyPreEffect || cls.SideEffectStarted {
			t.Fatalf("staged cls=%+v, want ProvablyPreEffect=true SideEffectStarted=false", cls)
		}
		if renameCalls != 0 {
			t.Fatalf("renameCalls=%d, want 0", renameCalls)
		}
		if got := readFile(t, filepath.Join(staged, "note.txt")); got != "precious\n" {
			t.Fatalf("staged content=%q, want precious", got)
		}
		if _, err := os.Lstat(filepath.Join(engine.quarantineMetaDir(), id+".json")); err != nil {
			t.Fatalf("control record must remain intact: %v", err)
		}
	})

	t.Run("restore_prune_purge_and_startup_never_move_or_delete_vault_items", func(t *testing.T) {
		engine, _, id, _ := vaultedIgnored(t)
		renameCalls := 0
		engine.renameAtNoReplaceFn = func(int, string, int, string, string, string) error {
			renameCalls++
			return errors.New("unexpected renameAtNoReplace")
		}
		defer func() { engine.renameAtNoReplaceFn = nil }()

		if _, err := engine.RestoreQuarantinedWorktree(ctx, id, filepath.Join(t.TempDir(), "out")); !errors.Is(err, ErrQuarantineRestoreUnsupported) {
			t.Fatalf("RestoreQuarantinedWorktree err=%v, want ErrQuarantineRestoreUnsupported", err)
		}
		if _, _, err := engine.RestoreWorkspaceQuarantinedWorktree(ctx, id); !errors.Is(err, ErrQuarantineRestoreUnsupported) {
			t.Fatalf("RestoreWorkspaceQuarantinedWorktree err=%v, want ErrQuarantineRestoreUnsupported", err)
		}
		if err := engine.PurgeQuarantinedWorktree(ctx, id, ""); !errors.Is(err, ErrQuarantinePurgeRefused) {
			t.Fatalf("PurgeQuarantinedWorktree err=%v, want ErrQuarantinePurgeRefused", err)
		}
		pruneRes, err := engine.PruneQuarantinedWorktrees(ctx)
		if err != nil {
			t.Fatalf("PruneQuarantinedWorktrees: %v", err)
		}
		if len(pruneRes.Kept) != 1 || len(pruneRes.Reclaimed) != 0 {
			t.Fatalf("pruneRes=%+v, want Kept=1 Reclaimed=0", pruneRes)
		}
		if renameCalls != 0 {
			t.Fatalf("renameCalls=%d, want 0", renameCalls)
		}
		if got := readFile(t, filepath.Join(engine.quarantineVaultDir(), id, ".env")); got != "TOKEN=local\n" {
			t.Fatalf("vault payload altered: %q", got)
		}
		if _, err := os.Lstat(filepath.Join(engine.quarantineMetaDir(), id+".json")); err != nil {
			t.Fatalf("control record must remain intact: %v", err)
		}
	})
}

// TestCR19ScopeClosure_SafeOperationsAndTruthfulResults verifies Workpack B:
// non-destructive operations continue to work and never report DirectoryRemoved=true
// or BranchDeleted=true falsely.
func TestCR19ScopeClosure_SafeOperationsAndTruthfulResults(t *testing.T) {
	ctx := context.Background()
	engine, _ := worktreeEngine(t)

	// 1. Local session deletion succeeds cleanly.
	localH := newTestSession(t, engine, "local")
	localRes, err := engine.DeleteSession(ctx, localH.ID, WorktreeCleanup{})
	if err != nil {
		t.Fatalf("DeleteSession(local): %v", err)
	}
	if localRes.Worktree.DirectoryRemoved || localRes.Worktree.BranchDeleted || localRes.Worktree.Quarantined {
		t.Fatalf("local delete result not truthful: %+v", localRes)
	}

	// 2. Borrower unbind & deletion succeed without touching owner's checkout.
	ownerH, ownerWT := attachedSession(t, engine, "owner")
	borrowerH := newTestSession(t, engine, "borrower")
	rawWT, err := json.Marshal(ownerWT)
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.store.SetCoreMetadataKey(ctx, borrowerH.ID, session.MetadataKeyRuntime, rawWT); err != nil {
		t.Fatal(err)
	}
	borrowRes, err := engine.DeleteSession(ctx, borrowerH.ID, WorktreeCleanup{})
	if err != nil {
		t.Fatalf("DeleteSession(borrower): %v", err)
	}
	if borrowRes.Worktree.DirectoryRemoved || borrowRes.Worktree.BranchDeleted || borrowRes.Worktree.Quarantined {
		t.Fatalf("borrower delete result not truthful: %+v", borrowRes)
	}
	if _, err := os.Stat(ownerWT.Path); err != nil {
		t.Fatalf("owner checkout must remain intact after borrower delete: %v", err)
	}

	// 3. Owner after trusted local directory removal and registration resolution:
	//    (a0) absent dir while Git registration still exists -> pre-effect refusal ErrWorktreeRegistrationPending
	//    (a) unapplied branch + KeepBranch -> DirectoryRemoved=false, BranchDeleted=false, BranchKept=true
	//    (b) applied branch + Default -> DirectoryRemoved=false, BranchDeleted=true
	//    (c) missing branch + Default -> DirectoryRemoved=false, BranchDeleted=false
	writeFile(t, filepath.Join(ownerWT.Path, "unapplied.txt"), "commit me\n")
	gitIn(t, ownerWT.Path, "add", "unapplied.txt")
	gitIn(t, ownerWT.Path, "commit", "-qm", "unapplied")
	if err := os.RemoveAll(ownerWT.Path); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.DeleteSession(ctx, ownerH.ID, WorktreeCleanup{KeepBranch: true}); !errors.Is(err, ErrWorktreeRegistrationPending) {
		t.Fatalf("DeleteSession(owner missing dir while registered): %v, want ErrWorktreeRegistrationPending", err)
	}
	gitIn(t, engine.workspace, "worktree", "prune", "--expire", "now")
	kbRes, err := engine.DeleteSession(ctx, ownerH.ID, WorktreeCleanup{KeepBranch: true})
	if err != nil {
		t.Fatalf("DeleteSession(owner missing dir, KeepBranch): %v", err)
	}
	if kbRes.Worktree.DirectoryRemoved || kbRes.Worktree.BranchDeleted || !kbRes.Worktree.BranchKept || kbRes.Worktree.Quarantined {
		t.Fatalf("KeepBranch missing-dir result not truthful: %+v", kbRes)
	}
	if head, err := engine.repo.GitBranchHead(ctx, ownerWT.Branch); err != nil || head == "" {
		t.Fatalf("KeepBranch must keep branch: head=%q err=%v", head, err)
	}

	// Applied branch + missing dir + resolved registration -> BranchDeleted=true, DirectoryRemoved=false.
	appliedH, appliedWT := attachedSession(t, engine, "applied")
	gitIn(t, engine.workspace, "worktree", "remove", "--force", appliedWT.Path)
	defRes, err := engine.DeleteSession(ctx, appliedH.ID, WorktreeCleanup{})
	if err != nil {
		t.Fatalf("DeleteSession(applied missing dir): %v", err)
	}
	if defRes.Worktree.DirectoryRemoved || !defRes.Worktree.BranchDeleted || defRes.Worktree.BranchKept || defRes.Worktree.Quarantined {
		t.Fatalf("Default missing-dir result not truthful: %+v", defRes)
	}

	// Missing branch + missing dir -> BranchDeleted=false, DirectoryRemoved=false.
	noBranchH, noBranchWT := attachedSession(t, engine, "no-branch")
	if err := os.RemoveAll(noBranchWT.Path); err != nil {
		t.Fatal(err)
	}
	if err := engine.repo.GitPruneWorktrees(ctx); err != nil {
		t.Fatal(err)
	}
	gitIn(t, engine.workspace, "branch", "-D", noBranchWT.Branch)
	nbRes, err := engine.DeleteSession(ctx, noBranchH.ID, WorktreeCleanup{})
	if err != nil {
		t.Fatalf("DeleteSession(missing dir + missing branch): %v", err)
	}
	if nbRes.Worktree.DirectoryRemoved || nbRes.Worktree.BranchDeleted || nbRes.Worktree.Quarantined {
		t.Fatalf("missing-branch result must not claim BranchDeleted=true: %+v", nbRes)
	}
}

// TestCR19ScopeClosure_NEONACOBS01_VaultRootFIFOAndSymlinkNeverBlockUnderVaultLock verifies that
// replacing .lc-quarantine-vault itself with a FIFO or symlink fails closed immediately without
// blocking under vaultLock or following the symlink.
func TestCR19ScopeClosure_NEONACOBS01_VaultRootFIFOAndSymlinkNeverBlockUnderVaultLock(t *testing.T) {
	ctx := context.Background()

	t.Run("vault_root_fifo_does_not_block", func(t *testing.T) {
		engine, _ := worktreeEngine(t)
		if err := os.MkdirAll(engine.worktreeRoot, 0o700); err != nil {
			t.Fatal(err)
		}
		vaultDir := engine.quarantineVaultDir()
		if err := unix.Mkfifo(vaultDir, 0o600); err != nil {
			t.Fatalf("mkfifo: %v", err)
		}

		done := make(chan error, 1)
		go func() {
			_, err := engine.QuarantineVault(ctx)
			done <- err
		}()
		select {
		case err := <-done:
			if err == nil {
				t.Fatalf("QuarantineVault on FIFO vault root must fail closed")
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("QuarantineVault blocked on FIFO at .lc-quarantine-vault under vaultLock")
		}

		donePrune := make(chan error, 1)
		go func() {
			_, err := engine.PruneQuarantinedWorktrees(ctx)
			donePrune <- err
		}()
		select {
		case err := <-donePrune:
			if err == nil {
				t.Fatalf("PruneQuarantinedWorktrees on FIFO vault root must fail closed")
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("PruneQuarantinedWorktrees blocked on FIFO at .lc-quarantine-vault under vaultLock")
		}

		doneStaged := make(chan error, 1)
		go func() {
			_, err := engine.hasPendingStagedVaultEntry(ctx, filepath.Join(engine.worktreeRoot, "s1"))
			doneStaged <- err
		}()
		select {
		case err := <-doneStaged:
			if err == nil {
				t.Fatalf("hasPendingStagedVaultEntry on FIFO vault root must fail closed")
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("hasPendingStagedVaultEntry blocked on FIFO at .lc-quarantine-vault under vaultLock")
		}
	})

	t.Run("vault_root_symlink_not_followed", func(t *testing.T) {
		engine, _ := worktreeEngine(t)
		if err := os.MkdirAll(engine.worktreeRoot, 0o700); err != nil {
			t.Fatal(err)
		}
		outside := t.TempDir()
		writeFile(t, filepath.Join(outside, "item", "secret.txt"), "OUTSIDE\n")
		if err := os.Symlink(outside, engine.quarantineVaultDir()); err != nil {
			t.Fatal(err)
		}
		if _, err := engine.QuarantineVault(ctx); err == nil {
			t.Fatalf("QuarantineVault must reject symlinked .lc-quarantine-vault")
		}
		if _, err := engine.hasPendingStagedVaultEntry(ctx, filepath.Join(engine.worktreeRoot, "s1")); err == nil {
			t.Fatalf("hasPendingStagedVaultEntry must reject symlinked .lc-quarantine-vault")
		}
	})
}

// TestCR19ScopeClosure_NeonAdversarialProbesRefusedPreEffect re-runs all 4 runtime Neon AC
// adversarial probe topologies (P1–P4 from core-dt04-cr19-ac-boundary-neon-revalidation-20261205)
// and proves every single one refuses pre-effect with zero renames, zero object kidnapping,
// zero cross-workspace stranding, zero stale paths, and zero vault re-entry.
func TestCR19ScopeClosure_NeonAdversarialProbesRefusedPreEffect(t *testing.T) {
	ctx := context.Background()

	t.Run("P1_no_rollback_kidnap_of_third_object", func(t *testing.T) {
		engine, _, id, _ := vaultedIgnored(t)
		base := t.TempDir()
		dest := filepath.Join(base, "dest")
		innocentC := filepath.Join(base, "innocent-c")
		writeFile(t, filepath.Join(innocentC, "user_c.txt"), "USER_C_PRIVATE\n")

		renameCalls := 0
		engine.renameAtNoReplaceFn = func(int, string, int, string, string, string) error {
			renameCalls++
			return errors.New("unexpected rename")
		}
		defer func() { engine.renameAtNoReplaceFn = nil }()

		_, err := engine.RestoreQuarantinedWorktree(ctx, id, dest)
		if !errors.Is(err, ErrQuarantineRestoreUnsupported) {
			t.Fatalf("err=%v, want ErrQuarantineRestoreUnsupported", err)
		}
		if renameCalls != 0 {
			t.Fatalf("renameCalls=%d, want 0", renameCalls)
		}
		if got := readFile(t, filepath.Join(innocentC, "user_c.txt")); got != "USER_C_PRIVATE\n" {
			t.Fatalf("innocentC altered: %q", got)
		}
		if _, err := os.Lstat(filepath.Join(engine.quarantineVaultDir(), id, ".env")); err != nil {
			t.Fatalf("vault item must remain intact: %v", err)
		}
	})

	t.Run("P2_no_cross_workspace_stranding", func(t *testing.T) {
		engineA, _, idA, identityA := vaultedIgnored(t)
		vault := engineA.quarantineVaultDir()
		idB := "qv-20261204T000001Z-000000000000000b"
		itemBPath := filepath.Join(vault, idB)
		writeFile(t, filepath.Join(itemBPath, "ws_b_secret.txt"), "WORKSPACE_B_SECRET\n")

		renameCalls := 0
		engineA.renameAtNoReplaceFn = func(int, string, int, string, string, string) error {
			renameCalls++
			return errors.New("unexpected rename")
		}
		defer func() { engineA.renameAtNoReplaceFn = nil }()

		if _, err := engineA.InspectWorkspaceQuarantinedWorktree(ctx, idB); !errors.Is(err, ErrQuarantineItemNotFound) {
			t.Fatalf("Workspace A saw foreign item: %v", err)
		}
		_, _, err := engineA.RestoreWorkspaceQuarantinedWorktree(ctx, idA)
		if !errors.Is(err, ErrQuarantineRestoreUnsupported) {
			t.Fatalf("err=%v, want ErrQuarantineRestoreUnsupported", err)
		}
		if renameCalls != 0 {
			t.Fatalf("renameCalls=%d, want 0", renameCalls)
		}
		if _, err := os.Lstat(identityA.Path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("Workspace A bound path must remain untouched: %v", err)
		}
		if got := readFile(t, filepath.Join(itemBPath, "ws_b_secret.txt")); got != "WORKSPACE_B_SECRET\n" {
			t.Fatalf("Workspace B secret altered: %q", got)
		}
	})

	t.Run("P3_P4_no_stale_path_or_vault_reentry_on_explicit_restore", func(t *testing.T) {
		engine, _, id, _ := vaultedIgnored(t)
		base := t.TempDir()
		parent := filepath.Join(base, "parent")
		if err := os.Mkdir(parent, 0o755); err != nil {
			t.Fatal(err)
		}
		wantDest := filepath.Join(parent, "dest")

		renameCalls := 0
		engine.renameAtNoReplaceFn = func(int, string, int, string, string, string) error {
			renameCalls++
			return errors.New("unexpected rename")
		}
		defer func() { engine.renameAtNoReplaceFn = nil }()

		returnedPath, err := engine.RestoreQuarantinedWorktree(ctx, id, wantDest)
		if !errors.Is(err, ErrQuarantineRestoreUnsupported) {
			t.Fatalf("err=%v, want ErrQuarantineRestoreUnsupported", err)
		}
		if returnedPath != "" {
			t.Fatalf("returnedPath=%q, want empty on refusal", returnedPath)
		}
		if renameCalls != 0 {
			t.Fatalf("renameCalls=%d, want 0", renameCalls)
		}
		if _, err := os.Lstat(filepath.Join(engine.quarantineMetaDir(), id+".json")); err != nil {
			t.Fatalf("control record must remain intact: %v", err)
		}
		if got := readFile(t, filepath.Join(engine.quarantineVaultDir(), id, ".env")); got != "TOKEN=local\n" {
			t.Fatalf("vault item altered: %q", got)
		}
	})
}
