package agent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

// Withdraw a candidate between reading the pending list and activating it.
type pressureRaceHistory struct {
	*probeHistory
	refusal error
	calls   int
}

func (s *pressureRaceHistory) AppendContextMarks(ctx context.Context, owner session.RunOwner, c session.ContextChange) error {
	s.calls++
	if s.calls == 1 {
		s.marks.Pending = s.marks.Pending[1:]
		return s.refusal
	}
	return s.probeHistory.AppendContextMarks(ctx, owner, c)
}

func TestH09ActivateOnlyStillSafeCandidates(t *testing.T) {
	for _, consumer := range []bool{false, true} {
		s := &pressureRaceHistory{probeHistory: &probeHistory{memoryStore: newState("pressure")}, refusal: session.ErrFoldFenced}
		if consumer {
			s.refusal = session.ErrFenced
		}
		for i, anchor := range []string{"withdrawn", "safe"} {
			seq := s.exchange("read_file", strings.Repeat("hi ", 18000))
			s.marks.Pending = append(s.marks.Pending, session.ContextMark{Kind: "candidate", Revision: int64(i + 1),
				OpenSeq: seq, From: seq, Through: seq + 1, Outcome: "confirmed", Anchor: anchor})
		}
		s.exchange(toolProbe, "closed")
		s.marks.Revision = 2
		cand, m := epochModel(64000)
		l := Loop{Store: s, Models: map[config.ModelRef]Model{epochRef: m}}
		r := &run{}
		if err := r.load(t.Context(), s, s.state.ID, nil, cand.Context); err != nil {
			t.Fatal(err)
		}
		canonical := canonicalStepInput{State: protocol.Message{Role: "user", Content: "goal"}}
		groups := 4
		err := l.activateConfirmed(t.Context(), s.state.ID, "goal", r, Options{Compaction: config.Compaction{ThresholdPercent: 40}}, cand, m, &canonical, noRepair, -1, &groups)
		if consumer {
			if !errors.Is(err, session.ErrFenced) || s.calls != 1 || len(s.marks.Folds) != 0 {
				t.Fatalf("consumer fence ignored: err=%v activations=%d", err, s.calls)
			}
		} else if err != nil || s.calls != 2 || len(r.marks.Pending) != 0 || len(r.marks.Folds) != 1 || r.marks.Folds[0].Anchor != "safe" || r.transcript[1].Through != 0 {
			t.Fatalf("failed to isolate unsafe candidate: err=%v calls=%d marks=%+v", err, s.calls, r.marks)
		}
	}
}
