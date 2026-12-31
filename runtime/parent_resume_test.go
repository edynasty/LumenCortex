package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/provider/anthropic"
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

func TestParentResumeToolCapsChildAtCurrentCutoff(t *testing.T) {
	root, _ := taskRepo(t)
	e, s := openTaskEngine(t, root)
	defer e.Close()
	defer s.Close()
	first := &executionRetryProvider{responses: []protocol.ProviderResponse{toolCallResponse("read", "list_dir", `{"path":"."}`)}}
	parent := newParentSession(t, e, first)
	ctrl := subagentController{supervisor: s, parentID: parent, parentOpts: AgentOptions{MaxSteps: 1}}
	child := recoveryReadChild(t, &ctrl, "read once")
	waitInactive(t, s, child)
	end := time.Now().Add(time.Minute)
	seen := make(chan time.Time, 1)
	bindRef(e, "b0", &exitProvider{fn: func(ctx context.Context, _ int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		until, _ := ctx.Deadline()
		seen <- until
		return finalResponse("finished"), nil
	}})
	p := &exitProvider{fn: func(ctx context.Context, n int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if n == 1 {
			return toolCallResponse("resume", "resume_subagent", fmt.Sprintf(`{"child_session_id":%q,"epoch":1}`, child)), nil
		}
		select {
		case d := <-seen:
			if d.IsZero() || d.After(end.Add(-10*time.Second)) {
				t.Errorf("resumed request outlives tool deadline: %v, parent end %v", d, end)
			}
		case <-ctx.Done():
			return protocol.ProviderResponse{}, ctx.Err()
		case <-time.After(5 * time.Second):
			t.Error("child was not resumed")
		}
		return finalResponse("done"), nil
	}}
	if _, err := s.Start(t.Context(), parent, AgentOptions{ModelRef: bindRef(e, "b1", p), Interactive: true, MaxSteps: 3, Deadline: &end}); err != nil {
		t.Fatal(err)
	}
	waitInactive(t, s, parent, child)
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

// CARBON-FINAL-003: parent's own ToolAllowlist must not be copied onto a resumed child.
// Verify actual HTTP provider wire tool sets, read-only containment, parent ToolDenylist
// narrowing, empty-contract non-widening, policy-revoked tool enforcement, and zero child
// requests when delegation eligibility is revoked.
func TestParentResumePreservesChildContractToolsAndEnforcement(t *testing.T) {
	hasRemovedToolsNotice := func(blocks []resumeWireBlock) bool {
		for _, b := range blocks {
			if strings.Contains(b.Text, "[runtime] Recovery evidence:") && strings.Contains(b.Text, `"removedTools"`) {
				return true
			}
		}
		return false
	}
	hasRemovedToolsMsg := func(req protocol.ProviderRequest) bool {
		for _, m := range req.Messages {
			if m.Origin == protocol.OriginRuntimeNotice &&
				strings.Contains(m.Content, "[runtime] Recovery evidence:") &&
				strings.Contains(m.Content, `"removedTools"`) {
				return true
			}
		}
		return false
	}

	t.Run("orchestrator_allowlist_preserves_execution_child_tools_on_wire", func(t *testing.T) {
		ctx := context.Background()
		// The worker has a known physical context at the probe threshold; the
		// parent's default limit must not decide the child's reserved catalog.
		useGlobalConfig(t, strings.Replace(catalogWithAgents(delegationAgents), `"modelID": "b62"`, `"modelID": "b62", "limit": {"context": 32000}`, 1))
		root := t.TempDir()
		initGitRepo(t, root)
		e, s := openTaskEngine(t, root)
		defer func() { s.Close(); _ = e.Close() }()

		var mu sync.Mutex
		var childFrames []resumeWireFrame
		resumedDone := make(chan struct{})
		closeResumedDone := sync.OnceFunc(func() { close(resumedDone) })
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
				http.Error(w, "body", 400)
				return
			}
			frame, err := decodeResumeFrame(raw)
			if err != nil {
				t.Error(err)
				http.Error(w, "decode", 400)
				return
			}
			mu.Lock()
			childFrames = append(childFrames, frame)
			n := len(childFrames)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			switch n {
			case 1:
				// Step 1 of initial run (MaxSteps=2): settle the work unit so completion gate passes after resume.
				fmt.Fprint(w, `{"content":[{"type":"tool_use","id":"w1","name":"work_unit_update","input":{"id":"task","status":"completed","summary":"checked workspace"}}],"stop_reason":"tool_use","usage":{"input_tokens":10,"output_tokens":3}}`)
			case 2:
				// Step 2 of initial run (MaxSteps=2): invoke list_dir so initial run interrupts at max_steps.
				fmt.Fprint(w, `{"content":[{"type":"tool_use","id":"w2","name":"list_dir","input":{"path":"."}}],"stop_reason":"tool_use","usage":{"input_tokens":10,"output_tokens":3}}`)
			default:
				fmt.Fprint(w, `{"content":[{"type":"text","text":"worker completed"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":3}}`)
				closeResumedDone()
			}
		}))
		defer srv.Close()
		childClient, err := anthropic.New(anthropic.Config{Model: "fixture", BaseURL: srv.URL, PromptCache: "1h", DisableStreaming: true})
		if err != nil {
			t.Fatal(err)
		}
		bindRef(e, "b62", childClient)

		var childID string
		var plan []session.ParentRecoveryPlanEntry
		var receipt session.ChildRecoveryResult
		parentProv := &exitProvider{fn: func(ctx context.Context, _ int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			for _, m := range req.Messages {
				if m.Role == "user" && m.Content == "resume worker" {
					sawPlan := false
					for _, prev := range req.Messages {
						if prev.Role == "tool" && prev.ToolCallID == "p_plan" {
							sawPlan = true
							_ = json.Unmarshal([]byte(prev.Content), &plan)
						}
						if prev.Role == "tool" && prev.ToolCallID == "p_resume" {
							_ = json.Unmarshal([]byte(prev.Content), &receipt)
							if receipt.RunID == "" {
								t.Errorf("resume_subagent failed: %s", prev.Content)
								return finalResponse("resume denied"), nil
							}
							// Keep parent live until resumed child finishes, since parent owns resumed child lifetime.
							select {
							case <-resumedDone:
							case <-ctx.Done():
								return protocol.ProviderResponse{}, ctx.Err()
							case <-time.After(5 * time.Second):
								t.Errorf("resumed worker timed out")
								return finalResponse("timeout"), nil
							}
							waitInactive(t, s, childID)
							return finalResponse("orchestrator resumed"), nil
						}
					}
					if !sawPlan {
						return toolCallResponse("p_plan", "list_subagents", `{"recovery_plan":true}`), nil
					}
					return toolCallResponse("p_resume", "resume_subagent", fmt.Sprintf(`{"child_session_id":%q,"epoch":1}`, childID)), nil
				}
			}
			for _, m := range req.Messages {
				if m.Role == "tool" && m.ToolCallID == "p_start" {
					var res struct {
						Task struct {
							SessionID string `json:"sessionId"`
						} `json:"task"`
					}
					_ = json.Unmarshal([]byte(m.Content), &res)
					childID = res.Task.SessionID
					return finalResponse("started"), nil
				}
			}
			return toolCallResponse("p_start", "start_task", `{"objective":"CHILD:wire-worker","agent":"fixer"}`), nil
		}}
		parentRef := bindRef(e, "b1", parentProv)
		parent, err := e.NewSession(ctx, SessionOptions{Goal: "orchestrate worker"})
		if err != nil {
			t.Fatal(err)
		}
		orchAllow := []string{"start_task", "resume_subagent", "list_subagents", "task_inspect"}
		parentOpts := AgentOptions{
			ModelRef:       parentRef,
			Policy:         "read-only",
			Delegation:     "isolated",
			Interactive:    true,
			MaxSteps:       4,
			Budget:         &config.Budget{MaxModelRequests: 8},
			ToolAllowlist:  orchAllow,
			ChildExecution: &ChildExecutionOptions{MaxSteps: 2},
		}
		if _, err := s.Start(ctx, parent.ID, parentOpts); err != nil {
			t.Fatal(err)
		}
		waitInactive(t, s, parent.ID)
		if childID == "" {
			t.Fatal("missing execution childID")
		}
		waitInactive(t, s, childID)

		priorRow, err := e.store.Get(ctx, childID)
		if err != nil || priorRow.Status != "interrupted" || priorRow.RunEpoch != 1 {
			t.Fatalf("initial child row: %+v %v", priorRow, err)
		}
		beforeContract, err := e.store.ChildLaunch(ctx, childID)
		if err != nil || beforeContract == nil || len(beforeContract.Tools) == 0 {
			t.Fatalf("initial launch contract: %+v %v", beforeContract, err)
		}

		// Turn 2: exact same orchestrator parent resumes the execution child.
		parentOpts.Input = "resume worker"
		parentOpts.ChildExecution = &ChildExecutionOptions{MaxSteps: 2}
		if _, err := s.Start(ctx, parent.ID, parentOpts); err != nil {
			t.Fatal(err)
		}
		waitInactive(t, s, parent.ID, childID)

		afterRow, err := e.store.Get(ctx, childID)
		if err != nil || afterRow.Status != "completed" || afterRow.RunEpoch != 2 {
			t.Fatalf("resumed child row: status=%q epoch=%d err=%v (error=%s)", afterRow.Status, afterRow.RunEpoch, err, afterRow.Error)
		}
		if len(plan) != 1 || plan[0].SessionID != childID || plan[0].Epoch != 1 || plan[0].Reason != "candidate" ||
			plan[0].FaultRemaining == nil || *plan[0].FaultRemaining != 5 || plan[0].Resources == nil || plan[0].Resources.MaxModelRequests != 6 {
			t.Fatalf("unexpected recovery plan: %+v", plan)
		}
		if receipt.SessionID != childID || receipt.Epoch != 2 || receipt.RunID == priorRow.CurrentRunID || receipt.FaultDebit {
			t.Fatalf("unexpected resume receipt: %+v", receipt)
		}

		// Verify actual HTTP wire frames: resumed tools must match initial launch contract verbatim.
		mu.Lock()
		frames := slices.Clone(childFrames)
		mu.Unlock()
		if len(frames) != 3 {
			t.Fatalf("expected 3 HTTP wire frames (2 initial + 1 resumed), got %d", len(frames))
		}
		initialTools := frames[0].names
		resumedTools := frames[2].names
		// The three notebook functions now share one wire name. Assert the
		// complete surface and the independently bounded method ceiling.
		wantTools := []string{"apply_patch", "edit_go", "edit_lines", "find_files", "list_dir", "note_remove", "note_write", "probe", "read_file", "read_thread", "recall", "replace_in_file", "search_text", "usage_status", "use_extension", "work_unit_create", "work_unit_list", "work_unit_update", "worker_inbox", "worker_send_message", "write_file"}
		if !slices.Equal(beforeContract.ExtensionMethods, []string{"notebook_list", "notebook_read", "notebook_update"}) {
			t.Fatalf("missing or widened gateway ceiling %v", beforeContract.ExtensionMethods)
		}
		report, err := e.EffectivePrompt(ctx, EffectivePromptRequest{SessionID: childID})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(report.Tools, func(tool PromptTool) bool { return tool.Name == "probe" && tool.Included && tool.Source == "task" }) {
			t.Fatalf("child prompt lost reserved probe: %+v", report.Tools)
		}
		if !slices.Equal(initialTools, wantTools) || !slices.Equal(resumedTools, initialTools) || !slices.Equal(resumedTools, beforeContract.Tools) {
			t.Fatalf("resumed HTTP wire tools mismatch: initial=%d (%v) resumed=%d (%v) contract=%d",
				len(initialTools), initialTools, len(resumedTools), resumedTools, len(beforeContract.Tools))
		}
		for _, want := range []string{"write_file", "apply_patch", "replace_in_file", "read_file", "list_dir"} {
			if !slices.Contains(resumedTools, want) {
				t.Fatalf("resumed execution worker missing workspace tool %q: %v", want, resumedTools)
			}
		}
		for _, forbidden := range []string{"start_task", "spawn_subagent", "resume_subagent"} {
			if slices.Contains(resumedTools, forbidden) {
				t.Fatalf("resumed execution worker leaked delegation tool %q: %v", forbidden, resumedTools)
			}
		}
		if hasRemovedToolsNotice(frames[2].blocks) {
			t.Fatalf("spurious removed-tools recovery notice emitted when tools were unchanged: %+v", frames[2].blocks)
		}
		// Launch contract remains immutable; duplicate recovery at stale epoch=1 is refused without extra provider calls.
		afterContract, err := e.store.ChildLaunch(ctx, childID)
		beforeJSON, _ := json.Marshal(beforeContract)
		afterJSON, _ := json.Marshal(afterContract)
		if err != nil || string(beforeJSON) != string(afterJSON) {
			t.Fatalf("immutable launch contract changed")
		}
		if _, err := s.RecoverNativeChild(ctx, ChildRecoveryCommand{
			CommandID: "dup-epoch-1", Action: ChildResume, ParentID: parent.ID, ChildID: childID, RunID: priorRow.CurrentRunID, Epoch: 1,
		}); !errors.Is(err, session.ErrRunSuperseded) {
			t.Fatalf("stale epoch recovery should be superseded, got %v", err)
		}
	})

	t.Run("readonly_subagent_stays_readonly_under_allowlisted_parent", func(t *testing.T) {
		// The resuming parent uses the default profile. Only the original child profile
		// has the second candidate, so resolving the wrong source changes the route digest.
		useGlobalConfig(t, `{"sources":{"team":{"agentModels":{"explore":[{"model":"test/b0"},{"model":"test/b62"}]}}},`+strings.TrimPrefix(boundCatalog("test/b0"), "{"))
		ctx := context.Background()
		root, _ := taskRepo(t)
		e, s := openTaskEngine(t, root)
		defer func() { s.Close(); _ = e.Close() }()

		var mu sync.Mutex
		var childReqs []protocol.ProviderRequest
		resumedDone := make(chan struct{})
		closeResumedDone := sync.OnceFunc(func() { close(resumedDone) })
		childProv := &exitProvider{fn: func(_ context.Context, _ int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			mu.Lock()
			childReqs = append(childReqs, req)
			n := len(childReqs)
			mu.Unlock()
			if n == 1 {
				return toolCallResponse("rc1", "list_dir", `{"path":"."}`), nil
			}
			closeResumedDone()
			return finalResponse("ro done"), nil
		}}
		parent := newParentSession(t, e, childProv)
		bindRef(e, "b62", &answering{final: "unexpected fallback"})
		spawnCtrl := subagentController{supervisor: s, parentID: parent, parentOpts: AgentOptions{Source: "team", MaxSteps: 1}}
		childID := recoveryReadChild(t, &spawnCtrl, "RO-CHILD:inspect")
		waitInactive(t, s, childID)

		parentProv := &exitProvider{fn: func(ctx context.Context, _ int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			for _, prev := range req.Messages {
				if prev.Role == "tool" && prev.ToolCallID == "r_ro" {
					var rec session.ChildRecoveryResult
					_ = json.Unmarshal([]byte(prev.Content), &rec)
					if rec.RunID == "" {
						t.Errorf("readonly resume_subagent failed: %s", prev.Content)
						return finalResponse("denied"), nil
					}
					select {
					case <-resumedDone:
					case <-ctx.Done():
						return protocol.ProviderResponse{}, ctx.Err()
					case <-time.After(5 * time.Second):
						t.Errorf("resumed readonly child timed out")
						return finalResponse("timeout"), nil
					}
					waitInactive(t, s, childID)
					return finalResponse("parent done"), nil
				}
			}
			return toolCallResponse("r_ro", "resume_subagent", fmt.Sprintf(`{"child_session_id":%q,"epoch":1}`, childID)), nil
		}}
		parentRef := bindRef(e, "b1", parentProv)
		opts := AgentOptions{
			ModelRef:       parentRef,
			Input:          "resume ro",
			Policy:         "read-only",
			Interactive:    true,
			MaxSteps:       4,
			ToolAllowlist:  []string{"spawn_subagent", "resume_subagent", "list_subagents", "task_inspect"},
			ChildExecution: &ChildExecutionOptions{MaxSteps: 3},
		}
		if _, err := s.Start(ctx, parent, opts); err != nil {
			t.Fatal(err)
		}
		waitInactive(t, s, parent, childID)

		mu.Lock()
		reqs := slices.Clone(childReqs)
		mu.Unlock()
		if len(reqs) != 2 {
			t.Fatalf("expected 2 read-only child requests, got %d", len(reqs))
		}
		if !slices.Equal(toolNames(reqs[0]), toolNames(reqs[1])) {
			t.Fatalf("read-only child tools changed on resume: initial=%v resumed=%v", toolNames(reqs[0]), toolNames(reqs[1]))
		}
		if !hasTool(reqs[1], "read_file") || !hasTool(reqs[1], "list_dir") {
			t.Fatalf("read-only child lost read tools: %v", toolNames(reqs[1]))
		}
		for _, forbidden := range []string{"bash", "write_file", "edit_file", "start_task", "spawn_subagent", "resume_subagent"} {
			if hasTool(reqs[1], forbidden) {
				t.Fatalf("read-only child gained forbidden tool %q: %v", forbidden, toolNames(reqs[1]))
			}
		}
		if hasRemovedToolsMsg(reqs[1]) {
			t.Fatalf("spurious removed-tools notice emitted for unchanged read-only child")
		}
	})

	t.Run("parent_denylist_still_narrows_and_emits_removed_tools_notice", func(t *testing.T) {
		ctx := context.Background()
		useGlobalConfig(t, catalogWithAgents(delegationAgents))
		root := t.TempDir()
		initGitRepo(t, root)
		e, s := openTaskEngine(t, root)
		defer func() { s.Close(); _ = e.Close() }()

		var mu sync.Mutex
		var childReqs []protocol.ProviderRequest
		resumedSeen := make(chan struct{})
		closeResumedSeen := sync.OnceFunc(func() { close(resumedSeen) })
		childProv := &exitProvider{fn: func(_ context.Context, _ int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			mu.Lock()
			childReqs = append(childReqs, req)
			n := len(childReqs)
			mu.Unlock()
			if n == 1 {
				return toolCallResponse("dc1", "list_dir", `{"path":"."}`), nil
			}
			closeResumedSeen()
			if n == 2 {
				return toolCallResponse("dc2", "work_unit_update", `{"id":"task","status":"completed","summary":"done"}`), nil
			}
			return finalResponse("done"), nil
		}}
		var childID string
		parentProv := &exitProvider{fn: func(ctx context.Context, _ int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			for _, m := range req.Messages {
				if m.Role == "user" && m.Content == "resume with deny" {
					for _, prev := range req.Messages {
						if prev.Role == "tool" && prev.ToolCallID == "r_deny" {
							select {
							case <-resumedSeen:
							case <-ctx.Done():
								return protocol.ProviderResponse{}, ctx.Err()
							case <-time.After(5 * time.Second):
								return protocol.ProviderResponse{}, errors.New("resumed worker never reached provider")
							}
							waitInactive(t, s, childID)
							return finalResponse("parent done"), nil
						}
					}
					return toolCallResponse("r_deny", "resume_subagent", fmt.Sprintf(`{"child_session_id":%q,"epoch":1}`, childID)), nil
				}
			}
			for _, m := range req.Messages {
				if m.Role == "tool" && m.ToolCallID == "s_deny" {
					var res struct {
						Task struct {
							SessionID string `json:"sessionId"`
						} `json:"task"`
					}
					_ = json.Unmarshal([]byte(m.Content), &res)
					childID = res.Task.SessionID
					return finalResponse("started"), nil
				}
			}
			return toolCallResponse("s_deny", "start_task", `{"objective":"DENY-CHILD:work","agent":"fixer"}`), nil
		}}
		bindRef(e, "b62", childProv)
		parentRef := bindRef(e, "b1", parentProv)
		parent, err := e.NewSession(ctx, SessionOptions{Goal: "orchestrate with denylist"})
		if err != nil {
			t.Fatal(err)
		}
		orchAllow := []string{"start_task", "resume_subagent", "list_subagents", "task_inspect"}
		opts := AgentOptions{
			ModelRef:       parentRef,
			Policy:         "read-only",
			Delegation:     "isolated",
			Interactive:    true,
			MaxSteps:       4,
			ToolAllowlist:  orchAllow,
			ChildExecution: &ChildExecutionOptions{MaxSteps: 1},
		}
		if _, err := s.Start(ctx, parent.ID, opts); err != nil {
			t.Fatal(err)
		}
		waitInactive(t, s, parent.ID)
		waitInactive(t, s, childID)
		beforeContract, err := e.store.ChildLaunch(ctx, childID)
		if err != nil {
			t.Fatal(err)
		}

		opts.Input = "resume with deny"
		opts.ToolDenylist = []string{"write_file"}
		opts.ChildExecution = &ChildExecutionOptions{MaxSteps: 3}
		if _, err := s.Start(ctx, parent.ID, opts); err != nil {
			t.Fatal(err)
		}
		waitInactive(t, s, parent.ID, childID)

		mu.Lock()
		reqs := slices.Clone(childReqs)
		mu.Unlock()
		if len(reqs) < 2 {
			t.Fatalf("expected resumed child request, got %d", len(reqs))
		}
		if !hasTool(reqs[0], "write_file") || hasTool(reqs[1], "write_file") {
			t.Fatalf("parent ToolDenylist failed to remove write_file: initial=%v resumed=%v", hasTool(reqs[0], "write_file"), hasTool(reqs[1], "write_file"))
		}
		if !hasTool(reqs[1], "apply_patch") || !hasTool(reqs[1], "replace_in_file") || len(reqs[1].Tools) != len(reqs[0].Tools)-1 {
			t.Fatalf("unexpected narrowed tool set: initial=%d resumed=%d", len(reqs[0].Tools), len(reqs[1].Tools))
		}
		checkRemovedToolNotice(t, reqs[1], beforeContract.Tools)
	})

	t.Run("empty_tool_contract_never_widens", func(t *testing.T) {
		ctx := context.Background()
		root, _ := taskRepo(t)
		e, s := openTaskEngine(t, root)
		defer func() { s.Close(); _ = e.Close() }()

		// Discover the exact read-only tool catalog so we can legitimately reserve a zero-tool contract
		// without mutating SQLite or forging contract digests.
		var allReadOnly []string
		probeProv := &exitProvider{fn: func(_ context.Context, _ int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			allReadOnly = toolNames(req)
			return finalResponse("ok"), nil
		}}
		probeParent := newParentSession(t, e, probeProv)
		probeCtrl := subagentController{supervisor: s, parentID: probeParent, parentOpts: AgentOptions{MaxSteps: 1}}
		probeChild := recoveryReadChild(t, &probeCtrl, "discover tools")
		waitInactive(t, s, probeChild)
		if len(allReadOnly) == 0 {
			t.Fatal("failed to discover baseline read-only tool names")
		}

		var mu sync.Mutex
		var childReqs []protocol.ProviderRequest
		resumedDone := make(chan struct{})
		closeResumedDone := sync.OnceFunc(func() { close(resumedDone) })
		childProv := &exitProvider{fn: func(_ context.Context, _ int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			mu.Lock()
			childReqs = append(childReqs, req)
			n := len(childReqs)
			mu.Unlock()
			if n == 1 {
				// Invoke a non-offered tool on MaxSteps=1 so Run 1 interrupts cleanly at max_steps (epoch=1) with zero tools.
				return toolCallResponse("ec1", "list_dir", `{"path":"."}`), nil
			}
			closeResumedDone()
			return finalResponse("zero-tool resume complete"), nil
		}}
		// Spawn empty-tool child via subagentController with parent ToolDenylist = allReadOnly
		// (so immutable ChildLaunchContract records Tools: [] legitimately).
		parent := newParentSession(t, e, childProv)
		bindRef(e, "b0", childProv)
		spawnCtrl := subagentController{
			supervisor: s,
			parentID:   parent,
			parentOpts: AgentOptions{MaxSteps: 1, ToolDenylist: allReadOnly},
		}
		childID := recoveryReadChild(t, &spawnCtrl, "EMPTY-CONTRACT-CHILD")
		waitInactive(t, s, childID)

		contract, err := e.store.ChildLaunch(ctx, childID)
		if err != nil || contract == nil || len(contract.Tools) != 0 {
			t.Fatalf("expected empty-tool launch contract, got %+v %v", contract, err)
		}
		priorEmpty, err := e.store.Get(ctx, childID)
		if err != nil || priorEmpty.Status != "interrupted" || priorEmpty.RunEpoch != 1 {
			t.Fatalf("empty-contract initial row: %+v %v", priorEmpty, err)
		}

		// Turn 2: lift parent ToolDenylist completely and resume via parent tool; empty contract MUST NOT widen.
		parentProv := &exitProvider{fn: func(ctx context.Context, _ int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			for _, prev := range req.Messages {
				if prev.Role == "tool" && prev.ToolCallID == "r_empty" {
					var rec session.ChildRecoveryResult
					_ = json.Unmarshal([]byte(prev.Content), &rec)
					if rec.RunID == "" {
						t.Errorf("empty-contract resume_subagent failed: %s", prev.Content)
						return finalResponse("resume denied"), nil
					}
					select {
					case <-resumedDone:
					case <-ctx.Done():
						return protocol.ProviderResponse{}, ctx.Err()
					case <-time.After(5 * time.Second):
						t.Errorf("resumed empty-contract child timed out")
						return finalResponse("timeout"), nil
					}
					waitInactive(t, s, childID)
					return finalResponse("parent done"), nil
				}
			}
			return toolCallResponse("r_empty", "resume_subagent", fmt.Sprintf(`{"child_session_id":%q,"epoch":1}`, childID)), nil
		}}
		parentRef := bindRef(e, "b1", parentProv)
		opts2 := AgentOptions{
			ModelRef:       parentRef,
			Input:          "resume empty",
			Policy:         "read-only",
			Interactive:    true,
			MaxSteps:       4,
			ToolAllowlist:  []string{"spawn_subagent", "resume_subagent", "list_subagents"},
			ChildExecution: &ChildExecutionOptions{MaxSteps: 3},
		}
		if _, err := s.Start(ctx, parent, opts2); err != nil {
			t.Fatal(err)
		}
		waitInactive(t, s, parent, childID)

		mu.Lock()
		reqs := slices.Clone(childReqs)
		mu.Unlock()
		if len(reqs) != 2 || len(reqs[0].Tools) != 0 || len(reqs[1].Tools) != 0 {
			t.Fatalf("empty tool contract widened on resume: count=%d initial=%v resumed=%v",
				len(reqs), toolNames(reqs[0]), toolNames(reqs[len(reqs)-1]))
		}
	})

	t.Run("policy_revoked_tool_not_restored", func(t *testing.T) {
		ctx := context.Background()
		initialCfg := catalogWithAgents(delegationAgents)
		narrowedCfg := strings.Replace(initialCfg, `"policy": "workspace"`, `"policy": "read-only"`, 1)
		useGlobalConfig(t, initialCfg)
		root := t.TempDir()
		initGitRepo(t, root)
		e, s := openTaskEngine(t, root)
		defer func() { s.Close(); _ = e.Close() }()

		var mu sync.Mutex
		var initialReq, resumedReq protocol.ProviderRequest
		resumedSeen := make(chan struct{})
		closeResumedSeen := sync.OnceFunc(func() { close(resumedSeen) })
		var childID string
		childProv := &exitProvider{fn: func(_ context.Context, _ int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			mu.Lock()
			if len(initialReq.Messages) == 0 {
				initialReq = req
				mu.Unlock()
				return toolCallResponse("p1", "list_dir", `{"path":"."}`), nil
			}
			resumedReq = req
			mu.Unlock()
			closeResumedSeen()
			return finalResponse("narrowed complete"), nil
		}}
		parentProv := &exitProvider{fn: func(ctx context.Context, _ int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			for _, m := range req.Messages {
				if m.Role == "user" && m.Content == "resume after policy narrow" {
					for _, prev := range req.Messages {
						if prev.Role == "tool" && prev.ToolCallID == "r_pol" {
							select {
							case <-resumedSeen:
							case <-ctx.Done():
								return protocol.ProviderResponse{}, ctx.Err()
							case <-time.After(5 * time.Second):
								return protocol.ProviderResponse{}, errors.New("resumed policy-narrowed child timed out")
							}
							waitInactive(t, s, childID)
							return finalResponse("parent done"), nil
						}
					}
					return toolCallResponse("r_pol", "resume_subagent", fmt.Sprintf(`{"child_session_id":%q,"epoch":1}`, childID)), nil
				}
			}
			for _, m := range req.Messages {
				if m.Role == "tool" && m.ToolCallID == "s_pol" {
					var res struct {
						Task struct {
							SessionID string `json:"sessionId"`
						} `json:"task"`
					}
					_ = json.Unmarshal([]byte(m.Content), &res)
					childID = res.Task.SessionID
					return finalResponse("started fixer"), nil
				}
			}
			return toolCallResponse("s_pol", "start_task", `{"objective":"inspect fixture","agent":"fixer"}`), nil
		}}
		bindRef(e, "b62", childProv)
		parentRef := bindRef(e, "b1", parentProv)
		parent, err := e.NewSession(ctx, SessionOptions{Goal: "policy revoke test"})
		if err != nil {
			t.Fatal(err)
		}
		orchAllow := []string{"start_task", "resume_subagent", "list_subagents", "task_inspect"}
		opts := AgentOptions{
			ModelRef:       parentRef,
			Policy:         "read-only",
			Delegation:     "isolated",
			Interactive:    true,
			MaxSteps:       4,
			ToolAllowlist:  orchAllow,
			ChildExecution: &ChildExecutionOptions{MaxSteps: 1},
		}
		if _, err := s.Start(ctx, parent.ID, opts); err != nil {
			t.Fatal(err)
		}
		waitInactive(t, s, parent.ID)
		waitInactive(t, s, childID)
		if !hasTool(initialReq, "write_file") || !hasTool(initialReq, "apply_patch") || !hasTool(initialReq, "replace_in_file") {
			t.Fatalf("expected initial fixer worker to have workspace tools: %v", toolNames(initialReq))
		}
		beforeContract, err := e.store.ChildLaunch(ctx, childID)
		if err != nil {
			t.Fatal(err)
		}

		// Narrow fixer agent policy to read-only in global config and reopen Engine.
		s.Close()
		if err := e.Close(); err != nil {
			t.Fatal(err)
		}
		dir, err := config.GlobalDir()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, config.FileName), []byte(narrowedCfg), 0600); err != nil {
			t.Fatal(err)
		}
		e, s = openTaskEngine(t, root)
		bindRef(e, "b62", childProv)
		parentRef = bindRef(e, "b1", parentProv)

		opts.ModelRef = parentRef
		opts.Input = "resume after policy narrow"
		opts.ChildExecution = &ChildExecutionOptions{MaxSteps: 3}
		if _, err := s.Start(ctx, parent.ID, opts); err != nil {
			t.Fatal(err)
		}
		waitInactive(t, s, parent.ID, childID)

		if len(resumedReq.Messages) == 0 {
			t.Fatal("resumed worker never ran under narrowed policy")
		}
		if hasTool(resumedReq, "write_file") || hasTool(resumedReq, "apply_patch") || hasTool(resumedReq, "replace_in_file") {
			t.Fatalf("policy-revoked write tools restored on resume: %v", toolNames(resumedReq))
		}
		if !hasTool(resumedReq, "read_file") || !hasTool(resumedReq, "list_dir") {
			t.Fatalf("read-only tools unexpectedly stripped under narrowed policy: %v", toolNames(resumedReq))
		}
		checkRemovedToolNotice(t, resumedReq, beforeContract.Tools)
	})

	t.Run("revoked_delegation_eligibility_zero_child_requests", func(t *testing.T) {
		ctx := context.Background()
		useGlobalConfig(t, catalogWithAgents(delegationAgents))
		root := t.TempDir()
		initGitRepo(t, root)
		e, s := openTaskEngine(t, root)
		defer func() { s.Close(); _ = e.Close() }()

		var mu sync.Mutex
		childCalls := 0
		var childID string
		var lastResumeResult string
		childProv := &exitProvider{fn: func(_ context.Context, _ int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			mu.Lock()
			childCalls++
			mu.Unlock()
			return toolCallResponse("rd1", "list_dir", `{"path":"."}`), nil
		}}
		parentProv := &exitProvider{fn: func(_ context.Context, _ int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			for _, m := range req.Messages {
				if m.Role == "user" && strings.HasPrefix(m.Content, "attempt-resume-") {
					callID := "call_" + m.Content
					for _, prev := range req.Messages {
						if prev.Role == "tool" && prev.ToolCallID == callID {
							lastResumeResult = prev.Content
							return finalResponse("handled refusal"), nil
						}
					}
					return toolCallResponse(callID, "resume_subagent", fmt.Sprintf(`{"child_session_id":%q,"epoch":1}`, childID)), nil
				}
			}
			for _, m := range req.Messages {
				if m.Role == "tool" && m.ToolCallID == "start_rd" {
					var res struct {
						Task struct {
							SessionID string `json:"sessionId"`
						} `json:"task"`
					}
					_ = json.Unmarshal([]byte(m.Content), &res)
					childID = res.Task.SessionID
					return finalResponse("started"), nil
				}
			}
			return toolCallResponse("start_rd", "start_task", `{"objective":"REVOKED-DELEG-CHILD","agent":"fixer"}`), nil
		}}
		bindRef(e, "b62", childProv)
		parentRef := bindRef(e, "b1", parentProv)
		parent, err := e.NewSession(ctx, SessionOptions{Goal: "delegation revocation"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Start(ctx, parent.ID, AgentOptions{
			ModelRef:       parentRef,
			Policy:         "read-only",
			Delegation:     "isolated",
			Interactive:    true,
			MaxSteps:       4,
			ToolAllowlist:  []string{"start_task", "resume_subagent", "list_subagents"},
			ChildExecution: &ChildExecutionOptions{MaxSteps: 1},
		}); err != nil {
			t.Fatal(err)
		}
		waitInactive(t, s, parent.ID)
		waitInactive(t, s, childID)

		for _, tc := range []struct {
			name       string
			delegation string
			allow      []string
			deny       []string
		}{
			{name: "start_task_removed_from_allowlist", delegation: "isolated", allow: []string{"resume_subagent", "list_subagents"}},
			{name: "start_task_denied", delegation: "isolated", allow: []string{"start_task", "resume_subagent", "list_subagents"}, deny: []string{"start_task"}},
			{name: "delegation_grant_revoked", delegation: "none", allow: []string{"start_task", "resume_subagent", "list_subagents"}},
		} {
			lastResumeResult = ""
			if _, err := s.Start(ctx, parent.ID, AgentOptions{
				ModelRef:      parentRef,
				Input:         "attempt-resume-" + tc.name,
				Policy:        "read-only",
				Delegation:    tc.delegation,
				Interactive:   true,
				MaxSteps:      3,
				ToolAllowlist: tc.allow,
				ToolDenylist:  tc.deny,
			}); err != nil {
				t.Fatalf("%s: Start parent: %v", tc.name, err)
			}
			waitInactive(t, s, parent.ID)
			mu.Lock()
			calls := childCalls
			mu.Unlock()
			row, err := e.store.Get(ctx, childID)
			if err != nil || calls != 1 || row.RunEpoch != 1 || !strings.Contains(lastResumeResult, "error") {
				t.Fatalf("%s: expected zero resumed child requests and refusal, got calls=%d epoch=%d result=%q err=%v",
					tc.name, calls, row.RunEpoch, lastResumeResult, err)
			}
		}
	})
}
