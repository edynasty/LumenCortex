// Package attention is the error-triggered precedent push of docs/cognitive-evolution/
// 06-attention-architecture.md §5 (T1): when a tool call fails, find an earlier session's failure of
// the same class that was then resolved, and render what resolved it as a bounded note. It reads only
// stored transcripts and runtime outcomes, makes no model call and decides nothing for the agent.
// Research code (EXP-008): nothing here is on a run path.
package attention

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/internal/cogevo/monitor"
	"github.com/edynasty/LumenCortex/internal/cogevo/sessionlog"
	"github.com/edynasty/LumenCortex/protocol"
)

// Bounds of the pushed note (06 §5.5). MaxBytes is the runtime's hook feedback bound.
const (
	MaxBytes       = 1024
	lineBytes      = 200
	changeBytes    = 300
	successBytes   = 250
	resultBytes    = 120
	SimilarJaccard = 0.5 // EXP-003 near-miss threshold: same tool and this argument similarity
	// Candidates is the largest K any arm examines.
	Candidates = 32
)

// Episode is one ended session as the history holds it: its calls, located by the seq of their
// result rows, and the class of each failed call.
type Episode struct {
	Session *corpus.Session
	Calls   []monitor.Call
	classes []string
	bySeq   map[int64]int
}

// NewEpisode prepares a session's calls for lookup.
func NewEpisode(s *corpus.Session, calls []monitor.Call) *Episode {
	e := &Episode{Session: s, Calls: calls, classes: make([]string, len(calls)), bySeq: make(map[int64]int, len(calls))}
	for i, c := range calls {
		e.bySeq[c.Seq] = i
		if c.Outcome == monitor.Failed {
			e.classes[i] = Class(c)
		}
	}
	return e
}

// History is the evidence a trigger can use: an index over the message units of ended sessions and
// those sessions' episodes.
type History struct {
	Index    *sessionlog.Index
	episodes map[string]*Episode
}

// NewHistory returns an empty history (code tokenizer, default BM25, as EXP-001's raw-msg-code).
func NewHistory() *History {
	return &History{Index: sessionlog.Build(nil, sessionlog.TokensCode, sessionlog.DefaultBM25), episodes: map[string]*Episode{}}
}

// Add indexes an ended session. pushed, when not nil, maps a result seq to a note pushed after that
// result in the session: the row is indexed and classed with the note appended, as the runtime
// stores it (HOOK-PROBE H-HOOK-1; arm nolog). The design passes nil: its push log excludes the notes.
func (h *History) Add(s *corpus.Session, pushed map[int64]string) *Episode {
	if len(pushed) == 0 {
		return h.AddCalls(s, monitor.Calls(s))
	}
	msgs := make([]protocol.Message, len(s.Msgs))
	copy(msgs, s.Msgs)
	for i := range msgs {
		if note, ok := pushed[s.Seqs[i]]; ok && msgs[i].Role == "tool" {
			msgs[i].Content += "\n\n[hook] " + note
		}
	}
	cp := *s
	cp.Msgs = msgs
	return h.AddCalls(&cp, monitor.Calls(&cp))
}

// AddCalls indexes an ended session without pushes whose calls the caller already has
// (monitor.Calls(s)), so they are not derived twice.
func (h *History) AddCalls(s *corpus.Session, calls []monitor.Call) *Episode {
	e := NewEpisode(s, calls)
	h.episodes[s.ID] = e
	h.Index.Add(sessionlog.Extract(s.ID, s.Msgs, s.Seqs, sessionlog.GranularityMessage))
	return e
}

// Episode returns the indexed episode of a session.
func (h *History) Episode(id string) *Episode { return h.episodes[id] }

// Resolution is what followed a failed call in its own session (06 §5.4 gate 2).
type Resolution struct {
	Resolved bool
	// Success is the first similar call that succeeded; Change the last mutating call that is not
	// similar between the failure and Success. -1 when absent.
	Success, Change int
}

// Similar reports whether b is the same attempt as a, up to edited arguments: the same tool and
// argument code-token Jaccard ≥ SimilarJaccard after normalization.
func Similar(a, b monitor.Call) bool {
	return a.Tool == b.Tool && monitor.ArgsJaccard(a.Args, b.Args) >= SimilarJaccard
}

// Resolve scans the calls after calls[p], a failed call. The first similar call issued in a
// strictly later decision batch (when batches are recorded, CE-08) that succeeds resolves it; a
// similar call failing with the same class continues the scan; any other outcome of a similar
// call, or the end of the session, leaves it unresolved. Failed mutating calls do not overwrite a
// preceding successful mutating Change.
func Resolve(calls []monitor.Call, p int) Resolution {
	r := Resolution{Success: -1, Change: -1}
	class := Class(calls[p])
	change := -1
	for j := p + 1; j < len(calls); j++ {
		c := calls[j]
		// CE-08: a sibling call already emitted in the exact same assistant batch did not observe
		// calls[p]'s failure and cannot count as post-failure resolution or repair.
		if calls[p].Batch > 0 && c.Batch > 0 && c.Batch <= calls[p].Batch {
			continue
		}
		if !Similar(calls[p], c) {
			if c.Mutating && c.Outcome == monitor.OK {
				change = j
			}
			continue
		}
		switch {
		case c.Outcome == monitor.OK:
			r.Resolved, r.Success, r.Change = true, j, change
			return r
		case c.Outcome == monitor.Failed && Class(c) == class:
			continue
		}
		return r
	}
	return r
}

// Arm is one variant of EXP-008 §3.
type Arm struct {
	Name string
	// K is how many ranked units are examined.
	K int
	// Any pushes the top unit whatever it is (arm top1): no identity or resolution gate.
	Any bool
	// Resolved requires the precedent to be resolved in its session.
	Resolved bool
	// Paths adds the base names of path-like tokens in the call's arguments to the query.
	Paths bool
}

// Arms are EXP-008's arms sharing one history; nolog is the design arm over a history that indexes
// pushes (a second replay).
var (
	ArmTop1     = Arm{Name: "top1", K: 1, Any: true}
	ArmIdentity = Arm{Name: "identity", K: 8}
	ArmDesign   = Arm{Name: "design", K: 8, Resolved: true}
	ArmK32      = Arm{Name: "k32", K: 32, Resolved: true}
	ArmPaths    = Arm{Name: "paths", K: 8, Resolved: true, Paths: true}
	SharedArms  = []Arm{ArmTop1, ArmIdentity, ArmDesign, ArmK32, ArmPaths}
)

// State is one arm's de-duplication within one session (06 §5.4 gate 3): a class is pushed at most
// once, and a precedent unit at most once. Not the failure signature: an agent retries with new
// arguments, so a signature almost never repeats (EXP-003), while the same class queries the same
// history and would push the same lesson again (EXP-008 §9, after dev run 1).
type State struct {
	classes map[string]bool
	units   map[string]bool
}

// NewState returns the state of a session that has pushed nothing.
func NewState() *State { return &State{classes: map[string]bool{}, units: map[string]bool{}} }

// Push is one note an arm would show after a failed call.
type Push struct {
	Trigger int // index of the failed call in the current session's calls
	Hit     sessionlog.UnitHit
	Rank    int // 0-based rank of the pushed unit
	// Precedent is the episode the unit belongs to; PrecCall the failed call's index in it (-1 when the
	// unit is not a call result, possible only in arm top1).
	Precedent *Episode
	PrecCall  int
	// Identity: the unit is the result of a failed call of the trigger's class.
	Identity bool
	Res      Resolution
	Text     string
}

// pyTraceback is the header CPython prints before the frames of every uncaught exception. It names no
// exception, so as a cue or a class it cannot tell one Python failure from another (EXP-003 §8, "weak
// class for Python"). By the traceback format the exception line follows the frames, which are
// indented.
const pyTraceback = "Traceback (most recent call last):"

// ompNoOutput is the line OMP writes in place of an empty tool output; on a failed shell call the exit
// code follows it ("(no output)\n\nCommand exited with code 1"), so it says no more than the exit code.
const ompNoOutput = "(no output)"

// Cue is the line a failure is recognized by and queried with (06 §5.2): monitor.FailureLine, except
// that a Python traceback header is replaced by its exception line, the first line after the header
// that is not indented and matches the error pattern (looked for in the parts after the header too,
// since a long stream keeps only its head and tail). Empty when there is no such line: a failure with
// only an exit code, `failed`, OMP's empty-output placeholder, or a traceback whose exception was cut
// away is not a trigger. Empty too for a call the runtime never ran (monitor.Call.NotStarted): a push
// needs a call that ran (EXP-008 §9 P10).
func Cue(c monitor.Call) string {
	if c.Outcome != monitor.Failed || c.NotStarted {
		return ""
	}
	line := monitor.FailureLine(c)
	switch {
	case line == "failed" || line == ompNoOutput || strings.HasPrefix(line, "exit="):
		return ""
	case line != pyTraceback:
		return line
	}
	after := false
	for _, part := range monitor.Output(c.Result) {
		for _, l := range strings.Split(part, "\n") {
			t := strings.TrimSpace(l)
			switch {
			case t == pyTraceback:
				after = true
			case after && t != "" && l[0] != ' ' && l[0] != '\t' && monitor.ErrorLine.MatchString(t):
				return t
			}
		}
	}
	return ""
}

// Class is the class a failure is identified by (06 §5.4 gate 1): its cue, normalized as monitor
// classes an error line; monitor.Class when it has no cue (such a failure is never a trigger, so it
// never matches one).
func Class(c monitor.Call) string {
	if line := Cue(c); line != "" {
		return monitor.LineClass(line)
	}
	return monitor.Class(c)
}

var pathToken = regexp.MustCompile(`(?:[\w.~-]*/)+[\w.@+-]+|[\w-]+\.[A-Za-z][A-Za-z0-9]{0,5}\b`)

// Query is the arm's query for a failed call with cue line.
func Query(a Arm, c monitor.Call, line string) string {
	if !a.Paths {
		return line
	}
	seen := map[string]bool{}
	var parts []string
	for _, m := range pathToken.FindAllString(c.Args, -1) {
		b := filepath.Base(m)
		if b == "." || b == "/" || seen[b] || len(parts) == 8 {
			continue
		}
		seen[b] = true
		parts = append(parts, b)
	}
	if len(parts) == 0 {
		return line
	}
	return line + " " + strings.Join(parts, " ")
}

// Choose decides arm a's push for calls[i], given the history's ranked units for the arm's query
// (at least a.K of them when the history has them). It updates st when it pushes.
func (h *History) Choose(a Arm, st *State, calls []monitor.Call, i int, hits []sessionlog.UnitHit) (Push, bool) {
	c := calls[i]
	class := Class(c)
	if st.classes[class] {
		return Push{}, false
	}
	for rank, hit := range hits {
		if rank == a.K {
			break
		}
		u := h.Index.Units[hit.Unit]
		loc := u.Locator()
		if st.units[loc] {
			continue
		}
		p := Push{Trigger: i, Hit: hit, Rank: rank, PrecCall: -1, Precedent: h.episodes[u.SessionID]}
		if u.Kind == sessionlog.KindResult && p.Precedent != nil {
			if j, ok := p.Precedent.bySeq[u.FirstSeq]; ok {
				p.PrecCall = j
				p.Identity = p.Precedent.Calls[j].Outcome == monitor.Failed && p.Precedent.classes[j] == class
			}
		}
		if p.PrecCall >= 0 && p.Precedent.Calls[p.PrecCall].Outcome == monitor.Failed {
			p.Res = Resolve(p.Precedent.Calls, p.PrecCall)
		}
		if !a.Any {
			if !p.Identity {
				continue
			}
			if a.Resolved && !p.Res.Resolved {
				continue
			}
		}
		if a.Any {
			p.Text = h.renderTop(p)
		} else {
			p.Text = Render(p.Precedent, p.PrecCall, p.Res)
		}
		st.classes[class] = true
		st.units[loc] = true
		return p, true
	}
	return Push{}, false
}

func (h *History) renderTop(p Push) string {
	u := h.Index.Units[p.Hit.Unit]
	date := ""
	if p.Precedent != nil {
		date = day(p.Precedent.Session.Created)
	}
	head := fmt.Sprintf("[memory] Earlier session %s (%s) seq %d: ", u.SessionID, date, u.FirstSeq)
	return cut(head+oneLine(h.Index.Snippet(p.Hit), sessionlog.MaxSnippetBytes), MaxBytes)
}

// Render is the note of 06 §5.5 for the failed call calls[p] of episode e and its resolution. Every
// field is copied from stored rows and cut on a rune boundary; the note is at most MaxBytes.
func Render(e *Episode, p int, r Resolution) string {
	calls := e.Calls
	var b strings.Builder
	fmt.Fprintf(&b, "[memory] The same error occurred in an earlier session (%s, %s, seq %d): %s",
		e.Session.ID, day(e.Session.Created), calls[p].Seq, oneLine(Cue(calls[p]), lineBytes))
	open := calls[p].Seq + 1
	if r.Resolved {
		if r.Change >= 0 {
			ch := calls[r.Change]
			fmt.Fprintf(&b, "\nNext there: %s %s → %s", ch.Tool, oneLine(ch.Args, changeBytes), outcomeWord(ch.Outcome))
		}
		ok := calls[r.Success]
		fmt.Fprintf(&b, "\nThen: %s %s → ok", ok.Tool, oneLine(ok.Args, successBytes))
		if first := firstLine(strings.Join(monitor.Output(ok.Result), "\n")); first != "" {
			fmt.Fprintf(&b, ": %s", oneLine(first, resultBytes))
		}
		open = ok.Seq + 1
	} else {
		b.WriteString("\nNot resolved in that session.")
	}
	fmt.Fprintf(&b, "\nOpen it with read_thread(%q, before=%d) if needed.", e.Session.ID, open)
	return cut(b.String(), MaxBytes)
}

func outcomeWord(o monitor.Outcome) string {
	switch o {
	case monitor.OK:
		return "ok"
	case monitor.Failed:
		return "failed"
	case monitor.Denied:
		return "denied"
	}
	return "?"
}

func day(t time.Time) string {
	if t.IsZero() {
		return "unknown date"
	}
	return t.UTC().Format(time.DateOnly)
}

func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return l
		}
	}
	return ""
}

// oneLine collapses white space and cuts to n bytes.
func oneLine(s string, n int) string {
	return cut(strings.Join(strings.Fields(s), " "), n)
}

func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}

// End is when a session ended for the replay: the latest of its update time, start time and last
// recorded call time.
func End(s *corpus.Session) time.Time {
	end := s.Created
	if s.Thread.UpdatedAt.After(end) {
		end = s.Thread.UpdatedAt
	}
	for _, c := range s.Calls {
		if c.At.After(end) {
			end = c.At
		}
	}
	return end
}

// Replay visits sessions in start order (ties by id). Before visiting a session it calls add, in end
// order, for every session that ended strictly before that session started: a session never sees
// itself or a session still running.
func Replay(ss []*corpus.Session, add, visit func(*corpus.Session)) {
	byStart := append([]*corpus.Session(nil), ss...)
	sort.SliceStable(byStart, func(a, b int) bool {
		if !byStart[a].Created.Equal(byStart[b].Created) {
			return byStart[a].Created.Before(byStart[b].Created)
		}
		return byStart[a].ID < byStart[b].ID
	})
	type ended struct {
		at time.Time
		s  *corpus.Session
	}
	byEnd := make([]ended, len(ss))
	for i, s := range ss {
		byEnd[i] = ended{End(s), s}
	}
	sort.SliceStable(byEnd, func(a, b int) bool {
		if !byEnd[a].at.Equal(byEnd[b].at) {
			return byEnd[a].at.Before(byEnd[b].at)
		}
		return byEnd[a].s.ID < byEnd[b].s.ID
	})
	next := 0
	for _, s := range byStart {
		for next < len(byEnd) && byEnd[next].at.Before(s.Created) {
			add(byEnd[next].s)
			next++
		}
		visit(s)
	}
}
