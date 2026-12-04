package runtime

// DT04-CR-19 vault disposition round: the vault is a recoverable retention area. Core never unlinks vaulted data,
// every payload-bearing state is listed, counted and restorable, and a restore never replaces a destination.

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func vaultedIgnored(t *testing.T) (*Engine, string, string, SessionRuntime) {
	t.Helper()
	engine, root, handle, identity := ignoredWorktree(t)
	in := inspect(t, engine, handle.ID)
	res, err := engine.DeleteSession(context.Background(), handle.ID, confirmed(in))
	if err != nil || !res.Worktree.Quarantined || res.Worktree.QuarantineID == "" {
		t.Fatalf("vault: %+v %v", res, err)
	}
	return engine, root, res.Worktree.QuarantineID, identity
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

// FAR-02 / SOL-CR19-01: external processes holding a descriptor or a working directory inside a vaulted checkout keep
// writing after every disposition Core offers runs. Purge is refused, maintenance deletes nothing, and every late
// byte is still there for the restore.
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

	in := inspect(t, engine, handle.ID)
	res, err := engine.DeleteSession(context.Background(), handle.ID, confirmed(in))
	if err != nil || !res.Worktree.Quarantined {
		t.Fatalf("vault: %+v %v", res, err)
	}
	id := res.Worktree.QuarantineID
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
	restored, err := engine.RestoreQuarantinedWorktree(ctx, id, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(restored, ".env")); got != "TOKEN=local\nLATE_FD_WRITE\n" {
		t.Fatalf("restored .env %q", got)
	}
	if got := readFile(t, filepath.Join(restored, "late_cwd.txt")); got != "LATE_CWD_WRITE\n" {
		t.Fatalf("restored late cwd file %q", got)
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
		restored, err := reopened.RestoreQuarantinedWorktree(ctx, legacy, "")
		if err != nil {
			t.Fatal(err)
		}
		if got := readFile(t, filepath.Join(restored, ".env")); got != "TOKEN=local\n" {
			t.Fatalf("restored .env %q", got)
		}
		if rep, err = reopened.QuarantineVault(ctx); err != nil || rep.Usage.Entries != 0 {
			t.Fatalf("vault after restore: %+v %v", rep, err)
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
		restored, err := reopened.RestoreQuarantinedWorktree(ctx, legacyName, "")
		if err != nil {
			t.Fatal(err)
		}
		if got := readFile(t, filepath.Join(restored, quarantineCheckoutName, ".env")); got != "TOKEN=legacy-4ea710e1\n" {
			t.Fatalf("restored legacy .env %q", got)
		}
		if _, err := os.Stat(filepath.Join(restored, quarantineMetaName)); err != nil {
			t.Fatalf("legacy meta.json was deleted instead of preserved with whole item: %v", err)
		}
		if rep, err = reopened.QuarantineVault(ctx); err != nil || rep.Usage.Entries != 0 {
			t.Fatalf("vault after legacy restore: %+v %v", rep, err)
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
			restored, err := engine.RestoreQuarantinedWorktree(ctx, id, "")
			if err != nil || restored != wantTarget {
				t.Fatalf("restore: %q %v", restored, err)
			}
			if got := readFile(t, filepath.Join(restored, ".env")); got != "TOKEN=local\n" {
				t.Fatalf("restored .env %q", got)
			}
			if _, err := os.Lstat(identity.Path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("an unrecognized item was restored to its claimed original path: %v", err)
			}
		})
	}
}

// SOL-CR19-02: vault data Core cannot measure (an unreadable directory) refuses every new admission; the user's
// restore of that item makes admission possible again.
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
	refusal(t, err, ErrQuarantineVaultUnaccountable)
	if !errors.Is(err, ErrQuarantineVaultFull) {
		t.Fatalf("unaccountable is not a capacity refusal: %v", err)
	}
	if _, statErr := os.Stat(identity.Path); statErr != nil {
		t.Fatalf("refused cleanup moved the checkout: %v", statErr)
	}
	rep, err := engine.QuarantineVault(ctx)
	if err != nil || !rep.Usage.Unaccountable || vaultItem(t, rep, id).Unaccountable == "" {
		t.Fatalf("report: %+v %v", rep, err)
	}
	if _, err := engine.RestoreQuarantinedWorktree(ctx, id, ""); err != nil {
		t.Fatal(err)
	}
	if res, err := engine.DeleteSession(ctx, h.ID, WorktreeCleanup{}); err != nil || !res.Worktree.Quarantined {
		t.Fatalf("delete after the restore: %+v %v", res, err)
	}
}

// FAR-03 / CR19-F03: bytes an external process adds to a vaulted checkout after admission count against the next
// admission; the configured MaxBytes bounds what Core admits, measured on disk.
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
	refusal(t, err, ErrQuarantineVaultFull)
	if _, statErr := os.Stat(identity.Path); statErr != nil {
		t.Fatalf("refused cleanup moved the checkout: %v", statErr)
	}
}

// The global file's worktreeQuarantine limits apply at admission; a workspace file cannot raise them.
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
	h1, _ := attachedSession(t, engine, "one")
	if res, err := engine.DeleteSession(ctx, h1.ID, WorktreeCleanup{}); err != nil || !res.Worktree.Quarantined {
		t.Fatalf("first: %+v %v", res, err)
	}
	h2, _ := attachedSession(t, engine, "two")
	_, err := engine.DeleteSession(ctx, h2.ID, WorktreeCleanup{})
	refusal(t, err, ErrQuarantineVaultFull)
	rep, err := engine.QuarantineVault(ctx)
	if err != nil || rep.Usage.MaxEntries != 1 {
		t.Fatalf("configured limit not reported: %+v %v", rep.Usage, err)
	}
}

// SOL-CR19-02 (interrupted admission): a SIGKILL after the checkout moved into staging, then a path recreated at the
// checkout's quarantine name. Recovery never replaces that path: it fails closed as an effect, the staged checkout
// stays listed and restorable, and the recreated data is untouched.
func TestCR19VDInterruptedAdmissionNeverReplacesRecreatedQuarantineSource(t *testing.T) {
	engine, root, handle, identity := ignoredWorktree(t)
	in := inspect(t, engine, handle.ID)
	engine.Close()
	proc := startHelperProcess(t, root, []string{
		"LC_CR19_HELPER=sigkill_cleanup", "LC_CR19_ROOT=" + root, "LC_CR19_SESSION=" + handle.ID,
		"LC_CR19_HEAD=" + in.Head, "LC_CR19_DIGEST=" + in.StatusDigest, "LC_CR19_STAGE=after_vault_move",
	})
	proc.waitLine(t, "AT_BARRIER")
	if err := proc.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = proc.cmd.Wait()

	reopened, err := Open(Options{Workspace: root, Budget: Budget{MaxAgents: 8}})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	ctx := context.Background()
	rep, err := reopened.QuarantineVault(ctx)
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
	_, err = reopened.RemoveSessionWorktree(ctx, handle.ID, WorktreeCleanup{KeepBranch: true})
	if !errors.Is(err, ErrWorktreeOwnership) {
		t.Fatalf("recovery over a recreated quarantine source: %v, want ErrWorktreeOwnership", err)
	}
	if c := ClassifyCleanupError(err); c.ProvablyPreEffect {
		t.Fatalf("a failed recovery is classified pre-effect: %+v", c)
	}
	if got := readFile(t, filepath.Join(staged.QuarantineSource, "other.txt")); got != "OTHER\n" {
		t.Fatalf("recreated quarantine source altered: %q", got)
	}
	restored, err := reopened.RestoreQuarantinedWorktree(ctx, staged.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(restored, ".env")); got != "TOKEN=local\n" {
		t.Fatalf("restored .env %q", got)
	}
	_ = identity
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

// A restore whose explicit destination appears concurrently is refused without moving anything; concurrent restores
// of one item (the vault lock is an OS file lock, held across processes) move it exactly once.
func TestCR19VDConcurrentRestoresMoveExactlyOnce(t *testing.T) {
	engine, _, id, identity := vaultedIgnored(t)
	ctx := context.Background()
	occupied := filepath.Join(filepath.Dir(identity.Path), "occupied")
	if err := os.Mkdir(occupied, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.RestoreQuarantinedWorktree(ctx, id, occupied); !errors.Is(err, ErrQuarantineRestoreConflict) {
		t.Fatalf("restore onto an existing directory: %v", err)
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
	ok := 0
	for i, err := range results {
		switch {
		case err == nil:
			ok++
			if got := readFile(t, filepath.Join(paths[i], ".env")); got != "TOKEN=local\n" {
				t.Fatalf("restored .env %q", got)
			}
		case errors.Is(err, ErrQuarantineItemNotFound), errors.Is(err, ErrWorktreeBusy):
		default:
			t.Fatalf("restore %d: %v", i, err)
		}
	}
	if ok != 1 {
		t.Fatalf("%d restores succeeded, want exactly 1", ok)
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

// SOL-CR19-04: a request whose recovery moved an interrupted cleanup's checkout back to its bound path made a
// filesystem effect; its later refusal is not provably pre-effect.
func TestCR19VDRecoveryMoveThenRefusalIsNotPreEffect(t *testing.T) {
	engine, _, handle, identity := ignoredWorktree(t)
	q, err := quarantinePath(identity.Path)
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.repo.GitMoveWorktree(context.Background(), identity.Path, q); err != nil {
		t.Fatal(err)
	}
	_, err = engine.DeleteSession(context.Background(), handle.ID, WorktreeCleanup{})
	refusal(t, err, ErrWorktreeIgnored)
	if got := readFile(t, filepath.Join(identity.Path, ".env")); got != "TOKEN=local\n" {
		t.Fatalf("checkout not recovered: %q", got)
	}
	if c := ClassifyCleanupError(err); c.ProvablyPreEffect || !c.SideEffectStarted {
		t.Fatalf("recovery move then refusal classified %+v", c)
	}

	// Without a recovery the same refusal stays provably pre-effect.
	_, err = engine.DeleteSession(context.Background(), handle.ID, WorktreeCleanup{})
	refusal(t, err, ErrWorktreeIgnored)
	if c := ClassifyCleanupError(err); !c.ProvablyPreEffect {
		t.Fatalf("plain refusal classified %+v", c)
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

// Principle D4: Core never deletes any file or directory inside the user-data vault; restoring a control-verified
// checkout moves the entire directory out atomically with zero residue and frees 100% of its vault quota.
func TestCR19VDRestoreMovesFlatCheckoutOutWithZeroVaultResidue(t *testing.T) {
	engine, _, id, identity := vaultedIgnored(t)
	vaultItemPath := filepath.Join(engine.quarantineVaultDir(), id)
	// Even if the checkout contains user files named meta.json or meta.json.tmp, Core never touches or deletes them.
	writeFile(t, filepath.Join(vaultItemPath, quarantineMetaName), "USER_META_JSON\n")
	writeFile(t, filepath.Join(vaultItemPath, quarantineMetaTmpName), "USER_META_TMP\n")

	ctx := context.Background()
	restored, err := engine.RestoreQuarantinedWorktree(ctx, id, "")
	if err != nil || restored != identity.Path {
		t.Fatalf("restore: %q %v", restored, err)
	}
	if got := readFile(t, filepath.Join(restored, quarantineMetaName)); got != "USER_META_JSON\n" {
		t.Fatalf("user meta.json altered: %q", got)
	}
	if got := readFile(t, filepath.Join(restored, quarantineMetaTmpName)); got != "USER_META_TMP\n" {
		t.Fatalf("user meta.json.tmp altered: %q", got)
	}
	if _, err := os.Lstat(vaultItemPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("vault item still present after restore: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(engine.quarantineMetaDir(), id+".json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("control-state metadata still present after restore: %v", err)
	}
	if rep, err := engine.QuarantineVault(ctx); err != nil || rep.Usage.Entries != 0 {
		t.Fatalf("vault quota not freed after restore: %+v %v", rep, err)
	}
}

// A restore never replaces anything at its destination, including a regular file the user put at the recovery path of
// a non-directory item (Go's os.Rename refuses only directories itself; rename(2) replaces a file).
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
	if _, err := engine.RestoreQuarantinedWorktree(ctx, "stray.bin", ""); !errors.Is(err, ErrQuarantineRestoreConflict) {
		t.Fatalf("restore onto an existing file: %v", err)
	}
	if got := readFile(t, item.RestoreTarget); got != "USER FILE\n" {
		t.Fatalf("destination replaced: %q", got)
	}
	if got := readFile(t, filepath.Join(vault, "stray.bin")); got != "VAULTED\n" {
		t.Fatalf("vaulted item changed: %q", got)
	}
}

// A legacy wrapper item (<vault>/<id>/{checkout/, meta.json, late.txt}) without trusted control-state metadata is
// always restored as a whole item to the recovery path only — never to an OriginalPath claimed by untrusted in-vault
// metadata — preserving every byte including late.txt and meta.json without unlinking anything in the vault.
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
	restored, err := engine.RestoreQuarantinedWorktree(ctx, legacyID, "")
	if err != nil || restored != recovery {
		t.Fatalf("restore: %q %v", restored, err)
	}
	if _, err := os.Lstat(claimedOriginal); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("claimed original bound path was used: %v", err)
	}
	if got := readFile(t, filepath.Join(restored, quarantineCheckoutName, ".env")); got != "TOKEN=local\n" {
		t.Fatalf("restored .env %q", got)
	}
	if got := readFile(t, filepath.Join(restored, "late.txt")); got != "LATE\n" {
		t.Fatalf("restored late.txt %q", got)
	}
}
