package runtime

import (
	"context"
	"encoding/json"
	"testing"
)

// A relation must name the exact admitted call that created the child. The
// tool's result text and the child goal are not stable recovery identities.
func TestSpawnRelationNamesAdmittedParentExecution(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	initGitRepo(t, root)
	e, s := openTaskEngine(t, root)
	defer e.Close()
	defer s.Close()
	p := &limitFake{results: map[string]string{}}
	parent := newParentSession(t, e, p)
	startAndWait(t, s, parent, "spawn", DelegationPropose)
	edges, err := e.store.AllChildRelations(ctx, parent)
	if err != nil || len(edges) != 1 || edges[0].Kind != RelationSubagent {
		t.Fatalf("expected one spawned child: edges=%d err=%v", len(edges), err)
	}
	calls, err := e.store.ListAnsweredExecutions(ctx, parent, 0)
	if err != nil {
		t.Fatal(err)
	}
	var id string
	for _, c := range calls {
		if c.ToolCallID == "spawn" && c.ToolName == "spawn_subagent" {
			if id != "" {
				t.Fatal("fixture admitted the parent spawn twice")
			}
			id = c.ExecutionID
		}
	}
	if id == "" {
		t.Fatal("fixture did not admit the parent spawn")
	}
	rec, err := e.store.Execution(ctx, id)
	if err != nil || rec.SessionID != parent || rec.RunID == "" {
		t.Fatalf("missing durable parent execution: %v", err)
	}
	var m struct {
		SpawnRef struct {
			ParentRunID string `json:"parentRunId"`
			ToolCallID  string `json:"toolCallId"`
			ExecutionID string `json:"executionId"`
		} `json:"spawnRef"`
	}
	if err := json.Unmarshal(edges[0].Metadata, &m); err != nil {
		t.Fatal(err)
	}
	if m.SpawnRef.ParentRunID != rec.RunID || m.SpawnRef.ExecutionID != id || m.SpawnRef.ToolCallID != rec.ToolCallID {
		t.Fatal("the committed child relation does not identify its admitted parent run, call and execution")
	}
}
