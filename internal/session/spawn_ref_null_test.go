package session

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

// A valid JSON null in a relation's metadata is an empty object for the spawn reference: the admitted child commits
// with its reference, and nothing panics.
func TestSpawnRefAcceptsNullRelationMetadata(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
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
	const digest = "sha256:3333333333333333333333333333333333333333333333333333333333333333"
	if err := store.AdmitExecution(ctx, ExecutionAdmission{
		SessionID: "p", RunID: "run-1", ExecutionID: "ex-1", RequestID: "req-1",
		ToolCallID: "spawn-1", ToolName: "spawn_subagent", ArgsDigest: digest, PreUnavailable: true,
	}); err != nil {
		t.Fatal(err)
	}
	ref := SpawnRef{ParentRunID: "run-1", ParentEpoch: 1, ToolCallID: "spawn-1", ExecutionID: "ex-1"}
	rel := Relation{ParentSessionID: "p", ChildSessionID: "c-null", Kind: "subagent", Metadata: json.RawMessage("null"), SpawnRef: &ref, SpawnDigest: testSpawnDigest}
	if err := store.CreateChildWithMessage(ctx, Session{ID: "c-null", Goal: "g", Status: "created"}, protocol.Message{Role: "user", Content: "task"}, rel); err != nil {
		t.Fatalf("valid null metadata with a valid reference: %v", err)
	}
	edges, err := store.AllChildRelations(ctx, "p")
	if err != nil || len(edges) != 1 {
		t.Fatalf("edges after the null-metadata attempt: %d %v", len(edges), err)
	}
	var m struct {
		SpawnRef SpawnRef `json:"spawnRef"`
	}
	if err := json.Unmarshal(edges[0].Metadata, &m); err != nil || m.SpawnRef != ref {
		t.Fatalf("persisted reference %+v (%v), want %+v", m.SpawnRef, err, ref)
	}
}
