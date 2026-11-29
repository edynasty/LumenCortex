package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
)

// An isolated start_task names the admitted execution of its own call: the edge's reference matches the durable
// execution record and the committed epoch, and is not inferred from the goal or the tool result.
func TestExecutionTaskNamesAdmittedParentExecution(t *testing.T) {
	ctx := context.Background()
	root, _ := taskRepo(t)
	engine, supervisor := openTaskEngine(t, root)
	defer engine.Close()
	defer supervisor.Close()
	fake := &taskFake{}
	parent := newParentSession(t, engine, fake)
	startAndWait(t, supervisor, parent, "please start the change", DelegationIsolated)
	edges, err := engine.store.AllChildRelations(ctx, parent)
	if err != nil {
		t.Fatal(err)
	}
	var edge *session.Relation
	for i := range edges {
		if edges[i].Kind == RelationExecution {
			if edge != nil {
				t.Fatal("fixture created two execution children")
			}
			edge = &edges[i]
		}
	}
	if edge == nil {
		t.Fatal("fixture created no execution child")
	}
	calls, err := engine.store.ListAnsweredExecutions(ctx, parent, 0)
	if err != nil {
		t.Fatal(err)
	}
	var id string
	for _, c := range calls {
		if c.ToolCallID == "start" && c.ToolName == "start_task" {
			if id != "" {
				t.Fatal("fixture admitted start_task twice")
			}
			id = c.ExecutionID
		}
	}
	if id == "" {
		t.Fatal("fixture did not admit the start_task call")
	}
	rec, err := engine.store.Execution(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	parentRow, err := engine.store.Get(ctx, parent)
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		SpawnRef session.SpawnRef `json:"spawnRef"`
	}
	if err := json.Unmarshal(edge.Metadata, &m); err != nil {
		t.Fatal(err)
	}
	if m.SpawnRef.ParentRunID != rec.RunID || m.SpawnRef.ToolCallID != "start" || m.SpawnRef.ExecutionID != id || m.SpawnRef.ParentEpoch != parentRow.RunEpoch {
		t.Fatalf("execution edge names %+v, want run %s call start execution %s epoch %d", m.SpawnRef, rec.RunID, id, parentRow.RunEpoch)
	}
}

// A host-approved proposal starts through StartProposedTask, and that route claims no agent spawn reference even when an
// inherited context carries one: the persisted child names its task and no spawnRef.
func TestHostProposalDoesNotClaimAgentSpawnRef(t *testing.T) {
	ctx := context.Background()
	root, _ := taskRepo(t)
	engine, supervisor := openTaskEngine(t, root)
	defer engine.Close()
	defer supervisor.Close()
	fake := &limitFake{results: map[string]string{}}
	parent := newParentSession(t, engine, fake)
	startAndWait(t, supervisor, parent, "propose", DelegationPropose)
	tasks := taskStateOf(t, engine, parent).Tasks
	if len(tasks) != 1 {
		t.Fatalf("tasks %+v, want one proposal", tasks)
	}
	inherited := session.WithSpawnRef(ctx, session.SpawnRef{ParentRunID: "run-1", ParentEpoch: 1, ToolCallID: "c", ExecutionID: "e"})
	started, err := supervisor.StartProposedTask(inherited, parent, tasks[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	rel, err := engine.store.ParentRelation(ctx, started.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	var meta struct {
		TaskID   string            `json:"taskId"`
		SpawnRef *session.SpawnRef `json:"spawnRef"`
	}
	if err := json.Unmarshal(rel.Metadata, &meta); err != nil {
		t.Fatal(err)
	}
	if meta.TaskID != tasks[0].ID || meta.SpawnRef != nil {
		t.Fatalf("host proposal child names task %q with reference %+v, want task %q and no reference", meta.TaskID, meta.SpawnRef, tasks[0].ID)
	}
	c, err := engine.store.ChildLaunch(ctx, started.SessionID)
	if err != nil || c == nil || c.ParentID != parent || c.SpawnRef != nil {
		t.Fatalf("approved proposal has the wrong launch provenance: %+v %v", c, err)
	}
}

// An agent-admitted parent must carry a reference that names its own current Run, call and session.
func TestAdmittedSpawnRequiresItsOwnRunReference(t *testing.T) {
	ctx := context.Background()
	admitted := AgentOptions{admission: &session.RunAdmission{SessionID: "p", RunID: "run-1"}}
	if _, err := childSpawnRef(ctx, "p", admitted); !errors.Is(err, session.ErrRunAdmission) {
		t.Fatalf("admitted parent without a reference: %v, want ErrRunAdmission", err)
	}
	good := session.WithSpawnRef(ctx, session.SpawnRef{ParentRunID: "run-1", ParentEpoch: 1, ToolCallID: "c", ExecutionID: "e"})
	if ref, err := childSpawnRef(good, "p", admitted); err != nil || ref == nil || ref.ToolCallID != "c" {
		t.Fatalf("admitted parent with its reference: %+v %v", ref, err)
	}
	if _, err := childSpawnRef(good, "other", admitted); !errors.Is(err, session.ErrRunAdmission) {
		t.Fatalf("reference for another session: %v, want ErrRunAdmission", err)
	}
	stale := session.WithSpawnRef(ctx, session.SpawnRef{ParentRunID: "run-0", ParentEpoch: 1, ToolCallID: "c", ExecutionID: "e"})
	if _, err := childSpawnRef(stale, "p", admitted); !errors.Is(err, session.ErrRunAdmission) {
		t.Fatalf("reference for another run: %v, want ErrRunAdmission", err)
	}
}
