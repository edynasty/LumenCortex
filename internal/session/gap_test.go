package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

// These tests cover Reconcile (design §4.2, invariant I2): it closes the gap at the
// tail of a transcript and nothing else.

func gapStore(t *testing.T) *Store {
	t.Helper()
	return openFixtureStore(t)
}

func gapSession(t *testing.T, store *Store, id, status, errorJSON string) {
	t.Helper()
	v := Session{ID: id, Goal: "goal " + id, Status: status}
	if errorJSON != "" {
		v.Error = json.RawMessage(errorJSON)
	}
	if err := store.Create(context.Background(), v); err != nil {
		t.Fatal(err)
	}
}

func gapRow(t *testing.T, store *Store, id, role string, m protocol.Message) {
	t.Helper()
	m.Role = role
	if _, err := store.AppendMessage(context.Background(), id, role, m); err != nil {
		t.Fatal(err)
	}
}

func calls(ids ...string) []protocol.ToolCall {
	out := make([]protocol.ToolCall, 0, len(ids))
	for _, id := range ids {
		out = append(out, protocol.ToolCall{ID: id, Name: "read_file", Arguments: json.RawMessage(`{}`)})
	}
	return out
}

func rowsOf(t *testing.T, store *Store, id string) []protocol.Message {
	t.Helper()
	rows, err := store.RecentMessages(context.Background(), id, 500)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]protocol.Message, 0, len(rows))
	for _, row := range rows {
		var m protocol.Message
		if err := json.Unmarshal(row.JSON, &m); err != nil {
			t.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}

func TestReconcileClosesOnlyTheUnansweredCallsOfTheTailGap(t *testing.T) {
	ctx := context.Background()
	store := gapStore(t)
	gapSession(t, store, "s", "interrupted", "")
	gapRow(t, store, "s", "user", protocol.Message{Content: "goal"})
	gapRow(t, store, "s", "assistant", protocol.Message{ToolCalls: calls("c1", "c2", "c3")})
	gapRow(t, store, "s", "tool", protocol.Message{ToolCallID: "c2", Name: "read_file", Content: "saved"})

	inserted, err := store.Reconcile(ctx, "s")
	if err != nil || inserted != 2 {
		t.Fatalf("Reconcile inserted=%d err=%v, want 2", inserted, err)
	}
	rows := rowsOf(t, store, "s")
	if len(rows) != 5 {
		t.Fatalf("%d rows, want 5: %+v", len(rows), rows)
	}
	for i, wantID := range map[int]string{3: "c1", 4: "c3"} {
		m := rows[i]
		if m.Role != "tool" || m.ToolCallID != wantID || m.Origin != protocol.OriginToolInterrupted || m.Content != InterruptedToolResult {
			t.Errorf("row %d = %+v, want the %s tool_interrupted result", i, m, wantID)
		}
	}
	if rows[2].Content != "saved" || rows[2].Origin != "" {
		t.Errorf("the saved result was changed: %+v", rows[2])
	}
	if again, err := store.Reconcile(ctx, "s"); err != nil || again != 0 {
		t.Fatalf("second Reconcile inserted=%d err=%v, want 0", again, err)
	}
}

func TestReconcileLeavesANonTailGapUntouched(t *testing.T) {
	ctx := context.Background()
	store := gapStore(t)
	gapSession(t, store, "s", "interrupted", "")
	gapRow(t, store, "s", "user", protocol.Message{Content: "goal"})
	gapRow(t, store, "s", "assistant", protocol.Message{ToolCalls: calls("c1")})
	gapRow(t, store, "s", "user", protocol.Message{Content: "legacy follow-up appended after the gap"})
	gapRow(t, store, "s", "assistant", protocol.Message{Content: "answer"})

	inserted, err := store.Reconcile(ctx, "s")
	if err != nil || inserted != 0 {
		t.Fatalf("Reconcile inserted=%d err=%v, want 0 for a gap followed by another row", inserted, err)
	}
	if got := len(rowsOf(t, store, "s")); got != 4 {
		t.Fatalf("%d rows, want the 4 original rows", got)
	}
}

// A commit counter alone can't detect an unnecessary BEGIN IMMEDIATE. Hold the
// writer on another connection and make contention fail without a timeout race.
func reconcileUnderWriter(t *testing.T, s *Store, ids ...string) {
	t.Helper()
	ctx := t.Context()
	recSQL(t, s, `PRAGMA busy_timeout = 0`)
	writer := countingStore(t, s)
	if err := writer.writeTx(ctx, func(*sql.Conn) error {
		for _, id := range ids {
			if n, err := s.Reconcile(ctx, id); err != nil || n != 0 {
				t.Errorf("Reconcile(%s) with writer held = %d, %v; want read-only no-op", id, n, err)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestReconcileClosedTailSkipsWriterAndHistoricalAudit(t *testing.T) {
	s := gapStore(t)
	for _, id := range []string{"empty", "answer", "boundary", "title"} {
		gapSession(t, s, id, "completed", "")
	}
	gapRow(t, s, "answer", "assistant", assistant("done"))
	// Even within one batch, stop at the user row. A corrupt old assistant
	// and a non-tail gap behind that boundary aren't inputs to recovery.
	recSQL(t, s, `INSERT INTO session_messages(session_id,seq,role,json) VALUES ('boundary',0,'assistant','not JSON')`)
	gapRow(t, s, "boundary", "assistant", protocol.Message{ToolCalls: calls("old")})
	gapRow(t, s, "boundary", "user", protocol.Message{Content: "new turn"})
	gapRow(t, s, "boundary", "tool", protocol.Message{ToolCallID: "other"})
	lock, err := s.AcquireTitle("title")
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	admit(t, s, RequestAdmission{SessionID: "title", RequestID: "live", Purpose: PurposeTitle})
	reconcileUnderWriter(t, s, "empty", "answer", "boundary", "title")
	if got := transcriptRows(t, s, "boundary"); got != 4 {
		t.Fatalf("repaired a non-tail gap: %d rows", got)
	}
}

func TestReconcileDeepAcceptedArguments(t *testing.T) {
	ctx, s := t.Context(), gapStore(t)
	gapSession(t, s, "deep", "created", "")
	start, _, err := s.BeginRun(ctx, "deep", RunStart{RunID: "r1", Input: &protocol.Message{Role: "user", Content: "read"}})
	if err != nil {
		t.Fatal(err)
	}
	owner := RunOwner{SessionID: "deep", RunID: "r1", Epoch: start.RunEpoch}
	a := mainAdmission("deep", "deep-accepted")
	a.RunID = owner.RunID
	a.LastSeq = i64(newest(t, s, "deep"))
	admit(t, s, a)
	batch := calls("deep-call")
	batch[0].Arguments = json.RawMessage(`{"values":` + strings.Repeat("[", 1100) + "0" + strings.Repeat("]", 1100) + "}")
	if _, err := s.AppendAnsweredForRun(ctx, owner, a.RequestID, protocol.Message{Role: "assistant", ToolCalls: batch}, "display only", nil); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Reconcile(ctx, "deep"); err != nil || n != 1 {
		t.Fatalf("repair=%d error=%v", n, err)
	}
	rows := rowsOf(t, s, "deep")
	if got := rows[len(rows)-1]; got.ToolCallID != "deep-call" || got.Origin != protocol.OriginToolInterrupted || got.Content != InterruptedToolResult {
		t.Fatalf("unpaired call: %+v", got)
	}
}

func TestReconcileBatchedToolSuffixIsolatesDisplay(t *testing.T) {
	ctx, s := t.Context(), gapStore(t)
	gapSession(t, s, "s", "created", "")
	start, _, err := s.BeginRun(ctx, "s", RunStart{RunID: "run1", Input: &protocol.Message{Role: "user", Content: "goal"}})
	if err != nil {
		t.Fatal(err)
	}
	owner := RunOwner{SessionID: "s", RunID: "run1", Epoch: start.RunEpoch}
	ids := make([]string, reconcileBatchSize+3)
	for i := range ids {
		ids[i] = fmt.Sprintf("call-%d", i)
	}
	a := mainAdmission("s", "accepted")
	a.LastSeq = i64(newest(t, s, "s"))
	admit(t, s, a)
	const display = `{"tool_calls":[{"id":"display-only","name":"private"}]}`
	seq, err := s.AppendAnsweredForRun(ctx, owner, a.RequestID, protocol.Message{Role: "assistant", ToolCalls: calls(ids...)}, display, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids[1 : len(ids)-1] {
		gapRow(t, s, "s", "tool", protocol.Message{ToolCallID: id, Content: "saved"})
	}
	if n, err := s.Reconcile(ctx, "s"); err != nil || n != 2 {
		t.Fatalf("batched repair = %d, %v; want two missing results", n, err)
	}
	last, err := s.RecentMessages(ctx, "s", 2)
	if err != nil || len(last) != 2 {
		t.Fatalf("last results: %v, %v", last, err)
	}
	for i, id := range []string{ids[0], ids[len(ids)-1]} {
		var m protocol.Message
		if err := json.Unmarshal(last[i].JSON, &m); err != nil || m.ToolCallID != id || m.Name != "read_file" ||
			m.Origin != protocol.OriginToolInterrupted || strings.Contains(string(last[i].JSON), "display-only") {
			t.Fatalf("recovery row for %s: %s, %v", id, last[i].JSON, err)
		}
	}
	if got, err := s.DisplayThoughts(ctx, "s", 0, last[1].Seq); err != nil || len(got) != 1 || got[seq] != display {
		t.Fatalf("display data changed during recovery: %v, %v", got, err)
	}
	// The same multi-batch suffix is now closed, including the synthetic results.
	reconcileUnderWriter(t, s, "s")
}

func TestReconcileRejectsChangedTailOrRun(t *testing.T) {
	ctx, s := t.Context(), gapStore(t)
	peer := countingStore(t, s)
	for _, tc := range []struct{ id, change string }{
		{"tail", `INSERT INTO session_messages(session_id,seq,role,json) VALUES (?,1,'tool','{"tool_call_id":"call"}')`},
		{"epoch", `UPDATE sessions SET run_epoch = run_epoch + 1 WHERE id = ?`},
		{"identity", `UPDATE sessions SET current_run_id = 'successor' WHERE id = ?`},
		{"status", `UPDATE sessions SET status = 'completed' WHERE id = ?`},
	} {
		t.Run(tc.id, func(t *testing.T) {
			gapSession(t, s, tc.id, "running", "")
			gapRow(t, s, tc.id, "assistant", protocol.Message{ToolCalls: calls("call")})
			admit(t, s, mainAdmission(tc.id, tc.id))
			// Deterministically commit the other connection between scan and write.
			plan, err := readReconcilePlan(ctx, s.db, tc.id)
			if err != nil {
				t.Fatal(err)
			}
			recSQL(t, peer, tc.change, tc.id)
			before, err := s.Get(ctx, tc.id)
			if err != nil {
				t.Fatal(err)
			}
			rows := transcriptRows(t, s, tc.id)
			if n, err := s.commitReconcile(ctx, tc.id, plan); !errors.Is(err, ErrRunSuperseded) || n != 0 {
				t.Fatalf("stale repair = %d, %v; want refusal", n, err)
			}
			if after, err := s.Get(ctx, tc.id); err != nil || !reflect.DeepEqual(after, before) || transcriptRows(t, s, tc.id) != rows {
				t.Fatalf("stale repair changed session or transcript: %+v, %v", after, err)
			}
			if r, err := s.Request(ctx, tc.id); err != nil || r.State != RequestAdmitted {
				t.Fatalf("stale repair settled an admission: %+v, %v", r, err)
			}
		})
	}
}

func TestReconcileClosedTailSettlesAbandonedProvenance(t *testing.T) {
	ctx, s := t.Context(), gapStore(t)
	gapSession(t, s, "s", "interrupted", "")
	reach(t, s, "s", "answer", PurposeMain, RequestAnswered)
	if err := s.AdmitExecution(ctx, execAdmission("s", "abandoned", "answer")); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Reconcile(ctx, "s"); err != nil || n != 0 {
		t.Fatalf("execution-only repair = %d, %v", n, err)
	}
	if x, err := s.Execution(ctx, "abandoned"); err != nil || x.Outcome != OutcomeUnknown || x.LineageComplete {
		t.Fatalf("abandoned execution: %+v, %v", x, err)
	}
	lock, err := s.AcquireTitle("s")
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	admit(t, s, RequestAdmission{SessionID: "s", RequestID: "live", Purpose: PurposeTitle})
	admit(t, s, mainAdmission("s", "lost"))
	if n, err := s.Reconcile(ctx, "s"); err != nil || n != 0 {
		t.Fatalf("request-only repair = %d, %v", n, err)
	}
	states, err := s.RequestStates(ctx, []string{"lost", "live"})
	if err != nil || states["lost"] != RequestUnknown || states["live"] != RequestAdmitted {
		t.Fatalf("recovery failed to distinguish a live title: %v, %v", states, err)
	}
}

func TestReconcileKeepsTheCauseOfANonRunningSession(t *testing.T) {
	ctx := context.Background()
	store := gapStore(t)
	const cause = `{"kind":"max_steps","message":"kept","at":"2026-10-04T00:00:00Z"}`
	gapSession(t, store, "s", "interrupted", cause)
	gapRow(t, store, "s", "user", protocol.Message{Content: "goal"})
	gapRow(t, store, "s", "assistant", protocol.Message{ToolCalls: calls("c1")})

	if inserted, err := store.Reconcile(ctx, "s"); err != nil || inserted != 1 {
		t.Fatalf("Reconcile inserted=%d err=%v, want 1", inserted, err)
	}
	got, err := store.Get(ctx, "s")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "interrupted" || string(got.Error) != cause {
		t.Fatalf("status=%q error=%s; the existing cause must stay", got.Status, got.Error)
	}
}

func TestReconcileMarksARunningSessionStaleRunRecovered(t *testing.T) {
	ctx := context.Background()
	store := gapStore(t)
	gapSession(t, store, "s", "running", "")
	gapRow(t, store, "s", "user", protocol.Message{Content: "goal"})
	gapRow(t, store, "s", "assistant", protocol.Message{ToolCalls: calls("c1")})

	if inserted, err := store.Reconcile(ctx, "s"); err != nil || inserted != 1 {
		t.Fatalf("Reconcile inserted=%d err=%v, want 1", inserted, err)
	}
	got, err := store.Get(ctx, "s")
	if err != nil {
		t.Fatal(err)
	}
	var cause struct{ Kind, Message, At string }
	if err := json.Unmarshal(got.Error, &cause); err != nil {
		t.Fatalf("error_json %s: %v", got.Error, err)
	}
	if got.Status != "interrupted" || cause.Kind != KindStaleRunRecovered || cause.Message == "" || cause.At == "" {
		t.Fatalf("status=%q cause=%+v", got.Status, cause)
	}
}

func TestReconcileRunningSessionWithoutGapOnlyChangesStatus(t *testing.T) {
	ctx := context.Background()
	store := gapStore(t)
	gapSession(t, store, "s", "running", "")
	gapRow(t, store, "s", "user", protocol.Message{Content: "goal"})
	gapRow(t, store, "s", "assistant", protocol.Message{ToolCalls: calls("c1")})
	gapRow(t, store, "s", "tool", protocol.Message{ToolCallID: "c1", Name: "read_file", Content: "ok"})

	if inserted, err := store.Reconcile(ctx, "s"); err != nil || inserted != 0 {
		t.Fatalf("Reconcile inserted=%d err=%v, want 0", inserted, err)
	}
	if got, _ := store.Get(ctx, "s"); got.Status != "interrupted" {
		t.Fatalf("status=%q, want interrupted", got.Status)
	}
	if n := len(rowsOf(t, store, "s")); n != 3 {
		t.Fatalf("%d rows, want 3", n)
	}
}

func TestReconcileUnknownSession(t *testing.T) {
	if _, err := gapStore(t).Reconcile(context.Background(), "missing"); err != ErrNotFound {
		t.Fatalf("err=%v, want ErrNotFound", err)
	}
}

func TestCreateWithMessageIsAtomic(t *testing.T) {
	ctx := context.Background()
	store := gapStore(t)
	if err := store.CreateWithMessage(ctx, Session{ID: "s", Goal: "g"}, protocol.Message{Role: "user", Content: "first"}); err != nil {
		t.Fatal(err)
	}
	rows := rowsOf(t, store, "s")
	if len(rows) != 1 || rows[0].Content != "first" {
		t.Fatalf("rows=%+v", rows)
	}
	// A duplicate id fails and leaves no stray transcript row behind.
	if err := store.CreateWithMessage(ctx, Session{ID: "s", Goal: "g"}, protocol.Message{Role: "user", Content: "second"}); err == nil {
		t.Fatal("duplicate session id accepted")
	}
	if rows := rowsOf(t, store, "s"); len(rows) != 1 {
		t.Fatalf("rows=%+v", rows)
	}
}

func TestBeginRunWritesInputIdentityAndRunningTogether(t *testing.T) {
	store := gapStore(t)
	gapSession(t, store, "s", "completed", `{"kind":"cancelled","message":"m","at":"t"}`)
	if err := store.Update(context.Background(), "s", Patch{Final: ptr("old final")}); err != nil {
		t.Fatal(err)
	}
	gapRow(t, store, "s", "user", protocol.Message{Content: "goal"})

	committed, seqs, err := store.BeginRun(context.Background(), "s", RunStart{
		Input: &protocol.Message{Role: "user", Content: "next"}, Provider: ptr("p"), Model: ptr("m"), AgentID: ptr("explore"),
	})
	if err != nil || !reflect.DeepEqual(seqs, []int64{1}) {
		t.Fatalf("BeginRun = %v, %v; want seqs [1]", seqs, err)
	}
	got, err := store.Get(context.Background(), "s")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "running" || got.Final != nil || len(got.Error) != 0 || got.Provider != "p" || got.Model != "m" || got.AgentID != "explore" {
		t.Fatalf("session after BeginRun: %+v", got)
	}
	if !reflect.DeepEqual(committed, got) {
		t.Fatalf("the row BeginRun returned differs from the committed row:\n%+v\n%+v", committed, got)
	}
	// A Start without an agent leaves the pin; an id outside the column's CHECK rolls back the whole
	// Start, the input row included.
	if _, _, err := store.BeginRun(context.Background(), "s", RunStart{AgentID: ptr("Not An Id"), Input: &protocol.Message{Role: "user", Content: "x"}}); err == nil {
		t.Fatal("BeginRun accepted an invalid agent id")
	}
	if again, _ := store.Get(context.Background(), "s"); again.AgentID != "explore" || len(rowsOf(t, store, "s")) != 2 {
		t.Fatalf("a failed BeginRun changed the session: %+v", again)
	}
	rows := rowsOf(t, store, "s")
	if len(rows) != 2 || rows[1].Content != "next" || rows[1].Origin != "" {
		t.Fatalf("rows = %+v", rows)
	}

	if _, _, err := store.BeginRun(context.Background(), "missing", RunStart{Input: &protocol.Message{Role: "user", Content: "x"}}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("BeginRun on a missing session = %v, want ErrNotFound", err)
	}

	// Results come before Input; after an assistant row they make the resume row unnecessary.
	gapRow(t, store, "s", "assistant", protocol.Message{Content: "answer"})
	result := protocol.Message{Role: "user", Origin: protocol.OriginTaskResult, Content: "r"}
	if _, seqs, err := store.BeginRun(context.Background(), "s", RunStart{Results: []protocol.Message{result, result}}); err != nil || !reflect.DeepEqual(seqs, []int64{3, 4}) {
		t.Fatalf("BeginRun with results = %v, %v; want [3 4]", seqs, err)
	}
	if _, seqs, err := store.BeginRun(context.Background(), "s", RunStart{Results: []protocol.Message{result}, Input: &protocol.Message{Role: "user", Content: "q"}}); err != nil || !reflect.DeepEqual(seqs, []int64{5, 6}) {
		t.Fatalf("BeginRun with results and input = %v, %v; want [5 6]", seqs, err)
	}
	rows = rowsOf(t, store, "s")
	if len(rows) != 7 || rows[3].Origin != protocol.OriginTaskResult || rows[4].Origin != protocol.OriginTaskResult || rows[5].Origin != protocol.OriginTaskResult || rows[6].Content != "q" {
		t.Fatalf("rows = %+v", rows)
	}
}

func ptr(s string) *string { return &s }
