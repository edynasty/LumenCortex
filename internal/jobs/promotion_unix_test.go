//go:build !windows

package jobs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/shell"
	"github.com/edynasty/LumenCortex/internal/streambuf"
)

func TestPromotionOutputFailureReapsAndClosesRunningRow(t *testing.T) {
	m, _, stateDir := newManager(t, defaultLimits())
	ws := t.TempDir()
	// Jobs have not been submitted yet; make creation of the per-job output directory fail.
	if err := os.WriteFile(filepath.Join(stateDir, "jobs"), []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	r := shell.New(ws)
	r.Interpreter = shell.System()
	r.Interpreter.Args = []string{"-c"}
	const command = `echo $$; exec sleep 20`
	res, id, err := r.RunForeground(context.Background(), command, 6*time.Second, 300*time.Millisecond, 65536, nil, func(ctx context.Context, p *shell.Foreground) (string, error) {
		j, e := m.Promote(ctx, Spec{Command: command, Workspace: ws, Source: session.JobSourceAgent, Timeout: 6 * time.Second}, p)
		return j.ID, e
	})
	if id != "" || !errors.Is(err, shell.ErrPromotion) {
		t.Fatalf("unexpected handoff %q %v", id, err)
	}
	pid, e := strconv.Atoi(strings.TrimSpace(string(res.Stdout.Head)))
	if e != nil || pid <= 0 {
		t.Fatalf("missing pid: %+v", res)
	}
	if e := syscall.Kill(pid, 0); !errors.Is(e, syscall.ESRCH) {
		t.Fatalf("untracked live process %d: %v", pid, e)
	}
	rows, e := m.List(context.Background(), Filter{RunnerID: m.RunnerID()})
	if e != nil || len(rows) != 1 || rows[0].State != session.JobOutcomeUnknown || rows[0].FinishedAt.IsZero() || rows[0].PID <= 0 {
		t.Fatalf("uncertain effects not durably closed: %+v %v", rows, e)
	}
}

func TestPromotionTerminalStorageFailureReachesGateAndWaiters(t *testing.T) {
	fault := errors.New("promoted terminal write denied")
	m, store := failTerminalWrites(t, fault)
	ws := t.TempDir()
	r := shell.New(ws)
	r.Interpreter = shell.System()
	r.Interpreter.Args = []string{"-c"}
	const command = "exec sleep 30"
	const runID = "promoted-write"
	_, id, err := r.RunForeground(t.Context(), command, 5*time.Second, 20*time.Millisecond, 65536, nil, func(ctx context.Context, p *shell.Foreground) (string, error) {
		job, err := m.Promote(ctx, Spec{Command: command, Workspace: ws, RunID: runID}, p)
		return job.ID, err
	})
	if err != nil || id == "" {
		t.Fatalf("handoff: id=%q err=%v", id, err)
	}
	if _, err := m.Cancel(t.Context(), id); !errors.Is(err, fault) {
		t.Fatalf("cancel hid missing receipt: %v", err)
	}
	assertTerminalFault(t, m, store, id, runID, fault)
}

func TestPromotionRetainsBoundedHeadTailAndExactCounts(t *testing.T) {
	const n = 1 << 17
	for _, preLen := range []int{0, 4097, 49152, n} {
		t.Run(fmt.Sprint(preLen), func(t *testing.T) {
			pre := make([]byte, preLen)
			for i := range pre {
				pre[i] = byte(i % 251)
			}
			post := []byte("post-handoff")
			// The foreground capture can be smaller than the new job's retention budget
			// after a host config edit. Missing bytes must not be invented or double-counted.
			buf := streambuf.New(8192, 24576)
			_, _ = buf.Write(pre)
			dir := t.TempDir()
			out, err := newJobOutput(dir, 65536)
			if err != nil {
				t.Fatal(err)
			}
			defer out.Close()
			if err := out.stdout.seed(buf.Snapshot()); err != nil {
				t.Fatal(err)
			}
			_, _ = out.stdout.Write(post)
			if err := out.Close(); err != nil {
				t.Fatal(err)
			}
			total, _, truncated := out.Totals()
			got, err := readStream(dir, "stdout", 65536, total)
			if err != nil {
				t.Fatal(err)
			}
			all := string(pre) + string(post)
			if truncated != (preLen > 32768) || got.Total != int64(len(all)) || !strings.HasPrefix(all, got.Head) || !strings.HasSuffix(all, got.Tail) || got.Truncated != (preLen > 32768) || got.Omitted != max(0, int64(len(all)-len(got.Head)-len(got.Tail))) {
				t.Fatalf("incorrect boundaries: total=%d head=%d tail=%d omitted=%d truncated=%v", got.Total, len(got.Head), len(got.Tail), got.Omitted, got.Truncated)
			}
		})
	}
}

// CARBON-FINAL-004: Manager.Promote honours Spec.Timeout == 0 (unbounded internal/host job,
// matching Manager.execute) while accumulating positive Timeout from the foreground start time.
func TestPromotionZeroTimeoutLifecycleAndPositiveTimeout(t *testing.T) {
	newRunner := func(ws string) *shell.Runner {
		r := shell.New(ws)
		r.Interpreter = shell.System()
		r.Interpreter.Args = []string{"-c"}
		return r
	}

	t.Run("zero_timeout_completes_cleanly", func(t *testing.T) {
		m, _, _ := newManager(t, defaultLimits())
		ws := t.TempDir()
		r := newRunner(ws)
		const command = `sleep 0.35; echo promoted-ok`
		_, id, err := r.RunForeground(context.Background(), command, 5*time.Second, 100*time.Millisecond, 65536, nil, func(ctx context.Context, p *shell.Foreground) (string, error) {
			j, e := m.Promote(ctx, Spec{Command: command, Workspace: ws, Source: session.JobSourceHost, Timeout: 0}, p)
			return j.ID, e
		})
		if err != nil || id == "" {
			t.Fatalf("RunForeground promote failed: id=%q err=%v", id, err)
		}
		row, ended, err := m.Wait(context.Background(), []string{id}, 5*time.Second)
		if err != nil || !ended {
			t.Fatalf("Wait promoted zero-timeout job: ended=%v err=%v", ended, err)
		}
		if row.State != session.JobCompleted || row.ExitCode == nil || *row.ExitCode != 0 {
			t.Fatalf("zero-timeout promoted job did not complete cleanly: state=%q exit=%v error=%q", row.State, row.ExitCode, row.Error)
		}
		out, err := m.Output(context.Background(), id, 65536)
		if err != nil || !strings.Contains(out.Stdout.Head+out.Stdout.Tail, "promoted-ok") {
			t.Fatalf("promoted output: %+v err=%v", out, err)
		}
	})

	t.Run("zero_timeout_explicit_cancel", func(t *testing.T) {
		m, store, _ := newManager(t, defaultLimits())
		ws := t.TempDir()
		r := newRunner(ws)
		const command = `echo $$; exec sleep 20`
		res, id, err := r.RunForeground(context.Background(), command, 5*time.Second, 150*time.Millisecond, 65536, nil, func(ctx context.Context, p *shell.Foreground) (string, error) {
			j, e := m.Promote(ctx, Spec{Command: command, Workspace: ws, Source: session.JobSourceHost, Timeout: 0}, p)
			return j.ID, e
		})
		if err != nil || id == "" {
			t.Fatalf("RunForeground promote failed: id=%q err=%v", id, err)
		}
		pid, e := strconv.Atoi(strings.TrimSpace(string(res.Stdout.Head)))
		if e != nil || pid <= 0 {
			t.Fatalf("missing child pid: %+v", res)
		}
		// Must stay running without spurious timed_out before explicit cancel.
		time.Sleep(200 * time.Millisecond)
		mid, err := store.GetJob(context.Background(), id)
		if err != nil || mid.State != session.JobRunning {
			t.Fatalf("zero-timeout job ended prematurely before cancel: %+v %v", mid, err)
		}
		cancelled, err := m.Cancel(context.Background(), id)
		if err != nil || cancelled.State != session.JobCancelled {
			t.Fatalf("Cancel zero-timeout job: %+v err=%v", cancelled, err)
		}
		if e := syscall.Kill(pid, 0); !errors.Is(e, syscall.ESRCH) {
			t.Fatalf("cancelled zero-timeout process %d still alive: %v", pid, e)
		}
	})

	t.Run("zero_timeout_manager_close_reaps_cleanly", func(t *testing.T) {
		m, store, _ := newManager(t, defaultLimits())
		ws := t.TempDir()
		r := newRunner(ws)
		const command = `echo $$; exec sleep 20`
		res, id, err := r.RunForeground(context.Background(), command, 5*time.Second, 150*time.Millisecond, 65536, nil, func(ctx context.Context, p *shell.Foreground) (string, error) {
			j, e := m.Promote(ctx, Spec{Command: command, Workspace: ws, Source: session.JobSourceHost, Timeout: 0}, p)
			return j.ID, e
		})
		if err != nil || id == "" {
			t.Fatalf("RunForeground promote failed: id=%q err=%v", id, err)
		}
		pid, e := strconv.Atoi(strings.TrimSpace(string(res.Stdout.Head)))
		if e != nil || pid <= 0 {
			t.Fatalf("missing child pid: %+v", res)
		}
		time.Sleep(200 * time.Millisecond)
		mid, err := store.GetJob(context.Background(), id)
		if err != nil || mid.State != session.JobRunning {
			t.Fatalf("zero-timeout job ended prematurely before Close: %+v %v", mid, err)
		}
		if err := m.Close(); err != nil {
			t.Fatalf("Manager.Close returned error for zero-timeout promoted job: %v", err)
		}
		after, err := store.GetJob(context.Background(), id)
		if err != nil || !session.JobTerminal(after.State) || after.State == session.JobTimedOut {
			t.Fatalf("post-Close state invalid (spurious timed_out or non-terminal): %+v %v", after, err)
		}
		if e := syscall.Kill(pid, 0); !errors.Is(e, syscall.ESRCH) {
			t.Fatalf("promoted process %d survived Manager.Close: %v", pid, e)
		}
	})

	t.Run("positive_timeout_accumulates_from_first_start", func(t *testing.T) {
		m, _, _ := newManager(t, defaultLimits())
		ws := t.TempDir()
		r := newRunner(ws)
		const command = `echo $$; exec sleep 20`
		const yield = 300 * time.Millisecond
		const totalTimeout = 600 * time.Millisecond
		var promotedAt time.Time
		res, id, err := r.RunForeground(context.Background(), command, 5*time.Second, yield, 65536, nil, func(ctx context.Context, p *shell.Foreground) (string, error) {
			j, e := m.Promote(ctx, Spec{Command: command, Workspace: ws, Source: session.JobSourceAgent, Timeout: totalTimeout}, p)
			promotedAt = time.Now()
			return j.ID, e
		})
		if err != nil || id == "" {
			t.Fatalf("RunForeground promote failed: id=%q err=%v", id, err)
		}
		pid, e := strconv.Atoi(strings.TrimSpace(string(res.Stdout.Head)))
		if e != nil || pid <= 0 {
			t.Fatalf("missing child pid: %+v", res)
		}
		row, ended, err := m.Wait(context.Background(), []string{id}, 5*time.Second)
		afterPromotion := time.Since(promotedAt)
		if err != nil || !ended {
			t.Fatalf("Wait positive-timeout promoted job: ended=%v err=%v", ended, err)
		}
		if row.State != session.JobTimedOut || row.ExitCode == nil || *row.ExitCode != -1 || row.FinishedAt.IsZero() {
			t.Fatalf("positive-timeout job did not settle as timed_out: %+v", row)
		}
		// Timeout must accumulate from p.StartedAt (~300ms remaining after 300ms yield), not reset to 600ms.
		if afterPromotion >= totalTimeout-50*time.Millisecond {
			t.Fatalf("positive timeout did not accumulate from first start: post-promotion=%v total=%v", afterPromotion, totalTimeout)
		}
		if e := syscall.Kill(pid, 0); !errors.Is(e, syscall.ESRCH) {
			t.Fatalf("timed-out process %d still alive: %v", pid, e)
		}
	})
}
