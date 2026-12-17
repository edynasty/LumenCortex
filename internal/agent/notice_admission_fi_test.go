package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/protocol"
)

type fiAdmissionStore struct {
	realSQLiteAgentStore
	owner  session.RunOwner
	before func(session.RequestAdmission)
}

func (s fiAdmissionStore) AppendTaskNotices(ctx context.Context, _ string) ([]session.RuntimeRow, session.NoticeBasis, error) {
	return s.s.AppendTaskNotices(ctx, s.owner)
}
func (s fiAdmissionStore) AdmitRequest(ctx context.Context, a session.RequestAdmission) (session.RequestEnvelope, error) {
	s.before(a)
	return s.s.AdmitRequest(ctx, a)
}

// The second writer acts after the actual candidate window has been formed, before the
// envelope's BEGIN IMMEDIATE. No provider gets a request that failed this comparison.
func TestNoticeAdmissionProjectionFI(t *testing.T) {
	for _, mode := range []string{"changed_body_same_id", "terminal_after_projection", "job_after_projection", "same_run_id_new_epoch", "other_session_control", "unchanged_duplicate"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			dir := filepath.Join(t.TempDir(), "state")
			s, err := session.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			peer, err := session.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			for _, id := range []string{"parent", "other", "first", "later"} {
				if err := s.Create(ctx, session.Session{ID: id, Goal: "notice test", Status: "created"}); err != nil {
					t.Fatal(err)
				}
			}
			for _, child := range []string{"first", "later"} {
				parent := "parent"
				if mode == "other_session_control" && child == "later" {
					parent = "other"
				}
				if err := s.AddRelation(ctx, session.Relation{ParentSessionID: parent, ChildSessionID: child, Kind: "subagent"}); err != nil {
					t.Fatal(err)
				}
			}
			status := "completed"
			if err := s.Update(ctx, "first", session.Patch{Status: &status}); err != nil {
				t.Fatal(err)
			}
			v, _, err := s.BeginRun(ctx, "parent", session.RunStart{RunID: "run", Input: &protocol.Message{Role: "user", Content: "read notices"}})
			if err != nil {
				t.Fatal(err)
			}
			owner := session.RunOwner{SessionID: "parent", RunID: "run", Epoch: v.RunEpoch}
			if mode == "job_after_projection" {
				job := session.Job{ID: "owned-job", Source: session.JobSourceAgent, SessionID: "parent", RunID: owner.RunID, Workspace: dir, Command: "true", State: session.JobRunning, RunnerID: "notice-fi", RunnerPID: 1, CreatedAt: time.Now()}
				if err := s.InsertJob(ctx, job, 0, 0); err != nil {
					t.Fatal(err)
				}
			}
			advance := mode == "terminal_after_projection" || mode == "job_after_projection"
			denied := !advance && mode != "other_session_control" && mode != "unchanged_duplicate"
			var admitted, secondAttemptID string
			calls := 0
			store := fiAdmissionStore{realSQLiteAgentStore: realSQLiteAgentStore{s: s}, owner: owner, before: func(a session.RequestAdmission) {
				calls++
				if advance && calls > 1 {
					if calls > 2 {
						t.Fatal("unexpected extra readmission")
					}
					secondAttemptID = a.RequestID
					return
				}
				if calls > 1 {
					if mode != "unchanged_duplicate" {
						t.Fatal("unexpected extra admission")
					}
					return
				}
				admitted = a.RequestID
				switch mode {
				case "changed_body_same_id":
					db, err := sql.Open("sqlite3", peer.Path())
					if err != nil {
						t.Fatal(err)
					}
					defer db.Close()
					res, err := db.Exec(`UPDATE session_messages SET json=json_set(json,'$.content',replace(json->>'$.content','Recorded terminal transition','changed after projection')) WHERE session_id='parent' AND json->>'$.origin'='runtime_notice'`)
					if err != nil {
						t.Fatal(err)
					}
					if n, _ := res.RowsAffected(); n != 1 {
						t.Fatalf("changed %d notices", n)
					}
				case "terminal_after_projection", "other_session_control":
					if err := peer.Update(ctx, "later", session.Patch{Status: &status}); err != nil {
						t.Fatal(err)
					}
				case "job_after_projection":
					if moved, err := peer.UpdateJob(ctx, "owned-job", session.JobRunning, session.JobChange{State: session.JobCompleted}); err != nil || !moved {
						t.Fatalf("job did not terminate: %v, %v", moved, err)
					}
				case "same_run_id_new_epoch":
					interrupted := "interrupted"
					if err := peer.Update(ctx, "parent", session.Patch{Status: &interrupted, Owner: &owner}); err != nil {
						t.Fatal(err)
					}
					next, _, err := peer.BeginRun(ctx, "parent", session.RunStart{RunID: "run"})
					if err != nil || next.RunEpoch <= owner.Epoch {
						t.Fatalf("ABA not reached: %+v %v", next, err)
					}
				}
			}}
			responses := []protocol.ProviderResponse{answerOf("done")}
			max := 1
			if mode == "unchanged_duplicate" {
				responses = []protocol.ProviderResponse{{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call("c", "bash", `{"command":"ok"}`)}}, FinishReason: "tool_calls"}, answerOf("done")}
				max = 2
			}
			provider := &scriptedProvider{responses: responses}
			loop := Loop{Models: testModels(provider), Tools: fakeTools{}, Store: store}
			res, runErr := loop.Run(ctx, "parent", Options{Session: testRef, RunID: "run", RecoveryOwner: owner, Interactive: true, MaxSteps: max})
			if calls == 0 {
				t.Fatalf("did not reach admission: %+v", res)
			}
			marks, err := peer.TaskNotifications(ctx, "parent")
			if err != nil || len(marks) == 0 {
				t.Fatal(marks, err)
			}
			if advance {
				firstAttemptID := admitted
				if calls != 2 || firstAttemptID == secondAttemptID || runErr != nil || res.Usage.Requests != 1 || len(provider.seen) != 1 {
					t.Fatalf("calls=%d IDs=%q/%q requests=%d sends=%d err=%v", calls, firstAttemptID, secondAttemptID, res.Usage.Requests, len(provider.seen), runErr)
				}
				checkNoticeRollback(t, peer, []string{firstAttemptID})
				checkNoticeDelivery(t, peer, secondAttemptID, provider.seen[0].Messages, 2)
				return
			}
			env, err := peer.Request(ctx, admitted)
			if denied {
				want := session.ErrTaskStateConflict
				if mode == "same_run_id_new_epoch" {
					want = session.ErrRunSuperseded
				}
				if !errors.Is(runErr, want) {
					t.Fatalf("wrong refusal: got %v want %v", runErr, want)
				}
				if !errors.Is(err, session.ErrRequestNotFound) || len(provider.seen) != 0 || marks[0].AckRequestID != "" {
					t.Fatalf("stale projection committed: sends=%d ack=%q envelope=%s lookup=%v", len(provider.seen), marks[0].AckRequestID, env.State, err)
				}
				return
			}
			if runErr != nil {
				t.Fatal(runErr)
			}
			if err != nil || env.State != session.RequestAnswered || len(provider.seen) != max || marks[0].AckRequestID != admitted || marks[0].Disposition != "" {
				t.Fatalf("valid admission: sends=%d first=%s marks=%+v err=%v", len(provider.seen), admitted, marks, err)
			}
			wire, err := json.Marshal(provider.seen[0].Messages)
			if err != nil || !strings.Contains(string(wire), marks[0].NotificationID) {
				t.Fatalf("wire lacked acknowledged notice: %s %v", wire, err)
			}
		})
	}
}

func checkNoticeRollback(t *testing.T, peer *session.Store, ids []string) {
	t.Helper()
	seen := make(map[string]bool)
	for _, id := range ids {
		if id == "" || seen[id] {
			t.Fatalf("invalid or repeated admission ID: %q", id)
		}
		seen[id] = true
		if _, err := peer.Request(context.Background(), id); !errors.Is(err, session.ErrRequestNotFound) {
			t.Fatalf("stale envelope %s visible: %v", id, err)
		}
	}
}

func checkNoticeDelivery(t *testing.T, peer *session.Store, id string, messages []protocol.Message, count int) {
	t.Helper()
	ctx := context.Background()
	env, err := peer.Request(ctx, id)
	if err != nil || env.State != session.RequestAnswered {
		t.Fatalf("final envelope %s: %s %v", id, env.State, err)
	}
	marks, err := peer.TaskNotifications(ctx, "parent")
	if err != nil || len(marks) != count {
		t.Fatalf("marks=%+v err=%v", marks, err)
	}
	wire, err := json.Marshal(messages)
	if err != nil {
		t.Fatal(err)
	}
	for _, mark := range marks {
		if mark.NotificationID == "" || !strings.Contains(string(wire), mark.NotificationID) || mark.AckRequestID != id || mark.Disposition != "" {
			t.Fatalf("wire/ACK mismatch for %s: %+v", id, mark)
		}
	}
}

// One real hook registration lets the audit stream count actual calls, not previews.
type noticeCompactHook struct{}

func (noticeCompactHook) ID() string   { return "notice-compact" }
func (noticeCompactHook) Version() int { return 1 }
func (noticeCompactHook) Events() []verify.Event {
	return []verify.Event{verify.EventBeforeCompact, verify.EventAfterCompact}
}
func (noticeCompactHook) Priority() int                 { return 0 }
func (noticeCompactHook) Timeout() time.Duration        { return 0 }
func (noticeCompactHook) FailPolicy() verify.FailPolicy { return verify.FailClosed }
func (noticeCompactHook) MutableArgs() bool             { return false }
func (noticeCompactHook) Safety() bool                  { return false }
func (noticeCompactHook) Run(context.Context, verify.Request) (verify.Result, error) {
	return verify.Result{Decision: verify.DecisionContinue}, nil
}

type stalledNoticeStore struct {
	fiAdmissionStore
	stale *session.NoticeBasis
}

func (s *stalledNoticeStore) AppendTaskNotices(ctx context.Context, id string) ([]session.RuntimeRow, session.NoticeBasis, error) {
	if s.stale != nil {
		return nil, *s.stale, nil
	}
	return s.fiAdmissionStore.AppendTaskNotices(ctx, id)
}

func TestNoticeAdmissionBoundariesFI(t *testing.T) {
	for _, tc := range []struct {
		mode              string
		injections, calls int
	}{
		{"cascade", 3, 4},
		{"deleted_with_append", 1, 1},
		{"changed_with_append", 1, 1},
		{"exhausted", 17, 17},
		{"stalled", 1, 1},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			ctx := context.Background()
			dir := filepath.Join(t.TempDir(), "state")
			open := func() *session.Store {
				s, err := session.Open(dir)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { s.Close() })
				return s
			}
			s, peer := open(), open()
			if err := s.Create(ctx, session.Session{ID: "parent", Goal: "notice FI", Status: "created"}); err != nil {
				t.Fatal(err)
			}
			input := "read notices"
			if tc.mode == "cascade" {
				// An old group fits the transcript cap but not the projection budget.
				input = strings.Repeat("x", 41400)
			}
			v, _, err := s.BeginRun(ctx, "parent", session.RunStart{RunID: "run", Input: &protocol.Message{Role: "user", Content: input}})
			if err != nil {
				t.Fatal(err)
			}
			owner := session.RunOwner{SessionID: "parent", RunID: "run", Epoch: v.RunEpoch}
			finish := func(i int) {
				t.Helper()
				id := fmt.Sprintf("notice-job-%d", i)
				job := session.Job{ID: id, Source: session.JobSourceAgent, SessionID: "parent", RunID: "run", Workspace: dir, Command: "true", State: session.JobRunning, RunnerID: "notice-fi", RunnerPID: 1, CreatedAt: time.Now()}
				if err := peer.InsertJob(ctx, job, 0, 0); err != nil {
					t.Fatal(err)
				}
				if ok, err := peer.UpdateJob(ctx, id, session.JobRunning, session.JobChange{State: session.JobCompleted}); err != nil || !ok {
					t.Fatalf("terminal %s: %v %v", id, ok, err)
				}
			}
			finish(0)
			var steps []json.RawMessage
			adapter := realSQLiteAgentStore{s: s, steps: &steps}
			if tc.mode == "cascade" {
				// Leave an assistant with no matching producer after the first notice:
				// TurnBoundary must write a turn before the initial admission.
				if rows, _, err := s.AppendTaskNotices(ctx, owner); err != nil || len(rows) != 1 {
					t.Fatalf("initial notice: %d %v", len(rows), err)
				}
				if _, _, err := adapter.AppendMessage(ctx, "parent", protocol.Message{Role: "assistant", Content: "previous model"}, nil); err != nil {
					t.Fatal(err)
				}
			}
			var ids []string
			store := &stalledNoticeStore{fiAdmissionStore: fiAdmissionStore{realSQLiteAgentStore: adapter, owner: owner}}
			store.before = func(a session.RequestAdmission) {
				ids = append(ids, a.RequestID)
				if len(ids) > tc.calls {
					t.Fatal("excess admission")
				}
				if len(ids) > tc.injections {
					return
				}
				if a.Notices.TerminalID == "" || len(a.Notices.Visible) == 0 {
					t.Fatal("missing projected mark")
				}
				finish(len(ids))
				switch tc.mode {
				case "deleted_with_append", "changed_with_append":
					db, err := sql.Open("sqlite3", peer.Path())
					if err != nil {
						t.Fatal(err)
					}
					defer db.Close()
					var out sql.Result
					if tc.mode == "deleted_with_append" {
						out, err = db.Exec(`DELETE FROM task_state_inbox WHERE notification_id=?`, a.Notices.TerminalID)
					} else {
						out, err = db.Exec(`UPDATE session_messages SET json=json_set(json,'$.content','changed') WHERE session_id='parent' AND seq=?`, a.Notices.Visible[0].Seq)
					}
					if err != nil {
						t.Fatal(err)
					}
					if n, err := out.RowsAffected(); err != nil || n != 1 {
						t.Fatalf("mutated %d rows: %v", n, err)
					}
				case "stalled":
					store.stale = &a.Notices
				}
			}
			provider := &scriptedProvider{responses: []protocol.ProviderResponse{answerOf("done")}}
			models := testModels(provider)
			m := models[testRef]
			m.Context, m.Output = 16384, 2048
			models[testRef] = m
			hooks, err := verify.NewRegistry(verify.Version)
			if err != nil {
				t.Fatal(err)
			}
			if err := hooks.Register(noticeCompactHook{}); err != nil {
				t.Fatal(err)
			}
			var events eventLog
			loop := Loop{Models: models, Tools: fakeTools{}, Store: store, Emit: events.emit, Hooks: hooks}
			res, runErr := loop.Run(ctx, "parent", Options{Session: testRef, RunID: "run", RecoveryOwner: owner, Interactive: true, MaxSteps: 1})
			if len(ids) != tc.calls {
				t.Fatalf("calls=%d, want %d: %v", len(ids), tc.calls, runErr)
			}
			if tc.mode != "cascade" {
				if !errors.Is(runErr, session.ErrTaskStateConflict) || len(provider.seen) != 0 || res.Usage.Requests != 0 || len(events.of("llm.request")) != 0 {
					t.Fatalf("requests=%d sends=%d err=%v", res.Usage.Requests, len(provider.seen), runErr)
				}
				checkNoticeRollback(t, peer, ids)
				marks, err := peer.TaskNotifications(ctx, "parent")
				if err != nil || len(marks) == 0 {
					t.Fatalf("missing marks: %v", err)
				}
				for _, mark := range marks {
					if mark.AckRequestID != "" {
						t.Fatalf("partial ACK: %+v", mark)
					}
				}
				return
			}
			if runErr != nil || len(provider.seen) != 1 || res.Usage.Requests != 1 || len(events.of("llm.request")) != 1 {
				t.Fatalf("requests=%d sends=%d err=%v", res.Usage.Requests, len(provider.seen), runErr)
			}
			checkNoticeRollback(t, peer, ids[:3])
			checkNoticeDelivery(t, peer, ids[3], provider.seen[0].Messages, 4)
			checkNoticeSideEffects(t, peer, &events, steps, ids[3])
		})
	}
}

func checkNoticeSideEffects(t *testing.T, peer *session.Store, events *eventLog, steps []json.RawMessage, id string) {
	t.Helper()
	turns, emitted := 0, 0
	reader := realSQLiteAgentStore{s: peer}
	if err := reader.Transcript(context.Background(), "parent", 0, func(_ int64, m protocol.Message) error {
		if m.Origin == protocol.OriginTurn {
			turns++
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, data := range events.of("session.message") {
		if data["origin"] == protocol.OriginTurn {
			emitted++
		}
	}
	if turns != 1 || emitted != 1 {
		t.Fatalf("turns: persisted=%d emitted=%d", turns, emitted)
	}
	for _, event := range (noticeCompactHook{}).Events() {
		if n := len(events.of("hook." + string(event))); n != 1 {
			t.Fatalf("%s calls=%d", event, n)
		}
	}
	if len(steps) != 1 {
		t.Fatalf("steps=%d", len(steps))
	}
	var step stepRecord
	if err := json.Unmarshal(steps[0], &step); err != nil {
		t.Fatal(err)
	}
	if step.Projection == nil || step.Projection.RequestID != id {
		t.Fatal("step did not retain final projection")
	}
	counts := make(map[string]int)
	for _, d := range step.Decisions {
		counts[d.Rule]++
		if d.Kind == DecisionEffort {
			counts[DecisionEffort]++
		}
		if err := ReplayDecision(d); err != nil {
			t.Fatal(err)
		}
	}
	for _, rule := range []string{RuleTurnBoundary, RuleWindowPrefix, RuleWindowDropped, DecisionEffort} {
		if counts[rule] != 1 {
			t.Fatalf("decision %s: counts=%v", rule, counts)
		}
	}
}
