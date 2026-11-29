package session

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

// Two independent stores racing to create a child for one admitted parent dispatch: exactly one child is created, the
// loser observes the winner as *ExistingSpawn, and the claim survives reopen. A refused edge leaves no claim behind.
func TestSpawnClaimSerializesAcrossStores(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state")
	a, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if err := a.Create(ctx, Session{ID: "p", Goal: "parent", Status: "running"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.BeginRun(ctx, "p", RunStart{RunID: "run-1", Input: &protocol.Message{Role: "user", Content: "go"}}); err != nil {
		t.Fatal(err)
	}
	f0, l0 := int64(0), int64(0)
	if _, err := a.AdmitRequest(ctx, RequestAdmission{RequestID: "req-1", SessionID: "p", RunID: "run-1", Purpose: PurposeMain,
		Step: 1, FirstSeq: &f0, LastSeq: &l0, ProjectionVersion: 2, LineageComplete: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.AppendAnswered(ctx, "p", "req-1", protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "spawn-1", Name: "spawn_subagent"}}}); err != nil {
		t.Fatal(err)
	}
	const digest = "sha256:5555555555555555555555555555555555555555555555555555555555555555"
	if err := a.AdmitExecution(ctx, ExecutionAdmission{SessionID: "p", RunID: "run-1", ExecutionID: "ex-1", RequestID: "req-1",
		ToolCallID: "spawn-1", ToolName: "spawn_subagent", ArgsDigest: digest, PreUnavailable: true}); err != nil {
		t.Fatal(err)
	}
	ref := SpawnRef{ParentRunID: "run-1", ParentEpoch: 1, ToolCallID: "spawn-1", ExecutionID: "ex-1"}
	relation := func(child, dig string) Relation {
		r := ref
		return Relation{ParentSessionID: "p", ChildSessionID: child, Kind: "subagent", SpawnRef: &r, SpawnDigest: dig}
	}
	first := protocol.Message{Role: "user", Content: "task"}

	// A refused edge leaves no claim, no child and no message: the next attempt is still the first launch.
	if _, err := a.db.ExecContext(ctx, `CREATE TRIGGER refuse_claim_edge BEFORE INSERT ON session_relations
		BEGIN SELECT RAISE(ABORT,'fixture claim edge refused'); END`); err != nil {
		t.Fatal(err)
	}
	if err := a.CreateChildWithMessage(ctx, Session{ID: "c-refused", Goal: "g", Status: "created"}, first, relation("c-refused", testSpawnDigest)); err == nil {
		t.Fatal("a refused edge was accepted")
	}
	if n := retryInt(t, a, `SELECT count(*) FROM derived_origins WHERE execution_id='ex-1' AND spawn_claim_json IS NULL`); n != 1 {
		t.Fatalf("refused edge left a claim: unclaimed=%d", n)
	}
	if n := retryInt(t, a, `SELECT count(*) FROM sessions WHERE id='c-refused'`) + retryInt(t, a, `SELECT count(*) FROM session_messages WHERE session_id='c-refused'`); n != 0 {
		t.Fatalf("refused edge left %d child rows", n)
	}
	if _, err := a.db.ExecContext(ctx, `DROP TRIGGER refuse_claim_edge`); err != nil {
		t.Fatal(err)
	}

	ids := []string{"c-a", "c-b"}
	stores := []*Store{a, b}
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := range ids {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = stores[i].CreateChildWithMessage(ctx, Session{ID: ids[i], Goal: "g", Status: "created"}, first, relation(ids[i], digest))
		}(i)
	}
	wg.Wait()
	winner := ""
	winners, losers := 0, 0
	for i, err := range errs {
		var existing *ExistingSpawn
		switch {
		case err == nil:
			winners++
			winner = ids[i]
		case errors.As(err, &existing):
			losers++
			if existing.ChildID != ids[1-i] {
				t.Fatalf("loser %d named %q, want the racing winner %q", i, existing.ChildID, ids[1-i])
			}
		default:
			t.Fatalf("unexpected error %v", err)
		}
	}
	if winners != 1 || losers != 1 {
		t.Fatalf("winners=%d losers=%d, want one each: %v", winners, losers, errs)
	}
	if n := retryInt(t, a, `SELECT count(*) FROM session_relations WHERE parent_session_id = 'p' AND kind = 'subagent'`); n != 1 {
		t.Fatalf("edges = %d, want exactly one", n)
	}
	if n := retryInt(t, a, `SELECT count(*) FROM sessions WHERE id IN ('c-a','c-b')`); n != 1 {
		t.Fatalf("child rows = %d, want exactly one", n)
	}
	if n := retryInt(t, a, `SELECT count(*) FROM session_messages WHERE session_id IN ('c-a','c-b')`); n != 1 {
		t.Fatalf("child messages = %d, want exactly one", n)
	}
	a.Close()
	b.Close()
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	var claim string
	if err := reopened.db.QueryRowContext(ctx, `SELECT spawn_claim_json FROM derived_origins WHERE execution_id = 'ex-1'`).Scan(&claim); err != nil {
		t.Fatal(err)
	}
	var keys map[string]any
	if err := json.Unmarshal([]byte(claim), &keys); err != nil {
		t.Fatal(err)
	}
	if len(keys) != 3 || keys["version"] != float64(1) || keys["childId"] != winner || keys["digest"] != digest {
		t.Fatalf("claim after reopen = %v, want exactly version 1, the winner and the digest", keys)
	}
	if got, err := reopened.LookupSpawn(ctx, relation("", digest)); err != nil || got != winner {
		t.Fatalf("lookup after reopen = %q %v, want the winner %q", got, err, winner)
	}
	if _, err := reopened.db.ExecContext(ctx, `UPDATE derived_origins SET outcome='completed' WHERE execution_id='ex-1'`); err != nil {
		t.Fatal(err)
	}
	if got, err := reopened.LookupSpawn(ctx, relation("", digest)); err != nil || got != winner {
		t.Fatalf("lookup after the execution settled = %q %v, want the winner %q", got, err, winner)
	}
	if _, err := reopened.LookupSpawn(ctx, relation("", "sha256:6666666666666666666666666666666666666666666666666666666666666666")); !errors.Is(err, ErrChildLaunchContract) {
		t.Fatalf("a different digest: %v, want ErrChildLaunchContract", err)
	}

	// No state can authorize a replacement child: each refused state leaves no new session or message.
	refuse := func(state string) {
		t.Helper()
		r := relation("replacement", digest)
		if _, err := reopened.LookupSpawn(ctx, r); !errors.Is(err, ErrChildLaunchContract) {
			t.Fatalf("%s: lookup of a replacement: %v, want ErrChildLaunchContract", state, err)
		}
		if err := reopened.CreateChildWithMessage(ctx, Session{ID: "replacement", Goal: "g", Status: "created"}, first, r); !errors.Is(err, ErrChildLaunchContract) {
			t.Fatalf("%s: creation of a replacement: %v, want ErrChildLaunchContract", state, err)
		}
		if n := retryInt(t, reopened, `SELECT count(*) FROM sessions WHERE id = 'replacement'`); n != 0 {
			t.Fatalf("%s left %d replacement session(s)", state, n)
		}
		if n := retryInt(t, reopened, `SELECT count(*) FROM session_messages WHERE session_id = 'replacement'`); n != 0 {
			t.Fatalf("%s left %d replacement message(s)", state, n)
		}
	}
	mustExec := func(query string, args ...any) {
		t.Helper()
		if _, err := reopened.db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	mustExec(`UPDATE derived_origins SET outcome = 'admitted', spawn_claim_json = '{"version":0}' WHERE execution_id = 'ex-1'`)
	refuse("a v0 claim")

	mustExec(`UPDATE derived_origins SET spawn_claim_json = ? WHERE execution_id = 'ex-1'`, claim)
	if got, err := reopened.LookupSpawn(ctx, relation("", digest)); err != nil || got != winner {
		t.Fatalf("restored claim: %q %v, want the winner", got, err)
	}
	mustExec(`INSERT INTO source_fences(scope_kind, scope_ref, epoch, reason, state, created_at, updated_at) VALUES('session', ?, 3, 'fixture', 'active', 't', 't')`, winner)
	refuse("a fenced winner")
	mustExec(`DELETE FROM source_fences WHERE scope_kind = 'session' AND scope_ref = ? AND reason = 'fixture'`, winner)
	if got, err := reopened.LookupSpawn(ctx, relation("", digest)); err != nil || got != winner {
		t.Fatalf("after removing the fixture fence: %q %v, want the winner", got, err)
	}

	if err := reopened.Delete(ctx, winner); err != nil {
		t.Fatal(err)
	}
	refuse("a deleted winner")
	if n := retryInt(t, reopened, `SELECT count(*) FROM derived_origins WHERE execution_id = 'ex-1' AND spawn_claim_json IS NOT NULL`); n != 1 {
		t.Fatalf("claim receipts after the deletion = %d, want the one original", n)
	}
}
