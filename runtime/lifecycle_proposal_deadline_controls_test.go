package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/protocol"
)

// deadlineCapture records the deadline of the first request a worker receives.
type deadlineCapture struct {
	*workerFake
	deadlines chan time.Time
}

func (p *deadlineCapture) Complete(ctx context.Context, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	if d, ok := ctx.Deadline(); ok {
		select {
		case p.deadlines <- d:
		default:
		}
	}
	return p.workerFake.Complete(ctx, req)
}

// rewriteProposalBounds writes a new task-state version whose only change is the first proposal's bounds.
func rewriteProposalBounds(t *testing.T, e *Engine, parent, bounds string) {
	t.Helper()
	ctx := context.Background()
	row, err := e.store.LatestTaskState(ctx, parent)
	if err != nil {
		t.Fatal(err)
	}
	var state map[string]json.RawMessage
	var tasks []map[string]json.RawMessage
	if err := json.Unmarshal(row.JSON, &state); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(state["tasks"], &tasks); err != nil || len(tasks) != 1 {
		t.Fatalf("expected one recorded proposal: %v (%v)", tasks, err)
	}
	tasks[0]["bounds"] = json.RawMessage(bounds)
	if state["tasks"], err = json.Marshal(tasks); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.PutTaskState(ctx, parent, session.TaskStateWrite{Base: row.Version, Reason: "fixture", JSON: raw}); err != nil {
		t.Fatal(err)
	}
}

// A proposal's deadline is recorded absolutely. Approval later with an earlier caller deadline runs the worker to that
// earlier deadline, even after the approving caller has released its context.
func TestDeferredDeadlineReachesWorker(t *testing.T) {
	useGlobalConfig(t, catalogWithAgents(delegationAgents))
	ctx := context.Background()
	root, _ := taskRepo(t)
	e, s := openTaskEngine(t, root)
	p := &scriptedParent{call: call("start", "start_task", `{"objective":"CHILD: check the file","agent":"fixer"}`)}
	parent := newParentSession(t, e, p)
	recorded := time.Now().UTC().Add(time.Hour).Truncate(time.Millisecond)
	if _, err := s.Start(ctx, parent, AgentOptions{Input: "propose the check", Interactive: true, Delegation: DelegationPropose, Deadline: &recorded, MaxSteps: 4}); err != nil {
		t.Fatal(err)
	}
	waitInactive(t, s, parent)
	s.Close()
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, rs := openTaskEngine(t, root)
	defer reopened.Close()
	defer rs.Close()
	capture := &deadlineCapture{workerFake: &workerFake{}, deadlines: make(chan time.Time, 1)}
	bindRef(reopened, "b62", capture)
	approval := time.Now().UTC().Add(30 * time.Minute).Truncate(time.Millisecond)
	approvalCtx, release := context.WithDeadline(ctx, approval)
	started, err := rs.StartProposedTask(approvalCtx, parent, "t1")
	release()
	if err != nil {
		t.Fatal(err)
	}
	waitInactive(t, rs, started.SessionID)
	select {
	case got := <-capture.deadlines:
		if !got.Equal(approval) {
			t.Fatalf("worker deadline = %v, want the earlier approval deadline %v", got, approval)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the worker received no request")
	}
}

// A proposal recorded without a deadline policy starts nothing new: the refusal is typed and leaves no child, checkout,
// request or mark.
func TestLegacyProposalCannotStartNewChild(t *testing.T) {
	useGlobalConfig(t, catalogWithAgents(delegationAgents))
	ctx := context.Background()
	root, _ := taskRepo(t)
	e, s := openTaskEngine(t, root)
	defer e.Close()
	defer s.Close()
	p := &scriptedParent{call: call("start", "start_task", `{"objective":"CHILD: check the file","agent":"fixer"}`)}
	parent := newParentSession(t, e, p)
	startAndWait(t, s, parent, "propose the check", DelegationPropose)
	rewriteProposalBounds(t, e, parent, `{"maxSteps":4}`)
	version := latestVersion(t, e, parent)
	worker := &workerFake{}
	bindRef(e, "b62", worker)
	trees := worktreeCount(t, root)
	task, err := s.StartProposedTask(ctx, parent, "t1")
	children, readErr := e.store.AllChildRelations(ctx, parent)
	if readErr != nil {
		t.Fatal(readErr)
	}
	worker.mu.Lock()
	sends := len(worker.requests)
	worker.mu.Unlock()
	if !errors.Is(err, ErrChildLaunchContract) || task.SessionID != "" || len(children) != 0 || sends != 0 || worktreeCount(t, root) != trees {
		t.Fatalf("legacy proposal started: err=%v child=%q children=%d requests=%d worktrees=%d->%d",
			err, task.SessionID, len(children), sends, trees, worktreeCount(t, root))
	}
	if latestVersion(t, e, parent) != version {
		t.Fatal("the refused legacy start recorded a mark")
	}
}

// A child that committed its run is recorded even when the parent's mark fails and the approval deadline has since
// passed: the retry observes the same child and marks the parent once, with no new run, checkout or request.
func TestExpiredProposalMayRecordCommittedChild(t *testing.T) {
	useGlobalConfig(t, catalogWithAgents(delegationAgents))
	ctx := context.Background()
	root, _ := taskRepo(t)
	e, s := openTaskEngine(t, root)
	defer e.Close()
	defer s.Close()
	p := &scriptedParent{call: call("start", "start_task", `{"objective":"CHILD: check the file","agent":"fixer"}`)}
	parent := newParentSession(t, e, p)
	startAndWait(t, s, parent, "propose the check", DelegationPropose)
	worker := &workerFake{}
	bindRef(e, "b62", worker)
	faultSQL(t, e, fmt.Sprintf(`CREATE TRIGGER refuse_parent_mark BEFORE INSERT ON task_states
		WHEN NEW.session_id = '%s' AND json_extract(NEW.json, '$.tasks[0].state') = 'started'
		BEGIN SELECT RAISE(ABORT, 'fixture parent mark refused'); END`, parent))
	started, err := s.StartProposedTask(ctx, parent, "t1")
	if err == nil || started.SessionID == "" {
		t.Fatalf("the parent mark was not refused after the child started: child=%q err=%v", started.SessionID, err)
	}
	child := started.SessionID
	waitInactive(t, s, child)
	if state := taskStateOf(t, e, parent).Tasks[0].State; state != taskstate.TaskProposed {
		t.Fatalf("the refused mark left the proposal %s", state)
	}
	faultSQL(t, e, `DROP TRIGGER refuse_parent_mark`)
	rewriteProposalBounds(t, e, parent, `{"maxSteps":4,"deadlineKnown":true,"deadline":"2001-01-01T00:00:00Z"}`)
	children := len(allChildren(t, e, parent))
	trees := worktreeCount(t, root)
	worker.mu.Lock()
	sends := len(worker.requests)
	worker.mu.Unlock()
	again, err := s.StartProposedTask(ctx, parent, "t1")
	if err != nil || again.SessionID != child {
		t.Fatalf("retry after the deadline passed: child=%q err=%v, want %q", again.SessionID, err, child)
	}
	marked := taskStateOf(t, e, parent).Tasks[0]
	if marked.State != taskstate.TaskStarted || marked.SessionID != child {
		t.Fatalf("parent mark after retry = %+v, want started as %s", marked, child)
	}
	worker.mu.Lock()
	after := len(worker.requests)
	worker.mu.Unlock()
	if len(allChildren(t, e, parent)) != children || worktreeCount(t, root) != trees || after != sends {
		t.Fatal("the retry started another run, checkout or request")
	}
}

func latestVersion(t *testing.T, e *Engine, parent string) int64 {
	t.Helper()
	row, err := e.store.LatestTaskState(context.Background(), parent)
	if err != nil {
		t.Fatal(err)
	}
	return row.Version
}

func allChildren(t *testing.T, e *Engine, parent string) []session.Relation {
	t.Helper()
	children, err := e.store.AllChildRelations(context.Background(), parent)
	if err != nil {
		t.Fatal(err)
	}
	return children
}

// A proposal's child that never committed a first Run is not a started task, even when it is interrupted: the approval is
// refused with no new checkout, request or mark, and the lone edge stays as it was.
func TestProposalCannotRecordUnstartedInterruptedChild(t *testing.T) {
	useGlobalConfig(t, catalogWithAgents(delegationAgents))
	ctx := context.Background()
	root, _ := taskRepo(t)
	e, s := openTaskEngine(t, root)
	defer e.Close()
	defer s.Close()
	parent := newParentSession(t, e, &scriptedParent{call: call("start", "start_task", `{"objective":"CHILD: check the file","agent":"fixer"}`)})
	startAndWait(t, s, parent, "propose the check", DelegationPropose)
	child, err := e.createSession(ctx, SessionOptions{Goal: "fixture", Metadata: map[string]any{
		session.MetadataKeySubagent: map[string]any{"parentSessionId": parent, "mode": RelationExecution},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.store.AddRelation(ctx, session.Relation{ParentSessionID: parent, ChildSessionID: child.ID, Kind: RelationExecution,
		Metadata: json.RawMessage(`{"taskId":"t1"}`)}); err != nil {
		t.Fatal(err)
	}
	interrupted := "interrupted"
	if err := e.store.Update(ctx, child.ID, session.Patch{Status: &interrupted}); err != nil {
		t.Fatal(err)
	}
	row, err := e.store.Get(ctx, child.ID)
	if err != nil || row.RunEpoch != 0 || row.CurrentRunID != "" || row.Status != "interrupted" {
		t.Fatalf("fixture child = %+v (%v), want interrupted with no committed Run", row, err)
	}
	original := latestVersion(t, e, parent)
	trees := worktreeCount(t, root)
	worker := &workerFake{}
	bindRef(e, "b62", worker)
	item, err := s.StartProposedTask(ctx, parent, "t1")
	if !errors.Is(err, ErrChildLaunchContract) || item.SessionID != "" {
		t.Fatalf("approval of an unstarted interrupted child: item=%q err=%v, want ErrChildLaunchContract and no item", item.SessionID, err)
	}
	worker.mu.Lock()
	sends := len(worker.requests)
	worker.mu.Unlock()
	if sends != 0 || worktreeCount(t, root) != trees {
		t.Fatalf("refused approval had effects: requests=%d worktrees %d->%d", sends, trees, worktreeCount(t, root))
	}
	if latestVersion(t, e, parent) != original {
		t.Fatal("refused approval recorded a parent mark")
	}
	if edges := allChildren(t, e, parent); len(edges) != 1 || edges[0].ChildSessionID != child.ID {
		t.Fatalf("edges after the refused approval = %+v, want the lone original", edges)
	}
}
