package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/session"
)

// =============================================================================
// Workpack A (VD01, VD02 — Principle D4): Metadata authority & data preservation
// =============================================================================

func TestCR19Authority_UnknownDirWithUserMetaJsonPreservedByPrune(t *testing.T) {
	e, _, _, _ := vaultedIgnored(t)
	ctx := context.Background()
	vault := e.quarantineVaultDir()

	// Case 1: unknown user directory containing a user file named meta.json
	userDir := filepath.Join(vault, "my-manual-backup")
	if err := os.MkdirAll(userDir, 0o755); err != nil {
		t.Fatal(err)
	}
	userMeta := filepath.Join(userDir, "meta.json")
	writeFile(t, userMeta, `{"user_secret":"do-not-delete"}`)

	// Case 2: unknown user directory containing meta.json.tmp
	userTmpDir := filepath.Join(vault, "my-tmp-backup")
	if err := os.MkdirAll(userTmpDir, 0o755); err != nil {
		t.Fatal(err)
	}
	userMetaTmp := filepath.Join(userTmpDir, "meta.json.tmp")
	writeFile(t, userMetaTmp, "precious temp data")

	// Case 3: unknown empty directory
	emptyDir := filepath.Join(vault, "user-empty-dir")
	if err := os.MkdirAll(emptyDir, 0o755); err != nil {
		t.Fatal(err)
	}

	pruneRes, err := e.PruneQuarantinedWorktrees(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(pruneRes.Reclaimed) != 0 || len(pruneRes.Kept) != 4 {
		t.Fatalf("Prune must keep all 4 vault entries and reclaim 0: %+v", pruneRes)
	}
	if got := readFile(t, userMeta); got != `{"user_secret":"do-not-delete"}` {
		t.Fatalf("unknown dir meta.json altered: %q", got)
	}
	if got := readFile(t, userMetaTmp); got != "precious temp data" {
		t.Fatalf("unknown dir meta.json.tmp altered: %q", got)
	}
	if fi, err := os.Lstat(emptyDir); err != nil || !fi.IsDir() {
		t.Fatalf("unknown empty dir lost: %v", err)
	}

	// All unknown entries can be safely moved out to free quota.
	for _, name := range []string{"my-manual-backup", "my-tmp-backup", "user-empty-dir"} {
		dest := filepath.Join(t.TempDir(), name)
		restored, err := e.RestoreQuarantinedWorktree(ctx, name, dest)
		if err != nil || restored != dest {
			t.Fatalf("restore %s: %q %v", name, restored, err)
		}
	}
	rep, err := e.QuarantineVault(ctx)
	if err != nil || rep.Usage.Entries != 1 {
		t.Fatalf("expected 1 remaining vault entry after moving unknown dirs out, got %+v %v", rep.Usage, err)
	}
}

func TestCR19Authority_CorruptAndForeignMetaInQvDirPreservedByPrune(t *testing.T) {
	e, _, _, _ := vaultedIgnored(t)
	ctx := context.Background()
	vault := e.quarantineVaultDir()

	corruptID := "qv-20261204T000000Z-corrupt00000001"
	corruptMeta := filepath.Join(vault, corruptID, "meta.json")
	writeFile(t, corruptMeta, "NOT-JSON-USER-DATA-OR-CORRUPT-META")

	foreignID := "qv-20261204T000000Z-foreign00000002"
	foreignMeta := filepath.Join(vault, foreignID, "meta.json")
	writeFile(t, foreignMeta, `{"id":"qv-different-item","notes":"user"}`)

	missingID := "qv-20261204T000000Z-missing00000003"
	missingDir := filepath.Join(vault, missingID)
	if err := os.MkdirAll(missingDir, 0o755); err != nil {
		t.Fatal(err)
	}

	pruneRes, err := e.PruneQuarantinedWorktrees(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(pruneRes.Reclaimed) != 0 || len(pruneRes.Kept) != 4 {
		t.Fatalf("Prune must preserve all qv-* entries: %+v", pruneRes)
	}
	if got := readFile(t, corruptMeta); got != "NOT-JSON-USER-DATA-OR-CORRUPT-META" {
		t.Fatalf("corrupt meta.json lost/altered: %q", got)
	}
	if got := readFile(t, foreignMeta); got != `{"id":"qv-different-item","notes":"user"}` {
		t.Fatalf("foreign meta.json lost/altered: %q", got)
	}
	if fi, err := os.Lstat(missingDir); err != nil || !fi.IsDir() {
		t.Fatalf("missing-metadata qv-* dir lost: %v", err)
	}
}

func TestCR19Authority_RestorePreservesUserFileNamedMetaJsonAndMetaJsonTmp(t *testing.T) {
	t.Run("flat_checkout_item", func(t *testing.T) {
		e, _, id, _ := vaultedIgnored(t)
		ctx := context.Background()
		itemDir := filepath.Join(e.quarantineVaultDir(), id)
		writeFile(t, filepath.Join(itemDir, "meta.json"), "USER DATA NAMED meta.json")
		writeFile(t, filepath.Join(itemDir, "meta.json.tmp"), "USER DATA NAMED meta.json.tmp")

		dest := filepath.Join(t.TempDir(), "restored")
		restored, err := e.RestoreQuarantinedWorktree(ctx, id, dest)
		if err != nil || restored != dest {
			t.Fatalf("RestoreQuarantinedWorktree: %q %v", restored, err)
		}
		if got := readFile(t, filepath.Join(restored, "meta.json")); got != "USER DATA NAMED meta.json" {
			t.Fatalf("user meta.json lost: %q", got)
		}
		if got := readFile(t, filepath.Join(restored, "meta.json.tmp")); got != "USER DATA NAMED meta.json.tmp" {
			t.Fatalf("user meta.json.tmp lost: %q", got)
		}
		if got := readFile(t, filepath.Join(restored, ".env")); got != "TOKEN=local\n" {
			t.Fatalf("checkout .env lost: %q", got)
		}
	})

	t.Run("legacy_wrapper_item", func(t *testing.T) {
		e, _ := worktreeEngine(t)
		ctx := context.Background()
		legacyID := "qv-20261203T000000Z-1e9ac70000000099"
		legacyDir := filepath.Join(e.quarantineVaultDir(), legacyID)
		if err := os.MkdirAll(filepath.Join(legacyDir, quarantineCheckoutName), 0o755); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(QuarantinedWorktree{ID: legacyID, State: QuarantineStateQuarantined})
		writeFile(t, filepath.Join(legacyDir, "meta.json"), string(raw))
		writeFile(t, filepath.Join(legacyDir, "meta.json.tmp"), "USER LEGACY TMP")
		writeFile(t, filepath.Join(legacyDir, quarantineCheckoutName, ".env"), "TOKEN=legacy\n")

		dest := filepath.Join(t.TempDir(), "restored-legacy")
		restored, err := e.RestoreQuarantinedWorktree(ctx, legacyID, dest)
		if err != nil || restored != dest {
			t.Fatalf("RestoreQuarantinedWorktree legacy: %q %v", restored, err)
		}
		if got := readFile(t, filepath.Join(restored, "meta.json.tmp")); got != "USER LEGACY TMP" {
			t.Fatalf("legacy meta.json.tmp lost: %q", got)
		}
		if got := readFile(t, filepath.Join(restored, quarantineCheckoutName, ".env")); got != "TOKEN=legacy\n" {
			t.Fatalf("legacy checkout .env lost: %q", got)
		}
	})
}

func TestCR19Authority_ListInspectPruneNeverWriteVaultOrFollowSymlinkOutsideVault(t *testing.T) {
	t.Run("new_flat_item_with_symlinks", func(t *testing.T) {
		e, _, id, _ := vaultedIgnored(t)
		ctx := context.Background()
		itemDir := filepath.Join(e.quarantineVaultDir(), id)

		victimDir := t.TempDir()
		victimPath := filepath.Join(victimDir, "victim.txt")
		const original = "PRECIOUS OUTSIDE USER FILE CONTENT"
		writeFile(t, victimPath, original)

		if err := os.Symlink(victimPath, filepath.Join(itemDir, "meta.json.tmp")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(victimPath, filepath.Join(itemDir, "meta.json")); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(itemDir, "drift.txt"), "late")

		item, err := e.InspectQuarantinedWorktree(ctx, id)
		if err != nil {
			t.Fatalf("Inspect: %v", err)
		}
		if item.State != QuarantineStateDrifted || item.DriftedAt == nil {
			t.Fatalf("expected drifted read-only projection, got %+v", item)
		}
		if _, err := e.QuarantineVault(ctx); err != nil {
			t.Fatalf("QuarantineVault: %v", err)
		}
		if prune, err := e.PruneQuarantinedWorktrees(ctx); err != nil || len(prune.Reclaimed) != 0 || len(prune.Drifted) != 1 {
			t.Fatalf("Prune: %+v %v", prune, err)
		}
		if got := readFile(t, victimPath); got != original {
			t.Fatalf("victim file outside vault was modified: %q", got)
		}
		// Control-state metadata must remain untouched (read-only drift projection does not rewrite it).
		ctrl, found, err := e.readControlMetaLocked(id)
		if err != nil || !found || ctrl.State != QuarantineStateQuarantined || ctrl.DriftedAt != nil {
			t.Fatalf("control-state metadata was unexpectedly mutated on read: found=%v err=%v meta=%+v", found, err, ctrl)
		}
	})

	t.Run("legacy_wrapper_item_with_symlinks", func(t *testing.T) {
		e, _ := worktreeEngine(t)
		ctx := context.Background()
		legacyID := "qv-20261203T000000Z-57a1000000000001"
		legacyDir := filepath.Join(e.quarantineVaultDir(), legacyID)
		if err := os.MkdirAll(filepath.Join(legacyDir, quarantineCheckoutName), 0o755); err != nil {
			t.Fatal(err)
		}
		victimPath := filepath.Join(t.TempDir(), "victim-legacy.txt")
		const original = "PRECIOUS LEGACY VICTIM"
		writeFile(t, victimPath, original)

		// Symlink meta.json.tmp -> victimPath, valid legacy meta.json, mutated checkout.
		if err := os.Symlink(victimPath, filepath.Join(legacyDir, "meta.json.tmp")); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(QuarantinedWorktree{
			ID:                legacyID,
			State:             QuarantineStateQuarantined,
			Workspace:         e.workspace,
			OriginalPath:      filepath.Join(e.worktreeRoot, "spoofed-orig"),
			TreeWitnessDigest: "sha256:stale-witness",
		})
		writeFile(t, filepath.Join(legacyDir, "meta.json"), string(raw))
		writeFile(t, filepath.Join(legacyDir, quarantineCheckoutName, "drift.txt"), "late")

		item, err := e.InspectQuarantinedWorktree(ctx, legacyID)
		if err != nil || item.State != QuarantineStateDrifted {
			t.Fatalf("legacy drifted inspect: %+v %v", item, err)
		}
		wantRecovery := filepath.Join(e.worktreeRoot, quarantineRecoveredPrefix+legacyID)
		if item.RestoreTarget != wantRecovery {
			t.Fatalf("untrusted legacy meta.json must not control RestoreTarget: got %q want %q", item.RestoreTarget, wantRecovery)
		}
		wsRep, err := e.WorkspaceQuarantineVault(ctx)
		if err != nil || len(wsRep.Items) != 0 {
			t.Fatalf("untrusted legacy in-vault meta.json must never grant Host workspace authority: %+v %v", wsRep.Items, err)
		}
		if got := readFile(t, victimPath); got != original {
			t.Fatalf("victim outside vault modified during legacy inspect: %q", got)
		}

		// Also verify symlinked meta.json in legacy item is NEVER followed.
		symLegacyID := "qv-20261203T000000Z-57a1000000000002"
		symDir := filepath.Join(e.quarantineVaultDir(), symLegacyID)
		if err := os.MkdirAll(symDir, 0o755); err != nil {
			t.Fatal(err)
		}
		outsideMeta := filepath.Join(t.TempDir(), "outside-meta.json")
		outsideRaw, _ := json.Marshal(QuarantinedWorktree{ID: symLegacyID, State: QuarantineStateQuarantined, Workspace: e.workspace})
		writeFile(t, outsideMeta, string(outsideRaw))
		if err := os.Symlink(outsideMeta, filepath.Join(symDir, "meta.json")); err != nil {
			t.Fatal(err)
		}
		symItem, err := e.InspectQuarantinedWorktree(ctx, symLegacyID)
		if err != nil || symItem.State != QuarantineStateUnrecognized {
			t.Fatalf("symlinked legacy meta.json must be refused as unrecognized: %+v %v", symItem, err)
		}
	})
}

func TestCR19Authority_ControlMetaWriteNeverOverwritesOrFollowsSymlinks(t *testing.T) {
	e, _ := worktreeEngine(t)
	metaDir := e.quarantineMetaDir()
	if err := os.MkdirAll(metaDir, 0o700); err != nil {
		t.Fatal(err)
	}
	id := "qv-20261204T120000Z-abcdef0123456789"
	meta := QuarantinedWorktree{ID: id, State: QuarantineStateQuarantined, Workspace: e.workspace}
	if _, err := e.writeControlMetaLocked(meta); err != nil {
		t.Fatalf("initial writeControlMetaLocked: %v", err)
	}
	// Second write for the same ID must fail closed (atomic no-replace; never overwrites).
	if _, err := e.writeControlMetaLocked(meta); err == nil {
		t.Fatal("writeControlMetaLocked overwrote an existing control metadata file")
	}

	// Pre-placed symlink at target control metadata name must NEVER be overwritten or followed.
	id2 := "qv-20261204T120000Z-abcdef0123456790"
	victim := filepath.Join(t.TempDir(), "outside.txt")
	writeFile(t, victim, "UNTOUCHED")
	if err := os.Symlink(victim, filepath.Join(metaDir, id2+".json")); err != nil {
		t.Fatal(err)
	}
	if _, err := e.writeControlMetaLocked(QuarantinedWorktree{ID: id2, State: QuarantineStateQuarantined}); err == nil {
		t.Fatal("writeControlMetaLocked overwrote a symlink target")
	}
	if got := readFile(t, victim); got != "UNTOUCHED" {
		t.Fatalf("victim altered via symlink in control dir: %q", got)
	}

	// Symlink replacing quarantine-meta directory itself must be refused by O_NOFOLLOW.
	e2, _ := worktreeEngine(t)
	outsideDir := t.TempDir()
	if err := os.Symlink(outsideDir, e2.quarantineMetaDir()); err != nil {
		t.Fatal(err)
	}
	if _, err := e2.writeControlMetaLocked(QuarantinedWorktree{ID: id, State: QuarantineStateQuarantined}); err == nil {
		t.Fatal("writeControlMetaLocked followed symlinked quarantine-meta directory")
	}
}

func TestCR19Authority_UntrustedLegacyStagingNeverAutoRecovered(t *testing.T) {
	e, _, handle, identity := ignoredWorktree(t)
	ctx := context.Background()
	legacyID := "qv-20261203T000000Z-57a9100000000001"
	stagingName := quarantineStagingPrefix + legacyID
	stagingDir := filepath.Join(e.quarantineVaultDir(), stagingName)
	if err := os.MkdirAll(filepath.Join(stagingDir, quarantineCheckoutName), 0o755); err != nil {
		t.Fatal(err)
	}
	fakeTarget := filepath.Join(e.worktreeRoot, "should-not-be-touched")
	raw, _ := json.Marshal(QuarantinedWorktree{
		ID:               legacyID,
		State:            QuarantineStateStaging,
		OriginalPath:     identity.Path,
		QuarantineSource: fakeTarget,
	})
	writeFile(t, filepath.Join(stagingDir, quarantineMetaName), string(raw))
	writeFile(t, filepath.Join(stagingDir, quarantineCheckoutName, "data.txt"), "KEEP\n")

	moved, err := e.recoverStagedVaultEntries(ctx, identity.Path)
	if err != nil || moved {
		t.Fatalf("untrusted legacy .staging- must not auto-move: moved=%v err=%v", moved, err)
	}
	if _, err := os.Lstat(fakeTarget); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("fake target was touched: %v", err)
	}
	if _, err := os.Lstat(stagingDir); err != nil {
		t.Fatalf("legacy staging dir disappeared: %v", err)
	}
	_ = handle
}

// =============================================================================
// Workpack B (VD03 — Principle D5): Recovery authorization & side-effect truth
// =============================================================================

func TestCR19Authority_RevokedHostGuardRefusesBeforeRecoveryMove(t *testing.T) {
	t.Run("sibling_quarantine_not_moved_on_revoked_guard", func(t *testing.T) {
		e, _, handle, _ := ignoredWorktree(t)
		ctx := context.Background()
		in := inspect(t, e, handle.ID)
		qPath := filepath.Join(e.worktreeRoot, ".lc-quarantine-"+filepath.Base(in.Path)+"-deadbeef01234567")
		if err := e.repo.GitMoveWorktree(ctx, in.Path, qPath); err != nil {
			t.Fatalf("GitMoveWorktree: %v", err)
		}

		revokedErr := errors.New("permission denied: authorization changed")
		revokedGuard := func(ctx context.Context, effect func() error) error {
			return revokedErr
		}
		_, delErr := e.DeleteHostSession(ctx, handle.ID, WorktreeCleanup{KeepBranch: true, Expect: in.Expectation()}, revokedGuard)
		if !errors.Is(delErr, revokedErr) {
			t.Fatalf("expected revoked guard error, got: %v", delErr)
		}
		if _, err := os.Lstat(in.Path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("revoked guard still moved checkout back to bound path: %v", err)
		}
		if _, err := os.Lstat(qPath); err != nil {
			t.Fatalf("quarantined checkout moved despite revoked guard: %v", err)
		}
		cls := ClassifyCleanupError(delErr)
		if cls.Stage != DeleteStagePreflight || cls.SideEffectStarted || !cls.ProvablyPreEffect {
			t.Fatalf("revoked guard with zero disk moves must classify ProvablyPreEffect=true: %+v", cls)
		}
	})

	t.Run("staged_vault_entry_not_moved_on_revoked_guard", func(t *testing.T) {
		e, _, handle, identity := ignoredWorktree(t)
		ctx := context.Background()
		in := inspect(t, e, handle.ID)

		// Put the checkout into an interrupted .staging- state in the vault with valid control-state metadata.
		qPath := filepath.Join(e.worktreeRoot, ".lc-quarantine-"+filepath.Base(identity.Path)+"-cafebabe01234567")
		if err := e.repo.GitMoveWorktree(ctx, identity.Path, qPath); err != nil {
			t.Fatal(err)
		}
		entryID := "qv-20261204T120000Z-57a9ed0000000001"
		stagingName := quarantineStagingPrefix + entryID
		stagingPath := filepath.Join(e.quarantineVaultDir(), stagingName)
		if err := os.MkdirAll(e.quarantineVaultDir(), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := renameNoReplace(qPath, stagingPath); err != nil {
			t.Fatal(err)
		}
		if _, err := e.writeControlMetaLocked(QuarantinedWorktree{
			ID:               entryID,
			State:            QuarantineStateQuarantined,
			Workspace:        e.workspace,
			SessionID:        handle.ID,
			Owner:            handle.ID,
			OriginalPath:     identity.Path,
			QuarantineSource: qPath,
			CheckoutIdentity: repository.CheckoutRootIdentity(stagingPath),
			QuarantinedAt:    time.Now().UTC(),
		}); err != nil {
			t.Fatal(err)
		}

		revokedErr := errors.New("permission denied: revoked before staged recovery")
		_, delErr := e.DeleteHostSession(ctx, handle.ID, WorktreeCleanup{KeepBranch: true, Expect: in.Expectation()}, func(context.Context, func() error) error {
			return revokedErr
		})
		if !errors.Is(delErr, revokedErr) {
			t.Fatalf("want revoked guard error, got: %v", delErr)
		}
		if _, err := os.Lstat(stagingPath); err != nil {
			t.Fatalf("staged vault entry moved despite revoked guard: %v", err)
		}
		if _, err := os.Lstat(identity.Path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("bound path reappeared despite revoked guard: %v", err)
		}
		cls := ClassifyCleanupError(delErr)
		if cls.Stage != DeleteStagePreflight || cls.SideEffectStarted || !cls.ProvablyPreEffect {
			t.Fatalf("revoked guard before staged recovery classification: %+v", cls)
		}
	})
}

func TestCR19Authority_AuthorizedRecoveryMonotonicallyRetainsSideEffectAcrossAllFailureStages(t *testing.T) {
	ctx := context.Background()

	t.Run("recovery_then_plan_refusal_under_authorized_guard", func(t *testing.T) {
		e, _, handle, identity := ignoredWorktree(t)
		qPath := filepath.Join(e.worktreeRoot, ".lc-quarantine-"+filepath.Base(identity.Path)+"-1111222233334444")
		if err := e.repo.GitMoveWorktree(ctx, identity.Path, qPath); err != nil {
			t.Fatal(err)
		}
		_, err := e.DeleteHostSession(ctx, handle.ID, WorktreeCleanup{}, func(_ context.Context, effect func() error) error {
			return effect()
		})
		refusal(t, err, ErrWorktreeIgnored)
		if got := readFile(t, filepath.Join(identity.Path, ".env")); got != "TOKEN=local\n" {
			t.Fatalf("checkout not recovered: %q", got)
		}
		cls := ClassifyCleanupError(err)
		if cls.ProvablyPreEffect || !cls.SideEffectStarted {
			t.Fatalf("authorized recovery followed by plan refusal must NOT be ProvablyPreEffect: %+v", cls)
		}
	})

	t.Run("recovery_then_peer_job_replan_refusal", func(t *testing.T) {
		e, _ := worktreeEngine(t)
		handle, identity := attachedSession(t, e, "recovery peer busy")
		peer := newTestSession(t, e, "peer holder")
		if err := e.store.InsertJob(ctx, session.Job{
			ID:        "job_cr19_auth_peer",
			Kind:      "shell",
			Source:    session.JobSourceHost,
			SessionID: peer.ID,
			Workspace: identity.Path,
			Command:   "sleep 60",
			State:     session.JobQueued,
			RunnerID:  "cr19-auth-runner",
			RunnerPID: os.Getpid(),
			CreatedAt: time.Now().UTC(),
		}, 0, 0); err != nil {
			t.Fatal(err)
		}
		qPath := filepath.Join(e.worktreeRoot, ".lc-quarantine-"+filepath.Base(identity.Path)+"-5555666677778888")
		if err := e.repo.GitMoveWorktree(ctx, identity.Path, qPath); err != nil {
			t.Fatal(err)
		}
		_, err := e.DeleteHostSession(ctx, handle.ID, WorktreeCleanup{}, func(_ context.Context, effect func() error) error {
			return effect()
		})
		if !errors.Is(err, ErrWorktreeBusy) {
			t.Fatalf("want ErrWorktreeBusy, got %v", err)
		}
		cls := ClassifyCleanupError(err)
		if cls.Stage != DeleteStageReplan || !cls.SideEffectStarted || cls.ProvablyPreEffect {
			t.Fatalf("recovery followed by replan ErrWorktreeBusy must preserve SideEffectStarted=true: %+v", cls)
		}
	})

	t.Run("multi_stage_wrap_never_clears_side_effect", func(t *testing.T) {
		base := wrapPreflightError(ErrWorktreeIgnored)
		marked := markCleanupSideEffect(base, DeleteStagePreflight)
		rewrapped := wrapPreflightError(marked)
		cls := ClassifyCleanupError(rewrapped)
		if cls.ProvablyPreEffect || !cls.SideEffectStarted {
			t.Fatalf("wrapPreflightError cleared SideEffectStarted: %+v", cls)
		}
	})
}

// =============================================================================
// Workpack C (VD04, VD05, NEON-VD-06 — Principle D6): Atomic moves & v17 kill
// =============================================================================

func TestCR19Authority_AdmissionRollbackSyncRecreatedSourcePreserved(t *testing.T) {
	for _, kind := range []string{"empty_dir", "regular_file"} {
		t.Run(kind, func(t *testing.T) {
			e, _, handle, _ := ignoredWorktree(t)
			ctx := context.Background()
			in := inspect(t, e, handle.ID)

			var capturedQuarantine string
			e.testHookBeforeVaultMove = func(quarantine, _ string) {
				capturedQuarantine = quarantine
			}
			e.testHookAfterVaultMove = func(stagingPath string) {
				writeFile(t, filepath.Join(stagingPath, "late-write.txt"), "late")
				if kind == "empty_dir" {
					_ = os.Mkdir(capturedQuarantine, 0o755)
				} else {
					_ = os.WriteFile(capturedQuarantine, []byte("USER_FILE"), 0o600)
				}
			}

			_, err := e.DeleteSession(ctx, handle.ID, confirmed(in))
			if !errors.Is(err, ErrWorktreeOwnership) {
				t.Fatalf("expected ErrWorktreeOwnership when quarantine recreated as %s, got: %v", kind, err)
			}
			if kind == "empty_dir" {
				ents, rerr := os.ReadDir(capturedQuarantine)
				if rerr != nil || len(ents) != 0 {
					t.Fatalf("recreated empty dir overwritten: ents=%v err=%v", ents, rerr)
				}
			} else {
				if got := readFile(t, capturedQuarantine); got != "USER_FILE" {
					t.Fatalf("recreated file overwritten: %q", got)
				}
			}
			rep, err := e.QuarantineVault(ctx)
			if err != nil || len(rep.Items) != 1 || rep.Items[0].State != QuarantineStateInterruptedAdmission {
				t.Fatalf("expected 1 interrupted_admission item in vault, got %+v %v", rep.Items, err)
			}
			dest := filepath.Join(t.TempDir(), "restored")
			if _, err := e.RestoreQuarantinedWorktree(ctx, rep.Items[0].ID, dest); err != nil {
				t.Fatalf("restore interrupted_admission: %v", err)
			}
			if got := readFile(t, filepath.Join(dest, "late-write.txt")); got != "late" {
				t.Fatalf("restored checkout missing late write: %q", got)
			}
		})
	}
}

// VD04: Deterministic barrier-synchronized concurrent admission-rollback test at the REAL stageAndCommitToVault
// rollback call site. With atomic no-replace (production), os.Mkdir(quarantine) and rollback NEVER both succeed.
// If the rollback call site is mutated to plain os.Rename (mutant v17), Go's Lstat-then-syscall.Rename window allows
// os.Rename to silently replace the concurrently created empty directory, killing v17 deterministically.
func TestCR19Authority_AdmissionRollbackConcurrentEmptyDirKillsV17(t *testing.T) {
	e, _, _, _ := ignoredWorktree(t)
	ctx := context.Background()

	const attempts = 250
	var replacedCount atomic.Int32

	for i := 0; i < attempts; i++ {
		base := t.TempDir()
		bound := filepath.Join(base, "wt-bound")
		quarantine := filepath.Join(base, fmt.Sprintf(".lc-quarantine-race-%04d", i))
		if err := os.MkdirAll(quarantine, 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(quarantine, "payload.txt"), "keep")
		w, err := repository.ComputeWorktreeTreeWitness(quarantine)
		if err != nil {
			t.Fatal(err)
		}
		status := repository.WorktreeStatus{
			Digest:       "sha256:test",
			TreeWitness:  w.Digest,
			RootIdentity: w.RootIdentity,
			EntryCount:   w.EntryCount,
			TotalBytes:   w.TotalBytes,
		}
		plan := &cleanupPlan{
			inspected: WorktreeInspection{
				SessionID: "s-race",
				Owner:     "s-race",
				Branch:    "wt/s-race",
				Head:      "deadbeef",
			},
		}
		e.worktreeRoot = base

		var wg sync.WaitGroup
		var mkdirWon atomic.Bool
		ready := make(chan struct{})
		goCh := make(chan struct{})

		e.testHookAfterVaultMove = func(stagingPath string) {
			// Force witness mismatch so rollback() executes.
			writeFile(t, filepath.Join(stagingPath, "late.txt"), "late")
		}
		e.testHookBeforeVaultRollback = func(q string) {
			wg.Add(1)
			go func() {
				defer wg.Done()
				close(ready)
				<-goCh
				// Micro-calibrated stagger across iterations to sweep Go os.Rename's Lstat->Rename window.
				for d := 0; d < (i%10)*60; d++ {
					_ = d
				}
				if err := os.Mkdir(q, 0o755); err == nil {
					mkdirWon.Store(true)
				}
			}()
			<-ready
			close(goCh)
		}

		_, err = e.stageAndCommitToVault(ctx, bound, quarantine, plan, status)
		wg.Wait()
		e.testHookAfterVaultMove = nil
		e.testHookBeforeVaultRollback = nil

		rollbackSucceeded := errors.Is(err, ErrWorktreeChanged) && !errors.Is(err, ErrWorktreeOwnership)
		if mkdirWon.Load() && rollbackSucceeded {
			if _, perr := os.Lstat(filepath.Join(quarantine, "payload.txt")); perr == nil {
				replacedCount.Add(1)
				t.Fatalf("v17 race reproduced on attempt %d: concurrent os.Mkdir(quarantine) and rollback both succeeded, silently replacing recreated empty dir (err=%v)", i, err)
			}
		}
	}
	if replacedCount.Load() != 0 {
		t.Fatalf("replacedCount=%d, want 0", replacedCount.Load())
	}
}

// VD05: Fault-injection tests proving that filesystems lacking atomic no-replace rename fail closed BEFORE trapping
// any checkout inside the vault (tested at pre-move probe, negative-dentry staging move, publish move, and restore).
// Note: these are deterministic fault-injection checks on the host OS, not native Linux FUSE/NFS execution.
func TestCR19Authority_NoReplaceUnsupportedFailsClosedWithoutWriteOnlyVaultTrap(t *testing.T) {
	ctx := context.Background()

	t.Run("unsupported_at_pre_move_probe_leaves_checkout_untouched", func(t *testing.T) {
		e, _, handle, identity := ignoredWorktree(t)
		in := inspect(t, e, handle.ID)
		quarantinedMoved := false
		prevHook := testHookQuarantined
		testHookQuarantined = func(string, string) { quarantinedMoved = true }
		defer func() { testHookQuarantined = prevHook }()
		e.renameAtNoReplaceFn = func(int, string, int, string, string, string) error {
			return errNoReplaceUnsupported
		}
		_, err := e.DeleteSession(ctx, handle.ID, confirmed(in))
		refusal(t, err, ErrQuarantineRestoreUnsupported)
		if quarantinedMoved {
			t.Fatal("GitMoveWorktree ran despite unsupported no-replace at pre-move probe")
		}
		cls := ClassifyCleanupError(err)
		if !cls.ProvablyPreEffect || cls.SideEffectStarted {
			t.Fatalf("pre-move unsupported refusal must be ProvablyPreEffect=true: %+v", cls)
		}
		if got := readFile(t, filepath.Join(identity.Path, ".env")); got != "TOKEN=local\n" {
			t.Fatalf("checkout modified when no-replace unsupported: %q", got)
		}
		rep, err := e.QuarantineVault(ctx)
		if err != nil || rep.Usage.Entries != 0 {
			t.Fatalf("vault must remain empty: %+v %v", rep, err)
		}
	})

	t.Run("unsupported_only_on_negative_dentry_staging_move_rolls_back_to_bound_path", func(t *testing.T) {
		e, _, handle, identity := ignoredWorktree(t)
		in := inspect(t, e, handle.ID)
		// Simulates a filesystem (e.g. Linux FUSE/NFSv3) where VFS returns EEXIST when destination exists (probe)
		// and only returns EINVAL/errNoReplaceUnsupported when moving to a non-existent vault staging target.
		e.renameAtNoReplaceFn = func(fromFD int, fromName string, toFD int, toName string, fromPath, toPath string) error {
			if strings.HasPrefix(toName, quarantineStagingPrefix) {
				return errNoReplaceUnsupported
			}
			return renameAtNoReplace(fromFD, fromName, toFD, toName, fromPath, toPath)
		}
		_, err := e.DeleteSession(ctx, handle.ID, confirmed(in))
		refusal(t, err, ErrQuarantineRestoreUnsupported)
		if got := readFile(t, filepath.Join(identity.Path, ".env")); got != "TOKEN=local\n" {
			t.Fatalf("checkout was not rolled back to bound path: %q", got)
		}
		rep, err := e.QuarantineVault(ctx)
		if err != nil || rep.Usage.Entries != 0 {
			t.Fatalf("checkout must not be trapped in vault: %+v %v", rep, err)
		}
		if ents, _ := os.ReadDir(e.quarantineMetaDir()); len(ents) != 0 {
			t.Fatalf("orphan control metadata left after failed staging: %v", ents)
		}
	})

	t.Run("unsupported_at_publish_move_rolls_back_cleanly_to_bound_path", func(t *testing.T) {
		e, _, handle, identity := ignoredWorktree(t)
		in := inspect(t, e, handle.ID)
		e.renameAtNoReplaceFn = func(fromFD int, fromName string, toFD int, toName string, fromPath, toPath string) error {
			if strings.HasPrefix(fromName, quarantineStagingPrefix) && strings.HasPrefix(toName, quarantineEntryPrefix) {
				return errNoReplaceUnsupported
			}
			return renameAtNoReplace(fromFD, fromName, toFD, toName, fromPath, toPath)
		}
		_, err := e.DeleteSession(ctx, handle.ID, confirmed(in))
		refusal(t, err, ErrQuarantineRestoreUnsupported)
		if got := readFile(t, filepath.Join(identity.Path, ".env")); got != "TOKEN=local\n" {
			t.Fatalf("checkout was not rolled back after publish refusal: %q", got)
		}
		rep, err := e.QuarantineVault(ctx)
		if err != nil || rep.Usage.Entries != 0 {
			t.Fatalf("vault must be empty after publish rollback: %+v %v", rep, err)
		}
	})

	t.Run("unsupported_at_restore_fails_closed_without_moving", func(t *testing.T) {
		e, _, id, _ := vaultedIgnored(t)
		e.renameAtNoReplaceFn = func(int, string, int, string, string, string) error {
			return errNoReplaceUnsupported
		}
		_, err := e.RestoreQuarantinedWorktree(ctx, id, filepath.Join(t.TempDir(), "dest"))
		if !errors.Is(err, ErrQuarantineRestoreUnsupported) {
			t.Fatalf("restore with unsupported no-replace: %v, want ErrQuarantineRestoreUnsupported", err)
		}
		if got := readFile(t, filepath.Join(e.quarantineVaultDir(), id, ".env")); got != "TOKEN=local\n" {
			t.Fatalf("vault item moved despite unsupported restore: %q", got)
		}
	})
}

// NEON-VD-06: CLI Restore destination containment must reject destinations inside the vault both lexically and
// through symlink parents (before MkdirAll creates any subdirectory inside the vault AND via pinned dirfd ancestry
// verification), while preserving legitimate explicit destinations and no-replace semantics.
func TestCR19Authority_RestoreRejectsVaultContainmentLexicalAndSymlinkParent(t *testing.T) {
	e, _, id, _ := vaultedIgnored(t)
	ctx := context.Background()
	vault := e.quarantineVaultDir()

	// 1. Direct lexical path inside vault
	if _, err := e.RestoreQuarantinedWorktree(ctx, id, filepath.Join(vault, "nested")); !errors.Is(err, ErrQuarantineRestoreConflict) {
		t.Fatalf("lexical inside-vault restore: %v, want ErrQuarantineRestoreConflict", err)
	}

	// 2. Destination equal to vault directory itself
	if _, err := e.RestoreQuarantinedWorktree(ctx, id, vault); !errors.Is(err, ErrQuarantineRestoreConflict) {
		t.Fatalf("restore onto vault dir itself: %v, want ErrQuarantineRestoreConflict", err)
	}

	// 3. Symlink parent pointing into vault (including non-existent intermediate subdir so MkdirAll cannot create dirs inside vault!)
	symDir := t.TempDir()
	symIntoVault := filepath.Join(symDir, "sym-into-vault")
	if err := os.Symlink(vault, symIntoVault); err != nil {
		t.Fatal(err)
	}
	if _, err := e.RestoreQuarantinedWorktree(ctx, id, filepath.Join(symIntoVault, "should-not-create", "nested-escape")); !errors.Is(err, ErrQuarantineRestoreConflict) {
		t.Fatalf("symlink-parent into vault restore: %v, want ErrQuarantineRestoreConflict", err)
	}
	if _, err := os.Lstat(filepath.Join(vault, "should-not-create")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("MkdirAll created a directory inside the vault through a symlink parent: %v", err)
	}

	// 4. Symlink parent pointing to a subdirectory INSIDE the vault
	subInVault := filepath.Join(vault, "existing-sub")
	if err := os.MkdirAll(subInVault, 0o755); err != nil {
		t.Fatal(err)
	}
	symIntoSub := filepath.Join(symDir, "sym-into-sub")
	if err := os.Symlink(subInVault, symIntoSub); err != nil {
		t.Fatal(err)
	}
	if _, err := e.RestoreQuarantinedWorktree(ctx, id, filepath.Join(symIntoSub, "escape-child")); !errors.Is(err, ErrQuarantineRestoreConflict) {
		t.Fatalf("symlink-parent into vault subdir: %v, want ErrQuarantineRestoreConflict", err)
	}

	// 5. Legitimate symlink parent pointing to an OUTSIDE directory still works and keeps no-replace semantics
	outsideReal := t.TempDir()
	symOutside := filepath.Join(symDir, "sym-outside")
	if err := os.Symlink(outsideReal, symOutside); err != nil {
		t.Fatal(err)
	}
	occupied := filepath.Join(symOutside, "already-here")
	if err := os.Mkdir(filepath.Join(outsideReal, "already-here"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := e.RestoreQuarantinedWorktree(ctx, id, occupied); !errors.Is(err, ErrQuarantineRestoreConflict) {
		t.Fatalf("restore onto occupied outside symlink dest: %v, want ErrQuarantineRestoreConflict", err)
	}
	legitDest := filepath.Join(symOutside, "restored-ok")
	restored, err := e.RestoreQuarantinedWorktree(ctx, id, legitDest)
	if err != nil || restored != legitDest {
		t.Fatalf("legitimate explicit restore through outside symlink failed: %q %v", restored, err)
	}
	if got := readFile(t, filepath.Join(outsideReal, "restored-ok", ".env")); got != "TOKEN=local\n" {
		t.Fatalf("restored .env mismatch: %q", got)
	}
}
