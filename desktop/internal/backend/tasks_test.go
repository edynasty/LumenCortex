package backend

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/protocol"
)

const taskObjective = "Write ok.txt in the task worktree"

// taskProvider answers the parent thread and its execution child. The child is the request that
// offers write_file (the parent runs read-only); the parent proposes one task on its first request.
type taskProvider struct {
	mu            sync.Mutex
	parentTools   [][]string
	childRequests atomic.Int32
	// childBlock, when set, holds the child's first request until the request is cancelled.
	childBlock bool
}

func (p *taskProvider) serve(w http.ResponseWriter, req *http.Request) {
	body, _ := io.ReadAll(req.Body)
	var request struct {
		Tools []struct {
			Function struct {
				Name string `json:"name"`
			} `json:"function"`
		} `json:"tools"`
	}
	_ = json.Unmarshal(body, &request)
	var tools []string
	for _, tool := range request.Tools {
		tools = append(tools, tool.Function.Name)
	}
	if containsString(tools, "write_file") {
		n := p.childRequests.Add(1)
		if p.childBlock {
			<-req.Context().Done()
			return
		}
		switch n {
		case 1:
			replyToolCall(w, "w", "write_file", `{"path":"ok.txt","content":"ok\n"}`)
		case 2:
			replyToolCall(w, "u", "work_unit_update", `{"id":"task","status":"completed","summary":"wrote ok.txt"}`)
		default:
			replyText(w, "ok.txt written")
		}
		return
	}
	p.mu.Lock()
	p.parentTools = append(p.parentTools, tools)
	first := len(p.parentTools) == 1
	p.mu.Unlock()
	if first && containsString(tools, "start_task") {
		replyToolCall(w, "t", "start_task", `{"objective":"`+taskObjective+`"}`)
		return
	}
	replyText(w, "noted")
}

func (p *taskProvider) toolsOf(request int) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if request >= len(p.parentTools) {
		return nil
	}
	return p.parentTools[request]
}

func containsString(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}

func waitSessionsIdle(t *testing.T, r *Runtime, ids ...string) {
	t.Helper()
	ctx := context.Background()
	deadline := time.Now().Add(15 * time.Second)
	for _, id := range ids {
		for {
			r.mu.RLock()
			h := r.host
			r.mu.RUnlock()
			if h != nil {
				if v, err := h.client.GetExecution(ctx, id); err == nil && !v.ActiveHere {
					break
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("session %s is still running", id)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
}

// C3 (ADR-0006 D4) through the Desktop adapter: the thread's grant reaches Core as the user set it.
// none offers no start_task; propose records a proposal and starts nothing; the user's
// StartProposedTask starts exactly that proposal once, as an execution child in its own worktree; the
// child's result reaches the parent as one task_result row at the parent's next turn.
func TestDelegationGrantProposalStartAndDelivery(t *testing.T) {
	workspace := setupGitWorkspace(t)
	provider := &taskProvider{}
	r := openChecksWorkspace(t, workspace, provider.serve)
	trustOpen(t, r)
	ctx := context.Background()
	session, err := r.CreateSession(ctx, "discuss a change")
	if err != nil {
		t.Fatal(err)
	}

	// none: no start_task, no proposal.
	if _, err := r.StartAgent(ctx, session.ID, AgentConfig{Policy: "read-only", MaxSteps: 4}); err != nil {
		t.Fatal(err)
	}
	waitSessionsIdle(t, r, session.ID)
	if containsString(provider.toolsOf(0), "start_task") {
		t.Fatalf("start_task offered without a grant: %v", provider.toolsOf(0))
	}

	// An unknown grant is refused before the run starts or writes anything.
	if _, err := r.ContinueAgent(ctx, session.ID, "go on", AgentConfig{Policy: "read-only", Delegation: "full"}); err == nil {
		t.Fatal("an unknown grant was accepted")
	}

	// propose: the parent's first propose turn records the proposal and starts nothing.
	provider.mu.Lock()
	provider.parentTools = nil
	provider.mu.Unlock()
	if _, err := r.ContinueAgent(ctx, session.ID, "please make the change", AgentConfig{Policy: "read-only", MaxSteps: 4, Delegation: "propose"}); err != nil {
		t.Fatal(err)
	}
	waitSessionsIdle(t, r, session.ID)
	if !containsString(provider.toolsOf(0), "start_task") {
		t.Fatalf("start_task not offered under propose: %v", provider.toolsOf(0))
	}
	info, err := r.TaskState(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(info.State.Tasks) != 1 || info.State.Tasks[0].State != "proposed" || info.State.Tasks[0].SessionID != "" {
		t.Fatalf("tasks after a propose turn = %+v", info.State.Tasks)
	}
	if tree, err := r.SubagentTree(ctx, session.ID); err != nil || len(tree.Nodes) != 0 {
		t.Fatalf("a proposal started a child: %+v %v", tree, err)
	}
	proposal := info.State.Tasks[0]

	// An unknown proposal is refused; the user's Start starts exactly the proposal.
	if _, err := r.StartProposedTask(ctx, session.ID, "nope"); !isHostCode(err, hostapi.CodeNotFound) {
		t.Fatalf("unknown proposal: %v", err)
	}
	started, err := r.StartProposedTask(ctx, session.ID, proposal.ID)
	if err != nil {
		t.Fatal(err)
	}
	if started.TaskID != proposal.ID || started.ParentSessionID != session.ID || started.Runtime.Kind != "worktree" {
		t.Fatalf("started = %+v", started)
	}
	// A second Start of the same proposal is refused and starts nothing.
	if _, err := r.StartProposedTask(ctx, session.ID, proposal.ID); !isHostCode(err, hostapi.CodePreconditionFailed) {
		t.Fatalf("duplicate start: %v", err)
	}
	waitSessionsIdle(t, r, started.SessionID)
	tree, err := r.SubagentTree(ctx, session.ID)
	if err != nil || len(tree.Nodes) != 1 || tree.Nodes[0].Kind != "execution" || tree.Nodes[0].SessionID != started.SessionID || tree.Nodes[0].Status != "completed" {
		t.Fatalf("tree = %+v %v", tree, err)
	}
	if tree.Incomplete || tree.Nodes[0].Runtime == nil || tree.Nodes[0].Runtime.Role != "owner" {
		t.Fatalf("Host execution child has no scoped runtime: %+v", tree)
	}
	// The child wrote in its own worktree, never in the main checkout.
	if _, err := os.Stat(filepath.Join(workspace, "ok.txt")); !os.IsNotExist(err) {
		t.Fatalf("the child wrote to the main checkout: %v", err)
	}
	// Core's projections carry no physical path; the test reads the checkout's location from the daemon.
	if _, err := os.Stat(filepath.Join(sessionWorktreePath(t, r, started.SessionID), "ok.txt")); err != nil {
		t.Fatalf("the child's write is missing from its worktree: %v", err)
	}
	// A finished child keeps nothing open, so the parent is not held by a "tasks" obligation.
	if info, err = r.TaskState(ctx, session.ID); err != nil || containsString(info.Obligations, "tasks") {
		t.Fatalf("obligations after the child finished: %v %v", info.Obligations, err)
	}

	// The parent's next turn receives the result once. Core 1ef291d (HB-RC3-04) delivers a first
	// notification as a runtime_notice row led by protocol.TaskResultHeader and a redelivery as a
	// task_result row; both carry the same TaskResult JSON after the header line.
	if _, err := r.ContinueAgent(ctx, session.ID, "how did it go?", AgentConfig{Policy: "read-only", MaxSteps: 4, Delegation: "propose"}); err != nil {
		t.Fatal(err)
	}
	waitSessionsIdle(t, r, session.ID)
	if _, err := r.ContinueAgent(ctx, session.ID, "thanks", AgentConfig{Policy: "read-only", MaxSteps: 4}); err != nil {
		t.Fatal(err)
	}
	waitSessionsIdle(t, r, session.ID)
	// Other runtime records (including Task State updates) have the same origin as a first
	// delivery, so count only the Host's typed task results. A task records only
	// proposed/started (Core internal/taskstate TaskProposed/TaskStarted); the child's completion is the
	// subagent tree's, asserted above.
	page, err := r.MessagePage(ctx, session.ID, -1, 200)
	if err != nil {
		t.Fatal(err)
	}
	taskNoticeRows := 0
	for _, m := range page.Messages {
		var row viewRow
		if err := json.Unmarshal(m.JSON, &row); err != nil {
			t.Fatal(err)
		}
		if row.Kind == hostapi.MessageKindTaskResult {
			if row.Role != "system" || (row.Origin != protocol.OriginTaskResult && row.Origin != protocol.OriginRuntimeNotice) || row.Content == nil || *row.Content != "" {
				t.Fatalf("unexpected task notice: %s", m.JSON)
			}
			taskNoticeRows++
		}
	}
	if taskNoticeRows != 1 {
		t.Fatalf("task notice rows = %d, want 1", taskNoticeRows)
	}
	info, err = r.TaskState(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	var matched bool
	for _, task := range info.State.Tasks {
		if task.ID == proposal.ID && task.SessionID == started.SessionID && task.State == "started" {
			matched = true
		}
	}
	if !matched {
		t.Fatalf("started task %s not found in TaskState: %+v", proposal.ID, info.State.Tasks)
	}
}

// Stop through the adapter is Core's CancelSubtree: it stops a running execution child that the
// parent's own Cancel does not reach, and reports the ids it cancelled.
func TestCancelSubtreeStopsARunningTask(t *testing.T) {
	workspace := setupGitWorkspace(t)
	provider := &taskProvider{childBlock: true}
	r := openChecksWorkspace(t, workspace, provider.serve)
	trustOpen(t, r)
	ctx := context.Background()
	session, err := r.CreateSession(ctx, "discuss a change")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.StartAgent(ctx, session.ID, AgentConfig{Policy: "read-only", MaxSteps: 4, Delegation: "propose"}); err != nil {
		t.Fatal(err)
	}
	waitSessionsIdle(t, r, session.ID)
	info, err := r.TaskState(ctx, session.ID)
	if err != nil || len(info.State.Tasks) != 1 {
		t.Fatalf("tasks = %+v %v", info.State.Tasks, err)
	}
	started, err := r.StartProposedTask(ctx, session.ID, info.State.Tasks[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for provider.childRequests.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the child never asked the model")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if info, err = r.TaskState(ctx, session.ID); err != nil || !containsString(info.Obligations, "tasks") || info.ReadyForReview {
		t.Fatalf("parent while its task runs: obligations=%v ready=%v err=%v", info.Obligations, info.ReadyForReview, err)
	}
	// The idle parent is not running; its Stop still reaches the task it started.
	if v, err := r.host.client.GetExecution(ctx, started.SessionID); err != nil || !v.ActiveHere {
		t.Fatalf("the task is not running: %+v, %v", v, err)
	}
	cancelled, err := r.CancelSubtree(ctx, session.ID)
	if err != nil || !containsString(cancelled.Requested, started.SessionID) {
		t.Fatalf("CancelSubtree = %v, %v", cancelled, err)
	}
	waitSessionsIdle(t, r, started.SessionID)
	child, err := r.GetSession(ctx, started.SessionID)
	if err != nil || child.Status != "interrupted" {
		t.Fatalf("child after Stop: %+v %v", child, err)
	}
	// The stopped task no longer keeps the parent open as a task, and the parent is not done.
	if info, err = r.TaskState(ctx, session.ID); err != nil || containsString(info.Obligations, "tasks") || info.State.Resolution.State != "open" {
		t.Fatalf("parent after Stop: obligations=%v resolution=%+v err=%v", info.Obligations, info.State.Resolution, err)
	}
	// Nothing is left to stop.
	if cancelled, err = r.CancelSubtree(ctx, session.ID); err != nil || len(cancelled.Requested) != 0 || len(cancelled.Changed) != 0 || len(cancelled.Unknown) != 0 {
		t.Fatalf("second Stop = %v, %v", cancelled, err)
	}
}
