package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

// Run the actual tool loop. A controlled barrier stops the recovered child
// after the answer was recorded, before dispatch: later continuation has Q16
// evidence and cannot replay an admitted effect.
func TestParentResumeToolOwnsChildUntilParentEnds(t *testing.T) {
	ctx := context.Background()
	root, _ := taskRepo(t)
	e, s := openTaskEngine(t, root)
	defer e.Close()
	defer s.Close()
	var original, resumed protocol.ProviderRequest
	first := &exitProvider{fn: func(_ context.Context, _ int, r protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		original = r
		return toolCallResponse("first", "list_dir", `{"path":"."}`), nil
	}}
	parent := newParentSession(t, e, first)
	ctrl := subagentController{supervisor: s, parentID: parent, parentOpts: AgentOptions{MaxSteps: 1, Budget: &config.Budget{MaxModelRequests: 8}}}
	child := recoveryReadChild(t, &ctrl, "read once")
	waitInactive(t, s, child)
	old, err := e.store.Get(ctx, child)
	if err != nil || old.Status != "interrupted" {
		t.Fatalf("first child: %s %v", old.Status, err)
	}
	before, err := e.store.ChildLaunch(ctx, child)
	if err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	hook := &platformHook{id: "stop-after-answer", events: []LifecycleEvent{LifecycleBeforeToolCall}, fn: func(ctx context.Context, r LifecycleRequest) (LifecycleResult, error) {
		if r.SessionID == child && r.ToolCallID == "held" {
			close(entered)
			<-ctx.Done()
		}
		return LifecycleResult{Decision: HookContinue}, nil
	}}
	if err := e.RegisterLifecycleHook(hook); err != nil {
		t.Fatal(err)
	}
	bindRef(e, "b0", &exitProvider{fn: func(_ context.Context, _ int, r protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		resumed = r
		return toolCallResponse("held", "list_dir", `{"path":"."}`), nil
	}})
	if _, err := ctrl.Resume(ctx, child, 1); !errors.Is(err, session.ErrRunAdmission) {
		t.Fatalf("out of loop: %v", err)
	}
	var receipt session.ChildRecoveryResult
	var plan []session.ParentRecoveryPlanEntry
	p := &exitProvider{fn: func(ctx context.Context, n int, r protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		switch n {
		case 1:
			return toolCallResponse("plan", "list_subagents", `{"recovery_plan":true}`), nil
		case 2:
			for _, m := range r.Messages {
				if m.ToolCallID == "plan" {
					_ = json.Unmarshal([]byte(m.Content), &plan)
				}
			}
			return toolCallResponse("resume", "resume_subagent", fmt.Sprintf(`{"child_session_id":%q,"epoch":1}`, child)), nil
		case 3:
			for _, m := range r.Messages {
				if m.ToolCallID == "resume" {
					_ = json.Unmarshal([]byte(m.Content), &receipt)
					if receipt.RunID == "" {
						t.Errorf("resume result %q", m.Content)
						return finalResponse("denied"), nil
					}
				}
			}
			select {
			case <-entered:
			case <-ctx.Done():
				return protocol.ProviderResponse{}, ctx.Err()
			case <-time.After(3 * time.Second):
				return protocol.ProviderResponse{}, errors.New("child never reached admitted tool boundary")
			}
			return finalResponse("done"), nil
		}
		return finalResponse("done"), nil
	}}
	opts := AgentOptions{ModelRef: bindRef(e, "b1", p), Interactive: true, MaxSteps: 4, ToolDenylist: []string{"read_file"}}
	if _, err := s.Start(ctx, parent, opts); err != nil {
		t.Fatal(err)
	}
	waitInactive(t, s, parent, child)
	if len(plan) != 1 || plan[0].SessionID != child || plan[0].Epoch != 1 || plan[0].Reason != "candidate" || plan[0].FaultRemaining == nil || *plan[0].FaultRemaining != 5 || plan[0].Resources == nil || plan[0].Resources.MaxModelRequests != 7 {
		t.Fatalf("plan: %+v", plan)
	}
	if receipt.SessionID != child || receipt.Epoch != 2 || receipt.RunID == old.CurrentRunID || receipt.FaultDebit {
		t.Fatalf("resume receipt %+v", receipt)
	}
	if fields := sessionErrorFields(t, e, child); fields["endCause"] != "parent_ended" {
		t.Fatalf("end cause: %+v", fields)
	}
	if !hasTool(original, "read_file") || hasTool(resumed, "read_file") || hasTool(resumed, "resume_subagent") || hasTool(resumed, "spawn_subagent") || hasTool(resumed, "start_task") || !slices.Equal(systemContents(original.Messages), systemContents(resumed.Messages)) {
		t.Fatalf("resumed role/tool set widened or changed")
	}
	checkRemovedToolNotice(t, resumed, before.Tools)
	after, err := e.store.ChildLaunch(ctx, child)
	a, _ := json.Marshal(before)
	b, _ := json.Marshal(after)
	if err != nil || string(a) != string(b) {
		t.Fatal("immutable launch changed")
	}
	// A Host resume, unlike the parent tool, is Session-owned. An unrelated
	// subsequent parent turn ending leaves it live; explicit Cancel(parent) stops it.
	hold := &lifecycleProvider{entered: make(chan struct{})}
	bindRef(e, "b0", hold)
	o, err := s.RecoverNativeChild(ctx, ChildRecoveryCommand{CommandID: "resume-after-parent", Action: ChildResume, ParentID: parent, ChildID: child, RunID: receipt.RunID, Epoch: 2})
	if err != nil || o.FaultDebit || o.Epoch != 3 {
		t.Fatalf("after parent_ended: %+v %v", o, err)
	}
	awaitLifecycle(t, hold.entered)
	bindRef(e, "b1", &finalProvider{})
	if _, err = s.Start(ctx, parent, AgentOptions{ModelRef: "test/b1", Input: "an unrelated turn", Interactive: true}); err != nil {
		t.Fatal(err)
	}
	waitInactive(t, s, parent)
	if !s.Active(child) || !s.Cancel(parent) {
		t.Fatal("Host child lifetime not session scoped")
	}
	waitInactive(t, s, child)
	if fields := sessionErrorFields(t, e, child); fields["endCause"] != "user_stopped" {
		t.Fatalf("explicit ancestor stop: %v", fields)
	}
}

func TestParentResumeToolRefusesInvalidActions(t *testing.T) {
	ctx := context.Background()
	root, _ := taskRepo(t)
	e, s := openTaskEngine(t, root)
	defer e.Close()
	defer s.Close()
	first := &executionRetryProvider{responses: []protocol.ProviderResponse{toolCallResponse("old-call", "list_dir", `{"path":"."}`)}}
	parent := newParentSession(t, e, first)
	ctrl := subagentController{supervisor: s, parentID: parent, parentOpts: AgentOptions{MaxSteps: 1}}
	id := recoveryReadChild(t, &ctrl, "read once")
	waitInactive(t, s, id)
	db, err := sql.Open("sqlite3", "file:"+e.store.Path()+"?_busy_timeout=5000")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, tc := range []struct {
		name, patch, extra string
		epoch              int
		deny               bool
	}{
		{name: "forged_digest", extra: `,"confirmWorktreeDigest":"untrusted"`, epoch: 1}, {name: "forged_host", extra: `,"host":true`, epoch: 1}, {name: "stale_epoch", epoch: 2}, {name: "spawn_revoked", epoch: 1, deny: true}, {name: "sticky_stop", patch: `UPDATE sessions SET error_json='{"kind":"cancelled","endCause":"user_stopped"}' WHERE id=?`, epoch: 1}, {name: "abandoned", patch: `UPDATE sessions SET status='closed',error_json='{"kind":"abandoned"}' WHERE id=?`, epoch: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.patch != "" {
				if _, err := db.Exec(tc.patch, id); err != nil {
					t.Fatal(err)
				}
			}
			var result string
			p := &exitProvider{fn: func(_ context.Context, n int, r protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				if n == 1 {
					return toolCallResponse(tc.name, "resume_subagent", fmt.Sprintf(`{"child_session_id":%q,"epoch":%d%s}`, id, tc.epoch, tc.extra)), nil
				}
				for _, m := range r.Messages {
					if m.ToolCallID == tc.name {
						result = m.Content
					}
				}
				return finalResponse("done"), nil
			}}
			o := AgentOptions{ModelRef: bindRef(e, "b1", p), Input: "resume", Interactive: true, MaxSteps: 2}
			if tc.deny {
				o.ToolDenylist = []string{"spawn_subagent"}
			}
			if _, err := s.Start(ctx, parent, o); err != nil {
				t.Fatal(err)
			}
			waitInactive(t, s, parent)
			var count int
			if err := db.QueryRow(`SELECT count(*) FROM child_recovery_commands WHERE child_id=?`, id).Scan(&count); err != nil {
				t.Fatal(err)
			}
			row, err := e.store.Get(ctx, id)
			if err != nil || row.RunEpoch != 1 || count != 0 || first.requests != 1 || !strings.Contains(result, "error") {
				t.Fatalf("refusal: epoch=%d commands=%d requests=%d result=%q %v", row.RunEpoch, count, first.requests, result, err)
			}
		})
	}
}

// An imported OMP tree has real parent relations but no native launch receipts.
// Its history is not authority to resume a grandchild or let it delegate.
func TestParentResumeImportedGrandchildHasNoNativeAuthority(t *testing.T) {
	e := openImportEngine(t)
	ctx := context.Background()
	root := copyOMPFixture(t)
	r, err := e.ImportSession(ctx, "omp", root, filepath.Join(root, ompFixtureRel))
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewRunSupervisor(e)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	tree, err := s.SubagentTree(ctx, r.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	for _, parent := range tree {
		for _, leaf := range parent.Children {
			if parent.Mode != "imported" || leaf.Mode != "imported" {
				t.Fatal("not imported ancestry")
			}
			row, err := e.store.Get(ctx, leaf.SessionID)
			if err != nil || row.RunEpoch != 0 {
				t.Fatalf("initial imported epoch %d %v", row.RunEpoch, err)
			}
			if launch, err := e.store.ChildLaunch(ctx, leaf.SessionID); err != nil || launch != nil {
				t.Fatalf("fabricated launch %+v %v", launch, err)
			}
			if _, err = s.RecoverNativeChild(ctx, ChildRecoveryCommand{CommandID: "import", ParentID: parent.SessionID, ChildID: leaf.SessionID, Action: ChildResume, RunID: "absent", Epoch: 1}); !errors.Is(err, ErrChildLaunchContract) {
				t.Fatalf("imported history authorized native recovery: %v", err)
			}
			if row, err = e.store.Get(ctx, leaf.SessionID); err != nil || row.RunEpoch != 0 || s.Active(leaf.SessionID) || s.Active(parent.SessionID) || s.Active(r.SessionID) {
				t.Fatal("imported subtree was woken")
			}
			return
		}
	}
	t.Fatal("missing third generation")
}
