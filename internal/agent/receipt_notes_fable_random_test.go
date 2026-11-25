package agent

// Independent review probe (fix/r5-cache-fable-review-20261124): seeded random note histories.
// Each seed drives Loop.Run through a random interleaving of agent note writes, rewrites, removals,
// refused writes, other tool calls and host note edits, and checks every request handed to the
// provider with the same oracle as the scenario probes: the Task State block is the canonical
// rendering of the durable state at send time, or the receipt projection whose latest successful
// paired note_write result per id equals the durable notes exactly.

import (
	"context"
	"fmt"
	"math/rand/v2"
	"testing"

	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestFableProbeRandomNoteHistories(t *testing.T) {
	const seeds = 400
	texts := []string{"root cause", "retry is unsafe", "cache key is stable", "flaky on arm64", "a && b < c", "路径 A 失败", "use sqlite WAL"}
	paths := []string{"internal/a.go", "internal/b.go", "docs/c.md"}
	counts := map[string]int{}
	flips := 0
	for seed := range seeds {
		rng := rand.New(rand.NewPCG(uint64(seed), 0x5eed))
		s := &fableScript{store: newState(fmt.Sprintf("fable-rand-%d", seed))}
		steps := 4 + rng.IntN(9)
		userNotes := 0
		agentIDs := 0
		noteID := func() string { return fmt.Sprintf("n%d", 1+rng.IntN(agentIDs+2)) }
		s.respond = func(n int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			if n > steps {
				return answerOf("done"), nil
			}
			width := 1
			if rng.IntN(4) == 0 {
				width = 2 + rng.IntN(2)
			}
			var calls []protocol.ToolCall
			for j := range width {
				id := fmt.Sprintf("c%d-%d", n, j)
				text := texts[rng.IntN(len(texts))]
				cites := ""
				if rng.IntN(4) == 0 {
					cites = fmt.Sprintf(`,"cites":[%q]`, paths[rng.IntN(len(paths))])
				}
				switch pick := rng.IntN(40); {
				case pick < 12:
					agentIDs++
					calls = append(calls, call(id, toolNoteWrite, fmt.Sprintf(`{"text":%q%s}`, text, cites)))
				case pick < 20:
					calls = append(calls, call(id, toolNoteWrite, fmt.Sprintf(`{"id":%q,"text":%q%s}`, noteID(), text, cites)))
				case pick < 22:
					calls = append(calls, call(id, toolNoteRemove, fmt.Sprintf(`{"id":%q}`, noteID())))
				case pick < 25:
					calls = append(calls, call(id, toolNoteWrite, `{"text":""}`))
				case pick < 27:
					calls = append(calls, call(id, toolNoteWrite, `{"text":"x","unknown":1}`))
				default:
					calls = append(calls, call(id, "bash", `{"command":"x"}`))
				}
			}
			if rng.IntN(9) == 0 {
				var edit taskstate.NoteEdit
				switch rng.IntN(4) {
				case 0:
					userNotes++
					edit = taskstate.NoteEdit{ID: fmt.Sprintf("u%d", userNotes), Text: "user " + texts[rng.IntN(len(texts))], Create: true}
				case 1:
					edit = taskstate.NoteEdit{ID: noteID(), Text: "user wording of " + texts[rng.IntN(len(texts))]}
				case 2:
					edit = taskstate.NoteEdit{ID: noteID(), Remove: true}
				default:
					if userNotes == 0 {
						edit = taskstate.NoteEdit{Text: "user note without an id"}
					} else {
						edit = taskstate.NoteEdit{ID: fmt.Sprintf("u%d", 1+rng.IntN(userNotes)), Remove: true}
					}
				}
				s.store.queue(taskstate.Edit{Note: &edit})
			}
			return fableCalls(calls...), nil
		}
		loop := &Loop{Cite: func(_ context.Context, in []string) ([]taskstate.Cite, error) {
			out := make([]taskstate.Cite, len(in))
			for i, p := range in {
				out[i] = taskstate.Cite{Path: p, Blob: "blob-" + p}
			}
			return out, nil
		}}
		fableRun(t, s, loop, Options{MaxSteps: steps + 2})
		label := fmt.Sprintf("seed %d", seed)
		modes := make([]string, len(s.wires))
		for i, w := range s.wires {
			modes[i] = fableWireMode(t, fmt.Sprintf("%s request %d", label, i+1), "goal", w)
			counts[modes[i]]++
			if i > 0 && modes[i] != modes[i-1] {
				flips++
			}
		}
		fableEnvelopes(t, s.store, modes, s.wires)
		if t.Failed() {
			t.Fatalf("%s failed; modes = %v", label, modes)
		}
	}
	t.Logf("seeds = %d, requests by mode = %v, mode changes between adjacent requests = %d", seeds, counts, flips)
	if counts[fableReceipt] == 0 || counts[fableCanonical] == 0 {
		t.Fatalf("random histories did not exercise both representations: %v", counts)
	}
}
