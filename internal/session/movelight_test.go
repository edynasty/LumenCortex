//go:build cgo

package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/knowledge"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/mattn/go-sqlite3"
)

func lightCommit(t *testing.T, s *Store, owner RunOwner, request string, outcome ExecutionOutcome, paths ...string) int64 {
	t.Helper()
	ctx, id := t.Context(), owner.SessionID
	a := mainAdmission(id, request)
	a.LastSeq, a.RunID = i64(newest(t, s, id)), owner.RunID
	a.Step = int(*a.LastSeq + 1)
	admit(t, s, a)
	call := protocol.ToolCall{ID: "apply", Name: "apply_patch", Arguments: json.RawMessage(`{"text":"PRIVATE-ARGS"}`)}
	if _, err := s.AppendAnsweredForRun(ctx, owner, request, protocol.Message{Role: "assistant", Content: "PRIVATE-ANSWER", ToolCalls: []protocol.ToolCall{call}}, "PRIVATE-DISPLAY", nil); err != nil {
		t.Fatal(err)
	}
	x := execAdmission(id, "x-"+request, request)
	x.RunID, x.ToolName, x.ToolCallID = owner.RunID, call.Name, call.ID
	if err := s.AdmitExecution(ctx, x); err != nil {
		t.Fatal(err)
	}
	c := toolCommit(id, x.ExecutionID, outcome, CoverageComplete)
	c.RunID, c.Message.Name, c.Message.ToolCallID, c.Message.Content = owner.RunID, call.Name, call.ID, "PRIVATE-RESULT"
	for _, p := range paths {
		c.Edges = append(c.Edges, DerivedEdge{Kind: "file", TargetRef: p + "@" + strings.Repeat("a", 40),
			SourceKind: SourceRequest, SourceRef: request, OriginClass: OriginAgentGen, LineageComplete: true})
	}
	seq, _, err := s.CommitToolResult(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.AppendStep(ctx, id, int64(a.Step), map[string]any{
		"projection": map[string]string{"requestId": request},
		"toolCalls":  []any{map[string]any{"id": call.ID, "name": call.Name, "ok": outcome == OutcomeComplete}},
	}); err != nil {
		t.Fatal(err)
	}
	return seq
}

// Fail the SQL operation, not merely the output assertion, if a projection
// attempts to read message bodies, display thoughts or fold prose, or to write.
func lightReadOnly(t *testing.T, s *Store) func() {
	t.Helper()
	set := func(fn func(int, string, string, string) int) {
		t.Helper()
		conn, err := s.db.Conn(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if err := conn.Raw(func(c any) error { c.(*sqlite3.SQLiteConn).RegisterAuthorizer(fn); return nil }); err != nil {
			t.Fatal(err)
		}
	}
	set(func(op int, table, column, _ string) int {
		switch op {
		case sqlite3.SQLITE_INSERT, sqlite3.SQLITE_UPDATE, sqlite3.SQLITE_DELETE:
			return sqlite3.SQLITE_DENY
		case sqlite3.SQLITE_READ:
			switch table + "." + column {
			case "session_messages.json", "session_messages.reasoning_text", "sessions.final", "sessions.goal",
				"session_context_marks.anchor", "session_context_marks.goal", "session_context_marks.finding":
				return sqlite3.SQLITE_DENY
			}
		}
		return sqlite3.SQLITE_OK
	})
	return func() { set(nil) }
}

func lightRead(t *testing.T, s *Store, first int64, shaken, withheld []int64, reader knowledge.Reader, folds ...int64) ([]LightFact, int64) {
	t.Helper()
	defer lightReadOnly(t, s)()
	w := LightWindow{FirstSeq: first, Shaken: shaken, Withheld: withheld, FoldRevisions: folds}
	facts, cursor, err := s.LightFacts(t.Context(), "s", w, reader)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range facts {
		if strings.Contains(fmt.Sprint(f), "PRIVATE") || !refRE.MatchString(f.Ref) {
			t.Fatalf("unsafe light fact: %+v", f)
		}
	}
	return facts, cursor
}

func lightRequest(t *testing.T, s *Store, facts []LightFact, cursor int64) RequestAdmission {
	t.Helper()
	a := mainAdmission("s", "light-request")
	a.Refs, a.ValidityFence, a.LastSeq = nil, &cursor, i64(newest(t, s, "s"))
	for _, f := range facts {
		a.Refs = append(a.Refs, f.Ref)
	}
	a.Refs = append(a.Refs, "v:light:1:abc")
	return a
}

func rejectLight(t *testing.T, s *Store, a RequestAdmission) {
	t.Helper()
	if _, err := s.AdmitRequest(t.Context(), a); !errors.Is(err, ErrValidityChanged) {
		t.Fatalf("admitted obsolete evidence: %+v, %v", a.Refs, err)
	}
	if _, err := s.Request(t.Context(), a.RequestID); !errors.Is(err, ErrRequestNotFound) {
		t.Fatalf("failed observation left an envelope: %v", err)
	}
}

func TestLightExecutionIsolationAndAdmission(t *testing.T) {
	s := provStore(t)
	owner := contextRun(t, s, "s")
	other := contextRun(t, s, "other")
	lightCommit(t, s, other, "foreign", OutcomeComplete, "PRIVATE-FOREIGN.go")
	seq := lightCommit(t, s, owner, "edit", OutcomeComplete, "pkg/foo.go", "pkg/bar.go")
	if err := s.AppendStep(t.Context(), "s", seq-1, json.RawMessage(`{"projection":{"requestId":"edit"},"toolCalls":[{"ok":true}],"workUnit":{"id":"api","goal":"PRIVATE"}}`)); err != nil {
		t.Fatal(err)
	}
	lightCommit(t, s, owner, "failed", OutcomeFailed, "PRIVATE-FAILED.go")
	last := lightCommit(t, s, owner, "unknown", OutcomeUnknown, "PRIVATE-UNKNOWN.go")
	reader := knowledge.Reader{}
	for _, tc := range []struct {
		first int64
		hide  []int64
	}{{seq, nil}, {last + 1, []int64{seq}}, {last + 1, []int64{seq - 1}}} {
		if f, _ := lightRead(t, s, tc.first, nil, tc.hide, reader); len(f) != 0 {
			t.Fatalf("revealed visible/withheld/failed/foreign fact: %+v", f)
		}
	}
	facts, cursor := lightRead(t, s, last+1, nil, nil, reader)
	if len(facts) != 1 || facts[0].From != seq-1 || facts[0].Through != seq || facts[0].Tool != "apply_patch" ||
		!slices.Contains(facts[0].Links, "unit:api") || len(facts[0].Files) != 2 || facts[0].Files[1] != (LightFile{"pkg/bar.go", strings.Repeat("a", 40)}) {
		t.Fatalf("execution: %+v", facts)
	}
	if shaken, _ := lightRead(t, s, 0, []int64{seq}, nil, reader); !reflect.DeepEqual(shaken, facts) {
		t.Fatalf("exact shaken receipt: %+v", shaken)
	}
	a := lightRequest(t, s, nil, cursor)
	rejectLight(t, s, a) // a live splice cannot masquerade as a source-free retirement
	a = lightRequest(t, s, facts, cursor)
	rejectLight(t, s, a) // the same group visible in full is not eligible
	a.Shaken = []int64{seq}
	a.Withheld = []int64{seq - 1}
	rejectLight(t, s, a)
	a.Withheld = nil
	a.ValidityFence = nil
	rejectLight(t, s, a)
	a.ValidityFence = &cursor
	addFence(t, s, "source", "request:foreign")
	rejectLight(t, s, a) // globally obsolete cursor
	fresh, next := lightRead(t, s, last+1, nil, nil, reader)
	if !reflect.DeepEqual(fresh, facts) || next <= cursor {
		t.Fatalf("unrelated fence hid facts or did not move cursor: %+v, %d", fresh, next)
	}
	a.ValidityFence = &next
	admit(t, s, a)
	addFence(t, s, "source", "file:pkg/foo.go@"+strings.Repeat("a", 40))
	fresh, next = lightRead(t, s, last+1, nil, nil, reader)
	if len(fresh) != 0 {
		t.Fatalf("file fence leaked execution: %+v", fresh)
	}
	a.RequestID = "fenced"
	rejectLight(t, s, a) // even with a current cursor
}

func TestLightFoldRestartWithdrawalAndReset(t *testing.T) {
	testLightFoldWithdrawal(t, "reset", "dependency", "failed", "request", "execution", "failed sibling")
}

func TestH04LightFoldResidueFences(t *testing.T) {
	testLightFoldWithdrawal(t, "blob", "headBlob", "deleted headBlob", "absent headBlob")
}

func testLightFoldWithdrawal(t *testing.T, modes ...string) {
	t.Helper()
	for _, mode := range modes {
		t.Run(mode, func(t *testing.T) {
			ctx, s := t.Context(), provStore(t)
			owner := contextRun(t, s, "s")
			if mode == "dependency" {
				gapSession(t, s, "other", "created", "")
				sourceThread(t, s, "other")
				readSource(t, s, "s", "read", "c", "other")
			}
			open := prepareMark(t, s, owner, "open", "PRIVATE-GOAL")
			markCommit(t, s, open)
			if err := s.AppendStep(ctx, "s", 1, map[string]any{"projection": map[string]string{"requestId": "s-" + open.Message.ToolCallID}, "toolCalls": []any{map[string]bool{"ok": true}}}); err != nil {
				t.Fatal(err)
			}
			seq := lightCommit(t, s, owner, "edit", OutcomeComplete, "pkg/foo.go")
			if mode == "failed" {
				lightCommit(t, s, owner, "failed", OutcomeFailed, "PRIVATE-FAILED.go")
			}
			close := prepareMark(t, s, owner, "close", "refuted")
			m := certificate(close, "PRIVATE-ANCHOR")
			// Neither version is the execution edge (a...). A deletion can
			// have an empty postimage or the repository's absent sentinel.
			blob, head := strings.Repeat("b", 40), strings.Repeat("c", 40)
			switch mode {
			case "deleted headBlob":
				blob = ""
			case "absent headBlob":
				blob = "-"
			}
			m.WitnessJSON = json.RawMessage(fmt.Sprintf(`{"from":%d,"through":%d,"outcome":"refuted","goal":"PRIVATE-GOAL",
				"witnesses":[{"answeredSeq":%d,"executionId":"x-edit"}],
				"residueAtClose":{"files":[{"path":"pkg/foo.go","blob":%q,"headBlob":%q}]}}`, m.From, m.Through, seq-1, blob, head))
			close.Context.Marks = append(close.Context.Marks, m)
			rev := markCommit(t, s, close).Folds[0].Revision
			reader := knowledge.Reader{}
			if raw, _ := lightRead(t, s, 0, nil, nil, reader); len(raw) != 0 {
				t.Fatal("a stored fold not selected for this projection was recalled")
			}
			facts, cursor := lightRead(t, s, 0, nil, nil, reader, rev)
			if mode == "failed" {
				if len(facts) != 0 {
					t.Fatalf("failed fold recalled: %+v", facts)
				}
				return
			}
			if len(facts) != 2 || facts[1].Kind != "fold" || facts[1].From != m.From || facts[1].Through != m.Through ||
				len(facts[1].Files) != 1 || facts[1].Files[0] != (LightFile{"pkg/foo.go", blob}) || !slices.Contains(facts[1].Links, "execution:x-edit") {
				t.Fatalf("missing frozen evidence: %+v", facts)
			}
			if hidden, _ := lightRead(t, s, seq+1, nil, []int64{m.From}, reader); len(hidden) != 0 {
				t.Fatalf("withheld sibling escaped fold: %+v", hidden)
			}
			a := lightRequest(t, s, facts, cursor)
			rejectLight(t, s, a)
			a.FoldRevisions = []int64{rev}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			s, err := Open(filepath.Dir(s.Path()))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if got, _ := lightRead(t, s, 0, nil, nil, reader, rev); !reflect.DeepEqual(got, facts) {
				t.Fatalf("restart changed evidence: %+v", got)
			}
			admit(t, s, a)
			switch mode {
			case "dependency":
				addFence(t, s, "source", "session:other")
			case "request":
				addFence(t, s, "source", "request:edit")
			case "execution":
				addFence(t, s, "source", "execution:x-edit")
			case "blob":
				addFence(t, s, "source", "file:pkg/foo.go@"+blob)
			case "headBlob", "deleted headBlob", "absent headBlob":
				addFence(t, s, "source", "file:pkg/foo.go@"+head)
			case "failed sibling":
				if err := s.AppendStep(ctx, "s", seq-1, json.RawMessage(`{"projection":{"requestId":"edit"},"toolCalls":[{"ok":true},{"ok":false}]}`)); err != nil {
					t.Fatal(err)
				}
			case "reset":
				row, err := s.LatestTaskState(ctx, "s")
				if err != nil {
					t.Fatal(err)
				}
				if _, err := s.PutTaskState(ctx, "s", TaskStateWrite{Base: row.Version, Reason: taskstate.ReasonContextReset,
					JSON: json.RawMessage(fmt.Sprintf(`{"windowStartSeq":%d}`, *a.LastSeq+1))}); err != nil {
					t.Fatal(err)
				}
			}
			a.RequestID = "withdrawn"
			a.FoldRevisions, a.FirstSeq = nil, i64(m.Through+1)
			got, next := lightRead(t, s, *a.LastSeq+1, nil, nil, reader)
			if len(got) != 0 {
				t.Fatalf("withdrawn history returned via cut: %+v", got)
			}
			a.ValidityFence = &next
			for _, f := range facts {
				a.Refs = []string{f.Ref}
				rejectLight(t, s, a)
			}
		})
	}
}

func TestH12LightLegacyResetFloor(t *testing.T) {
	for _, mode := range []string{"pruned", "pinned before gap", "retained reset", "compact only", "marked reset"} {
		t.Run(mode, func(t *testing.T) {
			ctx, s := t.Context(), provStore(t)
			owner := contextRun(t, s, "s")
			before := lightCommit(t, s, owner, "before", OutcomeComplete, "before.go")
			old, cursor := lightRead(t, s, before+1, nil, nil, knowledge.Reader{})
			if len(old) != 1 || old[0].Through != before {
				t.Fatalf("missing original evidence: %+v", old)
			}

			var version int64
			put := func(reason string, floor int64) {
				t.Helper()
				var err error
				version, err = s.PutTaskState(ctx, "s", TaskStateWrite{Base: version, Reason: reason,
					JSON: json.RawMessage(fmt.Sprintf(`{"windowStartSeq":%d}`, floor))})
				if err != nil {
					t.Fatal(err)
				}
			}
			pin := func() {
				t.Helper()
				if _, err := s.db.ExecContext(ctx, `UPDATE sessions SET context_base_version=? WHERE id='s'`, version); err != nil {
					t.Fatal(err)
				}
			}
			put("user", 0)
			if mode == "pinned before gap" {
				pin() // v1 survives while the reset at v2 is pruned.
			}
			switch mode {
			case "compact only":
				put(taskstate.ReasonContextCompact, before+1)
			case "marked reset":
				put(taskstate.ReasonContextReset, before+1)
			default:
				// Format <=34 recorded the transition only in task_states.
				version++
				if _, err := s.db.ExecContext(ctx, `INSERT INTO task_states(session_id,version,created_at,reason,json)
					VALUES ('s',?,'t','context_reset',json_object('windowStartSeq',?))`, version, before+1); err != nil {
					t.Fatal(err)
				}
			}
			after := lightCommit(t, s, owner, "after", OutcomeComplete, "after.go")
			if mode != "retained reset" && mode != "compact only" {
				for range taskStateHistory + 1 {
					put("user", before+1)
				}
			}
			if mode != "pinned before gap" {
				if mode != "marked reset" {
					put(taskstate.ReasonContextCompact, after+1) // not another reset
				}
				pin()
			}
			facts, next := lightRead(t, s, after+1, nil, nil, knowledge.Reader{})
			if mode == "compact only" {
				if len(facts) != 2 || !slices.ContainsFunc(facts, func(f LightFact) bool { return f.Ref == old[0].Ref }) {
					t.Fatalf("complete compact history was treated as a reset: %+v", facts)
				}
				return
			}
			if len(facts) != 1 || facts[0].Through != after || next != cursor {
				t.Fatalf("want only post-reset evidence, got %+v at cursor %d", facts, next)
			}
			a := lightRequest(t, s, old, next)
			a.FirstSeq = i64(before + 1)
			rejectLight(t, s, a)
		})
	}
}

func TestLightRequiresCompleteSuccessfulDispatch(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	owner := contextRun(t, s, "s")
	seq := lightCommit(t, s, owner, "edit", OutcomeComplete, "actual.go")
	step := func(calls string) {
		t.Helper()
		if err := s.AppendStep(ctx, "s", seq-1, json.RawMessage(`{"projection":{"requestId":"edit"},"toolCalls":[`+calls+`]}`)); err != nil {
			t.Fatal(err)
		}
	}
	focus := func(through int64) []LightTarget {
		t.Helper()
		defer lightReadOnly(t, s)()
		got, err := s.LightFocus(ctx, "s", seq-1, through)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	const ok = `{"ok":true,"name":"apply_patch","args":{"patches":[{"path":"actual.go"}]}}`
	step(ok)
	if got := focus(seq); !slices.Equal(got, []LightTarget{{Tool: "apply_patch", Path: "actual.go"}}) {
		t.Fatalf("lost dispatched target: %+v", got)
	}
	// A truncated sibling has a physical receipt but older steps omit its outcome.
	end, _, err := s.CommitToolResult(ctx, ToolCommit{SessionID: "s", RunID: owner.RunID, Message: protocol.Message{Role: "tool", Origin: protocol.OriginToolNotStarted, Name: "write_file", ToolCallID: "refused", Content: `{"code":"invalid","error":"refused"}`}})
	if err != nil {
		t.Fatal(err)
	}
	for _, calls := range []string{ok, ok + `,{"name":"write_file","args":{"path":"proposed.go"},"ok":false}`} {
		step(calls)
		if got := focus(end); len(got) != 0 {
			t.Fatalf("failed or missing dispatch seeded focus: %+v", got)
		}
		if got, _ := lightRead(t, s, end+1, nil, nil, knowledge.Reader{}); len(got) != 0 {
			t.Fatalf("incomplete exchange certified a fact: %+v", got)
		}
	}
}

func TestLightGraphEvictedSourceAndLifecycle(t *testing.T) {
	ctx := t.Context()
	s, _ := maintenanceStore(t)
	owner := contextRun(t, s, "s")
	seq := lightCommit(t, s, owner, "edit", OutcomeComplete, "pkg/foo.go")
	finish(t, s, "s", "completed")
	src, err := s.CognitiveSource(ctx, "s")
	if err != nil {
		t.Fatal(err)
	}
	n := knowledge.Node{ID: "sym", Version: 1, SessionID: "s", Kind: "entity", Status: "active", Title: "PRIVATE-TITLE", Body: "PRIVATE-BODY",
		Scope: knowledge.Scope{Kind: knowledge.ScopeProject, ProjectID: "project", OwnerID: "owner"}, Times: knowledge.Times{RecordedAt: time.Unix(1, 0)},
		Sources: []knowledge.SourceRef{src}, Assertion: &knowledge.Assertion{Kind: knowledge.AssertSymbolSignature, Target: "pkg/foo.go", Key: "Lookup", Value: "PRIVATE-VALUE"}}
	if err := s.PutCognitiveNode(ctx, n, 0, "project"); err != nil {
		t.Fatal(err)
	}
	reader := knowledge.Reader{SessionID: "s", ProjectID: "project", OwnerID: "owner"}
	for _, rd := range []knowledge.Reader{{}, {SessionID: "other", ProjectID: "project", OwnerID: "owner"}, {SessionID: "s", ProjectID: "project", OwnerID: "wrong"}} {
		if got, _ := lightRead(t, s, seq+1, nil, nil, rd); len(got) != 1 || got[0].Kind != "execution" {
			t.Fatalf("graph scope bypass: %+v", got)
		}
	}
	if got, _ := lightRead(t, s, seq+1, nil, []int64{seq}, reader); len(got) != 0 {
		t.Fatalf("graph exposed withheld support: %+v", got)
	}
	facts, fence := lightRead(t, s, seq+1, nil, nil, reader)
	if len(facts) != 2 || facts[1].Kind != "node" || !slices.Contains(facts[1].Links, "symbol:Lookup") || facts[1].Through != seq {
		t.Fatalf("graph pointer: %+v", facts)
	}
	a := lightRequest(t, s, facts[1:], fence)
	rejectLight(t, s, a)
	a.Shaken = []int64{seq}
	admit(t, s, a)
	n.Status, n.Version = "invalid", 2
	if err := s.PutCognitiveNode(ctx, n, 1, "project"); err != nil {
		t.Fatal(err)
	}
	a.RequestID = "obsolete"
	rejectLight(t, s, a)
}

func TestLightCheckUsesReceiptSequence(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	owner := contextRun(t, s, "s")
	userRow(t, s, "s", protocol.Message{Content: "next"})
	a := mainAdmission("s", "unit")
	admit(t, s, a)
	m := protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "u", Name: "work_unit_update", Arguments: json.RawMessage(`{}`)}}}
	if _, err := s.AppendAnsweredForRun(ctx, owner, a.RequestID, m, "PRIVATE", nil); err != nil {
		t.Fatal(err)
	}
	u := taskstate.WorkUnit{ID: "api", Goal: "PRIVATE", Status: taskstate.WorkCompleted}
	for _, status := range []string{"passed", "failed", "open"} {
		r := cognitionEval(status)
		r.CheckID, r.WorkUnitID = status, u.ID
		if status == "open" {
			r.Status, r.EpisodeStatus = "passed", EpisodeOpen
		}
		seq := appendCognitionEval(t, s, "s", r)
		u.CheckResults = append(u.CheckResults, taskstate.UnitCheck{Check: r.CheckID, Status: "passed", Seq: seq})
	}
	st, err := s.LatestTaskState(ctx, "s")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := (taskstate.State{WorkUnits: &taskstate.WorkUnitState{Items: map[string]taskstate.WorkUnit{u.ID: u}}}).Encode()
	seq, version, err := s.CommitToolResult(ctx, ToolCommit{SessionID: "s", RunID: owner.RunID, Message: protocol.Message{Role: "tool", ToolCallID: "u", Name: "work_unit_update", Content: "PRIVATE"},
		TaskState: &TaskStateWrite{Reason: "tool:work_unit_update", Base: st.Version, JSON: raw}, Edges: []DerivedEdge{{Kind: "message", TargetRef: taskstate.EntryRef(taskstate.EntryUnit, u.ID, u),
			SourceKind: SourceRequest, SourceRef: a.RequestID, OriginClass: OriginAgentGen, LineageComplete: true}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendStep(ctx, "s", 1, map[string]any{"projection": map[string]any{"requestId": a.RequestID}, "taskStateVersion": version, "toolCalls": []any{map[string]bool{"ok": true}}}); err != nil {
		t.Fatal(err)
	}
	reader := knowledge.Reader{}
	if got, _ := lightRead(t, s, seq, nil, nil, reader); len(got) != 0 {
		t.Fatalf("eval counter mistaken for evicted transcript: %+v", got)
	}
	facts, fence := lightRead(t, s, seq+1, nil, nil, reader)
	if len(facts) != 1 || facts[0].Kind != "check" || facts[0].Target != "passed" || !slices.Contains(facts[0].Links, "unit:api") || facts[0].Through != seq {
		t.Fatalf("check receipt: %+v", facts)
	}
	// A summary-only update re-emits the unit edge and copies the old pass.
	// It must not become a second, newer evaluation receipt.
	later := mainAdmission("s", "summary")
	later.Step, later.LastSeq = 2, i64(seq)
	admit(t, s, later)
	if _, err := s.AppendAnsweredForRun(ctx, owner, later.RequestID, m, "", nil); err != nil {
		t.Fatal(err)
	}
	u.Summary = "changed summary only"
	raw, _ = (taskstate.State{WorkUnits: &taskstate.WorkUnitState{Items: map[string]taskstate.WorkUnit{u.ID: u}}}).Encode()
	end, next, err := s.CommitToolResult(ctx, ToolCommit{SessionID: "s", RunID: owner.RunID, Message: protocol.Message{Role: "tool", ToolCallID: "u", Name: "work_unit_update", Content: "updated"},
		TaskState: &TaskStateWrite{Reason: "tool:work_unit_update", Base: version, JSON: raw}, Edges: []DerivedEdge{{Kind: "message", TargetRef: taskstate.EntryRef(taskstate.EntryUnit, u.ID, u),
			SourceKind: SourceRequest, SourceRef: later.RequestID, OriginClass: OriginAgentGen, LineageComplete: true}}})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.AppendStep(ctx, "s", 2, map[string]any{"projection": map[string]string{"requestId": later.RequestID}, "taskStateVersion": next, "toolCalls": []any{map[string]bool{"ok": true}}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := lightRead(t, s, end+1, nil, nil, reader); !reflect.DeepEqual(got, facts) {
		t.Fatalf("copied decision attributed to summary: %+v", got)
	}
	a = lightRequest(t, s, facts, fence)
	a.FirstSeq = i64(seq + 1)
	admit(t, s, a)
	a.RequestID = "obsolete-check"
	addFence(t, s, "source", "check:passed@eval:1")
	got, fence := lightRead(t, s, end+1, nil, nil, reader)
	if len(got) != 0 {
		t.Fatalf("fenced check: %+v", got)
	}
	a.ValidityFence = &fence
	rejectLight(t, s, a)
}
