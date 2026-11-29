package session

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

const testSpawnDigest = "sha256:4444444444444444444444444444444444444444444444444444444444444444"

// A child edge names the admitted parent execution that created it. A mismatch, a superseded epoch or an unadmitted
// execution refuses the creation with no child, message or edge left behind, and the persisted reference survives reopen.
func TestSpawnRefRequiresAdmittedCurrentParent(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { store.Close() }()
	if err := store.Create(ctx, Session{ID: "p", Goal: "parent", Status: "running"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.BeginRun(ctx, "p", RunStart{RunID: "run-1", Input: &protocol.Message{Role: "user", Content: "go"}}); err != nil {
		t.Fatal(err)
	}
	f0, l0 := int64(0), int64(0)
	if _, err := store.AdmitRequest(ctx, RequestAdmission{
		RequestID: "req-1", SessionID: "p", RunID: "run-1", Purpose: PurposeMain,
		Step: 1, FirstSeq: &f0, LastSeq: &l0, ProjectionVersion: 2, LineageComplete: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendAnswered(ctx, "p", "req-1", protocol.Message{
		Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "spawn-1", Name: "spawn_subagent"}},
	}); err != nil {
		t.Fatal(err)
	}
	const digest = "sha256:2222222222222222222222222222222222222222222222222222222222222222"
	if err := store.AdmitExecution(ctx, ExecutionAdmission{
		SessionID: "p", RunID: "run-1", ExecutionID: "ex-1", RequestID: "req-1",
		ToolCallID: "spawn-1", ToolName: "spawn_subagent", ArgsDigest: digest, PreUnavailable: true,
	}); err != nil {
		t.Fatal(err)
	}
	ref := SpawnRef{ParentRunID: "run-1", ParentEpoch: 1, ToolCallID: "spawn-1", ExecutionID: "ex-1"}
	first := protocol.Message{Role: "user", Content: "task"}
	edge := func(child string, r SpawnRef) Relation {
		return Relation{ParentSessionID: "p", ChildSessionID: child, Kind: "subagent", SpawnRef: &r, SpawnDigest: testSpawnDigest}
	}
	if err := store.CreateChildWithMessage(ctx, Session{ID: "c-good", Goal: "g", Status: "created"}, first, edge("c-good", ref)); err != nil {
		t.Fatalf("positive attempt: %v", err)
	}
	edges, err := store.AllChildRelations(ctx, "p")
	if err != nil || len(edges) != 1 || edges[0].ChildSessionID != "c-good" {
		t.Fatalf("edges after the positive attempt: %+v %v", edges, err)
	}

	// Reopen: the persisted reference decodes to exactly the admitted one and nothing else is recorded in it.
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	parentRel, err := store.ParentRelation(ctx, "c-good")
	if err != nil {
		t.Fatal(err)
	}
	var meta struct {
		SpawnRef SpawnRef `json:"spawnRef"`
	}
	if err := json.Unmarshal(parentRel.Metadata, &meta); err != nil || meta.SpawnRef != ref {
		t.Fatalf("persisted reference after reopen %+v (%v), want %+v", meta.SpawnRef, err, ref)
	}
	var keys map[string]json.RawMessage
	var wrapper map[string]json.RawMessage
	if err := json.Unmarshal(parentRel.Metadata, &wrapper); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(wrapper["spawnRef"], &keys); err != nil {
		t.Fatal(err)
	}
	if len(keys) != 4 {
		t.Fatalf("persisted reference has %d keys, want exactly parentRunId, parentEpoch, toolCallId, executionId", len(keys))
	}
	for _, k := range []string{"parentRunId", "parentEpoch", "toolCallId", "executionId"} {
		if _, ok := keys[k]; !ok {
			t.Fatalf("persisted reference is missing %q", k)
		}
	}
	if outcome := retryInt(t, store, `SELECT count(*) FROM derived_origins WHERE kind='execution' AND execution_id='ex-1' AND outcome='admitted'`); outcome != 1 {
		t.Fatalf("admitted execution outcome changed by the spawn: %d", outcome)
	}
	if n := retryInt(t, store, `SELECT count(*) FROM session_messages WHERE session_id = 'c-good'`); n != 1 {
		t.Fatalf("child messages after reopen = %d, want exactly one", n)
	}

	refused := []struct {
		name  string
		child string
		ref   SpawnRef
		kind  string
		want  error
	}{
		{"wrong call", "c-call", SpawnRef{ParentRunID: "run-1", ParentEpoch: 1, ToolCallID: "other", ExecutionID: "ex-1"}, "subagent", ErrRunAdmission},
		{"superseded epoch", "c-epoch", SpawnRef{ParentRunID: "run-1", ParentEpoch: 2, ToolCallID: "spawn-1", ExecutionID: "ex-1"}, "subagent", ErrRunSuperseded},
		{"wrong tool for kind", "c-tool", ref, "execution", ErrRunAdmission},
		{"unknown execution", "c-exec", SpawnRef{ParentRunID: "run-1", ParentEpoch: 1, ToolCallID: "spawn-1", ExecutionID: "ex-missing"}, "subagent", ErrRunAdmission},
	}
	for _, c := range refused {
		r := edge(c.child, c.ref)
		r.Kind = c.kind
		err := store.CreateChildWithMessage(ctx, Session{ID: c.child, Goal: "g", Status: "created"}, first, r)
		if !errors.Is(err, c.want) {
			t.Fatalf("%s: err=%v, want %v", c.name, err, c.want)
		}
		if n := retryInt(t, store, `SELECT count(*) FROM sessions WHERE id = '`+c.child+`'`); n != 0 {
			t.Fatalf("%s left %d session row(s)", c.name, n)
		}
		if n := retryInt(t, store, `SELECT count(*) FROM session_messages WHERE session_id = '`+c.child+`'`); n != 0 {
			t.Fatalf("%s left %d message row(s)", c.name, n)
		}
		if n := retryInt(t, store, `SELECT count(*) FROM session_relations WHERE child_session_id = '`+c.child+`'`); n != 0 {
			t.Fatalf("%s left %d edge row(s)", c.name, n)
		}
	}
	if got, _ := store.Get(ctx, "p"); got.RunEpoch != 1 || got.Status != "running" {
		t.Fatalf("parent changed by a refused spawn: %+v", got)
	}
}
