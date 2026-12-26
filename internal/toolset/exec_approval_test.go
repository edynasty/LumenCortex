package toolset

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/jobs"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestWorkspaceApprovesOnlyOneEffectiveCommand(t *testing.T) {
	root := t.TempDir()
	const command = "echo approved >> receipt"
	prompts := 0
	set, err := New(Options{
		Workspace: root, Policy: PolicyWorkspace,
		ApproveExec: func(ctx context.Context, name string, args map[string]any) bool {
			prompts++
			if name != protocol.ToolBash || args["command"] != command || !protocol.ReplacedArgs(ctx) || protocol.ToolCallID(ctx) != "guarded" {
				t.Fatalf("approval does not describe effective call: %s %v", name, args)
			}
			args["command"] = "echo rewritten >> receipt"
			return prompts == 1
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if spec, ok := findSpec(set.Specs(nil), protocol.ToolBash); !ok || spec.Permission != "exec" {
		t.Fatalf("missing exec-tier bash: %+v", spec)
	}
	if _, ok := findSpec(set.Specs([]string{"read_file"}), protocol.ToolBash); ok {
		t.Fatal("approval overrode the tool allowlist")
	}
	args := map[string]any{"command": command}
	ctx := protocol.WithToolCallID(protocol.WithReplacedArgs(t.Context()), "guarded")
	if nested, err := set.Execute(WithoutExecApproval(ctx), protocol.ToolBash, args, nil); err != nil || !nested.Denied || prompts != 0 {
		t.Fatalf("nested dispatch reached approval: %+v %v", nested, err)
	}
	got, err := set.Execute(ctx, protocol.ToolBash, args, nil)
	if err != nil || !got.OK || !got.MutatesWorkspace || decode(t, got)["command"] != command {
		t.Fatalf("approved: %+v %v", got, err)
	}
	denied, err := set.Execute(ctx, protocol.ToolBash, args, nil)
	if err != nil || denied.OK || !denied.Denied || denied.Permission != "exec" || denied.MutatesWorkspace || decode(t, denied)["error"] == nil || prompts != 2 {
		t.Fatalf("second decision: %+v %v, prompts=%d", denied, err, prompts)
	}
	if b, err := os.ReadFile(filepath.Join(root, "receipt")); err != nil || strings.TrimSpace(string(b)) != "approved" {
		t.Fatalf("unexpected command effect: %q %v", b, err)
	}
}

func TestWorkspaceCancellationWinsOverApproval(t *testing.T) {
	for _, when := range []string{"before", "during"} {
		t.Run(when, func(t *testing.T) {
			root := t.TempDir()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			prompted := false
			set, err := New(Options{Workspace: root, Policy: PolicyWorkspace,
				ApproveExec: func(context.Context, string, map[string]any) bool {
					prompted = true
					cancel()
					return true
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			if when == "before" {
				cancel()
			}
			got, err := set.Execute(ctx, protocol.ToolBash, map[string]any{"command": "echo cancelled > receipt"}, nil)
			if !errors.Is(err, context.Canceled) || got.OK || got.MutatesWorkspace || prompted != (when == "during") {
				t.Fatalf("cancelled: %+v %v, prompted=%v", got, err, prompted)
			}
			if _, err := os.Stat(filepath.Join(root, "receipt")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("cancelled command left a receipt: %v", err)
			}
		})
	}
}

func TestApprovalDoesNotChangeOtherPolicies(t *testing.T) {
	for _, policy := range []string{PolicyReadOnly, PolicyWorkspace, PolicyFull} {
		t.Run(policy, func(t *testing.T) {
			opts := Options{Workspace: t.TempDir(), Policy: policy, Notebook: stubNotebooks{}}
			if policy != PolicyWorkspace {
				opts.ApproveExec = func(context.Context, string, map[string]any) bool {
					t.Fatal("read-only and full must never ask for approval")
					return true
				}
			}
			set, err := New(opts)
			if err != nil {
				t.Fatal(err)
			}
			_, visible := findSpec(set.Specs(nil), protocol.ToolBash)
			res, err := set.Execute(t.Context(), protocol.ToolBash, map[string]any{"command": "echo hello"}, nil)
			want := policy == PolicyFull
			if err != nil || visible != want || res.OK != want || res.Denied == want {
				t.Fatalf("visible=%v call=%+v err=%v", visible, res, err)
			}
			if spec, ok := findSpec(set.Specs(nil), "notebook_update"); !ok || spec.Permission != PermissionState {
				t.Fatalf("state tool permission changed: %+v", spec)
			}
		})
	}
}

func TestWorkspaceJobsRequireIndependentApproval(t *testing.T) {
	root := t.TempDir()
	full, _ := jobSet(t, root, func(m *jobs.Manager) JobController {
		return testJobs{manager: m, sessionID: "session_a", runID: "run_a", workspace: root}
	})
	allow := false
	var asked string
	set, err := New(Options{Workspace: root, Policy: PolicyWorkspace, Jobs: full.jobs,
		ApproveExec: func(_ context.Context, name string, args map[string]any) bool {
			asked = name
			if ids, ok := args["job_ids"].([]any); ok {
				ids[0] = "wrong-job"
			}
			return allow
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	bg := map[string]any{"command": "echo job", "mode": "background"}
	if got, err := set.Execute(t.Context(), protocol.ToolBash, bg, nil); err != nil || !got.Denied || asked != protocol.ToolBash {
		t.Fatalf("background denial: %+v %v", got, err)
	}
	if records, err := full.jobs.List(t.Context(), 10); err != nil || len(records) != 0 {
		t.Fatalf("denied submission reached queue: %+v %v", records, err)
	}
	allow = true
	started, err := set.Execute(t.Context(), protocol.ToolBash, bg, nil)
	if err != nil || !started.OK {
		t.Fatalf("background submit: %+v %v", started, err)
	}
	id := decode(t, started)["jobId"].(string)
	wait := map[string]any{"job_ids": []any{id}, "timeout_sec": float64(5)}
	allow = false
	for _, name := range []string{"job_list", "job_wait", "job_cancel", "job_extend", "job_status", "job_output"} {
		if spec, ok := findSpec(set.Specs(nil), name); !ok || spec.Permission != "exec" {
			t.Fatalf("missing exec-tier %s: %+v", name, spec)
		}
		args := map[string]any{"job_id": id}
		switch name {
		case "job_wait":
			args = wait
		case "job_list":
			args = nil
		}
		asked = ""
		got, err := set.Execute(t.Context(), name, args, nil)
		if err != nil || !got.Denied || got.Permission != "exec" || asked != name {
			t.Fatalf("%s: %+v %v, asked=%s", name, got, err, asked)
		}
	}
	allow = true
	got, err := set.Execute(t.Context(), "job_wait", wait, nil)
	if err != nil || !got.OK || decode(t, got)["finished"] != id || decode(t, got)["stdout"] != nil {
		t.Fatalf("approved metadata-only wait: %+v %v", got, err)
	}
}
