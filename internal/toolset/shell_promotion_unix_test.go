//go:build !windows

package toolset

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

	"github.com/edynasty/LumenCortex/internal/jobs"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

func promotionSet(t *testing.T) (*Set, *jobs.Manager, string) {
	t.Helper()
	ws := t.TempDir()
	s, m := jobSet(t, ws, func(m *jobs.Manager) JobController {
		return testJobs{manager: m, sessionID: "session_a", runID: "run_a", workspace: ws}
	})
	s.shell.Interpreter.Args = []string{"-c"}
	return s, m, ws
}

// Historical q12-foreground-cutoff fixture; verify both independent native defaults.
func TestForegroundWithoutExplicitLimitCanReachHandoff(t *testing.T) {
	s, _, _ := promotionSet(t)
	if s.foregroundWait != 60*time.Second {
		t.Fatalf("yield %s", s.foregroundWait)
	}
	hard, source, left, err := s.shellTimeout(context.Background(), map[string]any{})
	if err != nil || !left || hard != 3600*time.Second {
		t.Fatalf("default hard timeout %s (%s), left=%v err=%v", hard, source, left, err)
	}
	short, _, left, err := s.shellTimeout(context.Background(), map[string]any{"timeout_sec": float64(45)})
	if err != nil || !left || short != 45*time.Second {
		t.Fatalf("shorter explicit timeout lost: %s left=%v err=%v", short, left, err)
	}
}

func TestShellYieldRejectsInvalidCalls(t *testing.T) {
	managed, m, ws := promotionSet(t)
	plain, err := New(Options{Workspace: ws, Policy: PolicyFull})
	if err != nil {
		t.Fatal(err)
	}
	plain.shell.Interpreter.Args = []string{"-c"}
	for _, tc := range []struct {
		set   *Set
		mode  string
		yield any
	}{
		{plain, "", float64(1)}, {managed, "background", float64(1)},
		{managed, "", nil}, {managed, "", "1"}, {managed, "", true},
		{managed, "", float64(0)}, {managed, "", float64(1.5)}, {managed, "", float64(301)},
	} {
		args := map[string]any{"command": "echo ran >> launches", "yield_sec": tc.yield}
		if tc.mode != "" {
			args["mode"] = tc.mode
		}
		if _, err := tc.set.Execute(t.Context(), "bash", args, nil); err == nil || !strings.Contains(err.Error(), "yield_sec") {
			t.Errorf("managed=%t mode=%q yield_sec=%#v: %v", tc.set == managed, tc.mode, tc.yield, err)
		}
	}
	long := "echo ran >> launches; #" + strings.Repeat("x", jobs.MaxCommandBytes)
	if _, err := managed.Execute(t.Context(), "bash", map[string]any{"command": long, "yield_sec": float64(1)}, nil); err == nil || !strings.Contains(err.Error(), "yield_sec") {
		t.Fatalf("oversized command was not rejected before launch: %v", err)
	}
	if rows, err := m.List(t.Context(), session.JobFilter{SessionID: "session_a"}); err != nil || len(rows) != 0 {
		t.Fatalf("invalid call submitted a job: %+v %v", rows, err)
	}
	if _, err := os.Stat(filepath.Join(ws, "launches")); !os.IsNotExist(err) {
		t.Fatalf("invalid call ran a command: %v", err)
	}
}

func TestShellYieldPromotesOnceWithinOriginalLifetime(t *testing.T) {
	s, m, ws := promotionSet(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	res, err := s.Execute(ctx, "bash", map[string]any{
		"command":   `echo $$ >> launches; echo $$ >&2; printf 'begin%70000send' ''; exec sleep 30`,
		"yield_sec": float64(1), "timeout_sec": float64(2),
	}, nil)
	if err != nil || !res.OK || res.Interrupted {
		t.Fatalf("handoff: %+v %v", res, err)
	}
	partial := decode(t, res)
	id, _ := partial["jobId"].(string)
	if id == "" || partial["backgrounded"] != true || partial["exitCode"] != nil || partial["durationNanos"].(float64) < float64(time.Second) {
		t.Fatalf("missing or premature handoff: %+v", partial)
	}
	job, err := m.Get(ctx, id)
	if err != nil || job.Timeout != 2*time.Second || job.State != session.JobRunning {
		t.Fatalf("promoted job: %+v %v", job, err)
	}
	if partial["leaseExpiresAt"] != nil || partial["recentOutputBytes"].(float64) < 70008 {
		t.Fatalf("unexpected lease or missing activity on hard timeout: %v", partial["leaseExpiresAt"])
	}
	if r, err := s.Execute(ctx, "job_extend", map[string]any{"job_id": id}, nil); err != nil || r.OK || !r.Denied || !strings.Contains(r.Content, "renewable lease") {
		t.Fatalf("explicit timeout was not refused: %+v, %v", r, err)
	}
	wait, err := s.Execute(WithJobOutput(ctx), "job_wait", map[string]any{"job_ids": []any{id}}, nil)
	if err != nil || !wait.OK || !wait.MutatesWorkspace {
		t.Fatalf("wait: %+v %v", wait, err)
	}
	out := decode(t, wait)
	if out["timedOut"] != false || out["finished"] != id || out["state"] != session.JobTimedOut {
		t.Fatalf("job timeout mistaken for wait timeout: %v", out)
	}
	end, err := m.Get(ctx, id)
	if err != nil || end.FinishedAt.Sub(end.StartedAt) >= 2800*time.Millisecond {
		t.Fatalf("lifetime restarted on promotion: %+v %v", end, err)
	}
	stdout := out["stdout"].(map[string]any)
	head, tail := stdout["head"].(string), stdout["tail"].(string)
	if !strings.HasPrefix(head, "begin") || !strings.HasSuffix(tail, "end") || len(head)+len(tail) != inlineBytes || stdout["truncated"] != true || stdout["total"] != float64(70008) || stdout["omitted"] != float64(70008-inlineBytes) {
		t.Fatalf("unexpected output: head=%d tail=%d total=%v omitted=%v", len(head), len(tail), stdout["total"], stdout["omitted"])
	}
	launches, err := os.ReadFile(filepath.Join(ws, "launches"))
	pid := partial["stderr"].(map[string]any)["head"].(string)
	if err != nil || strings.Count(pid, "\n") != 1 || string(launches) != pid || out["stderr"].(map[string]any)["head"] != pid {
		t.Fatalf("expected one launch of %q; got %q %v", pid, launches, err)
	}
}

func TestForegroundPromotesSameProcessAndStreams(t *testing.T) {
	s, m, ws := promotionSet(t)
	ctx, cancel := context.WithCancel(protocol.WithToolCallID(context.Background(), "call-live"))
	defer cancel()
	s.foregroundWait = 400 * time.Millisecond
	// Markers release a process already blocked at a known point; no second launch
	// can reuse its PID or legitimately consume the first process's acknowledgement.
	command := `echo x >> launches; echo "pid=$$"; echo before >&2; while [ ! -f next ]; do sleep .01; done; echo "same=$$"; echo after >&2; while [ ! -f finish ]; do sleep .01; done`
	var stdout, stderr strings.Builder
	res, err := s.Execute(ctx, "bash", map[string]any{"command": command}, func(out protocol.ToolOutput) {
		if out.Stream == "stdout" {
			stdout.WriteString(out.Chunk)
		} else {
			stderr.WriteString(out.Chunk)
		}
	})
	if err != nil || !res.OK || res.Interrupted {
		t.Fatalf("handoff %+v %v", res, err)
	}
	partial := decode(t, res)
	id, _ := partial["jobId"].(string)
	if partial["backgrounded"] != true || partial["exitCode"] != nil || partial["state"] != "running" || id == "" {
		t.Fatalf("handoff: %s", res.Content)
	}
	pid, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(stdout.String()), "pid="))
	if err != nil || pid <= 0 {
		t.Fatalf("foreground stdout %q: %v", stdout.String(), err)
	}
	if got := partial["stdout"].(map[string]any)["head"]; got != stdout.String() || stderr.String() != "before\n" || partial["stderr"].(map[string]any)["head"] != stderr.String() {
		t.Fatalf("partial receipt and live streams differ: %v", partial)
	}
	pg, err := syscall.Getpgid(pid)
	if err != nil {
		t.Fatal(err)
	}
	j, err := m.Get(ctx, id)
	if err != nil || j.PID != pg || j.RunnerID != m.RunnerID() || j.RunID != "run_a" || j.SessionID != "session_a" || j.ToolCallID != "call-live" || j.Workspace != ws || j.Source != session.JobSourceAgent || j.Timeout != 0 {
		t.Fatalf("owner %+v, actual process group %d: %v", j, pg, err)
	}
	lease, ok := m.Lease(id)
	if !ok || lease.ExpiresAt.Sub(j.StartedAt.Add(time.Hour)).Abs() >= time.Millisecond || partial["leaseExpiresAt"] != lease.ExpiresAt.UTC().Format(time.RFC3339Nano) || partial["recentOutputBytes"] != float64(stdout.Len()+stderr.Len()) {
		t.Fatalf("unexpected initial lease %+v, receipt %s", lease, res.Content)
	}
	cancel() // ordinary completion releases the tool context, not the new job
	foreign := testJobs{manager: m, sessionID: "session_b", runID: "other", workspace: ws}
	if _, err := foreign.Cancel(context.Background(), id); err == nil {
		t.Fatal("foreign session cancelled promoted job")
	}
	if n, err := m.CancelRun(context.Background(), "other", "unrelated"); err != nil || n != 0 {
		t.Fatalf("foreign run: %d %v", n, err)
	}
	if err := os.WriteFile(filepath.Join(ws, "next"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	expected := fmt.Sprintf("pid=%d\nsame=%d\n", pid, pid)
	until := time.Now().Add(3 * time.Second)
	for {
		o, e := m.Output(context.Background(), id, 65536)
		if e != nil {
			t.Fatal(e)
		}
		if o.Stdout.Head == expected && o.Stderr.Head == "before\nafter\n" {
			break
		}
		if time.Now().After(until) {
			t.Fatalf("missing live output %+v", o)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if pg2, err := syscall.Getpgid(pid); err != nil || pg2 != pg {
		t.Fatalf("group changed: %d vs %d: %v", pg, pg2, err)
	}
	if err := os.WriteFile(filepath.Join(ws, "finish"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	done, ok, err := m.Wait(context.Background(), []string{id}, 4*time.Second)
	if err != nil || !ok || done.State != session.JobCompleted || done.ExitCode == nil || *done.ExitCode != 0 || done.StdoutBytes != int64(len(expected)) || done.StderrBytes != int64(len("before\nafter\n")) {
		t.Fatalf("settlement %+v %v", done, err)
	}
	b, e := os.ReadFile(filepath.Join(ws, "launches"))
	if e != nil || string(b) != "x\n" || strings.Contains(stdout.String(), "same=") || stderr.String() != "before\n" {
		t.Fatalf("duplicate launch or late callback: launches=%q err=%v stdout=%q stderr=%q", b, e, stdout.String(), stderr.String())
	}
	t.Logf("single launch PID=%d PGID=%d job=%s stdout=%q", pid, pg, id, expected)
}

func TestJobExtendAndWaitPreserveProgressWithoutReadingOutput(t *testing.T) {
	s, m, _ := promotionSet(t)
	s.foregroundWait = 300 * time.Millisecond
	ctx := t.Context()
	result, err := s.Execute(WithResultBudget(ctx, 700), "bash", map[string]any{
		"command": `printf 'first%70000slast' ''; echo private >&2; exec sleep 30`,
	}, nil)
	if err != nil || !result.OK || !fitsResult(result.Content, 700) {
		t.Fatalf("promotion failed or exceeded budget: %v, bytes=%d", err, len(result.Content))
	}
	partial := decode(t, result)
	id := partial["jobId"].(string)
	args := map[string]any{"job_id": id}
	stdout := partial["stdout"].(map[string]any)
	lease, ok := m.Lease(id)
	if !ok || !strings.HasSuffix(stdout["tail"].(string), "last") || stdout["total"] != float64(70009) || partial["recentOutputBytes"] != float64(70017) || partial["durationNanos"].(float64) < float64(s.foregroundWait) {
		t.Fatalf("missing progress: %v", partial)
	}
	for _, invalid := range []map[string]any{{}, {"job_id": 2}, {"job_id": id, "session_id": "other"}} {
		if r, err := s.Execute(ctx, "job_extend", invalid, nil); err != nil || r.OK || !r.Denied || decode(t, r)["error"] == nil || r.MutatesWorkspace {
			t.Fatalf("invalid extension %v: %+v, %v", invalid, r, err)
		}
	}
	for _, bad := range []any{nil, "3", true, -1, 0.5, 86401} {
		if r, err := s.Execute(ctx, "job_extend", map[string]any{"job_id": id, "seconds": bad}, nil); err != nil || r.OK || !r.Denied || !strings.Contains(r.Content, "seconds") || r.MutatesWorkspace {
			t.Fatalf("invalid extension %v: %+v, %v", bad, r, err)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.Execute(cancelled, "job_extend", args, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled extension: %v", err)
	}
	until := lease.ExpiresAt
	for _, seconds := range []int{7, 0, -1} {
		extend := map[string]any{"job_id": id}
		if seconds >= 0 {
			extend["seconds"] = float64(seconds)
		}
		if seconds > 0 {
			until = until.Add(time.Duration(seconds) * time.Second)
		} else {
			until = until.Add(time.Hour)
		}
		res, err := s.Execute(ctx, "job_extend", extend, nil)
		if err != nil || !res.OK || decode(t, res)["leaseExpiresAt"] != until.UTC().Format(time.RFC3339Nano) || strings.Contains(res.Content, "private") {
			t.Fatalf("extend %v: %+v %v", extend, res, err)
		}
	}
	status, err := s.Execute(WithResultBudget(ctx, 700), "job_status", args, nil)
	if err != nil || !status.OK || !fitsResult(status.Content, 700) || decode(t, status)["leaseExpiresAt"] != until.UTC().Format(time.RFC3339Nano) || !strings.Contains(status.Content, "last") {
		t.Fatalf("status: %+v %v", status, err)
	}
	wait, err := s.Execute(protocol.WithToolDeadline(ctx, time.Now().Add(150*time.Millisecond)), "job_wait", map[string]any{"job_ids": []any{id}}, nil)
	if err != nil || !wait.OK || strings.Contains(wait.Content, "private") || strings.Contains(wait.Content, "last") {
		t.Fatalf("metadata wait: %+v %v", wait, err)
	}
	out := decode(t, wait)
	entry := out["jobs"].([]any)[0].(map[string]any)
	if out["timedOut"] != true || entry["leaseExpiresAt"] != until.UTC().Format(time.RFC3339Nano) || entry["recentOutputBytes"] != float64(70017) {
		t.Fatalf("wait lost lease status: %v", out)
	}
	stopped, err := s.Execute(ctx, "job_cancel", args, nil)
	if err != nil || !stopped.OK || decode(t, stopped)["cancelled"] != true {
		t.Fatalf("cancel extended job: %+v %v", stopped, err)
	}
	if r, err := s.Execute(ctx, "job_extend", args, nil); err != nil || r.OK || !r.Denied || !strings.Contains(r.Content, "renewable lease") {
		t.Fatalf("cancelled job was not refused: %+v, %v", r, err)
	}
}

func TestForegroundPromotionStopsWithinOriginalDeadline(t *testing.T) {
	s, m, _ := promotionSet(t)
	s.foregroundWait = 1200 * time.Millisecond
	deadline := time.Now().Add(2200 * time.Millisecond)
	res, err := s.Execute(protocol.WithToolDeadline(context.Background(), deadline), "bash", map[string]any{"command": `echo started; exec sleep 20`}, nil)
	if err != nil || !res.OK {
		t.Fatalf("handoff %+v %v", res, err)
	}
	id := decode(t, res)["jobId"].(string)
	// A fresh 2.2s allowance on promotion would still be running at this bound.
	done, ok, err := m.Wait(context.Background(), []string{id}, time.Until(deadline.Add(800*time.Millisecond)))
	if err != nil || !ok || done.State != session.JobTimedOut || done.StdoutBytes != 8 || done.StartedAt.Add(done.Timeout).Sub(deadline).Abs() > 75*time.Millisecond {
		t.Fatalf("deadline %s, job %+v ok=%v err=%v", deadline, done, ok, err)
	}
	t.Logf("foreground 1.2s, total allowance %s, timeout at %s from first execution", done.Timeout, done.FinishedAt.Sub(done.StartedAt))
}

func TestForegroundOwnedCancelAndAdmissionFailure(t *testing.T) {
	for _, failure := range []bool{false, true} {
		t.Run(map[bool]string{false: "cancel_run", true: "manager_closed"}[failure], func(t *testing.T) {
			s, m, _ := promotionSet(t)
			s.foregroundWait = 400 * time.Millisecond
			if failure {
				if err := m.Close(); err != nil {
					t.Fatal(err)
				}
			}
			var stdout strings.Builder
			res, err := s.Execute(context.Background(), "bash", map[string]any{"command": `echo $$; exec sleep 20`}, func(out protocol.ToolOutput) {
				if out.Stream == "stdout" {
					stdout.WriteString(out.Chunk)
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			pid, e := strconv.Atoi(strings.TrimSpace(stdout.String()))
			if e != nil || pid <= 0 {
				t.Fatalf("missing pid %q: %v", stdout.String(), e)
			}
			if failure {
				if res.OK || !res.Interrupted || !strings.Contains(res.Content, "job manager is closed") || !strings.Contains(res.Content, strconv.Itoa(pid)) {
					t.Fatalf("false success or lost partial output: %+v", res)
				}
			} else {
				id := decode(t, res)["jobId"].(string)
				n, e := m.CancelRun(context.Background(), "run_a", "owner stop")
				if e != nil || n != 1 {
					t.Fatalf("cancel n=%d %v", n, e)
				}
				j, e := m.Get(context.Background(), id)
				if e != nil || j.State != session.JobCancelled || j.Error != "owner stop" {
					t.Fatalf("job %+v %v", j, e)
				}
			}
			if e := syscall.Kill(pid, 0); !errors.Is(e, syscall.ESRCH) {
				t.Fatalf("owned PID %d still live after return: %v", pid, e)
			}
		})
	}
}

func TestForegroundInlineResultDoesNotCreateJob(t *testing.T) {
	s, m, _ := promotionSet(t)
	for _, args := range []map[string]any{
		{"command": "echo inline; exit 7"},
		{"command": "echo timed; exec sleep 20", "timeout_sec": float64(1)},
		{"command": "echo inline; exit 7", "mode": "foreground", "yield_sec": float64(300)},
		{"command": "echo timed; exec sleep 20", "timeout_sec": float64(1), "yield_sec": float64(1)},
	} {
		res, err := s.Execute(context.Background(), "bash", args, nil)
		if err != nil || res.OK {
			t.Fatalf("inline %+v %v", res, err)
		}
		out := decode(t, res)
		if out["jobId"] != nil {
			t.Fatalf("unexpected job: %v", out)
		}
		if args["timeout_sec"] != nil {
			if !res.Interrupted || out["timedOut"] != true || out["exitCode"] != float64(-1) || out["stdout"].(map[string]any)["head"] != "timed\n" {
				t.Fatalf("inline timeout: %v", out)
			}
		} else if res.Interrupted || out["exitCode"] != float64(7) || out["stdout"].(map[string]any)["head"] != "inline\n" {
			t.Fatalf("inline exit: %v", out)
		}
	}
	rows, err := m.List(context.Background(), session.JobFilter{SessionID: "session_a"})
	if err != nil || len(rows) != 0 {
		t.Fatalf("fast paths acquired job rows: %+v %v", rows, err)
	}
}
