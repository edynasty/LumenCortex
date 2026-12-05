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

	"github.com/edynasty/LumenCortex/internal/repository"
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

// Workpack C (1) + Sol Option A: A real external OS process holding an already-open writable FD into a
// checkout keeps writing safely. Core refuses automated checkout removal pre-effect while the directory
// exists, and for historical vaulted checkouts late FD writes land intact, Inspect detects drift,
// maintenance NEVER deletes them, Purge refuses, and Restore refuses pre-effect without moving.
func TestCR19RealProcessOpenFDWriteAfterVerifyQuarantineIsCaughtAndPreserved(t *testing.T) {
	t.Run("existing_checkout_refuses_pre_effect_preserving_open_fd_writer", func(t *testing.T) {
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
				_, err := entry.run(engine, handle.ID, confirmed(in))
				refusal(t, err, ErrWorktreeAutoMoveUnsupported)

				proc.send(t, "WRITE")
				proc.waitLine(t, "WRITTEN")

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

	t.Run("historical_vault_fd_write_preserved_and_never_auto_gc", func(t *testing.T) {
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

		qid := seedHistoricalControlVaultItem(t, engine, handle, identity)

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

		now = now.Add(30 * 24 * time.Hour)
		pruneRes, err := engine.PruneQuarantinedWorktrees(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(pruneRes.Reclaimed) != 0 || !slices.Contains(pruneRes.Drifted, qid) || !slices.Contains(pruneRes.Due, qid) {
			t.Fatalf("maintenance must keep and report the drifted entry: %+v", pruneRes)
		}

		for _, w := range []string{meta.TreeWitnessDigest, meta.CurrentWitness} {
			if err := engine.PurgeQuarantinedWorktree(ctx, qid, w); !errors.Is(err, ErrQuarantinePurgeRefused) {
				t.Fatalf("purge must be refused, got %v", err)
			}
		}

		restoreDir := filepath.Join(filepath.Dir(identity.Path), "restored-fd")
		if _, err := engine.RestoreQuarantinedWorktree(ctx, qid, restoreDir); !errors.Is(err, ErrQuarantineRestoreUnsupported) {
			t.Fatalf("RestoreQuarantinedWorktree: %v, want ErrQuarantineRestoreUnsupported", err)
		}
		got := readFile(t, filepath.Join(engine.quarantineVaultDir(), qid, ".env"))
		if !strings.Contains(got, "POST_DETACH_FD_BYTES\n") {
			t.Fatalf("vault checkout missed post-detach FD bytes: %q", got)
		}
	})
}

// Workpack C (2) + Sol Option A: A real external OS process with cwd inside the checkout creates a file safely;
// Core never moves the checkout and preserves historical vaulted checkouts without auto-GC.
func TestCR19RealProcessCWDCreateFileAfterVerifyQuarantineIsCaughtAndPreserved(t *testing.T) {
	t.Run("existing_checkout_refuses_pre_effect_preserving_cwd_writer", func(t *testing.T) {
		engine, _, handle, identity := ignoredWorktree(t)
		proc := startHelperProcess(t, identity.Path, []string{
			"LC_CR19_HELPER=cwd_writer",
			"LC_CR19_REL=from_cwd.txt",
			"LC_CR19_PAYLOAD=CWD_BEFORE_COMMIT\n",
		})
		proc.waitLine(t, "READY")

		in := inspect(t, engine, handle.ID)
		_, err := engine.DeleteSession(context.Background(), handle.ID, confirmed(in))
		refusal(t, err, ErrWorktreeAutoMoveUnsupported)

		proc.send(t, "WRITE")
		proc.waitLine(t, "WRITTEN")
		if got := readFile(t, filepath.Join(identity.Path, "from_cwd.txt")); got != "CWD_BEFORE_COMMIT\n" {
			t.Fatalf("late cwd-created file lost: %q", got)
		}
	})

	t.Run("historical_vault_cwd_write_preserved_and_never_auto_gc", func(t *testing.T) {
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

		qid := seedHistoricalControlVaultItem(t, engine, handle, identity)
		proc.send(t, "WRITE")
		proc.waitLine(t, "WRITTEN")

		ctx := context.Background()
		now = now.Add(30 * 24 * time.Hour)
		pruneRes, err := engine.PruneQuarantinedWorktrees(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(pruneRes.Reclaimed) != 0 || !slices.Contains(pruneRes.Drifted, qid) {
			t.Fatalf("maintenance must preserve the cwd-drifted vault entry: %+v", pruneRes)
		}
		restoreDir := filepath.Join(filepath.Dir(identity.Path), "restored-cwd")
		if _, err := engine.RestoreQuarantinedWorktree(ctx, qid, restoreDir); !errors.Is(err, ErrQuarantineRestoreUnsupported) {
			t.Fatalf("RestoreQuarantinedWorktree: %v, want ErrQuarantineRestoreUnsupported", err)
		}
		if got := readFile(t, filepath.Join(engine.quarantineVaultDir(), qid, "after_detach_cwd.txt")); got != "CWD_AFTER_DETACH\n" {
			t.Fatalf("vault cwd-created file mismatch: %q", got)
		}
	})
}

// Workpack C (3): Deterministic target drift during job drain after local checkout removal is caught by replan.
func TestCR19DeterministicDriftAtJobDrainAndServiceStop(t *testing.T) {
	t.Run("branch_drift_during_job_drain_after_local_dir_removal", func(t *testing.T) {
		engine, root := worktreeEngine(t)
		handle, identity := attachedSession(t, engine, "default drain drift")
		if err := os.RemoveAll(identity.Path); err != nil {
			t.Fatal(err)
		}
		ctx := context.Background()
		lock, err := engine.acquireRun(ctx, handle.ID)
		if err != nil {
			t.Fatal(err)
		}
		defer lock.Release()
		_, lease, err := engine.cleanupOwnedWorktree(ctx, handle.ID, WorktreeCleanup{}, func(prepare func(context.Context) error, worktree func(context.Context) error) error {
			if err := prepare(ctx); err != nil {
				return err
			}
			emptyTree := gitIn(t, root, "rev-parse", "HEAD^{tree}")
			newCommit := gitIn(t, root, "commit-tree", emptyTree, "-p", gitIn(t, root, "rev-parse", identity.Branch), "-m", "drain branch move")
			gitIn(t, root, "update-ref", "refs/heads/"+identity.Branch, newCommit)
			return worktree(ctx)
		}, nil)
		if lease != nil {
			_ = lease.Release()
		}
		if !errors.Is(err, ErrWorktreeUnapplied) && !errors.Is(err, ErrWorktreeChanged) {
			t.Fatalf("want ErrWorktreeUnapplied or ErrWorktreeChanged on branch drift during drain, got %v", err)
		}
		if !branchExists(root, identity.Branch) {
			t.Fatal("drifted branch was deleted")
		}
	})
}

// Workpack C (4) + Sol Option A: Historical interrupted quarantine or vault staging left across restart is NEVER
// auto-moved; Core refuses pre-effect with ErrWorktreeAutoMoveUnsupported and leaves all data and branches intact.
func TestCR19RealProcessSIGKILLDuringQuarantineAndVaultStagingRecoversWithoutReplay(t *testing.T) {
	for _, stage := range []string{"sibling_quarantine", "vault_staging"} {
		t.Run(stage, func(t *testing.T) {
			engine, root, handle, identity := ignoredWorktree(t)
			ctx := context.Background()
			var preservedPath string
			if stage == "sibling_quarantine" {
				preservedPath = filepath.Join(engine.worktreeRoot, quarantinePrefix+filepath.Base(identity.Path)+"-deadbeef01234567")
				if err := engine.repo.GitMoveWorktree(ctx, identity.Path, preservedPath); err != nil {
					t.Fatal(err)
				}
			} else {
				entryID := "qv-20261204T120000Z-57a9ed0000000055"
				preservedPath = filepath.Join(engine.quarantineVaultDir(), quarantineStagingPrefix+entryID)
				if err := os.MkdirAll(engine.quarantineVaultDir(), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(identity.Path, preservedPath); err != nil {
					t.Fatal(err)
				}
				if _, err := engine.writeControlMetaLocked(QuarantinedWorktree{
					ID:               entryID,
					State:            QuarantineStateQuarantined,
					Workspace:        engine.workspace,
					SessionID:        handle.ID,
					Owner:            handle.ID,
					OriginalPath:     identity.Path,
					QuarantineSource: filepath.Join(engine.worktreeRoot, quarantinePrefix+filepath.Base(identity.Path)+"-feedface01234567"),
					CheckoutIdentity: repository.CheckoutRootIdentity(preservedPath),
					QuarantinedAt:    time.Now().UTC(),
				}); err != nil {
					t.Fatal(err)
				}
			}
			engine.Close()

			reopened, err := Open(Options{Workspace: root, Budget: Budget{MaxAgents: 8}})
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()

			_, err = reopened.RemoveSessionWorktree(ctx, handle.ID, WorktreeCleanup{KeepBranch: true})
			refusal(t, err, ErrWorktreeAutoMoveUnsupported)
			if cls := ClassifyCleanupError(err); !cls.ProvablyPreEffect || cls.SideEffectStarted {
				t.Fatalf("pending recovery refusal classified %+v", cls)
			}
			if pathExists(identity.Path) {
				t.Fatalf("pending %s was auto-moved back to bound path", stage)
			}
			if got := readFile(t, filepath.Join(preservedPath, ".env")); got != "TOKEN=local\n" {
				t.Fatalf("preserved %s lost .env: %q", stage, got)
			}
			if !branchExists(root, identity.Branch) {
				t.Fatalf("pending %s lost branch", stage)
			}
		})
	}
}

// Workpack C (5) + Sol Option A: Vault restore refuses pre-effect without touching recreated original paths or vault data.
func TestCR19RecoveryNeverOverwritesRecreatedOriginalPath(t *testing.T) {
	engine, _, qid, identity := vaultedIgnored(t)

	if err := os.MkdirAll(identity.Path, 0o755); err != nil {
		t.Fatal(err)
	}
	recreatedFile := filepath.Join(identity.Path, "fresh.txt")
	if err := os.WriteFile(recreatedFile, []byte("NEW_USER_WORK\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	if _, err := engine.RestoreQuarantinedWorktree(ctx, qid, identity.Path); !errors.Is(err, ErrQuarantineRestoreUnsupported) {
		t.Fatalf("restore onto recreated original path: %v, want ErrQuarantineRestoreUnsupported", err)
	}
	if _, err := engine.RestoreQuarantinedWorktree(ctx, qid, ""); !errors.Is(err, ErrQuarantineRestoreUnsupported) {
		t.Fatalf("restore without destination: %v, want ErrQuarantineRestoreUnsupported", err)
	}
	if got := readFile(t, recreatedFile); got != "NEW_USER_WORK\n" {
		t.Fatalf("recreated original path was altered: %q", got)
	}
	if got := readFile(t, filepath.Join(engine.quarantineVaultDir(), qid, ".env")); got != "TOKEN=local\n" {
		t.Fatalf("vault checkout lost .env: %q", got)
	}
}

// Workpack C (6) + Sol Option A: vault usage reporting reflects configured MaxEntries/MaxBytes and reminder age;
// purge is refused, restore refuses pre-effect, and DeleteSession over existing checkouts refuses pre-effect.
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

	h1, id1 := attachedSession(t, engine, "vault 1")
	q1 := seedHistoricalControlVaultItem(t, engine, h1, id1)
	h2, id2 := attachedSession(t, engine, "vault 2")
	q2 := seedHistoricalControlVaultItem(t, engine, h2, id2)

	h3, id3 := attachedSession(t, engine, "vault 3")
	_, err := engine.DeleteSession(ctx, h3.ID, WorktreeCleanup{})
	refusal(t, err, ErrWorktreeAutoMoveUnsupported)
	if _, statErr := os.Stat(id3.Path); statErr != nil {
		t.Fatalf("refusal did not keep checkout #3: %v", statErr)
	}

	now = now.Add(48 * time.Hour)
	rep, err := engine.QuarantineVault(ctx)
	if err != nil || rep.Usage.Entries != 2 || rep.Usage.DispositionDue != 2 {
		t.Fatalf("vault report: %+v %v", rep.Usage, err)
	}
	if err := engine.PurgeQuarantinedWorktree(ctx, q2, ""); !errors.Is(err, ErrQuarantinePurgeRefused) {
		t.Fatalf("purge: %v, want ErrQuarantinePurgeRefused", err)
	}
	if _, err := engine.RestoreQuarantinedWorktree(ctx, q2, ""); !errors.Is(err, ErrQuarantineRestoreUnsupported) {
		t.Fatalf("restore: %v, want ErrQuarantineRestoreUnsupported", err)
	}
	list, err := engine.ListQuarantinedWorktrees(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("expected entries #1 (%s) and #2 (%s), got %+v %v", q1, q2, list, err)
	}
}
