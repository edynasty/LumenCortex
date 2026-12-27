package agent

import (
	"fmt"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestH03FoldReclaimKeepsWholeLiveTurn(t *testing.T) {
	for _, where := range []string{"before fold", "inside fold", "turn boundary retained"} {
		t.Run(where, func(t *testing.T) {
			s := &probeHistory{memoryStore: newState("live-turn")}
			r := &run{spend: &Spend{}}
			r.appendRow(0, s.messages[0])
			exchange := func(body string) int64 {
				seq := s.exchange("read_file", body)
				r.appendAssistant(seq, s.messages[seq], testRef, protocol.NewEcho("reasoning", []byte(fmt.Sprint(seq)), 4))
				r.appendRow(seq+1, s.messages[seq+1])
				return seq
			}
			exchange("A: previously trimmed")
			boundary := int64(len(s.messages))
			if where == "turn boundary retained" {
				steer := protocol.Message{Role: "user", Origin: protocol.OriginSteer, Content: "change focus"}
				s.messages = append(s.messages, steer)
				r.appendRow(boundary, steer)
			}
			body := strings.Repeat("packed ", 7000)
			from := exchange(body)
			middle := exchange(body)
			through := exchange(body) + 1
			last := exchange("B2: live")
			// groups keeps the first group crossing the physical limit.
			start, end := from, from+1
			switch where {
			case "inside fold":
				start, end = middle, middle+1
			case "turn boundary retained":
				start, end = boundary, boundary
			}
			limit := groupPermanentTokens(r.transcript[end+1:])
			if _, err := r.groups(limit); err != nil || r.trimmed == 0 || r.transcript[0].Seq != start {
				t.Fatalf("trim fixture: start=%d want=%d err=%v", r.transcript[0].Seq, start, err)
			}
			s.marks = session.ContextState{Revision: 3, Folds: []session.ContextMark{{Kind: "fold", Revision: 3,
				OpenSeq: from, From: from, Through: through, Outcome: "refuted", Anchor: "frozen"}}}
			p := &scriptedProvider{responses: []protocol.ProviderResponse{answerOf("done")}}
			m := testModel(testRef, p)
			m.Context, m.Output = limit, 1024
			l := Loop{Store: s, Models: map[config.ModelRef]Model{testRef: m}, Health: NewHealth(nil)}
			if err := l.refreshMarks(t.Context(), s.state.ID, Options{}, r); err != nil {
				t.Fatal(err)
			}
			first := r.transcript[0].Seq
			if where == "turn boundary retained" {
				if first != 0 || r.trimmed != 0 {
					t.Fatal("a pre-turn group was not reclaimed behind the surviving boundary")
				}
			} else if first < start {
				t.Errorf("resurrected rows without live provider payloads: first=%d previous=%d", first, start)
			}
			groups, err := window.Groups(r.transcript)
			if err != nil {
				t.Fatal(err)
			}
			canonical := canonicalStepInput{SystemPrompt: "solve", State: protocol.Message{Role: "user", Content: "goal"}}
			cand := Candidate{Ref: testRef, Context: m.Context, Output: m.Output, ToolCalling: true}
			var decisions []Decision
			_, cause := l.send(t.Context(), s.state.ID, "goal", 2, Options{Session: testRef}, 0, []Candidate{cand}, r, canonical, len(groups), &protocol.Usage{}, &decisions)
			if cause != nil || len(p.seen) != 1 {
				t.Fatalf("send: cause=%v requests=%d", cause, len(p.seen))
			}
			req := p.seen[0]
			if len(s.messages) != int(last)+2 || len(req.Echo) != len(req.Messages) || string(req.Echo[len(req.Messages)-2].Data()) != fmt.Sprint(last) {
				t.Fatal("cold reload persisted a synthetic boundary or lost B2's reasoning replay")
			}
			for i, row := range req.Messages {
				if row.Origin == protocol.OriginTurn || (where != "turn boundary retained" && row.Role == "assistant" && req.Echo[i].IsZero()) {
					t.Fatalf("broken live turn at slot %d", i)
				}
			}
		})
	}
}
