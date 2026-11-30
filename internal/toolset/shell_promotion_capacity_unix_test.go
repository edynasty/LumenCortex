//go:build !windows

package toolset

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/jobs"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/shell"
	"github.com/edynasty/LumenCortex/protocol"
)

// promotionAttempts is one run's real job controller that reports every failed promotion as it returns.
type promotionAttempts struct {
	testJobs
	calls   atomic.Int32
	refused chan error
}

func (p *promotionAttempts) Promote(ctx context.Context, command string, timeout time.Duration, f *shell.Foreground) (JobInfo, error) {
	info, err := p.testJobs.Promote(ctx, command, timeout, f)
	p.calls.Add(1)
	if err != nil {
		select { // calls counts every attempt; a full channel never blocks the runner
		case p.refused <- err:
		default:
		}
	}
	return info, err
}

type capacityRun struct {
	set     *Set
	manager *jobs.Manager
	store   *session.Store
	jobs    *promotionAttempts
	ws      string
}

func newCapacityRun(t *testing.T, yield time.Duration) capacityRun {
	t.Helper()
	ws := t.TempDir()
	attempts := &promotionAttempts{refused: make(chan error, 4)}
	s, m, store := jobStoreSet(t, ws, func(m *jobs.Manager) JobController {
		attempts.testJobs = testJobs{manager: m, sessionID: "session_a", runID: "run_a", workspace: ws}
		return attempts
	})
	s.shell.Interpreter.Args = []string{"-c"}
	s.foregroundWait = yield
	return capacityRun{set: s, manager: m, store: store, jobs: attempts, ws: ws}
}

// fill takes every active-job slot of the run with real queued or running jobs, and proves the run is full.
func (r capacityRun) fill(t *testing.T) []string {
	t.Helper()
	ids := make([]string, 0, jobs.MaxActivePerRun)
	for range jobs.MaxActivePerRun {
		j, err := r.jobs.Submit(context.Background(), "exec sleep 30", time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, j.ID)
	}
	if _, err := r.jobs.Submit(context.Background(), "true", time.Minute); !errors.Is(err, jobs.ErrRunJobLimit) {
		t.Fatalf("run is not at its active-job limit: %v", err)
	}
	return ids
}

// rows reads the session's job rows from the store itself, so a closed manager cannot hide one.
func (r capacityRun) rows(t *testing.T) []session.Job {
	t.Helper()
	rows, err := r.store.ListJobs(context.Background(), session.JobFilter{SessionID: "session_a", Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// assertHeld checks the run's rows are exactly the jobs that filled it, all still active: a declined promotion
// neither adds a row nor frees or takes a slot.
func (r capacityRun) assertHeld(t *testing.T, held []string) {
	t.Helper()
	rows := r.rows(t)
	want := make(map[string]bool, len(held))
	for _, id := range held {
		want[id] = true
	}
	if len(rows) != len(held) {
		t.Fatalf("job rows changed: %d rows, want the %d that fill the run: %+v", len(rows), len(held), rows)
	}
	for _, j := range rows {
		if !want[j.ID] || session.JobTerminal(j.State) || j.ToolCallID != "" {
			t.Fatalf("unexpected row %+v", j)
		}
	}
}

type shellCall struct {
	done     chan struct{}
	res      protocol.ToolResult
	err      error
	returned time.Time

	mu             sync.Mutex
	stdout, stderr strings.Builder
}

func (r capacityRun) start(ctx context.Context, args map[string]any) *shellCall {
	c := &shellCall{done: make(chan struct{})}
	go func() {
		defer close(c.done)
		c.res, c.err = r.set.Execute(ctx, "bash", args, func(out protocol.ToolOutput) {
			c.mu.Lock()
			defer c.mu.Unlock()
			if out.Stream == "stdout" {
				c.stdout.WriteString(out.Chunk)
			} else {
				c.stderr.WriteString(out.Chunk)
			}
		})
		c.returned = time.Now()
	}()
	return c
}

// streamed is what the call-scoped output callback has received so far.
func (c *shellCall) streamed() (string, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stdout.String(), c.stderr.String()
}

func (c *shellCall) wait(t *testing.T, within time.Duration) {
	t.Helper()
	select {
	case <-c.done:
	case <-time.After(within):
		t.Fatalf("bash call still running after %s", within)
	}
}

// refusal waits for the call's promotion attempt to fail while the call itself is still running.
func (r capacityRun) refusal(t *testing.T, c *shellCall) error {
	t.Helper()
	select {
	case err := <-r.jobs.refused:
		return err
	case <-c.done:
		t.Fatalf("call returned before a promotion attempt failed: %+v %v", c.res, c.err)
	case <-time.After(10 * time.Second):
		t.Fatal("no failed promotion attempt")
	}
	return nil
}

// declined waits for the call's promotion to fail, then checks the call kept its command before it checks why: the
// call has not returned and the launched process is alive. Only then must the refusal be a declined capacity refusal.
func (r capacityRun) declined(t *testing.T, c *shellCall) int {
	t.Helper()
	refused := r.refusal(t, c)
	select {
	case <-c.done:
		t.Fatalf("call ended at the refused handoff: %s (refusal: %v)", c.res.Content, refused)
	case <-time.After(300 * time.Millisecond):
	}
	stdout, _ := c.streamed()
	pid := streamedPID(t, stdout)
	if err := syscall.Kill(pid, 0); err != nil {
		t.Fatalf("process %d did not survive the refused handoff: %v", pid, err)
	}
	if !errors.Is(refused, shell.ErrPromotionDeclined) || !errors.Is(refused, jobs.ErrRunJobLimit) {
		t.Fatalf("refusal %v, want a declined capacity refusal", refused)
	}
	return pid
}

func streamedPID(t *testing.T, stdout string) int {
	t.Helper()
	first, _, _ := strings.Cut(stdout, "\n")
	pid, err := strconv.Atoi(strings.TrimPrefix(first, "pid="))
	if err != nil || pid <= 0 {
		t.Fatalf("missing pid in streamed stdout %q: %v", stdout, err)
	}
	return pid
}

func assertGone(t *testing.T, pid int) {
	t.Helper()
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("process %d is still live after the call returned: %v", pid, err)
	}
}

// OPUS-F01: a run already at its active-job limit refuses the foreground handoff before anything changes hands. The
// same process keeps running in this call with its streams, and reports its own output and exit status. Nothing is
// restarted, retried or recorded as a job, and the jobs that fill the run are untouched.
func TestForegroundAtRunJobLimitContinuesSameProcess(t *testing.T) {
	r := newCapacityRun(t, 400*time.Millisecond)
	held := r.fill(t)
	ctx := protocol.WithToolCallID(context.Background(), "call-full")
	command := `echo x >> launches; echo "pid=$$"; echo before >&2; while [ ! -f finish ]; do sleep .01; done; echo "same=$$"; echo after >&2; exit 3`
	c := r.start(ctx, map[string]any{"command": command})
	pid := r.declined(t, c)
	pg, err := syscall.Getpgid(pid)
	if err != nil {
		t.Fatal(err)
	}
	stdout, stderr := c.streamed()
	if stdout != fmt.Sprintf("pid=%d\n", pid) || stderr != "before\n" {
		t.Fatalf("streams before release: %q %q", stdout, stderr)
	}
	r.assertHeld(t, held)

	if err := os.WriteFile(filepath.Join(r.ws, "finish"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	c.wait(t, 5*time.Second)
	if c.err != nil || c.res.OK || c.res.Interrupted {
		t.Fatalf("result %+v %v, want the command's own non-zero exit", c.res, c.err)
	}
	out := decode(t, c.res)
	want := fmt.Sprintf("pid=%d\nsame=%d\n", pid, pid)
	if out["exitCode"] != float64(3) || out["cancelled"] != false || out["jobId"] != nil || out["backgrounded"] != nil || out["error"] != nil || out["timedOut"] != nil {
		t.Fatalf("result content %s", c.res.Content)
	}
	if out["stdout"].(map[string]any)["head"] != want || out["stderr"].(map[string]any)["head"] != "before\nafter\n" {
		t.Fatalf("receipt streams %s", c.res.Content)
	}
	if d := time.Duration(out["durationNanos"].(float64)); d < r.set.foregroundWait {
		t.Fatalf("call never crossed the handoff point: %s", d)
	}
	if stdout, stderr := c.streamed(); stdout != want || stderr != "before\nafter\n" {
		t.Fatalf("live streams after the refusal: %q %q", stdout, stderr)
	}
	if b, err := os.ReadFile(filepath.Join(r.ws, "launches")); err != nil || string(b) != "x\n" {
		t.Fatalf("launches %q %v, want exactly one", b, err)
	}
	if n := r.jobs.calls.Load(); n != 1 {
		t.Fatalf("promotion attempted %d times, want once with no retry", n)
	}
	r.assertHeld(t, held)
	assertGone(t, pid)
	t.Logf("declined at run limit; PID %d (group %d) ran once and exited 3 in the foreground", pid, pg)
}

// After a declined handoff, the run's cancellation still stops the command. Engine shutdown drains jobs first and
// revocation fences the session first; neither knows the foreground process, which stops when the run is cancelled.
func TestForegroundCapacityRefusalStopsWithRun(t *testing.T) {
	for _, stop := range []string{"cancel", "shutdown", "revoke"} {
		t.Run(stop, func(t *testing.T) {
			r := newCapacityRun(t, 400*time.Millisecond)
			held := r.fill(t)
			ctx, cancel := context.WithCancel(protocol.WithToolCallID(context.Background(), "call-"+stop))
			defer cancel()
			c := r.start(ctx, map[string]any{"command": `echo "pid=$$"; exec sleep 20`})
			pid := r.declined(t, c)
			switch stop {
			case "shutdown":
				r.manager.BeginDrain() // Engine.close drains its jobs before it cancels its runs
			case "revoke":
				if _, _, err := r.store.RevokeSessionAndStopJobs(context.Background(), "session_a", "test_revoke"); err != nil {
					t.Fatal(err)
				}
			}
			stopped := time.Now()
			cancel()
			c.wait(t, shell.TermGrace+3*time.Second)
			out := decode(t, c.res)
			if c.err != nil || c.res.OK || !c.res.Interrupted || out["cancelled"] != true || out["exitCode"] != float64(-1) || out["jobId"] != nil {
				t.Fatalf("result %+v %v", c.res, c.err)
			}
			if took := c.returned.Sub(stopped); took > shell.TermGrace {
				t.Fatalf("stop took %s", took)
			}
			assertGone(t, pid)
			if n := r.jobs.calls.Load(); n != 1 {
				t.Fatalf("promotion attempted %d times", n)
			}
			if stop == "cancel" {
				r.assertHeld(t, held)
				return
			}
			for _, j := range r.rows(t) {
				if j.ToolCallID != "" || !slices.Contains(held, j.ID) {
					t.Fatalf("foreground call left a job row: %+v", j)
				}
			}
		})
	}
}

// After a declined handoff, the command's original execution limit still applies, from first execution. A fresh
// allowance at the refusal would end one second later than the limit set when the command started.
func TestForegroundCapacityRefusalKeepsOriginalLimit(t *testing.T) {
	for _, limit := range []string{"timeout_sec", "run_deadline"} {
		t.Run(limit, func(t *testing.T) {
			r := newCapacityRun(t, time.Second)
			held := r.fill(t)
			ctx := context.Background()
			args := map[string]any{"command": `echo "pid=$$"; exec sleep 20`}
			end := time.Now().Add(2 * time.Second)
			if limit == "timeout_sec" {
				args["timeout_sec"] = float64(2)
			} else {
				ctx = protocol.WithToolDeadline(ctx, end)
			}
			c := r.start(ctx, args)
			pid := r.declined(t, c)
			c.wait(t, 6*time.Second)
			out := decode(t, c.res)
			if c.err != nil || c.res.OK || !c.res.Interrupted || out["timedOut"] != true || out["cancelled"] != false || out["jobId"] != nil {
				t.Fatalf("result %+v %v", c.res, c.err)
			}
			if c.returned.Before(end) || c.returned.Sub(end) > 600*time.Millisecond {
				t.Fatalf("returned %s after the original limit, want within 600ms", c.returned.Sub(end))
			}
			assertGone(t, pid)
			r.assertHeld(t, held)
			if n := r.jobs.calls.Load(); n != 1 {
				t.Fatalf("promotion attempted %d times", n)
			}
		})
	}
}

// Only a refusal made before anything changed hands keeps the command. A closed manager (even with the run full), a
// fenced session and a failed SQLite write still stop the process and report an interrupted admission.
func TestForegroundTerminalPromotionFailuresStillStop(t *testing.T) {
	for _, failure := range []string{"manager_closed", "fenced", "sqlite_failure"} {
		t.Run(failure, func(t *testing.T) {
			r := newCapacityRun(t, 400*time.Millisecond)
			var held []string
			switch failure {
			case "manager_closed":
				held = r.fill(t)
				if err := r.manager.Close(); err != nil {
					t.Fatal(err)
				}
			case "fenced":
				if _, err := r.store.RevokeSession(context.Background(), "session_a", "test_fence"); err != nil {
					t.Fatal(err)
				}
			case "sqlite_failure":
				db, err := sql.Open("sqlite3", r.store.Path())
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				if _, err := db.Exec(`CREATE TRIGGER fail_job_insert BEFORE INSERT ON jobs BEGIN SELECT RAISE(ABORT, 'injected job insert failure'); END`); err != nil {
					t.Fatal(err)
				}
			}
			c := r.start(protocol.WithToolCallID(context.Background(), "call-"+failure), map[string]any{"command": `echo "pid=$$"; exec sleep 20`})
			refused := r.refusal(t, c)
			stdout, _ := c.streamed()
			pid := streamedPID(t, stdout)
			if errors.Is(refused, shell.ErrPromotionDeclined) {
				t.Fatalf("terminal failure classified as declined: %v", refused)
			}
			switch failure {
			case "manager_closed":
				if !errors.Is(refused, jobs.ErrClosed) {
					t.Fatalf("refusal %v", refused)
				}
			case "fenced":
				if !errors.Is(refused, session.ErrFenced) {
					t.Fatalf("refusal %v", refused)
				}
			case "sqlite_failure":
				if !strings.Contains(refused.Error(), "injected job insert failure") {
					t.Fatalf("refusal %v", refused)
				}
			}
			c.wait(t, shell.TermGrace+3*time.Second)
			if c.err != nil || c.res.OK || !c.res.Interrupted {
				t.Fatalf("result %+v %v", c.res, c.err)
			}
			out := decode(t, c.res)
			if msg, _ := out["error"].(string); out["jobId"] != nil || !strings.Contains(msg, shell.ErrPromotion.Error()) || !strings.Contains(msg, refused.Error()) {
				t.Fatalf("result content %s", c.res.Content)
			}
			assertGone(t, pid)
			for _, j := range r.rows(t) {
				if j.ToolCallID != "" || !slices.Contains(held, j.ID) {
					t.Fatalf("failed admission left a job row: %+v", j)
				}
			}
		})
	}
}
