package runtime

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

const admittedStartGoal = "verify the isolated checkout"

// admittedStart is one admitted start_task dispatch of a parent Run, built the way the sealed read-only fixture builds a
// spawn: the parent is admitted, its request answered, and the execution admitted with its exact call.
type admittedStart struct {
	e       *Engine
	s       *RunSupervisor
	p       *executionRetryProvider
	parent  string
	opts    AgentOptions
	inner   context.Context
	root    string
	runLock func()
}

func newAdmittedStart(t *testing.T) admittedStart {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	initGitRepo(t, root)
	e, s := openTaskEngine(t, root)
	t.Cleanup(func() { s.Close() })
	t.Cleanup(func() { e.Close() })
	p := &executionRetryProvider{responses: []protocol.ProviderResponse{
		toolCallResponse("u", "work_unit_update", `{"id":"task","status":"completed","summary":"done"}`),
		finalResponse("done"),
	}}
	parent := newParentSession(t, e, p)
	lock, err := e.acquireRun(ctx, parent)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Release() })
	a, err := e.store.AdmitRun(ctx, parent, "parent-run", session.CognitionInherit, nil)
	if err != nil {
		t.Fatal(err)
	}
	row, _, err := e.store.BeginRun(ctx, parent, session.RunStart{RunID: a.RunID, Admission: &a})
	if err != nil {
		t.Fatal(err)
	}
	var seq int64
	args := fmt.Sprintf(`{"objective":%q}`, admittedStartGoal)
	call := protocol.ToolCall{ID: "start-1", Name: "start_task", Arguments: []byte(args)}
	if _, err := e.store.AdmitRequest(ctx, session.RequestAdmission{
		RequestID: "request-1", SessionID: parent, RunID: a.RunID, Purpose: session.PurposeMain,
		Step: 1, FirstSeq: &seq, LastSeq: &seq, ProjectionVersion: 2, LineageComplete: true,
		Effort: &session.RequestEffort{Source: "default"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.AppendAnswered(ctx, parent, "request-1", protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call}}); err != nil {
		t.Fatal(err)
	}
	if err := e.store.AdmitExecution(ctx, session.ExecutionAdmission{
		SessionID: parent, RunID: a.RunID, ExecutionID: "dispatch-start", RequestID: "request-1",
		ToolCallID: call.ID, ToolName: call.Name, ArgsDigest: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(args))),
	}); err != nil {
		t.Fatal(err)
	}
	return admittedStart{
		e: e, s: s, p: p, parent: parent, root: root,
		opts:  AgentOptions{admission: &a, MaxSteps: 4, Delegation: DelegationIsolated},
		inner: session.WithSpawnRef(ctx, session.SpawnRef{ParentRunID: a.RunID, ParentEpoch: row.RunEpoch, ToolCallID: call.ID, ExecutionID: "dispatch-start"}),
	}
}

// A repeated admitted start_task names the child its dispatch already created: no second worktree, branch, creation
// event, checkpoint or model send. A changed launch input under the same dispatch is refused without effects.
func TestRepeatedAdmittedExecutionTaskDoesNotProvisionAgain(t *testing.T) {
	ctx := context.Background()
	f := newAdmittedStart(t)
	e, s, p, parent, opts, inner := f.e, f.s, f.p, f.parent, f.opts, f.inner
	events, unsubscribe := e.Events(512)
	defer unsubscribe()
	seen := map[string]int{}
	countEvents := func(kind string) int {
		for {
			select {
			case ev := <-events:
				seen[ev.Type]++
			default:
				return seen[kind]
			}
		}
	}
	trees := func() int {
		list, err := e.repo.GitWorktrees(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return len(list)
	}
	starts := func() int {
		cps, err := e.store.Checkpoints(ctx, parent, 200)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, c := range cps {
			if c.Reason == "task.started" {
				n++
			}
		}
		return n
	}
	first, err := s.startExecutionTask(inner, parent, admittedStartGoal, "", "", opts)
	if err != nil {
		t.Fatalf("original launch: %v", err)
	}
	waitInactive(t, s, first.SessionID)
	c, err := e.store.ChildLaunch(ctx, first.SessionID)
	expected, ok := session.SpawnRefFrom(inner)
	if err != nil || !ok || c == nil || c.SpawnRef == nil || *c.SpawnRef != expected {
		t.Fatalf("child contract lost its admitted execution: %+v %v", c, err)
	}
	treesBefore, createdBefore, startsBefore, requestsBefore := trees(), countEvents("worktree.created"), starts(), p.requests
	if requestsBefore == 0 || createdBefore != 1 || startsBefore != 1 {
		t.Fatalf("original launch: requests=%d creations=%d task.started checkpoints=%d, want requests>0, one creation, one checkpoint",
			requestsBefore, createdBefore, startsBefore)
	}
	second, err := s.startExecutionTask(inner, parent, admittedStartGoal, "", "", opts)
	if err != nil {
		t.Fatalf("identical admitted dispatch: %v", err)
	}
	if second.SessionID != first.SessionID {
		t.Fatalf("identical dispatch named %s, want %s", second.SessionID, first.SessionID)
	}
	if trees() != treesBefore || countEvents("worktree.created") != createdBefore || starts() != startsBefore || p.requests != requestsBefore {
		t.Fatalf("repeated dispatch provisioned again: worktrees %d -> %d, creations %d -> %d, checkpoints %d -> %d, requests %d -> %d",
			treesBefore, trees(), createdBefore, countEvents("worktree.created"), startsBefore, starts(), requestsBefore, p.requests)
	}
	changed := opts
	changed.MaxSteps = 2
	if _, err := s.startExecutionTask(inner, parent, admittedStartGoal, "", "", changed); !errors.Is(err, ErrChildLaunchContract) {
		t.Fatalf("changed launch input under the same dispatch: %v, want ErrChildLaunchContract", err)
	}
	if trees() != treesBefore || p.requests != requestsBefore || starts() != startsBefore {
		t.Fatal("a refused changed dispatch had an effect")
	}
}

// A dispatch whose child is reserved but not started is never reported as a started task: the first call fails with the
// refusal cause, and a repeated call observes the same pending child and returns an error, not a task.
func TestRepeatedAdmittedPendingTaskIsNotStarted(t *testing.T) {
	ctx := context.Background()
	f := newAdmittedStart(t)
	e, s, p, parent, opts, inner := f.e, f.s, f.p, f.parent, f.opts, f.inner
	hooks := t.TempDir()
	if err := os.WriteFile(filepath.Join(hooks, "post-checkout"), []byte("#!/bin/sh\nprintf '%s' preserved > retained.txt\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := execGit(f.root, "config", "core.hooksPath", hooks); err != nil {
		t.Fatalf("git config core.hooksPath: %v %s", err, out)
	}
	faultSQL(t, e, `CREATE TRIGGER refuse_execution_binding BEFORE UPDATE OF metadata_json ON sessions
		WHEN json_extract(OLD.metadata_json, '$.runtime.provisioning') = 1 AND COALESCE(json_extract(NEW.metadata_json, '$.runtime.provisioning'), 0) = 0
		BEGIN SELECT RAISE(ABORT, 'fixture execution binding refused'); END`)
	events, unsubscribe := e.Events(512)
	defer unsubscribe()
	starter := taskStarter{supervisor: s, parentID: parent, parentOpts: opts}
	id, detail, err := starter.StartTask(inner, admittedStartGoal, "", "")
	if err == nil || !errors.Is(err, ErrWorktreeDirty) || id != "" || detail != nil {
		t.Fatalf("first start of the reserved child: id=%q detail=%v err=%v, want the refusal cause and ErrWorktreeDirty", id, detail, err)
	}
	var child string
	edges, err := e.store.AllChildRelations(ctx, parent)
	if err != nil || len(edges) != 1 {
		t.Fatalf("relations after the refused start = %d (%v), want exactly one", len(edges), err)
	}
	child = edges[0].ChildSessionID
	row, err := e.store.Get(ctx, child)
	if err != nil || row.Status != "created" {
		t.Fatalf("reserved child row = %+v (%v), want created", row, err)
	}
	if identity, err := e.recordedRuntime(ctx, child); err != nil || !identity.Provisioning {
		t.Fatalf("reserved child binding = %+v (%v), want provisioning", identity, err)
	}
	planned := filepath.Join(e.worktreeRoot, child)
	before, err := os.ReadFile(filepath.Join(planned, "retained.txt"))
	if err != nil || string(before) != "preserved" {
		t.Fatalf("retained file before the repeat: %q %v", before, err)
	}
	requestsBefore := p.requests
	id, detail, err = starter.StartTask(inner, admittedStartGoal, "", "")
	if err == nil || id != "" || detail != nil {
		t.Fatalf("repeated start reported a reserved child as started: id=%q detail=%v err=%v", id, detail, err)
	}
	cause := seenEvents(events)
	for _, kind := range []string{"session.start", "worktree.created", "task.started", "run.started"} {
		if cause[kind] != 0 {
			t.Fatalf("a reserved child announced %s", kind)
		}
	}
	if p.requests != requestsBefore {
		t.Fatalf("a reserved child made %d model calls", p.requests-requestsBefore)
	}
	if edges, err := e.store.AllChildRelations(ctx, parent); err != nil || len(edges) != 1 || edges[0].ChildSessionID != child {
		t.Fatalf("the repeat changed the child set: %d relations (%v)", len(edges), err)
	}
	after, err := os.ReadFile(filepath.Join(planned, "retained.txt"))
	if err != nil || string(after) != "preserved" {
		t.Fatalf("retained file after the repeat: %q %v", after, err)
	}
}

// seenEvents drains a subscription and counts the events by kind.
func seenEvents(events <-chan Event) map[string]int {
	seen := map[string]int{}
	for {
		select {
		case ev := <-events:
			seen[ev.Type]++
		default:
			return seen
		}
	}
}

func execGit(root string, args ...string) ([]byte, error) {
	return exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput()
}
