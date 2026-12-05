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

	"github.com/edynasty/LumenCortex/internal/repository"
)

const acProbeDirName = ".lc-noreplace-probe" // the Core-private capability probe directory in the worktree root

func acVaultAnother(t *testing.T, engine *Engine, goal, env string) string {
	t.Helper()
	handle, identity := attachedSession(t, engine, goal)
	writeFile(t, filepath.Join(identity.Path, ".env"), env)
	return seedHistoricalControlVaultItem(t, engine, handle, identity)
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
// AC01: the capability probe never uses the vault, a checkout or any other user data as rename source or target,
// and under Sol Option A DeleteSession refuses pre-effect before running any probe or rename.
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

	// Production DeleteSession refuses pre-effect with ZERO rename syscalls.
	var deleteCalls []string
	engine.renameAtNoReplaceFn = func(fromFD int, fromName string, toFD int, toName, fromPath, toPath string) error {
		deleteCalls = append(deleteCalls, fromPath+" -> "+toPath)
		return renameAtNoReplace(fromFD, fromName, toFD, toName, fromPath, toPath)
	}
	_, err := engine.DeleteSession(ctx, handle.ID, confirmed(in))
	engine.renameAtNoReplaceFn = nil
	refusal(t, err, ErrWorktreeAutoMoveUnsupported)
	if len(deleteCalls) != 0 {
		t.Fatalf("DeleteSession invoked rename syscalls despite Sol Option A pre-effect refusal: %v", deleteCalls)
	}

	// Direct AC01 check on checkVaultNoReplaceSupport itself: even if the checkout vanishes right before the
	// probe syscall, the probe only touches Core-private .lc-noreplace-probe and never touches vault or checkout.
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
	err = engine.checkVaultNoReplaceSupport()
	engine.renameAtNoReplaceFn = nil
	if err != nil {
		t.Fatalf("checkVaultNoReplaceSupport: %v", err)
	}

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
		t.Errorf("probe rename is not confined to the probe directory: %v", calls)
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
	refusal(t, err, ErrWorktreeAutoMoveUnsupported)
	if c := ClassifyCleanupError(err); !c.ProvablyPreEffect || c.SideEffectStarted {
		t.Fatalf("pre-effect refusal classified %+v", c)
	}
	if probeErr := engine.checkVaultNoReplaceSupport(); !errors.Is(probeErr, ErrQuarantineRestoreUnsupported) {
		t.Fatalf("checkVaultNoReplaceSupport: %v, want ErrQuarantineRestoreUnsupported", probeErr)
	}
	engine.renameAtNoReplaceFn = nil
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

// A probe rename that succeeded (its target directory vanished first) proves nothing about no-replace support.
func TestCR19AC01ProbeTargetVanishingIsNotTreatedAsSupport(t *testing.T) {
	engine, _, _, identity := ignoredWorktree(t)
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
	err := engine.checkVaultNoReplaceSupport()
	engine.renameAtNoReplaceFn = nil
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
	if err := engine.checkVaultNoReplaceSupport(); err != nil {
		t.Fatalf("retry after the probe directory recovered: %v", err)
	}
}

// Concurrent DeleteSession calls over existing checkouts all fail closed pre-effect without touching the vault or any checkout.
func TestCR19AC01ConcurrentAdmissionsKeepEveryItem(t *testing.T) {
	engine, _, firstID, _ := vaultedIgnored(t)
	ctx := context.Background()
	type sess struct {
		handle *SessionHandle
		id     SessionRuntime
		in     WorktreeInspection
		env    string
	}
	var sessions []sess
	for i := range 3 {
		h, id := attachedSession(t, engine, "conc-"+string(rune('a'+i)))
		env := "TOKEN=conc-" + string(rune('a'+i)) + "\n"
		writeFile(t, filepath.Join(id.Path, ".env"), env)
		sessions = append(sessions, sess{h, id, inspect(t, engine, h.ID), env})
	}
	errs := make([]error, len(sessions))
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i, s := range sessions {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, errs[i] = engine.DeleteSession(ctx, s.handle.ID, confirmed(s.in))
		}()
	}
	close(start)
	wg.Wait()
	for i, err := range errs {
		refusal(t, err, ErrWorktreeAutoMoveUnsupported)
		if got := readFile(t, filepath.Join(sessions[i].id.Path, ".env")); got != sessions[i].env {
			t.Fatalf("checkout %d .env=%q", i, got)
		}
	}
	if got := acVaultIDs(t, engine); len(got) != 1 || got[0] != firstID {
		t.Fatalf("vault items changed: %v", got)
	}
}

// The probe directory is Core-private: a replaced, redirected or shared one is never used.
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
			if err := engine.checkVaultNoReplaceSupport(); err == nil {
				t.Fatal("probe used an untrusted probe directory")
			}
			_, err := engine.DeleteSession(ctx, handle.ID, confirmed(in))
			refusal(t, err, ErrWorktreeAutoMoveUnsupported)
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
		item, err := reopened.InspectWorkspaceQuarantinedWorktree(ctx, id)
		if err != nil || item.OriginalPath != identity.Path || item.State != QuarantineStateQuarantined {
			t.Fatalf("Host inspect after the vault came back: item=%+v err=%v", item, err)
		}
		if _, _, err := reopened.RestoreWorkspaceQuarantinedWorktree(ctx, id); !errors.Is(err, ErrQuarantineRestoreUnsupported) {
			t.Fatalf("Host restore after the vault came back: %v, want ErrQuarantineRestoreUnsupported", err)
		}
		if got := readFile(t, filepath.Join(vault, id, ".env")); got != "TOKEN=local\n" {
			t.Fatalf("vaulted .env %q", got)
		}
		if _, err := os.Lstat(filepath.Join(reopened.quarantineMetaDir(), id+".json")); err != nil {
			t.Fatalf("control record unexpectedly deleted: %v", err)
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
		if inspected, err := engine.InspectWorkspaceQuarantinedWorktree(ctx, id); err != nil || inspected.OriginalPath != identity.Path {
			t.Fatalf("Host inspect after the item came back: %+v %v", inspected, err)
		}
		if _, _, err := engine.RestoreWorkspaceQuarantinedWorktree(ctx, id); !errors.Is(err, ErrQuarantineRestoreUnsupported) {
			t.Fatalf("Host restore after the item came back: %v, want ErrQuarantineRestoreUnsupported", err)
		}
		if _, err := os.Lstat(filepath.Join(engine.quarantineMetaDir(), id+".json")); err != nil {
			t.Fatalf("control record lost: %v", err)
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
// AC02 + Sol Option A (CONTRACT_SCOPE_CHANGED / NOT_SUPPORTED): automated checkout moves, vault restores, and
// staged recovery moves are contracted out of Core and refuse pre-effect with ZERO rename syscalls and ZERO
// destination directory creation.
// =====================================================================================================================

func TestCR19AC02RestoreRefusesSourceSwappedAfterVerification(t *testing.T) {
	for _, entry := range []string{"host", "cli"} {
		t.Run(entry, func(t *testing.T) {
			engine, _, id, identity := vaultedIgnored(t)
			ctx := context.Background()
			vault := engine.quarantineVaultDir()
			record := filepath.Join(engine.quarantineMetaDir(), id+".json")
			renameCalls := 0
			engine.renameAtNoReplaceFn = func(fromFD int, fromName string, toFD int, toName, fromPath, toPath string) error {
				renameCalls++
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
			if !errors.Is(err, ErrQuarantineRestoreUnsupported) {
				t.Fatalf("restore error %v, want ErrQuarantineRestoreUnsupported", err)
			}
			if renameCalls != 0 {
				t.Fatalf("restore invoked %d rename syscalls, want 0", renameCalls)
			}
			if pathExists(dest) {
				t.Fatalf("restore created destination %s", dest)
			}
			if got := readFile(t, filepath.Join(vault, id, ".env")); got != "TOKEN=local\n" {
				t.Fatalf("vaulted checkout changed: %q", got)
			}
			if _, err := os.Lstat(record); err != nil {
				t.Fatalf("control record changed: %v", err)
			}
		})
	}
}

func TestCR19AC02StagedRecoveryRefusesSourceSwappedAfterVerification(t *testing.T) {
	engine, _, handle, identity := ignoredWorktree(t)
	ctx := context.Background()
	entryID := "qv-20261204T120000Z-57a9ed00000000aa"
	staged := quarantineStagingPrefix + entryID
	vault := engine.quarantineVaultDir()
	if err := os.MkdirAll(vault, 0o700); err != nil {
		t.Fatal(err)
	}
	stagedPath := filepath.Join(vault, staged)
	if err := os.Rename(identity.Path, stagedPath); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.writeControlMetaLocked(QuarantinedWorktree{
		ID:               entryID,
		State:            QuarantineStateQuarantined,
		Workspace:        engine.workspace,
		SessionID:        handle.ID,
		Owner:            handle.ID,
		OriginalPath:     identity.Path,
		QuarantineSource: filepath.Join(engine.worktreeRoot, quarantinePrefix+filepath.Base(identity.Path)+"-1122334455667788"),
		CheckoutIdentity: repository.CheckoutRootIdentity(stagedPath),
		QuarantinedAt:    time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(engine.quarantineMetaDir(), entryID+".json")

	renameCalls := 0
	engine.renameAtNoReplaceFn = func(fromFD int, fromName string, toFD int, toName, fromPath, toPath string) error {
		renameCalls++
		return renameAtNoReplace(fromFD, fromName, toFD, toName, fromPath, toPath)
	}
	_, err := engine.DeleteSession(ctx, handle.ID, WorktreeCleanup{})
	engine.renameAtNoReplaceFn = nil
	refusal(t, err, ErrWorktreeAutoMoveUnsupported)
	if renameCalls != 0 {
		t.Fatalf("staged recovery invoked %d rename syscalls, want 0", renameCalls)
	}
	if c := ClassifyCleanupError(err); !c.ProvablyPreEffect || c.SideEffectStarted {
		t.Fatalf("pre-effect refusal for staged entry classified %+v (%v)", c, err)
	}
	if pathExists(identity.Path) {
		t.Fatal("staged entry was moved back to bound path despite Sol Option A")
	}
	if got := readFile(t, filepath.Join(stagedPath, ".env")); got != "TOKEN=local\n" {
		t.Fatalf("staged checkout changed: %q", got)
	}
	if _, err := os.Lstat(record); err != nil {
		t.Fatalf("control record lost: %v", err)
	}
}

func TestCR19AC02AdmissionRefusesQuarantineSwappedBeforeMove(t *testing.T) {
	engine, _, handle, identity := ignoredWorktree(t)
	ctx := context.Background()
	in := inspect(t, engine, handle.ID)
	var moves []string
	engine.renameAtNoReplaceFn = func(fromFD int, fromName string, toFD int, toName, fromPath, toPath string) error {
		moves = append(moves, fromPath+" -> "+toPath)
		return renameAtNoReplace(fromFD, fromName, toFD, toName, fromPath, toPath)
	}
	_, err := engine.DeleteSession(ctx, handle.ID, confirmed(in))
	engine.renameAtNoReplaceFn = nil
	refusal(t, err, ErrWorktreeAutoMoveUnsupported)
	if len(moves) != 0 {
		t.Fatalf("admission invoked rename syscalls despite Sol Option A: %v", moves)
	}
	if got := readFile(t, filepath.Join(identity.Path, ".env")); got != "TOKEN=local\n" {
		t.Fatalf("checkout changed: %q", got)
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
		if !errors.Is(err, ErrQuarantineRestoreUnsupported) {
			t.Fatalf("restore under a missing parent: %v, want ErrQuarantineRestoreUnsupported", err)
		}
		if pathExists(parent) {
			t.Fatal("restore created the destination's parent directory")
		}
		if got := readFile(t, filepath.Join(engine.quarantineVaultDir(), id, ".env")); got != "TOKEN=local\n" {
			t.Fatalf("vaulted item changed: %q", got)
		}
	})

	t.Run("parent_redirected_into_vault_never_moves", func(t *testing.T) {
		engine, _, id, _ := vaultedIgnored(t)
		vault := engine.quarantineVaultDir()
		base := t.TempDir()
		parent := filepath.Join(base, "parent")
		if err := os.Symlink(vault, parent); err != nil {
			t.Fatal(err)
		}
		renameCalls := 0
		engine.renameAtNoReplaceFn = func(fromFD int, fromName string, toFD int, toName, fromPath, toPath string) error {
			renameCalls++
			return renameAtNoReplace(fromFD, fromName, toFD, toName, fromPath, toPath)
		}
		_, err := engine.RestoreQuarantinedWorktree(context.Background(), id, filepath.Join(parent, "dest"))
		engine.renameAtNoReplaceFn = nil
		if !errors.Is(err, ErrQuarantineRestoreUnsupported) {
			t.Fatalf("restore through symlink parent: %v, want ErrQuarantineRestoreUnsupported", err)
		}
		if renameCalls != 0 {
			t.Fatalf("restore invoked %d rename syscalls, want 0", renameCalls)
		}
		if pathExists(filepath.Join(vault, "dest")) {
			t.Fatal("restore created dest inside vault")
		}
		if got := readFile(t, filepath.Join(vault, id, ".env")); got != "TOKEN=local\n" {
			t.Fatalf("a refused restore changed the item: %q", got)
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
	within("CLI restore", func() error {
		if _, err := engine.RestoreQuarantinedWorktree(ctx, legacyFIFO, dest); !errors.Is(err, ErrQuarantineRestoreUnsupported) {
			return errors.New("CLI restore: " + errorString(err))
		}
		return nil
	})
	if got := readFile(t, filepath.Join(vault, legacyFIFO, "payload.txt")); got != "KEEP "+legacyFIFO+"\n" {
		t.Fatalf("vaulted payload %q", got)
	}
	if _, _, err := engine.RestoreWorkspaceQuarantinedWorktree(ctx, ownID); !errors.Is(err, ErrQuarantineRestoreUnsupported) {
		t.Fatalf("healthy item Host restore: %v, want ErrQuarantineRestoreUnsupported", err)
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
	if item, err := engine.InspectWorkspaceQuarantinedWorktree(ctx, id); err != nil || item.OriginalPath != identity.Path {
		t.Fatalf("Host inspect after the directory is private again: %+v %v", item, err)
	}
	if _, _, err := engine.RestoreWorkspaceQuarantinedWorktree(ctx, id); !errors.Is(err, ErrQuarantineRestoreUnsupported) {
		t.Fatalf("Host restore after the directory is private again: %v, want ErrQuarantineRestoreUnsupported", err)
	}
}

// AC04 + Sol Option A: RestoreWorkspaceQuarantinedWorktree refuses pre-effect with zero renames and never deletes control records.
func TestCR19AC04ReplacedControlRecordIsNotEndedByRestore(t *testing.T) {
	engine, _, id, _ := vaultedIgnored(t)
	record := filepath.Join(engine.quarantineMetaDir(), id+".json")
	original := readFile(t, record)
	renameCalls := 0
	engine.renameAtNoReplaceFn = func(fromFD int, fromName string, toFD int, toName, fromPath, toPath string) error {
		renameCalls++
		return renameAtNoReplace(fromFD, fromName, toFD, toName, fromPath, toPath)
	}
	_, _, err := engine.RestoreWorkspaceQuarantinedWorktree(context.Background(), id)
	engine.renameAtNoReplaceFn = nil
	if !errors.Is(err, ErrQuarantineRestoreUnsupported) || renameCalls != 0 {
		t.Fatalf("restore: err=%v renameCalls=%d", err, renameCalls)
	}
	if got := readFile(t, record); got != original {
		t.Fatalf("control record altered after refused restore: %q", got)
	}
}
