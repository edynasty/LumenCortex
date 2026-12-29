package session

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/protocol"
)

func contextRun(t *testing.T, s *Store, id string) RunOwner {
	t.Helper()
	gapSession(t, s, id, "created", "")
	r, _, err := s.BeginRun(t.Context(), id, RunStart{RunID: "run1", Input: &protocol.Message{Role: "user", Content: "work"}})
	if err != nil {
		t.Fatal(err)
	}
	return RunOwner{SessionID: id, RunID: r.CurrentRunID, Epoch: r.RunEpoch}
}

func markState(t *testing.T, s *Store, id string) ContextState {
	t.Helper()
	state, err := s.ContextMarks(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func prepareMark(t *testing.T, s *Store, owner RunOwner, kind, text string) ToolCommit {
	t.Helper()
	ctx, id := t.Context(), owner.SessionID
	state := markState(t, s, id)
	seq := newest(t, s, id) + 1
	call := fmt.Sprintf("call%d", seq)
	a := mainAdmission(id, id+"-"+call)
	a.RunID = owner.RunID
	a.LastSeq = i64(seq - 1)
	admit(t, s, a)
	m := protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: call, Name: "probe", Arguments: json.RawMessage(`{}`)}}}
	if _, err := s.AppendAnsweredForRun(ctx, owner, a.RequestID, m, "PRIVATE-DISPLAY-THOUGHT", nil); err != nil {
		t.Fatal(err)
	}
	x := execAdmission(id, "exec-"+a.RequestID, a.RequestID)
	x.RunID = owner.RunID
	x.ToolName, x.ToolCallID = "probe", call
	if err := s.AdmitExecution(ctx, x); err != nil {
		t.Fatal(err)
	}
	mark := ContextMark{Kind: "open", Goal: text, OpenSeq: seq, From: seq, Through: seq}
	if kind == "close" {
		start := state.Open[len(state.Open)-1].OpenSeq
		mark = ContextMark{Kind: "close", Outcome: text, OpenSeq: start, From: start, Through: seq - 1}
	}
	c := toolCommit(id, x.ExecutionID, OutcomeComplete, CoverageComplete)
	c.RunID = owner.RunID
	c.Owner, c.Message.Name, c.Message.ToolCallID = owner, "probe", call
	c.Context = &ContextChange{Expected: state.Revision, Cause: x.ExecutionID, Marks: []ContextMark{mark}}
	return c
}

func markCommit(t *testing.T, s *Store, c ToolCommit) ContextState {
	t.Helper()
	if _, _, err := s.CommitToolResult(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	return markState(t, s, c.SessionID)
}

func certificate(c ToolCommit, body string) ContextMark {
	m := c.Context.Marks[0]
	m.Kind, m.Finding, m.Anchor = "fold", "", body
	if m.Outcome == "confirmed" {
		m.Kind = "candidate"
	}
	m.WitnessJSON = json.RawMessage(fmt.Sprintf(`{"residueAtClose":%q}`, body))
	return m
}

func TestContextMarksAtomicProbeAndReset(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	owner := contextRun(t, s, "reader")
	open := prepareMark(t, s, owner, "open", "goal")
	misbound := open
	misbound.Message.Name, misbound.Context = "read_file", nil
	if _, _, err := s.CommitToolResult(ctx, misbound); !errors.Is(err, ErrInvalid) {
		t.Fatalf("settled probe as a different tool: %v", err)
	}
	stale := open
	stale.Owner.Epoch++
	if _, _, err := s.CommitToolResult(ctx, stale); !errors.Is(err, ErrRunSuperseded) {
		t.Fatalf("stale open: %v", err)
	}
	open.Context.Expected++
	if _, _, err := s.CommitToolResult(ctx, open); !errors.Is(err, ErrContextConflict) {
		t.Fatalf("stale revision: %v", err)
	}
	open.Context.Expected--
	if state := markCommit(t, s, open); len(state.Open) != 1 || state.Open[0].Goal != "goal" || state.Revision != 1 {
		t.Fatalf("opening: %+v", state)
	}
	close := prepareMark(t, s, owner, "close", "refuted")
	close.Context.Marks = append(close.Context.Marks, certificate(close, "frozen-anchor"))
	if _, err := s.db.Exec(`CREATE TRIGGER fail_fold BEFORE INSERT ON session_context_marks WHEN NEW.kind='fold'
		BEGIN SELECT RAISE(ABORT,'interrupted'); END`); err != nil {
		t.Fatal(err)
	}
	before := newest(t, s, "reader")
	if _, _, err := s.CommitToolResult(ctx, close); err == nil {
		t.Fatal("ignored failure after close insertion")
	}
	x, err := s.Execution(ctx, close.Execution.ExecutionID)
	if err != nil || x.Outcome != OutcomeAdmitted || newest(t, s, "reader") != before || markState(t, s, "reader").Revision != 1 {
		t.Fatalf("torn probe: execution=%+v, err=%v", x, err)
	}
	if _, err := s.db.Exec(`DROP TRIGGER fail_fold`); err != nil {
		t.Fatal(err)
	}
	state := markCommit(t, s, close)
	if len(state.Open) != 0 || len(state.Folds) != 1 || state.Folds[0].AnchorDigest != config.Digest([]byte("frozen-anchor")) ||
		state.Folds[0].Through != before-1 || state.Revision != 3 || newest(t, s, "reader") != before+1 {
		t.Fatalf("commit: %+v", state)
	}
	if x, err = s.Execution(ctx, close.Execution.ExecutionID); err != nil || x.Outcome != OutcomeComplete {
		t.Fatalf("execution: %+v %v", x, err)
	}
	if count(t, s, `SELECT count(*) FROM session_context_marks WHERE instr(goal||finding||anchor||witness_json,'PRIVATE-DISPLAY-THOUGHT')>0`) != 0 {
		t.Fatal("display-only thought entered the fold ledger")
	}
	if _, _, err := s.CommitToolResult(ctx, close); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("repeated execution: %v", err)
	}
	adm := mainAdmission("reader", "visible")
	adm.FoldRevisions = []int64{state.Folds[0].Revision}
	admit(t, s, adm)
	adm.RequestID, adm.FirstSeq = "partial", i64(state.Folds[0].From+1)
	if env, err := s.AdmitRequest(ctx, adm); !errors.Is(err, ErrFenced) || env.State != RequestFailed {
		t.Fatalf("partial admission: %+v, %v", env, err)
	}
	markCommit(t, s, prepareMark(t, s, owner, "open", "clear me"))
	row, err := s.LatestTaskState(ctx, "reader")
	if err != nil {
		t.Fatal(err)
	}
	reset := TaskStateWrite{Base: row.Version, Reason: taskstate.ReasonContextReset, JSON: json.RawMessage(`{"windowStartSeq":6}`)}
	if _, err = s.db.Exec(`CREATE TRIGGER fail_reset BEFORE INSERT ON session_context_marks WHEN NEW.kind='reset'
		BEGIN SELECT RAISE(ABORT,'interrupted'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.PutTaskState(ctx, "reader", reset); err == nil {
		t.Fatal("reset floor escaped failed mark append")
	}
	if _, err = s.db.Exec(`DROP TRIGGER fail_reset`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.PutTaskState(ctx, "reader", reset); err != nil {
		t.Fatal(err)
	}
	if got := markState(t, s, "reader"); got.Revision != 5 || len(got.Open)+len(got.Folds)+len(got.Pending) != 0 {
		t.Fatalf("reset failed to invalidate active history: %+v", got)
	}
	adm.RequestID, adm.FirstSeq = "reset", i64(0)
	if _, err = s.AdmitRequest(ctx, adm); !errors.Is(err, ErrFenced) {
		t.Fatalf("stale fold survived reset at admission: %v", err)
	}
}

func TestContextMarksNestedAbandonment(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	owner := contextRun(t, s, "reader")
	markCommit(t, s, prepareMark(t, s, owner, "open", "outer"))
	state := markCommit(t, s, prepareMark(t, s, owner, "open", "inner"))
	if _, err := answer(t, s, "reader", "final", 0, assistant("done")); err != nil {
		t.Fatal(err)
	}
	change := ContextChange{Expected: state.Revision, Cause: "complete"}
	for _, m := range state.Open {
		change.Marks = append(change.Marks, ContextMark{Kind: "close", OpenSeq: m.From, From: m.From, Through: 4, Outcome: "abandoned"})
	}
	finish := func(run RunOwner, c ContextChange) error {
		return s.Update(ctx, "reader", Patch{Owner: &run, Status: ptr("completed"), Final: ptr("done"), Abandon: &c})
	}
	if err := finish(owner, change); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("non-LIFO close: %v", err)
	}
	slices.Reverse(change.Marks)
	if err := s.AppendContextMarks(ctx, owner, change); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("standalone abandonment: %v", err)
	}
	stale := owner
	stale.Epoch++
	if err := finish(stale, change); !errors.Is(err, ErrRunSuperseded) {
		t.Fatalf("stale owner closed a probe: %v", err)
	}
	partial := change
	partial.Marks = partial.Marks[:1]
	if err := finish(owner, partial); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("partial close: %v", err)
	}
	if err := finish(owner, change); err != nil {
		t.Fatal(err)
	}
	if got := markState(t, s, "reader"); len(got.Open) != 0 || got.Revision != 4 {
		t.Fatalf("settlement: %+v", got)
	}
}

func TestContextMarksFailedCompletionReopensRaw(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	owner := contextRun(t, s, "reader")
	open := prepareMark(t, s, owner, "open", "still investigating")
	open.Message.Content = strings.Repeat("raw ", 12000)
	state := markCommit(t, s, open)
	if _, err := answer(t, s, "reader", "final", 0, assistant("done")); err != nil {
		t.Fatal(err)
	}
	original := rowsOf(t, s, "reader")
	close := ContextMark{Kind: "close", OpenSeq: 1, From: 1, Through: 2, Outcome: "abandoned"}
	fold := close
	fold.Kind, fold.Anchor, fold.WitnessJSON = "fold", "should not commit", json.RawMessage(`{"unknown":0}`)
	c := ContextChange{Expected: state.Revision, Cause: "finish:3", Marks: []ContextMark{close, fold}}
	if _, err = s.db.Exec(`CREATE TRIGGER reject_completion BEFORE UPDATE OF status ON sessions
		WHEN NEW.status='completed' AND EXISTS(SELECT 1 FROM session_context_marks WHERE kind='fold')
		BEGIN SELECT RAISE(ABORT,'terminal failure'); END`); err != nil {
		t.Fatal(err)
	}
	err = s.Update(ctx, "reader", Patch{Owner: &owner, Status: ptr("completed"), Final: ptr("done"), Abandon: &c})
	if err == nil || !strings.Contains(err.Error(), "terminal failure") {
		t.Fatalf("did not reach failure after fold: %v", err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s = reopened
	if _, err = s.Reconcile(ctx, "reader"); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(ctx, "reader")
	if err != nil || got.Status != "interrupted" || !reflect.DeepEqual(markState(t, s, "reader"), state) || !reflect.DeepEqual(rowsOf(t, s, "reader"), original) {
		t.Fatalf("failed completion altered visible history: status=%s err=%v", got.Status, err)
	}
}

func TestContextMarksPreviousRunJobBarrier(t *testing.T) {
	for _, tc := range []struct{ state, outcome string }{{JobQueued, "confirmed"}, {JobRunning, "refuted"}, {JobCompleted, "refuted"}} {
		t.Run(tc.state, func(t *testing.T) {
			ctx, s := t.Context(), provStore(t)
			owner := contextRun(t, s, "reader")
			open := prepareMark(t, s, owner, "open", "shell hypothesis")
			open.Message.Content = strings.Repeat("raw ", 12000)
			markCommit(t, s, open)
			job := Job{ID: "held", SessionID: owner.SessionID, RunID: owner.RunID, Source: JobSourceAgent, State: tc.state, Command: "test", Workspace: t.TempDir(), RunnerID: "worker", RunnerPID: 1, CreatedAt: time.Now().UTC()}
			if err := s.InsertJob(ctx, job, 0, 0); err != nil {
				t.Fatal(err)
			}
			if err := s.Update(ctx, "reader", Patch{Owner: &owner, Status: ptr("waiting_gate")}); err != nil {
				t.Fatal(err)
			}
			resumed, _, err := s.BeginRun(ctx, "reader", RunStart{RunID: "run2"})
			if err != nil {
				t.Fatal(err)
			}
			owner.RunID, owner.Epoch = resumed.CurrentRunID, resumed.RunEpoch
			c := prepareMark(t, s, owner, "close", tc.outcome)
			cert := certificate(c, "frozen")
			cert.Through = 2 // the Resume notice itself is never in the fold
			c.Context.Marks = append(c.Context.Marks, cert)
			got := markCommit(t, s, c)
			if len(got.Open) != 0 || (len(got.Folds)+len(got.Pending) > 0) != (tc.state == JobCompleted) {
				t.Fatalf("job barrier: %+v", got)
			}
		})
	}
}

func TestContextMarksProbeFencedBeforeCommit(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	owner := contextRun(t, s, "reader")
	open := prepareMark(t, s, owner, "open", "private goal")
	before := newest(t, s, "reader")
	if _, err := s.RevokeSession(ctx, "reader", "withdrawn"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CommitToolResult(ctx, open); !errors.Is(err, ErrFenced) {
		t.Fatalf("probe crossed revocation: %v", err)
	}
	x, err := s.Execution(ctx, open.Execution.ExecutionID)
	if err != nil || x.Outcome != OutcomeAdmitted || markState(t, s, "reader").Revision != 0 || newest(t, s, "reader") != before {
		t.Fatalf("fenced probe left a partial effect: %+v %v", x, err)
	}
}

func TestContextMarksCandidateSourcesAndHardPurge(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
	owner := contextRun(t, s, "reader")
	for _, id := range []string{"first", "later"} {
		gapSession(t, s, id, "created", "")
		sourceThread(t, s, id)
	}
	// first informs the goal before open, later is read after open and
	// outside the certified subspan. Both can inform the frozen text.
	readSource(t, s, "reader", "r1", "c1", "first")
	const secret = "PROBE-PRIVATE-61bdd910"
	markCommit(t, s, prepareMark(t, s, owner, "open", "goal "+secret))
	readSource(t, s, "reader", "r2", "c2", "later")
	close := prepareMark(t, s, owner, "close", "confirmed")
	close.Context.Marks[0].Finding = "finding " + secret
	cert := certificate(close, "anchor "+secret)
	cert.Through = cert.From + 1
	close.Context.Marks = append(close.Context.Marks, cert)
	state := markCommit(t, s, close)
	if len(state.Pending) != 1 || len(state.Folds) != 0 {
		t.Fatalf("premature activation or lost certificate: %+v", state)
	}
	activate := ContextChange{Cause: "pressure", Expected: state.Revision, Marks: []ContextMark{state.Pending[0]}}
	m := &activate.Marks[0]
	m.Kind, m.Revision, m.AnchorDigest = "fold", 0, ""
	m.Anchor += "rewritten"
	if err = s.AppendContextMarks(ctx, owner, activate); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("mutated certificate: %v", err)
	}
	m.Anchor = cert.Anchor
	// Activation must use the frozen dependencies, not take a second
	// sample of live edges that could now omit the later input.
	if _, err := s.db.Exec(`DELETE FROM derived_origins WHERE session_id='reader' AND source_kind='session' AND source_ref='later'`); err != nil {
		t.Fatal(err)
	}
	if err = s.AppendContextMarks(ctx, owner, activate); err != nil {
		t.Fatal(err)
	}
	state = markState(t, s, "reader")
	if err = s.AppendContextMarks(ctx, owner, activate); err != nil || markState(t, s, "reader").Revision != state.Revision {
		t.Fatalf("exact activation retry was not idempotent: %v", err)
	}
	conflict := activate
	conflict.Marks = slices.Clone(activate.Marks)
	conflict.Marks[0].Anchor = "altered retry"
	if err = s.AppendContextMarks(ctx, owner, conflict); !errors.Is(err, ErrContextConflict) {
		t.Fatalf("altered retry passed CAS: %v", err)
	}
	conflict.Expected = state.Revision
	if err = s.AppendContextMarks(ctx, owner, conflict); !errors.Is(err, ErrExists) {
		t.Fatalf("reused cause: %v", err)
	}
	if len(state.Pending) != 0 || len(state.Folds) != 1 || state.Folds[0].Anchor != cert.Anchor {
		t.Fatalf("activation: %+v", state)
	}
	for _, id := range []string{"first", "later"} {
		if n := count(t, s, `SELECT count(*) FROM session_context_marks WHERE kind='fold_source' AND session_id='reader' AND source_revision=? AND target_session_id=?`, state.Folds[0].Revision, id); n != 1 {
			t.Fatalf("activation lost source %s", id)
		}
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := markState(t, s, "reader"); !reflect.DeepEqual(got, state) {
		t.Fatalf("reopened %+v, want %+v", got, state)
	}
	// Include records owned by the source itself and exceed one batch.
	if _, err = s.db.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<?)
		INSERT INTO session_context_marks(session_id,revision,cause,kind,created_at)
		SELECT 'later',i,'reset:'||i,'reset','t' FROM n`, PurgeBatchRows+1); err != nil {
		t.Fatal(err)
	}
	// Deleting only the later source must scrub the opener as well, even
	// though the opener predated its read and has no direct link to it.
	preview, err := s.DeletionPreview(ctx, []string{"later"})
	if err != nil || preview.Rows["session_context_marks"] != PurgeBatchRows+1+4 || !slices.Contains(preview.Readers, "reader") {
		t.Fatalf("preview %+v: %v", preview, err)
	}
	d, _, err := s.BeginPrivacyDeletion(ctx, []string{"later"})
	if err != nil {
		t.Fatal(err)
	}
	checkWithdrawn := func() {
		t.Helper()
		got := markState(t, s, "reader")
		if len(got.Folds) != 1 || len(got.Pending) != 0 || got.Folds[0].Kind != "withdrawn" || got.Folds[0].From != cert.From || got.Folds[0].Through != cert.Through ||
			got.Folds[0].Anchor != "" || got.Folds[0].AnchorDigest != "" || len(got.Folds[0].WitnessJSON) != 0 || got.Revision != state.Revision {
			t.Fatalf("unsafe projection: %+v", got)
		}
	}
	checkWithdrawn()
	if done, err := s.PurgeStep(ctx, d); err != nil || done {
		t.Fatalf("bounded purge: done=%t err=%v", done, err)
	}
	if _, err := s.db.Exec(`CREATE TRIGGER reject_scrub BEFORE UPDATE ON session_context_marks WHEN OLD.kind='fold'
		BEGIN SELECT RAISE(ABORT,'interrupted scrub'); END`); err != nil {
		t.Fatal(err)
	}
	for step := 0; ; step++ {
		done, err := s.PurgeStep(ctx, d)
		if err != nil && strings.Contains(err.Error(), "interrupted scrub") {
			break
		}
		if err != nil || done || step > 10 {
			t.Fatalf("did not reach interrupted scrub: step=%d done=%t err=%v", step, done, err)
		}
	}
	if count(t, s, `SELECT count(*) FROM session_context_marks WHERE session_id='reader' AND kind='withdrawn'`) != 0 {
		t.Fatal("interrupted statement partially scrubbed the probe")
	}
	if _, err := s.db.Exec(`DROP TRIGGER reject_scrub`); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	pending, err := s.PendingPrivacyDeletion(ctx, "later")
	if err != nil || pending == nil {
		t.Fatalf("lost deletion cursor: %v", err)
	}
	for step := 0; ; step++ {
		checkWithdrawn()
		done, err := s.PurgeStep(ctx, *pending)
		if err != nil || step > 20 {
			t.Fatalf("purge step %d: %v", step, err)
		}
		if done {
			break
		}
	}
	checkWithdrawn()
	if n := count(t, s, `SELECT count(*) FROM session_context_marks WHERE session_id='later' OR
		(session_id='reader' AND (goal<>'' OR finding<>'' OR anchor<>'' OR anchor_digest<>'' OR witness_json<>'{}'))`); n != 0 {
		t.Fatalf("%d owner rows or dependent bodies escaped purge", n)
	}
	for _, suffix := range []string{"", "-wal"} {
		raw, err := os.ReadFile(filepath.Join(dir, "lumencortex.db") + suffix)
		if (err != nil && !errors.Is(err, os.ErrNotExist)) || bytes.Contains(raw, []byte(secret)) {
			t.Fatalf("frozen text survived %q erasure: %v", suffix, err)
		}
	}
}

func TestContextMarksSourceOnlyFenceRejectsCachedView(t *testing.T) {
	for _, scope := range []string{SourceScopeRef(SourceSession, "source"), SourceScopeRef(SourceRequest, "source-a")} {
		for _, outcome := range []string{"confirmed", "refuted"} {
			t.Run(scope+"/"+outcome, func(t *testing.T) {
				ctx, s := t.Context(), provStore(t)
				owner := contextRun(t, s, "reader")
				gapSession(t, s, "source", "created", "")
				sourceThread(t, s, "source")
				if err := s.AdmitExecution(ctx, execAdmission("source", "source-exec", "source-a")); err != nil {
					t.Fatal(err)
				}
				readSource(t, s, "reader", "read", "c", "source")
				markCommit(t, s, prepareMark(t, s, owner, "open", "goal"))
				close := prepareMark(t, s, owner, "close", outcome)
				cert := certificate(close, "private facts")
				close.Context.Marks = append(close.Context.Marks, cert)
				before := markCommit(t, s, close)
				addFence(t, s, "source", scope)
				after := markState(t, s, "reader")
				if outcome == "confirmed" {
					if len(before.Pending) != 1 || len(after.Pending) != 0 {
						t.Fatalf("withdrawn pending certificate: before=%+v after=%+v", before, after)
					}
					cert.Kind = "fold"
					ch := ContextChange{Cause: "pressure", Expected: before.Revision, Marks: []ContextMark{cert}}
					if err := s.AppendContextMarks(ctx, owner, ch); !errors.Is(err, ErrFoldFenced) || !errors.Is(err, ErrFenced) {
						t.Fatalf("expected a source-only rejection without activation: %v", err)
					}
					addFence(t, s, "session", "reader")
					if err := s.AppendContextMarks(ctx, owner, ch); !errors.Is(err, ErrFenced) || errors.Is(err, ErrFoldFenced) {
						t.Fatalf("consumer fence must override source-only rejection: %v", err)
					}
				} else {
					if len(before.Folds) != 1 || len(after.Folds) != 1 || after.Folds[0].Kind != "withdrawn" {
						t.Fatalf("unsafe fold: before=%+v after=%+v", before, after)
					}
					a := mainAdmission("reader", "race")
					a.LastSeq = i64(newest(t, s, "reader"))
					a.FoldRevisions = []int64{before.Folds[0].Revision}
					if env, err := s.AdmitRequest(ctx, a); !errors.Is(err, ErrFenced) || env.Reason != ReasonFenced || env.State != RequestFailed {
						t.Fatalf("stale projection sent: %+v %v", env, err)
					}
				}
			})
		}
	}
}

func TestContextMarksIncompleteSourceKeepsRaw(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	owner := contextRun(t, s, "reader")
	gapSession(t, s, "legacy", "created", "")
	markCommit(t, s, prepareMark(t, s, owner, "open", "goal"))
	readSource(t, s, "reader", "legacy-read", "read", "legacy")
	close := prepareMark(t, s, owner, "close", "refuted")
	close.Context.Marks[0].Finding = "unsafe finding"
	close.Context.Marks = append(close.Context.Marks, certificate(close, "unsafe anchor"))
	got := markCommit(t, s, close)
	if len(got.Open)+len(got.Folds)+len(got.Pending) != 0 || count(t, s, `SELECT count(*) FROM session_context_marks WHERE finding<>'' OR anchor<>''`) != 0 {
		t.Fatalf("incomplete source escaped into a certificate: %+v", got)
	}
	if result, err := s.Execution(ctx, close.Execution.ExecutionID); err != nil || result.Outcome != OutcomeComplete {
		t.Fatalf("ineligible fold prevented ordinary close: %+v %v", result, err)
	}
}

func TestContextMarksIncompleteProbeEnvelope(t *testing.T) {
	for _, phase := range []string{"open", "middle", "close"} {
		t.Run(phase, func(t *testing.T) {
			s := provStore(t)
			owner := contextRun(t, s, "reader")
			// The assistant records are complete except for the named request.
			if _, err := s.db.Exec(`CREATE TRIGGER cut_envelope AFTER INSERT ON request_envelopes
				WHEN NEW.request_id='` + map[string]string{"open": "reader-call1", "middle": "middle", "close": "reader-call4"}[phase] + `'
				BEGIN UPDATE request_envelopes SET lineage_complete=0 WHERE request_id=NEW.request_id; END`); err != nil {
				t.Fatal(err)
			}
			state := markCommit(t, s, prepareMark(t, s, owner, "open", "private goal"))
			if phase == "open" && (len(state.Open) != 1 || state.Open[0].Goal != "") {
				t.Fatalf("unsafe opening prose: %+v", state)
			}
			if _, err := answer(t, s, "reader", "middle", 0, assistant("middle")); err != nil {
				t.Fatal(err)
			}
			close := prepareMark(t, s, owner, "close", "confirmed")
			close.Context.Marks[0].Finding = "unsafe finding"
			cert := certificate(close, "unsafe anchor")
			cert.From = 3 // exclude open and close from the candidate itself
			close.Context.Marks = append(close.Context.Marks, cert)
			got := markCommit(t, s, close)
			if len(got.Pending)+len(got.Open) != 0 || count(t, s, `SELECT count(*) FROM session_context_marks WHERE finding<>'' OR anchor<>''`) != 0 {
				t.Fatalf("certified a probe with a truncated %s: %+v", phase, got)
			}
		})
	}
}

func TestProbeFilePathsIsolatedAndComplete(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	for _, id := range []string{"reader", "other"} {
		gapSession(t, s, id, "created", "")
		if err := s.AdmitExecution(ctx, execAdmission(id, "exec-"+id, "request")); err != nil {
			t.Fatal(err)
		}
		edge := fileEdge(id + "/file@v1.go")
		if _, _, err := s.CommitToolResult(ctx, toolCommit(id, "exec-"+id, OutcomeComplete, CoverageComplete, edge, edge)); err != nil {
			t.Fatal(err)
		}
	}
	paths, err := s.ProbeFilePaths(ctx, "reader", []string{"exec-other", "exec-reader"})
	if err != nil || strings.Join(paths, ",") != "reader/file@v1.go,reader/file@v1.go" {
		t.Fatalf("lost an edge or exposed another session: %v %v", paths, err)
	}
	addFence(t, s, "session", "reader")
	if paths, err = s.ProbeFilePaths(ctx, "reader", []string{"exec-reader"}); err != nil || len(paths) != 0 {
		t.Fatalf("fenced file edge: %v %v", paths, err)
	}
}
