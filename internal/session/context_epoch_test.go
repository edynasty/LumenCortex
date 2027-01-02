package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/migrate"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/protocol"
)

func beginEpochRun(t *testing.T, s *Store, id string, start RunStart) RunOwner {
	t.Helper()
	r, _, err := s.BeginRun(t.Context(), id, start)
	if err != nil {
		t.Fatal(err)
	}
	return RunOwner{id, start.RunID, r.RunEpoch}
}

func epochAdmission(t *testing.T, s *Store, owner RunOwner, id string) RequestAdmission {
	t.Helper()
	a := measuredAdmission(id)
	a.SessionID, a.RunID, a.LastSeq = owner.SessionID, owner.RunID, i64(newest(t, s, owner.SessionID))
	return a
}

func TestMatchesContextDeltaAcrossRuns(t *testing.T) {
	const base = "head\nold\nlast"
	const current = "head\nnew\n\nlast"
	m := ContextDelta(base, current, 13)
	if !MatchesContextDelta(m, base, current) || MatchesContextDelta(m, base, "head\nnew\nlast") {
		t.Fatal("restored update lost a blank line")
	}
	legacy := m
	legacy.Content = strings.Replace(m.Content, "to this block.", "in this run.", 1)
	if !IsContextDelta(legacy) || MatchesContextDelta(legacy, base, current) {
		t.Fatal("a legacy update must remain recognizable, but cannot supersede earlier Runs")
	}
	for _, number := range []string{"", "-1", "013", "99999999999999999999", "13x"} {
		invalid := m
		invalid.Content = strings.Replace(m.Content, "13.", number+".", 1)
		if MatchesContextDelta(invalid, base, current) {
			t.Errorf("accepted noncanonical epoch %q", number)
		}
	}
	m.Origin = ""
	if MatchesContextDelta(m, base, current) {
		t.Fatal("user-authored text established an update")
	}
}

func TestContextEpochWarmth(t *testing.T) {
	at := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	for ttl, d := range map[string]time.Duration{"": 300 * time.Second, "5m": 5 * time.Minute, "1h": time.Hour, "24h": 24 * time.Hour} {
		shape := PrefixShape{CacheTTL: ttl}
		if !contextCacheWarm(shape, at, at) || !contextCacheWarm(shape, at.Add(-d+time.Nanosecond), at) ||
			contextCacheWarm(shape, at.Add(-d), at) || contextCacheWarm(shape, at.Add(time.Nanosecond), at) {
			t.Errorf("TTL %q: expected only 0 <= age < %s to be warm", ttl, d)
		}
	}
	if contextCacheWarm(PrefixShape{DisableCache: true}, at, at) || contextCacheWarm(PrefixShape{CacheTTL: "2h"}, at, at) ||
		contextCacheWarm(PrefixShape{}, time.Time{}, at) {
		t.Fatal("disabled, unknown or undated route was warm")
	}
}

func TestContextEpochPinnedAcrossRetentionReopenAndReset(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
	gapSession(t, s, "p", "created", "")
	row, err := s.LatestTaskState(ctx, "p")
	if err != nil {
		t.Fatal(err)
	}
	base, err := s.PutTaskState(ctx, "p", TaskStateWrite{Base: row.Version, Reason: "user", JSON: json.RawMessage(`{"brief":"stable"}`)})
	if err != nil {
		t.Fatal(err)
	}
	owner := beginEpochRun(t, s, "p", RunStart{RunID: "r", Input: &protocol.Message{Role: "user", Content: "first"}})
	v := base
	for i := range taskStateHistory + 2 {
		v, err = s.PutTaskState(ctx, "p", TaskStateWrite{Base: v, Reason: "user", JSON: json.RawMessage(fmt.Sprintf(`{"brief":"edit-%d"}`, i))})
		if err != nil {
			t.Fatal(err)
		}
		if i == taskStateHistory/2 {
			admit(t, s, epochAdmission(t, s, owner, "first"))
			if _, err := s.AppendAnsweredForRun(ctx, owner, "first", assistant("continue"), "", nil); err != nil {
				t.Fatal(err)
			}
			finish(t, s, "p", "completed")
			owner = beginEpochRun(t, s, "p", RunStart{RunID: "second"})
		}
	}
	admit(t, s, epochAdmission(t, s, owner, "answer"))
	if _, err := s.AppendAnsweredForRun(ctx, owner, "answer", assistant("done"), "", nil); err != nil {
		t.Fatal(err)
	}
	admit(t, s, epochAdmission(t, s, owner, "refused"))
	if err := s.SettleRequest(ctx, "refused", Settlement{To: RequestFailed, Reason: "recovery_not_dispatched"}); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.ContextBaseline(ctx, owner)
	if err != nil || b.Version != base || b.Brief != "stable" {
		t.Fatalf("missing pinned baseline %+v %v", b, err)
	}
	finish(t, s, "p", "completed")
	owner = beginEpochRun(t, s, "p", RunStart{RunID: "third", Input: &protocol.Message{Role: "user", Content: "again"}})
	if e, err := s.LoadContextEpoch(ctx, owner); err != nil || e.State.Version != base || e.FromSeq != 1 || e.Route != sha("a") {
		t.Fatalf("lost warm epoch across reopen: %+v %v", e, err)
	}
	finish(t, s, "p", "completed")
	if _, err = s.PutTaskState(ctx, "p", TaskStateWrite{Base: v, Reason: "context_reset", JSON: json.RawMessage(`{"brief":"fresh","windowStartSeq":6}`)}); err != nil {
		t.Fatal(err)
	}
	owner = beginEpochRun(t, s, "p", RunStart{RunID: "new"})
	b, err = s.ContextBaseline(ctx, owner)
	if err != nil || b.Brief != "fresh" || b.WindowStartSeq != 6 {
		t.Fatalf("reset %+v %v", b, err)
	}
}

func TestContextEpochPredecessorAndColdStart(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	for _, id := range []string{"default", "off", "expired", "future", "interrupted", "unknown", "admitted", "unmeasured", "incomplete", "compact", "reset"} {
		t.Run(id, func(t *testing.T) {
			gapSession(t, s, id, "created", "")
			owner := beginEpochRun(t, s, id, RunStart{RunID: "first", Input: &protocol.Message{Role: "user", Content: "input"}})
			a := epochAdmission(t, s, owner, id+"-answer")
			a.Prefix.DisableCache = id == "off"
			a.LineageComplete = id != "incomplete"
			if id == "unmeasured" {
				a.Prefix = nil
			}
			admit(t, s, a)
			if _, err := s.AppendAnsweredForRun(ctx, owner, a.RequestID, assistant("done"), "", nil); err != nil {
				t.Fatal(err)
			}
			status, reason, raw := "completed", taskstate.ReasonUser, `{"brief":"edited"}`
			switch id {
			case "expired", "future":
				at := time.Now().UTC().Add(-6 * time.Minute)
				if id == "future" {
					at = time.Now().UTC().Add(time.Hour)
				}
				if _, err := s.db.Exec(`UPDATE request_envelopes SET updated_at=? WHERE request_id=?`, at.Format(time.RFC3339Nano), a.RequestID); err != nil {
					t.Fatal(err)
				}
			case "interrupted":
				status = "interrupted"
			case "unknown", "admitted":
				admit(t, s, epochAdmission(t, s, owner, id+"-later"))
				if id == "unknown" {
					if err := s.SettleRequest(ctx, id+"-later", Settlement{To: RequestUnknown, Reason: "lost_reply"}); err != nil {
						t.Fatal(err)
					}
				}
			case "compact":
				reason, raw = taskstate.ReasonContextCompact, `{"windowStartSeq":2,"handoff":{"firstSeq":0,"lastSeq":1,"text":"summary"}}`
			case "reset":
				reason, raw = taskstate.ReasonContextReset, `{"windowStartSeq":2}`
			}
			finish(t, s, id, status)
			v, err := s.PutTaskState(ctx, id, TaskStateWrite{Reason: reason, JSON: json.RawMessage(raw)})
			if err != nil {
				t.Fatal(err)
			}
			start := RunStart{RunID: "second", Notices: []protocol.Message{{Role: "user", Origin: protocol.OriginRuntimeNotice, Content: "notice"}}}
			next := beginEpochRun(t, s, id, start)
			if _, err := s.LoadContextEpoch(ctx, owner); !errors.Is(err, ErrRunSuperseded) {
				t.Fatalf("stale owner: %v", err)
			}
			e, err := s.LoadContextEpoch(ctx, next)
			if id == "default" {
				if err != nil || e.State.Version != 0 || e.FromSeq != 1 || e.Route != a.Prefix.Route {
					t.Fatalf("zero-version baseline not inherited: %+v %v", e, err)
				}
				return
			}
			if err != nil || e.State.Version != v || e.FromSeq != 4 || e.Route != "" {
				t.Fatalf("expected fresh pin after resume and notice: %+v %v", e, err)
			}
			if id == "interrupted" {
				// A cold Run with no admission cannot make the earlier warm
				// answer eligible for the next Start again.
				finish(t, s, id, "completed")
				third := beginEpochRun(t, s, id, RunStart{RunID: "third", TaskState: &TaskStateWrite{Base: v, Reason: taskstate.ReasonStart, JSON: json.RawMessage(`{"brief":"new"}`)}})
				if e, err := s.LoadContextEpoch(ctx, third); err != nil || e.State.Brief != "new" || e.Route != "" {
					t.Fatalf("revived obsolete answer: %+v %v", e, err)
				}
			}
		})
	}
}

func TestExternalHarnessDoesNotPinNativeContextEpoch(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	const id = "external"
	if err := s.Create(ctx, Session{ID: id, Status: "created", Goal: "inspect", Executor: HarnessBinding{Harness: "omp"}}); err != nil {
		t.Fatal(err)
	}
	a, err := s.AdmitRun(ctx, id, "first", CognitionInherit, nil)
	if err != nil {
		t.Fatal(err)
	}
	owner := beginEpochRun(t, s, id, RunStart{Harness: "omp", RunID: a.RunID, Admission: &a, Input: &protocol.Message{Role: "user", Content: "inspect"}})
	if err := s.BindHarness(ctx, owner, "remote", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FinishHarness(ctx, owner, "completed", "", "done", ""); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(s.Path())
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	set, err := migrate.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	if from, to, err := migrate.Downgrade(ctx, dir, set, 55); err != nil || from != set.Latest() || to != 55 {
		t.Fatalf("external-only history blocked downgrade %d -> %d: %v", from, to, err)
	}
}

func TestContextEpochConstraintRefresh(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	gapSession(t, s, "s", "created", "")
	state := func(base int64, brief, status string) *TaskStateWrite {
		raw := fmt.Sprintf(`{"brief":%q,"constraints":[{"constraintRef":"build","status":%q}]}`, brief, status)
		return &TaskStateWrite{Base: base, Reason: taskstate.ReasonStart, JSON: json.RawMessage(raw)}
	}
	first := beginEpochRun(t, s, "s", RunStart{RunID: "first", Input: &protocol.Message{Role: "user", Content: "first"}, TaskState: state(0, "base", "selected")})
	admit(t, s, epochAdmission(t, s, first, "first"))
	if _, err := s.AppendAnsweredForRun(ctx, first, "first", assistant("done"), "", nil); err != nil {
		t.Fatal(err)
	}
	finish(t, s, "s", "completed")
	alias := "different-name"
	second := beginEpochRun(t, s, "s", RunStart{RunID: "second", Model: &alias, TaskState: state(1, "edited", "selected")})
	if err := s.FinalizeAdmittedSetup(ctx, second, *state(2, "edited", "selected")); err != nil {
		t.Fatal(err)
	}
	if e, err := s.LoadContextEpoch(ctx, second); err != nil || e.State.Brief != "base" || e.FromSeq != 1 || e.Route != sha("a") {
		t.Fatalf("unchanged constraints advanced the head: %+v %v", e, err)
	}
	if err := s.FinalizeAdmittedSetup(ctx, second, *state(3, "edited", "failed")); err != nil {
		t.Fatal(err)
	}
	if e, err := s.LoadContextEpoch(ctx, second); err != nil || e.State.Version != 4 || e.FromSeq != 3 || e.Route != "" {
		t.Fatalf("new decision not pinned: %+v %v", e, err)
	}
	admit(t, s, epochAdmission(t, s, second, "second"))
	if _, err := s.AppendAnsweredForRun(ctx, second, "second", assistant("done"), "", nil); err != nil {
		t.Fatal(err)
	}
	finish(t, s, "s", "completed")
	third := beginEpochRun(t, s, "s", RunStart{RunID: "third", TaskState: state(4, "edited", "satisfied")})
	if e, err := s.LoadContextEpoch(ctx, third); err != nil || e.State.Version != 5 || e.FromSeq != 5 || e.Route != "" {
		t.Fatalf("Start decision not pinned: %+v %v", e, err)
	}
}

func epochTailAdmission(t *testing.T, s *Store) (RunOwner, RequestAdmission) {
	t.Helper()
	gapSession(t, s, "s", "created", "")
	owner := beginEpochRun(t, s, "s", RunStart{RunID: "first", Input: &protocol.Message{Role: "user", Content: "input"}})
	a := epochAdmission(t, s, owner, "projected")
	next := *a.LastSeq + 1
	delta := ContextDelta("head\nold", "head\nnew\n", owner.Epoch)
	a.TailEpoch, a.LastSeq = owner.Epoch, i64(next+1)
	a.Tail = []RuntimeRow{
		{next, delta},
		{next + 1, protocol.Message{Role: "user", Origin: protocol.OriginTurn, Content: protocol.TurnContent}},
	}
	a.Notices = NoticeBasis{Epoch: owner.Epoch, Visible: []ProjectedNotice{{Seq: next, Content: delta.Content}}}
	a.Refs = append(a.Refs, "origin:runtime_notice")
	return owner, a
}

func TestContextEpochTailAdmissionAtomicity(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	owner, a := epochTailAdmission(t, s)
	// Fail the second append after both the envelope and update were written.
	if _, err := s.db.Exec(`CREATE TRIGGER reject_turn BEFORE INSERT ON session_messages WHEN NEW.json->>'$.origin'='turn'
		BEGIN SELECT RAISE(ABORT, 'reject turn'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AdmitRequest(ctx, a); err == nil || !strings.Contains(err.Error(), "reject turn") {
		t.Fatalf("second append: %v", err)
	}
	if _, err := s.db.Exec(`DROP TRIGGER reject_turn`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Request(ctx, a.RequestID); !errors.Is(err, ErrRequestNotFound) || newest(t, s, "s") != a.Tail[0].Seq-1 {
		t.Fatalf("partial admission after storage failure: %v", err)
	}
	env := admit(t, s, a)
	seq, err := s.AppendAnsweredForRun(ctx, owner, a.RequestID, assistant("done"), "display only", nil)
	if err != nil || env.LastSeq == nil || *env.LastSeq != *a.LastSeq || seq != *a.LastSeq+1 {
		t.Fatalf("answer did not follow the admitted window: %+v seq=%d err=%v", env, seq, err)
	}
	rows := rowsOf(t, s, "s")
	for _, want := range a.Tail {
		if got := rows[want.Seq]; got.Role != "user" || got.Origin != want.Message.Origin || got.Content != want.Message.Content {
			t.Fatalf("wrong admitted row at %d: %+v", want.Seq, got)
		}
	}
	if got := count(t, s, `SELECT count(*) FROM session_messages WHERE session_id='s' AND seq BETWEEN ? AND ? AND reasoning_text=''`, a.Tail[0].Seq, *a.LastSeq); got != 2 {
		t.Fatalf("tail rows without display thoughts: %d", got)
	}
	stored, err := s.Request(ctx, a.RequestID)
	if err != nil || stored.State != RequestAnswered || stored.AnsweredSeq == nil || *stored.AnsweredSeq != seq || rows[seq].Content != "done" {
		t.Fatalf("answer linkage: %+v %v", stored, err)
	}
}

func TestContextEpochTailAdmissionConflicts(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	owner, a := epochTailAdmission(t, s)
	last := a.Tail[0].Seq - 1
	refuse := func(b RequestAdmission, want error) error {
		t.Helper()
		_, err := s.AdmitRequest(ctx, b)
		if !errors.Is(err, want) {
			t.Fatalf("admission: %v, want %v", err, want)
		}
		if _, lookup := s.Request(ctx, b.RequestID); !errors.Is(lookup, ErrRequestNotFound) || newest(t, s, "s") != last {
			t.Fatalf("rejected admission persisted: %v", lookup)
		}
		return err
	}
	b := a
	b.RunID = "other"
	refuse(b, ErrRunSuperseded)
	b = a
	b.LastSeq, b.Notices = i64(last+1), NoticeBasis{}
	b.Tail = []RuntimeRow{{last + 1, ContextDelta("base", "now", owner.Epoch+1)}}
	b.TailEpoch++
	refuse(b, ErrRunSuperseded)
	b = a
	b.ValidityFence = i64(42)
	refuse(b, ErrValidityChanged)
	b = a
	b.Notices.Visible = []ProjectedNotice{{Seq: last + 1, Content: "different update"}}
	refuse(b, ErrTaskStateConflict)
	b.Notices.Visible = append(slices.Clone(a.Notices.Visible), ProjectedNotice{Seq: last, Content: "not a runtime notice"})
	refuse(b, ErrTaskStateConflict)
	if _, err := s.db.Exec(`INSERT INTO task_state_inbox(session_id,created_at,notification_id,json) VALUES('s','t',printf('%032x',1),'{}')`); err != nil {
		t.Fatal(err)
	}
	var advance *TerminalNoticeAdvanceError
	if err := refuse(a, ErrTaskStateConflict); !errors.As(err, &advance) {
		t.Fatalf("lost retryable terminal advance: %v", err)
	}
	last = userRow(t, s, "s", protocol.Message{Content: "concurrent input"})
	if err := refuse(a, ErrTaskStateConflict); errors.As(err, &advance) {
		t.Fatalf("stale transcript mistaken for a notice-only race: %v", err)
	}
}

func TestContextEpochTailFenceRecordsOnlyPhysicalWindow(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	_, a := epochTailAdmission(t, s)
	addFence(t, s, "session", "s")
	last := *a.LastSeq
	for _, tailOnly := range []bool{false, true} {
		if tailOnly {
			a.RequestID, a.FirstSeq = "tail-only", i64(a.Tail[0].Seq)
			a.Prefix.FirstSeq = *a.FirstSeq
		}
		env, err := s.AdmitRequest(ctx, a)
		if !errors.Is(err, ErrFenced) || newest(t, s, "s") != last-2 || *a.LastSeq != last {
			t.Fatalf("fence changed the transcript or projection: %v", err)
		}
		stored, err := s.Request(ctx, a.RequestID)
		if err != nil {
			t.Fatal(err)
		}
		for _, got := range []RequestEnvelope{env, stored} {
			if got.State != RequestFailed || got.Reason != ReasonFenced || got.Prefix != nil {
				t.Fatalf("fence did not retain a failed envelope: %+v", got)
			}
			if tailOnly {
				if got.FirstSeq != nil || got.LastSeq != nil {
					t.Fatalf("empty physical window has endpoints: %+v", got)
				}
			} else if got.FirstSeq == nil || got.LastSeq == nil || *got.FirstSeq != *a.FirstSeq || *got.LastSeq != last-2 {
				t.Fatalf("fenced window includes speculative rows: %+v", got)
			}
		}
	}
}

func TestContextEpochTailRejectsUnprojectedRows(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	_, a := epochTailAdmission(t, s)
	for name, mutate := range map[string]func(*RequestAdmission){
		"auxiliary":       func(b *RequestAdmission) { b.Purpose = PurposeTitle },
		"unowned delta":   func(b *RequestAdmission) { b.TailEpoch = 0 },
		"outside window":  func(b *RequestAdmission) { b.FirstSeq = b.LastSeq },
		"gap":             func(b *RequestAdmission) { b.Tail[0].Seq-- },
		"future endpoint": func(b *RequestAdmission) { b.LastSeq = i64(*b.LastSeq + 1) },
		"reversed":        func(b *RequestAdmission) { b.Tail[0].Message, b.Tail[1].Message = b.Tail[1].Message, b.Tail[0].Message },
		"extra turn":      func(b *RequestAdmission) { b.Tail[0].Message = b.Tail[1].Message },
		"assistant":       func(b *RequestAdmission) { b.Tail[0].Message.Role = "assistant" },
		"tool payload":    func(b *RequestAdmission) { b.Tail[1].Message.ToolCalls = calls("hidden") },
		"human row":       func(b *RequestAdmission) { b.Tail[1].Message.Origin = "" },
		"turn text":       func(b *RequestAdmission) { b.Tail[1].Message.Content = "not a turn" },
		"forged notice":   func(b *RequestAdmission) { b.Tail[0].Message.Content = contextDeltaHeader + "1. custom text" },
		"extra line":      func(b *RequestAdmission) { b.Tail[0].Message.Content += "\nnot projected" },
	} {
		b := a
		b.Tail, b.Prefix, b.Notices = slices.Clone(a.Tail), nil, NoticeBasis{}
		mutate(&b)
		if _, err := s.AdmitRequest(ctx, b); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	// A direct Store client with no recovery contract can still open a turn.
	a.RunID, a.TailEpoch, a.Notices = "", 0, NoticeBasis{}
	a.Tail = []RuntimeRow{{a.Tail[0].Seq, a.Tail[1].Message}}
	a.LastSeq = i64(a.Tail[0].Seq)
	admit(t, s, a)
	if rows := rowsOf(t, s, "s"); rows[*a.LastSeq].Content != protocol.TurnContent || int64(len(rows)) != *a.LastSeq+1 {
		t.Fatal("unbound turn was not the only appended row")
	}
}

func TestContextEpochAnchoredAnswerAtomicity(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	gapSession(t, s, "s", "created", "")
	owner := beginEpochRun(t, s, "s", RunStart{RunID: "first", Input: &protocol.Message{Role: "user", Content: "input"}})
	gapRow(t, s, "s", "user", protocol.Message{Content: "more input"})
	admit(t, s, epochAdmission(t, s, owner, "zero"))
	zeroSeq, err := s.AppendAnchoredAnswer(ctx, owner, "zero", assistant("done"), "", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	v, err := s.PutTaskState(ctx, "s", TaskStateWrite{Reason: taskstate.ReasonUser, JSON: json.RawMessage(`{"brief":"new"}`)})
	if err != nil {
		t.Fatal(err)
	}
	gapRow(t, s, "s", "user", ContextDelta("base", "new", owner.Epoch))
	a := epochAdmission(t, s, owner, "promote")
	a.Prefix.Route = sha("d")
	admit(t, s, a)
	usage := &protocol.Usage{PromptTokens: 41, CompletionTokens: 1, TotalTokens: 42}
	accept := func(o RunOwner, version int64) (int64, error) {
		return s.AppendAnchoredAnswer(ctx, o, a.RequestID, assistant("accepted"), "display only", usage, version)
	}
	stale := owner
	stale.Epoch++
	if _, err := accept(stale, v); !errors.Is(err, ErrRunSuperseded) {
		t.Fatalf("stale owner: %v", err)
	}
	if _, err := accept(owner, 0); !errors.Is(err, ErrTaskStateConflict) {
		t.Fatalf("stale version: %v", err)
	}
	if _, err := s.db.Exec(`CREATE TRIGGER reject_pin BEFORE UPDATE OF context_base_seq ON sessions BEGIN SELECT RAISE(ABORT,'reject'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := accept(owner, v); err == nil {
		t.Fatal("ignored epoch write failure")
	}
	if _, err := s.db.Exec(`DROP TRIGGER reject_pin`); err != nil {
		t.Fatal(err)
	}
	if e, err := s.LoadContextEpoch(ctx, owner); err != nil || e.State.Version != 0 || e.FromSeq != zeroSeq || newest(t, s, "s") != zeroSeq+1 {
		t.Fatalf("partial promotion: %+v %v", e, err)
	}
	if r, err := s.Request(ctx, a.RequestID); err != nil || r.State != RequestAdmitted || r.AnsweredSeq != nil {
		t.Fatalf("failed promotion settled request: %+v %v", r, err)
	}
	seq, err := accept(owner, v)
	if err != nil || seq != zeroSeq+2 {
		t.Fatalf("committed answer: %d %v", seq, err)
	}
	if e, err := s.LoadContextEpoch(ctx, owner); err != nil || e.Route != "" || e.FromSeq != seq || e.State.Version != v {
		t.Fatalf("a fresh anchor must not claim an inherited route: %+v %v", e, err)
	}
	row, err := s.Get(ctx, "s")
	var recorded protocol.Usage
	if err != nil || json.Unmarshal(row.Usage, &recorded) != nil || recorded.TotalTokens != usage.TotalTokens {
		t.Fatalf("promotion lost usage snapshot: %s %v", row.Usage, err)
	}
	if thoughts, err := s.DisplayThoughts(ctx, "s", 0, seq); err != nil || len(thoughts) != 1 || thoughts[seq] != "display only" {
		t.Fatalf("accepted thought: %v %v", thoughts, err)
	}
	if err := s.EachMessageFrom(ctx, "s", 0, func(m Message) error {
		if strings.Contains(string(m.JSON), "display only") {
			t.Fatal("display stream entered transcript")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	finish(t, s, "s", "completed")
	next := beginEpochRun(t, s, "s", RunStart{RunID: "second"})
	if e, err := s.LoadContextEpoch(ctx, next); err != nil || e.State.Brief != "new" || e.FromSeq != seq || e.Route != a.Prefix.Route {
		t.Fatalf("lost accepted answer's inclusive floor or wire route: %+v %v", e, err)
	}
	admit(t, s, epochAdmission(t, s, next, "fenced"))
	addFence(t, s, SourceSession, "s")
	if _, err := s.AppendAnchoredAnswer(ctx, next, "fenced", assistant("withdrawn"), "discarded", nil, v); !errors.Is(err, ErrFenced) {
		t.Fatalf("fenced promotion: %v", err)
	}
	if r, err := s.Request(ctx, "fenced"); err != nil || r.State != RequestUnknown || r.Reason != ReasonFencedAnswer || newest(t, s, "s") != seq+1 {
		t.Fatalf("fenced request settled incorrectly: %+v %v", r, err)
	}
	if e, err := s.LoadContextEpoch(ctx, next); err != nil || e.FromSeq != seq || e.State.Version != v {
		t.Fatalf("fenced response advanced epoch: %+v %v", e, err)
	}
}

func TestRecoveryNoticeCitesOnlySealedInspectorEvidence(t *testing.T) {
	ctx := context.Background()
	s, child := inspectorFixture(t)
	calls := 0
	r, err := s.InspectChild(ctx, "p", child, ChildInspectionCommand{CommandID: "inspection", RunID: "run1", RunEpoch: 1, ExecutionID: "witnessed-write"}, fixedObserver(&calls))
	if err != nil {
		t.Fatal(err)
	}
	// Inspect the sealed receipt on its owning child, independently of any new launch grant.
	conn, err := s.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Removal facts and uncertain effects belong in one bounded, body-free row.
	reserved := []string{"private input: do not project", strings.Repeat("s", 129), "read_file"}
	var expected []string
	for i := 0; i < 19; i++ {
		name := fmt.Sprintf("tool_%02d", i)
		reserved = append(reserved, name)
		if i < 16 {
			expected = append(expected, name)
		}
	}
	var start RunStart
	start.DescribeRecoveryTools(reserved, []protocol.ToolSpec{{Name: "read_file", Description: "private tool body"}})
	msg, ok, err := recoveryNotice(ctx, conn, child, start.removedTools)
	conn.Close()
	if err != nil || !ok {
		t.Fatalf("inspection projection %+v %v", msg, err)
	}
	_, body, _ := strings.Cut(msg.Content, "\n")
	var tools removedRecoveryTools
	if err := json.Unmarshal([]byte(body), &tools); err != nil || !slices.Equal(tools.Names, expected) || tools.Omitted != 5 || strings.Contains(body, "private") || strings.Contains(body, reserved[1]) {
		t.Fatalf("unsafe or incomplete tool-removal projection %q: %v", body, err)
	}
	for _, want := range []string{r.ExecutionID, r.CommandID, r.Observation, r.Decision} {
		if !strings.Contains(msg.Content, want) {
			t.Fatalf("missing %s in %s", want, msg.Content)
		}
	}
	if strings.Contains(msg.Content, r.ArgsDigest) || strings.Contains(msg.Content, r.CurrentDigest) {
		t.Fatal("notice exposed raw inspector evidence")
	}
	gapSession(t, s, "root", "running", "")
	settledFixtureRoot := execAdmission("root", "root-unknown", "root-request")
	admit(t, s, mainAdmission("root", "root-request"))
	if err := s.AdmitExecution(ctx, settledFixtureRoot); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reconcile(ctx, "root"); err != nil {
		t.Fatal(err)
	}
	row, _, err := s.BeginRun(ctx, "root", RunStart{RunID: "next"})
	if err != nil || !row.StartRecoveryNotice {
		t.Fatalf("root recovery %+v %v", row, err)
	}
	n := 0
	err = s.EachMessageFrom(ctx, "root", 0, func(m Message) error {
		var msg protocol.Message
		if err := json.Unmarshal(m.JSON, &msg); err != nil {
			return err
		}
		if msg.Origin == protocol.OriginRuntimeNotice {
			n++
			if !strings.Contains(msg.Content, "root-unknown") || strings.Contains(msg.Content, r.CommandID) {
				t.Fatal("notice did not isolate root unknowns from child evidence")
			}
			for _, bad := range []string{r.ArgsDigest, r.CurrentDigest, "files:1:", "from-model"} {
				if strings.Contains(msg.Content, bad) {
					t.Errorf("private evidence %q in notice", bad)
				}
			}
		}
		return nil
	})
	if err != nil || n != 1 {
		t.Fatalf("durable notices=%d err=%v", n, err)
	}
}
