package runtime

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// DT04-CR-19: a destructive cleanup of an owner checkout acts only on the state that was inspected and, where it
// deletes what Git cannot restore, confirmed. Every case runs against real git repositories, on both entry points.

type cleanupEntry struct {
	name string
	run  func(*Engine, string, WorktreeCleanup) (WorktreeCleanupResult, error)
}

var cleanupEntries = []cleanupEntry{
	{"remove", func(e *Engine, id string, opts WorktreeCleanup) (WorktreeCleanupResult, error) {
		return e.RemoveSessionWorktree(context.Background(), id, opts)
	}},
	{"delete", func(e *Engine, id string, opts WorktreeCleanup) (WorktreeCleanupResult, error) {
		r, err := e.DeleteSession(context.Background(), id, opts)
		return r.Worktree, err
	}},
}

func inspect(t *testing.T, e *Engine, id string) WorktreeInspection {
	t.Helper()
	in, err := e.InspectSessionWorktree(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return in
}

func confirmed(in WorktreeInspection) WorktreeCleanup {
	return WorktreeCleanup{KeepBranch: true, Expect: &WorktreeExpectation{Head: in.Head, StatusDigest: in.StatusDigest}}
}

func discardOf(in WorktreeInspection) WorktreeCleanup {
	return WorktreeCleanup{Discard: &WorktreeDiscard{ExpectHead: in.Head, ExpectStatusDigest: in.StatusDigest}}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("protected file is gone: %v", err)
	}
	return string(raw)
}

func withQuarantineHook(t *testing.T, hook func(path, quarantine string)) {
	t.Helper()
	testHookQuarantined = hook
	t.Cleanup(func() { testHookQuarantined = nil })
}

// CR19-AC01, AC20: the reproduced loss. The user saw no ignored entries and chose KeepBranch; a .env written after
// that check is refused and kept, on both entry points, with the frozen request shape (no confirmation field).
func TestCR19BareKeepBranchNeverDeletesIgnoredEntries(t *testing.T) {
	for _, entry := range cleanupEntries {
		t.Run(entry.name, func(t *testing.T) {
			engine, root := worktreeEngine(t)
			commitIn(t, root, ".gitignore", ".env\n")
			handle, identity := attachedSession(t, engine, "keep branch window")
			commitIn(t, identity.Path, "feature.txt", "feature\n")
			if in := inspect(t, engine, handle.ID); len(in.IgnoredFiles) != 0 {
				t.Fatalf("the user's view should show no ignored entries: %+v", in)
			}
			env := filepath.Join(identity.Path, ".env")
			if err := os.WriteFile(env, []byte("TOKEN=written-after-the-check\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := entry.run(engine, handle.ID, WorktreeCleanup{KeepBranch: true})
			r := refusal(t, err, ErrWorktreeIgnored)
			if !slices.Equal(r.Inspection.IgnoredFiles, []string{".env"}) {
				t.Fatalf("refusal must name what would be lost: %v", r.Inspection.IgnoredFiles)
			}
			if readFile(t, env) != "TOKEN=written-after-the-check\n" || boundKind(t, engine, handle.ID) != RuntimeWorktree || !branchExists(root, identity.Branch) {
				t.Fatal("a refused KeepBranch changed the checkout, the binding or the branch")
			}
		})
	}
}

// CR19-AC12, AC19: a KeepBranch confirmed against the inspected checkout removes it, keeps the branch, and reports
// exactly the ignored entries it deleted.
func TestCR19ConfirmedKeepBranchRemovesTheConfirmedCheckout(t *testing.T) {
	for _, entry := range cleanupEntries {
		t.Run(entry.name, func(t *testing.T) {
			engine, root, handle, identity := ignoredWorktree(t)
			commitIn(t, identity.Path, "feature.txt", "feature\n")
			head := gitIn(t, identity.Path, "rev-parse", "HEAD")
			result, err := entry.run(engine, handle.ID, confirmed(inspect(t, engine, handle.ID)))
			if err != nil || !result.DirectoryRemoved || result.BranchDeleted || !result.BranchKept || result.Discarded {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			if !slices.Equal(result.IgnoredFiles, []string{".env", "node_modules/"}) || !slices.Equal(result.Commits, []string{head}) {
				t.Fatalf("the result must state what was deleted and kept: %+v", result)
			}
			if pathExists(identity.Path) || gitIn(t, root, "rev-parse", identity.Branch) != head {
				t.Fatal("KeepBranch must remove the directory and keep the branch at its tip")
			}
			if out := gitIn(t, root, "worktree", "list", "--porcelain"); strings.Contains(out, quarantinePrefix) || strings.Contains(out, identity.Path) {
				t.Fatalf("registration left behind:\n%s", out)
			}
		})
	}
}

// CR19-AC01, AC02, AC03, AC10: each change after the confirmation makes it stale, the checkout stays whole.
func TestCR19ConfirmationsGoStaleOnEveryProtectedChange(t *testing.T) {
	changes := []struct {
		name   string
		change func(t *testing.T, dir string)
	}{
		{"new ignored file", func(t *testing.T, dir string) {
			if err := os.WriteFile(filepath.Join(dir, ".env.local"), []byte("x\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"new file inside an ignored directory", func(t *testing.T, dir string) {
			if err := os.WriteFile(filepath.Join(dir, "node_modules", "pkg", "late.js"), []byte("late\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{"same-size rewrite inside an ignored directory with the mtime restored", func(t *testing.T, dir string) {
			path := filepath.Join(dir, "node_modules", "pkg", "index.js")
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			time.Sleep(10 * time.Millisecond)
			if err := os.WriteFile(path, []byte("y\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
				t.Fatal(err)
			}
		}},
		{"HEAD moves", func(t *testing.T, dir string) {
			commitIn(t, dir, "late.txt", "late commit\n")
		}},
	}
	for _, c := range changes {
		t.Run(c.name, func(t *testing.T) {
			engine, root, handle, identity := ignoredWorktree(t)
			in := inspect(t, engine, handle.ID)
			c.change(t, identity.Path)
			_, err := engine.DeleteSession(context.Background(), handle.ID, confirmed(in))
			refusal(t, err, ErrWorktreeChanged)
			_, err = engine.RemoveSessionWorktree(context.Background(), handle.ID, discardOf(in))
			refusal(t, err, ErrDiscardStale)
			if readFile(t, filepath.Join(identity.Path, ".env")) != "TOKEN=local\n" || !branchExists(root, identity.Branch) || boundKind(t, engine, handle.ID) != RuntimeWorktree {
				t.Fatal("a stale confirmation destroyed state")
			}
		})
	}
}

// CR19-AC04: a link at the bound path is not the checkout. Nothing is followed or deleted through it.
func TestCR19LinkAtTheBoundPathIsNotTheCheckout(t *testing.T) {
	engine, root, handle, identity := ignoredWorktree(t)
	in := inspect(t, engine, handle.ID)
	elsewhere := filepath.Join(t.TempDir(), "real")
	if err := os.Rename(identity.Path, elsewhere); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, identity.Path); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.InspectSessionWorktree(context.Background(), handle.ID); err == nil {
		t.Fatal("a linked bound path must not inspect as a checkout")
	}
	for _, opts := range []WorktreeCleanup{{}, {KeepBranch: true}, confirmed(in), discardOf(in)} {
		for _, entry := range cleanupEntries {
			if result, err := entry.run(engine, handle.ID, opts); err == nil {
				t.Fatalf("%s %+v through a link: result=%+v", entry.name, opts, result)
			}
		}
	}
	if readFile(t, filepath.Join(elsewhere, ".env")) != "TOKEN=local\n" || !branchExists(root, identity.Branch) {
		t.Fatal("the link target was touched")
	}
	if info, err := os.Lstat(identity.Path); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the link itself was changed: %v", err)
	}
}

// CR19-AC04, AC05: a checkout replaced by an identical-looking copy is another checkout; the old confirmation does not
// reach it.
func TestCR19ReplacedCheckoutDoesNotInheritTheConfirmation(t *testing.T) {
	engine, _, handle, identity := ignoredWorktree(t)
	in := inspect(t, engine, handle.ID)
	original := filepath.Join(filepath.Dir(identity.Path), "moved-original")
	if err := os.Rename(identity.Path, original); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("cp", "-Rp", original, identity.Path).CombinedOutput(); err != nil {
		t.Fatalf("cp: %v: %s", err, out)
	}
	_, err := engine.DeleteSession(context.Background(), handle.ID, discardOf(in))
	refusal(t, err, ErrDiscardStale)
	if readFile(t, filepath.Join(identity.Path, ".env")) != "TOKEN=local\n" || readFile(t, filepath.Join(original, ".env")) != "TOKEN=local\n" {
		t.Fatal("a confirmation of the replaced checkout destroyed a copy")
	}
}

// CR19-AC07: a write that lands between the last check under the lease and the removal is caught in quarantine;
// the checkout goes back to its path with the write.
func TestCR19WriteBeforeRemovalIsCaughtInQuarantine(t *testing.T) {
	for _, mode := range []string{"default", "keep branch", "confirmed keep branch", "discard"} {
		t.Run(mode, func(t *testing.T) {
			engine, root, handle, identity := ignoredWorktree(t)
			if mode == "default" || mode == "keep branch" {
				for _, name := range []string{".env", "node_modules"} {
					if err := os.RemoveAll(filepath.Join(identity.Path, name)); err != nil {
						t.Fatal(err)
					}
				}
			}
			in := inspect(t, engine, handle.ID)
			opts := map[string]WorktreeCleanup{"default": {}, "keep branch": {KeepBranch: true}, "confirmed keep branch": confirmed(in), "discard": discardOf(in)}[mode]
			want := map[string]error{"discard": ErrDiscardStale}[mode]
			if want == nil {
				want = ErrWorktreeChanged
			}
			withQuarantineHook(t, func(path, quarantine string) {
				if pathExists(path) {
					t.Error("the bound path still resolves to the checkout in quarantine")
				}
				if err := os.WriteFile(filepath.Join(quarantine, ".env"), []byte("TOKEN=late\n"), 0o600); err != nil {
					t.Error(err)
				}
			})
			_, err := engine.DeleteSession(context.Background(), handle.ID, opts)
			refusal(t, err, want)
			if readFile(t, filepath.Join(identity.Path, ".env")) != "TOKEN=late\n" || !branchExists(root, identity.Branch) || boundKind(t, engine, handle.ID) != RuntimeWorktree {
				t.Fatal("the late write was lost or the checkout was not restored")
			}
			if out := gitIn(t, root, "worktree", "list", "--porcelain"); strings.Contains(out, quarantinePrefix) {
				t.Fatalf("the restored checkout is still registered in quarantine:\n%s", out)
			}
		})
	}
}

// CR19-AC07: a writer that recreates the bound path while the checkout is quarantined keeps its files; when the
// checkout also changed it stays in quarantine instead of being nested or overwritten.
func TestCR19RecreatedPathIsNeverOverwritten(t *testing.T) {
	t.Run("checkout unchanged", func(t *testing.T) {
		engine, _ := worktreeEngine(t)
		handle, identity := attachedSession(t, engine, "recreated")
		withQuarantineHook(t, func(path, _ string) {
			if err := os.MkdirAll(path, 0o755); err != nil {
				t.Error(err)
			}
			if err := os.WriteFile(filepath.Join(path, "editor-save.txt"), []byte("saved\n"), 0o644); err != nil {
				t.Error(err)
			}
		})
		result, err := engine.DeleteSession(context.Background(), handle.ID, WorktreeCleanup{})
		if err != nil || !result.Worktree.DirectoryRemoved {
			t.Fatalf("result=%+v err=%v", result, err)
		}
		if readFile(t, filepath.Join(identity.Path, "editor-save.txt")) != "saved\n" {
			t.Fatal("the recreated path lost the writer's file")
		}
	})
	t.Run("checkout changed", func(t *testing.T) {
		engine, root := worktreeEngine(t)
		handle, identity := attachedSession(t, engine, "recreated and changed")
		var kept string
		withQuarantineHook(t, func(path, quarantine string) {
			kept = quarantine
			if err := os.WriteFile(filepath.Join(quarantine, "late.txt"), []byte("late\n"), 0o644); err != nil {
				t.Error(err)
			}
			if err := os.MkdirAll(path, 0o755); err != nil {
				t.Error(err)
			}
		})
		_, err := engine.DeleteSession(context.Background(), handle.ID, WorktreeCleanup{})
		if !errors.Is(err, ErrWorktreeChanged) || !errors.Is(err, ErrWorktreeOwnership) {
			t.Fatalf("err=%v, want the change and the kept quarantine", err)
		}
		testHookQuarantined = nil
		if readFile(t, filepath.Join(kept, "late.txt")) != "late\n" || !branchExists(root, identity.Branch) {
			t.Fatal("the quarantined checkout was not kept")
		}
		if _, err := engine.DeleteSession(context.Background(), handle.ID, WorktreeCleanup{}); !errors.Is(err, ErrWorktreeOwnership) {
			t.Fatalf("a retry must refuse while the path is occupied: %v", err)
		}
		if readFile(t, filepath.Join(kept, "late.txt")) != "late\n" {
			t.Fatal("the retry touched the quarantined checkout")
		}
	})
}

// CR19-AC18: a cleanup that died with the checkout in quarantine is recovered before anything else, and the matrix
// then applies to the recovered checkout.
func TestCR19InterruptedQuarantineIsRecovered(t *testing.T) {
	engine, root := worktreeEngine(t)
	handle, identity := attachedSession(t, engine, "crashed in quarantine")
	draft := filepath.Join(identity.Path, "draft.txt")
	if err := os.WriteFile(draft, []byte("unsaved\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	quarantine, err := quarantinePath(identity.Path)
	if err != nil {
		t.Fatal(err)
	}
	gitIn(t, root, "worktree", "move", identity.Path, quarantine) // the dead cleanup's first step
	_, err = engine.DeleteSession(context.Background(), handle.ID, WorktreeCleanup{KeepBranch: true})
	refusal(t, err, ErrWorktreeDirty)
	if readFile(t, draft) != "unsaved\n" || pathExists(quarantine) {
		t.Fatal("the checkout was not moved back from quarantine")
	}
}

// CR19-AC09: a branch is deleted only at its inspected tip and never under another checkout.
func TestCR19BranchDeletionIsBoundToTheInspectedTip(t *testing.T) {
	in := WorktreeInspection{Role: WorktreeOwner, Path: "/w/s", Branch: "lc/s", Exists: true, Registered: true, BranchExists: true, Head: "abc", StatusDigest: "d"}
	for _, opts := range []WorktreeCleanup{{}, discardOf(in)} {
		plan, err := planCleanup(in, opts)
		if err != nil || !plan.deleteBranch || plan.expectBranchHead != "abc" {
			t.Fatalf("opts=%+v plan=%+v err=%v", opts, plan, err)
		}
	}

	engine, root := worktreeEngine(t)
	handle, identity := attachedSession(t, engine, "branch checked out elsewhere")
	gitIn(t, root, "worktree", "remove", identity.Path)
	other := filepath.Join(t.TempDir(), "other")
	gitIn(t, root, "worktree", "add", other, identity.Branch)
	_, err := engine.DeleteSession(context.Background(), handle.ID, WorktreeCleanup{})
	if !errors.Is(err, ErrWorktreeBusy) || !branchExists(root, identity.Branch) {
		t.Fatalf("err=%v: a branch checked out elsewhere must be kept", err)
	}
}

// An incomplete inspection binds nothing: no confirmation of it is honoured.
func TestCR19IncompleteInspectionRefusesConfirmations(t *testing.T) {
	base := WorktreeInspection{Role: WorktreeOwner, Exists: true, Registered: true, BranchExists: true, Head: "abc", StatusDigest: "d", IgnoredFiles: []string{".env"}}
	unbound := base
	unbound.Unverifiable = "too many entries"
	truncated := base
	truncated.IgnoredTruncated = true
	for _, in := range []WorktreeInspection{unbound, truncated} {
		for _, opts := range []WorktreeCleanup{discardOf(in), confirmed(in)} {
			_, err := planCleanup(in, opts)
			refusal(t, err, ErrWorktreeUnbindable)
		}
		_, err := planCleanup(in, WorktreeCleanup{KeepBranch: true})
		refusal(t, err, ErrWorktreeIgnored)
	}
	if _, err := planCleanup(base, WorktreeCleanup{Expect: &WorktreeExpectation{Head: "abc", StatusDigest: "d"}}); err == nil {
		t.Fatal("Expect without KeepBranch must be rejected")
	}
}

// CR19-AC05: an owner confirmation does not survive a change of role. A `git switch` in the checkout makes the binding
// uncertain; the confirmation given for the owner checkout is refused on both entry points, the session and checkout
// stay, and nothing is unbound.
func TestCR19OwnerConfirmationIsRefusedAfterTheRoleChanges(t *testing.T) {
	for _, entry := range cleanupEntries {
		for _, mode := range []string{"keep-branch", "discard"} {
			t.Run(entry.name+"/"+mode, func(t *testing.T) {
				engine, root, handle, identity := ignoredWorktree(t)
				in := inspect(t, engine, handle.ID)
				opts := confirmed(in)
				if mode == "discard" {
					opts = discardOf(in)
				}
				gitIn(t, identity.Path, "switch", "-q", "-c", "elsewhere")
				if now := inspect(t, engine, handle.ID); now.Role != WorktreeUncertain {
					t.Fatalf("role after the switch: %+v", now)
				}
				_, err := entry.run(engine, handle.ID, opts)
				if err == nil {
					t.Fatal("an owner confirmation was applied to an uncertain binding")
				}
				if mode == "keep-branch" {
					refusal(t, err, ErrWorktreeChanged)
				}
				if now := inspect(t, engine, handle.ID); now.Role != WorktreeUncertain || now.Path != identity.Path {
					t.Fatalf("the refused cleanup changed the binding: %+v", now)
				}
				if readFile(t, filepath.Join(identity.Path, ".env")) != "TOKEN=local\n" || !branchExists(root, identity.Branch) {
					t.Fatal("the refused cleanup touched the checkout")
				}
			})
		}
	}
}

// CR19-AC05: borrower and no-worktree bindings refuse any confirmation; without one their legacy actions are unchanged.
func TestCR19ConfirmationNeedsTheOwnerBinding(t *testing.T) {
	owner := WorktreeInspection{Role: WorktreeOwner, Exists: true, Registered: true, BranchExists: true, Head: "abc", StatusDigest: "d"}
	for _, role := range []string{"", WorktreeBorrower, WorktreeUncertain} {
		in := owner
		in.Role = role
		_, err := planCleanup(in, confirmed(owner))
		refusal(t, err, ErrWorktreeChanged)
		if role == "" {
			_, err = planCleanup(in, discardOf(owner))
			refusal(t, err, ErrWorktreeChanged)
		}
	}
	for role, want := range map[string]string{"": "none", WorktreeBorrower: "unbound", WorktreeUncertain: "retained"} {
		in := owner
		in.Role = role
		plan, err := planCleanup(in, WorktreeCleanup{KeepBranch: true})
		if err != nil || plan.result.Action != want || plan.touchesDisk() {
			t.Fatalf("role %q without a confirmation: %+v %v", role, plan.result, err)
		}
	}
}
