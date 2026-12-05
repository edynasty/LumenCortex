package runtime

// DT04-CR-19 vault disposition + Sol Option A safety scope closure:
// the vault is a recoverable retention area. Core never unlinks vaulted data, never executes
// automated checkout/vault directory moves or restores across mutable POSIX paths, lists and counts
// every payload-bearing state, preserves all control records, and refuses purge/restore/auto-move
// pre-effect without touching user files.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/repository"
)

// seedHistoricalControlVaultItem simulates a pre-existing control-verified vault item retained from an
// earlier Core release before Sol Option A contracted automated checkout moves: it asserts that
// DeleteSession refuses pre-effect while the checkout exists, then places the checkout directory into
// the vault with an authentic OS-identity-bound control record in quarantine-meta and prunes the stale
// Git registration.
func seedHistoricalControlVaultItem(t *testing.T, engine *Engine, handle *SessionHandle, identity SessionRuntime) string {
	t.Helper()
	ctx := context.Background()
	in := inspect(t, engine, handle.ID)
	// Under Sol Option A, automated move into the vault is refused pre-effect while the checkout exists.
	if _, err := engine.DeleteSession(ctx, handle.ID, confirmed(in)); !errors.Is(err, ErrWorktreeAutoMoveUnsupported) {
		t.Fatalf("expected ErrWorktreeAutoMoveUnsupported before manual/historical vault seeding, got %v", err)
	}
	_, _, _, nowFn := engine.vaultLimits()
	now := nowFn().UTC()
	var suffix [8]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		t.Fatal(err)
	}
	id := quarantineEntryPrefix + now.Format("20060102T150405Z") + "-" + hex.EncodeToString(suffix[:])
	vaultDir := engine.quarantineVaultDir()
	if err := os.MkdirAll(vaultDir, 0o700); err != nil {
		t.Fatal(err)
	}
	itemDir := filepath.Join(vaultDir, id)
	if err := os.Rename(identity.Path, itemDir); err != nil {
		t.Fatal(err)
	}
	witness, err := repository.ComputeWorktreeTreeWitness(itemDir)
	if err != nil {
		t.Fatal(err)
	}
	meta := QuarantinedWorktree{
		ID:                id,
		State:             QuarantineStateQuarantined,
		Workspace:         engine.workspace,
		SessionID:         handle.ID,
		Owner:             in.Owner,
		Branch:            in.Branch,
		OriginalPath:      identity.Path,
		Head:              in.Head,
		Mode:              "keep_branch",
		StatusDigest:      in.StatusDigest,
		TreeWitnessDigest: witness.Digest,
		CheckoutIdentity:  witness.RootIdentity,
		QuarantinedAt:     now,
		EntryCount:        witness.EntryCount,
		SizeBytes:         witness.TotalBytes,
	}
	if _, err := engine.writeControlMetaLocked(meta); err != nil {
		t.Fatal(err)
	}
	if err := engine.repo.GitPruneWorktreesNow(ctx); err != nil {
		t.Fatal(err)
	}
	return id
}

func vaultedIgnored(t *testing.T) (*Engine, string, string, SessionRuntime) {
	t.Helper()
	engine, root, handle, identity := ignoredWorktree(t)
	id := seedHistoricalControlVaultItem(t, engine, handle, identity)
	return engine, root, id, identity
}

// unlockTreeOnCleanup restores search/write permission below root before the temporary directory is removed; a
// restore moves a locked directory away from the path the test made unreadable.
func unlockTreeOnCleanup(t *testing.T, root string) {
	t.Helper()
	t.Cleanup(func() {
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if d != nil && d.IsDir() {
				_ = os.Chmod(path, 0o755)
			}
			return nil
		})
	})
}

func vaultItem(t *testing.T, rep QuarantineVaultReport, id string) QuarantinedWorktree {
	t.Helper()
	for _, item := range rep.Items {
		if item.ID == id {
			return item
		}
	}
	t.Fatalf("item %s not listed: %+v", id, rep.Items)
	return QuarantinedWorktree{}
}

// FAR-02 / SOL-CR19-01 + Sol Option A: external processes holding a descriptor or a working directory inside a
// checkout keep writing safely; DeleteSession refuses auto-move pre-effect while the checkout exists, and for
// historical vaulted checkouts Purge is refused, maintenance deletes nothing, Restore refuses pre-effect without
// moving anything, and every late byte remains intact in the vault for manual local recovery.
func TestCR19VDExternalWritersAfterEveryDispositionAreRetained(t *testing.T) {
	engine, root, handle, identity := ignoredWorktree(t)
	fd := startHelperProcess(t, root, []string{
		"LC_CR19_HELPER=fd_writer",
		"LC_CR19_TARGET=" + filepath.Join(identity.Path, ".env"),
		"LC_CR19_PAYLOAD=LATE_FD_WRITE\n",
	})
	fd.waitLine(t, "READY")
	cwd := startHelperProcess(t, identity.Path, []string{
		"LC_CR19_HELPER=cwd_writer",
		"LC_CR19_REL=late_cwd.txt",
		"LC_CR19_PAYLOAD=LATE_CWD_WRITE\n",
	})
	cwd.waitLine(t, "READY")

	id := seedHistoricalControlVaultItem(t, engine, handle, identity)
	ctx := context.Background()
	now := time.Now().Add(400 * 24 * time.Hour)
	engine.quarantineVault.Now = func() time.Time { return now }

	item, err := engine.InspectQuarantinedWorktree(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{item.TreeWitnessDigest, item.CurrentWitness, ""} {
		if err := engine.PurgeQuarantinedWorktree(ctx, id, w); !errors.Is(err, ErrQuarantinePurgeRefused) {
			t.Fatalf("purge with witness %q: %v, want ErrQuarantinePurgeRefused", w, err)
		}
	}
	prune, err := engine.PruneQuarantinedWorktrees(ctx)
	if err != nil || len(prune.Reclaimed) != 0 {
		t.Fatalf("maintenance reclaimed a payload: %+v %v", prune, err)
	}
	// The writers act only now, after the last check any disposition could have made.
	fd.send(t, "WRITE")
	fd.waitLine(t, "WRITTEN")
	cwd.send(t, "WRITE")
	cwd.waitLine(t, "WRITTEN")
	if prune, err = engine.PruneQuarantinedWorktrees(ctx); err != nil || len(prune.Reclaimed) != 0 || len(prune.Drifted) != 1 {
		t.Fatalf("maintenance after the late writes: %+v %v", prune, err)
	}
	if _, err := engine.RestoreQuarantinedWorktree(ctx, id, ""); !errors.Is(err, ErrQuarantineRestoreUnsupported) {
		t.Fatalf("restore: %v, want ErrQuarantineRestoreUnsupported", err)
	}
	vaultItemPath := filepath.Join(engine.quarantineVaultDir(), id)
	if got := readFile(t, filepath.Join(vaultItemPath, ".env")); got != "TOKEN=local\nLATE_FD_WRITE\n" {
		t.Fatalf("vaulted .env %q", got)
	}
	if got := readFile(t, filepath.Join(vaultItemPath, "late_cwd.txt")); got != "LATE_CWD_WRITE\n" {
		t.Fatalf("vaulted late cwd file %q", got)
	}
}

// FAR-01 / FAR-04 / SOL-CR19-02: a `.purging-` item an earlier candidate's interrupted Purge or GC left (a read-only
// directory it could not unlink, or a SIGKILL) stays listed, counted and restorable after a restart, and maintenance
// never resumes its deletion. Tested for both control-backed flat layout and authentic 4ea710e1 wrapper layout.
func TestCR19VDLegacyPurgingItemIsListedCountedAndRestorable(t *testing.T) {
	t.Run("flat_purging_prefix", func(t *testing.T) {
		engine, root, id, _ := vaultedIgnored(t)
		vault := engine.quarantineVaultDir()
		// The literal on-disk prefix 4ea710e1 created: a compatibility format, not whatever the constant says today.
		legacy := ".purging-" + id
		if err := os.Rename(filepath.Join(vault, id), filepath.Join(vault, legacy)); err != nil {
			t.Fatal(err)
		}
		locked := filepath.Join(vault, legacy, "node_modules", "pkg")
		if err := os.Chmod(locked, 0o555); err != nil {
			t.Fatal(err)
		}
		unlockTreeOnCleanup(t, filepath.Dir(engine.worktreeRoot))
		engine.Close()
		reopened, err := Open(Options{Workspace: root, Budget: Budget{MaxAgents: 8}})
		if err != nil {
			t.Fatal(err)
		}
		defer reopened.Close()
		ctx := context.Background()

		prune, err := reopened.PruneQuarantinedWorktrees(ctx)
		if err != nil || len(prune.Reclaimed) != 0 {
			t.Fatalf("maintenance touched the interrupted item: %+v %v", prune, err)
		}
		rep, err := reopened.QuarantineVault(ctx)
		if err != nil {
			t.Fatal(err)
		}
		item := vaultItem(t, rep, legacy)
		if item.State != QuarantineStateInterruptedDisposal || item.Payload != QuarantinePayloadCheckout || item.CurrentEntries == 0 || item.CurrentBytes == 0 {
			t.Fatalf("interrupted item: %+v", item)
		}
		if rep.Usage.Entries != 1 || rep.Usage.Bytes != item.CurrentBytes {
			t.Fatalf("usage does not count the interrupted item: %+v", rep.Usage)
		}
		if _, err := reopened.InspectQuarantinedWorktree(ctx, legacy); err != nil {
			t.Fatal(err)
		}
		if _, err := reopened.RestoreQuarantinedWorktree(ctx, legacy, ""); !errors.Is(err, ErrQuarantineRestoreUnsupported) {
			t.Fatalf("restore: %v, want ErrQuarantineRestoreUnsupported", err)
		}
		if got := readFile(t, filepath.Join(vault, legacy, ".env")); got != "TOKEN=local\n" {
			t.Fatalf("vaulted .env %q", got)
		}
		if rep, err = reopened.QuarantineVault(ctx); err != nil || rep.Usage.Entries != 1 {
			t.Fatalf("vault after refused restore: %+v %v", rep, err)
		}
	})

	t.Run("authentic_legacy_wrapper_without_control_meta", func(t *testing.T) {
		engine, root := worktreeEngine(t)
		vault := engine.quarantineVaultDir()
		legacyID := "qv-20261203T000000Z-4ea710e100000001"
		legacyName := ".purging-" + legacyID
		legacyDir := filepath.Join(vault, legacyName)
		locked := filepath.Join(legacyDir, quarantineCheckoutName, "node_modules", "pkg")
		if err := os.MkdirAll(locked, 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(legacyDir, quarantineCheckoutName, ".env"), "TOKEN=legacy-4ea710e1\n")
		raw, _ := json.Marshal(QuarantinedWorktree{ID: legacyID, State: QuarantineStateQuarantined, Workspace: root})
		writeFile(t, filepath.Join(legacyDir, quarantineMetaName), string(raw))
		if err := os.Chmod(locked, 0o555); err != nil {
			t.Fatal(err)
		}
		unlockTreeOnCleanup(t, filepath.Dir(engine.worktreeRoot))
		engine.Close()

		reopened, err := Open(Options{Workspace: root, Budget: Budget{MaxAgents: 8}})
		if err != nil {
			t.Fatal(err)
		}
		defer reopened.Close()
		ctx := context.Background()

		prune, err := reopened.PruneQuarantinedWorktrees(ctx)
		if err != nil || len(prune.Reclaimed) != 0 {
			t.Fatalf("maintenance touched legacy wrapper item: %+v %v", prune, err)
		}
		rep, err := reopened.QuarantineVault(ctx)
		if err != nil {
			t.Fatal(err)
		}
		item := vaultItem(t, rep, legacyName)
		if item.State != QuarantineStateInterruptedDisposal || item.Payload != QuarantinePayloadItem || item.CurrentEntries == 0 || item.CurrentBytes == 0 {
			t.Fatalf("legacy wrapper item: %+v", item)
		}
		if _, err := reopened.RestoreQuarantinedWorktree(ctx, legacyName, ""); !errors.Is(err, ErrQuarantineRestoreUnsupported) {
			t.Fatalf("restore legacy: %v, want ErrQuarantineRestoreUnsupported", err)
		}
		if got := readFile(t, filepath.Join(legacyDir, quarantineCheckoutName, ".env")); got != "TOKEN=legacy-4ea710e1\n" {
			t.Fatalf("legacy .env %q", got)
		}
		if _, err := os.Stat(filepath.Join(legacyDir, quarantineMetaName)); err != nil {
			t.Fatalf("legacy meta.json was deleted instead of preserved with whole item: %v", err)
		}
		if rep, err = reopened.QuarantineVault(ctx); err != nil || rep.Usage.Entries != 1 {
			t.Fatalf("vault after refused legacy restore: %+v %v", rep, err)
		}
	})
}

// FAR-01 (R3) / Principle D4: an item whose control metadata is corrupt, missing, foreign, or whose vault directory
// identity no longer matches is listed as unrecognized and counted; it is restorable only to a recovery directory
// under the worktree root, never to a path guessed from metadata.
func TestCR19VDCorruptOrMissingMetadataRestoresToRecoveryOnly(t *testing.T) {
	for _, mode := range []string{"corrupt", "missing", "foreign_id", "swapped_dir_identity"} {
		t.Run(mode, func(t *testing.T) {
			engine, _, id, identity := vaultedIgnored(t)
			metaPath := filepath.Join(engine.quarantineMetaDir(), id+".json")
			switch mode {
			case "corrupt":
				if err := os.WriteFile(metaPath, []byte(`{"id":`), 0o600); err != nil {
					t.Fatal(err)
				}
			case "missing":
				if err := os.Remove(metaPath); err != nil {
					t.Fatal(err)
				}
			case "foreign_id":
				// The foreign metadata names the free original location; it must not be trusted.
				raw, _ := json.Marshal(QuarantinedWorktree{ID: "qv-other", OriginalPath: identity.Path})
				if err := os.WriteFile(metaPath, raw, 0o600); err != nil {
					t.Fatal(err)
				}
			case "swapped_dir_identity":
				// Replace the vaulted directory with a freshly created directory holding a different inode.
				vaultItemPath := filepath.Join(engine.quarantineVaultDir(), id)
				movedAside := filepath.Join(t.TempDir(), "orig")
				if err := os.Rename(vaultItemPath, movedAside); err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(vaultItemPath, 0o755); err != nil {
					t.Fatal(err)
				}
				writeFile(t, filepath.Join(vaultItemPath, ".env"), "TOKEN=local\n")
			}
			ctx := context.Background()
			rep, err := engine.QuarantineVault(ctx)
			if err != nil {
				t.Fatal(err)
			}
			item := vaultItem(t, rep, id)
			wantTarget := filepath.Join(engine.worktreeRoot, quarantineRecoveredPrefix+id)
			if item.State != QuarantineStateUnrecognized || item.Payload != QuarantinePayloadItem || item.RestoreTarget != wantTarget || rep.Usage.Entries != 1 {
				t.Fatalf("unrecognized item: %+v usage %+v", item, rep.Usage)
			}
			if prune, err := engine.PruneQuarantinedWorktrees(ctx); err != nil || len(prune.Reclaimed) != 0 {
				t.Fatalf("maintenance: %+v %v", prune, err)
			}
			if _, err := engine.RestoreQuarantinedWorktree(ctx, id, ""); !errors.Is(err, ErrQuarantineRestoreUnsupported) {
				t.Fatalf("restore: %v, want ErrQuarantineRestoreUnsupported", err)
			}
			if got := readFile(t, filepath.Join(engine.quarantineVaultDir(), id, ".env")); got != "TOKEN=local\n" {
				t.Fatalf("vaulted .env %q", got)
			}
			if _, err := os.Lstat(identity.Path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("an unrecognized item was restored to its claimed original path: %v", err)
			}
		})
	}
}

// SOL-CR19-02 + Sol Option A: vault data Core cannot measure (an unreadable directory) is reported as unaccountable;
// automated checkout moves and automated vault restores are both refused pre-effect with zero disk moves.
func TestCR19VDUnaccountableVaultRefusesAdmissionUntilRestored(t *testing.T) {
	engine, _, id, _ := vaultedIgnored(t)
	locked := filepath.Join(engine.quarantineVaultDir(), id, "node_modules", "locked")
	if err := os.MkdirAll(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(locked, "blob"), make([]byte, 1<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	unlockTreeOnCleanup(t, filepath.Dir(engine.worktreeRoot))
	ctx := context.Background()
	h, identity := attachedSession(t, engine, "next delete")
	_, err := engine.DeleteSession(ctx, h.ID, WorktreeCleanup{})
	refusal(t, err, ErrWorktreeAutoMoveUnsupported)
	if _, statErr := os.Stat(identity.Path); statErr != nil {
		t.Fatalf("refused cleanup moved the checkout: %v", statErr)
	}
	rep, err := engine.QuarantineVault(ctx)
	if err != nil || !rep.Usage.Unaccountable || vaultItem(t, rep, id).Unaccountable == "" {
		t.Fatalf("report: %+v %v", rep, err)
	}
	if _, err := engine.RestoreQuarantinedWorktree(ctx, id, ""); !errors.Is(err, ErrQuarantineRestoreUnsupported) {
		t.Fatalf("restore: %v, want ErrQuarantineRestoreUnsupported", err)
	}
	if _, statErr := os.Stat(identity.Path); statErr != nil {
		t.Fatalf("checkout moved after refused restore: %v", statErr)
	}
}

// FAR-03 / CR19-F03 + Sol Option A: bytes an external process adds to a vaulted checkout are accurately measured on
// disk against configured MaxBytes, and DeleteSession refuses pre-effect without moving the checkout.
func TestCR19VDExternalGrowthCountsAgainstAdmission(t *testing.T) {
	engine, _, id, _ := vaultedIgnored(t)
	engine.quarantineVault.MaxBytes = 2 << 20
	grown := filepath.Join(engine.quarantineVaultDir(), id, "node_modules", "grown.bin")
	if err := os.WriteFile(grown, make([]byte, 3<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	rep, err := engine.QuarantineVault(ctx)
	if err != nil || rep.Usage.Bytes < 3<<20 || rep.Usage.Bytes <= rep.Usage.MaxBytes {
		t.Fatalf("usage does not include external growth: %+v %v", rep.Usage, err)
	}
	h, identity := attachedSession(t, engine, "after growth")
	_, err = engine.DeleteSession(ctx, h.ID, WorktreeCleanup{})
	refusal(t, err, ErrWorktreeAutoMoveUnsupported)
	if _, statErr := os.Stat(identity.Path); statErr != nil {
		t.Fatalf("refused cleanup moved the checkout: %v", statErr)
	}
}

// The global file's worktreeQuarantine limits apply and a workspace file cannot raise them.
func TestCR19VDConfiguredLimitsApply(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
	dir := filepath.Join(home, "xdg", "lumencortex")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lumencortex.json"), []byte(`{"worktreeQuarantine":{"maxEntries":1}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	engine, root := worktreeEngine(t)
	if err := os.WriteFile(filepath.Join(root, "lumencortex.json"), []byte(`{"worktreeQuarantine":{"maxEntries":50}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	h1, id1 := attachedSession(t, engine, "one")
	_, err := engine.DeleteSession(ctx, h1.ID, WorktreeCleanup{})
	refusal(t, err, ErrWorktreeAutoMoveUnsupported)
	if _, statErr := os.Stat(id1.Path); statErr != nil {
		t.Fatalf("refused cleanup moved checkout: %v", statErr)
	}
	rep, err := engine.QuarantineVault(ctx)
	if err != nil || rep.Usage.MaxEntries != 1 {
		t.Fatalf("configured limit not reported: %+v %v", rep.Usage, err)
	}
}

// SOL-CR19-02 + Sol Option A (interrupted admission): a historical `.staging-` item left in the vault with a
// recreated path at its old quarantine source is listed as interrupted_admission; RemoveSessionWorktree refuses
// pre-effect without moving either directory, and Restore refuses pre-effect leaving both intact for manual handling.
func TestCR19VDInterruptedAdmissionNeverReplacesRecreatedQuarantineSource(t *testing.T) {
	engine, _, handle, identity := ignoredWorktree(t)
	ctx := context.Background()
	in := inspect(t, engine, handle.ID)
	qPath := filepath.Join(engine.worktreeRoot, ".lc-quarantine-"+filepath.Base(identity.Path)+"-deadbeef01234567")
	entryID := "qv-20261204T120000Z-57a9ed0000000009"
	stagingName := quarantineStagingPrefix + entryID
	stagingPath := filepath.Join(engine.quarantineVaultDir(), stagingName)
	if err := os.MkdirAll(engine.quarantineVaultDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(identity.Path, stagingPath); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.writeControlMetaLocked(QuarantinedWorktree{
		ID:               entryID,
		State:            QuarantineStateQuarantined,
		Workspace:        engine.workspace,
		SessionID:        handle.ID,
		Owner:            in.Owner,
		Branch:           in.Branch,
		OriginalPath:     identity.Path,
		QuarantineSource: qPath,
		CheckoutIdentity: repository.CheckoutRootIdentity(stagingPath),
		QuarantinedAt:    time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}

	rep, err := engine.QuarantineVault(ctx)
	if err != nil || len(rep.Items) != 1 || rep.Items[0].State != QuarantineStateInterruptedAdmission {
		t.Fatalf("interrupted admission not listed: %+v %v", rep.Items, err)
	}
	staged := rep.Items[0]
	if err := os.MkdirAll(staged.QuarantineSource, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staged.QuarantineSource, "other.txt"), []byte("OTHER\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = engine.RemoveSessionWorktree(ctx, handle.ID, WorktreeCleanup{KeepBranch: true})
	refusal(t, err, ErrWorktreeAutoMoveUnsupported)
	if c := ClassifyCleanupError(err); !c.ProvablyPreEffect || c.SideEffectStarted {
		t.Fatalf("pre-effect refusal for pending recovery must classify ProvablyPreEffect=true: %+v", c)
	}
	if got := readFile(t, filepath.Join(staged.QuarantineSource, "other.txt")); got != "OTHER\n" {
		t.Fatalf("recreated quarantine source altered: %q", got)
	}
	if _, err := engine.RestoreQuarantinedWorktree(ctx, staged.ID, ""); !errors.Is(err, ErrQuarantineRestoreUnsupported) {
		t.Fatalf("restore: %v, want ErrQuarantineRestoreUnsupported", err)
	}
	if got := readFile(t, filepath.Join(stagingPath, ".env")); got != "TOKEN=local\n" {
		t.Fatalf("staged .env altered: %q", got)
	}
}

// Restore race primitive: the no-replace rename refuses a destination created after any check (an empty directory
// that rename(2) would silently replace), and nothing moves.
func TestCR19VDNoReplaceRenameRefusesDestinationCreatedAfterCheck(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	dst := filepath.Join(dir, "dst")
	if err := os.MkdirAll(filepath.Join(src, "payload"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	err := renameNoReplace(src, dst)
	if errors.Is(err, errNoReplaceUnsupported) {
		t.Skip("no atomic no-replace rename on this filesystem")
	}
	if !isRenameConflict(err) {
		t.Fatalf("no-replace rename onto an existing empty directory: %v", err)
	}
	if _, err := os.Stat(filepath.Join(src, "payload")); err != nil {
		t.Fatalf("source moved: %v", err)
	}
	if entries, _ := os.ReadDir(dst); len(entries) != 0 {
		t.Fatalf("destination replaced: %v", entries)
	}
}

// Under Sol Option A, concurrent restore attempts all refuse pre-effect with ErrQuarantineRestoreUnsupported,
// touching neither occupied destinations nor the vaulted checkout.
func TestCR19VDConcurrentRestoresMoveExactlyOnce(t *testing.T) {
	engine, _, id, identity := vaultedIgnored(t)
	ctx := context.Background()
	occupied := filepath.Join(filepath.Dir(identity.Path), "occupied")
	if err := os.Mkdir(occupied, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.RestoreQuarantinedWorktree(ctx, id, occupied); !errors.Is(err, ErrQuarantineRestoreUnsupported) {
		t.Fatalf("restore onto an existing directory: %v, want ErrQuarantineRestoreUnsupported", err)
	}
	const n = 8
	var wg sync.WaitGroup
	results := make([]error, n)
	paths := make([]string, n)
	for i := range n {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			paths[i], results[i] = engine.RestoreQuarantinedWorktree(ctx, id, filepath.Join(filepath.Dir(identity.Path), "race-"+string(rune('a'+i))))
		}(i)
	}
	wg.Wait()
	for i, err := range results {
		if !errors.Is(err, ErrQuarantineRestoreUnsupported) {
			t.Fatalf("restore %d: %v, want ErrQuarantineRestoreUnsupported", i, err)
		}
		if pathExists(paths[i]) {
			t.Fatalf("restore %d created destination %q", i, paths[i])
		}
	}
	if got := readFile(t, filepath.Join(engine.quarantineVaultDir(), id, ".env")); got != "TOKEN=local\n" {
		t.Fatalf("vault item altered: %q", got)
	}
}

// Principle D4: maintenance NEVER deletes any file or directory inside the user-data quarantine vault (even if it
// has a qv- prefix and only contains meta.json), and it never ends a control record whose vault item is not visible
// right now (DT04-CR-19 AC04, Planner-approved contract correction: the previous assertion that maintenance sweeps
// such a record encoded OPUS-AC-02; an item moved aside and back would lose its restore authority).
func TestCR19VDMaintenanceNeverDeletesVaultDataOrUnprovenControlMeta(t *testing.T) {
	engine, _ := worktreeEngine(t)
	vault := engine.quarantineVaultDir()
	mk := func(name string, files map[string]string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(vault, name), 0o700); err != nil {
			t.Fatal(err)
		}
		for f, body := range files {
			if err := os.WriteFile(filepath.Join(vault, name, f), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	meta := func(id string) string { raw, _ := json.Marshal(QuarantinedWorktree{ID: id}); return string(raw) }
	mk("qv-20261204T000000Z-0000000000000001", map[string]string{quarantineMetaName: meta("qv-20261204T000000Z-0000000000000001")})
	mk("qv-20261204T000000Z-0000000000000002", map[string]string{quarantineMetaName: meta("qv-20261204T000000Z-0000000000000002"), "user.txt": "KEEP\n"})
	mk("someone-elses-dir", map[string]string{"data.txt": "KEEP\n"})

	// A control-state record whose vault item is not visible now (moved aside, unmounted, or restored outside Core).
	orphanID := "qv-20261204T000000Z-0000000000009999"
	if err := os.MkdirAll(engine.quarantineMetaDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	orphanMetaPath := filepath.Join(engine.quarantineMetaDir(), orphanID+".json")
	writeFile(t, orphanMetaPath, meta(orphanID))

	ctx := context.Background()
	prune, err := engine.PruneQuarantinedWorktrees(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(prune.Reclaimed) != 0 || len(prune.Kept) != 3 {
		t.Fatalf("maintenance must never delete vault entries: %+v", prune)
	}
	if got := readFile(t, orphanMetaPath); got != meta(orphanID) {
		t.Fatalf("maintenance ended a control record whose obligation was never proven fulfilled: %q", got)
	}
	rep, err := engine.QuarantineVault(ctx)
	if err != nil || rep.Usage.Entries != 3 {
		t.Fatalf("report: %+v %v", rep, err)
	}
	if vaultItem(t, rep, "someone-elses-dir").State != QuarantineStateUnrecognized {
		t.Fatalf("foreign directory not reported as unrecognized: %+v", rep.Items)
	}
	for _, f := range []string{
		"qv-20261204T000000Z-0000000000000001/meta.json",
		"qv-20261204T000000Z-0000000000000002/user.txt",
		"someone-elses-dir/data.txt",
	} {
		if _, err := os.Stat(filepath.Join(vault, f)); err != nil {
			t.Fatalf("%s lost: %v", f, err)
		}
	}
}

// SOL-CR19-04 + Sol Option A: a historical interrupted sibling quarantine is NEVER auto-moved by DeleteSession;
// Core refuses pre-effect with ErrWorktreeAutoMoveUnsupported (ProvablyPreEffect=true, zero disk moves) and leaves
// both the sibling quarantine and absent bound path untouched.
func TestCR19VDRecoveryMoveThenRefusalIsNotPreEffect(t *testing.T) {
	engine, _, handle, identity := ignoredWorktree(t)
	q := filepath.Join(engine.worktreeRoot, quarantinePrefix+filepath.Base(identity.Path)+"-deadbeef01234567")
	if err := engine.repo.GitMoveWorktree(context.Background(), identity.Path, q); err != nil {
		t.Fatal(err)
	}
	_, err := engine.DeleteSession(context.Background(), handle.ID, WorktreeCleanup{})
	refusal(t, err, ErrWorktreeAutoMoveUnsupported)
	if got := readFile(t, filepath.Join(q, ".env")); got != "TOKEN=local\n" {
		t.Fatalf("sibling quarantine altered: %q", got)
	}
	if pathExists(identity.Path) {
		t.Fatalf("bound path should not have been recreated by auto-recovery")
	}
	if c := ClassifyCleanupError(err); !c.ProvablyPreEffect || c.SideEffectStarted {
		t.Fatalf("pre-effect refusal for pending sibling quarantine classified %+v", c)
	}
}

// Host path isolation: the workspace-scoped vault calls see and restore only control-verified items this workspace
// admitted; neither another workspace's control metadata nor an untrusted in-vault meta.json grants Host access.
func TestCR19VDWorkspaceScopedCallsHideOtherWorkspacesItems(t *testing.T) {
	engine, _, id, _ := vaultedIgnored(t)
	ctx := context.Background()
	if rep, err := engine.WorkspaceQuarantineVault(ctx); err != nil || len(rep.Items) != 1 {
		t.Fatalf("own item not listed: %+v %v", rep, err)
	}
	meta, found, err := engine.readControlMetaLocked(id)
	if err != nil || !found {
		t.Fatalf("readControlMetaLocked: found=%v err=%v", found, err)
	}
	meta.Workspace = "/some/other/workspace"
	raw, _ := json.MarshalIndent(meta, "", "  ")
	writeFile(t, filepath.Join(engine.quarantineMetaDir(), id+".json"), string(raw))

	// Also drop a spoofed legacy in-vault item claiming this workspace: Host API must NOT trust untrusted vault JSON.
	spoofID := "qv-20261204T000000Z-5900f00000000001"
	spoofDir := filepath.Join(engine.quarantineVaultDir(), spoofID)
	if err := os.MkdirAll(filepath.Join(spoofDir, quarantineCheckoutName), 0o755); err != nil {
		t.Fatal(err)
	}
	spoofRaw, _ := json.Marshal(QuarantinedWorktree{ID: spoofID, State: QuarantineStateQuarantined, Workspace: engine.workspace})
	writeFile(t, filepath.Join(spoofDir, quarantineMetaName), string(spoofRaw))

	rep, err := engine.WorkspaceQuarantineVault(ctx)
	if err != nil || len(rep.Items) != 0 || rep.Usage.Entries != 2 {
		t.Fatalf("foreign/spoofed item visible or not counted: %+v %v", rep, err)
	}
	for _, hidden := range []string{id, spoofID} {
		if _, err := engine.InspectWorkspaceQuarantinedWorktree(ctx, hidden); !errors.Is(err, ErrQuarantineItemNotFound) {
			t.Fatalf("inspect foreign/spoofed item %s: %v", hidden, err)
		}
		if _, _, err := engine.RestoreWorkspaceQuarantinedWorktree(ctx, hidden); !errors.Is(err, ErrQuarantineItemNotFound) {
			t.Fatalf("restore foreign/spoofed item %s: %v", hidden, err)
		}
	}
	if _, err := os.Stat(filepath.Join(engine.quarantineVaultDir(), id, ".env")); err != nil {
		t.Fatalf("foreign item moved: %v", err)
	}
}

// Principle D4 + Sol Option A: Core never deletes any file or directory inside the user-data vault or its control
// records; Restore refuses pre-effect and leaves user meta.json, meta.json.tmp, checkout payload, and control record intact.
func TestCR19VDRestoreMovesFlatCheckoutOutWithZeroVaultResidue(t *testing.T) {
	engine, _, id, identity := vaultedIgnored(t)
	vaultItemPath := filepath.Join(engine.quarantineVaultDir(), id)
	// Even if the checkout contains user files named meta.json or meta.json.tmp, Core never touches or deletes them.
	writeFile(t, filepath.Join(vaultItemPath, quarantineMetaName), "USER_META_JSON\n")
	writeFile(t, filepath.Join(vaultItemPath, quarantineMetaTmpName), "USER_META_TMP\n")

	ctx := context.Background()
	if _, err := engine.RestoreQuarantinedWorktree(ctx, id, ""); !errors.Is(err, ErrQuarantineRestoreUnsupported) {
		t.Fatalf("restore: %v, want ErrQuarantineRestoreUnsupported", err)
	}
	if got := readFile(t, filepath.Join(vaultItemPath, quarantineMetaName)); got != "USER_META_JSON\n" {
		t.Fatalf("user meta.json altered: %q", got)
	}
	if got := readFile(t, filepath.Join(vaultItemPath, quarantineMetaTmpName)); got != "USER_META_TMP\n" {
		t.Fatalf("user meta.json.tmp altered: %q", got)
	}
	if pathExists(identity.Path) {
		t.Fatalf("destination %s unexpectedly created", identity.Path)
	}
	if _, err := os.Lstat(filepath.Join(engine.quarantineMetaDir(), id+".json")); err != nil {
		t.Fatalf("control-state metadata lost after refused restore: %v", err)
	}
	if rep, err := engine.QuarantineVault(ctx); err != nil || rep.Usage.Entries != 1 {
		t.Fatalf("vault item count altered after refused restore: %+v %v", rep, err)
	}
}

// A restore never replaces anything at its destination, including a regular file the user put at the recovery path of
// a non-directory item; under Sol Option A restore refuses pre-effect without moving anything.
func TestCR19VDRestoreNeverReplacesAnExistingFile(t *testing.T) {
	engine, _ := worktreeEngine(t)
	vault := engine.quarantineVaultDir()
	if err := os.MkdirAll(vault, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(vault, "stray.bin"), "VAULTED\n")
	ctx := context.Background()
	item, err := engine.InspectQuarantinedWorktree(ctx, "stray.bin")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, item.RestoreTarget, "USER FILE\n")
	if _, err := engine.RestoreQuarantinedWorktree(ctx, "stray.bin", ""); !errors.Is(err, ErrQuarantineRestoreUnsupported) {
		t.Fatalf("restore onto an existing file: %v, want ErrQuarantineRestoreUnsupported", err)
	}
	if got := readFile(t, item.RestoreTarget); got != "USER FILE\n" {
		t.Fatalf("destination replaced: %q", got)
	}
	if got := readFile(t, filepath.Join(vault, "stray.bin")); got != "VAULTED\n" {
		t.Fatalf("vaulted item changed: %q", got)
	}
}

// A legacy wrapper item (<vault>/<id>/{checkout/, meta.json, late.txt}) without trusted control-state metadata reports
// recovery-only target (never trusting claimed OriginalPath) and refuses automated restore pre-effect without moving.
func TestCR19VDItemWithExtraContentRestoresToRecoveryOnly(t *testing.T) {
	engine, _ := worktreeEngine(t)
	legacyID := "qv-20261203T120000Z-1e9ac70000000001"
	claimedOriginal := filepath.Join(engine.worktreeRoot, "claimed-session")
	legacyDir := filepath.Join(engine.quarantineVaultDir(), legacyID)
	if err := os.MkdirAll(filepath.Join(legacyDir, quarantineCheckoutName), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(legacyDir, quarantineCheckoutName, ".env"), "TOKEN=local\n")
	writeFile(t, filepath.Join(legacyDir, "late.txt"), "LATE\n")
	raw, _ := json.Marshal(QuarantinedWorktree{
		ID:           legacyID,
		State:        QuarantineStateQuarantined,
		Workspace:    engine.workspace,
		OriginalPath: claimedOriginal,
	})
	writeFile(t, filepath.Join(legacyDir, quarantineMetaName), string(raw))

	ctx := context.Background()
	item, err := engine.InspectQuarantinedWorktree(ctx, legacyID)
	if err != nil {
		t.Fatal(err)
	}
	recovery := filepath.Join(engine.worktreeRoot, quarantineRecoveredPrefix+legacyID)
	if item.Payload != QuarantinePayloadItem || item.OriginalPath == "" || item.RestoreTarget != recovery {
		t.Fatalf("item: payload=%s original=%q target=%q, want whole item to %q", item.Payload, item.OriginalPath, item.RestoreTarget, recovery)
	}
	if _, err := engine.RestoreQuarantinedWorktree(ctx, legacyID, ""); !errors.Is(err, ErrQuarantineRestoreUnsupported) {
		t.Fatalf("restore: %v, want ErrQuarantineRestoreUnsupported", err)
	}
	if _, err := os.Lstat(claimedOriginal); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("claimed original bound path was used: %v", err)
	}
	if got := readFile(t, filepath.Join(legacyDir, quarantineCheckoutName, ".env")); got != "TOKEN=local\n" {
		t.Fatalf("vaulted .env %q", got)
	}
	if got := readFile(t, filepath.Join(legacyDir, "late.txt")); got != "LATE\n" {
		t.Fatalf("vaulted late.txt %q", got)
	}
}
