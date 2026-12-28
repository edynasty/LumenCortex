package runtime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

// Explicit step exhaustion ends a run with a live job; cleanup cancels that job while preserving
// host-owned jobs and the next Start's resource index.
func TestRunJobsGateCancelAndIndexRow(t *testing.T) {
	engine, _ := trustedProject(t, `{}`, false)
	ctx := context.Background()
	handle, err := engine.NewSession(ctx, SessionOptions{Goal: "build"})
	if err != nil {
		t.Fatal(err)
	}
	var corrections []string
	provider := &exitProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if last := req.Messages[len(req.Messages)-1]; last.Role == "user" && strings.HasPrefix(last.Content, "Completion refused") {
			corrections = append(corrections, last.Content)
		}
		if n == 1 {
			args, _ := json.Marshal(map[string]string{"command": "sleep 30", "mode": "background"})
			return protocol.ProviderResponse{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "bg1", Name: "bash", Arguments: args}}}, FinishReason: "tool_calls"}, nil
		}
		return protocol.ProviderResponse{Message: protocol.Message{Content: "done"}, FinishReason: "stop"}, nil
	}}
	result, err := engine.runAgentWith(ctx, handle.ID, provider, AgentOptions{Input: "build it", Policy: "full", MaxSteps: 8})
	if err == nil || result.Status != "interrupted" {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if len(corrections) != 6 || !strings.Contains(corrections[0], "sleep 30") || provider.n != 8 {
		t.Fatalf("requests=%d corrections=%q, want explicit step exhaustion", provider.n, corrections)
	}
	jobs, err := engine.Jobs(ctx, JobQuery{SessionID: handle.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 1 || jobs[0].State != session.JobCancelled || jobs[0].Error != "run_ended" {
		t.Fatalf("jobs after the run = %+v, want one cancelled with run_ended", jobs)
	}

	host, err := engine.SubmitJob(ctx, JobRequest{SessionID: handle.ID, Command: "sleep 30"})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.CancelJob(ctx, host.ID)
	waitJobState(t, engine, host.ID, session.JobRunning, 20*time.Second)
	now := time.Now().UTC()
	prior := session.Job{ID: "job_prior_unknown", Kind: "shell", Source: session.JobSourceAgent, Workspace: engine.workspace,
		SessionID: handle.ID, RunID: "prior-run", State: session.JobOutcomeUnknown, Command: "printf replayed > must-not-replay",
		RunnerID: "fixture", RunnerPID: os.Getpid(), CreatedAt: now, StartedAt: now, FinishedAt: now}
	if err := engine.store.InsertJob(ctx, prior, 0, 0); err != nil {
		t.Fatal(err)
	}
	next := &recordingProvider{final: "checked"}
	if _, err := engine.runAgentWith(ctx, handle.ID, next, AgentOptions{Input: "carry on", Policy: "read-only", MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}
	var row string
	for _, m := range next.requests[0].Messages {
		if strings.HasPrefix(m.Content, jobsIndexPrefix) {
			row = m.Content
		}
	}
	if !strings.Contains(row, host.ID+" running (sleep 30)") || strings.Contains(row, jobs[0].ID) {
		t.Fatalf("jobs row = %q, want the running host job and not the cancelled one", row)
	}
	if !strings.Contains(row, prior.ID+" outcome_unknown ("+prior.Command+")") {
		t.Fatalf("jobs row = %q, want the prior run's outcome_unknown job as an entry", row)
	}
	after, err := engine.store.GetJob(ctx, prior.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.State != session.JobOutcomeUnknown || after.RunnerID != prior.RunnerID || !after.FinishedAt.Equal(prior.FinishedAt) {
		t.Fatalf("prior job after resume = %+v, want its terminal outcome_unknown state unchanged", after)
	}
	if _, err := os.Stat(filepath.Join(engine.workspace, "must-not-replay")); !os.IsNotExist(err) {
		t.Fatalf("the prior run's command was replayed: %v", err)
	}
	if job, _ := engine.Job(ctx, host.ID); job.State != session.JobRunning {
		t.Fatalf("host job state after a run = %q: a run cancels only its own jobs", job.State)
	}
}

func TestRunJobsReportUsesLastRequestAfterSettlement(t *testing.T) {
	skipWithoutSh(t)
	e, _ := trustedProject(t, `{}`, false)
	h := newTestSession(t, e, "report the background result")
	workflow := json.RawMessage(`{"id":"run","entry":"start","actions":{
		"start":{"allowedTools":["bash"],"outcomes":[{"when":{"tool":"bash","ok":true},"set":{"started":true}}],
		"completeWhen":{"fact":"started"},"routes":[{"to":"report"}]},
		"report":{"terminal":true,"allowedTools":[]}}}`)
	p := &exitProvider{fn: func(ctx context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if n == 1 {
			args := json.RawMessage(`{"command":"printf hidden-output; exit 7","mode":"background"}`)
			return protocol.ProviderResponse{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "launch", Name: "bash", Arguments: args}}}, FinishReason: "tool_calls"}, nil
		}
		if len(req.Tools) != 0 {
			t.Fatalf("report gained tools: %v", req.Tools)
		}
		for _, m := range req.Messages {
			if m.Origin == protocol.OriginRuntimeNotice && strings.Contains(m.Content, `"source":"job"`) && strings.Contains(m.Content, `"status":"failed"`) {
				return finalResponse("job failed"), nil
			}
		}
		return finalResponse("no result yet"), nil
	}}
	result, err := e.runAgentWith(t.Context(), h.ID, p, AgentOptions{Policy: "full", MaxSteps: 2, Workflow: workflow})
	if err != nil || result.Final != "job failed" || p.n != 2 || result.Spend.ToolCalls != 1 {
		t.Fatalf("report consumed an extra step or missed the job: %+v %v", result, err)
	}
	marks, err := e.store.TaskNotifications(t.Context(), h.ID)
	if err != nil || len(marks) != 1 || marks[0].AckRequestID == "" || marks[0].Disposition != "" {
		t.Fatalf("waiting should deliver metadata without reading output: %+v %v", marks, err)
	}
}

// The job reaches a terminal state after admission but before the answer.
// No active row remains by the time the completion gate runs.
func TestRunJobsNoticeRacesFinal(t *testing.T) {
	e, _ := trustedProject(t, `{}`, false)
	for _, tc := range []struct {
		name        string
		interactive bool
		steps       int
		want        string
	}{
		{"task", false, 2, "corrected"},
		{"no remaining step", false, 1, ""},
		{"ordinary conversation", true, 1, "initial"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestSession(t, e, "check the background result")
			p := &exitProvider{fn: func(ctx context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				if n == 1 {
					row, err := e.store.Get(ctx, h.ID)
					if err != nil {
						t.Fatal(err)
					}
					job := session.Job{ID: "job_" + h.ID, SessionID: h.ID, RunID: row.CurrentRunID, Source: session.JobSourceAgent,
						State: session.JobRunning, Workspace: e.workspace, Command: "private-command", CreatedAt: time.Now(), RunnerID: "peer", RunnerPID: os.Getpid()}
					if err := e.store.InsertJob(ctx, job, 0, 0); err != nil {
						t.Fatal(err)
					}
					if changed, err := e.store.UpdateJob(ctx, job.ID, job.State, session.JobChange{State: session.JobFailed}); err != nil || !changed {
						t.Fatalf("job transition: %t %v", changed, err)
					}
					req.OnDelta(protocol.StreamDelta{Thought: "display-only"})
					return finalResponse("initial"), nil
				}
				var notices, corrections int
				for _, m := range req.Messages {
					if strings.Contains(m.Content, "private-command") || strings.Contains(m.Content, "display-only") {
						t.Fatal("command or display thought entered correction context")
					}
					if m.Origin == protocol.OriginRuntimeNotice && strings.Contains(m.Content, `"status":"failed"`) {
						notices++
					}
					if m.Origin == protocol.OriginCompletionBlocked {
						corrections++
					}
				}
				if notices != 1 || corrections != 1 {
					t.Fatalf("notices=%d corrections=%d", notices, corrections)
				}
				return finalResponse("corrected"), nil
			}}
			result, err := e.runAgentWith(t.Context(), h.ID, p, AgentOptions{Policy: "full", MaxSteps: tc.steps, Interactive: tc.interactive})
			if p.n != tc.steps || result.Final != tc.want || (err != nil) != (tc.want == "") {
				t.Fatalf("result=%+v requests=%d err=%v", result, p.n, err)
			}
			if tc.want == "" && (result.Status != agent.StatusInterrupted || result.ExitKind != agent.KindMaxSteps) {
				t.Fatalf("stale answer escaped the step limit: %+v", result)
			}
		})
	}
}

// An interactive Turn ends with its answer: a background job it started is kept, and the next explicit Run of the
// session sees it as a live job rather than a duplicate.
func TestInteractiveTurnKeepsExplicitBackgroundJob(t *testing.T) {
	engine, _ := trustedProject(t, `{}`, false)
	ctx := context.Background()
	handle, err := engine.NewSession(ctx, SessionOptions{Goal: "chat"})
	if err != nil {
		t.Fatal(err)
	}
	turn := &exitProvider{fn: func(_ context.Context, n int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if n == 1 {
			args, _ := json.Marshal(map[string]string{"command": "sleep 90", "mode": "background"})
			return protocol.ProviderResponse{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "bg1", Name: "bash", Arguments: args}}}, FinishReason: "tool_calls"}, nil
		}
		return protocol.ProviderResponse{Message: protocol.Message{Content: "started it"}, FinishReason: "stop"}, nil
	}}
	result, err := engine.runAgentWith(ctx, handle.ID, turn, AgentOptions{Input: "start it", Policy: "full", MaxSteps: 2, Interactive: true})
	if err != nil || result.Status != "completed" || turn.n != 2 {
		t.Fatalf("interactive turn: result=%+v requests=%d err=%v, want completed in two requests", result, turn.n, err)
	}
	jobs, err := engine.Jobs(ctx, JobQuery{SessionID: handle.ID})
	if err != nil || len(jobs) != 1 {
		t.Fatalf("jobs after the Turn = %+v %v, want the one background job", jobs, err)
	}
	defer engine.CancelJob(ctx, jobs[0].ID)
	waitJobState(t, engine, jobs[0].ID, session.JobRunning, 20*time.Second)

	var lookedUp bool
	next := &exitProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if n == 1 {
			args, _ := json.Marshal(map[string]string{"job_id": jobs[0].ID})
			return protocol.ProviderResponse{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "st1", Name: "job_status", Arguments: args}}}, FinishReason: "tool_calls"}, nil
		}
		lookedUp = sawLiveJobStatus(req, "st1", jobs[0].ID)
		return protocol.ProviderResponse{Message: protocol.Message{Content: "still running"}, FinishReason: "stop"}, nil
	}}
	if result, err := engine.runAgentWith(ctx, handle.ID, next, AgentOptions{Input: "check it", Policy: "full", MaxSteps: 3}); err != nil || result.Status != "completed" || !lookedUp {
		t.Fatalf("next Run lookup: result=%+v lookedUp=%v err=%v", result, lookedUp, err)
	}
	if job, err := engine.Job(ctx, jobs[0].ID); err != nil || job.State != session.JobRunning {
		t.Fatalf("job after the next Run = %+v %v, want the same live job", job, err)
	}
	if row, err := engine.store.Get(ctx, handle.ID); err != nil || row.CurrentRunID == "" || row.CurrentRunID == jobs[0].RunID {
		t.Fatalf("next Run reused the job's run: current=%q job=%q %v", row.CurrentRunID, jobs[0].RunID, err)
	}
}

// A background job the run started survives a human gate: the run waits, the host approves, and the resumed
// run reads the original live job through the same session instead of starting a duplicate.
func TestWaitingGateKeepsBackgroundJobThroughApproval(t *testing.T) {
	engine, _ := trustedProject(t, `{}`, false)
	ctx := context.Background()
	handle, err := engine.NewSession(ctx, SessionOptions{Goal: "ship"})
	if err != nil {
		t.Fatal(err)
	}
	workflow := json.RawMessage(`{"id":"ship-workflow","entry":"first","facts":{"started":false,"approved":false},"actions":{"first":{"allowedTools":["bash"],"outcomes":[{"when":{"tool":"bash","ok":true},"set":{"started":true}}],"completeWhen":{"fact":"started","equals":true},"routes":[{"to":"next"}]},"next":{"terminal":true,"allowedTools":["job_status"],"completeWhen":{"fact":"started","equals":true},"gates":[{"id":"ship","type":"human","fact":"approved","equals":true}]}}}`)
	first := &exitProvider{fn: func(_ context.Context, n int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if n == 1 {
			args, _ := json.Marshal(map[string]string{"command": "sleep 90", "mode": "background"})
			return protocol.ProviderResponse{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "bg1", Name: "bash", Arguments: args}}}, FinishReason: "tool_calls"}, nil
		}
		return protocol.ProviderResponse{Message: protocol.Message{Content: "ready for approval"}, FinishReason: "stop"}, nil
	}}
	// The final permitted step reaches the pause. Reporting it must not cost
	// another step or let max_steps cleanup cancel the live job.
	result, err := engine.runAgentWith(ctx, handle.ID, first, AgentOptions{Input: "ship it", Policy: "full", MaxSteps: 1, Workflow: workflow})
	if err != nil || result.Status != agent.StatusWaitingGate || result.ExitKind != agent.KindWorkflowGate || !result.WaitingGate || first.n != 1 {
		t.Fatalf("run to the gate: result=%+v err=%v, want waiting_gate", result, err)
	}
	jobs, err := engine.Jobs(ctx, JobQuery{SessionID: handle.ID})
	if err != nil || len(jobs) != 1 {
		t.Fatalf("jobs at the gate = %+v %v, want one job", jobs, err)
	}
	defer engine.CancelJob(ctx, jobs[0].ID)
	waitJobState(t, engine, jobs[0].ID, session.JobRunning, 20*time.Second)
	if _, err := engine.ApproveWorkflowGate(ctx, handle.ID, "ship", "host"); err != nil {
		t.Fatalf("approve gate: %v", err)
	}
	var sawJob bool
	resumed := &exitProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if n == 1 {
			args, _ := json.Marshal(map[string]string{"job_id": jobs[0].ID})
			return protocol.ProviderResponse{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "st1", Name: "job_status", Arguments: args}}}, FinishReason: "tool_calls"}, nil
		}
		sawJob = sawLiveJobStatus(req, "st1", jobs[0].ID)
		return protocol.ProviderResponse{Message: protocol.Message{Content: "shipped"}, FinishReason: "stop"}, nil
	}}
	if result, err := engine.runAgentWith(ctx, handle.ID, resumed, AgentOptions{Policy: "full", MaxSteps: 4}); err != nil || result.Status != "completed" || !sawJob {
		t.Fatalf("resumed run: result=%+v sawJob=%v err=%v", result, sawJob, err)
	}
	after, err := engine.Jobs(ctx, JobQuery{SessionID: handle.ID})
	if err != nil || len(after) != 1 || after[0].ID != jobs[0].ID || after[0].State != session.JobRunning {
		t.Fatalf("jobs after approval = %+v %v, want the same live job and no duplicate", after, err)
	}
	if row, err := engine.store.Get(ctx, handle.ID); err != nil || row.CurrentRunID == "" || row.CurrentRunID == jobs[0].RunID {
		t.Fatalf("resumed run reused the gated run: current=%q job=%q %v", row.CurrentRunID, jobs[0].RunID, err)
	}
}

// sawLiveJobStatus reports whether the tool result answering callID is a job_status of id that reports it running.
func sawLiveJobStatus(req protocol.ProviderRequest, callID, id string) bool {
	for _, m := range req.Messages {
		if m.Role != "tool" || m.ToolCallID != callID {
			continue
		}
		var row struct {
			JobID string `json:"jobId"`
			State string `json:"state"`
		}
		if json.Unmarshal([]byte(m.Content), &row) == nil && row.JobID == id && row.State == session.JobRunning {
			return true
		}
	}
	return false
}
