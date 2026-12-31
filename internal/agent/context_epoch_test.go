package agent

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"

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

type epochTestStore struct{ *memoryStore }

func (s epochTestStore) ContextBaseline(ctx context.Context, id string) (taskstate.State, error) {
	return s.TaskState(ctx, id)
}

// Once the window loses the first note receipt, the new head must survive
// both another note and a host edit. Test the messages the provider sees,
// including a prefix-bound Echo, not just the reported cache policy.
func TestAnsweredWindowCutRestartsStableState(t *testing.T) {
	store := epochTestStore{newState("cache-window")}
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
	r.advanceEpoch(window.Result{FirstSeq: 1}, current)
	if !session.IsContextDelta(r.transcript[1].Msg) {
		t.Fatal("retired an update still needed beside its head")
	}
	r.advanceEpoch(window.Result{FirstSeq: 2}, current)
	cand, m := epochModel(32000)
	block, err := (&Loop{}).epochInput(t.Context(), "test", "current", r, current)
	if err != nil {
		t.Fatal(err)
	}
	proj, _, err := projectCandidate(r, cand, m, Options{}, canonicalStepInput{State: protocol.Message{Role: "user", Content: block.Text}, StateRefs: block.ItemRefs}, r.transcript, noRepair, -1)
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
