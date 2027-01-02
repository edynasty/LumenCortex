package agent

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/validity"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestMoveLightZeroEvictionAndShellInvalidation(t *testing.T) {
	for _, evicted := range []bool{false, true} {
		t.Run(fmt.Sprint(evicted), func(t *testing.T) {
			s := envStore("move")
			if evicted {
				s.messages = append(s.messages, protocol.Message{Role: "assistant", Content: "old answer"}, protocol.Message{Role: "user", Content: "continue"})
				s.ts.WindowStartSeq = 2
			}
			p := &scriptedProvider{responses: []protocol.ProviderResponse{shellCall("once"), shellCall("twice"), answerOf("done")}}
			reads := 0
			loop := Loop{Store: s, Models: testModels(p), Tools: fakeTools{}, MoveLight: func(ctx context.Context, id string, in LightInput) (validity.Observation, error) {
				reads++
				if in.FirstSeq != 2 || len(in.FoldRevisions) != 0 || in.Limit <= 0 {
					t.Errorf("unexpected frontier: %+v", in)
				}
				text := "[Light] earlier file pointer"
				if reads > 1 {
					text += " [stale: file modified]"
				}
				return validity.Observation{Text: text, Refs: []string{"v:lf:fold:4"}}, nil
			}}
			if _, err := loop.Run(t.Context(), s.state.ID, Options{Session: testRef, MaxSteps: 3, Interactive: true}); err != nil {
				t.Fatal(err)
			}
			want := 0
			if evicted {
				want = 3 // both pathless shells can change the carried file cue
			}
			if reads != want || len(p.seen) != 3 {
				t.Fatalf("reads=%d, requests=%d", reads, len(p.seen))
			}
			for i, req := range p.seen {
				n := 0
				for _, msg := range req.Messages {
					if msg.Origin == protocol.OriginContextView {
						n++
					}
				}
				if n != min(want, i+1, 2) {
					t.Fatalf("step %d: got %d splices", i, n)
				}
				if evicted && i > 0 && !slices.ContainsFunc(req.Messages, func(m protocol.Message) bool { return strings.Contains(m.Content, "[stale:") }) {
					t.Fatal("pathless shell did not refresh stale evidence")
				}
			}
			for _, row := range s.messages {
				if row.Origin == protocol.OriginContextView {
					t.Fatal("persisted light")
				}
			}
		})
	}
}

func TestMoveLightChecksDurableTipBeforeTailAdmission(t *testing.T) {
	for _, tc := range []struct {
		name        string
		delta, turn bool
	}{
		{"delta", true, false},
		{"turn", false, true},
		{"delta and turn", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &epochTestStore{memoryStore: newState("light-admission")}
			s.messages = append(s.messages, protocol.Message{Role: "assistant", Content: "old answer"}, protocol.Message{Role: "user", Content: "continue"})
			s.ts = taskstate.State{Version: 7, WindowStartSeq: 2, Brief: "original"}
			p := &scriptedProvider{responses: []protocol.ProviderResponse{answerOf("done")}}
			m := testModel(testRef, p)
			s.pin = session.ContextEpoch{State: s.ts.Clone(), FromSeq: 2, Route: m.WireRouteDigest()}
			var pending int64
			if tc.delta {
				s.ts.Brief = "edited"
				s.ts.Version++
				pending++
			}
			if tc.turn {
				s.messages = append(s.messages, protocol.Message{Role: "assistant", Content: "previous model"})
				pending++
			}
			tip := int64(len(s.messages) - 1)
			reads := 0
			const cue = "[Light] earlier file pointer"
			loop := Loop{Store: s, Models: map[config.ModelRef]Model{testRef: m}, Tools: fakeTools{}, MoveLight: func(_ context.Context, _ string, in LightInput) (validity.Observation, error) {
				reads++
				if in.LastSeq != tip || int64(len(s.messages)-1) != tip {
					t.Errorf("observation tip=%d, durable=%d, expected=%d", in.LastSeq, len(s.messages)-1, tip)
					return validity.Observation{}, session.ErrValidityChanged
				}
				return validity.Observation{Text: cue, Refs: []string{"v:lf:fold:4"}}, nil
			}}
			res, err := loop.Run(t.Context(), s.state.ID, Options{Session: testRef, Interactive: true})
			if err != nil || res.Final != "done" || reads != 1 || len(p.seen) != 1 || len(s.requests) != 1 {
				t.Fatalf("reads=%d sends=%d requests=%d err=%v", reads, len(p.seen), len(s.requests), err)
			}
			env := s.requests[0]
			if *env.FirstSeq != 2 || *env.LastSeq != tip+pending || env.AnsweredSeq == nil || *env.AnsweredSeq != tip+pending+1 ||
				!slices.ContainsFunc(p.seen[0].Messages, func(m protocol.Message) bool { return m.Origin == protocol.OriginContextView && m.Content == cue }) {
				t.Fatalf("lost cue or projected tail: window=%d..%d, pending=%d", *env.FirstSeq, *env.LastSeq, pending)
			}
		})
	}
}

func TestMoveLightOnlyActualShakeAndVisibleFocus(t *testing.T) {
	r := &run{}
	r.ts.ShakeBeforeSeq = 6
	r.focusTool(3, "read_file", map[string]any{"path": "pkg/bar.go"})
	r.ts.Notes = []taskstate.Note{{ID: "n1", Cites: []taskstate.Cite{{Path: "lib/target.go", Blob: "known"}}}}
	r.ts.WorkUnits = &taskstate.WorkUnitState{ActiveID: "u1", Items: map[string]taskstate.WorkUnit{"u1": {ID: "u1", Checks: []string{"build"}}}}
	rows := []window.Entry{{Seq: 0, Msg: protocol.Message{Role: "user", Content: "go"}}}
	for _, size := range []int{5, 2000} {
		seq := int64(len(rows))
		id := fmt.Sprint(seq)
		rows = append(rows, window.Entry{Seq: seq, Msg: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call(id, "read_file", `{"path":"pkg/bar.go"}`)}}}, window.Entry{Seq: seq + 1, Msg: protocol.Message{Role: "tool", Name: "read_file", ToolCallID: id, Content: strings.Repeat("x", size)}})
	}
	reads := 0
	l := Loop{MoveLight: func(_ context.Context, _ string, in LightInput) (validity.Observation, error) {
		reads++
		if !slices.Equal(in.Shaken, []int64{4}) || !slices.Equal(in.Withheld, []int64{2}) || !slices.Contains(in.Targets, "check:build") || !slices.Contains(in.Targets, "note:n1") || !slices.Contains(in.Paths, "lib/target.go") || !slices.Contains(in.Paths, "pkg/bar.go") {
			t.Errorf("bad focus: %+v", in)
		}
		return validity.Observation{Text: "[Light] recheck", Refs: []string{"v:lf:execution:7"}}, nil
	}}
	observe := func(tx []window.Entry) {
		w, err := window.Build(window.Input{Transcript: tx}, window.Budget{Context: 32000})
		if err != nil {
			t.Fatal(err)
		}
		p := candidateProjection{UsableInput: 30000, Window: w, view: r.view.forWindow(w), StateRefs: []string{taskstate.NoteItemRef("n1")}}
		if err = l.observeLight(t.Context(), "id", r, Options{Withheld: []int64{2}}, &p); err != nil {
			t.Fatal(err)
		}
		r.view = p.view
	}
	small, _ := window.Shake(rows, 3)
	observe(small)
	if reads != 0 || r.view.tokens != 0 {
		t.Fatal("unaltered receipts counted as evicted")
	}
	shaken, _ := window.Shake(rows, 6)
	observe(shaken)
	r.ts.Version++
	observe(shaken)
	if reads != 1 {
		t.Fatalf("expected one material shake, got %d reads", reads)
	}
	r.ts.WorkUnits.ActiveID = "u2"
	r.ts.WorkUnits.Items["u2"] = taskstate.WorkUnit{ID: "u2", Checks: []string{"build"}}
	observe(shaken)
	if reads != 2 || len(r.view.items) != 1 {
		t.Fatal("active unit did not re-arm and deduplicate Light")
	}
	observe(rows)
	if reads != 2 || len(r.view.items) != 0 || r.view.tokens != 0 {
		t.Fatal("repair exposed the original receipt but left its cue in the held prefix")
	}
}

func TestMoveLightFocusOnlyVisibleNotesAndReceipts(t *testing.T) {
	r := &run{epoch: &runContextEpoch{own: []string{"own"}}}
	for _, id := range []string{"hidden", "own", "n1", "n2", "n3", "n4"} {
		r.ts.Notes = append(r.ts.Notes, taskstate.Note{ID: id, Text: strings.Repeat("line ", 110), Cites: []taskstate.Cite{{Path: id + ".go", Blob: "known"}}})
	}
	p := candidateProjection{StateRefs: taskstate.RenderBlock("goal", r.ts, nil).ItemRefs}
	for _, own := range []bool{false, true} {
		p.ReceiptNotes = own
		in, _ := r.lightInput(&p, Options{})
		if !slices.Contains(in.Paths, "n4.go") || slices.Contains(in.Paths, "hidden.go") || slices.Contains(in.Targets, "note:hidden") || slices.Contains(in.Paths, "own.go") != own {
			t.Fatalf("focus outside rendered or receipted notes: %+v", in)
		}
	}
}

func TestMoveLightNoFocusFromProposedFailedEdit(t *testing.T) {
	for _, body := range []string{`{"code":"stale","commitState":"unpublished","error":"missing"}`, "[shortened receipt]"} {
		r := &run{}
		p := candidateProjection{UsableInput: 32000, Window: window.Result{FirstSeq: 1, LastSeq: 2, Seqs: []int64{1, 2}, Messages: []protocol.Message{
			{Role: "assistant", ToolCalls: []protocol.ToolCall{call("edit", "write_file", `{"path":"proposed.go"}`)}},
			{Role: "tool", ToolCallID: "edit", Content: body},
		}}}
		l := Loop{Store: envStore("s"), MoveLight: func(_ context.Context, _ string, in LightInput) (validity.Observation, error) {
			if len(in.Paths) != 0 {
				t.Fatalf("unverified proposal seeded recall: %v", in.Paths)
			}
			return validity.Observation{}, nil
		}}
		if err := l.observeLight(t.Context(), "s", r, Options{Resumed: true}, &p); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMoveLightOwnersAndFoldRetirement(t *testing.T) {
	r := &run{spend: &Spend{}}
	got := []string{}
	valid, light := "same", "same"
	l := Loop{ObserveValidity: func(context.Context, string, int64) (validity.Observation, error) {
		got = append(got, "v")
		return validity.Observation{Text: valid, Refs: []string{"v:note:n1"}}, nil
	}, MoveLight: func(_ context.Context, _ string, in LightInput) (validity.Observation, error) {
		got = append(got, "l")
		return validity.Observation{Text: light, Refs: []string{"v:lf:fold:1"}}, nil
	}}
	p := candidateProjection{UsableInput: 32000, Window: window.Result{FirstSeq: 1, LastSeq: 1, Messages: []protocol.Message{{Role: "user", Content: "go"}}, Seqs: []int64{1}}}
	observe := func() {
		p.view = r.view.forWindow(p.Window)
		p.view.changed = true
		r.focusTool(p.Window.LastSeq, "write_file", map[string]any{"path": "pkg/bar.go"})
		if err := l.observeView(t.Context(), "s", r, &p); err != nil {
			t.Fatal(err)
		}
		if err := l.observeLight(t.Context(), "s", r, Options{}, &p); err != nil {
			t.Fatal(err)
		}
		if p.view.tokens > ViewCap(p.UsableInput) || p.view.lightTokens > LightCap(p.UsableInput) || !p.fitsView(r, Options{}, Model{}) {
			t.Fatal("quota exceeded")
		}
		r.view = p.view
		p.Window.LastSeq++
		p.Window.Seqs = append(p.Window.Seqs, p.Window.LastSeq)
		p.Window.Messages = append(p.Window.Messages, protocol.Message{Role: "user", Content: "next"})
	}
	observe()
	if len(r.view.items) != 2 || !strings.HasPrefix(r.view.items[0].anchor, "v:after:1:") || !strings.HasPrefix(r.view.items[1].anchor, "v:light:1:") {
		t.Fatal("owners collided on identical content")
	}
	r.view.revisedNote("n1")
	if !r.view.changed {
		t.Fatal("trailing Light hid a cited note")
	}
	light = "second"
	observe()
	valid = "correction"
	observe()
	if !slices.Equal(got, []string{"v", "l", "v", "l", "v", "l"}) || len(r.view.items) != 4 || r.view.items[2].kind != viewKindLight || r.view.items[3].kind != viewKindValidity {
		t.Fatalf("owner dedup: %v/%d", got, len(r.view.items))
	}
	light = strings.Repeat("over ", 1000)
	observe()
	if !r.view.sealed[viewKindLight] || r.view.sealed[viewKindValidity] || r.view.items[4].msg.Content != retiredLight {
		t.Fatal("Light quota sealed the wrong owner")
	}
	valid = "critical correction"
	observe()
	if r.view.items[5].msg.Content != valid || r.view.items[5].after != 5 || len(got) != 9 {
		t.Fatal("Light starved correction or polled after retirement")
	}
	// Fold the last light and validity anchors. Older observations are not
	// automatically promoted and the answered slice remains immutable.
	w := window.Result{FirstSeq: 1, LastSeq: 6, Seqs: []int64{1, 2, 3, 4, 6}}
	kept := r.view.forWindow(w)
	if len(kept.items) != 4 || !kept.changed || kept.sealed[viewKindLight] || len(r.view.items) != 6 || !r.view.sealed[viewKindLight] {
		t.Fatalf("bad fold retirement: %+v", kept)
	}
	if kept.lightTokens != window.Estimate(contextView("same"))+window.Estimate(contextView("second")) || kept.validityTokens() != window.Estimate(contextView("same"))+window.Estimate(contextView("correction")) {
		t.Fatal("wrong owner debit")
	}
	if reset := kept.forWindow(window.Result{FirstSeq: 6}); reset.tokens != 0 || reset.lightTokens != 0 || len(reset.items) != 0 {
		t.Fatal("cut retained views")
	}
}

func TestMoveLightValiditySealAndLatestPriority(t *testing.T) {
	for _, tc := range []struct{ u, v, l int }{{8000, 1536, 80}, {32000, 1536, 320}, {200000, 4000, 2000}, {1000000, 20000, 2048}} {
		if ViewCap(tc.u) != tc.v || LightCap(tc.u) != tc.l {
			t.Fatal("wrong local quota")
		}
	}
	r := &run{spend: &Spend{}}
	p := candidateProjection{UsableInput: 8000, Window: window.Result{FirstSeq: 1, LastSeq: 1, Seqs: []int64{1}, Messages: []protocol.Message{{Role: "user", Content: "held"}}}}
	p.view.changed = true
	l := Loop{ObserveValidity: func(context.Context, string, int64) (validity.Observation, error) {
		return validity.Observation{Text: strings.Repeat("over ", 4000)}, nil
	}, MoveLight: func(context.Context, string, LightInput) (validity.Observation, error) {
		return validity.Observation{Text: "cue", Refs: []string{"v:lf:fold:2"}}, nil
	}}
	if err := l.observeView(t.Context(), "s", r, &p); err != nil {
		t.Fatal(err)
	}
	if err := l.observeLight(t.Context(), "s", r, Options{}, &p); err != nil {
		t.Fatal(err)
	}
	if !p.view.sealed[viewKindValidity] || p.view.sealed[viewKindLight] || len(p.view.items) != 1 || p.view.items[0].msg.Content != "cue" {
		t.Fatal("validity retirement barred independent cue")
	}
	v := runView{}
	for _, s := range []struct {
		k     viewKind
		after int64
		text  string
	}{{viewKindValidity, 0, "old"}, {viewKindValidity, 1, "must correct"}, {viewKindLight, 1, "low priority"}} {
		m := contextView(s.text)
		v.append(s.k, s.after, m, window.Estimate(m), nil, 0)
	}
	for _, limit := range []string{"room", "maxAfter"} {
		p.view = runView{}
		p.Window.Tokens = p.UsableInput - window.Estimate(contextView("must correct"))
		if limit == "maxAfter" {
			p.Window.Tokens = 100
			p.maintenance.maxAfter = 100 + window.Estimate(contextView("must correct"))
		}
		p.tryLatest(v, r, Options{}, Model{})
		if len(p.view.items) != 1 || p.view.items[0].msg.Content != "must correct" || p.view.lightTokens != 0 {
			t.Fatalf("%s: trailing cue displaced validity", limit)
		}
	}
}

type lightAdmissionStore struct {
	*memoryStore
	admitted    []session.RequestAdmission
	rejectLight bool
}

func (s *lightAdmissionStore) AdmitRequest(ctx context.Context, a session.RequestAdmission) (session.RequestEnvelope, error) {
	s.admitted = append(s.admitted, a)
	if s.rejectLight && slices.ContainsFunc(a.Refs, func(ref string) bool { return strings.HasPrefix(ref, "v:light:") }) {
		return session.RequestEnvelope{}, session.ErrValidityChanged
	}
	return s.memoryStore.AdmitRequest(ctx, a)
}

func TestMoveLightAdmissionAndPriority(t *testing.T) {
	for _, mode := range []string{"minimum cursor", "refs", "edges", "fence", "budget", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			s := &lightAdmissionStore{memoryStore: envStore("authority"), rejectLight: mode == "fence"}
			s.messages = append(s.messages, protocol.Message{Role: "user", Origin: protocol.OriginRuntimeNotice, Content: "notice"})
			s.ts.WindowStartSeq = 1
			provider := &scriptedProvider{responses: []protocol.ProviderResponse{answerOf("done")}}
			validReads, lightReads := 0, 0
			correction := validity.Observation{Text: "important", Refs: []string{"v:note:n1"}, Fence: 8}
			loop := Loop{Store: s, Models: testModels(provider), Tools: fakeTools{}, ObserveValidity: func(context.Context, string, int64) (validity.Observation, error) {
				validReads++
				return correction, nil
			}, MoveLight: func(_ context.Context, _ string, in LightInput) (validity.Observation, error) {
				lightReads++
				o := validity.Observation{Text: "[Light] earlier", Refs: []string{"v:lf:fold:9"}, Fence: 3}
				switch mode {
				case "refs":
					for i := range session.MaxEnvelopeRefs {
						o.Refs = append(o.Refs, fmt.Sprintf("v:lf:fold:%d", i+10))
					}
				case "edges":
					for i := range session.MaxEdgesPerCommit + 1 {
						o.Refs = append(o.Refs, fmt.Sprintf("v:session:child%d@1", i))
					}
				case "timeout":
					return validity.Observation{}, context.DeadlineExceeded
				}
				return o, nil
			}}
			opts := Options{Session: testRef, MaxSteps: 1, Resumed: true, Interactive: true}
			if mode == "budget" {
				// Admit exactly the validity-only request, including its output reserve.
				opts.MaxTokens = 3900
				opts.SystemPrompt = "brief"
				control := envStore("authority")
				control.messages, control.ts = slices.Clone(s.messages), s.ts.Clone()
				bare := Loop{Store: control, Models: testModels(&scriptedProvider{responses: []protocol.ProviderResponse{answerOf("done")}}), Tools: fakeTools{}, ObserveValidity: func(context.Context, string, int64) (validity.Observation, error) {
					return correction, nil
				}}
				if _, err := bare.Run(t.Context(), control.state.ID, opts); err != nil {
					t.Fatal(err)
				}
				step := control.steps[1].(stepRecord)
				opts.Budget.TokenBudget = int64(step.Window.Tokens + step.ContextBudget.OutputReserve)
			}
			if _, err := loop.Run(t.Context(), s.state.ID, opts); err != nil {
				t.Fatal(err)
			}
			if len(provider.seen) != 1 || len(s.requests) != 1 || validReads != 1 || lightReads != 1 {
				t.Fatalf("attempts=%d rows=%d validity=%d light=%d", len(provider.seen), len(s.requests), validReads, lightReads)
			}
			a := s.admitted[len(s.admitted)-1]
			if !slices.Contains(a.Refs, "v:note:n1") || len(a.Notices.Visible) != 1 || a.Notices.Visible[0].Seq != 1 || len(a.Refs) > session.MaxEnvelopeRefs {
				t.Fatalf("validity or physical notice displaced: %v", a.Refs)
			}
			want := int64(8)
			n := 1
			if mode == "minimum cursor" {
				want = 3
				n = 2
			}
			if a.ValidityFence == nil || *a.ValidityFence != want || len(a.Prefix.View) != n*session.PrefixViewDigestBytes || slices.Contains(a.Refs, "v:lf:fold:9") != (n == 2) {
				t.Fatalf("wrong cursor or splice identity: %+v", a)
			}
			if mode == "fence" && (len(s.admitted) != 2 || *s.admitted[0].ValidityFence != 3) {
				t.Fatal("missing validity-only admission retry")
			}
			msgs := provider.seen[0].Messages
			if msgs[len(msgs)-n].Content != "important" || n == 2 && msgs[len(msgs)-1].Content != "[Light] earlier" {
				t.Fatal("wire does not match admitted priority")
			}
		})
	}
}

func TestMoveLightShedCarriedSpliceRepricesEcho(t *testing.T) {
	store := &lightAdmissionStore{memoryStore: envStore("held-light")}
	store.ts.WindowStartSeq = 1
	store.messages = append(store.messages, protocol.Message{Role: "user", Content: "continue"})
	p := &funcProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if n == 1 {
			if req.Messages[len(req.Messages)-1].Content != "[Light] old" {
				t.Fatal("missing initial light")
			}
			store.rejectLight = true
			return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call("call", "apply_patch", `{"patches":[{"path":"pkg/bar.go"}]}`)}}, Echo: protocol.NewEcho("test", []byte("bound"), 10).BoundToPrefix()}, nil
		}
		if !slices.ContainsFunc(req.Messages, func(m protocol.Message) bool { return m.Content == "correction2" }) || slices.ContainsFunc(req.Messages, func(m protocol.Message) bool { return strings.HasPrefix(m.Content, "[Light]") }) || len(req.Echo) != 0 {
			t.Error("stale echo, stale Light, or lost correction on repriced request")
		}
		return answerOf("done"), nil
	}}
	n := 0
	loop := Loop{Store: store, Models: map[config.ModelRef]Model{testRef: testModel(testRef, p)}, Tools: fakeTools{}, ObserveValidity: func(context.Context, string, int64) (validity.Observation, error) {
		n++
		return validity.Observation{Text: fmt.Sprint("correction", n), Watch: true}, nil
	}, MoveLight: func(context.Context, string, LightInput) (validity.Observation, error) {
		return validity.Observation{Text: "[Light] old", Refs: []string{"v:lf:fold:8"}}, nil
	}}
	if _, err := loop.Run(t.Context(), store.state.ID, Options{Session: testRef, MaxSteps: 2, Resumed: true, Interactive: true}); err != nil {
		t.Fatal(err)
	}
	if n != 2 || len(store.requests) != 2 || len(store.admitted) != 3 || *store.requests[1].FirstSeq != 1 {
		t.Fatalf("dispatched or polled again: reads=%d requests=%d admissions=%d", n, len(store.requests), len(store.admitted))
	}
}
