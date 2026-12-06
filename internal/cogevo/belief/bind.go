package belief

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/edynasty/LumenCortex/internal/cogevo/monitor"
	"github.com/edynasty/LumenCortex/internal/cogevo/sessionlog"
)

// minAnchorBytes drops tokens too short to identify anything (EXP-005 §3.2).
const minAnchorBytes = 3

// TokenSet is a set of tokens.
type TokenSet map[string]struct{}

// Tokens are the distinct sessionlog.TokensCode tokens of s of at least three bytes.
func Tokens(s string) TokenSet {
	out := TokenSet{}
	sessionlog.Stream(s, sessionlog.TokensCode, func(t string) {
		if len(t) >= minAnchorBytes {
			out[t] = struct{}{}
		}
	})
	return out
}

// Anchors are a note's tokens in a fixed order (sorted), so ties and excerpts do not depend on map order.
func Anchors(note string) []string {
	set := Tokens(note)
	out := make([]string, 0, len(set))
	for t := range set {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

// ObservationText is what a call shows as an observation: its arguments and its result as plain text,
// without the runtime's deadline report.
func ObservationText(c monitor.Call) string {
	return c.Args + "\n" + sessionlog.ResultText(c.Result)
}

// Candidate reports whether a call can support a note: any call except the note tools, whose text
// would bind a note to itself.
func Candidate(c monitor.Call) bool { return c.Tool != NoteWrite && c.Tool != NoteRemove }

// Binder is the arm bind-D-K (EXP-005 §3.2): the K candidates with the highest positive score, where a
// candidate scores ln(1 + N/df) for every note anchor it holds whose document frequency among the
// candidates is at most MaxDF (0: no limit).
type Binder struct {
	MaxDF, K int
}

// Name is the arm's name, e.g. "bind-5-1" or "bind-inf-3".
func (b Binder) Name() string {
	d := "inf"
	if b.MaxDF > 0 {
		d = fmt.Sprint(b.MaxDF)
	}
	return fmt.Sprintf("bind-%s-%d", d, b.K)
}

// ParseBinder reads an arm name written by Name.
func ParseBinder(name string) (Binder, error) {
	var d string
	var b Binder
	if _, err := fmt.Sscanf(strings.ReplaceAll(name, "-", " "), "bind %s %d", &d, &b.K); err != nil || b.K < 1 {
		return Binder{}, fmt.Errorf("not a binder arm: %q", name)
	}
	if d != "inf" {
		if _, err := fmt.Sscanf(d, "%d", &b.MaxDF); err != nil || b.MaxDF < 1 {
			return Binder{}, fmt.Errorf("not a binder arm: %q", name)
		}
	}
	return b, nil
}

// Binders are the six arms of EXP-005 §3.2.
var Binders = []Binder{{2, 1}, {2, 3}, {5, 1}, {5, 3}, {0, 1}, {0, 3}}

// Bind returns the chosen candidates, best first, as indices into cands; toks holds each candidate's
// tokens (toks[i] for cands[i]); anchors must be in a fixed order (Anchors), so that scores are summed
// in the same order every run and ties stay ties. Ties go to the later candidate.
func (b Binder) Bind(anchors []string, cands []int, toks []TokenSet) []int {
	n := len(cands)
	if n == 0 {
		return nil
	}
	type weighted struct {
		token string
		w     float64
	}
	var weights []weighted
	for _, a := range anchors {
		df := 0
		for _, ts := range toks {
			if _, ok := ts[a]; ok {
				df++
			}
		}
		if df > 0 && (b.MaxDF == 0 || df <= b.MaxDF) {
			weights = append(weights, weighted{a, math.Log(1 + float64(n)/float64(df))})
		}
	}
	type scored struct {
		pos   int
		score float64
	}
	var ss []scored
	for i, ts := range toks {
		s := 0.0
		for _, x := range weights {
			if _, ok := ts[x.token]; ok {
				s += x.w
			}
		}
		if s > 0 {
			ss = append(ss, scored{i, s})
		}
	}
	sort.Slice(ss, func(x, y int) bool {
		if ss[x].score != ss[y].score {
			return ss[x].score > ss[y].score
		}
		return cands[ss[x].pos] > cands[ss[y].pos]
	})
	out := make([]int, 0, min(b.K, len(ss)))
	for _, s := range ss[:min(b.K, len(ss))] {
		out = append(out, s.pos)
	}
	return out
}

// Recent is the arm recent-k: the last k candidates, latest first, as indices into cands.
func Recent(cands []int, k int) []int {
	var out []int
	for i := len(cands) - 1; i >= 0 && len(out) < k; i-- {
		out = append(out, i)
	}
	return out
}

// Excerpt is what a labeller sees of a result or of arguments (EXP-005 §6): up to three windows around
// the first occurrence of the note's anchors of four or more bytes, longest anchors first, joined, at
// most max bytes; the head when no anchor occurs. An occurrence starts and ends at a token boundary
// (revision R4: "0x40" does not occur in "0x401000"). The rule does not depend on which arm drew the pair.
func Excerpt(text string, anchors []string, limit int) string {
	const before, after = 80, 120
	lower := strings.ToLower(text)
	order := make([]string, 0, len(anchors))
	for _, a := range anchors {
		if len(a) >= 4 && !strings.HasPrefix(a, "#h:") {
			order = append(order, a)
		}
	}
	sort.SliceStable(order, func(i, j int) bool { return len(order[i]) > len(order[j]) })
	type span struct{ lo, hi int }
	var spans []span
	for _, a := range order {
		i := tokenIndex(lower, a)
		if i < 0 || i >= len(text) { // lower-casing can change a rune's length; never index past text
			continue
		}
		lo, hi := max(i-before, 0), min(len(text), i+len(a)+after)
		merged := false
		for k := range spans {
			if lo <= spans[k].hi && hi >= spans[k].lo {
				spans[k].lo, spans[k].hi = min(spans[k].lo, lo), max(spans[k].hi, hi)
				merged = true
				break
			}
		}
		if !merged {
			if len(spans) == 3 {
				continue
			}
			spans = append(spans, span{lo, hi})
		}
	}
	if len(spans) == 0 {
		return cutBytes(text, limit)
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].lo < spans[j].lo })
	var b strings.Builder
	for k, s := range spans {
		if k > 0 {
			b.WriteString(" … ")
		}
		b.WriteString(strings.ToValidUTF8(text[s.lo:s.hi], ""))
	}
	return cutBytes(b.String(), limit)
}

// tokenIndex is the first index of a in s where it is not part of a longer ASCII word: the bytes on
// either side are not ASCII letters, digits or '_'. -1 if there is none.
func tokenIndex(s, a string) int {
	for off := 0; off <= len(s)-len(a); {
		i := strings.Index(s[off:], a)
		if i < 0 {
			return -1
		}
		i += off
		if (i == 0 || !wordByte(s[i-1])) && (i+len(a) == len(s) || !wordByte(s[i+len(a)])) {
			return i
		}
		off = i + 1
	}
	return -1
}

func wordByte(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

func cutBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "…"
}
