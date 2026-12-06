package attention

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/internal/cogevo/monitor"
	"github.com/edynasty/LumenCortex/protocol"
)

type step struct {
	tool, cmd, result string
	ok                bool
}

var t0 = time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)

// session builds a stored session whose calls run one minute apart from start.
func session(id string, start time.Time, steps ...step) *corpus.Session {
	s := &corpus.Session{ID: id, Created: start, Calls: map[string]corpus.CallOutcome{}}
	s.Thread.ID = id
	s.Thread.Goal = "goal of " + id
	var seq int64
	add := func(m protocol.Message) {
		s.Msgs = append(s.Msgs, m)
		s.Seqs = append(s.Seqs, seq)
		seq++
	}
	add(protocol.Message{Role: "user", Content: s.Thread.Goal})
	for i, st := range steps {
		cid := fmt.Sprintf("%s-c%d", id, i)
		args, _ := json.Marshal(map[string]string{"command": st.cmd})
		add(protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: cid, Name: st.tool, Arguments: args}}})
		add(protocol.Message{Role: "tool", ToolCallID: cid, Name: st.tool, Content: st.result})
		s.Calls[cid] = corpus.CallOutcome{Known: true, OK: st.ok, At: start.Add(time.Duration(i+1) * time.Minute)}
	}
	s.Thread.UpdatedAt = start.Add(time.Duration(len(steps)+1) * time.Minute)
	s.Finish()
	return s
}

const numpyErr = "Traceback (most recent call last):\nModuleNotFoundError: No module named 'numpy'"

func failedAt(t *testing.T, s *corpus.Session) ([]monitor.Call, int) {
	t.Helper()
	calls := monitor.Calls(s)
	for i, c := range calls {
		if c.Outcome == monitor.Failed {
			return calls, i
		}
	}
	t.Fatalf("%s has no failed call", s.ID)
	return nil, -1
}

func choose(h *History, a Arm, st *State, calls []monitor.Call, i int) (Push, bool) {
	line := Cue(calls[i])
	return h.Choose(a, st, calls, i, h.Index.Search(Query(a, calls[i], line), Candidates))
}

func TestResolveFindsTheSuccessAndTheChangeBeforeIt(t *testing.T) {
	s := session("a", t0,
		step{"bash", "python run.py --fast", numpyErr, false},
		step{"read_file", "requirements.txt", "flask", true},
		step{"bash", "python run.py --fast", numpyErr, false},             // same class: the scan goes on
		step{"bash", "pip install numpy", "Successfully installed", true}, // mutating, not similar
		step{"read_file", "run.py", "import numpy", true},                 // read-only: not a change
		step{"bash", "python run.py", "done", true},                       // similar (Jaccard ≥ 0.5): resolves
	)
	calls := monitor.Calls(s)
	r := Resolve(calls, 0)
	if !r.Resolved || r.Success != 5 || r.Change != 3 {
		t.Fatalf("resolution %+v, want success 5 after change 3", r)
	}

	other := session("b", t0,
		step{"bash", "python run.py", numpyErr, false},
		step{"bash", "pip install numpy", "ok", true},
		step{"bash", "python run.py", "SyntaxError: invalid syntax", false}, // another class ends the scan
		step{"bash", "python run.py", "done", true},
	)
	if r := Resolve(monitor.Calls(other), 0); r.Resolved {
		t.Fatalf("a similar call failing with another class must leave it unresolved: %+v", r)
	}
	never := session("c", t0, step{"bash", "python run.py", numpyErr, false}, step{"bash", "ls", "run.py", true})
	if r := Resolve(monitor.Calls(never), 0); r.Resolved || r.Success != -1 || r.Change != -1 {
		t.Fatalf("no similar call: %+v", r)
	}
}

func TestDesignPushesAResolvedPrecedentOfTheSameClass(t *testing.T) {
	h := NewHistory()
	h.Add(session("old-resolved", t0,
		step{"bash", "python train.py", numpyErr, false},
		step{"bash", "pip install numpy==1.26", "Successfully installed numpy-1.26.4", true},
		step{"bash", "python train.py", "epoch 1 loss 0.3", true},
	), nil)
	cur := session("new", t0.Add(time.Hour), step{"bash", "python eval.py", numpyErr, false})
	calls, i := failedAt(t, cur)

	p, ok := choose(h, ArmDesign, NewState(), calls, i)
	if !ok || !p.Identity || !p.Res.Resolved || p.Precedent.Session.ID != "old-resolved" {
		t.Fatalf("design push %+v ok=%v", p, ok)
	}
	for _, want := range []string{"[memory] The same error occurred in an earlier session (old-resolved, 2026-11-01, seq 2)",
		"No module named 'numpy'", "Next there: bash command: pip install numpy==1.26 → ok", "Then: bash command: python train.py → ok: epoch 1 loss 0.3",
		`read_thread("old-resolved", before=7)`} {
		if !strings.Contains(p.Text, want) {
			t.Errorf("note lacks %q:\n%s", want, p.Text)
		}
	}
}

func TestGatesSeparateTheArms(t *testing.T) {
	h := NewHistory()
	// The only same-class precedent is unresolved; another session mentions the words in prose and has
	// a different failure.
	h.Add(session("unresolved", t0, step{"bash", "python train.py", numpyErr, false}, step{"bash", "ls", "train.py", true}), nil)
	prose := session("prose", t0.Add(time.Minute), step{"bash", "make", "make: *** No rule to make target", false})
	prose.Msgs = append(prose.Msgs, protocol.Message{Role: "assistant", Content: "ModuleNotFoundError: No module named numpy numpy numpy is common"})
	prose.Seqs = append(prose.Seqs, 99)
	h.Add(prose, nil)
	cur := session("new", t0.Add(time.Hour), step{"bash", "python eval.py", numpyErr, false})
	calls, i := failedAt(t, cur)

	if p, ok := choose(h, ArmDesign, NewState(), calls, i); ok {
		t.Fatalf("design must not push an unresolved precedent: %s", p.Text)
	}
	p, ok := choose(h, ArmIdentity, NewState(), calls, i)
	if !ok || p.Precedent.Session.ID != "unresolved" || !strings.Contains(p.Text, "Not resolved in that session.") {
		t.Fatalf("identity push %+v ok=%v", p, ok)
	}
	top, ok := choose(h, ArmTop1, NewState(), calls, i)
	if !ok || top.Rank != 0 || !strings.HasPrefix(top.Text, "[memory] Earlier session ") {
		t.Fatalf("top1 push %+v ok=%v", top, ok)
	}
	if top.Precedent.Session.ID == "prose" && top.Identity {
		t.Fatalf("an assistant text unit cannot pass identity")
	}
}

// One lesson per class and session (06 §5.4 gate 3, revised after EXP-008 dev run 1): an agent retries
// with new arguments, so a signature with arguments almost never repeats (EXP-003), while the same class
// queries the same history and would push the same lesson again. A different Python exception of the
// same command is a different class although its signature (monitor class: the traceback header) is
// the same.
func TestDeduplicationByClassAndPrecedent(t *testing.T) {
	const syntaxErr = "Traceback (most recent call last):\n  File \"eval.py\", line 3\nSyntaxError: invalid syntax"
	h := NewHistory()
	for i, id := range []string{"old1", "old2"} {
		h.Add(session(id, t0.Add(time.Duration(i)*time.Minute),
			step{"bash", "python train.py", numpyErr, false},
			step{"bash", "pip install numpy", "ok", true},
			step{"bash", "python train.py", "ok", true},
		), nil)
	}
	h.Add(session("old-syntax", t0.Add(2*time.Minute),
		step{"bash", "python eval.py", syntaxErr, false},
		step{"apply_patch", "eval.py", "ok", true},
		step{"bash", "python eval.py", "ok", true},
	), nil)
	cur := session("new", t0.Add(time.Hour),
		step{"bash", "python eval.py", numpyErr, false},
		step{"bash", "python eval.py --device cpu --seed 7", numpyErr, false}, // same class, new arguments: no second push
		step{"bash", "python eval.py", syntaxErr, false},                      // same signature as the first, another class
	)
	calls := monitor.Calls(cur)
	if monitor.Class(calls[0]) != monitor.Class(calls[2]) || Class(calls[0]) == Class(calls[2]) {
		t.Fatalf("fixture: want one monitor class and two attention classes")
	}
	st := NewState()
	var pushed []string
	for i := range calls {
		if p, ok := choose(h, ArmDesign, st, calls, i); ok {
			pushed = append(pushed, fmt.Sprintf("%d:%s", i, p.Precedent.Session.ID))
		}
	}
	if got := strings.Join(pushed, " "); got != "0:old2 2:old-syntax" && got != "0:old1 2:old-syntax" {
		t.Fatalf("pushed %q, want the first failure and the other exception", got)
	}
}

func TestReplayShowsOnlySessionsThatEndedBeforeTheStart(t *testing.T) {
	a := session("a", t0, step{"bash", "x", "ok", true})                                                 // ends t0+2m
	b := session("b", t0.Add(time.Minute), step{"bash", "x", "ok", true}, step{"bash", "y", "ok", true}) // starts while a runs, ends t0+4m
	c := session("c", t0.Add(5*time.Minute), step{"bash", "x", "ok", true})
	var trace []string
	added := map[string]bool{}
	Replay([]*corpus.Session{c, b, a}, func(s *corpus.Session) {
		trace = append(trace, "+"+s.ID)
		added[s.ID] = true
	}, func(s *corpus.Session) {
		if added[s.ID] {
			t.Fatalf("%s visible to itself", s.ID)
		}
		trace = append(trace, s.ID)
	})
	if got := strings.Join(trace, " "); got != "a b +a +b c" {
		t.Fatalf("replay order %q", got)
	}
}

func TestRenderIsBoundedAndValid(t *testing.T) {
	// Distinct long arguments: a repeated pair of CJK runes has only two distinct bigrams, so "run X"
	// and "fix X" over one such string would be the same attempt by argument Jaccard.
	long, other := strings.Repeat("参数", 2000), strings.Repeat("修复", 2000)
	s := session("s", t0,
		step{"bash", "run " + long, "ModuleNotFoundError: " + long, false},
		step{"bash", "fix " + other, "ok", true},
		step{"bash", "run " + long, long, true},
	)
	e := NewEpisode(s, monitor.Calls(s))
	text := Render(e, 0, Resolve(e.Calls, 0))
	if len(text) > MaxBytes || !utf8.ValidString(text) || !strings.Contains(text, "Next there: bash command: fix ") || !strings.Contains(text, "Then: bash command: run ") {
		t.Fatalf("note of %d bytes, valid=%v:\n%s", len(text), utf8.ValidString(text), text)
	}
}

func TestCueNeedsAFailureLine(t *testing.T) {
	s := session("s", t0,
		step{"bash", "false", `{"command":"false","exitCode":1,"stderr":{"head":""},"stdout":{"head":""}}`, false},
		step{"bash", "true", "ok", true},
	)
	calls := monitor.Calls(s)
	if got := Cue(calls[0]); got != "" {
		t.Fatalf("an exit code alone is no cue, got %q", got)
	}
	if got := Cue(calls[1]); got != "" {
		t.Fatalf("a successful call is no trigger, got %q", got)
	}
}

// OMP's placeholder for an empty output says no more than the exit code after it, and a call the
// runtime never ran has nothing to push after (EXP-008 §9 P9, P10); a real error line still cues.
func TestCueSkipsPlaceholdersAndCallsThatNeverRan(t *testing.T) {
	fail := func(result string) monitor.Call {
		return monitor.Call{Outcome: monitor.Failed, Result: result}
	}
	notRun := fail("[error]\nTool call was not executed because the provider stream ended with an error before the tool could run")
	notRun.NotStarted = true
	cases := []struct {
		name string
		c    monitor.Call
		cue  string
	}{
		{"empty output", fail("[error]\n(no output)\n\nCommand exited with code 1"), ""},
		{"never ran", notRun, ""},
		{"error line", fail("[error]\nfatal: not a git repository (or any of the parent directories): .git"), "fatal: not a git repository (or any of the parent directories): .git"},
	}
	for _, tc := range cases {
		if got := Cue(tc.c); got != tc.cue {
			t.Errorf("%s: cue %q, want %q", tc.name, got, tc.cue)
		}
	}
}

// A Python traceback is recognized by its exception, not by the header every traceback shares; two
// different exceptions are different classes, and a traceback whose exception was cut away has no cue.
func TestCueOfAPythonTracebackIsItsException(t *testing.T) {
	snap := func(head, tail string) string {
		b, _ := json.Marshal(map[string]any{"exitCode": 1, "stderr": map[string]any{"head": head, "tail": tail, "truncated": head != tail}})
		return string(b)
	}
	frames := "Traceback (most recent call last):\n  File \"/app/train.py\", line 3, in <module>\n    import numpy\n"
	cases := []struct{ name, result, cue string }{
		{"plain", frames + "ModuleNotFoundError: No module named 'numpy'\n", "ModuleNotFoundError: No module named 'numpy'"},
		{"snapshot", snap(frames+"KeyError: 'lr'\n", frames+"KeyError: 'lr'\n"), "KeyError: 'lr'"},
		{"exception in the tail only", snap(frames+"  File \"/app/a.py\", line 9, in f\n", "    return g()\nValueError: bad shape (3, 4)\n"), "ValueError: bad shape (3, 4)"},
		{"cut away", snap(frames, frames), ""},
	}
	for _, tc := range cases {
		c := monitor.Call{Outcome: monitor.Failed, Result: tc.result}
		if got := Cue(c); got != tc.cue {
			t.Errorf("%s: cue %q, want %q", tc.name, got, tc.cue)
		}
	}
	a := monitor.Call{Outcome: monitor.Failed, Result: cases[0].result}
	b := monitor.Call{Outcome: monitor.Failed, Result: cases[1].result}
	if Class(a) == Class(b) || monitor.Class(a) != monitor.Class(b) {
		t.Fatalf("attention classes %q / %q; monitor classes %q / %q", Class(a), Class(b), monitor.Class(a), monitor.Class(b))
	}
}

func TestPushedNotesAreIndexedOnlyWithoutThePushLog(t *testing.T) {
	s := session("old", t0, step{"bash", "python train.py", numpyErr, false})
	resultSeq := s.Seqs[2]
	logged := NewHistory()
	logged.Add(s, nil)
	unlogged := NewHistory()
	unlogged.Add(s, map[int64]string{resultSeq: "[memory] zebra-precedent"})
	if hits := logged.Index.Search("zebra-precedent", 0); len(hits) != 0 {
		t.Fatalf("the design history indexed a pushed note: %+v", hits)
	}
	hits := unlogged.Index.Search("zebra-precedent", 0)
	if len(hits) != 1 || unlogged.Index.Units[hits[0].Unit].FirstSeq != resultSeq {
		t.Fatalf("nolog history did not index the note with its row: %+v", hits)
	}
	if !strings.Contains(unlogged.Episode("old").Calls[0].Result, "zebra-precedent") || strings.Contains(s.Msgs[2].Content, "zebra") {
		t.Fatalf("the note must be in the indexed copy only")
	}
}

func TestQueryPathsAddsBaseNames(t *testing.T) {
	c := monitor.Call{Args: "command: pytest tests/unit/test_api.py -k slow && cat /app/config.yaml"}
	got := Query(ArmPaths, c, "E   AssertionError")
	if got != "E   AssertionError test_api.py config.yaml" {
		t.Fatalf("query %q", got)
	}
	if Query(ArmDesign, c, "E   AssertionError") != "E   AssertionError" {
		t.Fatalf("design query must be the line alone")
	}
}
