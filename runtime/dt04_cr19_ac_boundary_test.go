//go:build unix

package runtime

// DT04-CR-19 authority boundary (AC01-AC04, SOL-AC-OBS-01/02). Every test drives the production call chain
// (DeleteSession, the Host and CLI restore entry points, Prune, List/Inspect) on real temporary Git repositories. A
// race with a non-cooperating external process is placed deterministically through renameAtNoReplaceFn, the seam
// that sits exactly at the rename syscall: the hook performs the external change and then calls the real kernel
// primitive.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const acProbeDirName = ".lc-noreplace-probe" // the Core-private capability probe directory in the worktree root

func acVaultAnother(t *testing.T, engine *Engine, goal, env string) string {
	t.Helper()
	handle, identity := attachedSession(t, engine, goal)
	writeFile(t, filepath.Join(identity.Path, ".env"), env)
	in := inspect(t, engine, handle.ID)
	res, err := engine.DeleteSession(context.Background(), handle.ID, confirmed(in))
	if err != nil || !res.Worktree.Quarantined || res.Worktree.QuarantineID == "" {
		t.Fatalf("vault %s: %+v %v", goal, res, err)
	}
	return res.Worktree.QuarantineID
}

func acVaultIDs(t *testing.T, engine *Engine) []string {
	t.Helper()
	rep, err := engine.QuarantineVault(context.Background())
	if err != nil {
		t.Fatalf("QuarantineVault: %v", err)
	}
	ids := make([]string, 0, len(rep.Items))
	for _, item := range rep.Items {
		ids = append(ids, item.ID)
	}
	sort.Strings(ids)
	return ids
}

// acControlRecords returns every file name in Core's control-state directory with its content.
func acControlRecords(t *testing.T, engine *Engine) map[string]string {
	t.Helper()
	out := map[string]string{}
	ents, err := os.ReadDir(engine.quarantineMetaDir())
	if errors.Is(err, os.ErrNotExist) {
		return out
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, ent := range ents {
		raw, err := os.ReadFile(filepath.Join(engine.quarantineMetaDir(), ent.Name()))
		if err != nil {
			t.Fatal(err)
		}
		out[ent.Name()] = string(raw)
	}
	return out
}

func acSameRecords(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// =====================================================================================================================
// AC01: the capability probe never uses the vault, a checkout or any other user data as rename source or target.
// =====================================================================================================================

func TestCR19AC01ProbeNeverMovesVaultOrCheckoutWhenCheckoutVanishes(t *testing.T) {
	engine, _, firstID, _ := vaultedIgnored(t)
	secondID := acVaultAnother(t, engine, "second", "TOKEN=second\n")
	ctx := context.Background()
	vaultDir := engine.quarantineVaultDir()

	handle, identity := attachedSession(t, engine, "third")
	writeFile(t, filepath.Join(identity.Path, ".env"), "TOKEN=third\n")
	in := inspect(t, engine, handle.ID)
	beforeIDs := acVaultIDs(t, engine)
	beforeRecords := acControlRecords(t, engine)
	if len(beforeIDs) != 2 || len(beforeRecords) != 2 {
		t.Fatalf("setup: ids=%v records=%v", beforeIDs, beforeRecords)
	}

	// An external process (terminal mv, IDE) moves the checkout away right before Core's first rename syscall of
	// this request, which is the capability probe.
	movedByUser := identity.Path + "-moved-by-user"
	var calls []string
	engine.renameAtNoReplaceFn = func(fromFD int, fromName string, toFD int, toName, fromPath, toPath string) error {
		if len(calls) == 0 {
			if err := os.Rename(identity.Path, movedByUser); err != nil {
				t.Errorf("external mv: %v", err)
			}
		}
		calls = append(calls, fromPath+" -> "+toPath)
		return renameAtNoReplace(fromFD, fromName, toFD, toName, fromPath, toPath)
	}
	_, err := engine.DeleteSession(ctx, handle.ID, confirmed(in))
	engine.renameAtNoReplaceFn = nil
	t.Logf("delete err=%v renames=%v", err, calls)

	for _, c := range calls {
		from, to, _ := strings.Cut(c, " -> ")
		if filepath.Clean(from) == filepath.Clean(vaultDir) || filepath.Clean(to) == filepath.Clean(vaultDir) {
			t.Errorf("the live vault directory was a rename source or target: %s", c)
		}
		if filepath.Clean(to) == filepath.Clean(identity.Path) {
			t.Errorf("a rename targeted the vanished bound checkout path: %s", c)
		}
	}
	if len(calls) == 0 || !strings.Contains(calls[0], string(filepath.Separator)+acProbeDirName+string(filepath.Separator)) {
		t.Errorf("first rename of the request is not confined to the probe directory: %v", calls)
	}
	if pathExists(filepath.Join(identity.Path, firstID)) {
		t.Fatalf("the vault was moved onto the vanished bound path %s", identity.Path)
	}
	if got := acVaultIDs(t, engine); strings.Join(got, ",") != strings.Join(beforeIDs, ",") {
		t.Fatalf("vault items changed: before=%v after=%v", beforeIDs, got)
	}
	for id, env := range map[string]string{firstID: "TOKEN=local\n", secondID: "TOKEN=second\n"} {
		if got := readFile(t, filepath.Join(vaultDir, id, ".env")); got != env {
			t.Fatalf("retained %s .env = %q", id, got)
		}
	}
	if got := readFile(t, filepath.Join(movedByUser, ".env")); got != "TOKEN=third\n" {
		t.Fatalf("the user's moved checkout changed: %q", got)
	}
	if after := acControlRecords(t, engine); !acSameRecords(beforeRecords, after) {
		t.Fatalf("control records changed: before=%v after=%v", beforeRecords, after)
	}
	if _, err := engine.PruneQuarantinedWorktrees(ctx); err != nil {
		t.Fatal(err)
	}
	if after := acControlRecords(t, engine); !acSameRecords(beforeRecords, after) {
		t.Fatalf("control records changed by maintenance: before=%v after=%v", beforeRecords, after)
	}
	for _, id := range []string{firstID, secondID} {
		if _, err := engine.InspectWorkspaceQuarantinedWorktree(ctx, id); err != nil {
			t.Fatalf("retained item %s lost its Host authority: %v", id, err)
		}
	}
}

func TestCR19AC01UnsupportedProbeChangesNothing(t *testing.T) {
	engine, _, firstID, _ := vaultedIgnored(t)
	ctx := context.Background()
	handle, identity := attachedSession(t, engine, "second")
	writeFile(t, filepath.Join(identity.Path, ".env"), "TOKEN=second\n")
	in := inspect(t, engine, handle.ID)
	beforeRecords := acControlRecords(t, engine)
	beforeUsage, err := engine.QuarantineVault(ctx)
	if err != nil {
		t.Fatal(err)
	}

	engine.renameAtNoReplaceFn = func(int, string, int, string, string, string) error { return errNoReplaceUnsupported }
	_, err = engine.DeleteSession(ctx, handle.ID, confirmed(in))
	engine.renameAtNoReplaceFn = nil
	refusal(t, err, ErrQuarantineRestoreUnsupported)
	if c := ClassifyCleanupError(err); !c.ProvablyPreEffect || c.SideEffectStarted {
		t.Fatalf("unsupported probe classified %+v", c)
	}
	if got := readFile(t, filepath.Join(identity.Path, ".env")); got != "TOKEN=second\n" {
		t.Fatalf("checkout changed: %q", got)
	}
	after, err := engine.QuarantineVault(ctx)
	if err != nil || after.Usage.Entries != beforeUsage.Usage.Entries || after.Usage.Bytes != beforeUsage.Usage.Bytes ||
		len(after.Items) != 1 || after.Items[0].ID != firstID {
		t.Fatalf("vault changed: before=%+v after=%+v %v", beforeUsage.Usage, after.Usage, err)
	}
	if !acSameRecords(beforeRecords, acControlRecords(t, engine)) {
		t.Fatal("control records changed")
	}
}

// A probe rename that succeeded (its target directory vanished first) proves nothing about no-replace support: the
// cleanup is refused before the checkout moves, and the next attempt probes again.
func TestCR19AC01ProbeTargetVanishingIsNotTreatedAsSupport(t *testing.T) {
	engine, _, handle, identity := ignoredWorktree(t)
	ctx := context.Background()
	in := inspect(t, engine, handle.ID)
	vanished := false
	engine.renameAtNoReplaceFn = func(fromFD int, fromName string, toFD int, toName, fromPath, toPath string) error {
		if !vanished && strings.Contains(fromPath, string(filepath.Separator)+acProbeDirName+string(filepath.Separator)) {
			vanished = true
			if err := os.Remove(toPath); err != nil {
				t.Errorf("remove probe target: %v", err)
			}
		}
		return renameAtNoReplace(fromFD, fromName, toFD, toName, fromPath, toPath)
	}
	_, err := engine.DeleteSession(ctx, handle.ID, confirmed(in))
	if !vanished {
		t.Fatalf("setup: the probe never ran: %v", err)
	}
	if !errors.Is(err, ErrQuarantineRestoreConflict) {
		t.Fatalf("a probe whose rename went through was accepted: %v", err)
	}
	if got := readFile(t, filepath.Join(identity.Path, ".env")); got != "TOKEN=local\n" {
		t.Fatalf("checkout changed: %q", got)
	}
	if ids := acVaultIDs(t, engine); len(ids) != 0 {
		t.Fatalf("vault after a refused probe: %v", ids)
	}
	res, err := engine.DeleteSession(ctx, handle.ID, confirmed(inspect(t, engine, handle.ID)))
	engine.renameAtNoReplaceFn = nil
	if err != nil || !res.Worktree.Quarantined {
		t.Fatalf("retry after the probe directory recovered: %+v %v", res, err)
	}
}

// Concurrent admissions on one vault each run the probe: all of them are admitted and every retained file survives.
func TestCR19AC01ConcurrentAdmissionsKeepEveryItem(t *testing.T) {
	engine, _, firstID, _ := vaultedIgnored(t)
	ctx := context.Background()
	type sess struct {
		handle *SessionHandle
		in     WorktreeInspection
		env    string
	}
	var sessions []sess
	for i := range 3 {
		h, id := attachedSession(t, engine, "conc-"+string(rune('a'+i)))
		env := "TOKEN=conc-" + string(rune('a'+i)) + "\n"
		writeFile(t, filepath.Join(id.Path, ".env"), env)
		sessions = append(sessions, sess{h, inspect(t, engine, h.ID), env})
	}
	ids := make([]string, len(sessions))
	errs := make([]error, len(sessions))
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i, s := range sessions {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			res, err := engine.DeleteSession(ctx, s.handle.ID, confirmed(s.in))
			ids[i], errs[i] = res.Worktree.QuarantineID, err
		}()
	}
	close(start)
	wg.Wait()
	for i, err := range errs {
		if err != nil || ids[i] == "" {
			t.Fatalf("admission %d: id=%q err=%v", i, ids[i], err)
		}
		if got := readFile(t, filepath.Join(engine.quarantineVaultDir(), ids[i], ".env")); got != sessions[i].env {
			t.Fatalf("admission %d .env=%q", i, got)
		}
	}
	if got := acVaultIDs(t, engine); len(got) != 4 || !strings.Contains(strings.Join(got, ","), firstID) {
		t.Fatalf("vault items: %v", got)
	}
}

// The probe directory is Core-private: a replaced, redirected or shared one is never used, and the request fails
// before any checkout move.
func TestCR19AC01UntrustedProbeDirectoryFailsClosedBeforeMove(t *testing.T) {
	for _, kind := range []string{"symlink", "group_writable", "not_a_directory"} {
		t.Run(kind, func(t *testing.T) {
			engine, _, handle, identity := ignoredWorktree(t)
			ctx := context.Background()
			in := inspect(t, engine, handle.ID)
			probe := filepath.Join(engine.worktreeRoot, acProbeDirName)
			_ = os.MkdirAll(engine.worktreeRoot, 0o755)
			elsewhere := t.TempDir()
			switch kind {
			case "symlink":
				if err := os.Symlink(elsewhere, probe); err != nil {
					t.Fatal(err)
				}
			case "group_writable":
				if err := os.Mkdir(probe, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(probe, 0o777); err != nil {
					t.Fatal(err)
				}
			case "not_a_directory":
				writeFile(t, probe, "USER FILE\n")
			}
			_, err := engine.DeleteSession(ctx, handle.ID, confirmed(in))
			if err == nil {
				t.Fatal("cleanup used an untrusted probe directory")
			}
			if c := ClassifyCleanupError(err); !c.ProvablyPreEffect {
				t.Fatalf("refusal before any move classified %+v (%v)", c, err)
			}
			if got := readFile(t, filepath.Join(identity.Path, ".env")); got != "TOKEN=local\n" {
				t.Fatalf("checkout changed: %q", got)
			}
			if kind == "not_a_directory" {
				if got := readFile(t, probe); got != "USER FILE\n" {
					t.Fatalf("file at the probe name changed: %q", got)
				}
			}
			if ents, _ := os.ReadDir(elsewhere); len(ents) != 0 {
				t.Fatalf("probe wrote through the symlink: %v", ents)
			}
		})
	}
}

// =====================================================================================================================
// AC04: a control record ends only with a completed Core restore/recovery/rollback, never because an item is not
// visible right now.
// =====================================================================================================================

func TestCR19AC04ControlRecordsSurviveTemporarilyAbsentVaultAndItem(t *testing.T) {
	t.Run("vault_moved_aside_and_back_across_restart", func(t *testing.T) {
		engine, root, id, identity := vaultedIgnored(t)
		ctx := context.Background()
		vault := engine.quarantineVaultDir()
		aside := vault + "-aside"
		if err := os.Rename(vault, aside); err != nil {
			t.Fatal(err)
		}
		if _, err := engine.PruneQuarantinedWorktrees(ctx); err != nil {
			t.Fatal(err)
		}
		if err := engine.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(aside, vault); err != nil {
			t.Fatal(err)
		}
		reopened, err := Open(Options{Workspace: root, Budget: Budget{MaxAgents: 8}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { reopened.Close() })
		restored, recovery, err := reopened.RestoreWorkspaceQuarantinedWorktree(ctx, id)
		if err != nil || recovery || restored != identity.Path {
			t.Fatalf("Host restore after the vault came back: restored=%q recovery=%v err=%v", restored, recovery, err)
		}
		if got := readFile(t, filepath.Join(identity.Path, ".env")); got != "TOKEN=local\n" {
			t.Fatalf("restored .env %q", got)
		}
		if _, err := os.Lstat(filepath.Join(reopened.quarantineMetaDir(), id+".json")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("control record not ended by the completed restore: %v", err)
		}
	})

	t.Run("single_item_moved_aside_and_back", func(t *testing.T) {
		engine, _, id, identity := vaultedIgnored(t)
		ctx := context.Background()
		item := filepath.Join(engine.quarantineVaultDir(), id)
		aside := filepath.Join(t.TempDir(), "aside")
		if err := os.Rename(item, aside); err != nil {
			t.Fatal(err)
		}
		if _, err := engine.PruneQuarantinedWorktrees(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := engine.QuarantineVault(ctx); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(aside, item); err != nil {
			t.Fatal(err)
		}
		restored, _, err := engine.RestoreWorkspaceQuarantinedWorktree(ctx, id)
		if err != nil || restored != identity.Path {
			t.Fatalf("Host restore after the item came back: %q %v", restored, err)
		}
	})

	t.Run("unproven_temp_files_are_kept", func(t *testing.T) {
		engine, _, _, _ := vaultedIgnored(t)
		tmp := filepath.Join(engine.quarantineMetaDir(), ".tmp-qv-20261204T000000Z-00000000000000aa.json-0011223344556677")
		writeFile(t, tmp, "partial")
		if _, err := engine.PruneQuarantinedWorktrees(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got := readFile(t, tmp); got != "partial" {
			t.Fatalf("an unproven .tmp-* control file was removed or changed: %q", got)
		}
	})
}

// =====================================================================================================================
// AC02: the object a move actually transfers is the one the control record and identity check authorized; a restore
// never creates destination directories through a mutable path.
// =====================================================================================================================

func TestCR19AC02RestoreRefusesSourceSwappedAfterVerification(t *testing.T) {
	for _, entry := range []string{"host", "cli"} {
		t.Run(entry, func(t *testing.T) {
			engine, _, id, identity := vaultedIgnored(t)
			ctx := context.Background()
			vault := engine.quarantineVaultDir()
			decoy := filepath.Join(vault, "decoy-dir")
			writeFile(t, filepath.Join(decoy, "data.txt"), "DECOY\n")
			aside := filepath.Join(vault, "aside-"+id)
			record := filepath.Join(engine.quarantineMetaDir(), id+".json")
			swapped := false
			engine.renameAtNoReplaceFn = func(fromFD int, fromName string, toFD int, toName, fromPath, toPath string) error {
				if !swapped && fromName == id {
					swapped = true
					if err := os.Rename(filepath.Join(vault, id), aside); err != nil {
						t.Errorf("swap: %v", err)
					}
					if err := os.Rename(decoy, filepath.Join(vault, id)); err != nil {
						t.Errorf("swap: %v", err)
					}
				}
				return renameAtNoReplace(fromFD, fromName, toFD, toName, fromPath, toPath)
			}
			dest := identity.Path
			var err error
			if entry == "host" {
				_, _, err = engine.RestoreWorkspaceQuarantinedWorktree(ctx, id)
			} else {
				dest = filepath.Join(t.TempDir(), "restored")
				_, err = engine.RestoreQuarantinedWorktree(ctx, id, dest)
			}
			engine.renameAtNoReplaceFn = nil
			if !swapped {
				t.Fatal("setup: the swap did not run")
			}
			if err == nil {
				t.Fatalf("restore reported success although it moved %s, not the verified checkout", decoy)
			}
			if !errors.Is(err, ErrQuarantineRestoreConflict) {
				t.Fatalf("restore error %v, want ErrQuarantineRestoreConflict", err)
			}
			if pathExists(dest) {
				t.Fatalf("an unverified object was left at the restore destination %s", dest)
			}
			if got := readFile(t, filepath.Join(aside, ".env")); got != "TOKEN=local\n" {
				t.Fatalf("verified checkout changed: %q", got)
			}
			if got := readFile(t, filepath.Join(vault, id, "data.txt")); got != "DECOY\n" {
				t.Fatalf("swapped-in object not returned to the vault: %q", got)
			}
			if _, err := os.Lstat(record); err != nil {
				t.Fatalf("control record of the unrestored checkout ended: %v", err)
			}
		})
	}
}

func TestCR19AC02StagedRecoveryRefusesSourceSwappedAfterVerification(t *testing.T) {
	engine, _, handle, identity := ignoredWorktree(t)
	ctx := context.Background()
	in := inspect(t, engine, handle.ID)
	var quarantine string
	engine.testHookBeforeVaultMove = func(q, _ string) { quarantine = q }
	engine.testHookAfterVaultMove = func(staging string) { writeFile(t, filepath.Join(staging, "late.txt"), "late\n") }
	engine.testHookBeforeVaultRollback = func(q string) { _ = os.Mkdir(q, 0o755) }
	_, err := engine.DeleteSession(ctx, handle.ID, confirmed(in))
	engine.testHookBeforeVaultMove, engine.testHookAfterVaultMove, engine.testHookBeforeVaultRollback = nil, nil, nil
	if !errors.Is(err, ErrWorktreeOwnership) {
		t.Fatalf("setup: %v", err)
	}
	rep, err := engine.QuarantineVault(ctx)
	if err != nil || len(rep.Items) != 1 || rep.Items[0].State != QuarantineStateInterruptedAdmission {
		t.Fatalf("setup: %+v %v", rep.Items, err)
	}
	staged := rep.Items[0].ID
	if err := os.Remove(quarantine); err != nil {
		t.Fatal(err)
	}
	vault := engine.quarantineVaultDir()
	decoy := filepath.Join(vault, "decoy-dir")
	writeFile(t, filepath.Join(decoy, "data.txt"), "DECOY\n")
	aside := filepath.Join(vault, "aside-staged")
	record := filepath.Join(engine.quarantineMetaDir(), vaultItemMetaID(staged)+".json")

	swapped := false
	engine.renameAtNoReplaceFn = func(fromFD int, fromName string, toFD int, toName, fromPath, toPath string) error {
		if !swapped && fromName == staged {
			swapped = true
			if err := os.Rename(filepath.Join(vault, staged), aside); err != nil {
				t.Errorf("swap: %v", err)
			}
			if err := os.Rename(decoy, filepath.Join(vault, staged)); err != nil {
				t.Errorf("swap: %v", err)
			}
		}
		return renameAtNoReplace(fromFD, fromName, toFD, toName, fromPath, toPath)
	}
	_, err = engine.DeleteSession(ctx, handle.ID, WorktreeCleanup{})
	engine.renameAtNoReplaceFn = nil
	if !swapped {
		t.Fatalf("setup: recovery never moved the staged entry: %v", err)
	}
	if err == nil {
		t.Fatal("recovery accepted an object that is not the verified checkout")
	}
	if c := ClassifyCleanupError(err); c.ProvablyPreEffect {
		t.Fatalf("a request whose recovery moved an object is classified provably pre-effect: %+v (%v)", c, err)
	}
	if pathExists(filepath.Join(identity.Path, "data.txt")) || pathExists(filepath.Join(quarantine, "data.txt")) {
		t.Fatal("the swapped-in object left the vault as the session's checkout")
	}
	if got := readFile(t, filepath.Join(aside, ".env")); got != "TOKEN=local\n" {
		t.Fatalf("verified checkout changed: %q", got)
	}
	if got := readFile(t, filepath.Join(vault, staged, "data.txt")); got != "DECOY\n" {
		t.Fatalf("swapped-in object not returned: %q", got)
	}
	if _, err := os.Lstat(record); err != nil {
		t.Fatalf("control record ended without a completed recovery: %v", err)
	}
}

// The identity check before the rename refuses a source replaced between verification and the move, so the swapped-in
// object is never moved at all (the check after the rename is the guarantee for a swap inside the syscall window).
func TestCR19AC02AdmissionRefusesQuarantineSwappedBeforeMove(t *testing.T) {
	engine, _, handle, _ := ignoredWorktree(t)
	ctx := context.Background()
	in := inspect(t, engine, handle.ID)
	var quarantine, aside string
	engine.testHookBeforeVaultMove = func(q, _ string) {
		quarantine, aside = q, q+"-aside"
		if err := os.Rename(q, aside); err != nil {
			t.Errorf("swap: %v", err)
		}
		writeFile(t, filepath.Join(q, "data.txt"), "DECOY\n")
	}
	var moves []string
	engine.renameAtNoReplaceFn = func(fromFD int, fromName string, toFD int, toName, fromPath, toPath string) error {
		moves = append(moves, fromPath+" -> "+toPath)
		return renameAtNoReplace(fromFD, fromName, toFD, toName, fromPath, toPath)
	}
	_, err := engine.DeleteSession(ctx, handle.ID, confirmed(in))
	engine.testHookBeforeVaultMove, engine.renameAtNoReplaceFn = nil, nil
	if quarantine == "" {
		t.Fatalf("setup: admission never reached the vault move: %v", err)
	}
	if !errors.Is(err, ErrQuarantineRestoreConflict) {
		t.Fatalf("admission of a swapped source: %v, want ErrQuarantineRestoreConflict", err)
	}
	for _, m := range moves {
		if strings.HasPrefix(m, quarantine+" -> ") {
			t.Fatalf("the swapped-in object was moved: %s", m)
		}
	}
	if got := readFile(t, filepath.Join(quarantine, "data.txt")); got != "DECOY\n" {
		t.Fatalf("swapped-in object changed: %q", got)
	}
	if got := readFile(t, filepath.Join(aside, ".env")); got != "TOKEN=local\n" {
		t.Fatalf("verified checkout changed: %q", got)
	}
	if ids := acVaultIDs(t, engine); len(ids) != 0 {
		t.Fatalf("a refused admission left vault items: %v", ids)
	}
}

func TestCR19AC02ExplicitRestoreNeverCreatesDirectoriesOrFollowsRedirectedParent(t *testing.T) {
	t.Run("missing_parent_is_refused_not_created", func(t *testing.T) {
		engine, _, id, _ := vaultedIgnored(t)
		parent := filepath.Join(t.TempDir(), "not-yet")
		_, err := engine.RestoreQuarantinedWorktree(context.Background(), id, filepath.Join(parent, "dest"))
		if !errors.Is(err, ErrQuarantineRestoreConflict) {
			t.Fatalf("restore under a missing parent: %v", err)
		}
		if pathExists(parent) {
			t.Fatal("restore created the destination's parent directory through a path string")
		}
		if got := readFile(t, filepath.Join(engine.quarantineVaultDir(), id, ".env")); got != "TOKEN=local\n" {
			t.Fatalf("vaulted item changed: %q", got)
		}
	})

	t.Run("parent_redirected_into_vault_after_pin", func(t *testing.T) {
		engine, _, id, _ := vaultedIgnored(t)
		vault := engine.quarantineVaultDir()
		base := t.TempDir()
		parent := filepath.Join(base, "parent")
		if err := os.Mkdir(parent, 0o755); err != nil {
			t.Fatal(err)
		}
		movedParent := filepath.Join(base, "parent-moved")
		redirected := false
		engine.renameAtNoReplaceFn = func(fromFD int, fromName string, toFD int, toName, fromPath, toPath string) error {
			if !redirected && fromName == id {
				redirected = true
				if err := os.Rename(parent, movedParent); err != nil {
					t.Errorf("redirect: %v", err)
				}
				if err := os.Symlink(vault, parent); err != nil {
					t.Errorf("redirect: %v", err)
				}
			}
			return renameAtNoReplace(fromFD, fromName, toFD, toName, fromPath, toPath)
		}
		_, err := engine.RestoreQuarantinedWorktree(context.Background(), id, filepath.Join(parent, "dest"))
		engine.renameAtNoReplaceFn = nil
		if !redirected {
			t.Fatalf("setup: %v", err)
		}
		if pathExists(filepath.Join(vault, "dest")) {
			t.Fatal("a redirected parent moved the restore back into the vault")
		}
		if err == nil {
			if got := readFile(t, filepath.Join(movedParent, "dest", ".env")); got != "TOKEN=local\n" {
				t.Fatalf("restore did not land in the pinned parent: %q", got)
			}
		} else if got := readFile(t, filepath.Join(vault, id, ".env")); got != "TOKEN=local\n" {
			t.Fatalf("a refused restore changed the item: %v %q", err, got)
		}
	})
}

// =====================================================================================================================
// AC03: an abnormal object where metadata is expected never blocks a vault reader holding the vault lock.
// =====================================================================================================================

func TestCR19AC03AbnormalMetadataObjectsNeverBlockVaultManagement(t *testing.T) {
	engine, _, ownID, _ := vaultedIgnored(t)
	ctx := context.Background()
	vault := engine.quarantineVaultDir()
	legacyFIFO := "qv-20261204T000000Z-00000000000f1f00"
	controlFIFO := "qv-20261204T000000Z-00000000000f1f01"
	legacySymlink := "qv-20261204T000000Z-00000000000f1f02"
	legacyLarge := "qv-20261204T000000Z-00000000000f1f03"
	legacyDir := "qv-20261204T000000Z-00000000000f1f04"
	for _, name := range []string{legacyFIFO, controlFIFO, legacySymlink, legacyLarge, legacyDir} {
		writeFile(t, filepath.Join(vault, name, "payload.txt"), "KEEP "+name+"\n")
	}
	var fifos []string
	mkfifo := func(path string) {
		t.Helper()
		if err := syscall.Mkfifo(path, 0o600); err != nil {
			t.Fatal(err)
		}
		fifos = append(fifos, path)
	}
	mkfifo(filepath.Join(vault, legacyFIFO, quarantineMetaName))
	mkfifo(filepath.Join(engine.quarantineMetaDir(), controlFIFO+".json"))
	outside := filepath.Join(t.TempDir(), "outside.json")
	writeFile(t, outside, `{"id":"`+legacySymlink+`"}`)
	if err := os.Symlink(outside, filepath.Join(vault, legacySymlink, quarantineMetaName)); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(vault, legacyLarge, quarantineMetaName), `{"id":"`+legacyLarge+`","pad":"`+strings.Repeat("x", quarantineMetaMaxBytes)+`"}`)
	if err := os.Mkdir(filepath.Join(vault, legacyDir, quarantineMetaName), 0o755); err != nil {
		t.Fatal(err)
	}
	// A reader blocked in open(2) on a FIFO is released by a writer; that unblocks a broken build so the test ends.
	t.Cleanup(func() {
		for _, f := range fifos {
			if w, err := os.OpenFile(f, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
				_ = w.Close()
			}
		}
	})

	within := func(what string, fn func() error) {
		t.Helper()
		done := make(chan error, 1)
		go func() { done <- fn() }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("%s: %v", what, err)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%s blocked on an abnormal metadata object while holding the vault lock", what)
		}
	}
	var rep QuarantineVaultReport
	within("QuarantineVault", func() (err error) { rep, err = engine.QuarantineVault(ctx); return })
	if rep.Usage.Entries != 6 || rep.Usage.Unaccountable {
		t.Fatalf("usage %+v", rep.Usage)
	}
	for _, name := range []string{legacyFIFO, controlFIFO, legacySymlink, legacyLarge, legacyDir} {
		item := vaultItem(t, rep, name)
		if item.State != QuarantineStateUnrecognized || item.MetadataError == "" {
			t.Fatalf("%s: state=%s metadataError=%q", name, item.State, item.MetadataError)
		}
		within("Inspect "+name, func() error { _, err := engine.InspectQuarantinedWorktree(ctx, name); return err })
		within("Host restore "+name, func() error {
			if _, _, err := engine.RestoreWorkspaceQuarantinedWorktree(ctx, name); !errors.Is(err, ErrQuarantineItemNotFound) {
				return errors.New("Host restore of an unverified item: " + errorString(err))
			}
			return nil
		})
	}
	within("Prune", func() error { _, err := engine.PruneQuarantinedWorktrees(ctx); return err })
	if got := readFile(t, outside); got != `{"id":"`+legacySymlink+`"}` {
		t.Fatalf("symlink target changed: %q", got)
	}
	dest := filepath.Join(t.TempDir(), "fifo-item")
	within("CLI restore", func() error { _, err := engine.RestoreQuarantinedWorktree(ctx, legacyFIFO, dest); return err })
	if got := readFile(t, filepath.Join(dest, "payload.txt")); got != "KEEP "+legacyFIFO+"\n" {
		t.Fatalf("restored payload %q", got)
	}
	if _, _, err := engine.RestoreWorkspaceQuarantinedWorktree(ctx, ownID); err != nil {
		t.Fatalf("an abnormal item blocked restoring a healthy one: %v", err)
	}
}

func errorString(err error) string {
	if err == nil {
		return "<nil>"
	}
	return err.Error()
}

// =====================================================================================================================
// SOL-AC-OBS-01: fdInsideDirFD releases every descriptor it opens.
// =====================================================================================================================

func acOpenFDs(t *testing.T) int {
	t.Helper()
	dir, err := os.Open("/dev/fd")
	if err != nil {
		t.Skipf("cannot list open descriptors: %v", err)
	}
	defer dir.Close()
	names, err := dir.Readdirnames(-1)
	if err != nil {
		t.Skipf("cannot list open descriptors: %v", err)
	}
	return len(names)
}

func TestCR19ACObs01FdInsideDirFDReleasesDescriptors(t *testing.T) {
	root := t.TempDir()
	for _, depth := range []string{"a", filepath.Join("a", "b"), filepath.Join("a", "b", "c")} {
		if err := os.MkdirAll(filepath.Join(root, depth), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	rootFD, err := openDirNoFollow(root)
	if err != nil {
		t.Fatal(err)
	}
	defer closeDirFD(rootFD)
	outsideFD, err := openDirNoFollow(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer closeDirFD(outsideFD)
	for _, rel := range []string{"a", filepath.Join("a", "b"), filepath.Join("a", "b", "c")} {
		fd, err := openDirNoFollow(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		before := acOpenFDs(t)
		for range 64 {
			if inside, err := fdInsideDirFD(fd, rootFD); err != nil || !inside {
				t.Fatalf("%s inside root: %v %v", rel, inside, err)
			}
			if inside, err := fdInsideDirFD(fd, outsideFD); err != nil || inside {
				t.Fatalf("%s inside other dir: %v %v", rel, inside, err)
			}
		}
		after := acOpenFDs(t)
		closeDirFD(fd)
		if after != before {
			t.Fatalf("depth %s: open descriptors %d -> %d after 128 ancestry walks", rel, before, after)
		}
	}
}

// =====================================================================================================================
// SOL-AC-OBS-02: Core trusts only a control directory it owns that nobody else can write.
// =====================================================================================================================

func TestCR19ACObs02UntrustedControlDirectoryIsNeverAuthority(t *testing.T) {
	engine, _, id, identity := vaultedIgnored(t)
	ctx := context.Background()
	metaDir := engine.quarantineMetaDir()
	if err := os.Chmod(metaDir, 0o777); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(metaDir, 0o700) })

	if _, _, err := engine.RestoreWorkspaceQuarantinedWorktree(ctx, id); !errors.Is(err, ErrQuarantineItemNotFound) {
		t.Fatalf("Host restore trusted a world-writable control directory: %v", err)
	}
	item, err := engine.InspectQuarantinedWorktree(ctx, id)
	if err != nil || item.State != QuarantineStateUnrecognized || item.MetadataError == "" {
		t.Fatalf("item under an untrusted control directory: %+v %v", item, err)
	}

	handle, second := attachedSession(t, engine, "second")
	writeFile(t, filepath.Join(second.Path, ".env"), "TOKEN=second\n")
	in := inspect(t, engine, handle.ID)
	if _, err := engine.DeleteSession(ctx, handle.ID, confirmed(in)); err == nil {
		t.Fatal("an admission wrote its authority record into an untrusted control directory")
	}
	if got := readFile(t, filepath.Join(second.Path, ".env")); got != "TOKEN=second\n" {
		t.Fatalf("refused admission changed the checkout: %q", got)
	}
	if got := acVaultIDs(t, engine); len(got) != 1 || got[0] != id {
		t.Fatalf("vault after refused admission: %v", got)
	}

	if err := os.Chmod(metaDir, 0o700); err != nil {
		t.Fatal(err)
	}
	restored, _, err := engine.RestoreWorkspaceQuarantinedWorktree(ctx, id)
	if err != nil || restored != identity.Path {
		t.Fatalf("Host restore after the directory is private again: %q %v", restored, err)
	}
}

// AC04: a completed restore ends only the record file Core read for it; a record name replaced meanwhile is kept.
func TestCR19AC04ReplacedControlRecordIsNotEndedByRestore(t *testing.T) {
	engine, _, id, identity := vaultedIgnored(t)
	record := filepath.Join(engine.quarantineMetaDir(), id+".json")
	original := readFile(t, record)
	replaced := false
	engine.renameAtNoReplaceFn = func(fromFD int, fromName string, toFD int, toName, fromPath, toPath string) error {
		if !replaced && fromName == id {
			replaced = true
			if err := os.Remove(record); err != nil {
				t.Errorf("replace record: %v", err)
			}
			writeFile(t, record, original)
		}
		return renameAtNoReplace(fromFD, fromName, toFD, toName, fromPath, toPath)
	}
	restored, _, err := engine.RestoreWorkspaceQuarantinedWorktree(context.Background(), id)
	engine.renameAtNoReplaceFn = nil
	if err != nil || restored != identity.Path || !replaced {
		t.Fatalf("restore: %q %v replaced=%v", restored, err, replaced)
	}
	if got := readFile(t, record); got != original {
		t.Fatalf("a control record Core did not read for this restore was removed or changed: %q", got)
	}
}
