package runtime

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestCR19ProcessHelper is the real OS subprocess entrypoint used by Workpack C tests to
// exercise genuine cross-process open FDs, live cwds inside a checkout, and real SIGKILL
// interruption during quarantine and vault staging.
func TestCR19ProcessHelper(t *testing.T) {
	mode := os.Getenv("LC_CR19_HELPER")
	if mode == "" {
		return
	}
	reader := bufio.NewReader(os.Stdin)
	writeLine := func(line string) {
		_, _ = fmt.Fprintln(os.Stdout, line)
	}
	waitCmd := func(want string) {
		line, err := reader.ReadString('\n')
		if err != nil {
			os.Exit(2)
		}
		if strings.TrimSpace(line) != want {
			os.Exit(3)
		}
	}

	switch mode {
	case "fd_writer":
		target := os.Getenv("LC_CR19_TARGET")
		payload := os.Getenv("LC_CR19_PAYLOAD")
		f, err := os.OpenFile(target, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o600)
		if err != nil {
			fmt.Fprintf(os.Stderr, "open target: %v\n", err)
			os.Exit(10)
		}
		defer f.Close()
		writeLine("READY")
		waitCmd("WRITE")
		if _, err := f.WriteString(payload); err != nil {
			fmt.Fprintf(os.Stderr, "write target: %v\n", err)
			os.Exit(11)
		}
		if err := f.Sync(); err != nil {
			fmt.Fprintf(os.Stderr, "sync target: %v\n", err)
			os.Exit(12)
		}
		writeLine("WRITTEN")
		os.Exit(0)

	case "cwd_writer":
		rel := os.Getenv("LC_CR19_REL")
		payload := os.Getenv("LC_CR19_PAYLOAD")
		writeLine("READY")
		waitCmd("WRITE")
		f, err := os.OpenFile(rel, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			fmt.Fprintf(os.Stderr, "create relative %s: %v\n", rel, err)
			os.Exit(20)
		}
		if _, err := f.WriteString(payload); err != nil {
			_ = f.Close()
			fmt.Fprintf(os.Stderr, "write relative: %v\n", err)
			os.Exit(21)
		}
		_ = f.Sync()
		_ = f.Close()
		writeLine("WRITTEN")
		os.Exit(0)

	case "sigkill_cleanup":
		root := os.Getenv("LC_CR19_ROOT")
		sessionID := os.Getenv("LC_CR19_SESSION")
		head := os.Getenv("LC_CR19_HEAD")
		digest := os.Getenv("LC_CR19_DIGEST")
		stage := os.Getenv("LC_CR19_STAGE")
		engine, err := Open(Options{Workspace: root, Budget: Budget{MaxAgents: 8}})
		if err != nil {
			fmt.Fprintf(os.Stderr, "open engine: %v\n", err)
			os.Exit(30)
		}
		blockAtBarrier := func() {
			writeLine("AT_BARRIER")
			// Wait indefinitely until parent sends real SIGKILL.
			_, _ = io.Copy(io.Discard, os.Stdin)
			os.Exit(31)
		}
		switch stage {
		case "before_vault_move":
			engine.testHookBeforeVaultMove = func(_, _ string) { blockAtBarrier() }
		case "after_vault_move":
			engine.testHookAfterVaultMove = func(_ string) { blockAtBarrier() }
		default:
			fmt.Fprintf(os.Stderr, "unknown stage: %s\n", stage)
			os.Exit(32)
		}
		_, _ = engine.DeleteSession(context.Background(), sessionID, WorktreeCleanup{
			KeepBranch: true,
			Expect:     &WorktreeExpectation{Head: head, StatusDigest: digest},
		})
		os.Exit(33)
	}
}

type helperProc struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
}

func startHelperProcess(t *testing.T, dir string, env []string) *helperProc {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestCR19ProcessHelper$")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	p := &helperProc{cmd: cmd, stdin: stdin, stdout: bufio.NewReader(stdoutPipe)}
	t.Cleanup(func() {
		_ = stdin.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	})
	return p
}

func (p *helperProc) waitLine(t *testing.T, want string) {
	t.Helper()
	done := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		line, err := p.stdout.ReadString('\n')
		if err != nil {
			errCh <- err
			return
		}
		done <- strings.TrimSpace(line)
	}()
	select {
	case line := <-done:
		if line != want {
			t.Fatalf("helper line = %q, want %q", line, want)
		}
	case err := <-errCh:
		t.Fatalf("helper exited before %q: %v", want, err)
	case <-time.After(15 * time.Second):
		t.Fatalf("timed out waiting for helper %q", want)
	}
}

func (p *helperProc) send(t *testing.T, line string) {
	t.Helper()
	if _, err := fmt.Fprintln(p.stdin, line); err != nil {
		t.Fatalf("send %q to helper: %v", line, err)
	}
}

// Workpack C (1): A real external OS process holding an already-open writable FD into the
// checkout writes AFTER verifyQuarantine.
//   - If it writes before vault commit, post-move witness verification catches it, rolls the
//     checkout back to its bound path, and refuses cleanup with ErrWorktreeChanged.
//   - If it writes after detach into the vault, the bytes land intact in the vault, Inspect
//     marks the entry drifted, maintenance NEVER deletes it even past the reminder age, purge is
//     refused for every item, and RestoreQuarantinedWorktree recovers every byte.
func TestCR19RealProcessOpenFDWriteAfterVerifyQuarantineIsCaughtAndPreserved(t *testing.T) {
	t.Run("write_before_vault_commit_rolls_back", func(t *testing.T) {
		for _, entry := range cleanupEntries {
			t.Run(entry.name, func(t *testing.T) {
				engine, root, handle, identity := ignoredWorktree(t)
				target := filepath.Join(identity.Path, ".env")
				proc := startHelperProcess(t, root, []string{
					"LC_CR19_HELPER=fd_writer",
					"LC_CR19_TARGET=" + target,
					"LC_CR19_PAYLOAD=RESIDUAL_FD_BYTES\n",
				})
				proc.waitLine(t, "READY")

				in := inspect(t, engine, handle.ID)
				engine.testHookAfterVaultMove = func(_ string) {
					proc.send(t, "WRITE")
					proc.waitLine(t, "WRITTEN")
				}
				t.Cleanup(func() { engine.testHookAfterVaultMove = nil })

				_, err := entry.run(engine, handle.ID, confirmed(in))
				refusal(t, err, ErrWorktreeChanged)

				got := readFile(t, target)
				if !strings.Contains(got, "RESIDUAL_FD_BYTES\n") {
					t.Fatalf("late open-FD write was lost: got %q", got)
				}
				if !branchExists(root, identity.Branch) {
					t.Fatal("refused cleanup deleted branch")
				}
			})
		}
	})

	t.Run("write_after_detach_preserved_in_vault_and_never_auto_gc", func(t *testing.T) {
		now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
		engine, root, handle, identity := ignoredWorktree(t)
		engine.quarantineVault = QuarantineVaultConfig{
			Retention: 24 * time.Hour,
			Now:       func() time.Time { return now },
		}
		target := filepath.Join(identity.Path, ".env")
		proc := startHelperProcess(t, root, []string{
			"LC_CR19_HELPER=fd_writer",
			"LC_CR19_TARGET=" + target,
			"LC_CR19_PAYLOAD=POST_DETACH_FD_BYTES\n",
		})
		proc.waitLine(t, "READY")

		in := inspect(t, engine, handle.ID)
		res, err := engine.DeleteSession(context.Background(), handle.ID, confirmed(in))
		if err != nil {
			t.Fatalf("confirmed KeepBranch delete failed: %v", err)
		}
		if !res.Worktree.Quarantined || res.Worktree.QuarantineID == "" {
			t.Fatalf("expected checkout to be retained in recoverable quarantine vault: %+v", res.Worktree)
		}
		qid := res.Worktree.QuarantineID

		// External process writes through its open FD AFTER DeleteSession returned!
		proc.send(t, "WRITE")
		proc.waitLine(t, "WRITTEN")

		ctx := context.Background()
		meta, err := engine.InspectQuarantinedWorktree(ctx, qid)
		if err != nil {
			t.Fatal(err)
		}
		if meta.State != QuarantineStateDrifted || meta.CurrentWitness == meta.TreeWitnessDigest {
			t.Fatalf("late FD write into vault was not detected as drifted: %+v", meta)
		}

		// Advance clock well past the reminder age: maintenance reports, never deletes.
		now = now.Add(30 * 24 * time.Hour)
		pruneRes, err := engine.PruneQuarantinedWorktrees(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(pruneRes.Reclaimed) != 0 || !slices.Contains(pruneRes.Drifted, qid) || !slices.Contains(pruneRes.Due, qid) {
			t.Fatalf("maintenance must keep and report the drifted entry: %+v", pruneRes)
		}

		// Purge is refused whatever witness is supplied (DT04-CR-19 D3).
		for _, w := range []string{meta.TreeWitnessDigest, meta.CurrentWitness} {
			if err := engine.PurgeQuarantinedWorktree(ctx, qid, w); !errors.Is(err, ErrQuarantinePurgeRefused) {
				t.Fatalf("purge must be refused, got %v", err)
			}
		}

		// Restore recovers every byte written by the external process!
		restoreDir := filepath.Join(filepath.Dir(identity.Path), "restored-fd")
		restored, err := engine.RestoreQuarantinedWorktree(ctx, qid, restoreDir)
		if err != nil || restored != restoreDir {
			t.Fatalf("RestoreQuarantinedWorktree: restored=%q err=%v", restored, err)
		}
		got := readFile(t, filepath.Join(restoreDir, ".env"))
		if !strings.Contains(got, "POST_DETACH_FD_BYTES\n") {
			t.Fatalf("restored vault checkout missed post-detach FD bytes: %q", got)
		}
	})
}

// Workpack C (2): A real external OS process with cwd inside the checkout creates a new file
// after verifyQuarantine (both before vault commit and after detach).
func TestCR19RealProcessCWDCreateFileAfterVerifyQuarantineIsCaughtAndPreserved(t *testing.T) {
	t.Run("cwd_create_before_vault_commit_rolls_back", func(t *testing.T) {
		engine, _, handle, identity := ignoredWorktree(t)
		proc := startHelperProcess(t, identity.Path, []string{
			"LC_CR19_HELPER=cwd_writer",
			"LC_CR19_REL=from_cwd.txt",
			"LC_CR19_PAYLOAD=CWD_BEFORE_COMMIT\n",
		})
		proc.waitLine(t, "READY")

		in := inspect(t, engine, handle.ID)
		engine.testHookAfterVaultMove = func(_ string) {
			proc.send(t, "WRITE")
			proc.waitLine(t, "WRITTEN")
		}
		t.Cleanup(func() { engine.testHookAfterVaultMove = nil })

		_, err := engine.DeleteSession(context.Background(), handle.ID, confirmed(in))
		refusal(t, err, ErrWorktreeChanged)
		if got := readFile(t, filepath.Join(identity.Path, "from_cwd.txt")); got != "CWD_BEFORE_COMMIT\n" {
			t.Fatalf("late cwd-created file lost: %q", got)
		}
	})

	t.Run("cwd_create_after_detach_preserved_in_vault_and_recoverable", func(t *testing.T) {
		now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
		engine, _, handle, identity := ignoredWorktree(t)
		engine.quarantineVault = QuarantineVaultConfig{
			Retention: 24 * time.Hour,
			Now:       func() time.Time { return now },
		}
		proc := startHelperProcess(t, identity.Path, []string{
			"LC_CR19_HELPER=cwd_writer",
			"LC_CR19_REL=after_detach_cwd.txt",
			"LC_CR19_PAYLOAD=CWD_AFTER_DETACH\n",
		})
		proc.waitLine(t, "READY")

		in := inspect(t, engine, handle.ID)
		res, err := engine.RemoveSessionWorktree(context.Background(), handle.ID, confirmed(in))
		if err != nil || !res.Quarantined || res.QuarantineID == "" {
			t.Fatalf("confirmed remove failed: %+v %v", res, err)
		}
		proc.send(t, "WRITE")
		proc.waitLine(t, "WRITTEN")

		ctx := context.Background()
		now = now.Add(30 * 24 * time.Hour)
		pruneRes, err := engine.PruneQuarantinedWorktrees(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(pruneRes.Reclaimed) != 0 || !slices.Contains(pruneRes.Drifted, res.QuarantineID) {
			t.Fatalf("maintenance must preserve the cwd-drifted vault entry: %+v", pruneRes)
		}
		restoreDir := filepath.Join(filepath.Dir(identity.Path), "restored-cwd")
		if _, err := engine.RestoreQuarantinedWorktree(ctx, res.QuarantineID, restoreDir); err != nil {
			t.Fatal(err)
		}
		if got := readFile(t, filepath.Join(restoreDir, "after_detach_cwd.txt")); got != "CWD_AFTER_DETACH\n" {
			t.Fatalf("restored cwd-created file mismatch: %q", got)
		}
	})
}

// Workpack C (3): Deterministic target drift at service stop (LSP/MCP stop) and during job drain.
func TestCR19DeterministicDriftAtJobDrainAndServiceStop(t *testing.T) {
	t.Run("drift_at_lsp_mcp_stop_boundary", func(t *testing.T) {
		engine, _, handle, identity := ignoredWorktree(t)
		in := inspect(t, engine, handle.ID)
		engine.testHookAfterStopServices = func(path string) {
			if err := os.WriteFile(filepath.Join(path, ".env"), []byte("TOKEN=edited_after_stop\n"), 0o600); err != nil {
				t.Errorf("mutate at service stop: %v", err)
			}
		}
		t.Cleanup(func() { engine.testHookAfterStopServices = nil })

		_, err := engine.DeleteSession(context.Background(), handle.ID, confirmed(in))
		refusal(t, err, ErrWorktreeChanged)
		if got := readFile(t, filepath.Join(identity.Path, ".env")); got != "TOKEN=edited_after_stop\n" {
			t.Fatalf("post-stop edit lost: %q", got)
		}
	})

	t.Run("drift_during_job_drain_under_bare_default", func(t *testing.T) {
		engine, root := worktreeEngine(t)
		handle, identity := attachedSession(t, engine, "default drain drift")
		ctx := context.Background()
		lock, err := engine.acquireRun(ctx, handle.ID)
		if err != nil {
			t.Fatal(err)
		}
		defer lock.Release()
		// Even under bare Default (no Expect/Discard), if the checkout drifts during drain
		// (for instance a clean commit that was already applied or a file edit), replan must catch it.
		_, lease, err := engine.cleanupOwnedWorktree(ctx, handle.ID, WorktreeCleanup{}, func(prepare func(context.Context) error, worktree func(context.Context) error) error {
			if err := prepare(ctx); err != nil {
				return err
			}
			// Advance main and worktree to a brand-new commit during drain so UnappliedCommits stays empty,
			// proving inspectionDrifted itself catches HEAD/digest drift even when safe-default checks pass.
			commitIn(t, identity.Path, "during-drain.txt", "drain commit\n")
			gitIn(t, root, "merge", "--ff-only", identity.Branch)
			return worktree(ctx)
		}, nil)
		if lease != nil {
			_ = lease.Release()
		}
		refusal(t, err, ErrWorktreeChanged)
		if got := readFile(t, filepath.Join(identity.Path, "during-drain.txt")); got != "drain commit\n" {
			t.Fatalf("drain commit checkout lost: %q", got)
		}
	})
}

// Workpack C (4): Real OS process SIGKILL during quarantine move and during vault staging.
// Restart recovery moves the checkout cleanly back to its bound path without deleting anything
// and without replaying the dead process's confirmation.
func TestCR19RealProcessSIGKILLDuringQuarantineAndVaultStagingRecoversWithoutReplay(t *testing.T) {
	for _, stage := range []string{"before_vault_move", "after_vault_move"} {
		t.Run(stage, func(t *testing.T) {
			engine, root, handle, identity := ignoredWorktree(t)
			in := inspect(t, engine, handle.ID)
			// Close parent engine before spawning child so locks/DB are cleanly owned by child.
			engine.Close()

			proc := startHelperProcess(t, root, []string{
				"LC_CR19_HELPER=sigkill_cleanup",
				"LC_CR19_ROOT=" + root,
				"LC_CR19_SESSION=" + handle.ID,
				"LC_CR19_HEAD=" + in.Head,
				"LC_CR19_DIGEST=" + in.StatusDigest,
				"LC_CR19_STAGE=" + stage,
			})
			proc.waitLine(t, "AT_BARRIER")

			// Real OS SIGKILL!
			if err := proc.cmd.Process.Kill(); err != nil {
				t.Fatalf("SIGKILL helper: %v", err)
			}
			_ = proc.cmd.Wait()

			// Bound path must currently be absent (interrupted mid-quarantine/mid-staging).
			if _, err := os.Lstat(identity.Path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("expected bound path absent after SIGKILL at %s, got err=%v", stage, err)
			}

			// Reopen fresh engine: recovery returns the checkout to its bound path, refuses bare
			// KeepBranch with ErrWorktreeIgnored (never replays the dead process's Expect!), and keeps .env!
			reopened, err := Open(Options{Workspace: root, Budget: Budget{MaxAgents: 8}})
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()

			_, err = reopened.RemoveSessionWorktree(context.Background(), handle.ID, WorktreeCleanup{KeepBranch: true})
			refusal(t, err, ErrWorktreeIgnored)

			if got := readFile(t, filepath.Join(identity.Path, ".env")); got != "TOKEN=local\n" {
				t.Fatalf("recovery after SIGKILL at %s lost .env: %q", stage, got)
			}
			if !branchExists(root, identity.Branch) {
				t.Fatalf("recovery after SIGKILL at %s lost branch", stage)
			}
		})
	}
}

// Workpack C (5): Recovery and vault restore NEVER overwrite or nest into a recreated original path. A restore
// without a destination falls back to a recovery directory; an explicit occupied destination is refused.
func TestCR19RecoveryNeverOverwritesRecreatedOriginalPath(t *testing.T) {
	engine, _, handle, identity := ignoredWorktree(t)
	in := inspect(t, engine, handle.ID)
	res, err := engine.DeleteSession(context.Background(), handle.ID, confirmed(in))
	if err != nil || !res.Worktree.Quarantined {
		t.Fatalf("delete into vault: %+v %v", res, err)
	}

	// Recreate the original path with brand-new user work.
	if err := os.MkdirAll(identity.Path, 0o755); err != nil {
		t.Fatal(err)
	}
	recreatedFile := filepath.Join(identity.Path, "fresh.txt")
	if err := os.WriteFile(recreatedFile, []byte("NEW_USER_WORK\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	if _, err := engine.RestoreQuarantinedWorktree(ctx, res.Worktree.QuarantineID, identity.Path); !errors.Is(err, ErrQuarantineRestoreConflict) {
		t.Fatalf("restore onto the recreated original path: %v, want ErrQuarantineRestoreConflict", err)
	}
	restored, err := engine.RestoreQuarantinedWorktree(ctx, res.Worktree.QuarantineID, "")
	if err != nil || filepath.Base(restored) != quarantineRecoveredPrefix+res.Worktree.QuarantineID {
		t.Fatalf("restore without a destination: %q %v, want the recovery directory", restored, err)
	}
	if got := readFile(t, recreatedFile); got != "NEW_USER_WORK\n" {
		t.Fatalf("recreated original path was altered: %q", got)
	}
	if got := readFile(t, filepath.Join(restored, ".env")); got != "TOKEN=local\n" {
		t.Fatalf("restored checkout lost .env: %q", got)
	}
}

// Workpack C (6): configurable admission limits (MaxEntries & MaxBytes) fail closed with ErrQuarantineVaultFull;
// age never frees capacity; a non-destructive restore does; purge is refused.
func TestCR19QuarantineVaultBoundsRestoreFreesCapacityPurgeRefused(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	engine, _ := worktreeEngine(t)
	engine.quarantineVault = QuarantineVaultConfig{
		MaxEntries: 2,
		MaxBytes:   1 << 20,
		Retention:  24 * time.Hour,
		Now:        func() time.Time { return now },
	}
	ctx := context.Background()

	h1, _ := attachedSession(t, engine, "vault 1")
	r1, err := engine.DeleteSession(ctx, h1.ID, WorktreeCleanup{})
	if err != nil || !r1.Worktree.Quarantined {
		t.Fatalf("quarantine #1 failed: %+v %v", r1, err)
	}
	h2, _ := attachedSession(t, engine, "vault 2")
	r2, err := engine.DeleteSession(ctx, h2.ID, WorktreeCleanup{})
	if err != nil || !r2.Worktree.Quarantined {
		t.Fatalf("quarantine #2 failed: %+v %v", r2, err)
	}

	// The vault is full: the 3rd cleanup fails closed and checkout #3 stays at its bound path.
	h3, id3 := attachedSession(t, engine, "vault 3")
	_, err = engine.DeleteSession(ctx, h3.ID, WorktreeCleanup{})
	refusal(t, err, ErrQuarantineVaultFull)
	if _, statErr := os.Stat(id3.Path); statErr != nil {
		t.Fatalf("vault-full refusal did not keep checkout #3: %v", statErr)
	}

	// Age is a reminder, not a deletion: past the reminder age the vault is still full.
	now = now.Add(48 * time.Hour)
	_, err = engine.DeleteSession(ctx, h3.ID, WorktreeCleanup{})
	refusal(t, err, ErrQuarantineVaultFull)
	rep, err := engine.QuarantineVault(ctx)
	if err != nil || rep.Usage.Entries != 2 || rep.Usage.DispositionDue != 2 {
		t.Fatalf("vault report: %+v %v", rep.Usage, err)
	}

	// Purge is refused; the user's disposition is a restore, which frees the slot.
	if err := engine.PurgeQuarantinedWorktree(ctx, r2.Worktree.QuarantineID, ""); !errors.Is(err, ErrQuarantinePurgeRefused) {
		t.Fatalf("purge: %v, want ErrQuarantinePurgeRefused", err)
	}
	if _, err := engine.RestoreQuarantinedWorktree(ctx, r2.Worktree.QuarantineID, ""); err != nil {
		t.Fatalf("restore #2: %v", err)
	}
	r3, err := engine.DeleteSession(ctx, h3.ID, WorktreeCleanup{})
	if err != nil || !r3.Worktree.Quarantined {
		t.Fatalf("cleanup #3 after restore failed: %+v %v", r3, err)
	}
	list, err := engine.ListQuarantinedWorktrees(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("expected entries #1 and #3, got %+v %v", list, err)
	}

	// MaxBytes bound: a tiny MaxBytes makes any non-empty checkout fail closed.
	engine.quarantineVault.MaxEntries = 10
	engine.quarantineVault.MaxBytes = 1
	h4, id4 := attachedSession(t, engine, "vault bytes bound")
	_, err = engine.DeleteSession(ctx, h4.ID, WorktreeCleanup{})
	refusal(t, err, ErrQuarantineVaultFull)
	if _, statErr := os.Stat(id4.Path); statErr != nil {
		t.Fatalf("MaxBytes refusal did not keep checkout #4: %v", statErr)
	}
}
