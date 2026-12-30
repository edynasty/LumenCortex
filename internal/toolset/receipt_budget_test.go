package toolset

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/window"
)

type receiptJobs struct {
	JobController
	winner, other JobInfo
	output        JobOutput
}

func (j receiptJobs) Get(_ context.Context, id string) (JobInfo, error) {
	if id == j.winner.ID {
		return j.winner, nil
	}
	return j.other, nil
}

func (j receiptJobs) Wait(context.Context, []string, time.Duration) (JobInfo, bool, error) {
	return j.winner, true, nil
}

func (j receiptJobs) Output(ctx context.Context, id string) (JobOutput, error) {
	j.output.Job, _ = j.Get(ctx, id)
	return j.output, nil
}

func TestStepBudgetJobReceipts(t *testing.T) {
	text := strings.Repeat("<&好\U00020000\"\\\n", 500)
	// stdout fits the native overlapping capture. stderr has already lost its middle.
	stdout, stderr := "begin-"+text+"-end", "error-"+text+text+"-last"
	const kept = 2305
	code := 3
	jobs := receiptJobs{
		winner: JobInfo{ID: "b", State: "failed", ExitCode: &code, Command: "cat <input>", Error: "exit status 3"},
		other:  JobInfo{ID: "a", State: "running"},
		output: JobOutput{
			Stdout: JobStream{Head: stdout, Tail: stdout, Total: int64(len(stdout))},
			Stderr: JobStream{Head: stderr[:kept], Tail: stderr[len(stderr)-kept:], Total: int64(len(stderr)), Truncated: true, Omitted: int64(len(stderr) - 2*kept)},
		},
	}
	probe := &waitOutputProbe{JobController: jobs}
	set, err := New(Options{Workspace: t.TempDir(), Policy: PolicyFull, Jobs: probe})
	if err != nil {
		t.Fatal(err)
	}
	const tokens = 950
	ctx := WithResultBudget(t.Context(), tokens)
	wait := map[string]any{"job_ids": []any{"b", "a"}}
	res, err := set.Execute(ctx, "job_wait", wait, nil)
	if err != nil || !res.OK || len(probe.reads) != 0 || decode(t, res)["stdout"] != nil {
		t.Fatalf("metadata wait consumed output: %v %v", probe.reads, err)
	}
	for _, name := range []string{"job_status", "job_output", "job_wait"} {
		t.Run(name, func(t *testing.T) {
			probe.reads = nil
			args := map[string]any{"job_id": "b"}
			if name == "job_wait" {
				args = wait
			}
			res, err := set.Execute(WithJobOutput(ctx), name, args, nil)
			if err != nil || !res.OK || !res.MutatesWorkspace || !slices.Equal(probe.reads, []string{"b"}) || window.Estimate(res.Content) > tokens {
				t.Fatalf("receipt: tokens=%d reads=%v err=%v", window.Estimate(res.Content), probe.reads, err)
			}
			out := decode(t, res)
			if out["state"] != "failed" || out["exitCode"] != float64(3) || out["error"] != "exit status 3" {
				t.Fatal("lost failure")
			}
			if name == "job_wait" {
				states := out["jobs"].([]any)
				if out["timedOut"] != false || out["finished"] != "b" || len(states) != 2 || states[0].(map[string]any)["jobId"] != "a" || states[0].(map[string]any)["state"] != "running" || states[1].(map[string]any)["exitCode"] != float64(3) {
					t.Fatal("lost wait receipt")
				}
			} else if out["jobId"] != "b" || out["command"] != jobs.winner.Command {
				t.Fatal("lost job identity")
			}
			for key, original := range map[string]string{"stdout": stdout, "stderr": stderr} {
				v := out[key].(map[string]any)
				head, tail := v["head"].(string), v["tail"].(string)
				if head == "" || tail == "" || !strings.HasPrefix(original, head) || !strings.HasSuffix(original, tail) || v["total"] != float64(len(original)) || v["omitted"] != float64(len(original)-len(head)-len(tail)) || v["truncated"] != true || v["middle"] != nil || v["lost"] != nil {
					t.Errorf("incorrect %s head/tail or omitted bytes", key)
				}
			}
		})
	}
	jobs.winner.Command, jobs.winner.Error = text, text
	probe.JobController, probe.reads = jobs, nil
	res, err = set.Execute(WithResultBudget(t.Context(), 0), "job_output", map[string]any{"job_id": "b"}, nil)
	if err != nil || !res.OK || !slices.Equal(probe.reads, []string{"b"}) || len(res.Content) > 512 {
		t.Fatalf("irreducible job receipt: %d bytes %v", len(res.Content), err)
	}
	out := decode(t, res)
	if out["jobId"] != "b" || out["exitCode"] != float64(3) || out["truncated"] != true || out["stdout"].(map[string]any)["omitted"] != float64(len(stdout)) {
		t.Fatal("lost irreducible job receipt")
	}
}

// The running job may still retain all bytes on disk but the runtime reader
// already returned less. Do not publish broken runes at that narrower gap.
func TestStepBudgetJobNativeGap(t *testing.T) {
	const full = "before好界after"
	jobs := receiptJobs{winner: JobInfo{ID: "live", State: "running"}, output: JobOutput{Stdout: JobStream{
		Head: full[:len("before")+1], Tail: full[len(full)-len("after")-1:], Total: int64(len(full)), Omitted: 4,
	}}}
	set, err := New(Options{Workspace: t.TempDir(), Policy: PolicyFull, Jobs: jobs})
	if err != nil {
		t.Fatal(err)
	}
	res, err := set.Execute(WithResultBudget(t.Context(), 500), "job_status", map[string]any{"job_id": "live"}, nil)
	if err != nil || !res.OK || res.MutatesWorkspace {
		t.Fatalf("running job: %v", err)
	}
	out := decode(t, res)
	v := out["stdout"].(map[string]any)
	if out["state"] != "running" || out["exitCode"] != nil || v["head"] != "before" || v["tail"] != "after" || v["truncated"] != true || v["omitted"] != float64(len("好界")) {
		t.Fatalf("native gap: %s", res.Content)
	}
}

// The runtime returns typed trees and wait envelopes, not maps. The inspector
// returns a map containing an exact generation and consumes its notification.
type receiptNode struct {
	SessionID string                    `json:"sessionId"`
	Status    string                    `json:"status"`
	Active    bool                      `json:"active"`
	Goal      string                    `json:"goal"`
	Final     string                    `json:"final,omitempty"`
	Withdrawn bool                      `json:"withdrawn,omitempty"`
	Truncated bool                      `json:"truncated,omitempty"`
	Delivery  *taskstate.DeliveryResult `json:"delivery,omitempty"`
	Children  []receiptNode             `json:"children,omitempty"`
}

type receiptChildren struct {
	spawnRecorder
	nodes   []receiptNode
	plan    []session.ParentRecoveryPlanEntry
	pending bool
}

func (c *receiptChildren) List(context.Context) (any, error)                 { return c.nodes, nil }
func (c *receiptChildren) RecoveryPlan(context.Context, string) (any, error) { return c.plan, nil }
func (c *receiptChildren) Wait(context.Context, string, time.Duration) (any, error) {
	return struct {
		Node           receiptNode `json:"node"`
		TimedOut       bool        `json:"timedOut"`
		MessagePending bool        `json:"messagePending,omitempty"`
	}{c.nodes[1], !c.pending, c.pending}, nil
}

func TestStepBudgetChildReceipts(t *testing.T) {
	const generation int64 = 1<<53 + 1
	body := strings.Repeat("<&好\U00020000\"\\\n", 500)
	delivery := &taskstate.DeliveryResult{Status: "failed", RunID: "run-1", Issues: []taskstate.DeliveryIssue{{Phase: "compare", Reason: body}}}
	controller := &receiptChildren{nodes: []receiptNode{
		{SessionID: "first", Status: "completed", Goal: body, Final: body, Delivery: delivery, Children: []receiptNode{
			{SessionID: "hidden", Withdrawn: true}, {SessionID: "grandchild", Status: "failed", Final: body},
		}},
		{SessionID: "last", Status: "running", Active: true, Goal: body},
	}, plan: []session.ParentRecoveryPlanEntry{{SessionID: "plan", Epoch: generation, Status: "interrupted", Reason: "requires_host", Resources: &config.Budget{TokenBudget: 100}}}}
	set, err := New(Options{Workspace: t.TempDir(), Policy: PolicyReadOnly, Subagents: controller})
	if err != nil {
		t.Fatal(err)
	}
	reads := 0
	set.BindTaskInspector(func(_ context.Context, id string) (map[string]any, error) {
		reads++
		return map[string]any{"notificationId": id, "generation": generation, "sessionId": "first", "status": "completed", "final": body}, nil
	})
	const tokens = 810
	ctx := WithResultBudget(t.Context(), tokens)
	t.Run("task_inspect", func(t *testing.T) {
		res, err := set.Execute(ctx, "task_inspect", map[string]any{"notification_id": "notice"}, nil)
		var v struct {
			NotificationID, SessionID, Status, Final string
			Generation                               int64
			Truncated                                bool
		}
		if err != nil || !res.OK || reads != 1 || window.Estimate(res.Content) > tokens || json.Unmarshal([]byte(res.Content), &v) != nil || v.NotificationID != "notice" || v.SessionID != "first" || v.Generation != generation || v.Status != "completed" || !v.Truncated || v.Final == "" || !strings.HasPrefix(body, v.Final) {
			t.Fatalf("invalid inspection: %.160s (%v)", res.Content, err)
		}
	})
	t.Run("wait_subagent", func(t *testing.T) {
		res, err := set.Execute(ctx, "wait_subagent", map[string]any{"child_session_id": "last"}, nil)
		var v struct {
			Node     receiptNode
			TimedOut bool
		}
		if err != nil || !res.OK || window.Estimate(res.Content) > tokens || json.Unmarshal([]byte(res.Content), &v) != nil || !v.TimedOut || v.Node.SessionID != "last" || !v.Node.Active || v.Node.Status != "running" || !v.Node.Truncated || v.Node.Goal == "" || !strings.HasPrefix(body, v.Node.Goal) {
			t.Fatalf("invalid wait: %.160s (%v)", res.Content, err)
		}
	})
	t.Run("wait_subagent_message", func(t *testing.T) {
		controller.pending = true
		defer func() { controller.pending = false }()
		res, err := set.Execute(ctx, "wait_subagent", map[string]any{"child_session_id": "last"}, nil)
		var v struct {
			Node                     receiptNode
			TimedOut, MessagePending bool
		}
		if err != nil || !res.OK || window.Estimate(res.Content) > tokens || json.Unmarshal([]byte(res.Content), &v) != nil || !v.MessagePending || v.TimedOut || !v.Node.Active || v.Node.SessionID != "last" || !v.Node.Truncated {
			t.Fatalf("lost wait outcome or source: %.160s (%v)", res.Content, err)
		}
	})
	t.Run("list_subagents", func(t *testing.T) {
		for _, limit := range []int{tokens, 0} {
			res, err := set.Execute(WithResultBudget(t.Context(), limit), "list_subagents", nil, nil)
			var nodes []receiptNode
			if err != nil || !res.OK || window.Estimate(res.Content) > tokens || json.Unmarshal([]byte(res.Content), &nodes) != nil || len(nodes) != 2 || len(nodes[0].Children) != 2 {
				t.Fatalf("invalid tree: %.160s (%v)", res.Content, err)
			}
			a, b := nodes[0], nodes[1]
			hidden, child := a.Children[0], a.Children[1]
			if a.SessionID != "first" || a.Status != "completed" || !a.Truncated || a.Delivery == nil || a.Delivery.Status != "failed" || a.Delivery.RunID != "run-1" || hidden.SessionID != "hidden" || !hidden.Withdrawn || hidden.Goal != "" || hidden.Final != "" || child.SessionID != "grandchild" || child.Status != "failed" || !child.Truncated || b.SessionID != "last" || !b.Active || !b.Truncated {
				t.Fatal("changed child lineage or status")
			}
			if limit > 0 && (a.Final == "" || child.Final == "" || b.Goal == "") {
				t.Error("lost previews that fit")
			}
			if limit == 0 && (a.Final != "" || child.Final != "" || b.Goal != "") {
				t.Error("retained bodies beyond the receipt")
			}
		}
		if controller.nodes[0].Final != body || delivery.Issues[0].Reason != body {
			t.Fatal("mutated source")
		}
	})
	t.Run("recovery_plan", func(t *testing.T) {
		res, err := set.Execute(WithResultBudget(t.Context(), 0), "list_subagents", map[string]any{"recovery_plan": true}, nil)
		var nodes []struct {
			session.ParentRecoveryPlanEntry
			Truncated bool
		}
		if err != nil || !res.OK || json.Unmarshal([]byte(res.Content), &nodes) != nil || len(nodes) != 1 || nodes[0].SessionID != "plan" || nodes[0].Epoch != generation || nodes[0].Status != "interrupted" || nodes[0].Reason != "requires_host" || !nodes[0].Truncated || nodes[0].Resources != nil {
			t.Fatalf("lost recovery receipt: %.160s (%v)", res.Content, err)
		}
	})
}
