package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/protocol"
)

var stateUpdateRE = regexp.MustCompile(`(?s)^\[runtime\] Task State update for run epoch \d+\. This replaces earlier updates to this block\. In the original Task State block, after line (\d+) replace (\d+) lines with (\d+) lines:\n(.*)$`)

// effectiveState is the Task State a request expresses: its block, with the last update applied.
func effectiveState(t *testing.T, ms []protocol.Message) (string, bool) {
	t.Helper()
	state, delta := "", ""
	for _, m := range ms {
		if state == "" && m.Role == "user" && strings.HasPrefix(m.Content, taskstate.BlockHeader) {
			state = m.Content
		}
		if m.Origin == protocol.OriginRuntimeNotice && strings.HasPrefix(m.Content, "[runtime] Task State update") {
			delta = m.Content
		}
	}
	if state == "" {
		t.Fatal("no Task State block")
	}
	if delta == "" {
		return state, false
	}
	p := stateUpdateRE.FindStringSubmatch(delta)
	if p == nil {
		t.Fatalf("update not understood: %q", delta)
	}
	from, _ := strconv.Atoi(p[1])
	n, _ := strconv.Atoi(p[2])
	lines := strings.Split(state, "\n")
	out := append([]string{}, lines[:from]...)
	count, _ := strconv.Atoi(p[3])
	if count > 0 || p[4] != "" {
		replacement := strings.Split(p[4], "\n")
		if len(replacement) != count {
			t.Fatalf("update declares %d replacement lines, got %d", count, len(replacement))
		}
		out = append(out, replacement...)
	}
	return strings.Join(append(out, lines[from+n:]...), "\n"), true
}

// An empty replacement and a single blank line differ even when their joined bytes are identical.
func TestStateUpdatePreservesBlankLines(t *testing.T) {
	base := taskstate.Render("alpha\nbeta\ngamma", taskstate.State{}, nil)
	for _, goal := range []string{"alpha\ngamma", "alpha\n\ngamma", "alpha\n\n\ngamma", "alpha\nbeta\n\ngamma"} {
		want := taskstate.Render(goal, taskstate.State{}, nil)
		got, _ := effectiveState(t, []protocol.Message{{Role: "user", Content: base}, session.ContextDelta(base, want, 1)})
		if got != want {
			t.Errorf("update produced %q, want %q", got, want)
		}
	}
}

// The fixtures use unique call IDs. A visible receipt contributes only after the last update
// and only if its assistant group belongs to this baseline, even across Run boundaries. A
// fresh-head answer can itself call note_write, so the persisted floor is inclusive.
func (p *stateOracle) writtenNotes(ctx context.Context, ms []protocol.Message) map[string]taskstate.Note {
	var active map[string]bool
	notes := map[string]taskstate.Note{}
	for i := len(ms) - 1; i >= 0; i-- {
		m := ms[i]
		if m.Origin == protocol.OriginRuntimeNotice && (strings.HasPrefix(m.Content, "[runtime] Task State update") || m.Content == session.RetiredContextDelta) {
			break
		}
		if m.Role != "tool" || m.Name != "note_write" {
			continue
		}
		if active == nil {
			active = map[string]bool{}
			floor := countRows(p.t, p.e, `SELECT context_base_seq FROM sessions WHERE id=?`, p.id)
			if err := p.e.store.EachMessageFrom(ctx, p.id, int64(floor), func(row session.Message) error {
				if row.Role != "assistant" {
					return nil
				}
				var answer protocol.Message
				if err := json.Unmarshal(row.JSON, &answer); err != nil {
					return err
				}
				for _, c := range answer.ToolCalls {
					if c.Name == "note_write" {
						active[c.ID] = true
					}
				}
				return nil
			}); err != nil {
				p.t.Fatal(err)
			}
		}
		var result struct{ Note *taskstate.Note }
		// A hook may append feedback behind the receipt. Only the newest write to an ID wins.
		if active[m.ToolCallID] && json.NewDecoder(strings.NewReader(m.Content)).Decode(&result) == nil && result.Note != nil {
			if _, newer := notes[result.Note.ID]; !newer {
				notes[result.Note.ID] = *result.Note
			}
		}
	}
	return notes
}

type stateOracle struct {
	t        *testing.T
	e        *Engine
	id, goal string
	next     func(n int) protocol.ProviderResponse
	edit     func(n int)
	n        int
	deltas   int
	folded   int
	bad      int
	last     int
	own      int
}

func (p *stateOracle) Model() string { return "oracle" }

func (p *stateOracle) Complete(ctx context.Context, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	p.n++
	ts, err := p.e.loadTaskState(ctx, p.id)
	if err != nil {
		p.t.Error(err)
	}
	got, viaDelta := effectiveState(p.t, req.Messages)
	if viaDelta {
		p.deltas++
	}
	goalSent := false
	for _, m := range req.Messages {
		goalSent = goalSent || m.Role == "user" && m.Origin == "" && m.Content == p.goal
	}
	if !goalSent {
		p.folded++
	}
	written := p.writtenNotes(ctx, req.Messages)
	want, rest := taskstate.Render(p.goal, ts, nil), ts
	rest.Notes = nil
	for _, n := range ts.Notes {
		if receipt, ok := written[n.ID]; !ok {
			rest.Notes = append(rest.Notes, n)
		} else if delete(written, n.ID); !reflect.DeepEqual(receipt, n) {
			p.t.Errorf("request %d shows note %+v, want %+v", p.n, receipt, n)
		}
	}
	if len(written) > 0 {
		p.t.Errorf("request %d shows notes the thread no longer holds: %v", p.n, written)
	}
	if got != want && got == taskstate.Render(p.goal, rest, nil) {
		p.own++
		got = want
	}
	if got != want {
		p.bad++
		if p.bad < 3 {
			p.t.Errorf("request %d (via update: %v) expresses\n%s\nwant\n%s", p.n, viaDelta, got, want)
		}
	}
	p.edit(p.n)
	r := p.next(p.n)
	r.Usage = protocol.Usage{PromptTokens: 5, CompletionTokens: 2, TotalTokens: 7}
	return r, nil
}

// Whatever a run and its host do to the notes, units and brief, and whatever the window drops, every
// request expresses exactly the durable Task State: its block, the last update row, and the results of the
// note_write calls after it.
func TestRequestsExpressTheDurableState(t *testing.T) {
	const seeds = 20
	total, viaDelta, slid, own := 0, 0, 0, 0
	for seed := int64(1); seed <= seeds; seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			rng := rand.New(rand.NewSource(seed))
			contextSize := []int{32000, 64000}[seed%2]
			useGlobalConfig(t, strings.ReplaceAll(modelConfig(""), `"context": 8000`, fmt.Sprintf(`"context": %d`, contextSize)))
			e, root := gitEngine(t)
			if err := os.WriteFile(filepath.Join(root, "big.txt"), []byte(strings.Repeat("a line of a big file\n", 700)), 0o600); err != nil {
				t.Fatal(err)
			}
			h := newTestSession(t, e, "Check the files")
			notes, units := 0, 0
			p := &stateOracle{t: t, e: e, id: h.ID, goal: "Check the files"}
			p.edit = func(int) {
				var edit TaskStateEdit
				switch rng.Intn(8) {
				case 0:
					brief := fmt.Sprint("criterion ", rng.Intn(100))
					edit.Brief = &brief
				case 1:
					edit.Note = &taskstate.NoteEdit{Text: fmt.Sprint("user note ", rng.Intn(100))}
				case 2:
					// Also the note this step writes: the edit applies before the next request.
					edit.Note = &taskstate.NoteEdit{ID: fmt.Sprint("n", 1+rng.Intn(notes+2)), Remove: true}
				default:
					return
				}
				if _, err := e.EditTaskState(context.Background(), h.ID, edit); err != nil {
					t.Error(err)
				}
			}
			p.next = func(n int) protocol.ProviderResponse {
				call := func(name, args string) protocol.ProviderResponse {
					return toolCallResponse(fmt.Sprint("c", n), name, args)
				}
				if n >= p.last {
					return finalResponse("done")
				}
				switch rng.Intn(7) {
				case 0, 1:
					notes++
					return call("note_write", fmt.Sprintf(`{"text":"fact %d %s"}`, n, strings.Repeat("x", rng.Intn(300))))
				case 2:
					return call("note_write", fmt.Sprintf(`{"id":"n%d","text":"rewritten %d"}`, 1+rng.Intn(notes+1), n))
				case 3:
					return call("note_remove", fmt.Sprintf(`{"id":"n%d"}`, 1+rng.Intn(notes+1)))
				case 4:
					units++
					return call("work_unit_create", fmt.Sprintf(`{"id":"u%d","goal":"part %d"}`, units, n))
				case 5:
					return call("work_unit_update", fmt.Sprintf(`{"id":"u%d","status":"cancelled","summary":"no"}`, 1+rng.Intn(units+1)))
				}
				return call("read_file", `{"path":"big.txt"}`)
			}
			bindRef(e, "a", p)
			for turn := range 3 {
				p.last = p.n + 7
				opts := AgentOptions{ModelRef: "test/a", MaxSteps: 9, Interactive: rng.Intn(2) == 0}
				if turn > 0 {
					opts.Input = fmt.Sprint("go on ", turn)
				}
				res, err := e.RunAgent(context.Background(), h.ID, opts)
				// An open unit keeps the completion gate shut, so such a run ends at its step limit.
				if err != nil && !strings.Contains(err.Error(), "max steps") {
					t.Fatalf("status=%s err=%v", res.Status, err)
				}
				p.edit(0)
			}
			total, viaDelta, slid, own = total+p.n, viaDelta+p.deltas, slid+p.folded, own+p.own
		})
	}
	t.Logf("requests=%d expressed through an update=%d through own notes=%d with a slid window=%d", total, viaDelta, own, slid)
}

// failingAt fails one request of the model it stands for.
type failingAt struct {
	*stateOracle
	at    int
	class protocol.ErrorClass
	done  bool
}

func (p *failingAt) Complete(ctx context.Context, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	if p.n+1 == p.at && !p.done {
		p.done = true
		return protocol.ProviderResponse{}, classed(p.class)
	}
	return p.stateOracle.Complete(ctx, req)
}

// The same holds where a request is rebuilt or sent again: at the boundary before a model call, after a
// steer, on another model and after a capacity refusal.
func TestRebuiltRequestsExpressTheDurableState(t *testing.T) {
	note := tc("c1", "note_write", `{"text":"port is 8080"}`)
	edit := func(e *Engine, id string, edit TaskStateEdit) error {
		_, err := e.EditTaskState(context.Background(), id, edit)
		return err
	}
	brief := "revised criterion"
	for name, sc := range map[string]struct {
		first    []protocol.ToolCall
		feedback bool
		before   func(e *Engine, id, runID string) error // at the boundary before request 3
		class    protocol.ErrorClass                     // of the refusal of request 4
		during   *taskstate.NoteEdit                     // queued while request 1 runs, applied after its calls
	}{
		"several writes in one step": {first: []protocol.ToolCall{note, tc("c2", "note_write", `{"text":"host is a"}`), tc("c3", "note_write", `{"id":"n1","text":"port is 9090"}`)}},
		"hook feedback":              {first: []protocol.ToolCall{note}, feedback: true},
		"user rewrites the note": {first: []protocol.ToolCall{note}, before: func(e *Engine, id, _ string) error {
			return edit(e, id, TaskStateEdit{Note: &taskstate.NoteEdit{ID: "n1", Text: "the user's wording"}})
		}},
		"user removes the note": {first: []protocol.ToolCall{note}, before: func(e *Engine, id, _ string) error {
			return edit(e, id, TaskStateEdit{Note: &taskstate.NoteEdit{ID: "n1", Remove: true}})
		}},
		"user removes a new note at once": {first: []protocol.ToolCall{note}, during: &taskstate.NoteEdit{ID: "n1", Remove: true}},
		"user removes one of two at once": {first: []protocol.ToolCall{note, tc("c2", "note_write", `{"text":"host is a"}`)}, during: &taskstate.NoteEdit{ID: "n1", Remove: true}},
		"user edits the brief": {first: []protocol.ToolCall{note}, before: func(e *Engine, id, _ string) error {
			return edit(e, id, TaskStateEdit{Brief: &brief})
		}},
		"steer": {first: []protocol.ToolCall{note}, before: func(e *Engine, id, runID string) error {
			_, err := e.SteerAgent(context.Background(), id, runID, "Focus on the retry path.", "steer-1")
			return err
		}},
		"failover":         {first: []protocol.ToolCall{note}, class: protocol.ClassAvailability},
		"capacity refusal": {first: []protocol.ToolCall{note}, class: protocol.ClassCapacity},
	} {
		t.Run(name, func(t *testing.T) {
			// The oracle interprets main requests; handoffs are not main requests.
			useGlobalConfig(t, strings.ReplaceAll(modelConfig(`"failover": ["test/b"],"compaction":{"methodOrder":["trim"]}`), `"context": 8000`, `"context": 64000`))
			e, root := gitEngine(t)
			if err := os.WriteFile(filepath.Join(root, "big.txt"), []byte(strings.Repeat("a line of a big file\n", 700)), 0o600); err != nil {
				t.Fatal(err)
			}
			h := newTestSession(t, e, "Check the files")
			p := &stateOracle{t: t, e: e, id: h.ID, goal: "Check the files", edit: func(n int) {
				if n == 1 && sc.during != nil {
					if err := edit(e, h.ID, TaskStateEdit{Note: sc.during}); err != nil {
						t.Error(err)
					}
				}
			}}
			p.next = func(n int) protocol.ProviderResponse {
				switch {
				case n == 1:
					return toolCalls(sc.first...)
				case n < 6:
					return toolCallResponse(fmt.Sprint("r", n), "read_file", `{"path":"big.txt"}`)
				}
				return finalResponse("done")
			}
			calls, edited := 0, false
			if err := e.RegisterLifecycleHook(&platformHook{id: "scenario", events: []LifecycleEvent{LifecycleBeforeModelCall, LifecycleAfterToolCall}, fn: func(_ context.Context, r LifecycleRequest) (LifecycleResult, error) {
				if r.Event == LifecycleBeforeModelCall {
					if calls++; calls == 3 && sc.before != nil && !edited {
						edited = true
						if err := sc.before(e, h.ID, r.RunID); err != nil {
							t.Error(err)
						}
					}
				} else if sc.feedback && r.ToolName == "note_write" {
					return LifecycleResult{Decision: HookContinue, Feedback: "cite a file next time"}, nil
				}
				return LifecycleResult{Decision: HookContinue}, nil
			}}); err != nil {
				t.Fatal(err)
			}
			bindRef(e, "a", &failingAt{stateOracle: p, at: map[bool]int{true: 4}[sc.class != ""], class: sc.class})
			bindRef(e, "b", p)
			res, err := e.RunAgent(context.Background(), h.ID, AgentOptions{ModelRef: "test/a", MaxSteps: 9})
			if err != nil || res.Status != "completed" {
				t.Fatalf("status=%s err=%v", res.Status, err)
			}
			if sc.before != nil && !edited {
				t.Fatal("the edit never happened")
			}
			t.Logf("requests=%d updates=%d own=%d folded=%d", p.n, p.deltas, p.own, p.folded)
		})
	}
}
