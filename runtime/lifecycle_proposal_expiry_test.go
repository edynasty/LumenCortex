package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/session"
)

// A bounded proposal already past its absolute deadline may be inspected or
// replaced by a new proposal; approval must not launch it on fresh time.
func TestExpiredProposalDoesNotStartAnExecution(t *testing.T) {
	useGlobalConfig(t, catalogWithAgents(delegationAgents))
	ctx := context.Background()
	root, _ := taskRepo(t)
	e, s := openTaskEngine(t, root)
	defer e.Close()
	defer s.Close()
	p := &scriptedParent{call: call("start", "start_task", `{"objective":"CHILD: check the file","agent":"fixer"}`)}
	parent := newParentSession(t, e, p)
	startAndWait(t, s, parent, "propose the check", DelegationPropose)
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
	// Expire the real proposal without erasing its recorded effort or budget:
	// an unrelated missing authority must not mask the deadline under test.
	var bounds map[string]json.RawMessage
	if err := json.Unmarshal(tasks[0]["bounds"], &bounds); err != nil || bounds == nil {
		t.Fatalf("missing recorded proposal bounds: %v", err)
	}
	bounds["deadline"] = json.RawMessage(`"2001-01-01T00:00:00Z"`)
	if tasks[0]["bounds"], err = json.Marshal(bounds); err != nil {
		t.Fatal(err)
	}
	if state["tasks"], err = json.Marshal(tasks); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	version, err := e.store.PutTaskState(ctx, parent, session.TaskStateWrite{Base: row.Version, Reason: "fixture", JSON: raw})
	if err != nil {
		t.Fatal(err)
	}
	worker := &workerFake{}
	bindRef(e, "b62", worker)
	originalTrees := worktreeCount(t, root)
	task, err := s.StartProposedTask(ctx, parent, "t1")
	if task.SessionID != "" {
		waitInactive(t, s, task.SessionID)
	}
	children, readErr := e.store.AllChildRelations(ctx, parent)
	if readErr != nil {
		t.Fatal(readErr)
	}
	worker.mu.Lock()
	sends := len(worker.requests)
	worker.mu.Unlock()
	if !errors.Is(err, agent.ErrRunDeadline) || len(children) != 0 || sends != 0 || worktreeCount(t, root) != originalTrees {
		t.Fatalf("expired proposal was not refused before launch: err=%v children=%d worker requests=%d worktrees=%d->%d",
			err, len(children), sends, originalTrees, worktreeCount(t, root))
	}
	after, err := e.store.LatestTaskState(ctx, parent)
	if err != nil || after.Version != version || !bytes.Equal(after.JSON, raw) {
		t.Fatalf("refusal changed the proposal: before version=%d, after version=%d (%v)", version, after.Version, err)
	}
}
