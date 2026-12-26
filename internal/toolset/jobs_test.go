package toolset

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/jobs"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/shell"
	"github.com/edynasty/LumenCortex/protocol"
)

// testJobs is the job controller one run's tools see, over a real queue and a real database. It is the
// same binding the runtime gives a run: the run's session, run id and workspace, with a job of another
// session refused.
type testJobs struct {
	manager   *jobs.Manager
	sessionID string
	runID     string
	workspace string
}

func (j testJobs) Submit(ctx context.Context, command string, timeout time.Duration) (JobInfo, error) {
	job, err := j.manager.Submit(ctx, jobs.Spec{
		Command: command, Workspace: j.workspace, SessionID: j.sessionID, RunID: j.runID,
		ToolCallID: protocol.ToolCallID(ctx), Source: session.JobSourceAgent, Timeout: timeout,
	})
	if err != nil {
		return JobInfo{}, err
	}
	return jobInfo(job), nil
}

func (j testJobs) Promote(ctx context.Context, command string, timeout time.Duration, p *shell.Foreground) (JobInfo, error) {
	job, err := j.manager.Promote(ctx, jobs.Spec{Command: command, Workspace: j.workspace, SessionID: j.sessionID, RunID: j.runID, ToolCallID: protocol.ToolCallID(ctx), Source: session.JobSourceAgent, Timeout: timeout}, p)
	return jobInfo(job), err
}

func (j testJobs) Get(ctx context.Context, id string) (JobInfo, error) {
	job, err := j.own(ctx, id)
	if err != nil {
		return JobInfo{}, err
	}
	return jobInfo(job), nil
}

func (j testJobs) Output(ctx context.Context, id string) (JobOutput, error) {
	if _, err := j.own(ctx, id); err != nil {
		return JobOutput{}, err
	}
	out, err := j.manager.Output(ctx, id, shell.DefaultInlineBytes)
	if err != nil {
		return JobOutput{}, err
	}
	return JobOutput{
		Job:    jobInfo(out.Job),
		Stdout: JobStream{Head: out.Stdout.Head, Tail: out.Stdout.Tail, Total: out.Stdout.Total, Truncated: out.Stdout.Truncated, Omitted: out.Stdout.Omitted},
		Stderr: JobStream{Head: out.Stderr.Head, Tail: out.Stderr.Tail, Total: out.Stderr.Total, Truncated: out.Stderr.Truncated, Omitted: out.Stderr.Omitted},
	}, nil
}

func (j testJobs) Lease(id string) (jobs.LeaseSnapshot, bool) {
	lease, ok := j.manager.Lease(id)
	if !ok || lease.SessionID != j.sessionID {
		return jobs.LeaseSnapshot{}, false
	}
	return lease, true
}

func (j testJobs) Extend(ctx context.Context, id string, by time.Duration) (jobs.LeaseSnapshot, error) {
	if _, err := j.own(ctx, id); err != nil {
		return jobs.LeaseSnapshot{}, err
	}
	return j.manager.Extend(ctx, j.sessionID, id, by)
}

func (j testJobs) Cancel(ctx context.Context, id string) (JobInfo, error) {
	if _, err := j.own(ctx, id); err != nil {
		return JobInfo{}, err
	}
	job, err := j.manager.Cancel(ctx, id)
	if err != nil {
		return JobInfo{}, err
	}
	return jobInfo(job), nil
}

func (j testJobs) List(ctx context.Context, limit int) ([]JobInfo, error) {
	found, err := j.manager.List(ctx, session.JobFilter{SessionID: j.sessionID, Limit: limit})
	if err != nil {
		return nil, err
	}
	out := make([]JobInfo, 0, len(found))
	for _, job := range found {
		out = append(out, jobInfo(job))
	}
	return out, nil
}

func (j testJobs) Active(ctx context.Context) ([]JobInfo, error) {
	found, err := j.manager.ActiveForRun(ctx, j.runID)
	if err != nil {
		return nil, err
	}
	out := make([]JobInfo, 0, len(found))
	for _, job := range found {
		out = append(out, jobInfo(job))
	}
	return out, nil
}

func (j testJobs) Wait(ctx context.Context, ids []string, timeout time.Duration) (JobInfo, bool, error) {
	for _, id := range ids {
		if _, err := j.own(ctx, id); err != nil {
			return JobInfo{}, false, err
		}
	}
	job, ok, err := j.manager.Wait(ctx, ids, timeout)
	if err != nil {
		return JobInfo{}, false, err
	}
	return jobInfo(job), ok, nil
}

func (j testJobs) own(ctx context.Context, id string) (session.Job, error) {
	job, err := j.manager.Get(ctx, id)
	if err != nil {
		return session.Job{}, err
	}
	if job.SessionID != j.sessionID {
		return session.Job{}, fmt.Errorf("job %s belongs to another session", id)
	}
	return job, nil
}

func jobInfo(job session.Job) JobInfo {
	return JobInfo{
		ID: job.ID, State: job.State, Command: job.Command, ExitCode: job.ExitCode, Error: job.Error,
		CreatedAt: job.CreatedAt, StartedAt: job.StartedAt, FinishedAt: job.FinishedAt,
	}
}

// jobSet is a full-policy toolset bound to one run's job queue.
func jobSet(t *testing.T, workspace string, controller func(*jobs.Manager) JobController) (*Set, *jobs.Manager) {
	t.Helper()
	set, manager, _ := jobStoreSet(t, workspace, controller)
	return set, manager
}

// jobStoreSet is jobSet with the store the queue writes to.
func jobStoreSet(t *testing.T, workspace string, controller func(*jobs.Manager) JobController) (*Set, *jobs.Manager, *session.Store) {
	t.Helper()
	stateDir := t.TempDir()
	store, err := session.Open(filepath.Join(stateDir, "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	// A job's session_id is a foreign key: the sessions these tools act for exist.
	for _, id := range []string{"session_a", "session_b"} {
		if err := store.Create(context.Background(), session.Session{ID: id, Goal: "jobs test"}); err != nil {
			t.Fatal(err)
		}
	}
	manager, err := jobs.New(jobs.Options{
		Store:    store,
		StateDir: stateDir,
		Limits: func() config.Execution {
			return config.Execution{MaxConcurrentJobs: 2, MaxQueuedJobs: 32, JobOutputBytes: 64 << 10, JobRetentionDays: 7}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Close() })
	set, err := New(Options{Workspace: workspace, Policy: PolicyFull, Jobs: controller(manager)})
	if err != nil {
		t.Fatal(err)
	}
	return set, manager, store
}

func decode(t *testing.T, result protocol.ToolResult) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal([]byte(result.Content), &out); err != nil {
		t.Fatalf("content %q: %v", result.Content, err)
	}
	return out
}

func TestShellBackgroundModeSubmitsAndReports(t *testing.T) {
	workspace := t.TempDir()
	set, _ := jobSet(t, workspace, func(manager *jobs.Manager) JobController {
		return testJobs{manager: manager, sessionID: "session_a", runID: "run_a", workspace: workspace}
	})
	result, err := set.Execute(context.Background(), "bash", map[string]any{
		"command": "echo background-output", "mode": "background",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !result.OK || !result.MutatesWorkspace {
		t.Fatalf("result=%+v", result)
	}
	out := decode(t, result)
	if _, echoed := out["command"]; echoed {
		t.Fatalf("the result repeats the command its call shows: %v", out)
	}
	// A hook replaced the command, so the call no longer shows what runs.
	replaced, err := set.Execute(protocol.WithReplacedArgs(context.Background()), "bash", map[string]any{"command": "echo <replaced>", "mode": "background"}, nil)
	if err != nil || decode(t, replaced)["command"] != "echo <replaced>" {
		t.Fatalf("result=%+v err=%v", replaced, err)
	}
	if out["mode"] != "background" || out["state"] != session.JobQueued || out["jobId"] == "" {
		t.Fatalf("background submit=%v", out)
	}
	id, _ := out["jobId"].(string)
	// The job runs on the queue; job_status reports it once it is done.
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		status, err := set.Execute(context.Background(), "job_status", map[string]any{"job_id": id}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if status.MutatesWorkspace {
			body := decode(t, status)
			if body["state"] != session.JobCompleted {
				t.Fatalf("terminal status=%v", body)
			}
			stdout, _ := body["stdout"].(map[string]any)
			if !strings.Contains(fmt.Sprint(stdout["head"]), "background-output") {
				t.Fatalf("stdout=%v", stdout)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("job did not finish")
}

// Output also records disposition. Track reads, not just which streams the result includes.
type waitOutputProbe struct {
	JobController
	reads        []string
	readErr      error
	readDeadline time.Time
	stale        bool
}

func (p *waitOutputProbe) Output(ctx context.Context, id string) (JobOutput, error) {
	p.reads = append(p.reads, id)
	p.readDeadline, _ = ctx.Deadline()
	if p.readErr != nil {
		return JobOutput{Stdout: JobStream{Head: "private partial output"}}, p.readErr
	}
	return p.JobController.Output(ctx, id)
}

func (p *waitOutputProbe) Get(ctx context.Context, id string) (JobInfo, error) {
	job, err := p.JobController.Get(ctx, id)
	if p.stale {
		job.State = session.JobRunning
	}
	return job, err
}

func TestJobWaitConsumesOnlyAuthorizedWinner(t *testing.T) {
	ws := t.TempDir()
	probe := &waitOutputProbe{}
	set, _ := jobSet(t, ws, func(m *jobs.Manager) JobController {
		probe.JobController = testJobs{manager: m, sessionID: "session_a", runID: "run_a", workspace: ws}
		return probe
	})
	var ids []any
	for _, command := range []string{"echo chosen; echo diagnostic >&2; exit 3", "echo unrelated"} {
		job, err := probe.Submit(t.Context(), command, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok, err := probe.Wait(t.Context(), []string{job.ID}, 10*time.Second); err != nil || !ok {
			t.Fatalf("job %s did not finish: %v", job.ID, err)
		}
		ids = append(ids, job.ID)
	}
	args := map[string]any{"job_ids": ids}
	metadata, err := set.Execute(t.Context(), "job_wait", args, nil)
	if err != nil || !metadata.OK || len(probe.reads) != 0 {
		t.Fatalf("metadata wait: %+v %v reads=%v", metadata, err, probe.reads)
	}
	if out := decode(t, metadata); out["finished"] != ids[0] || out["stdout"] != nil || out["stderr"] != nil || out["outputError"] != nil {
		t.Fatalf("unprivileged wait: %v", out)
	}
	deadline := time.Now().Add(10 * time.Second)
	ctx := protocol.WithToolDeadline(WithJobOutput(t.Context()), deadline)
	res, err := set.Execute(ctx, "job_wait", args, nil)
	if !probe.readDeadline.Equal(deadline) {
		t.Fatalf("output pull deadline %v, want %v", probe.readDeadline, deadline)
	}
	if err != nil || !res.OK || !res.MutatesWorkspace || len(probe.reads) != 1 || probe.reads[0] != ids[0] {
		t.Fatalf("winner: %+v %v reads=%v", res, err, probe.reads)
	}
	out := decode(t, res)
	if out["finished"] != ids[0] || out["exitCode"] != float64(3) || out["state"] != session.JobFailed || out["timedOut"] != false || len(out["jobs"].([]any)) != 2 {
		t.Fatalf("lost wait metadata: %v", out)
	}
	if strings.Count(res.Content, "chosen") != 1 || strings.Count(res.Content, "diagnostic") != 1 || strings.Contains(res.Content, "unrelated") || out["stdout"].(map[string]any)["tail"] != "" || out["stderr"].(map[string]any)["tail"] != "" {
		t.Fatalf("unexpected streams: %v", out)
	}
	probe.readErr = errors.New("private storage path")
	res, err = set.Execute(ctx, "job_wait", args, nil)
	if err != nil || !res.MutatesWorkspace || strings.Contains(res.Content, "private") {
		t.Fatalf("output failure exposed details or lost completion: %+v %v", res, err)
	}
	out = decode(t, res)
	if message, _ := out["outputError"].(string); message == "" || out["stdout"] != nil || out["stderr"] != nil || out["finished"] != ids[0] || out["state"] != session.JobFailed || out["exitCode"] != float64(3) || out["timedOut"] != false {
		t.Fatalf("missing completion or output failure: %v", out)
	}
	probe.readErr = context.Canceled
	if _, err := set.Execute(ctx, "job_wait", args, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("output cancellation swallowed: %v", err)
	}
	probe.stale, probe.reads, probe.readErr = true, nil, nil
	if _, err := set.Execute(ctx, "job_wait", args, nil); err == nil || len(probe.reads) != 0 {
		t.Fatalf("stale winner: err=%v reads=%v", err, probe.reads)
	}
}

// Wait selects the job while in grace. The scoped read sees either a
// terminal result or an extension that happened after the selection.
type leaseTransitionJobs struct {
	*waitOutputProbe
	jobLeases
	waits []time.Duration
}

func (j *leaseTransitionJobs) Wait(_ context.Context, ids []string, timeout time.Duration) (JobInfo, bool, error) {
	j.waits = append(j.waits, timeout)
	if len(j.waits) == 1 {
		time.Sleep(250 * time.Millisecond)
		return JobInfo{ID: ids[0], State: session.JobRunning}, false, nil
	}
	return JobInfo{}, false, nil
}

func (j *leaseTransitionJobs) Lease(id string) (jobs.LeaseSnapshot, bool) {
	return jobs.LeaseSnapshot{JobID: id, ExpiresAt: time.Now().Add(time.Minute)}, true
}

func TestJobWaitRevalidatesLeaseWinner(t *testing.T) {
	for _, state := range []string{session.JobFailed, session.JobRunning} {
		t.Run(state, func(t *testing.T) {
			job := JobInfo{ID: "selected", State: state}
			code := 9
			if job.Terminal() {
				job.ExitCode, job.Error = &code, "exit status 9"
			}
			queue := receiptJobs{winner: job, output: JobOutput{Stderr: JobStream{Head: "diagnostic", Total: 10}}}
			controller := &leaseTransitionJobs{waitOutputProbe: &waitOutputProbe{JobController: queue}}
			set, err := New(Options{Workspace: t.TempDir(), Policy: PolicyFull, Jobs: controller})
			if err != nil {
				t.Fatal(err)
			}
			synctest.Test(t, func(t *testing.T) {
				args := map[string]any{"job_ids": []any{job.ID}, "timeout_sec": 1}
				res, err := set.Execute(WithJobOutput(t.Context()), "job_wait", args, nil)
				if err != nil || !res.OK {
					t.Fatalf("wait: %+v %v", res, err)
				}
				got := decode(t, res)
				entry := got["jobs"].([]any)[0].(map[string]any)
				if got["leaseDecisionJobId"] != nil || entry["state"] != state || entry["jobId"] != job.ID {
					t.Fatalf("stale decision: %s", res.Content)
				}
				if job.Terminal() {
					if !res.MutatesWorkspace || len(controller.waits) != 1 || len(controller.reads) != 1 || controller.reads[0] != job.ID || got["finished"] != job.ID || got["state"] != state || got["exitCode"] != float64(code) || got["error"] != job.Error || got["timedOut"] != false || got["stderr"].(map[string]any)["head"] != "diagnostic" {
						t.Fatalf("lost completion: %s", res.Content)
					}
				} else if res.MutatesWorkspace || len(controller.waits) != 2 || controller.waits[1] != 750*time.Millisecond || len(controller.reads) != 0 || got["timedOut"] != true || got["finished"] != nil || entry["leaseEscalated"] != false {
					t.Fatalf("renewed lease: waits=%v reads=%v receipt=%s", controller.waits, controller.reads, res.Content)
				}
			})
		})
	}
}
func TestJobWaitReturnsTheFinishedJob(t *testing.T) {
	workspace := t.TempDir()
	set, _ := jobSet(t, workspace, func(manager *jobs.Manager) JobController {
		return testJobs{manager: manager, sessionID: "session_a", runID: "run_a", workspace: workspace}
	})
	submitted, err := set.Execute(context.Background(), "bash", map[string]any{
		"command": "sleep 0.2; exit 3", "mode": "background",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := decode(t, submitted)["jobId"].(string)
	result, err := set.Execute(context.Background(), "job_wait", map[string]any{
		"job_ids": []any{id}, "timeout_sec": float64(20),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	out := decode(t, result)
	if out["timedOut"] != false || out["finished"] != id || out["state"] != session.JobFailed {
		t.Fatalf("wait=%v", out)
	}
	if code, ok := out["exitCode"].(float64); !ok || int(code) != 3 {
		t.Fatalf("exit code=%v", out["exitCode"])
	}
	if !result.MutatesWorkspace {
		t.Fatal("a wait that reports a terminal job must count as a possible workspace change")
	}
}

func TestJobWaitTimesOutWithoutCancellingTheJob(t *testing.T) {
	workspace := t.TempDir()
	probe := &waitOutputProbe{}
	set, manager := jobSet(t, workspace, func(manager *jobs.Manager) JobController {
		probe.JobController = testJobs{manager: manager, sessionID: "session_a", runID: "run_a", workspace: workspace}
		return probe
	})
	submitted, err := set.Execute(context.Background(), "bash", map[string]any{
		"command": "sleep 30", "mode": "background",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := decode(t, submitted)["jobId"].(string)
	started := time.Now()
	result, err := set.Execute(WithJobOutput(t.Context()), "job_wait", map[string]any{
		"job_ids": []any{id}, "timeout_sec": float64(1),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Fatalf("job_wait took %s, want about its 1s timeout", elapsed)
	}
	out := decode(t, result)
	if out["timedOut"] != true || result.MutatesWorkspace || out["stdout"] != nil || out["stderr"] != nil || len(probe.reads) != 0 {
		t.Fatalf("wait=%v mutates=%v reads=%v", out, result.MutatesWorkspace, probe.reads)
	}
	job, err := manager.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if job.State != session.JobRunning {
		t.Fatalf("job state=%q after a timed-out wait, want running", job.State)
	}
	ctx, cancel := context.WithCancel(WithJobOutput(t.Context()))
	cancel()
	if _, err := set.Execute(ctx, "job_wait", map[string]any{"job_ids": []any{id}}, nil); !errors.Is(err, context.Canceled) || len(probe.reads) != 0 {
		t.Fatalf("cancelled wait: err=%v reads=%v", err, probe.reads)
	}
	if _, err := set.Execute(context.Background(), "job_cancel", map[string]any{"job_id": id}, nil); err != nil {
		t.Fatal(err)
	}
}

// job_wait never waits past the run's tool deadline: the reserve belongs to the answer.
func TestJobWaitIsBoundedByTheToolDeadline(t *testing.T) {
	workspace := t.TempDir()
	set, manager := jobSet(t, workspace, func(manager *jobs.Manager) JobController {
		return testJobs{manager: manager, sessionID: "session_a", runID: "run_a", workspace: workspace}
	})
	submitted, err := set.Execute(context.Background(), "bash", map[string]any{
		"command": "sleep 30", "mode": "background",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := decode(t, submitted)["jobId"].(string)
	ctx := protocol.WithToolDeadline(context.Background(), time.Now().Add(300*time.Millisecond))
	started := time.Now()
	result, err := set.Execute(ctx, "job_wait", map[string]any{
		"job_ids": []any{id}, "timeout_sec": float64(600),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(started); elapsed > 3*time.Second {
		t.Fatalf("job_wait ran %s past a 300ms tool deadline", elapsed)
	}
	if out := decode(t, result); out["timedOut"] != true {
		t.Fatalf("wait=%v", out)
	}
	if _, err := set.Execute(context.Background(), "job_cancel", map[string]any{"job_id": id}, nil); err != nil {
		t.Fatal(err)
	}
	_ = manager
}

func TestJobWaitWithoutIDsWaitsForTheRunsActiveJobs(t *testing.T) {
	workspace := t.TempDir()
	set, _ := jobSet(t, workspace, func(manager *jobs.Manager) JobController {
		return testJobs{manager: manager, sessionID: "session_a", runID: "run_a", workspace: workspace}
	})
	if result, err := set.Execute(context.Background(), "job_wait", map[string]any{}, nil); err != nil || !result.OK {
		t.Fatalf("idle wait: %+v err=%v", result, err)
	}
	submitted, err := set.Execute(context.Background(), "bash", map[string]any{
		"command": "sleep 0.2", "mode": "background",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := decode(t, submitted)["jobId"].(string)
	result, err := set.Execute(context.Background(), "job_wait", map[string]any{"timeout_sec": float64(20)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	out := decode(t, result)
	if out["finished"] != id || out["state"] != session.JobCompleted {
		t.Fatalf("wait=%v", out)
	}
}

func TestJobListAndCancel(t *testing.T) {
	workspace := t.TempDir()
	set, _ := jobSet(t, workspace, func(manager *jobs.Manager) JobController {
		return testJobs{manager: manager, sessionID: "session_a", runID: "run_a", workspace: workspace}
	})
	submitted, err := set.Execute(context.Background(), "bash", map[string]any{
		"command": "sleep 30", "mode": "background",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := decode(t, submitted)["jobId"].(string)
	list, err := set.Execute(context.Background(), "job_list", map[string]any{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	body := decode(t, list)
	entries, _ := body["jobs"].([]any)
	if len(entries) != 1 {
		t.Fatalf("job_list=%v", body)
	}
	entry, _ := entries[0].(map[string]any)
	if entry["jobId"] != id || entry["command"] != "sleep 30" {
		t.Fatalf("job_list entry=%v", entry)
	}
	cancelled, err := set.Execute(context.Background(), "job_cancel", map[string]any{"job_id": id}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if out := decode(t, cancelled); out["state"] != session.JobCancelled || out["cancelled"] != true {
		t.Fatalf("cancel=%v", out)
	}
}

func TestJobToolsRefuseAnotherSessionsJob(t *testing.T) {
	workspace := t.TempDir()
	managerState := t.TempDir()
	store, err := session.Open(filepath.Join(managerState, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for _, id := range []string{"session_a", "session_b"} {
		if err := store.Create(context.Background(), session.Session{ID: id, Goal: "jobs test"}); err != nil {
			t.Fatal(err)
		}
	}
	manager, err := jobs.New(jobs.Options{
		Store:    store,
		StateDir: managerState,
		Limits: func() config.Execution {
			return config.Execution{MaxConcurrentJobs: 1, MaxQueuedJobs: 8, JobOutputBytes: 64 << 10, JobRetentionDays: 7}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	other, err := manager.Submit(context.Background(), jobs.Spec{
		Command: "sleep 30", Workspace: workspace, SessionID: "session_b", Source: session.JobSourceAgent,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Cancel(context.Background(), other.ID)
	set, err := New(Options{Workspace: workspace, Policy: PolicyFull, Jobs: testJobs{
		manager: manager, sessionID: "session_a", runID: "run_a", workspace: workspace,
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"job_status", "job_output", "job_cancel", "job_extend"} {
		_, err := set.Execute(context.Background(), tool, map[string]any{"job_id": other.ID}, nil)
		if err == nil || !strings.Contains(err.Error(), "another session") {
			t.Fatalf("%s: err=%v, want a refusal naming the other session", tool, err)
		}
	}
	if _, err := set.Execute(WithJobOutput(t.Context()), "job_wait", map[string]any{"job_ids": []any{other.ID}}, nil); err == nil {
		t.Fatal("job_wait accepted another session's job")
	}
	// The other session's own tools see it.
	own, err := New(Options{Workspace: workspace, Policy: PolicyFull, Jobs: testJobs{
		manager: manager, sessionID: "session_b", runID: "run_b", workspace: workspace,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if result, err := own.Execute(context.Background(), "job_status", map[string]any{"job_id": other.ID}, nil); err != nil || !result.OK {
		t.Fatalf("owner status: %+v err=%v", result, err)
	}
}

// Without a job controller the shell tool has no background mode and no job tools are offered.
func TestNoJobToolsWithoutAController(t *testing.T) {
	set, err := New(Options{Workspace: t.TempDir(), Policy: PolicyFull})
	if err != nil {
		t.Fatal(err)
	}
	for _, spec := range set.Specs(nil) {
		switch spec.Name {
		case "bash":
			properties, _ := spec.Parameters["properties"].(map[string]any)
			if _, ok := properties["mode"]; ok {
				t.Fatal("shell offers a background mode without a job queue")
			}
			if _, ok := properties["yield_sec"]; ok {
				t.Fatal("shell offers early promotion without a job queue")
			}
		case "job_status", "job_output", "job_wait", "job_cancel", "job_extend", "job_list":
			t.Fatalf("%s registered without a job queue", spec.Name)
		}
	}
}

// A background job is an exec tool: a policy that withholds commands withholds the job tools too.
func TestJobToolsAreExecPermission(t *testing.T) {
	workspace := t.TempDir()
	set, _ := jobSet(t, workspace, func(manager *jobs.Manager) JobController {
		return testJobs{manager: manager, sessionID: "session_a", runID: "run_a", workspace: workspace}
	})
	seen := map[string]bool{}
	for _, spec := range set.Specs(nil) {
		if strings.HasPrefix(spec.Name, "job_") {
			seen[spec.Name] = true
			if spec.Permission != "exec" {
				t.Fatalf("%s permission=%q, want exec", spec.Name, spec.Permission)
			}
		}
	}
	if len(seen) != 6 {
		t.Fatalf("registered job tools=%v", seen)
	}
	for _, name := range []string{"job_status", "job_output", "job_wait", "job_cancel", "job_extend", "job_list"} {
		if !seen[name] {
			t.Fatalf("missing %s in registered job tools=%v", name, seen)
		}
	}
	readOnly, err := New(Options{Workspace: workspace, Policy: PolicyWorkspace, Jobs: testJobs{
		manager: nil, sessionID: "session_a", runID: "run_a", workspace: workspace,
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, spec := range readOnly.Specs(nil) {
		if strings.HasPrefix(spec.Name, "job_") {
			t.Fatalf("%s offered under the workspace policy", spec.Name)
		}
	}
}

func TestNonRenewableControllerReceivesFiniteLifetime(t *testing.T) {
	ws := t.TempDir()
	s, m := jobSet(t, ws, func(m *jobs.Manager) JobController {
		return struct{ JobController }{testJobs{manager: m, sessionID: "session_a", runID: "run_a", workspace: ws}}
	})
	if _, ok := findSpec(s.Specs(nil), "job_extend"); ok {
		t.Fatal("legacy controller offered job_extend")
	}
	result, err := s.Execute(t.Context(), "bash", map[string]any{"mode": "background", "command": "echo bounded"}, nil)
	if err != nil || !result.OK {
		t.Fatalf("submit: %+v %v", result, err)
	}
	j, err := m.Get(t.Context(), decode(t, result)["jobId"].(string))
	if err != nil || j.Timeout != time.Hour {
		t.Fatalf("legacy job timeout = %s, want one hour: %v", j.Timeout, err)
	}
}

func TestBackgroundShellHardDeadlines(t *testing.T) {
	ws := t.TempDir()
	s, m := jobSet(t, ws, func(m *jobs.Manager) JobController {
		return testJobs{manager: m, sessionID: "session_a", runID: "run_a", workspace: ws}
	})
	for _, tc := range []struct {
		name       string
		host, tool time.Duration
	}{
		{"host sooner", 10 * time.Second, 20 * time.Second},
		{"tool sooner", 20 * time.Second, 10 * time.Second},
		{"even a later deadline is hard", 2 * time.Hour, 3 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := time.Now()
			ctx, cancel := context.WithDeadline(t.Context(), start.Add(tc.host))
			defer cancel()
			ctx = protocol.WithToolDeadline(ctx, start.Add(tc.tool))
			r, err := s.Execute(ctx, "bash", map[string]any{"mode": "background", "command": "echo hard"}, nil)
			if err != nil || !r.OK {
				t.Fatalf("submit: %+v %v", r, err)
			}
			j, err := m.Get(ctx, decode(t, r)["jobId"].(string))
			cap := min(tc.host, tc.tool, time.Hour)
			if err != nil || j.Timeout > cap || j.Timeout < cap-time.Since(start)-time.Millisecond {
				t.Fatalf("job lifetime %s, want at most %s from submission: %v", j.Timeout, cap, err)
			}
		})
	}
}

func TestBackgroundShellLifetimeCeiling(t *testing.T) {
	ws := t.TempDir()
	set, manager := jobSet(t, ws, func(m *jobs.Manager) JobController {
		return testJobs{manager: m, sessionID: "session_a", runID: "run_a", workspace: ws}
	})
	for _, tc := range []struct {
		name string
		sec  float64
		want time.Duration
	}{
		{"renewable", 0, 0}, {"shorter", 7, 7 * time.Second},
		{"longer than lease", 7200, config.DefaultShellMaxTimeoutSeconds * time.Second},
		{"equal to lease", 3600, config.DefaultShellMaxTimeoutSeconds * time.Second},
		{"equal to cap", config.DefaultShellMaxTimeoutSeconds, config.DefaultShellMaxTimeoutSeconds * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := map[string]any{"mode": "background", "command": "echo bounded"}
			if tc.sec != 0 {
				args["timeout_sec"] = tc.sec
			}
			r, err := set.Execute(context.Background(), "bash", args, nil)
			if err != nil || !r.OK {
				t.Fatalf("submit: %+v %v", r, err)
			}
			id := decode(t, r)["jobId"].(string)
			j, err := manager.Get(context.Background(), id)
			if err != nil || j.Timeout != tc.want {
				t.Fatalf("persisted lifetime %v, want %v: %v", j.Timeout, tc.want, err)
			}
		})
	}
}
