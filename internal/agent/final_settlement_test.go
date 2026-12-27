package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

type h07SettlementStore struct {
	*probeHistory
	afterStep func()
	planRead  func(context.Context, int64) error
	abandon   *session.ContextChange
}

func (s *h07SettlementStore) AppendStep(ctx context.Context, id string, step int64, v any) error {
	if err := s.memoryStore.AppendStep(ctx, id, step, v); err != nil {
		return err
	}
	s.afterStep()
	return nil
}

func (s *h07SettlementStore) Transcript(ctx context.Context, id string, from int64, fn func(int64, protocol.Message) error) error {
	if s.planRead != nil {
		if err := s.planRead(ctx, from); err != nil {
			return err
		}
	}
	return s.memoryStore.Transcript(ctx, id, from, fn)
}

func (s *h07SettlementStore) Update(ctx context.Context, id string, p SessionPatch) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.abandon = p.Abandon
	return s.memoryStore.Update(ctx, id, p)
}

type h07Snapshots struct {
	stuckSnapshots
	mode  string
	calls int
}

func (s *h07Snapshots) SnapshotWorkspace(ctx context.Context) repository.WorkspaceSnapshot {
	s.calls++
	switch s.mode {
	case "git timeout":
		return s.stuckSnapshots.SnapshotWorkspace(ctx)
	case "outer read fails":
		return repository.WorkspaceSnapshot{OK: true, Complete: true}
	default:
		return repository.WorkspaceSnapshot{}
	}
}

func TestH07AcceptedAnswerSurvivesAbandonmentFailure(t *testing.T) {
	for _, mode := range []string{"cancel after acceptance and git unavailable", "git timeout", "outer read fails"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				s := &h07SettlementStore{probeHistory: &probeHistory{memoryStore: newState("accepted")}}
				outer, inner := s.exchange(toolProbe, "opened"), s.exchange(toolProbe, "opened")
				s.exchange("read_file", strings.Repeat("ab ", 10000))
				// Model Start's boundary after a previous run's tool receipt.
				last := int64(len(s.messages))
				s.messages = append(s.messages, protocol.Message{Role: "user", Origin: protocol.OriginResume, Content: "continue"})
				s.marks = session.ContextState{Revision: 2, Open: []session.ContextMark{
					{Kind: "open", OpenSeq: outer, Goal: "outer"}, {Kind: "open", OpenSeq: inner, Goal: "inner"},
				}}
				readFailed := false
				s.afterStep = func() {
					if mode == "cancel after acceptance and git unavailable" {
						cancel()
					}
					s.planRead = func(ctx context.Context, from int64) error {
						if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > finishTimeout || ctx.Err() != nil {
							t.Errorf("unbounded or cancelled final planning: deadline=%v err=%v", deadline, ctx.Err())
						}
						if mode == "outer read fails" && from == outer {
							readFailed = true
							return errors.New("history unavailable")
						}
						return ctx.Err()
					}
				}
				snapshots := &h07Snapshots{mode: mode}
				p := &scriptedProvider{responses: []protocol.ProviderResponse{answerOf("done")}}
				l := Loop{Models: testModels(p), Store: s, Tools: fakeTools{}, Snapshots: snapshots}
				start := time.Now()
				got, err := l.Run(ctx, s.state.ID, Options{Session: testRef, MaxSteps: 1})
				if err != nil || got.Status != StatusCompleted || got.Final != "done" || s.state.Status != StatusCompleted || s.state.Final != "done" || len(p.seen) != 1 || len(s.messages) != int(last)+2 {
					t.Fatalf("accepted answer lost or retried: result=%+v calls=%d err=%v", got, len(p.seen), err)
				}
				if snapshots.calls == 0 || mode == "outer read fails" && !readFailed || time.Since(start) > finishTimeout {
					t.Fatalf("snapshot calls=%d readFailed=%t elapsed=%v", snapshots.calls, readFailed, time.Since(start))
				}
				if s.abandon == nil || s.abandon.Expected != 2 || len(s.abandon.Marks) != 2 {
					t.Fatalf("want only two closes: %+v", s.abandon)
				}
				for i, seq := range []int64{inner, outer} {
					m := s.abandon.Marks[i]
					if m.Kind != "close" || m.Outcome != "abandoned" || m.OpenSeq != seq || m.From != seq || m.Through != last || m.Anchor != "" || len(m.WitnessJSON) != 0 {
						t.Fatalf("bad close: %+v", m)
					}
				}
			})
		})
	}
}

func TestH07FinishRetriesOnlyAbandonmentFence(t *testing.T) {
	for _, tc := range []struct {
		name          string
		first, second error
		attempts      int
	}{
		{"fenced", session.ErrFenced, nil, 2},
		{"owner lost on retry", session.ErrFenced, session.ErrRunSuperseded, 2},
		{"owner lost", session.ErrRunSuperseded, nil, 1},
		{"mixed failure", errors.Join(session.ErrFenced, context.Canceled), nil, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &faultStore{memoryStore: newState("finish")}
			attempts := 0
			s.failUpdate = func(p SessionPatch) error {
				attempts++
				if p.Abandon != nil {
					return tc.first
				}
				return tc.second
			}
			l := Loop{Store: s}
			final := "done"
			err := l.finish(t.Context(), s.state, protocol.Usage{TotalTokens: 42}, ExitCause{Status: StatusCompleted}, &final, &session.ContextChange{Marks: []session.ContextMark{{Kind: "close", Outcome: "abandoned"}}})
			want := tc.first
			if tc.attempts == 2 {
				want = tc.second
			}
			if attempts != tc.attempts || !errors.Is(err, want) {
				t.Fatalf("attempts=%d err=%v, want %d and %v", attempts, err, tc.attempts, want)
			}
			if want == nil && (s.state.Status != StatusCompleted || s.state.Final != final || s.state.Usage.TotalTokens != 42) {
				t.Fatalf("lost terminal fields: %+v", s.state)
			}
		})
	}
}
