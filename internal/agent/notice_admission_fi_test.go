package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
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
			denied := mode != "other_session_control" && mode != "unchanged_duplicate"
			var admitted string
			calls := 0
			store := fiAdmissionStore{realSQLiteAgentStore: realSQLiteAgentStore{s: s}, owner: owner, before: func(a session.RequestAdmission) {
				calls++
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
