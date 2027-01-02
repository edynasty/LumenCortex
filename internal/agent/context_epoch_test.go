package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

const epochRef config.ModelRef = "test/epoch"

func epochModel(size int) (Candidate, Model) {
	return Candidate{Ref: epochRef, Context: size, Output: 1000, ToolCalling: true}, Model{Ref: epochRef, Context: size, Output: 1000, ToolCalling: true}
}

type epochTestStore struct {
	*memoryStore
	pin session.ContextEpoch
}

func (s *epochTestStore) LoadContextEpoch(context.Context, string) (session.ContextEpoch, error) {
	return s.pin, nil
}

func (s *epochTestStore) AppendAnchoredAnswer(ctx context.Context, id, request string, m protocol.Message, display string, usage *protocol.Usage, v int64) (int64, error) {
	if v != s.ts.Version {
		return 0, session.ErrTaskStateConflict
	}
	seq, err := s.AppendAnswered(ctx, id, request, m, display, usage)
	if err == nil {
		s.pin = session.ContextEpoch{State: s.ts.Clone(), FromSeq: seq}
	}
	return seq, err
}

// Once the window loses the first note receipt, the new head must survive
// both another note and a host edit. Test the messages the provider sees,
// including a prefix-bound Echo, not just the reported cache policy.
func TestAnsweredWindowCutRestartsStableState(t *testing.T) {
	store := &epochTestStore{memoryStore: newState("cache-window")}
	const initial = "initial checkpoint"
	const next = "later checkpoint"
	brief := "change the acceptance criterion"
	var cut int
	var base []protocol.Message
	var head string
	p := &funcProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if n == 1 {
			return toolStep(call("a", toolNoteWrite, `{"text":"initial checkpoint"}`)), nil
		}
		if cut == 0 {
			head = taskBlock(req)
			if !strings.Contains(head, initial) {
				return toolStep(call(fmt.Sprint(n), "read_file", `{"path":"f"}`)), nil
			}
			if slices.ContainsFunc(req.Messages, func(m protocol.Message) bool { return m.ToolCallID == "a" }) {
				t.Fatal("expected a cut past the first receipt")
			}
			cut, base = n, req.Messages
			answer := toolStep(call("b", toolNoteWrite, `{"text":"later checkpoint"}`))
			answer.Echo = protocol.NewEcho("opaque", []byte("bound"), 8).BoundToPrefix()
			return answer, nil
		}
		if len(req.Messages) <= len(base) || !reflect.DeepEqual(req.Messages[:len(base)], base) {
			t.Fatalf("step %d rewrote the post-cut head or history", n)
		}
		if !slices.ContainsFunc(req.Echo, func(e protocol.Echo) bool { return string(e.Data()) == "bound" }) {
			t.Fatal("lost the echo of the unchanged post-cut prefix")
		}
		if n == cut+1 {
			if !slices.ContainsFunc(req.Messages[len(base):], func(m protocol.Message) bool {
				return m.ToolCallID == "b" && strings.Contains(m.Content, next)
			}) {
				t.Fatal("new note was not visible in the appended receipt")
			}
			base = req.Messages
			store.queue(taskstate.Edit{Brief: &brief})
			return toolStep(call("c", "read_file", `{"path":"f"}`)), nil
		}
		update := session.ContextDelta(head, taskstate.Render(store.state.Goal, store.ts, nil), 0)
		if !strings.Contains(update.Content, brief) || !slices.ContainsFunc(req.Messages[len(base):], func(m protocol.Message) bool {
			return session.IsContextDelta(m) && m.Content == update.Content
		}) {
			t.Fatal("host update was not expressed relative to the post-cut state")
		}
		return answerOf("done"), nil
	}}
	m := testModel(testRef, p)
	m.Context, m.Output, m.ProviderPkg = 24000, 2048, config.PackageOpenAIResponses
	loop := Loop{Models: map[config.ModelRef]Model{testRef: m}, Tools: &sizedTools{sizes: []int{2000}}, Store: store}
	result, err := loop.Run(t.Context(), store.state.ID, Options{Session: testRef, MaxSteps: 24})
	if err != nil || cut == 0 || p.n != cut+2 || result.Final != "done" {
		t.Fatalf("cut=%d requests=%d status=%s err=%v", cut, p.n, result.Status, err)
	}
	t.Logf("cut on request %d, %d prior messages retained across the host edit", cut, len(base))
}

// A later larger route may bring back rows omitted by the first one. They
// now amend an obsolete head and must be retired even when visible again.
func TestCutRetiresDeltasBeforeWindowExpands(t *testing.T) {
	base := taskstate.RenderedBlock{Text: "Goal: original"}
	current := taskstate.RenderedBlock{Text: "Goal: current", ItemRefs: []string{"ts:brief"}}
	row := session.ContextDelta(base.Text, current.Text, 2)
	r := &run{epoch: &runContextEpoch{number: 2, baseline: base, latestText: current.Text, deltaSeq: 1}}
	r.appendRow(0, protocol.Message{Role: "user", Content: "goal"})
	r.appendRow(1, row)
	r.appendRow(2, protocol.Message{Role: "user", Content: "continue"})
	r.advanceEpoch(attempt{Window: window.Result{FirstSeq: 1}, currentState: current}, 3)
	if !session.IsContextDelta(r.transcript[1].Msg) {
		t.Fatal("retired an update still needed beside its head")
	}
	// Even if the shorter head let the physical suffix grow back to seq 0,
	// the accepted projection establishes the new basis for further edits.
	r.advanceEpoch(attempt{Window: window.Result{FirstSeq: 0}, currentState: current, reanchor: true}, 4)
	cand, m := epochModel(32000)
	var c canonicalStepInput
	c.bindEpoch(r, "current", current)
	proj, _, err := projectCandidate(r, cand, m, Options{}, c, r.transcript, noRepair, -1)
	if err != nil || proj.Window.FirstSeq != 0 || !slices.Equal(proj.StateRefs, current.ItemRefs) ||
		proj.Window.Messages[len(proj.System)].Content != current.Text || slices.ContainsFunc(proj.Window.Messages, session.IsContextDelta) {
		t.Fatalf("expanded window reused an old update: %v", err)
	}
}

// The current block is smaller than the original one, so an update the first window lost can fit beside
// it. It amends the original block and must not follow the current one.
func TestCurrentBlockIsNeverAmended(t *testing.T) {
	base := "Goal: g\n" + strings.Repeat("a long note about the host ", 300) + "\nport is 8080"
	current := taskstate.RenderedBlock{Text: "Goal: g\nport is 8080", ItemRefs: []string{"ts:note:n1"}}
	delta := session.ContextDelta(base, current.Text, 1)
	cand, m := epochModel(16000)
	returned := 0
	for size := 0; size < 60000; size += 500 {
		transcript := []window.Entry{
			{Seq: 0, Msg: protocol.Message{Role: "user", Content: "goal"}},
			{Seq: 1, Msg: delta},
			{Seq: 2, Msg: protocol.Message{Role: "assistant", Content: strings.Repeat("word ", size/5)}},
			{Seq: 3, Msg: protocol.Message{Role: "user", Content: "go on"}},
		}
		canonical := canonicalStepInput{State: protocol.Message{Role: "user", Content: base}, StateRefs: []string{"ts:brief"}, epochSeq: 2, current: current}
		proj, _, err := projectCandidate(&run{}, cand, m, Options{}, canonical, transcript, repairContext{MinRequiredSeq: -1}, -1)
		if err != nil {
			t.Fatal(err)
		}
		block := proj.Window.Messages[len(proj.System)].Content
		live := slices.ContainsFunc(proj.Window.Messages, session.IsContextDelta)
		if (block == base) != live || !live && (block != current.Text || !slices.Equal(proj.StateRefs, current.ItemRefs)) {
			t.Fatalf("size %d: original block=%v, live update=%v, refs=%v", size, block == base, live, proj.StateRefs)
		}
		if !live && proj.Window.FirstSeq <= 1 {
			if !proj.reanchor {
				t.Fatal("regrown suffix lost the fallback decision")
			}
			returned++
		}
		if !session.IsContextDelta(transcript[1].Msg) {
			t.Fatal("a projection changed the transcript of the run")
		}
	}
	if returned == 0 {
		t.Fatal("no size brought the update row back beside the current block")
	}
}

// Relaxing the repair floor tells the model to inspect the workspace again, also when the window lost the
// note_write result that kept the original block.
func TestFloorRelaxationNoticeSurvivesTheCurrentBlock(t *testing.T) {
	transcript := []window.Entry{{Seq: 0, Msg: protocol.Message{Role: "user", Content: "goal"}}}
	add := func(m protocol.Message) {
		transcript = append(transcript, window.Entry{Seq: int64(len(transcript)), Msg: m})
	}
	step := func(name, content string) {
		id := fmt.Sprint("c", len(transcript))
		add(protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call(id, name, `{}`)}})
		add(protocol.Message{Role: "tool", ToolCallID: id, Name: name, Content: content})
	}
	step(toolNoteWrite, `{"note":{"id":"n1"}}`)
	for range 40 {
		step("bash", strings.Repeat("ok   github.com/acme/pkg/sub 0.12s\n", 100))
	}
	add(protocol.Message{Role: "assistant", Content: "All done."})
	add(protocol.Message{Role: "user", Origin: protocol.OriginCompletionBlocked, Content: "a job is still running"})
	block := int64(len(transcript) - 1)
	repair := deriveRepairContext(transcript, nil)
	if !repair.Active || repair.BlockSeq != block {
		t.Fatalf("no active repair: %+v", repair)
	}
	current := taskstate.RenderedBlock{Text: "Goal: g\nport is 8080"}
	canonical := canonicalStepInput{State: protocol.Message{Role: "user", Content: "Goal: g"}, epochSeq: 2, receiptNotes: true, current: current}
	cand, m := epochModel(32000)
	proj, _, err := projectCandidateForSend(&run{}, cand, m, Options{}, canonical, transcript, repair, 1, -1, true)
	if err != nil {
		t.Fatal(err)
	}
	state := proj.Window.Messages[len(proj.System)].Content
	if !proj.FloorRelaxed || !strings.HasPrefix(state, current.Text) || !strings.Contains(state, "[Context Window Notice \u2014 Floor Relaxation]") {
		t.Fatalf("relaxed=%v state=%q", proj.FloorRelaxed, state)
	}
}

// An echo the request cannot carry is neither counted nor allowed to push out a row.
func TestStaleEchoTakesNoRoom(t *testing.T) {
	cand, m := epochModel(16000)
	canonical := canonicalStepInput{State: protocol.Message{Role: "user", Content: "Goal: g"}}
	project := func(echo protocol.Echo) (candidateProjection, *run) {
		r := &run{}
		r.appendRow(0, protocol.Message{Role: "user", Content: "goal"})
		r.appendAssistant(1, protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call("c1", "bash", `{}`)}}, epochRef, echo)
		r.appendRow(2, protocol.Message{Role: "tool", ToolCallID: "c1", Name: "bash", Content: "ok"})
		proj, _, err := projectCandidate(r, cand, m, Options{}, canonical, r.transcript, repairContext{MinRequiredSeq: -1}, -1)
		if err != nil {
			t.Fatal(err)
		}
		return proj, r
	}
	none, _ := project(protocol.Echo{})
	stale, r := project(protocol.NewEcho("k", []byte("E"), 14500).BoundToPrefix()) // bound to no request
	if stale.Window.Tokens != none.Window.Tokens || stale.Window.FirstSeq != 0 || stale.Echo != nil || !slices.Equal(stale.StaleEcho, []int64{1}) {
		t.Fatalf("tokens=%d want %d, first=%d echo=%v stale=%v", stale.Window.Tokens, none.Window.Tokens, stale.Window.FirstSeq, stale.Echo, stale.StaleEcho)
	}
	if r.transcript[1].EchoTokens != 14500 {
		t.Fatal("a projection changed the run")
	}
	kept, _ := project(protocol.NewEcho("k", []byte("E"), 500))
	if kept.Window.Tokens != none.Window.Tokens+500 || kept.Echo == nil {
		t.Fatalf("a sent echo is not counted: %d", kept.Window.Tokens)
	}
}

// A stale echo takes no room in a row the window did not reach either: the row a repair needs stays, and
// nothing relaxes its floor. An echo the provider may demand still counts.
func TestStaleEchoBeyondTheWindowTakesNoRoom(t *testing.T) {
	cand, m := epochModel(16000)
	canonical := canonicalStepInput{State: protocol.Message{Role: "user", Content: "Goal: g"}}
	oldTools := prefixChain([]protocol.ToolSpec{{Name: "list_dir"}}, nil)[0]
	project := func(echo protocol.Echo, relax bool) (candidateProjection, *run, error) {
		r := &run{}
		r.appendRow(0, protocol.Message{Role: "user", Content: "goal"})
		r.appendAssistant(1, protocol.Message{Role: "assistant", Content: "done"}, epochRef, echo)
		r.bindEcho(1, oldTools, 0, nil)
		r.appendRow(2, protocol.Message{Role: "user", Origin: protocol.OriginCompletionBlocked, Content: "a job is still running"})
		r.transcriptCap = map[config.ModelRef]int{epochRef: 256}
		repair := deriveRepairContext(r.transcript, nil)
		if !repair.Active {
			t.Fatal("no active repair")
		}
		repair.MinRequiredSeq = 0
		proj, _, err := projectCandidateForSend(r, cand, m, Options{}, canonical, r.transcript, repair, 0, -1, relax)
		return proj, r, err
	}
	for _, relax := range []bool{false, true} {
		proj, r, err := project(protocol.NewEcho("k", []byte("E"), 500).BoundToPrefix(), relax)
		if err != nil || proj.FloorRelaxed || proj.Window.FirstSeq != 0 || proj.Window.LastSeq != 2 || proj.Echo != nil {
			t.Errorf("relax=%v: window %d..%d relaxed=%v echo=%v err=%v", relax, proj.Window.FirstSeq, proj.Window.LastSeq, proj.FloorRelaxed, proj.Echo, err)
		}
		if r.transcript[1].EchoTokens != 500 || r.turn[1].echo.IsZero() {
			t.Error("a projection changed the run")
		}
	}
	if _, _, err := project(protocol.NewEcho("k", []byte("E"), 500), false); !errors.Is(err, window.ErrOverflow) {
		t.Errorf("an echo of no prefix was dropped: %v", err)
	}
}

// Whatever the sizes, echoes and floor: a request fits when its rows alone fit, sends a prefix-bound echo
// only behind the prefix of that echo, counts exactly what it sends, and never drops another echo.
func TestBoundEchoNeverDecidesWhatFits(t *testing.T) {
	cand, m := epochModel(8000)
	canonical := canonicalStepInput{SystemPrompt: "s", State: protocol.Message{Role: "user", Content: "Goal: g"}}
	sent, slid, saved := 0, 0, 0
	for seed := int64(1); seed <= 400; seed++ {
		rng := rand.New(rand.NewSource(seed))
		r := &run{}
		r.appendRow(0, protocol.Message{Role: "user", Content: "goal"})
		seq := int64(1)
		for range 1 + rng.Intn(8) {
			before, _, err := projectCandidate(r, cand, m, Options{}, canonical, r.transcript, repairContext{MinRequiredSeq: -1}, -1)
			if err != nil {
				break // an echo of no prefix may outgrow the window
			}
			chain := prefixChain(before.Tools, before.Window.Messages)
			echo := protocol.NewEcho("k", []byte("E"), 1+rng.Intn(3000))
			if rng.Intn(8) > 0 {
				echo = echo.BoundToPrefix()
			}
			id := fmt.Sprint("c", seq)
			r.appendAssistant(seq, protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call(id, "bash", `{}`)}}, epochRef, echo)
			r.bindEcho(seq, chain[len(chain)-1], before.Window.FirstSeq, before.StaleEcho)
			r.holdWindow(newWindowBase(epochRef, before.Tools, before.System), before.Window)
			r.appendRow(seq+1, protocol.Message{Role: "tool", ToolCallID: id, Name: "bash", Content: strings.Repeat("word ", rng.Intn(1200))})
			seq += 2
		}
		state := canonical
		if rng.Intn(4) == 0 {
			state.State.Content = "Goal: another" // every echo is stale
		}
		floor := int64(rng.Intn(int(seq)))
		bare := slices.Clone(r.transcript)
		for i := range bare {
			if r.turn[bare[i].Seq].echo.PrefixBound() {
				bare[i].EchoTokens = 0
			}
		}
		kept := slices.Clone(r.transcript)
		want, _, wantErr := projectWithEcho(r, cand, m, Options{}, state, bare, repairContext{MinRequiredSeq: -1}, floor)
		got, _, err := projectCandidate(r, cand, m, Options{}, state, r.transcript, repairContext{MinRequiredSeq: -1}, floor)
		if (err == nil) != (wantErr == nil) {
			t.Fatalf("seed %d: err=%v, rows alone %v", seed, err, wantErr)
		}
		if !reflect.DeepEqual(kept, r.transcript) {
			t.Fatalf("seed %d: a projection changed the run", seed)
		}
		if err != nil {
			continue
		}
		chain := prefixChain(got.Tools, got.Window.Messages)
		tokens, bound := got.Fixed, 0
		offset := len(got.Window.Messages) - int(got.Window.LastSeq-got.Window.FirstSeq) - 1
		for i, msg := range got.Window.Messages[offset:] {
			tokens += window.Estimate(msg)
			held := r.turn[got.Window.FirstSeq+int64(i)]
			var echo protocol.Echo
			if got.Echo != nil {
				echo = got.Echo[offset+i]
			}
			tokens += echo.Tokens()
			switch {
			case echo.PrefixBound() && chain[offset+i] != held.prefix:
				t.Fatalf("seed %d: echo %d follows another prefix", seed, i)
			case !held.echo.IsZero() && !held.echo.PrefixBound() && echo.IsZero():
				t.Fatalf("seed %d: an echo of no prefix was dropped", seed)
			case echo.PrefixBound():
				bound++
			}
		}
		if tokens != got.Window.Tokens || tokens > got.UsableInput {
			t.Fatalf("seed %d: sent %d tokens, counted %d of %d", seed, tokens, got.Window.Tokens, got.UsableInput)
		}
		if bound == 0 && got.Window.FirstSeq != want.Window.FirstSeq {
			t.Fatalf("seed %d: first row %d, rows alone reach %d", seed, got.Window.FirstSeq, want.Window.FirstSeq)
		}
		if bound > 0 {
			sent++
		}
		if got.Window.FirstSeq > 0 {
			slid++
		}
		if bound == 0 && len(got.StaleEcho) > 0 {
			saved++
		}
	}
	if sent < 50 || slid < 20 || saved < 20 {
		t.Fatalf("the cases cover too little: sent=%d slid=%d saved=%d", sent, slid, saved)
	}
}

// The block a run started with may outgrow the current one (its long notes are gone). When it leaves no
// room for the newest step, the current block is tried before the request overflows.
func TestCurrentBlockIsTriedOnOverflow(t *testing.T) {
	base := "Goal: g\n" + strings.Repeat("a long note about the host ", 200)
	current := taskstate.RenderedBlock{Text: "Goal: g", ItemRefs: []string{"ts:brief"}}
	transcript := []window.Entry{
		{Seq: 0, Msg: protocol.Message{Role: "user", Content: "goal"}},
		{Seq: 1, Msg: session.ContextDelta(base, current.Text, 1)},
		{Seq: 2, Msg: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call("c1", "read_file", `{}`)}}},
		{Seq: 3, Msg: protocol.Message{Role: "tool", ToolCallID: "c1", Name: "read_file", Content: strings.Repeat("line of the file ", 400)}},
	}
	canonical := canonicalStepInput{SystemPrompt: strings.Repeat("rule ", 1500), State: protocol.Message{Role: "user", Content: base}, epochSeq: 2, current: current}
	cand, m := epochModel(8000)
	repair := repairContext{MinRequiredSeq: -1}
	if _, _, err := projectWithEcho(nil, cand, m, Options{}, canonical, transcript, repair, -1); !errors.Is(err, window.ErrOverflow) {
		t.Fatalf("the original block fits: %v", err)
	}
	for _, floor := range []int64{-1, 0} {
		proj, _, err := projectCandidate(nil, cand, m, Options{}, canonical, transcript, repair, floor)
		if err != nil {
			t.Fatalf("floor %d: %v", floor, err)
		}
		if proj.Window.Messages[len(proj.System)].Content != current.Text || proj.Window.FirstSeq != 0 || proj.Window.LastSeq != 3 ||
			slices.ContainsFunc(proj.Window.Messages, session.IsContextDelta) || !slices.Equal(proj.StateRefs, current.ItemRefs) {
			t.Fatalf("floor %d: window %d..%d refs=%v", floor, proj.Window.FirstSeq, proj.Window.LastSeq, proj.StateRefs)
		}
	}
	// A broken transcript is no lack of room.
	if _, _, err := projectCandidate(nil, cand, m, Options{}, canonical, transcript[:3], repair, -1); !errors.Is(err, window.ErrUnpaired) || errors.Is(err, window.ErrOverflow) {
		t.Fatalf("an unpaired call: %v", err)
	}

	// The static filter keeps a model only the current block fits, and drops one that neither does.
	l := &Loop{Models: map[config.ModelRef]Model{epochRef: m}, Health: NewHealth(nil)}
	static := func(c canonicalStepInput) int {
		cands, d := l.candidatesByStaticPrefix(Options{Session: epochRef}, c)
		if err := ReplayDecision(d); err != nil {
			t.Fatal(err)
		}
		return len(cands)
	}
	canonical.State.Content = "Goal: g\n" + strings.Repeat("a long note about the host ", 900)
	if n := static(canonical); n != 1 {
		t.Errorf("the filter kept %d models, want 1", n)
	}
	canonical.current.Text = canonical.State.Content
	if n := static(canonical); n != 0 {
		t.Errorf("the filter kept %d models, want 0", n)
	}
}

// The updates of the current run cost history only what they cost behind the current block: rows that fit
// beside it are not dropped from memory before it is tried.
func TestLiveUpdatesKeepTheHistoryTheCurrentBlockHolds(t *testing.T) {
	cand, m := epochModel(16000)
	r := &run{}
	r.appendRow(0, protocol.Message{Role: "user", Content: "goal"})
	r.appendRow(1, protocol.Message{Role: "user", Origin: protocol.OriginCompletionBlocked, Content: "a job is still running"})
	brief := "Goal: g"
	for seq := int64(2); seq < 44; seq += 3 {
		id, next := fmt.Sprint("c", seq), "Goal: g\nBrief: "+strings.Repeat(fmt.Sprint(seq%10), 4096)
		r.appendRow(seq, protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call(id, "list_dir", `{}`)}})
		r.appendRow(seq+1, protocol.Message{Role: "tool", ToolCallID: id, Name: "list_dir", Content: "a.go"})
		r.appendRow(seq+2, session.ContextDelta(brief, next, seq))
		brief = next
	}
	if _, err := r.groups(m.Context); err != nil {
		t.Fatal(err)
	}
	canonical := canonicalStepInput{State: protocol.Message{Role: "user", Content: "Goal: g"}, epochSeq: 44, current: taskstate.RenderedBlock{Text: brief}}
	repair := deriveRepairContext(r.transcript, nil)
	proj, _, err := projectCandidateForSend(r, cand, m, Options{}, canonical, r.transcript, repair, 0, -1, true)
	if err != nil || proj.FloorRelaxed || proj.Window.FirstSeq != 0 || proj.Window.LastSeq != 43 {
		t.Fatalf("window %d..%d relaxed=%v err=%v", proj.Window.FirstSeq, proj.Window.LastSeq, proj.FloorRelaxed, err)
	}
	// History that fits beside no block still goes.
	r.appendRow(44, protocol.Message{Role: "user", Content: strings.Repeat("word ", 20000)})
	if groups, err := r.groups(m.Context); err != nil || groups[0][0].Seq != 44 {
		t.Fatalf("kept from %d, err=%v", groups[0][0].Seq, err)
	}
}

// The updates of earlier runs shrink before the history is cut to the window, not after.
func TestLoadRetiresUpdatesBeforeItTrims(t *testing.T) {
	store := envStore("retire")
	store.messages = []protocol.Message{{Role: "user", Content: "the first question"}}
	for i := range 200 {
		store.messages = append(store.messages, session.ContextDelta("Goal: g", "Goal: g\n"+strings.Repeat("criterion ", 400), int64(i)),
			protocol.Message{Role: "assistant", Content: "ok"})
	}
	r := &run{}
	if err := r.load(context.Background(), store, store.state.ID, nil, 32000); err != nil {
		t.Fatal(err)
	}
	if len(r.transcript) != len(store.messages) || r.transcript[0].Msg.Content != "the first question" {
		t.Fatalf("%d of %d rows left", len(r.transcript), len(store.messages))
	}
	for _, row := range r.transcript {
		if session.IsContextDelta(row.Msg) {
			t.Fatalf("row %d still amends an earlier block", row.Seq)
		}
	}
}

func TestWarmEpochNeverDropsUnansweredInput(t *testing.T) {
	ctx := t.Context()
	cand, m := epochModel(64000)
	s := newState("unanswered")
	input := protocol.Message{Role: "user", Content: strings.Repeat("user input ", 400)}
	s.messages = append(s.messages, protocol.Message{Role: "assistant", Content: "done"}, input)
	base := taskstate.RenderBlock(s.state.Goal, s.ts, nil)
	s.ts.Brief = strings.Repeat("edited ", 160)
	current := taskstate.RenderBlock(s.state.Goal, s.ts, nil)
	r := &run{ts: s.ts, epoch: &runContextEpoch{number: 2}}
	r.epoch.reset(base, nil, 1)
	r.epoch.priorRoute = m.WireRouteDigest()
	if err := r.load(ctx, s, s.state.ID, nil, cand.Context); err != nil {
		t.Fatal(err)
	}
	r.restoreEpoch(s.state.Goal)
	var c canonicalStepInput
	c.bindEpoch(r, s.state.Goal, current)
	project := func() (candidateProjection, error) {
		p, _, err := projectCandidateForSend(r, cand, m, Options{}, c, r.transcript, noRepair, -1, -1, true)
		return p, err
	}
	full, err := project()
	if err != nil || !slices.ContainsFunc(full.Window.Messages, session.IsContextDelta) || full.Window.FirstSeq != 0 {
		t.Fatalf("warm projection: %+v %v", full.Window, err)
	}
	// The new input fits only without the proposed update. Not even a
	// retirement marker fits alongside it on the new head.
	r.transcriptCap = map[config.ModelRef]int{cand.Ref: window.Estimate(input)}
	p, err := project()
	if err != nil || !p.reanchor || p.Window.FirstSeq != 2 || p.Window.LastSeq != 2 || len(p.tail) != 0 ||
		len(s.messages) != 3 || len(r.transcript) != 3 || p.Window.Messages[len(p.Window.Messages)-1].Content != input.Content {
		t.Fatalf("missing input after reprice: first=%d reanchor=%t err=%v", p.Window.FirstSeq, p.reanchor, err)
	}
	// A capacity retry must fail rather than send the trailing notice alone.
	retry, _ := CapacityRetryDecision(cand.Ref, full.Budget, full.Fixed, full.Window.Tokens, full.Window.Largest)
	r.capTranscript(cand.Ref, retry, full.Fixed)
	if _, err := project(); !errors.Is(err, window.ErrOverflow) {
		t.Fatalf("halved capacity lost the user request: %v", err)
	}
}

func TestWarmEpochFoldCannotReviveDeletedReceipt(t *testing.T) {
	ctx := t.Context()
	s := &probeHistory{memoryStore: newState("reclaim")}
	base := taskstate.RenderBlock(s.state.Goal, s.ts, nil)
	note, err := s.ts.WriteNote("", "removed after the first Run", nil, time.Unix(100, 0))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"note": note})
	from := s.exchange(toolNoteWrite, string(body))
	probe := s.exchange("read_file", strings.Repeat("history ", 8500))
	s.messages = append(s.messages, protocol.Message{Role: "assistant", Content: "finished"}, protocol.Message{Role: "user", Content: "continue"})
	if err := s.ts.RemoveNote(note.ID); err != nil {
		t.Fatal(err)
	}
	cand, m := epochModel(8000)
	l := Loop{Store: s, Models: map[config.ModelRef]Model{cand.Ref: m}}
	r := &run{ts: s.ts, epoch: &runContextEpoch{number: 2}}
	r.epoch.reset(base, nil, from)
	r.epoch.priorRoute = m.WireRouteDigest()
	if err := r.load(ctx, s, s.state.ID, nil, cand.Context); err != nil || r.transcript[0].Seq <= from {
		t.Fatalf("did not trim receipt: %v", err)
	}
	r.restoreEpoch(s.state.Goal)
	current := taskstate.RenderBlock(s.state.Goal, r.ts, nil)
	var c canonicalStepInput
	c.bindEpoch(r, s.state.Goal, current)
	s.marks = session.ContextState{Revision: 1, Folds: []session.ContextMark{{Kind: "fold", Revision: 1, From: probe, Through: probe + 1, Anchor: "confirmed"}}}
	if err := l.refreshMarks(ctx, s.state.ID, Options{}, r); err != nil {
		t.Fatal(err)
	}
	p, _, err := projectCandidateForSend(r, cand, m, Options{}, c, r.transcript, noRepair, -1, -1, false)
	if err != nil || p.Window.FirstSeq > from || p.ReceiptNotes || !slices.ContainsFunc(p.Window.Messages, func(m protocol.Message) bool { return m.Content == string(body) }) ||
		!session.MatchesContextDelta(p.Window.Messages[len(p.Window.Messages)-1], base.Text, current.Text) {
		t.Fatalf("reclaimed receipt lacks its superseding correction: first=%d err=%v", p.Window.FirstSeq, err)
	}
}

func TestWarmEpochAbsoluteUpdatesAcrossTurns(t *testing.T) {
	for _, mode := range []string{"intact", "withheld", "trimmed"} {
		t.Run(mode, func(t *testing.T) {
			s := newState("updates")
			base := taskstate.RenderBlock(s.state.Goal, s.ts, nil)
			first := session.ContextDelta(base.Text, base.Text+"\nsuperseded", 1)
			last := session.ContextDelta(base.Text, base.Text, 2)
			s.messages = append(s.messages, first, protocol.Message{Role: "assistant", Content: "ack"}, last)
			var withheld []int64
			switch mode {
			case "withheld":
				withheld = []int64{3}
			case "trimmed":
				s.messages = append(s.messages, protocol.Message{Role: "assistant", Content: strings.Repeat("large ", 15000)})
			}
			s.messages = append(s.messages, protocol.Message{Role: "assistant", Content: "done"}, protocol.Message{Role: "user", Content: "continue"})
			count := len(s.messages)
			r := &run{ts: s.ts, epoch: &runContextEpoch{number: 3}}
			r.epoch.reset(base, nil, 1)
			r.epoch.priorRoute = "same"
			if err := r.loadBatch(t.Context(), s, s.state.ID, withheld, 8000, 1); err != nil {
				t.Fatal(err)
			}
			r.restoreEpoch(s.state.Goal)
			var c canonicalStepInput
			cand, m := epochModel(64000)
			m.RouteDigest = r.epoch.priorRoute
			for range 2 {
				c.bindEpoch(r, s.state.Goal, base)
				p, _, err := projectCandidate(r, cand, m, Options{}, c, r.transcript, noRepair, -1)
				if err != nil || len(s.messages) != count || nextTranscriptSeq(r.transcript) != int64(count) {
					t.Fatalf("preview changed the transcript: %v", err)
				}
				if mode == "intact" {
					if len(p.tail) != 0 || r.epoch.deltaSeq != 3 || r.transcript[1].Msg.Content != first.Content || r.transcript[3].Msg.Content != last.Content {
						t.Fatal("reconstruction rewrote or duplicated a live update")
					}
				} else if len(p.tail) != 1 || p.tail[0].Seq != int64(count) || p.tail[0].Message.Content != session.ContextDelta(base.Text, base.Text, 3).Content {
					t.Fatal("a missing superseding update could reactivate stale instructions")
				}
			}
		})
	}
}

func TestEpochMaintenanceIsolatedFromLiveUpdates(t *testing.T) {
	s := &epochTestStore{memoryStore: maintenanceHistory()}
	p := &scriptedProvider{responses: []protocol.ProviderResponse{{}, answerOf("done")}}
	m := testModel(testRef, p)
	m.Context, m.Output = 24000, 2000
	s.pin.Route = m.WireRouteDigest()
	s.ts.Brief = "latest criterion"
	base := taskstate.Render(s.state.Goal, s.pin.State, nil)
	current := taskstate.Render(s.state.Goal, s.ts, nil)
	old := session.ContextDelta(base, strings.Repeat("historical note ", 100), 1)
	s.messages[1] = old
	s.messages = append(s.messages, session.ContextDelta(base, current, 2))
	calls := 0
	opts := Options{Session: testRef, Interactive: true,
		Compaction: config.Compaction{ThresholdPercent: 40, KeepRecentTokens: 1600, MethodOrder: []string{"summary", "trim"}},
		Summarize: func(_ context.Context, _, _ int64, text, _ string) (string, error) {
			calls++
			if strings.Contains(text, "historical note") || !strings.Contains(text, session.RetiredContextDelta) {
				t.Fatal("handoff used a governed update as source text")
			}
			return "safe handoff", nil
		}}
	estimate := func() Compaction {
		t.Helper()
		state := s.ts.Clone()
		plan, err := PlanMaintenance(t.Context(), s, s.state.ID, &state, s.state.Goal, window.Budget{Context: m.Context, Output: m.Output}, window.Calibration{}, MaintenancePrefix{}, 0, opts, "estimate", "")
		if err != nil || plan.Before == 0 || state.Handoff != nil || state.WindowStartSeq != 0 || calls != 0 {
			t.Fatalf("estimate changed maintenance state: %+v, %v", plan, err)
		}
		return plan
	}
	plan := estimate()
	if s.messages[1].Content != old.Content {
		t.Fatal("estimate retired the durable row")
	}
	s.messages[1].Content = session.RetiredContextDelta
	if plan != estimate() {
		t.Fatal("estimate priced a live update against the current state")
	}
	s.messages[1] = old
	// A newer edit would need an update on the inherited head. Neither the
	// committed handoff nor the empty-response retry may materialize it.
	s.ts.Brief = "replacement before handoff"
	current = taskstate.Render(s.state.Goal, s.ts, nil)
	before := len(s.messages)
	l := Loop{Store: s, Models: map[config.ModelRef]Model{testRef: m}, Tools: fakeTools{}}
	if _, err := l.Run(t.Context(), s.state.ID, opts); err != nil || calls != 1 || len(p.seen) != 2 || s.pin.State.Handoff == nil {
		t.Fatalf("handoff calls=%d attempts=%d error=%v", calls, len(p.seen), err)
	}
	if len(s.messages) != before+1 || s.messages[before].Content != "done" {
		t.Fatal("a handoff persisted a speculative update")
	}
	for _, req := range p.seen {
		if !strings.HasPrefix(taskBlock(req), current) || !strings.Contains(taskBlock(req), "safe handoff") || slices.ContainsFunc(req.Messages, session.IsContextDelta) {
			t.Fatal("committed handoff or retry used an obsolete head")
		}
	}
}

func TestWarmEpochReceiptVisibility(t *testing.T) {
	for _, reason := range []string{"visible", "folded", "withheld", "shaken", "trimmed", "wrong call"} {
		t.Run(reason, func(t *testing.T) {
			s := &probeHistory{memoryStore: newState("receipts")}
			ctx := t.Context()
			cand, model := epochModel(64000)
			base := taskstate.RenderBlock("goal", taskstate.State{}, nil)
			s.messages = append(s.messages, session.ContextDelta("obsolete", "earlier epoch", 1))
			note, err := s.ts.WriteNote("", "a governed constraint", nil, time.Unix(1200, 0))
			if err != nil {
				t.Fatal(err)
			}
			body, _ := json.Marshal(map[string]any{"note": note, "max": 32, "notes": 1})
			from := s.exchange(toolNoteWrite, string(body)+"\n[optional feedback]")
			next := s.exchange("list_dir", "other work")
			var withheld []int64
			physical := cand.Context
			switch reason {
			case "folded":
				s.marks = session.ContextState{Revision: 1, Folds: []session.ContextMark{{Kind: "fold", Revision: 1, From: from, Through: from + 1, Anchor: "closed"}}}
			case "withheld":
				withheld = []int64{from + 1}
			case "shaken":
				s.ts.ShakeBeforeSeq = next
			case "trimmed":
				physical = 8000
				s.exchange("read_file", strings.Repeat("abc ", 9000))
			case "wrong call":
				s.messages[from].ToolCalls[0].Name = "list_dir"
			}
			s.messages = append(s.messages, protocol.Message{Role: "assistant", Content: "done"}, protocol.Message{Role: "user", Content: "continue"})
			r := &run{ts: s.ts, epoch: &runContextEpoch{number: 3}}
			r.epoch.reset(base, nil, from)
			r.epoch.priorRoute = model.WireRouteDigest()
			if err := r.loadBatch(ctx, s, s.state.ID, withheld, physical, 1); err != nil {
				t.Fatal(err)
			}
			r.restoreEpoch("goal")
			current := taskstate.RenderBlock("goal", r.ts, nil)
			var c canonicalStepInput
			c.bindEpoch(r, "goal", current)
			if c.State.Content != base.Text {
				t.Fatalf("unexpected head: %s", c.State.Content)
			}
			project := func() candidateProjection {
				t.Helper()
				p, _, err := projectCandidate(r, cand, model, Options{Withheld: withheld}, c, r.transcript, noRepair, -1)
				if err != nil || slices.ContainsFunc(p.Window.Messages, func(m protocol.Message) bool { return strings.Contains(m.Content, "earlier epoch") }) {
					t.Fatalf("invalid projection or obsolete update: %v", err)
				}
				return p
			}
			p := project()
			if reason != "visible" {
				want := session.ContextDelta(base.Text, current.Text, 3)
				if p.ReceiptNotes || !slices.ContainsFunc(p.Window.Messages, func(m protocol.Message) bool { return m.Content == want.Content }) ||
					!slices.Contains(p.StateRefs, taskstate.NoteItemRef(note.ID)) {
					t.Fatal("lost receipt not replaced by the exact governed state update")
				}
				return
			}
			if !p.ReceiptNotes || r.epoch.deltaSeq != from || slices.ContainsFunc(p.Window.Messages, session.IsContextDelta) {
				t.Fatalf("early receipt dependency moved from %d to %d", from, r.epoch.deltaSeq)
			}
			// Keep the later assistant group. Its presence does not prove that
			// the much earlier receipt is still in the new physical window.
			r.windowStarts = map[windowBase]int64{newWindowBase(cand.Ref, p.Tools, p.System): next}
			cut := project()
			if cut.Window.FirstSeq != next || cut.ReceiptNotes || !cut.reanchor || cut.Window.Messages[len(cut.System)].Content != current.Text {
				t.Fatalf("lost note behind a cut at %d (want %d)", cut.Window.FirstSeq, next)
			}
		})
	}
}

func TestEpochRepricesBeforeLosingLineage(t *testing.T) {
	for _, reason := range []string{"merged refs", "merged refs tight budget", "delta cost", "pending cost", "wire route", "cache off"} {
		t.Run(reason, func(t *testing.T) {
			p := &scriptedProvider{responses: []protocol.ProviderResponse{answerOf("done")}}
			m := testModel(testRef, p)
			m.Context, m.Output = 64000, 2048
			s := &epochTestStore{memoryStore: newState("pressure")}
			s.pin = session.ContextEpoch{State: taskstate.State{Brief: "old"}, Route: m.WireRouteDigest()}
			s.ts = taskstate.State{Version: 7, Brief: "latest"}
			switch reason {
			case "merged refs", "merged refs tight budget":
				for i := range taskstate.MaxReferences {
					ref := taskstate.Reference{ID: fmt.Sprintf("old%d", i), Kind: taskstate.RefPath, State: taskstate.RefIncluded, Target: fmt.Sprintf("old/%d", i)}
					s.pin.State.References = append(s.pin.State.References, ref)
					ref.ID, ref.Target = fmt.Sprintf("new%d", i), fmt.Sprintf("new/%d", i)
					s.ts.References = append(s.ts.References, ref)
				}
			case "pending cost":
				m.Context = 16000
				for i := range 34 {
					s.ts.References = append(s.ts.References, taskstate.Reference{ID: fmt.Sprintf("r%d", i), Kind: taskstate.RefPath, State: taskstate.RefIncluded, Target: fmt.Sprintf("src/%d/%s", i, strings.Repeat("x", 200))})
				}
			case "delta cost":
				for i := range 8 {
					s.messages = append(s.messages, session.ContextDelta("old", strings.Repeat("data ", 780), int64(i+1)))
				}
			case "wire route":
				m.RouteDigest = digestOf([]byte("different endpoint, same model name"))
			case "cache off":
				m.CacheTTL = "off"
			}
			s.messages = append(s.messages, protocol.Message{Role: "user", Content: "continue"})
			want := taskstate.RenderBlock(s.state.Goal, s.ts, nil)
			before := slices.Clone(s.messages)
			opts := Options{Session: testRef, Interactive: true}
			if reason == "merged refs tight budget" {
				// Price an independent current-head request, including the actual
				// system and built-in tools. Leave no room for the extra delta.
				fresh := &epochTestStore{memoryStore: newState("current")}
				fresh.ts, fresh.messages = s.ts.Clone(), slices.Clone(before)
				fresh.pin.State = fresh.ts.Clone()
				control := m
				control.Client = &scriptedProvider{responses: []protocol.ProviderResponse{answerOf("done")}}
				var events eventLog
				probe := Loop{Store: fresh, Models: map[config.ModelRef]Model{testRef: control}, Tools: fakeTools{}, Emit: events.emit}
				if _, err := probe.Run(t.Context(), fresh.state.ID, opts); err != nil || len(events.of("llm.request")) != 1 {
					t.Fatalf("pricing current head: %v", err)
				}
				opts.Budget.TokenBudget = int64(events.of("llm.request")[0]["windowTokens"].(int)) + 1
			}
			l := Loop{Store: s, Models: map[config.ModelRef]Model{testRef: m}, Tools: fakeTools{}}
			if res, err := l.Run(t.Context(), s.state.ID, opts); err != nil || res.Final != "done" || len(p.seen) != 1 || len(s.requests) != 1 {
				t.Fatalf("attempts=%d requests=%d err=%v", len(s.requests), len(p.seen), err)
			}
			env := s.requests[0]
			wire := p.seen[0].Messages
			if len(s.messages) != len(before)+1 || !reflect.DeepEqual(s.messages[:len(before)], before) || s.messages[len(before)].Role != "assistant" ||
				*env.FirstSeq != 0 || *env.LastSeq != int64(len(before)-1) || env.PrevUserSeq != nil || env.AnsweredSeq == nil || *env.AnsweredSeq != int64(len(before)) ||
				wire[len(wire)-1].Content != "continue" {
				t.Fatalf("reanchor left a speculative row: stored=%d expected=%d window=%d..%d", len(s.messages), len(before)+1, *env.FirstSeq, *env.LastSeq)
			}
			retired := func(m protocol.Message) bool { return m.Content == session.RetiredContextDelta }
			if reason != "delta cost" && slices.ContainsFunc(wire, retired) {
				t.Fatal("retired an update that never existed")
			}
			for i := range before {
				if session.IsContextDelta(before[i]) != retired(wire[len(wire)-len(before)+i]) {
					t.Fatalf("wrong retirement at seq %d", i)
				}
			}
			if taskBlock(p.seen[0]) != want.Text || slices.ContainsFunc(p.seen[0].Messages, session.IsContextDelta) || s.pin.State.Version != 7 ||
				env.AnsweredSeq == nil || s.pin.FromSeq != *env.AnsweredSeq || !env.LineageComplete || len(env.Refs) > session.MaxEnvelopeRefs {
				t.Fatalf("failed to reanchor: refs=%d floor=%d", len(env.Refs), s.pin.FromSeq)
			}
			for _, ref := range want.ItemRefs {
				if !slices.Contains(env.Refs, ref) {
					t.Fatalf("lost current ref %q", ref)
				}
			}
		})
	}
}

// A read-only result has neither a repair floor nor an unanswered user
// prompt to save it once the first candidate has admitted a state update.
func TestEpochTailKeepsUnreadToolGroupOnRetry(t *testing.T) {
	const small, large = config.ModelRef("test/small"), config.ModelRef("test/large")
	for _, mode := range []string{"413", "503", "empty then 413"} {
		t.Run(mode, func(t *testing.T) {
			s := &epochTestStore{memoryStore: newState("unread")}
			primary := &flakyProvider{script: []any{toolStep(call("read", "read_file", `{"path":"file"}`))}}
			if mode == "empty then 413" {
				primary.script = append(primary.script, protocol.ProviderResponse{})
			}
			var rejection error = &protocol.ProviderError{Class: protocol.ClassCapacity, Status: 413, Err: errors.New("request too large")}
			if mode == "503" {
				rejection = unavailable(protocol.ReasonServerError, 503, 0)
			}
			primary.script = append(primary.script, rejection, answerOf("lost the result"))
			narrow := &scriptedProvider{responses: []protocol.ProviderResponse{answerOf("too small")}}
			wide := &scriptedProvider{responses: []protocol.ProviderResponse{answerOf("done")}}
			models := map[config.ModelRef]Model{testRef: testModel(testRef, primary), small: testModel(small, narrow), large: testModel(large, wide)}
			for ref, size := range map[config.ModelRef]int{testRef: 32000, small: 8000, large: 64000} {
				m := models[ref]
				m.Context, m.Output = size, 1000
				models[ref] = m
			}
			tools := &sizedTools{sizes: []int{9000}}
			edited := false
			loop := Loop{Store: s, Models: models, Tools: tools, DebugBoundary: func(_ context.Context, b DebugBoundary) error {
				if b.Event == "BeforeModelCall" && b.Step == 2 && !edited {
					edited = true
					brief := "inspect the result"
					s.queue(taskstate.Edit{Brief: &brief})
				}
				return nil
			}}
			res, err := loop.Run(t.Context(), s.state.ID, Options{Session: testRef, Failover: []config.ModelRef{small, large}, MaxSteps: 2, Interactive: true})
			attempts := 2
			if mode == "empty then 413" {
				attempts++
			}
			if err != nil || res.Final != "done" || tools.n != 1 || len(primary.seen) != attempts || len(narrow.seen) != 0 || len(wide.seen) != 1 || len(s.requests) != attempts+1 {
				t.Fatalf("final=%q reads=%d sends=%d/%d/%d envelopes=%d err=%v", res.Final, tools.n, len(primary.seen), len(narrow.seen), len(wide.seen), len(s.requests), err)
			}
			if len(s.messages) != 6 || s.messages[2].ToolCallID != "read" || !session.IsContextDelta(s.messages[3]) || s.messages[4].Origin != protocol.OriginTurn || s.messages[5].Content != "done" {
				t.Fatalf("expected goal, read pair, one delta, one switch and answer; got %d rows", len(s.messages))
			}
			for i := 1; i <= attempts; i++ {
				env := s.requests[i]
				req, last := wide.seen[0], 4
				if i < attempts {
					req, last = primary.seen[i], 3
				}
				if *env.FirstSeq > 1 || *env.LastSeq != int64(last) || len(req.Messages) < last || !reflect.DeepEqual(req.Messages[len(req.Messages)-last:], s.messages[1:last+1]) {
					t.Fatalf("attempt %d lost or split the read group: window %d..%d", i, *env.FirstSeq, *env.LastSeq)
				}
			}
			steps := replayAll(t, s.memoryStore)
			if !hasRule(steps[1].Decisions, RuleFailoverPrefix+"capacity") || mode == "503" && !hasRule(steps[1].Decisions, RuleFailoverPrefix+"availability") {
				t.Fatal("expected capacity failover, including a skipped small candidate after 503")
			}
		})
	}
}

func TestEpochTailLateSteerReleasesRejectedProgress(t *testing.T) {
	s := &epochTestStore{memoryStore: newState("late-steer")}
	inbox := &steerTestStore{memoryStore: s.memoryStore}
	store := struct {
		*epochTestStore
		SteerStore
	}{s, inbox}
	p := &flakyProvider{script: []any{
		toolStep(call("read", "read_file", `{"path":"file"}`)),
		&protocol.ProviderError{Class: protocol.ClassCapacity, Status: 413, Err: errors.New("too large")},
		answerOf("steered"),
	}}
	m := testModel(testRef, p)
	m.Context, m.Output = 32000, 1000
	tools := &sizedTools{sizes: []int{9000}}
	before := 0
	loop := Loop{Store: store, Models: map[config.ModelRef]Model{testRef: m}, Tools: tools, DebugBoundary: func(_ context.Context, b DebugBoundary) error {
		if b.Step == 2 && b.Event == "BeforeModelCall" {
			before++
			if before == 1 {
				brief := "inspect the result"
				s.queue(taskstate.Edit{Brief: &brief})
			}
		}
		if b.Step == 2 && b.Event == "AfterModelCall" && b.Failed {
			inbox.enqueueSteer(s.state.ID, "start over")
		}
		return nil
	}}
	res, err := loop.Run(t.Context(), s.state.ID, Options{Session: testRef, MaxSteps: 2, Interactive: true})
	if err != nil || res.Final != "steered" || tools.n != 1 || before != 2 || len(p.seen) != 3 || len(s.requests) != 3 {
		t.Fatalf("final=%q reads=%d hooks=%d sends=%d envelopes=%d err=%v", res.Final, tools.n, before, len(p.seen), len(s.requests), err)
	}
	if len(s.messages) != 6 || !session.IsContextDelta(s.messages[3]) || s.messages[4].Origin != protocol.OriginSteer || s.messages[5].Content != res.Final {
		t.Fatalf("expected one update, one steer and an answer after the read pair, got %d rows", len(s.messages))
	}
	msgs, env := p.seen[2].Messages, s.requests[2]
	if *env.FirstSeq <= 2 || *env.LastSeq != 4 || !strings.Contains(msgs[len(msgs)-1].Content, "start over") || msgs[len(msgs)-1].Origin != protocol.OriginSteer || len(toolRows(msgs)) != 0 {
		t.Fatalf("retry did not switch to the queued instruction: %d..%d", *env.FirstSeq, *env.LastSeq)
	}
}

func TestEpochTailSwitchKeepsGateWithoutOversizedProposal(t *testing.T) {
	r := &run{}
	r.appendRow(0, protocol.Message{Role: "user", Content: "goal"})
	r.appendAssistant(1, protocol.Message{Role: "assistant", Content: strings.Repeat("abc", 9000)}, testRef, protocol.Echo{})
	r.appendRow(2, protocol.Message{Role: "user", Origin: protocol.OriginCompletionBlocked, Content: "run required checks"})
	r.appendRow(3, protocol.Message{Role: "user", Origin: protocol.OriginRuntimeNotice, Content: "job completed"})
	repair := deriveRepairContext(r.transcript, nil)
	cand, m := epochModel(8000)
	c := canonicalStepInput{State: protocol.Message{Role: "user", Content: "goal"}, turn: true}
	p, _, err := projectCandidateForSend(r, cand, m, Options{}, c, r.transcript, repair, repair.MinRequiredSeq, newestGroupSeq(r.transcript), true)
	msgs := p.Window.Messages
	if err != nil || !p.FloorRelaxed || p.Window.FirstSeq != 2 || p.Window.LastSeq != 4 || len(msgs) < 3 || msgs[len(msgs)-3].Origin != protocol.OriginCompletionBlocked || msgs[len(msgs)-1].Origin != protocol.OriginTurn {
		t.Fatalf("R1 must retain refusal, notice and switch, not the oversized proposal: relaxed=%t window=%d..%d err=%v", p.FloorRelaxed, p.Window.FirstSeq, p.Window.LastSeq, err)
	}
}

// On reopen a switch is due even though the prior proposal ended in a
// refusal. The first admission commits OriginTurn; the retry still owes the
// same progress, not a second copy of the refusal in the physical window.
func TestEpochTailSwitchPinsOversizedGate(t *testing.T) {
	const reason = "Completion gate rejected completion: tests failed."
	for _, mode := range []string{"switch and retry", "unread steer", "no post-gate row", "fenced correction only"} {
		t.Run(mode, func(t *testing.T) {
			correction := reason + "\n  output tail:\n```\n"
			if mode == "fenced correction only" {
				correction = "```\n" + reason + "\n"
			}
			feedback := presentFeedback(correction+strings.Repeat(`"`, MaxDetailedFeedbackBytes), config.ProfileDetailed)
			s := &steerTestStore{memoryStore: newState("pinned-gate")}
			if mode == "unread steer" {
				// Applied before restart, but no observation receipt for it.
				s.enqueueSteer(s.state.ID, "check the regression")
				if _, err := s.PersistSteer(t.Context(), s.steers[0]); err != nil {
					t.Fatal(err)
				}
			}
			s.messages = append(s.messages,
				protocol.Message{Role: "assistant", Content: "done"},
				protocol.Message{Role: "user", Origin: protocol.OriginCompletionBlocked, Content: feedback},
			)
			if mode != "no post-gate row" {
				s.messages = append(s.messages,
					protocol.Message{Role: "user", Origin: protocol.OriginRuntimeNotice, Content: "job completed"},
					protocol.Message{Role: "user", Origin: protocol.OriginDeadline, Content: "time remaining"},
				)
			}
			p := &flakyProvider{script: []any{protocol.ProviderResponse{}, answerOf("repaired")}}
			m := testModel(testRef, p)
			m.Context, m.Output = 8000, 1000
			loop := Loop{Store: s, Models: map[config.ModelRef]Model{testRef: m}, Tools: fakeTools{}}
			res, err := loop.Run(t.Context(), s.state.ID, Options{Session: testRef, MaxSteps: 1})
			if mode != "switch and retry" {
				if !errors.Is(err, window.ErrOverflow) || len(p.seen) != 0 || len(s.requests) != 0 {
					t.Fatalf("unsafe relaxation: err=%v sends=%d envelopes=%d", err, len(p.seen), len(s.requests))
				}
				return
			}
			if err != nil || res.Final != "repaired" || len(p.seen) != 2 || len(s.requests) != 2 || len(s.messages) != 7 || s.messages[5].Origin != protocol.OriginTurn {
				t.Fatalf("final=%q sends=%d envelopes=%d rows=%d err=%v", res.Final, len(p.seen), len(s.requests), len(s.messages), err)
			}
			for i, req := range p.seen {
				state, msgs, env := taskBlock(req), req.Messages, s.requests[i]
				if strings.Count(state, reason) != 1 || strings.Contains(state, "output tail:") || !strings.Contains(state, "Causal repair ledger:") ||
					slices.ContainsFunc(msgs, func(m protocol.Message) bool { return m.Origin == protocol.OriginCompletionBlocked }) {
					t.Fatalf("attempt %d did not pin compact feedback exactly once", i)
				}
				if *env.FirstSeq != 3 || *env.LastSeq != 5 || len(msgs) < 3 || !reflect.DeepEqual(msgs[len(msgs)-3:], s.messages[3:6]) {
					t.Fatalf("attempt %d lost post-gate notices or switch: window %d..%d", i, *env.FirstSeq, *env.LastSeq)
				}
			}
			step := replayAll(t, s.memoryStore)[0]
			if !hasRule(step.Decisions, RuleWindowFloorRelaxed) || !hasRule(step.Decisions, RuleTurnBoundary) {
				t.Fatal("missing replayable gate relaxation or switch")
			}
		})
	}
}

func TestEpochWorkerNoticesCannotHideTrimmedToolGroup(t *testing.T) {
	s := newState("worker-notices")
	s.messages = append(s.messages,
		protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call("read", "read_file", `{}`)}},
		protocol.Message{Role: "tool", ToolCallID: "read", Name: "read_file", Content: "unread result"},
	)
	for range 3 {
		s.messages = append(s.messages, protocol.Message{Role: "user", Origin: protocol.OriginWorkerMessage, Content: strings.Repeat("a", 8192)})
	}
	s.messages = append(s.messages, protocol.Message{Role: "user", Origin: protocol.OriginWorkerMessage, Content: "done"})
	cand, m := epochModel(8000)
	for _, mode := range []string{"live", "reopen"} {
		t.Run(mode, func(t *testing.T) {
			r := &run{}
			if mode == "live" {
				for i, msg := range s.messages {
					r.appendRow(int64(i), msg)
				}
				if _, err := r.groups(cand.Context); err != nil {
					t.Fatal(err)
				}
			} else if err := r.loadBatch(t.Context(), s, s.state.ID, nil, cand.Context, 1); err != nil {
				t.Fatal(err)
			}
			if r.transcript[0].Seq <= 2 {
				t.Fatal("fixture did not trim the read group")
			}
			project := func() (candidateProjection, error) {
				c := canonicalStepInput{State: protocol.Message{Role: "user", Content: "goal"}}
				p, _, err := projectCandidateForSend(r, cand, m, Options{}, c, r.transcript, noRepair, -1, -1, false)
				return p, err
			}
			if p, err := project(); !errors.Is(err, window.ErrOverflow) {
				t.Fatalf("sent notices in place of the trimmed result: first=%d err=%v", p.Window.FirstSeq, err)
			}
			r.appendRow(nextTranscriptSeq(r.transcript), protocol.Message{Role: "user", Origin: protocol.OriginSteer, Content: "start over"})
			if p, err := project(); err != nil || p.Window.Messages[len(p.Window.Messages)-1].Origin != protocol.OriginSteer {
				t.Fatalf("new input did not supersede the old exchange: %v", err)
			}
		})
	}
}

func TestEpochNoticeCannotReplaceUnreadToolGroup(t *testing.T) {
	cand, m := epochModel(32000)
	for _, mode := range []string{"notice only", "pending delta", "new head", "switch", "admitted delta", "admitted switch"} {
		t.Run(mode, func(t *testing.T) {
			r := &run{epoch: &runContextEpoch{number: 2}}
			r.epoch.reset(taskstate.RenderBlock("goal", r.ts, nil), nil, 0)
			r.appendRow(0, protocol.Message{Role: "user", Content: "goal"})
			r.appendAssistant(1, protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call("read", "read_file", `{}`)}}, epochRef, protocol.Echo{})
			r.appendRow(2, protocol.Message{Role: "tool", ToolCallID: "read", Name: "read_file", Content: strings.Repeat("abc", 2000)})
			r.appendRow(3, protocol.Message{Role: "user", Origin: protocol.OriginRuntimeNotice, Content: "job completed"})
			r.appendRow(4, protocol.Message{Role: "user", Origin: protocol.OriginDeadline, Content: "time remaining"})
			var c canonicalStepInput
			switch mode {
			case "pending delta", "new head":
				r.ts.Brief = "edited"
				c.currentOnly = mode == "new head"
			case "switch":
				c.turn = true
			case "admitted delta":
				r.ts.Brief = "edited"
				c.bindEpoch(r, "goal", taskstate.RenderBlock("goal", r.ts, nil))
				r.appendRow(5, c.pending.Msg)
				c.admittedDelta(r, 5)
			case "admitted switch":
				r.appendRow(5, protocol.Message{Role: "user", Origin: protocol.OriginTurn, Content: protocol.TurnContent})
			}
			c.bindEpoch(r, "goal", taskstate.RenderBlock("goal", r.ts, nil))
			project := func() (candidateProjection, error) {
				p, _, err := projectCandidateForSend(r, cand, m, Options{}, c, r.transcript, noRepair, -1, -1, true)
				return p, err
			}
			r.transcriptCap = map[config.ModelRef]int{epochRef: 512}
			if p, err := project(); !errors.Is(err, window.ErrOverflow) {
				t.Fatalf("notice-only window %d..%d: %v", p.Window.FirstSeq, p.Window.LastSeq, err)
			}
			r.transcriptCap[epochRef] = 3000
			if p, err := project(); err != nil || p.Window.FirstSeq > 1 || !slices.ContainsFunc(p.Window.Messages, func(m protocol.Message) bool {
				return m.ToolCallID == "read" && m.Content == r.transcript[2].Msg.Content
			}) {
				t.Fatalf("affordable exchange lost: first=%d err=%v", p.Window.FirstSeq, err)
			}
			r.appendRow(nextTranscriptSeq(r.transcript), protocol.Message{Role: "user", Origin: protocol.OriginSteer, Content: "start over"})
			r.transcriptCap[epochRef] = 512
			if p, err := project(); err != nil || p.Window.FirstSeq <= 2 || !slices.ContainsFunc(p.Window.Messages, func(m protocol.Message) bool { return m.Origin == protocol.OriginSteer }) {
				t.Fatalf("new external input did not release the old group: first=%d err=%v", p.Window.FirstSeq, err)
			}
		})
	}
}

func TestEpochTailFollowsTheAdmittedCandidate(t *testing.T) {
	const backup config.ModelRef = "test/warm"
	for _, mode := range []string{"503 then warm", "503 then current", "empty retry", "cache refusal", "both candidates reanchor"} {
		t.Run(mode, func(t *testing.T) {
			s := &epochTestStore{memoryStore: newState("failover")}
			s.ts = taskstate.State{Version: 7, Brief: "new criterion"}
			s.messages = append(s.messages, protocol.Message{Role: "user", Content: "continue"})
			p := &flakyProvider{script: []any{unavailable(protocol.ReasonServerError, 503, 0), answerOf("ok")}}
			primary, other := testModel(testRef, p), testModel(backup, p)
			s.pin = session.ContextEpoch{State: taskstate.State{Brief: "old"}, Route: primary.WireRouteDigest()}
			if mode == "503 then warm" {
				s.pin.Route = other.WireRouteDigest()
			} else if mode == "empty retry" {
				p.script[0] = protocol.ProviderResponse{}
			} else if mode == "cache refusal" {
				p.script[0] = &protocol.ProviderError{Class: protocol.ClassBadRequest, Status: 400, Reason: protocol.ReasonCacheUnsupported}
			} else if mode == "both candidates reanchor" {
				primary.CacheTTL = "off"
			}
			base, current := taskstate.Render("goal", s.pin.State, nil), taskstate.Render("goal", s.ts, nil)
			l := Loop{Store: s, Models: map[config.ModelRef]Model{testRef: primary, backup: other}, Tools: fakeTools{}}
			res, err := l.Run(t.Context(), s.state.ID, Options{Session: testRef, Failover: []config.ModelRef{backup}, Interactive: true})
			if err != nil || res.Final != "ok" || len(p.seen) != 2 || len(s.requests) != 2 {
				t.Fatalf("requests=%d, %v", len(p.seen), err)
			}
			firstWarm := mode != "503 then warm" && mode != "both candidates reanchor"
			lastWarm := mode == "503 then warm" || mode == "empty retry"
			count := 3
			if firstWarm || lastWarm {
				count++
			}
			if len(s.messages) != count || s.messages[count-1].Content != "ok" || s.requests[0].State != session.RequestUnknown ||
				s.requests[1].AnsweredSeq == nil || *s.requests[1].AnsweredSeq != int64(count-1) {
				t.Fatalf("wrong durable tail: rows=%d want=%d", len(s.messages), count)
			}
			if count == 4 && !session.MatchesContextDelta(s.messages[2], base, current) {
				t.Fatal("the admitted update was lost or duplicated")
			}
			for i, warm := range []bool{firstWarm, lastWarm} {
				req := p.seen[i]
				last := req.Messages[len(req.Messages)-1]
				want, tip := current, int64(1)
				if warm {
					want, tip = base, 2
					if !session.MatchesContextDelta(last, base, current) {
						t.Fatalf("attempt %d lost its required update", i)
					}
				} else if i == 1 && firstWarm {
					// A 503/400 is not proof of non-delivery. That admitted
					// request owns a real transcript row, not a speculative one.
					tip = 2
					if last.Content != session.RetiredContextDelta {
						t.Fatal("lost the history of a previously sent request")
					}
				} else if last.Content != "continue" {
					t.Fatal("a discarded projection left a phantom row")
				}
				if *s.requests[i].LastSeq != tip || *s.requests[i].FirstSeq != 0 || taskBlock(req) != want || len(req.Messages) != int(tip)+3 {
					t.Fatalf("attempt %d window or prefix mismatch", i)
				}
			}
		})
	}
}

func TestEpochTailBeforeModelCallAndAbort(t *testing.T) {
	for _, mode := range []string{"replace", "undo", "route change", "hook abort", "admission failure"} {
		t.Run(mode, func(t *testing.T) {
			s := &epochTestStore{memoryStore: newState("hook")}
			s.messages = append(s.messages, protocol.Message{Role: "assistant", Content: "previous model"})
			s.ts = taskstate.State{Version: 7, Brief: "never projected"}
			p := &scriptedProvider{responses: []protocol.ProviderResponse{answerOf("done")}}
			m := testModel(testRef, p)
			s.pin = session.ContextEpoch{State: taskstate.State{Brief: "original"}, Route: m.WireRouteDigest()}
			before := taskstate.Render("goal", s.pin.State, nil)
			if mode == "route change" {
				m.RouteDigest = digestOf([]byte("another model"))
			}
			if mode == "admission failure" {
				s.admitErr = session.ErrTaskStateConflict
			}
			var events eventLog
			l := Loop{Store: s, Models: map[config.ModelRef]Model{testRef: m}, Tools: fakeTools{}, Emit: events.emit}
			l.DebugBoundary = func(_ context.Context, b DebugBoundary) error {
				if b.Event != "BeforeModelCall" {
					return nil
				}
				if len(s.messages) != 2 {
					t.Fatal("preview touched the durable tail before the hook")
				}
				if mode == "hook abort" {
					return errors.New("stop before admission")
				}
				brief := "only the final criterion"
				if mode == "undo" {
					brief = "original"
				}
				s.queue(taskstate.Edit{Brief: &brief})
				return nil
			}
			res, err := l.Run(t.Context(), s.state.ID, Options{Session: testRef, Interactive: true})
			turns := 0
			for _, event := range events.of("session.message") {
				if event["origin"] == protocol.OriginTurn {
					turns++
				}
			}
			if mode == "hook abort" || mode == "admission failure" {
				if err == nil || len(p.seen) != 0 || turns != 0 || len(s.messages) != 2 || len(s.requests) != 0 {
					t.Fatalf("unadmitted tail: err=%v rows=%d turns=%d sends=%d", err, len(s.messages), turns, len(p.seen))
				}
				return
			}
			if err != nil || res.Final != "done" || turns != 1 || len(p.seen) != 1 || len(s.requests) != 1 {
				t.Fatalf("turns=%d requests=%d err=%v", turns, len(p.seen), err)
			}
			wire := p.seen[0].Messages
			current := taskstate.Render("goal", s.ts, nil)
			turn, head := 2, current
			if mode == "replace" {
				turn, head = 3, before
				if !session.MatchesContextDelta(s.messages[2], before, current) || strings.Contains(s.messages[2].Content, "never projected") {
					t.Fatal("hook did not replace the speculative update")
				}
			}
			if len(s.messages) != turn+2 || *s.requests[0].LastSeq != int64(turn) || s.messages[turn].Origin != protocol.OriginTurn ||
				s.messages[turn+1].Role != "assistant" || taskBlock(p.seen[0]) != head || !reflect.DeepEqual(wire[2:], s.messages[:turn+1]) {
				t.Fatalf("wrong ordering: %d stored rows, expected turn at %d", len(s.messages), turn)
			}
		})
	}
}

// On the first attempt a concurrent child finishes between projection and
// BEGIN IMMEDIATE. Its notice must take the original delta's slot, without
// exposing the rolled-back envelope, repeating the hook or duplicating a turn.
func TestEpochTailRebasesAfterTerminalNoticeAdvance(t *testing.T) {
	ctx, dir := t.Context(), filepath.Join(t.TempDir(), "state")
	open := func() *session.Store {
		t.Helper()
		db, err := session.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		return db
	}
	db, peer := open(), open()
	for _, id := range []string{"parent", "child"} {
		if err := db.Create(ctx, session.Session{ID: id, Goal: "goal", Status: "created"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.AddRelation(ctx, session.Relation{ParentSessionID: "parent", ChildSessionID: "child", Kind: "subagent"}); err != nil {
		t.Fatal(err)
	}
	s := epochSQLiteStore{startHoldRun(t, db, "parent", "run", "inspect", nil)}
	if _, err := s.PutTaskState(ctx, "parent", TaskStateChange{Reason: taskstate.ReasonUser, Next: taskstate.State{Brief: "edited"}}); err != nil {
		t.Fatal(err)
	}
	last, _, err := s.AppendMessage(ctx, "parent", protocol.Message{Role: "assistant", Content: "earlier producer"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	fi := fiAdmissionStore{realSQLiteAgentStore: s.realSQLiteAgentStore, owner: s.owner, before: func(a session.RequestAdmission) {
		ids = append(ids, a.RequestID)
		if len(a.Tail) != 2 || !session.IsContextDelta(a.Tail[0].Message) || a.Tail[1].Message.Origin != protocol.OriginTurn ||
			a.Tail[0].Seq != last+int64(len(ids)) || a.Tail[1].Seq != *a.LastSeq || a.PrevUserSeq != nil {
			t.Fatalf("attempt %d: wrong proposed delta/turn positions", len(ids))
		}
		if len(ids) == 1 {
			status := "completed"
			if err := peer.Update(ctx, "child", session.Patch{Status: &status}); err != nil {
				t.Fatal(err)
			}
		}
	}}
	store := struct {
		fiAdmissionStore
		contextEpochStore
	}{fi, s}
	p := &scriptedProvider{responses: []protocol.ProviderResponse{answerOf("done")}}
	hooks := 0
	l := Loop{Store: store, Models: testModels(p), Tools: fakeTools{}, DebugBoundary: func(_ context.Context, b DebugBoundary) error {
		if b.Event == "BeforeModelCall" {
			hooks++
		}
		return nil
	}}
	res, err := l.Run(ctx, "parent", Options{Session: testRef, RunID: "run", RecoveryOwner: s.owner, Interactive: true})
	if err != nil || res.Final != "done" || hooks != 1 || len(ids) != 2 || len(p.seen) != 1 {
		t.Fatalf("hooks=%d admissions=%d sends=%d err=%v", hooks, len(ids), len(p.seen), err)
	}
	wire := p.seen[0].Messages
	checkNoticeRollback(t, peer, ids[:1])
	checkNoticeDelivery(t, peer, ids[1], wire, 1)
	env, err := peer.Request(ctx, ids[1])
	if err != nil || *env.FirstSeq != 0 || *env.LastSeq != last+3 || *env.AnsweredSeq != last+4 || env.PrevUserSeq != nil {
		t.Fatalf("bad readmission: %+v, %v", env, err)
	}
	var rows []window.Entry
	if err := s.Transcript(ctx, "parent", 0, func(seq int64, m protocol.Message) error {
		rows = append(rows, window.Entry{Seq: seq, Msg: m})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := window.Groups(rows); err != nil || int64(len(rows)) != last+5 || rows[0].Seq != 0 || rows[last+1].Msg.Origin != protocol.OriginRuntimeNotice ||
		!session.MatchesContextDelta(rows[last+2].Msg, taskBlock(p.seen[0]), taskstate.Render("goal", taskstate.State{Brief: "edited"}, nil)) ||
		rows[last+3].Msg.Origin != protocol.OriginTurn || rows[last+4].Msg.Content != "done" {
		t.Fatalf("notice/delta/turn/answer mismatch: %d rows, %v", len(rows), err)
	}
	for i, row := range rows[:len(rows)-1] {
		if !reflect.DeepEqual(row.Msg, wire[2+i]) {
			t.Fatalf("wire and storage disagree at seq %d", row.Seq)
		}
	}
}

type epochSQLiteStore struct{ holdSQLiteStore }

func (s epochSQLiteStore) LoadContextEpoch(ctx context.Context, _ string) (session.ContextEpoch, error) {
	return s.s.LoadContextEpoch(ctx, s.owner)
}
func (s epochSQLiteStore) AppendAnchoredAnswer(ctx context.Context, _, request string, msg protocol.Message, display string, usage *protocol.Usage, version int64) (int64, error) {
	return s.s.AppendAnchoredAnswer(ctx, s.owner, request, msg, display, usage, version)
}

func TestEpochCutPersistsAcrossReopenAndExpansion(t *testing.T) {
	ctx, dir := t.Context(), filepath.Join(t.TempDir(), "state")
	const id = "epoch-cut"
	db, err := session.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if err := db.Create(ctx, session.Session{ID: id, Status: "created", Goal: "inspect"}); err != nil {
		t.Fatal(err)
	}
	p := &scriptedProvider{responses: []protocol.ProviderResponse{
		toolStep(call("early", toolNoteWrite, `{"text":"keep the receipt"}`)),
		toolStep(call("later", "list_dir", `{"path":"."}`)), answerOf("done"), answerOf("cut"), answerOf("expanded"),
	}}
	m := testModel(testRef, p)
	m.Context, m.Output, m.RouteDigest = 64000, 1000, digestOf([]byte("route"))
	runTurn := func(key string) epochSQLiteStore {
		t.Helper()
		s := epochSQLiteStore{startHoldRun(t, db, id, key, key, nil)}
		l := Loop{Store: s, Models: map[config.ModelRef]Model{testRef: m}, Tools: fakeTools{}}
		if r, err := l.Run(ctx, id, Options{RunID: key, RecoveryOwner: s.owner, Session: testRef, Interactive: true, MaxSteps: 4}); err != nil || r.Status != StatusCompleted {
			t.Fatalf("%s: %s %v", key, r.Status, err)
		}
		return s
	}
	resize := func(s epochSQLiteStore, target int) taskstate.State {
		t.Helper()
		state, err := s.TaskState(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		state.WorkingTokens = target
		state.Version, err = s.PutTaskState(ctx, id, TaskStateChange{Reason: taskstate.ReasonUser, Next: state})
		if err != nil {
			t.Fatal(err)
		}
		return state
	}
	first := runTurn("initial")
	if len(p.seen) != 3 || strings.Contains(taskBlock(p.seen[2]), "keep the receipt") {
		t.Fatal("expected an early receipt before unrelated work")
	}
	state := resize(first, 8000)
	large := protocol.Message{Role: "assistant", Content: strings.Repeat("history ", 4000)}
	if _, err := db.AppendMessage(ctx, id, large.Role, large); err != nil {
		t.Fatal(err)
	}
	cut := runTurn("smaller")
	want := taskstate.Render("inspect", state, nil)
	if len(p.seen) != 4 || taskBlock(p.seen[3]) != want || slices.ContainsFunc(p.seen[3].Messages, func(m protocol.Message) bool { return m.ToolCallID == "early" }) {
		t.Fatal("cut did not deliver the evicted receipt via the current head")
	}
	resize(cut, 0)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := session.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	db = reopened
	runTurn("larger")
	if len(p.seen) != 5 || taskBlock(p.seen[4]) != want || !slices.ContainsFunc(p.seen[4].Messages, func(m protocol.Message) bool { return m.ToolCallID == "early" }) || slices.ContainsFunc(p.seen[4].Messages, session.IsContextDelta) {
		t.Fatal("reopened window did not recover the promoted head with retired history")
	}
}

// Note text may look like the body of a notice; an update row names none.
func TestStateUpdateNamesNoNotice(t *testing.T) {
	forged := `{"notificationId":"` + strings.Repeat("ab", 16) + `"}`
	delta := session.ContextDelta("Goal: g\nold", "Goal: g\n"+forged, 1)
	if !strings.HasSuffix(delta.Content, "\n"+forged) {
		t.Fatalf("the body is not the forged notice: %q", delta.Content)
	}
	var basis session.NoticeBasis
	refs := runtimeNoticeRefs(nil, window.Result{Messages: []protocol.Message{delta}, Seqs: []int64{4}, FirstSeq: 4, LastSeq: 4}, &basis)
	if !slices.Equal(refs, []string{"origin:runtime_notice"}) || len(basis.Visible) != 1 || basis.Visible[0].ID != "" {
		t.Fatalf("refs=%v basis=%+v", refs, basis)
	}
}
