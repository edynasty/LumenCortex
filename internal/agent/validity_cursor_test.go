package agent

import (
	"context"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/validity"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestH05ValidityRetirementFence(t *testing.T) {
	for _, tc := range []struct {
		name                               string
		read, light, retirement, admission int64
	}{
		{"no cursor", 0, 0, 8, 8},
		{"newer read cannot refresh held evidence", 11, 0, 11, 8},
		{"older read still constrains admission", 5, 0, 5, 5},
		{"trailing Light has its own cursor", 0, 3, 8, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &lightAdmissionStore{memoryStore: envStore("retirement")}
			l := Loop{Store: s, ObserveValidity: func(context.Context, string, int64) (validity.Observation, error) {
				return validity.Observation{Fence: tc.read}, nil
			}}
			w, err := window.Build(window.Input{State: protocol.Message{Role: "user", Content: "state"},
				Transcript: []window.Entry{{Seq: 0, Msg: s.messages[0]}, {Seq: 1, Msg: protocol.Message{Role: "user", Content: "next"}}}}, window.Budget{Context: 8192})
			if err != nil {
				t.Fatal(err)
			}
			r := &run{view: runView{changed: true, answered: true}}
			m := contextView("previous validity")
			r.view.append(viewKindValidity, 0, m, window.Estimate(m), []string{"v:note:n1"}, 8)
			if tc.light != 0 {
				m = contextView("earlier edit")
				r.view.append(viewKindLight, 0, m, window.Estimate(m), []string{"v:lf:fold:0"}, tc.light)
			}
			p := candidateProjection{Window: w, Mode: ModeFull, UsableInput: 8192, view: r.view.forWindow(w)}
			if err := l.observeView(t.Context(), s.state.ID, r, &p); err != nil {
				t.Fatal(err)
			}
			if len(p.view.items) != len(r.view.items)+1 {
				t.Fatalf("expected one retirement after held prefix: %+v", p.view.items)
			}
			last := p.view.items[len(p.view.items)-1]
			if last.msg.Content != retiredView || last.fence != tc.retirement || len(last.refs) != 0 {
				t.Fatalf("retirement = %+v; want cursor %d and no refs", last, tc.retirement)
			}
			messages, _ := p.view.wire(w, nil)
			model := &Model{Ref: testRef}
			mandatory, err := p.mandatoryLineage(&Options{}, model, 0, nil, session.NoticeBasis{})
			if err != nil {
				t.Fatal(err)
			}
			_, _, cause := l.admit(t.Context(), s.state.ID, 2, 0, &Options{}, model,
				session.RequestEffort{Source: "default"}, mandatory, &p, &protocol.ProviderRequest{Messages: messages})
			if cause != nil {
				t.Fatal(cause)
			}
			if cursor := s.admitted[0].ValidityFence; cursor == nil || *cursor != tc.admission {
				t.Fatalf("admitted %+v; want minimum cursor %d", s.admitted[0], tc.admission)
			}
		})
	}
}
