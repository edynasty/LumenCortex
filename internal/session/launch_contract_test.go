package session

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
)

// A recorded launch contract reads back verified, is immutable, and stays absent for a child written without one.
func TestChildLaunchContractRoundTripAndImmutable(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Create(ctx, Session{ID: "p", Goal: "parent", Status: "running"}); err != nil {
		t.Fatal(err)
	}
	first := protocol.Message{Role: "user", Content: "private objective"}
	contract := ChildLaunchContract{
		Version: 1, ChildID: "c-1", ParentID: "p", Kind: "subagent", Agent: "explore", Model: "test/b62",
		RoleDigest: "sha256:8888888888888888888888888888888888888888888888888888888888888888", RouteDigest: "sha256:7777777777777777777777777777777777777777777777777777777777777777", Policy: "read-only",
		Tools: []string{"read_file"}, Deny: []string{"bash"}, NoDelegation: true, NoMCP: true,
		Budget: config.Budget{MaxModelRequests: 1}, Effort: "medium", AutoCeiling: "high", Cache: "on",
		Workspace: LaunchBinding{Kind: "local", Path: filepath.Join(t.TempDir(), "work")},
	}
	rel := Relation{ParentSessionID: "p", ChildSessionID: "c-1", Kind: "subagent", Launch: &contract}
	if err := store.CreateChildWithMessage(ctx, Session{ID: "c-1", Goal: "g", Status: "created"}, first, rel); err != nil {
		t.Fatal(err)
	}
	got, err := store.ChildLaunch(ctx, "c-1")
	if err != nil || got == nil || got.Agent != "explore" || got.Budget.MaxModelRequests != 1 || len(got.Tools) != 1 {
		t.Fatalf("contract after the round trip = %+v (%v)", got, err)
	}
	if err := store.CreateChildWithMessage(ctx, Session{ID: "c-0", Goal: "g", Status: "created"}, first,
		Relation{ParentSessionID: "p", ChildSessionID: "c-0", Kind: "subagent"}); err != nil {
		t.Fatal(err)
	}
	if none, err := store.ChildLaunch(ctx, "c-0"); err != nil || none != nil {
		t.Fatalf("a child without a contract read as %+v (%v)", none, err)
	}
	if _, err := store.db.ExecContext(ctx, `UPDATE sessions SET contract_json = '{}' WHERE id = 'c-1'`); err == nil || !strings.Contains(err.Error(), "immutable child launch contract") {
		t.Fatalf("an update to a recorded contract: %v, want the immutability refusal", err)
	}
	if again, err := store.ChildLaunch(ctx, "c-1"); err != nil || again == nil || again.RoleDigest != contract.RoleDigest {
		t.Fatalf("the recorded contract changed: %+v (%v)", again, err)
	}
}

// A contract that cannot be written rolls back the whole creation, claim included: after reopen the admitted dispatch is
// unclaimed and no child, message, edge or contract remains.
func TestChildLaunchContractFailureRollsBackClaim(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Create(ctx, Session{ID: "p", Goal: "parent", Status: "running"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.BeginRun(ctx, "p", RunStart{RunID: "run-1", Input: &protocol.Message{Role: "user", Content: "go"}}); err != nil {
		t.Fatal(err)
	}
	f0, l0 := int64(0), int64(0)
	if _, err := store.AdmitRequest(ctx, RequestAdmission{RequestID: "req-1", SessionID: "p", RunID: "run-1", Purpose: PurposeMain,
		Step: 1, FirstSeq: &f0, LastSeq: &l0, ProjectionVersion: 2, LineageComplete: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendAnswered(ctx, "p", "req-1", protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "spawn-1", Name: "spawn_subagent"}}}); err != nil {
		t.Fatal(err)
	}
	if err := store.AdmitExecution(ctx, ExecutionAdmission{SessionID: "p", RunID: "run-1", ExecutionID: "ex-1", RequestID: "req-1",
		ToolCallID: "spawn-1", ToolName: "spawn_subagent", ArgsDigest: "sha256:1111111111111111111111111111111111111111111111111111111111111111", PreUnavailable: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `CREATE TRIGGER refuse_contract BEFORE UPDATE OF contract_version ON sessions
		WHEN NEW.contract_version = 1 BEGIN SELECT RAISE(ABORT, 'fixture contract refused'); END`); err != nil {
		t.Fatal(err)
	}
	ref := SpawnRef{ParentRunID: "run-1", ParentEpoch: 1, ToolCallID: "spawn-1", ExecutionID: "ex-1"}
	contract := ChildLaunchContract{Version: 1, ChildID: "c-x", ParentID: "p", Kind: "subagent", Agent: "explore", Model: "test/b62",
		RoleDigest: "sha256:8888888888888888888888888888888888888888888888888888888888888888", RouteDigest: "sha256:7777777777777777777777777777777777777777777777777777777777777777", Policy: "read-only",
		NoDelegation: true, NoMCP: true, SpawnRef: &ref, Tools: []string{}, AutoCeiling: "high", Workspace: LaunchBinding{Kind: "local", Path: filepath.Join(t.TempDir(), "work")}}
	err = store.CreateChildWithMessage(ctx, Session{ID: "c-x", Goal: "g", Status: "created"}, protocol.Message{Role: "user", Content: "t"},
		Relation{ParentSessionID: "p", ChildSessionID: "c-x", Kind: "subagent", SpawnRef: &ref, SpawnDigest: testSpawnDigest, Launch: &contract})
	if err == nil || !strings.Contains(err.Error(), "fixture contract refused") {
		t.Fatalf("contract write refused: %v, want the fixture cause", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if n := retryInt(t, reopened, `SELECT count(*) FROM derived_origins WHERE execution_id = 'ex-1' AND spawn_claim_json IS NULL`); n != 1 {
		t.Fatalf("refused contract left the dispatch claimed: unclaimed=%d", n)
	}
	if n := retryInt(t, reopened, `SELECT count(*) FROM sessions WHERE id = 'c-x'`) + retryInt(t, reopened, `SELECT count(*) FROM session_messages WHERE session_id = 'c-x'`) +
		retryInt(t, reopened, `SELECT count(*) FROM session_relations WHERE child_session_id = 'c-x'`); n != 0 {
		t.Fatalf("refused contract left %d child rows", n)
	}
}
