package toolset

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/edynasty/LumenCortex/internal/jobs"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/shell"
	"github.com/edynasty/LumenCortex/protocol"
)

const (
	// jobListLimit bounds job_list: a run's recent jobs, newest first.
	jobListLimit = 20
	// maxJobWaitSeconds bounds job_wait's own timeout; the tool deadline bounds it further.
	maxJobWaitSeconds = 3600
)

// JobInfo is one background job as a tool sees it: the durable record, without the command's output.
type JobInfo struct {
	ID         string
	State      string
	Command    string
	ExitCode   *int
	Error      string
	CreatedAt  time.Time
	StartedAt  time.Time
	FinishedAt time.Time
}

// Terminal reports whether no further transition follows the job's state.
func (j JobInfo) Terminal() bool {
	switch j.State {
	case "completed", "failed", "timed_out", "cancelled", "outcome_unknown":
		return true
	}
	return false
}

// Duration is how long the job ran, or has been running.
func (j JobInfo) Duration(now time.Time) time.Duration {
	if j.StartedAt.IsZero() {
		return 0
	}
	end := j.FinishedAt
	if end.IsZero() {
		end = now
	}
	return end.Sub(j.StartedAt)
}

// JobStream is one bounded stream of a job's output: its head, its tail, the byte total the command
// produced and whether anything between them was cut.
type JobStream struct {
	Head      string `json:"head"`
	Tail      string `json:"tail"`
	Total     int64  `json:"total"`
	Truncated bool   `json:"truncated"`
	// Omitted is how many bytes between the head and the tail were cut.
	Omitted int64 `json:"omitted"`
}

// JobOutput carries the job snapshot that was read with the streams. A
// terminal snapshot also identifies the disposition acknowledged by Output.
type JobOutput struct {
	Job    JobInfo
	Stdout JobStream
	Stderr JobStream
}

// JobController is the background job queue of the run's session, bound per run by the runtime. Get,
// Output and Cancel refuse a job of another session; Active is this run's queued and running jobs.
type JobController interface {
	Submit(ctx context.Context, command string, timeout time.Duration) (JobInfo, error)
	Promote(ctx context.Context, command string, timeout time.Duration, p *shell.Foreground) (JobInfo, error)
	Get(ctx context.Context, id string) (JobInfo, error)
	Output(ctx context.Context, id string) (JobOutput, error)
	Cancel(ctx context.Context, id string) (JobInfo, error)
	List(ctx context.Context, limit int) ([]JobInfo, error)
	Active(ctx context.Context) ([]JobInfo, error)
	// Wait reports a terminal job with true, a lease needing attention with
	// a running job and false, or timeout with an empty job and false.
	Wait(ctx context.Context, ids []string, timeout time.Duration) (JobInfo, bool, error)
}

// Only a controller that owns renewable leases may receive a zero lifetime.
// Legacy controllers still get a finite timeout and never offer job_extend.
type jobLeases interface {
	Lease(id string) (jobs.LeaseSnapshot, bool)
	Extend(ctx context.Context, id string, by time.Duration) (jobs.LeaseSnapshot, error)
}

type jobOutputKey struct{}

// WithJobOutput permits job_wait to consume the finished job's output on a step
// that also offers job_status or job_output. Other waits return metadata only.
func WithJobOutput(ctx context.Context) context.Context {
	return context.WithValue(ctx, jobOutputKey{}, true)
}

// registerJobTools adds the background job tools and the shell tool's background mode. They are exec
// tools, registered exactly where shell is: a policy that withholds commands withholds these too.
func (s *Set) registerJobTools() {
	s.add(protocol.ToolSpec{
		Name: "job_status",
		Description: "Read one background job of this session: its state, lease if renewable, exit code, duration and the head and tail " +
			"of its output (bounded; a running job's output is partial).",
		Permission: "exec",
		Parameters: obj(map[string]any{"job_id": str()}, "job_id"),
	}, s.jobStatus)
	s.add(protocol.ToolSpec{Name: "job_output", Description: "Read the bounded stdout and stderr of this session's job; consuming a terminal result records its disposition.", Permission: "exec", Parameters: obj(map[string]any{"job_id": str()}, "job_id")}, s.jobStatus)
	s.add(protocol.ToolSpec{
		Name: "job_wait",
		Description: "Wait until a named job ends or needs a lease decision (all active jobs of this run if no id is given). " +
			"Returns states, active leases and, when job_status or job_output is available, the finished job's " +
			"bounded stdout and stderr (head and tail). A wait timeout (timeout_sec or the run's remaining time) " +
			"returns no output and never cancels the job.",
		Permission: "exec",
		Parameters: obj(map[string]any{
			"job_ids":     map[string]any{"type": "array", "items": str(), "maxItems": 32},
			"timeout_sec": map[string]any{"type": "integer", "minimum": 1, "maximum": maxJobWaitSeconds},
		}),
	}, s.jobWait)
	s.add(protocol.ToolSpec{
		Name:        "job_cancel",
		Description: "Cancel a background job of this session: a queued job never starts, a running one has its process group killed.",
		Permission:  "exec",
		Parameters:  obj(map[string]any{"job_id": str()}, "job_id"),
	}, s.jobCancel)
	if s.leases != nil {
		s.add(protocol.ToolSpec{
			Name:        "job_extend",
			Description: "Extend a running job's renewable lease in this session. Omit seconds or pass 0 for one configured lease. Cannot override timeout_sec or a run deadline.",
			Permission:  "exec",
			Parameters: obj(map[string]any{
				"job_id":  str(),
				"seconds": map[string]any{"type": "integer", "minimum": 0, "maximum": maxShellTimeoutSeconds},
			}, "job_id"),
		}, s.jobExtend)
	}
	s.add(protocol.ToolSpec{
		Name: "job_list",
		Description: "List this session's recent background jobs, newest first, with their states: the record of what " +
			"was started and how it ended.",
		Permission: "exec",
		Parameters: obj(map[string]any{}),
	}, s.jobList)
}

// runShellBackground submits an explicitly backgrounded command and returns its durable id.
func (s *Set) runShellBackground(ctx context.Context, command string, timeout time.Duration) (protocol.ToolResult, error) {
	job, err := s.jobs.Submit(ctx, command, timeout)
	if err != nil {
		return protocol.ToolResult{}, err
	}
	out := map[string]any{"jobId": job.ID, "state": job.State, "mode": "background"}
	if protocol.ReplacedArgs(ctx) {
		out["command"] = command
	}
	return protocol.ToolResult{
		OK:               true,
		Content:          jobReceipt(ctx, out),
		MutatesWorkspace: true,
	}, nil
}

// Wait can be metadata-only. Never include lease tails, commands, or another
// output read in this projection; job_status reads the streams separately.
func leaseFields(out map[string]any, lease jobs.LeaseSnapshot) {
	out["leaseExpiresAt"] = lease.ExpiresAt.UTC()
	out["leaseRenewals"] = lease.Renewals
	out["leaseEscalated"] = lease.Escalated
	out["recentOutputBytes"] = lease.RecentBytes
	out["interactivePrompt"] = lease.Interactive
}

func (s *Set) addLease(out map[string]any, id string) (escalated bool) {
	if s.leases != nil {
		if lease, ok := s.leases.Lease(id); ok {
			leaseFields(out, lease)
			return lease.Escalated
		}
	}
	return false
}

func (s *Set) jobExtend(ctx context.Context, args map[string]any, _ func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	if err := ctx.Err(); err != nil {
		return protocol.ToolResult{}, err
	}
	for key := range args {
		if key != "job_id" && key != "seconds" {
			return rejectedToolCall("unexpected job_extend argument")
		}
	}
	id, _ := args["job_id"].(string)
	if id == "" {
		return rejectedToolCall("job_id is required")
	}
	var by time.Duration
	if raw, present := args["seconds"]; present {
		seconds, ok := wholeArg(raw)
		if !ok || seconds < 0 || seconds > maxShellTimeoutSeconds {
			return rejectedToolCall(fmt.Sprintf("seconds must be an integer between 0 and %d", maxShellTimeoutSeconds))
		}
		by = time.Duration(seconds) * time.Second
	}
	if deadline, limited := protocol.ToolDeadline(ctx); limited {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, deadline)
		defer cancel()
	}
	lease, err := s.leases.Extend(ctx, id, by)
	if errors.Is(err, session.ErrNotFound) {
		return rejectedToolCall("no running job with a renewable lease in this session for this job_id")
	}
	if err != nil {
		return protocol.ToolResult{}, err
	}
	out := map[string]any{"jobId": id, "state": "running"}
	leaseFields(out, lease)
	return protocol.ToolResult{OK: true, Content: jobReceipt(ctx, out), MutatesWorkspace: true}, nil
}

func (s *Set) jobStatus(ctx context.Context, args map[string]any, _ func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	id := stringArg(args, "job_id")
	if id == "" {
		return protocol.ToolResult{}, errors.New("job_id is required")
	}
	out, err := s.jobs.Output(ctx, id)
	if err != nil {
		return protocol.ToolResult{}, err
	}
	job := out.Job
	content := map[string]any{
		"jobId":      job.ID,
		"state":      job.State,
		"command":    job.Command,
		"durationMs": job.Duration(time.Now().UTC()).Milliseconds(),
		"stdout":     jobStream(out.Stdout),
		"stderr":     jobStream(out.Stderr),
	}
	if job.State == "running" {
		s.addLease(content, job.ID)
	}
	if job.ExitCode != nil {
		content["exitCode"] = *job.ExitCode
	}
	if job.Error != "" {
		content["error"] = job.Error
	}
	return protocol.ToolResult{
		OK:               true,
		Content:          jobReceipt(ctx, content),
		MutatesWorkspace: job.Terminal(),
	}, nil
}

func (s *Set) jobWait(ctx context.Context, args map[string]any, _ func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	var ids []string
	if raw, ok := args["job_ids"]; ok && raw != nil {
		items, ok := raw.([]any)
		if !ok {
			return protocol.ToolResult{}, errors.New("job_ids must be an array of job ids")
		}
		for _, item := range items {
			id, _ := item.(string)
			if id == "" {
				return protocol.ToolResult{}, errors.New("job_ids must not contain an empty id")
			}
			ids = append(ids, id)
		}
	}
	timeout := 60 * time.Second
	if _, present := args["timeout_sec"]; present {
		seconds := intArg(args, "timeout_sec", 0)
		if seconds < 1 || seconds > maxJobWaitSeconds {
			return protocol.ToolResult{}, fmt.Errorf("timeout_sec must be an integer between 1 and %d", maxJobWaitSeconds)
		}
		timeout = time.Duration(seconds) * time.Second
	}
	// The run's deadline wins: job_wait must leave the run its reserve to deliver.
	if deadline, ok := protocol.ToolDeadline(ctx); ok {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return protocol.ToolResult{
				OK:      true,
				Content: `{"timedOut":true,"reason":"the run has no time left for waiting"}`,
			}, nil
		}
		if remaining < timeout {
			timeout = remaining
		}
	}
	if len(ids) == 0 {
		active, err := s.jobs.Active(ctx)
		if err != nil {
			return protocol.ToolResult{}, err
		}
		if len(active) == 0 {
			content, _ := json.Marshal(map[string]any{
				"timedOut": false,
				"active":   false,
				"message":  "this run has no queued or running jobs",
			})
			return protocol.ToolResult{OK: true, Content: string(content)}, nil
		}
		for _, job := range active {
			ids = append(ids, job.ID)
		}
	}
	until := time.Now().Add(timeout)
	states := make([]map[string]any, 0, len(ids))
	var finished JobInfo
	var ok, terminal bool
	for {
		if err := ctx.Err(); err != nil {
			return protocol.ToolResult{}, err
		}
		winner, done, err := s.jobs.Wait(ctx, ids, timeout)
		if err != nil {
			return protocol.ToolResult{}, err
		}
		states = states[:0]
		terminal = false
		var selected JobInfo
		var escalated bool
		for _, id := range ids {
			job, err := s.jobs.Get(ctx, id)
			if err != nil {
				return protocol.ToolResult{}, err
			}
			entry := map[string]any{"jobId": job.ID, "state": job.State}
			inGrace := job.State == session.JobRunning && s.addLease(entry, job.ID)
			if job.ExitCode != nil {
				entry["exitCode"] = *job.ExitCode
			}
			states = append(states, entry)
			terminal = terminal || job.Terminal()
			if id == winner.ID && job.ID == id {
				selected, escalated = job, inGrace
			}
		}
		if done && (!selected.Terminal() || selected.State != winner.State) {
			return protocol.ToolResult{}, errors.New("job_wait could not verify the finished job")
		}
		if winner.ID == "" {
			break
		}
		if selected.ID == "" || !done && winner.State != session.JobRunning {
			return protocol.ToolResult{}, errors.New("job_wait could not verify the selected job")
		}
		// A selected lease may finish or be extended before the scoped read.
		// Only the former can consume output; renewal keeps the original deadline.
		if selected.Terminal() || escalated {
			finished, ok = selected, selected.Terminal()
			break
		}
		timeout = time.Until(until)
		if timeout <= 0 {
			break
		}
	}
	sort.SliceStable(states, func(i, j int) bool { return fmt.Sprint(states[i]["jobId"]) < fmt.Sprint(states[j]["jobId"]) })
	content := map[string]any{
		"timedOut": !ok && finished.ID == "",
		"jobs":     states,
	}
	if !ok && finished.ID != "" {
		content["leaseDecisionJobId"] = finished.ID
	}
	if ok {
		content["finished"] = finished.ID
		content["state"] = finished.State
		if finished.ExitCode != nil {
			content["exitCode"] = *finished.ExitCode
		}
		if finished.Error != "" {
			content["error"] = finished.Error
		}
		if ctx.Value(jobOutputKey{}) != nil {
			if err := ctx.Err(); err != nil {
				return protocol.ToolResult{}, err
			}
			// Wait and ownership checks can spend the remaining command window.
			// Do not start a disposition write after it closes.
			pull := ctx
			if deadline, limited := protocol.ToolDeadline(ctx); limited {
				var cancel context.CancelFunc
				pull, cancel = context.WithDeadline(ctx, deadline)
				defer cancel()
			}
			var out JobOutput
			err := pull.Err()
			if err == nil {
				out, err = s.jobs.Output(pull, finished.ID)
			}
			switch {
			case err == nil:
				content["stdout"], content["stderr"] = jobStream(out.Stdout), jobStream(out.Stderr)
			case ctx.Err() != nil:
				return protocol.ToolResult{}, ctx.Err()
			case errors.Is(pull.Err(), context.DeadlineExceeded):
				content["outputError"] = "The job finished, but the tool deadline left no time to read its output."
			case errors.Is(err, context.Canceled):
				return protocol.ToolResult{}, context.Canceled
			case errors.Is(err, context.DeadlineExceeded):
				return protocol.ToolResult{}, context.DeadlineExceeded
			default:
				// Never include a partial stream or a storage error in the transcript.
				content["outputError"] = "The job finished, but its output could not be read."
			}
		}
	}
	return protocol.ToolResult{
		OK:               true,
		Content:          jobReceipt(ctx, content),
		MutatesWorkspace: terminal,
	}, nil
}

func (s *Set) jobCancel(ctx context.Context, args map[string]any, _ func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	id := stringArg(args, "job_id")
	if id == "" {
		return protocol.ToolResult{}, errors.New("job_id is required")
	}
	job, err := s.jobs.Cancel(ctx, id)
	if err != nil {
		return protocol.ToolResult{}, err
	}
	content, _ := json.Marshal(map[string]any{
		"jobId":     job.ID,
		"state":     job.State,
		"cancelled": job.State == "cancelled",
	})
	return protocol.ToolResult{OK: true, Content: string(content), MutatesWorkspace: true}, nil
}

func (s *Set) jobList(ctx context.Context, _ map[string]any, _ func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	jobs, err := s.jobs.List(ctx, jobListLimit)
	if err != nil {
		return protocol.ToolResult{}, err
	}
	now := time.Now().UTC()
	out := make([]map[string]any, 0, len(jobs))
	for _, job := range jobs {
		entry := map[string]any{
			"jobId":      job.ID,
			"state":      job.State,
			"command":    job.Command,
			"durationMs": job.Duration(now).Milliseconds(),
		}
		if job.ExitCode != nil {
			entry["exitCode"] = *job.ExitCode
		}
		if job.Error != "" {
			entry["error"] = job.Error
		}
		out = append(out, entry)
	}
	content, _ := json.Marshal(map[string]any{"jobs": out, "count": len(out)})
	return protocol.ToolResult{OK: true, Content: string(content)}, nil
}

func jobStream(stream JobStream) map[string]any {
	// The runtime's read cap may be lower than the retention cap, even
	// on a running job whose underlying capture has not truncated yet.
	if stream.Omitted > 0 {
		head := receiptPrefix(stream.Head, len(stream.Head))
		tail := receiptSuffix(stream.Tail, len(stream.Tail))
		stream.Omitted += int64(len(stream.Head) + len(stream.Tail) - len(head) - len(tail))
		stream.Head, stream.Tail, stream.Truncated = head, tail, true
	}
	view := streamView(stream.Head, stream.Tail, stream.Total, stream.Truncated)
	view["omitted"] = stream.Omitted
	return view
}

// streamView is one captured stream as a tool result carries it. The capture's head and tail overlap
// when the whole output fits in them; the view then holds the output once, in head. A capture whose
// parts do not prove an overlap (a stale total, a gap) is returned as it is.
func streamView(head, tail string, total int64, truncated bool) map[string]any {
	overlap := int64(len(head)+len(tail)) - total
	if tail != "" && overlap >= 0 && total >= int64(max(len(head), len(tail))) &&
		head[int64(len(head))-overlap:] == tail[:overlap] {
		head, tail, truncated = head+tail[overlap:], "", false
	}
	return map[string]any{"head": head, "tail": tail, "total": total, "truncated": truncated}
}
